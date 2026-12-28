package livetemplate

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/internal/send"
)

// tasksDB is a store as an app writes it: Reads before each query, Changed after each
// write. set is its own in each test, because all pages of the process share one index.
type tasksDB struct {
	set  string
	mu   sync.Mutex
	rows []taskRow
}

type taskRow struct{ List, Name string }

func (d *tasksDB) list(ctx context.Context, list string) []string {
	Reads(ctx, d.set, "list", list)
	d.mu.Lock()
	defer d.mu.Unlock()
	var names []string
	for _, r := range d.rows {
		if r.List == list {
			names = append(names, r.Name)
		}
	}
	return names
}

func (d *tasksDB) add(ctx context.Context, list, name string) {
	d.mu.Lock()
	d.rows = append(d.rows, taskRow{list, name})
	d.mu.Unlock()
	Changed(ctx, d.set, map[string]string{"list": list})
}

func (d *tasksDB) move(ctx context.Context, name, to string) {
	d.mu.Lock()
	i := slices.IndexFunc(d.rows, func(r taskRow) bool { return r.Name == name })
	from := d.rows[i].List
	d.rows[i].List = to
	d.mu.Unlock()
	Changed(ctx, d.set, map[string]string{"list": from}, map[string]string{"list": to})
}

// waits reports how many pages of this process read the set.
func (d *tasksDB) waits() int {
	everyRead.mu.RLock()
	defer everyRead.mu.RUnlock()
	pages := map[*pageReads]bool{}
	for _, values := range everyRead.sets[d.set] {
		for _, of := range values {
			for r := range of {
				pages[r] = true
			}
		}
	}
	return len(pages)
}

type tasksState struct {
	List string
	Rows []string
	Note string
}

const tasksPage = `<h1>{{.List}}</h1><ul>{{range .Rows}}<li data-key="{{.}}">{{.}}</li>{{end}}</ul><p>{{.Note}}</p>`

type tasksApp struct {
	db     *tasksDB
	mounts atomic.Int32
	// Each gets the run of Mount or of an action, after its query. A test can block there.
	inMount  func(n int32, ctx *Context)
	inAction func(ctx *Context)
}

func (a *tasksApp) Mount(s tasksState, ctx *Context) (tasksState, error) {
	s.List = ctx.GetString("list")
	s.Rows = a.db.list(ctx, s.List)
	n := a.mounts.Add(1)
	if a.inMount != nil {
		a.inMount(n, ctx)
	}
	return s, nil
}

// Note changes only a field, so it does not wait for Mount.
func (a *tasksApp) Note(s tasksState, ctx *Context) (tasksState, error) {
	s.Note = ctx.GetString("text")
	if a.inAction != nil {
		a.inAction(ctx)
	}
	return s, nil
}

// testPage is a page in a browser: it keeps the tree that the messages make.
type testPage struct {
	t        *testing.T
	ws       *websocket.Conn
	mu       sync.Mutex
	tree     any
	messages int
	closed   *websocket.CloseError
	ended    chan struct{}
}

// openTestPage connects, and returns after the first tree.
func openTestPage(t *testing.T, address string) *testPage {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial(address, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &testPage{t: t, ws: ws, ended: make(chan struct{})}
	t.Cleanup(func() { _ = ws.Close() })
	p.take()
	go func() {
		defer close(p.ended)
		for p.take() {
		}
	}()
	return p
}

// take reads one message. It returns false at the end of the socket.
func (p *testPage) take() bool {
	_, message, err := p.ws.ReadMessage()
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		p.closed, _ = err.(*websocket.CloseError)
		return false
	}
	tree, _, err := send.Decode(message)
	if err != nil {
		p.t.Errorf("message %s: %v", message, err)
		return false
	}
	if tree == nil {
		return true
	}
	p.messages++
	if p.tree, err = send.Apply(p.tree, tree); err != nil {
		p.t.Errorf("message %s: %v", message, err)
		return false
	}
	return true
}

func (p *testPage) send(action string, data map[string]any) {
	p.t.Helper()
	message, err := json.Marshal(map[string]any{"action": action, "data": data})
	if err == nil {
		err = p.ws.WriteMessage(websocket.TextMessage, message)
	}
	if err != nil {
		p.t.Fatal(err)
	}
}

// shown gives the HTML of the page, and count how many messages with a tree it got.
func (p *testPage) shown() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	tree, ok := p.tree.(map[string]any)
	if !ok {
		p.t.Fatalf("the page is a %T", p.tree)
	}
	return wireHTML(p.t, tree)
}

func (p *testPage) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.messages
}

// waitFor waits until the page shows each text of want, and none that starts with "-".
func (p *testPage) waitFor(want ...string) {
	p.t.Helper()
	waitUntil(p.t, func() string {
		shown := p.shown()
		for _, text := range want {
			not, isNot := strings.CutPrefix(text, "-")
			if isNot && strings.Contains(shown, not) || !isNot && !strings.Contains(shown, text) {
				return fmt.Sprintf("the page shows %s, want %v", shown, want)
			}
		}
		return ""
	})
}

// waitUntil waits until wrong gives "".
func waitUntil(t *testing.T, wrong func() string) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for {
		is := wrong()
		if is == "" {
			return
		}
		if time.Now().After(end) {
			t.Fatal(is)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// quiet is the time in which a test expects nothing.
const quiet = 300 * time.Millisecond

func serveTasks(t *testing.T, app any, st State, page string) (string, LiveHandler) {
	t.Helper()
	_, address, h := setupTopicServerH(t, app, st, page,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics(), WithMessageRateLimit(0, 0))
	return address, h
}

func newTasks(t *testing.T) (*tasksApp, string) {
	t.Helper()
	app := &tasksApp{db: &tasksDB{set: t.Name()}}
	address, _ := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
	return app, address
}

// The second page of a list wakes, and the page of a different list does not. A row that
// moves wakes both lists.
func TestReads(t *testing.T) {
	app, address := newTasks(t)
	ctx := context.Background()
	first := openTestPage(t, address+"?list=home")
	second := openTestPage(t, address+"?list=home")
	work := openTestPage(t, address+"?list=work")

	app.db.add(ctx, "home", "milk")
	first.waitFor("milk")
	second.waitFor("milk")
	time.Sleep(quiet)
	if got := work.count(); got != 1 {
		t.Errorf("the page of a different list got %d messages, want only its first one", got)
	}
	if got := app.mounts.Load(); got != 5 {
		t.Errorf("Mount ran %d times, want 3 for the connects and 2 for the change", got)
	}

	app.db.move(ctx, "milk", "work")
	first.waitFor("-milk")
	second.waitFor("-milk")
	work.waitFor("milk")
	app.db.add(ctx, "work", "call")
	work.waitFor("call")

	// A change without rows concerns each page of the set.
	before := app.mounts.Load()
	Changed(ctx, app.db.set)
	waitUntil(t, func() string {
		if got := app.mounts.Load(); got != before+3 {
			return fmt.Sprintf("Mount ran %d more times, want 3", got-before)
		}
		return ""
	})
}

func TestReadsFilters(t *testing.T) {
	row := func(pairs ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i < len(pairs); i += 2 {
			m[pairs[i]] = pairs[i+1]
		}
		return m
	}
	for _, c := range []struct {
		name  string
		where []string
		rows  []map[string]string
		wakes bool
	}{
		{"no filter", nil, []map[string]string{row("a", "1")}, true},
		{"equal", []string{"a", "1"}, []map[string]string{row("a", "1", "b", "2")}, true},
		{"different", []string{"a", "1"}, []map[string]string{row("a", "2")}, false},
		{"one of two rows", []string{"a", "1"}, []map[string]string{row("a", "2"), row("a", "1")}, true},
		{"two fields", []string{"b", "2", "a", "1"}, []map[string]string{row("a", "1", "b", "2")}, true},
		{"two fields, one differs", []string{"a", "1", "b", "2"}, []map[string]string{row("a", "1", "b", "3")}, false},
		{"values that would join", []string{"a", "1", "b", "23"}, []map[string]string{row("a", "12", "b", "3")}, false},
		{"a row without the field", []string{"a", "1"}, []map[string]string{row("b", "1")}, true},
		{"no rows", []string{"a", "1"}, nil, true},
		{"too many rows", []string{"a", "1"}, slices.Repeat([]map[string]string{row("a", "2")}, maxRows+1), true},
		{"odd where", []string{"a"}, []map[string]string{row("a", "2")}, true},
		{"a zero byte in a name", []string{"a\x00b", "1"}, []map[string]string{row("a", "2")}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := &pageReads{}
			ctx := r.workContext(context.Background(), 0)
			Reads(ctx, c.name, c.where...)
			hashed := rowChange{set: c.name}
			for _, one := range c.rows[:min(len(c.rows), maxRows)] {
				m := map[string]string{}
				for k, v := range one {
					m[k] = hashValue(v)
				}
				hashed.rows = append(hashed.rows, m)
			}
			if len(c.rows) > maxRows {
				hashed.rows = nil
			}
			if got := r.reading(hashed); got != c.wakes {
				t.Errorf("the page itself: wakes = %t, want %t", got, c.wakes)
			}

			// The index says the same.
			indexed := &pageReads{}
			indexed.dirty.Store(1) // so that a signal wakes no loop, and leaves the smaller 1
			for k := range r.keys {
				everyRead.add(k, indexed)
				defer everyRead.remove(k, indexed)
			}
			indexed.dirty.Store(9)
			everyRead.wake(rowChange{set: c.name, rows: hashed.rows, depth: 1})
			if got := indexed.dirty.Load() == 1; got != c.wakes {
				t.Errorf("the index: wakes = %t, want %t", got, c.wakes)
			}
		})
	}
}

// A change during Mount, during an action and between the page load and the socket leaves no
// page old.
func TestReadsOrder(t *testing.T) {
	ctx := context.Background()
	for _, during := range []int32{1, 2} { // the Mount of the connect, and of a refresh
		t.Run("Mount "+strconv.Itoa(int(during)), func(t *testing.T) {
			app, address := newTasks(t)
			app.inMount = func(n int32, _ *Context) {
				if n == during { // the query is done, and the change comes before the end
					app.db.add(context.Background(), "home", "late")
				}
			}
			p := openTestPage(t, address+"?list=home")
			if during == 2 {
				app.db.add(ctx, "home", "milk")
			}
			p.waitFor("late")
		})
	}
	t.Run("action", func(t *testing.T) {
		app, address := newTasks(t)
		app.inAction = func(*Context) { app.db.add(context.Background(), "home", "late") }
		p := openTestPage(t, address+"?list=home")
		p.send("note", map[string]any{"text": "typed"})
		p.waitFor("late", "typed")
	})
	t.Run("page load", func(t *testing.T) {
		app := &tasksApp{db: &tasksDB{set: t.Name()}}
		address, h := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/?list=home", nil))
		app.db.add(ctx, "home", "late")
		openTestPage(t, address+"?list=home").waitFor("late")
	})
}

// A closed page leaves the index.
func TestReadsPageCloses(t *testing.T) {
	app, address := newTasks(t)
	p := openTestPage(t, address+"?list=home")
	other := openTestPage(t, address+"?list=work")
	if got := app.db.waits(); got != 2 {
		t.Fatalf("%d pages wait for the set, want 2", got)
	}
	_ = p.ws.Close()
	_ = other.ws.Close()
	waitUntil(t, func() string {
		if got := app.db.waits(); got != 0 {
			return fmt.Sprintf("%d closed pages are in the index", got)
		}
		return ""
	})
	everyRead.mu.RLock()
	defer everyRead.mu.RUnlock()
	if _, ok := everyRead.sets[app.db.set]; ok {
		t.Error("the index keeps the empty set")
	}
}

// asyncTasksApp loads in the work of Mount, which gets a plain context.
type asyncTasksApp struct{ tasksApp }

func (a *asyncTasksApp) Mount(s tasksState, ctx *Context) (tasksState, error) {
	s.List = ctx.GetString("list")
	list := s.List
	Async(ctx, func(ctx context.Context) ([]string, error) {
		return a.db.list(ctx, list), nil
	}, func(s tasksState, rows []string, err error) (tasksState, error) {
		s.Rows = rows
		return s, err
	})
	return s, nil
}

// Reads counts in the work that Mount starts with Async.
func TestReadsAsync(t *testing.T) {
	app := &asyncTasksApp{tasksApp{db: &tasksDB{set: t.Name()}}}
	app.db.rows = []taskRow{{"home", "first"}}
	address, _ := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
	p := openTestPage(t, address+"?list=home")
	p.waitFor("first")
	for _, name := range []string{"milk", "bread"} { // the second one reads what the refresh read
		app.db.add(context.Background(), "home", name)
		p.waitFor("first", name)
	}
}

// onConnectApp reads in OnConnect and in an action, where Reads does nothing.
type onConnectApp struct{ tasksApp }

func (a *onConnectApp) Mount(s tasksState, _ *Context) (tasksState, error) { return s, nil }

func (a *onConnectApp) OnConnect(s tasksState, ctx *Context) (tasksState, error) {
	s.Rows = a.db.list(ctx, "home")
	return s, nil
}

func (a *onConnectApp) Note(s tasksState, ctx *Context) (tasksState, error) {
	s.Rows = a.db.list(ctx, "home")
	return s, nil
}

func TestReadsOnlyInMount(t *testing.T) {
	app := &onConnectApp{tasksApp{db: &tasksDB{set: t.Name()}}}
	address, _ := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
	p := openTestPage(t, address)
	p.send("note", nil)
	time.Sleep(quiet)
	if got := app.db.waits(); got != 0 {
		t.Errorf("%d pages wait, want none", got)
	}
}

// pageFields has one field for each line of the table of a refresh in the plan.
type pageFields struct {
	Always, Sometimes, IfEmpty, Tab string
	Log                             []string
	Mine                            string
	Kept                            string `json:"-"`
	Version                         int
}

const fieldsPage = `<p>always={{.Always}} sometimes={{.Sometimes}} ifempty={{.IfEmpty}} tab={{.Tab}}</p>
<ul>{{range $i, $l := .Log}}<li data-key="{{$i}}">log-{{$l}}</li>{{end}}</ul><p>mine={{.Mine}} kept={{.Kept}} version={{.Version}}</p>`

type fieldsApp struct {
	db      *tasksDB
	version atomic.Int32
}

func (a *fieldsApp) Mount(s pageFields, ctx *Context) (pageFields, error) {
	if err := ctx.Subscribe("fields"); err != nil {
		return s, err
	}
	a.db.list(ctx, "")
	v := int(a.version.Load())
	s.Version = v
	s.Always = "mount" + strconv.Itoa(v)
	if v == 0 {
		s.Sometimes = "mount"
	}
	if s.IfEmpty == "" {
		s.IfEmpty = "start" + strconv.Itoa(v)
	}
	if s.Tab == "admin" && v > 0 {
		s.Tab = "home"
	}
	s.Log = append(s.Log, strconv.Itoa(v))
	return s, nil
}

func (a *fieldsApp) Edit(s pageFields, _ *Context) (pageFields, error) {
	s.Always, s.Sometimes, s.IfEmpty, s.Tab, s.Mine, s.Kept = "user", "user", "user", "admin", "user", "user"
	return s, nil
}

// After a refresh, a link or a Remount, the page is what Mount returns.
func TestMountIsThePage(t *testing.T) {
	for name, again := range map[string]func(a *fieldsApp, h LiveHandler, p *testPage){
		"refresh": func(a *fieldsApp, _ LiveHandler, _ *testPage) { Changed(context.Background(), a.db.set) },
		"link":    func(_ *fieldsApp, _ LiveHandler, p *testPage) { p.send(actionNavigate, nil) },
		"remount": func(_ *fieldsApp, h LiveHandler, p *testPage) {
			if err := h.Remount("fields"); err != nil {
				p.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			app := &fieldsApp{db: &tasksDB{set: t.Name()}}
			address, h := serveTasks(t, app, AsState(&pageFields{}), fieldsPage)
			p := openTestPage(t, address)
			p.send("edit", nil)
			p.waitFor("user", "admin")
			app.version.Store(1)
			again(app, h, p)
			// Log gets one more row from each Mount that runs on the page.
			p.waitFor("always=mount1", "sometimes=user", "ifempty=user", "tab=home", "log-0", "log-1",
				"mine=user", "kept=user", "version=1")
		})
	}
}

// writesApp has actions that write what their own page reads.
type writesApp struct {
	tasksApp
	inside, release chan struct{}
}

func (a *writesApp) Add(s tasksState, ctx *Context) (tasksState, error) {
	a.db.add(ctx, s.List, ctx.GetString("name"))
	return s, nil
}

func (a *writesApp) Fail(s tasksState, ctx *Context) (tasksState, error) {
	a.db.add(ctx, s.List, ctx.GetString("name"))
	return s, FieldError{Field: "name", Message: "the note failed"}
}

func (a *writesApp) Away(s tasksState, ctx *Context) (tasksState, error) {
	a.db.add(ctx, s.List, ctx.GetString("name"))
	return s, ctx.Redirect("/?list=work", http.StatusSeeOther)
}

// Slow keeps the loop busy, so that a form runs its action beside it.
func (a *writesApp) Slow(s tasksState, _ *Context) (tasksState, error) {
	a.inside <- struct{}{}
	<-a.release
	return s, nil
}

func (a *writesApp) Save(s tasksState, ctx *Context) (tasksState, error) {
	for _, file := range ctx.GetCompletedUploads("doc") {
		a.db.add(ctx, s.List, file.ClientName)
	}
	return s, nil
}

const writesPage = tasksPage + `<p>{{.lvt.Error "name"}}</p>`

func newWrites(t *testing.T) (*writesApp, *httptest.Server, LiveHandler) {
	t.Helper()
	t.Chdir(t.TempDir()) // for .uploads
	app := &writesApp{tasksApp: tasksApp{db: &tasksDB{set: t.Name()}}, inside: make(chan struct{}, 1), release: make(chan struct{})}
	srv, _, h := setupTopicServerH(t, app, AsState(&tasksState{}), writesPage,
		WithAuthenticator(headerGroupAuth{}), WithMessageRateLimit(0, 0), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	return app, srv, h
}

// The answer to an action has what the action wrote, on each way.
func TestReadsOwnWrite(t *testing.T) {
	// reply sends an action and gives the first message after it.
	reply := func(t *testing.T, w *tab, action string) string {
		t.Helper()
		w.send(t, action, map[string]any{"name": "milk"})
		return asText(w.update(t))
	}
	open := func(t *testing.T, srv *httptest.Server) (*browserPage, *tab) {
		t.Helper()
		p := loadPageOf(t, srv, "/?list=home", "g1")
		return p, p.connect(t, "/?list=home")
	}

	t.Run("socket", func(t *testing.T) {
		app, srv, _ := newWrites(t)
		_, w := open(t, srv)
		before := app.mounts.Load()
		if got := reply(t, w, "add"); !strings.Contains(got, "milk") {
			t.Errorf("the answer is without the new row: %s", got)
		}
		time.Sleep(quiet)
		if got := app.mounts.Load() - before; got != 1 {
			t.Errorf("Mount ran %d times, want 1", got)
		}
	})
	t.Run("socket, the action fails", func(t *testing.T) {
		_, srv, _ := newWrites(t)
		_, w := open(t, srv)
		if got := reply(t, w, "fail"); !strings.Contains(got, "milk") || !strings.Contains(got, "the note failed") {
			t.Errorf("the answer is without the new row or the error: %s", got)
		}
	})
	t.Run("a redirect", func(t *testing.T) {
		app, _, h := newWrites(t)
		r := httptest.NewRequest("POST", "/?list=home", strings.NewReader(`{"action":"away","data":{"name":"milk"}}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json")
		h.ServeHTTP(httptest.NewRecorder(), r)
		if got := app.mounts.Load(); got != 1 {
			t.Errorf("Mount ran %d times, want only the one before the action", got)
		}
	})
	t.Run("HTTP, JSON", func(t *testing.T) {
		_, _, h := newWrites(t)
		r := httptest.NewRequest("POST", "/?list=home", strings.NewReader(`{"action":"add","data":{"name":"milk"}}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), "milk") {
			t.Errorf("the answer is without the new row: %d %s", w.Code, w.Body)
		}
	})
	t.Run("a form without JavaScript", func(t *testing.T) {
		_, _, h := newWrites(t)
		r := httptest.NewRequest("POST", "/?list=home", strings.NewReader("lvt-action=fail&name=milk"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "text/html")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), "<li data-key=\"milk\">") {
			t.Errorf("the page is without the new row: %d %s", w.Code, w.Body)
		}
	})
	t.Run("a form with a file, on the loop", func(t *testing.T) {
		_, srv, _ := newWrites(t)
		p, _ := open(t, srv)
		if got := p.saveFile("save", 7); !strings.Contains(got.body, "a.txt") {
			t.Errorf("the answer is without the new row: %d %s", got.status, got.body)
		}
	})
	t.Run("a form with a file, beside the loop", func(t *testing.T) {
		app, srv, _ := newWrites(t)
		waitForLoop(t, 20*time.Millisecond)
		p, w := open(t, srv)
		w.send(t, "slow", nil)
		receive(t, "the click", app.inside)
		done := make(chan answered, 1)
		go func() { done <- p.saveFile("save", 7) }()
		wantStatus(t, "the form", receive(t, "the answer to the form", done), http.StatusNoContent)
		app.release <- struct{}{}
		w.until(t, "a.txt")
	})
}

// slowWorkApp loads in the work of Mount, which waits after the first run.
type slowWorkApp struct {
	writesApp
	works atomic.Int32
	work  chan struct{}
}

func (a *slowWorkApp) Mount(s tasksState, ctx *Context) (tasksState, error) {
	s.List = ctx.GetString("list")
	list := s.List
	s.Rows = a.db.list(ctx, list)
	a.mounts.Add(1)
	Async(ctx, func(context.Context) (int32, error) {
		n := a.works.Add(1)
		if n > 1 {
			<-a.work
		}
		return n, nil
	}, func(s tasksState, n int32, _ error) (tasksState, error) {
		s.Note = "work " + strconv.Itoa(int(n))
		return s, nil
	})
	return s, nil
}

func (a *slowWorkApp) Quick(s tasksState, _ *Context) (tasksState, error) {
	s.List = "quick"
	return s, nil
}

// Neither a write during slow work of Mount nor the next click waits for that work.
func TestReadsOwnWriteBesideSlowWork(t *testing.T) {
	app := &slowWorkApp{writesApp: writesApp{tasksApp: tasksApp{db: &tasksDB{set: t.Name()}}}, work: make(chan struct{})}
	address, _ := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
	p := openTestPage(t, address+"?list=home")
	p.waitFor("work 1")
	app.db.add(context.Background(), "home", "first") // a refresh starts work 2, which waits
	p.waitFor("first")
	p.send("add", map[string]any{"name": "milk"})
	p.send("quick", nil)
	p.waitFor("milk", "quick")
	close(app.work)
	// Work 3 is older than the click "quick", so it goes away too, as after each action.
	p.waitFor("work 4")
}

// The time of Changed does not grow with the number of filters of other values.
func BenchmarkChanged(b *testing.B) {
	for _, filters := range []int{1000, 100000} {
		b.Run(strconv.Itoa(filters), func(b *testing.B) {
			set := b.Name() + strconv.Itoa(b.N)
			for i := range filters {
				page := &pageReads{}
				page.dirty.Store(1) // the loop has this page already
				k := newReadKey(set, []string{"list", strconv.Itoa(i)})
				everyRead.add(k, page)
				defer everyRead.remove(k, page)
			}
			row := map[string]string{"list": "7"}
			ctx := context.Background()
			for b.Loop() {
				Changed(ctx, set, row)
			}
		})
	}
}
