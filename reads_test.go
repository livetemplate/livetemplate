package livetemplate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/testutil"
	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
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
	return openTestPageAfter(t, address, 0)
}

// openTestPageAfter is openTestPage if other messages come before the first tree.
func openTestPageAfter(t *testing.T, address string, others int) *testPage {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial(address, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &testPage{t: t, ws: ws, ended: make(chan struct{})}
	t.Cleanup(func() { _ = ws.Close() })
	for range others {
		if _, _, err := ws.ReadMessage(); err != nil {
			t.Fatal(err)
		}
	}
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
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithMessageRateLimit(0, 0),
		WithTopicACL(func(topic, _ string, _ *http.Request) (bool, error) {
			if topic == "broken" {
				return false, errors.New("no database")
			}
			return topic != "secret", nil
		}))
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
	t.Parallel()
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
			hashed := rowChange{Set: c.name}
			for _, one := range c.rows[:min(len(c.rows), maxRows)] {
				m := map[string]string{}
				for k, v := range one {
					m[k] = hashValue(v)
				}
				hashed.Rows = append(hashed.Rows, m)
			}
			if len(c.rows) > maxRows {
				hashed.Rows = nil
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
			everyRead.wake(rowChange{Set: c.name, Rows: hashed.Rows, Depth: 1})
			if got := indexed.dirty.Load() == 1; got != c.wakes {
				t.Errorf("the index: wakes = %t, want %t", got, c.wakes)
			}
		})
	}
}

// A change during Mount, during an action and between the page load and the socket leaves no
// page old.
func TestReadsOrder(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	app := &onConnectApp{tasksApp{db: &tasksDB{set: t.Name()}}}
	address, _ := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
	p := openTestPage(t, address)
	p.send("note", nil)
	time.Sleep(quiet)
	if got := app.db.waits(); got != 0 {
		t.Errorf("%d pages wait, want none", got)
	}
}

// countsApp notes what Reads says in each method, also in a ctx that wraps the one of the method.
type countsApp struct {
	said chan string
	late chan struct{} // closed when the page is gone
}

func (a *countsApp) ask(where string, ctx context.Context) {
	wrapped, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	a.said <- fmt.Sprint(where, " ", Reads(ctx, "counts"), " ", Reads(wrapped, "counts"))
}

func (a *countsApp) Mount(s tasksState, ctx *Context) (tasksState, error) {
	if ctx.IsInitialMount() {
		return s, nil
	}
	a.ask("Mount", ctx)
	Async(ctx, func(ctx context.Context) (int, error) {
		a.ask("work", ctx)
		<-a.late
		a.ask("work of a closed page", context.WithoutCancel(ctx))
		return 0, nil
	}, func(s tasksState, _ int, err error) (tasksState, error) { return s, err })
	return s, nil
}

func (a *countsApp) OnConnect(s tasksState, ctx *Context) (tasksState, error) {
	a.ask("OnConnect", ctx)
	return s, nil
}

func (a *countsApp) Note(s tasksState, ctx *Context) (tasksState, error) {
	a.ask("an action", ctx)
	return s, nil
}

// TestReadsSaysIfItCounts: a store that keeps something for a page which waits needs to know
// if this page waits.
func TestReadsSaysIfItCounts(t *testing.T) {
	t.Parallel()
	if Reads(context.Background(), "counts") {
		t.Error("Reads counts without a page")
	}
	app := &countsApp{said: make(chan string, 8), late: make(chan struct{})}
	address, _ := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
	want := func(lines ...string) {
		t.Helper()
		var got []string
		for range lines {
			select {
			case line := <-app.said:
				got = append(got, line)
			case <-time.After(5 * time.Second):
				t.Fatalf("got %q, want %q", got, lines)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, lines) {
			t.Errorf("got %q, want %q", got, lines)
		}
	}
	p := openTestPage(t, address)
	want("Mount true true", "OnConnect false false", "work true true")
	p.send("note", nil)
	want("an action false false")
	_ = p.ws.Close()
	waitFor(t, "the end of the page", func() bool {
		everyRead.mu.RLock()
		defer everyRead.mu.RUnlock()
		return everyRead.sets["counts"] == nil
	})
	close(app.late)
	want("work of a closed page false false")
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

// scriptApp is an app whose Mount a test controls, run by run.
type scriptApp struct {
	db     *tasksDB
	mounts atomic.Int32
	mount  func(n int32, s tasksState, ctx *Context) (tasksState, error)
}

func (a *scriptApp) Mount(s tasksState, ctx *Context) (tasksState, error) {
	s.Rows = a.db.list(ctx, "home")
	return a.mount(a.mounts.Add(1), s, ctx)
}

func (a *scriptApp) Note(s tasksState, ctx *Context) (tasksState, error) {
	s.Note = ctx.GetString("text")
	return s, nil
}

func (a *scriptApp) Write(s tasksState, ctx *Context) (tasksState, error) {
	a.db.add(ctx, "home", ctx.GetString("text"))
	return s, nil
}

func newScript(t *testing.T, mount func(n int32, s tasksState, ctx *Context) (tasksState, error)) (*scriptApp, string) {
	t.Helper()
	app := &scriptApp{db: &tasksDB{set: t.Name()}, mount: mount}
	address, _ := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
	return app, address
}

// write adds a row while the pages of the set wait.
func write(app *scriptApp, name string) { app.db.add(context.Background(), "home", name) }

// Signals that come together are one refresh, with a pause, and a click does not wait for a
// refresh that did not start.
func TestReadsSlowMount(t *testing.T) {
	t.Parallel()
	const slow = 300 * time.Millisecond
	app, address := newScript(t, func(_ int32, s tasksState, _ *Context) (tasksState, error) {
		time.Sleep(slow)
		return s, nil
	})
	p := openTestPage(t, address)
	writes := make(chan struct{})
	go func() {
		defer close(writes)
		for i := range 40 {
			write(app, "row"+strconv.Itoa(i))
			time.Sleep(50 * time.Millisecond)
		}
	}()
	var longest time.Duration
	for i := range 8 {
		time.Sleep(200 * time.Millisecond)
		start := time.Now()
		p.send("note", map[string]any{"text": "click" + strconv.Itoa(i)})
		p.waitFor("click" + strconv.Itoa(i))
		longest = max(longest, time.Since(start))
	}
	<-writes
	p.waitFor("row39")
	if got := app.mounts.Load(); got > 5 { // the connect, and one for each 1.2 s
		t.Errorf("Mount ran %d times for 40 changes in 2 s", got)
	}
	if longest > slow+200*time.Millisecond {
		t.Errorf("a click waited %v, longer than the running Mount", longest)
	}
}

// A signal keeps the running work, shows its result, and then starts the new work. A click
// does not wait for work.
func TestReadsSlowAsync(t *testing.T) {
	release := make(chan struct{})
	var works atomic.Int32
	app, address := newScript(t, func(_ int32, s tasksState, ctx *Context) (tasksState, error) {
		list := s.Rows
		Async(ctx, func(context.Context) (string, error) {
			n := works.Add(1)
			if n == 2 {
				<-release
			}
			return fmt.Sprintf("work %d of %d rows", n, len(list)), nil
		}, func(s tasksState, result string, _ error) (tasksState, error) {
			s.List = result
			return s, nil
		})
		return s, nil
	})
	p := openTestPage(t, address)
	p.waitFor("work 1 of 0 rows")
	write(app, "one")
	p.waitFor("one") // the refresh started work 2, which waits
	waitUntil(t, func() string {
		if works.Load() != 2 {
			return "work 2 did not start"
		}
		return ""
	})
	write(app, "two")
	p.waitFor("two") // the signal did not run the work in the loop
	start := time.Now()
	p.send("note", map[string]any{"text": "click"})
	p.waitFor("click")
	if got := time.Since(start); got > time.Second {
		t.Errorf("the click waited %v", got)
	}
}

// Two refreshes fail, and then the page is right without a new write. The same for a link
// whose Mount failed with a change that waits.
func TestReadsAfterAnError(t *testing.T) {
	t.Parallel()
	var fails atomic.Int32
	app, address := newScript(t, func(_ int32, s tasksState, _ *Context) (tasksState, error) {
		if fails.Add(-1) >= 0 {
			return s, errors.New("database down")
		}
		return s, nil
	})
	p := openTestPage(t, address)
	fails.Store(2)
	write(app, "one")
	p.waitFor("one")
	if got := app.mounts.Load(); got != 4 {
		t.Errorf("Mount ran %d times, want the connect, two that failed and one that worked", got)
	}
	fails.Store(3)
	write(app, "two")
	p.send(actionNavigate, nil)
	p.waitFor("two")
}

// The work of a refresh fails, and core tries again.
func TestReadsAfterAFailedWork(t *testing.T) {
	t.Parallel()
	var fails atomic.Int32
	app, address := newScript(t, func(_ int32, s tasksState, ctx *Context) (tasksState, error) {
		rows := len(s.Rows)
		Async(ctx, func(context.Context) (string, error) {
			if fails.Add(-1) >= 0 {
				return "", errors.New("service down")
			}
			return fmt.Sprintf("work of %d rows", rows), nil
		}, func(s tasksState, result string, err error) (tasksState, error) {
			if err == nil {
				s.List = result
			}
			return s, err
		})
		return s, nil
	})
	p := openTestPage(t, address)
	p.waitFor("work of 0 rows")
	fails.Store(2)
	write(app, "one")
	p.waitFor("work of 1 rows")
}

// The work of a refresh gets too old, the Mount that replaces it fails, and core tries again.
func TestReadsAfterAFailedReplacement(t *testing.T) {
	t.Parallel()
	for name, replace := range map[string]func(h LiveHandler, p *testPage){
		"an action": func(_ LiveHandler, p *testPage) { p.send("note", map[string]any{"text": "typed"}) },
		"a remount": func(h LiveHandler, p *testPage) {
			if err := h.Remount("replaced"); err != nil {
				p.t.Error(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			var works, version atomic.Int32
			app := &scriptApp{db: &tasksDB{set: t.Name()}, mount: func(_ int32, s tasksState, ctx *Context) (tasksState, error) {
				if err := ctx.Subscribe("replaced"); err != nil {
					return s, err
				}
				s.Note = fmt.Sprintf("version %d", version.Load())
				rows := len(s.Rows)
				Async(ctx, func(context.Context) (string, error) {
					switch works.Add(1) {
					case 2: // of the refresh
						time.Sleep(quiet)
					case 3: // of the Mount that replaces it
						return "", errors.New("service down")
					}
					return fmt.Sprintf("work of %d rows", rows), nil
				}, func(s tasksState, result string, err error) (tasksState, error) {
					if err == nil {
						s.List = result
					}
					return s, err
				})
				return s, nil
			}}
			address, h := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
			p := openTestPage(t, address)
			p.waitFor("work of 0 rows")
			write(app, "one")
			waitUntil(t, func() string {
				if got := works.Load(); got != 2 {
					return fmt.Sprintf("%d calls of the work, want 2", got)
				}
				return ""
			})
			version.Store(1)
			replace(h, p)
			p.waitFor("work of 1 rows")
		})
	}
}

// A link that runs Mount for a change that waits takes over its retry.
func TestReadsAfterAFailedWorkOfALink(t *testing.T) {
	t.Parallel()
	var fails atomic.Int32
	app, address := newScript(t, func(_ int32, s tasksState, ctx *Context) (tasksState, error) {
		rows := len(s.Rows)
		Async(ctx, func(context.Context) (string, error) {
			if fails.Add(-1) >= 0 {
				return "", errors.New("service down")
			}
			return fmt.Sprintf("work of %d rows", rows), nil
		}, func(s tasksState, result string, err error) (tasksState, error) {
			if err == nil {
				s.List = result
			}
			return s, err
		})
		return s, nil
	})
	p := openTestPage(t, address)
	p.waitFor("work of 0 rows")
	p.send(actionPing, map[string]any{"hidden": true}) // so the change waits
	time.Sleep(quiet)
	fails.Store(1)
	write(app, "one")
	p.send(actionNavigate, map[string]any{})
	time.Sleep(quiet)
	p.send(actionPing, nil)
	p.waitFor("work of 1 rows")
}

// Each Mount of a live page that says that the user must not see the page loads it again. An
// other error, also of the check of a topic, leaves the page.
func TestReadsGone(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err  func(ctx *Context) error
		gone bool
	}{
		"not found":    {func(*Context) error { return fmt.Errorf("task 7: %w", ErrNotFound) }, true},
		"refused":      {func(ctx *Context) error { return ctx.Subscribe("secret") }, true},
		"other":        {func(*Context) error { return errors.New("database down") }, false},
		"check failed": {func(ctx *Context) error { return ctx.Subscribe("broken") }, false},
	} {
		for _, way := range []string{"change", "own write", "link", "Remount", "work of a link"} {
			if way == "work of a link" && (name == "refused" || name == "check failed") {
				continue // the work has no ctx.Subscribe
			}
			t.Run(name+", "+way, func(t *testing.T) {
				t.Parallel()
				var gone atomic.Bool
				app := &scriptApp{db: &tasksDB{set: t.Name()}}
				app.mount = func(_ int32, s tasksState, ctx *Context) (tasksState, error) {
					if err := ctx.Subscribe("all"); err != nil || !gone.Load() {
						return s, err
					}
					if way != "work of a link" {
						return s, c.err(ctx)
					}
					err := c.err(ctx)
					Async(ctx, func(context.Context) (int, error) { return 0, err },
						func(s tasksState, _ int, err error) (tasksState, error) { return s, err })
					return s, nil
				}
				address, h := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
				p := openTestPage(t, address+"?list=home")
				gone.Store(true)
				switch way {
				case "change":
					write(app, "one")
				case "own write":
					p.send("write", map[string]any{"text": "one"})
				case "Remount":
					if err := h.Remount("all"); err != nil {
						t.Fatal(err)
					}
				default:
					p.send(actionNavigate, map[string]any{"list": "other"})
				}
				p.wantGone(c.gone)
			})
		}
	}
}

// wantGone waits for the close that makes the browser load the page again.
func (p *testPage) wantGone(gone bool) {
	p.t.Helper()
	select {
	case <-p.ended:
		p.mu.Lock()
		defer p.mu.Unlock()
		if !gone {
			p.t.Fatalf("core closed the page: %v", p.closed)
		}
		if p.closed == nil || p.closed.Code != WSCloseSessionEnded {
			p.t.Errorf("the close is %v, want code %d", p.closed, WSCloseSessionEnded)
		}
	case <-time.After(time.Second):
		if gone {
			p.t.Fatal("the page did not load again")
		}
	}
}

// The Mount of a new connection and its work never load the page again: the new page could
// get the same error, without end.
func TestReadsGoneAtConnect(t *testing.T) {
	t.Parallel()
	var mounts atomic.Int32
	app := &workApp{func(s tasksState, ctx *Context) (tasksState, error) {
		mounts.Add(1)
		switch ctx.GetString("case") {
		case "not found":
			return s, ErrNotFound
		case "work":
			Async(ctx, func(context.Context) (int, error) { return 0, ErrNotFound },
				func(s tasksState, _ int, err error) (tasksState, error) { return s, err })
		}
		return s, ctx.Subscribe(ctx.GetString("topic"))
	}}
	address, _ := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
	ws, _, err := websocket.DefaultDialer.Dial(address+"?case=not+found&topic=all", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err = ws.ReadMessage(); err == nil || websocket.IsCloseError(err, WSCloseSessionEnded) {
		t.Errorf("the socket ends with %v, want a close without code %d", err, WSCloseSessionEnded)
	}
	openTestPage(t, address+"?topic=secret").wantGone(false)
	before := mounts.Load()
	openTestPage(t, address+"?case=work&topic=all").wantGone(false)
	if got := mounts.Load() - before; got != 1 {
		t.Errorf("Mount ran %d times, want 1", got)
	}
}

// workApp reads only where mount does.
type workApp struct {
	mount func(s tasksState, ctx *Context) (tasksState, error)
}

func (a *workApp) Mount(s tasksState, ctx *Context) (tasksState, error) { return a.mount(s, ctx) }

// A page whose work failed gets its data later, also if nothing changes.
func TestReadsAfterAFailedFirstWork(t *testing.T) {
	t.Parallel()
	for _, reads := range []bool{true, false} {
		t.Run(fmt.Sprintf("reads %t", reads), func(t *testing.T) {
			var mounts, works atomic.Int32
			db := &tasksDB{set: t.Name(), rows: []taskRow{{"home", "milk"}}}
			app := &workApp{func(s tasksState, ctx *Context) (tasksState, error) {
				mounts.Add(1)
				Async(ctx, func(ctx context.Context) ([]string, error) {
					var rows []string
					if reads {
						rows = db.list(ctx, "home")
					}
					if works.Add(1) == 1 {
						return nil, errors.New("the query failed")
					}
					return rows, nil
				}, func(s tasksState, rows []string, err error) (tasksState, error) {
					if err == nil {
						s.Rows = rows
					}
					return s, err
				})
				return s, nil
			}}
			address, _ := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
			p := openTestPage(t, address)
			if reads {
				p.waitFor("milk")
				return
			}
			time.Sleep(quiet) // without Reads, the next Mount loads again
			if n := mounts.Load(); n != 1 {
				t.Errorf("Mount ran %d times, want 1", n)
			}
		})
	}
}

// Work that fails before it reads does not end the wait for what the page read before.
func TestReadsAfterAFailedWorkBeforeReads(t *testing.T) {
	t.Parallel()
	for _, way := range []string{"link", "Remount", "one of two"} {
		t.Run(way, func(t *testing.T) {
			t.Parallel()
			var broken atomic.Bool
			var failed atomic.Int32
			db := &tasksDB{set: t.Name()}
			load := func(ctx *Context, list string, canFail bool) {
				Async(ctx, func(ctx context.Context) ([]string, error) {
					if canFail && broken.Load() {
						failed.Add(1)
						return nil, errors.New("no database")
					}
					if !canFail {
						time.Sleep(20 * time.Millisecond) // it ends after the one that fails
					}
					return db.list(ctx, list), nil
				}, func(s tasksState, rows []string, err error) (tasksState, error) {
					if err == nil && canFail {
						s.Rows = rows
					}
					return s, err
				})
			}
			app := &workApp{func(s tasksState, ctx *Context) (tasksState, error) {
				if err := ctx.Subscribe("all"); err != nil {
					return s, err
				}
				load(ctx, "home", true)
				if way == "one of two" {
					load(ctx, "other", false)
				}
				return s, nil
			}}
			address, h := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
			p := openTestPage(t, address)
			waitUntil(t, func() string {
				if db.waits() != 1 {
					return "the page does not wait"
				}
				return ""
			})
			time.Sleep(quiet)
			broken.Store(true)
			if way == "link" {
				p.send(actionNavigate, map[string]any{"q": "1"})
			} else if err := h.Remount("all"); err != nil {
				t.Fatal(err)
			}
			time.Sleep(1200 * time.Millisecond)
			// The pauses grow: 100, 200 and 400 ms. A work that works does not start them again.
			if n := failed.Load(); n < 2 || n > 4 {
				t.Errorf("the work failed %d times in 1.2 s", n)
			}
			broken.Store(false)
			db.add(context.Background(), "home", "new")
			p.waitFor("new")
		})
	}
}

// Over HTTP, the answer to the action loads the page again.
func TestReadsGoneOverHTTP(t *testing.T) {
	var gone atomic.Bool
	app := &scriptApp{db: &tasksDB{set: t.Name()}, mount: func(n int32, s tasksState, _ *Context) (tasksState, error) {
		if gone.Load() && len(s.Rows) > 0 {
			return s, ErrNotFound
		}
		return s, nil
	}}
	_, h := serveTasks(t, app, AsState(&tasksState{}), tasksPage)
	gone.Store(true)
	for _, header := range [][]string{
		{"Content-Type", "application/json", "Accept", "application/json", pageHeader, "a-page"},
		{"Content-Type", "application/x-www-form-urlencoded", "Accept", "text/html"},
	} {
		body := `{"action":"write","data":{"text":"one"}}`
		if header[1] != "application/json" {
			body = "lvt-action=write&text=one"
		}
		r := httptest.NewRequest("POST", "/?list=home", strings.NewReader(body))
		for i := 0; i < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		app.db.rows = nil
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if got := w.Header().Get(locationHeader) + w.Header().Get("Location"); got != "./?list=home" {
			t.Errorf("the answer is %d %v %s, want the address of the page", w.Code, w.Header(), w.Body)
		}
	}
}

// Pages whose Mount writes what it reads stop after three signals in a row.
func TestReadsLoop(t *testing.T) {
	t.Parallel()
	for _, inWork := range []bool{false, true} {
		t.Run(fmt.Sprintf("in the work %t", inWork), func(t *testing.T) {
			t.Parallel()
			var set string
			app, address := newScript(t, func(_ int32, s tasksState, ctx *Context) (tasksState, error) {
				if !inWork {
					Changed(ctx, set)
					return s, nil
				}
				Async(ctx, func(ctx context.Context) (string, error) {
					Changed(ctx, set)
					return "", nil
				}, func(s tasksState, _ string, _ error) (tasksState, error) { return s, nil })
				return s, nil
			})
			set = app.db.set
			openTestPage(t, address)
			openTestPage(t, address)
			// rest waits until Mount has no call for a second. A loop has more than 12 calls.
			rest := func() {
				first := app.mounts.Load()
				for calls, last := int32(0), int32(-1); calls != last; {
					last = calls
					time.Sleep(time.Second)
					if calls = app.mounts.Load() - first; calls > 12 {
						t.Fatalf("Mount goes on: %d calls", calls)
					}
				}
			}
			rest()
			before := app.mounts.Load()
			write(app, "one")
			waitUntil(t, func() string {
				if app.mounts.Load() == before {
					return "the change gave no call of Mount"
				}
				return ""
			})
			rest()
			if calls := app.mounts.Load() - before; calls > 12 {
				t.Errorf("one change gave %d calls of Mount", calls)
			}
		})
	}
}

// A signal keeps a running Stream of Mount with the same key. A link starts it again.
func TestReadsStream(t *testing.T) {
	t.Parallel()
	var streams atomic.Int32
	app, address := newScript(t, func(_ int32, s tasksState, ctx *Context) (tasksState, error) {
		Stream(ctx, "ticks", func(context.Context) (<-chan int, error) {
			streams.Add(1)
			return make(chan int), nil
		}, func(s tasksState, _ int) (tasksState, error) { return s, nil })
		return s, nil
	})
	p := openTestPage(t, address)
	write(app, "one")
	p.waitFor("one")
	p.send("write", map[string]any{"text": "two"})
	p.waitFor("two")
	time.Sleep(quiet)
	if got := streams.Load(); got != 1 {
		t.Fatalf("the stream started %d times, want 1", got)
	}
	p.send(actionNavigate, nil)
	waitUntil(t, func() string {
		if got := streams.Load(); got != 2 {
			return fmt.Sprintf("after a link, the stream started %d times", got)
		}
		return ""
	})
}

// redisApp keeps its rows in Redis, so that two processes have the same data.
type redisApp struct{ client *redis.Client }

const redisSet, privateList = "tasks-in-redis", "list-of-ann"

func (a *redisApp) Mount(s tasksState, ctx *Context) (tasksState, error) {
	Reads(ctx, redisSet, "list", privateList)
	var err error
	s.Rows, err = a.client.LRange(ctx, privateList, 0, -1).Result()
	return s, err
}

func (a *redisApp) Add(s tasksState, ctx *Context) (tasksState, error) {
	if err := a.client.RPush(ctx, privateList, ctx.GetString("text")).Err(); err != nil {
		return s, err
	}
	Changed(ctx, redisSet, map[string]string{"list": privateList})
	return s, nil
}

func (a *redisApp) add(t *testing.T, name string) {
	t.Helper()
	if err := a.client.RPush(context.Background(), privateList, name).Err(); err != nil {
		t.Fatal(err)
	}
}

// serveRedisApp is one server of an app that has a broadcaster.
func serveRedisApp(t *testing.T, redisAddress string) (app *redisApp, address string) {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: redisAddress})
	t.Cleanup(func() { _ = client.Close() })
	broadcaster := pubsub.NewRedisBroadcaster(client, pubsub.WithReconnectDelay(10*time.Millisecond))
	t.Cleanup(func() { _ = broadcaster.Close() })
	app = &redisApp{client}
	_, address, _ = setupTopicServerH(t, app, AsState(&tasksState{}), tasksPage, WithPubSubBroadcaster(broadcaster))
	return app, address
}

// cable is between a server and Redis, so that a test can cut it.
type cable struct {
	address, to string
	mu          sync.Mutex
	listener    net.Listener
	conns       []net.Conn
}

func newCable(t *testing.T, to string) *cable {
	t.Helper()
	c := &cable{address: "127.0.0.1:0", to: to}
	c.mend(t)
	t.Cleanup(c.cut)
	return c
}

func (c *cable) mend(t *testing.T) {
	t.Helper()
	listener, err := net.Listen("tcp", c.address)
	if err != nil {
		t.Fatal(err)
	}
	c.address = listener.Addr().String()
	c.mu.Lock()
	c.listener = listener
	c.mu.Unlock()
	go func() {
		for {
			from, err := listener.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial("tcp", c.to)
			if err != nil {
				_ = from.Close()
				continue
			}
			c.mu.Lock()
			if c.listener != listener { // it was cut meanwhile
				_, _ = from.Close(), to.Close()
			}
			c.conns = append(c.conns, from, to)
			c.mu.Unlock()
			go func() { _, _ = io.Copy(from, to); _ = from.Close() }()
			go func() { _, _ = io.Copy(to, from); _ = to.Close() }()
		}
	}()
}

func (c *cable) cut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listener != nil {
		_ = c.listener.Close()
	}
	for _, conn := range c.conns {
		_ = conn.Close()
	}
	c.listener, c.conns = nil, nil
}

// The pages on two servers get the changes of each other, and the message has no value of a
// row. Changed does not wait while Redis is away, and no page stays old after it. Two
// servers in one process would share the index, so the second one is its own process.
func TestReadsTwoServers(t *testing.T) {
	const second = "LVT_TEST_SECOND_SERVER"
	if redisAddress := os.Getenv(second); redisAddress != "" {
		_, address := serveRedisApp(t, redisAddress)
		fmt.Println("SERVER", address)
		_, _ = io.Copy(io.Discard, os.Stdin) // until the test ends
		return
	}
	store := testutil.GetTestRedisClient(t).(*redis.Client)
	link := newCable(t, store.Options().Addr)
	app, own := serveRedisApp(t, link.address)

	cmd := exec.Command(os.Args[0], "-test.run=^TestReadsTwoServers$", "-test.v")
	cmd.Env = append(os.Environ(), second+"="+link.address)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("the second server: %v", err)
		}
	})
	lines := bufio.NewScanner(out)
	address := ""
	for address == "" && lines.Scan() {
		address, _ = strings.CutPrefix(lines.Text(), "SERVER ")
		if address == lines.Text() {
			address = ""
		}
	}
	go func() { _, _ = io.Copy(io.Discard, out) }()
	p, q := openTestPage(t, address), openTestPage(t, own)

	messages := store.PSubscribe(context.Background(), "livetemplate:*")
	t.Cleanup(func() { _ = messages.Close() })
	if _, err := messages.Receive(context.Background()); err != nil {
		t.Fatal(err)
	}

	app.add(t, "milk")
	Changed(context.Background(), redisSet, map[string]string{"list": privateList})
	p.waitFor("milk")
	select {
	case m := <-messages.Channel():
		if strings.Contains(m.Payload, privateList) || !strings.Contains(m.Payload, hashValue(privateList)) {
			t.Errorf("the message is %s, want the hash of the value and not the value", m.Payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no message")
	}
	q.waitFor("milk")

	p.send("add", map[string]any{"text": "eggs"})
	p.waitFor("eggs")
	q.waitFor("eggs")

	link.cut()
	if err := store.RPush(context.Background(), privateList, "bread").Err(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	Changed(context.Background(), redisSet)
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Errorf("Changed waited %v while Redis was away", took)
	}
	time.Sleep(quiet)
	link.mend(t)
	p.waitFor("bread")
	q.waitFor("bread")
}

// A message that gets lost while Redis connects again leaves no page old.
func TestReadsAfterRedis(t *testing.T) {
	mr := miniredis.RunT(t)
	_, address := serveRedisApp(t, mr.Addr())
	p := openTestPage(t, address)
	mr.Close()
	time.Sleep(100 * time.Millisecond)
	if err := mr.Restart(); err != nil {
		t.Fatal(err)
	}
	// The data changed somewhere while the connection was away, and no message came.
	if _, err := mr.Push(privateList, "bread"); err != nil {
		t.Fatal(err)
	}
	p.waitFor("bread")
}

// A page that the user does not see runs Mount at most one time in each pause, and is right
// when it shows.
func TestReadsHiddenPause(t *testing.T) {
	old := hiddenPause
	t.Cleanup(func() { hiddenPause = old }) // after the servers of the test end
	hiddenPause = time.Second
	app, address := newTasks(t)
	p := openTestPage(t, address+"?list=home")
	ping := func(hidden bool) {
		t.Helper()
		p.send(actionPing, map[string]any{"hidden": hidden})
	}
	ping(true)
	for i := range 20 {
		app.db.add(context.Background(), "home", "row"+strconv.Itoa(i))
		time.Sleep(10 * time.Millisecond)
	}
	if got := app.mounts.Load(); got != 1 {
		t.Errorf("Mount ran %d times within the pause, want only the one of the connect", got)
	}
	p.waitFor("row19") // after the pause, also while hidden
	if got := app.mounts.Load(); got != 2 {
		t.Errorf("Mount ran %d times, want 2", got)
	}
	app.db.add(context.Background(), "home", "last")
	time.Sleep(quiet)
	start := time.Now()
	ping(false)
	p.waitFor("last")
	if got := time.Since(start); got > 500*time.Millisecond {
		t.Errorf("the page was right %v after it showed", got)
	}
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
