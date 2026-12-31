package livetemplate

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/livetemplate/livetemplate/internal/send"
)

// plainTab is a tab of a browser whose client has no WebSocket. It does what the section
// Contract of docs/plans/update-flow/details/m5b.md says.
type plainTab struct {
	t       *testing.T
	h       http.Handler
	group   string
	cookies map[string]string
	token   string
	shows   uint64
	actions uint64
	tree    any
	asked   int // how often it needed the full page after a gap
}

// openPlainTab loads the page and asks for its first tree.
func openPlainTab(t *testing.T, h http.Handler, group string) *plainTab {
	t.Helper()
	p := &plainTab{t: t, h: h, group: group}
	w := p.do(httptest.NewRequest(http.MethodGet, "/", nil), "text/html")
	if p.token = nameInHTML(w.Body.String()); p.token == "" {
		t.Fatalf("no page: status %d: %s", w.Code, w.Body)
	}
	p.ask()
	return p
}

// second is for a request at the same time.
func (p *plainTab) second() *plainTab {
	return &plainTab{t: p.t, h: p.h, group: p.group, cookies: maps.Clone(p.cookies)}
}

func (p *plainTab) do(r *http.Request, accept string) *httptest.ResponseRecorder {
	r.Header.Set("Accept", accept)
	r.Header.Set("X-Group", p.group)
	for _, name := range slices.Sorted(maps.Keys(p.cookies)) {
		r.AddCookie(&http.Cookie{Name: name, Value: p.cookies[name]})
	}
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	if p.cookies == nil {
		p.cookies = map[string]string{}
	}
	for _, cookie := range w.Result().Cookies() {
		p.cookies[cookie.Name] = cookie.Value
	}
	return w
}

// ask gets the first tree, which also has the id of the tab.
func (p *plainTab) ask() {
	p.t.Helper()
	w := p.do(httptest.NewRequest(http.MethodGet, "/?"+pageParam+"="+p.token, nil), "application/json")
	message := p.read(w)
	if token, ok := message["page"].(string); ok {
		p.token = token
	}
	p.tree, p.shows = message["tree"], 0
}

func (p *plainTab) read(w *httptest.ResponseRecorder) (message map[string]any) {
	p.t.Helper()
	d := json.NewDecoder(w.Body)
	d.UseNumber()
	if err := d.Decode(&message); err != nil {
		p.t.Errorf("status %d: %v", w.Code, err)
	}
	return message
}

// request makes the next action.
func (p *plainTab) request(action string, data map[string]any) *http.Request {
	body, _ := json.Marshal(map[string]any{"action": action, "data": data})
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	p.actions++
	r.Header.Set(pageHeader, p.token)
	r.Header.Set(numberHeader, strconv.FormatUint(p.actions, 10))
	r.Header.Set(showsHeader, strconv.FormatUint(p.shows, 10))
	return r
}

// take shows an answer. shown is the number that its request had.
func (p *plainTab) take(message map[string]any, shown uint64) {
	p.t.Helper()
	order, _ := strconv.ParseUint(fmt.Sprint(message["order"]), 10, 64)
	tree := treeIn(message)
	switch {
	case order <= p.shows:
	case tree["s"] != nil, shown == p.shows:
		next, err := send.Apply(p.tree, tree)
		if err != nil {
			p.t.Errorf("the changes do not fit: %v", err)
		}
		p.tree, p.shows = next, order
	default:
		p.asked++
		p.ask()
	}
}

// act sends an action and shows its answer.
func (p *plainTab) act(action string, data map[string]any) map[string]any {
	p.t.Helper()
	shown := p.shows
	w := p.do(p.request(action, data), "application/json")
	if token := w.Header().Get(pageHeader); token != "" {
		p.token = token
	}
	message := p.read(w)
	p.take(message, shown)
	return message
}

// html is what the tab shows.
func (p *plainTab) html() string {
	p.t.Helper()
	raw, err := json.Marshal(p.tree)
	if err != nil {
		p.t.Fatal(err)
	}
	var tree map[string]any
	var b strings.Builder
	if err = json.Unmarshal(raw, &tree); err == nil {
		err = writeTree(&b, tree, nil)
	}
	if err != nil {
		p.t.Fatal(err)
	}
	return b.String()
}

func (p *plainTab) wants(what string, texts ...string) {
	p.t.Helper()
	html := p.html()
	for _, text := range texts {
		if !strings.Contains(html, text) {
			p.t.Errorf("%s: the tab shows %s, want %q", what, html, text)
		}
	}
}

// keptTabs gives the tabs that core keeps for h, by session group.
func keptTabs(h *liveHandler) map[string][]*httpTab {
	tabsOfProcess.mu.Lock()
	defer tabsOfProcess.mu.Unlock()
	kept := map[string][]*httpTab{}
	for key, tab := range tabsOfProcess.tabs {
		if key.handler == weak.Make(h) {
			kept[key.owner.groupID] = append(kept[key.owner.groupID], tab)
		}
	}
	return kept
}

func isFullPage(message map[string]any) bool {
	return treeIn(message)["s"] != nil
}

// newPlainApp serves a page without a WebSocket.
func newPlainApp(t *testing.T, controller any, state State, page string) *liveHandler {
	t.Helper()
	_, _, h := setupTopicServerH(t, controller, state, page, WithAuthenticator(headerGroupAuth{}), WithWebSocketDisabled())
	live := h.(*liveHandler)
	(&process{}).add(live)
	return live
}

// plainApp has its data in a database. Each tab counts its own clicks.
type plainApp struct {
	mu     sync.Mutex
	note   string
	rows   []stepRow
	closed bool
	mounts int
	busy   chan struct{}
	free   chan struct{}
}

type noteState struct {
	Note string
	Rows []stepRow
	Own  string `json:"own" lvt:"persist"`
}

const plainPage = `<h1>{{.Note}}</h1><p>own-{{.Own}}</p><ul>{{range .Rows}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}</ul>{{with .lvt.Error "note"}}<em>{{.}}</em>{{end}}`

func (a *plainApp) set(do func()) { a.mu.Lock(); defer a.mu.Unlock(); do() }

func (a *plainApp) Mount(s noteState, _ *Context) (noteState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.mounts++
	if a.closed {
		return s, ErrNotFound
	}
	s.Note, s.Rows = a.note, slices.Clone(a.rows)
	return s, nil
}

func (a *plainApp) Write(s noteState, ctx *Context) (noteState, error) {
	a.set(func() { a.note = ctx.GetString("note") })
	s.Note = ctx.GetString("note")
	return s, nil
}

func (a *plainApp) Rename(s noteState, ctx *Context) (noteState, error) {
	s.Rows = slices.Clone(s.Rows)
	s.Rows[ctx.GetInt("row")].Text = ctx.GetString("text")
	a.set(func() { a.rows = slices.Clone(s.Rows) })
	return s, nil
}

func (a *plainApp) Own(s noteState, ctx *Context) (noteState, error) {
	s.Own = ctx.GetString("own")
	return s, nil
}

func (a *plainApp) Slow(s noteState, _ *Context) (noteState, error) {
	a.busy <- struct{}{}
	<-a.free
	return s, nil
}

func (a *plainApp) Look(s noteState, _ *Context) (noteState, error) { return s, nil }

func (a *plainApp) Close(s noteState, _ *Context) (noteState, error) {
	a.set(func() { a.closed = true })
	return s, nil
}

// Two tabs of one browser show the page of the same address. After a change in one tab, the
// next click in the other one shows it too. This is so also if both click at once.
func TestM5TwoTabsHTTP(t *testing.T) {
	app := &plainApp{note: "old", rows: []stepRow{{"1", "one"}}}
	h := newPlainApp(t, app, AsState(&noteState{}), plainPage)
	a, b := openPlainTab(t, h, "g1"), openPlainTab(t, h, "g1")
	a.act("look", nil)
	b.act("look", nil)
	a.act("write", map[string]any{"note": "new"})
	a.wants("the tab of the change", "new")
	if message := b.act("look", nil); isFullPage(message) {
		t.Errorf("the second tab gets the full page again: %v", message)
	}
	b.wants("the other tab", "new")

	var both sync.WaitGroup
	for _, tab := range []*plainTab{a, b} {
		both.Go(func() {
			for i := range 20 {
				tab.act("write", map[string]any{"note": fmt.Sprint(tab.token[len(tab.token)-3:], i)})
				tab.act("look", nil)
			}
		})
	}
	both.Wait()
	for _, tab := range []*plainTab{a, b} {
		tab.act("look", nil)
		tab.wants("at the end", app.note)
	}
}

// Of 40 tabs, each loses some answers, and others arrive in a different sequence. At the end,
// each tab shows the page that a new load gives.
func TestM5LostSmallAnswer(t *testing.T) {
	app := &plainApp{note: "start", rows: []stepRow{{"1", "one"}, {"2", "two"}}}
	h := newPlainApp(t, app, AsState(&noteState{}), plainPage)
	wrong, small := 0, 0
	for i := range 40 {
		p := openPlainTab(t, h, fmt.Sprint("g", i))
		p.act("look", nil)
		p.do(p.request("write", map[string]any{"note": fmt.Sprint("lost ", i)}), "application/json") // nobody reads the answer
		if !isFullPage(p.act("look", nil)) {
			t.Error("the answer after a lost one has only changes")
		}
		p.wants("after a lost answer", fmt.Sprint("lost ", i))

		shown := p.shows
		first := p.read(p.do(p.request("write", map[string]any{"note": "first"}), "application/json"))
		second := p.read(p.do(p.request("own", map[string]any{"own": fmt.Sprint(i)}), "application/json"))
		p.take(second, shown)
		p.take(first, shown)
		if !isFullPage(p.act("look", nil)) {
			small++
		}
		fresh := openPlainTab(t, h, p.group)
		if p.html() != fresh.html() {
			t.Errorf("tab %d shows %s, want %s", i, p.html(), fresh.html())
			wrong++
		}
	}
	t.Logf("%d of 40 tabs are wrong", wrong)
	if small != 40 {
		t.Errorf("%d of 40 tabs get small answers again, want all", small)
	}
}

// A slow action starts, then a fast one changes the note and a stored field. The answer of the
// slow one comes last, and it shows both changes.
func TestSlowAndFastActionOverHTTP(t *testing.T) {
	app := &plainApp{note: "old", busy: make(chan struct{}), free: make(chan struct{})}
	h := newPlainApp(t, app, AsState(&noteState{}), plainPage)
	p := openPlainTab(t, h, "g1")
	p.act("look", nil)
	shown, slow := p.shows, make(chan *httptest.ResponseRecorder)
	request := p.request("slow", nil)
	go func() { slow <- p.second().do(request, "application/json") }()
	<-app.busy
	p.act("write", map[string]any{"note": "new"})
	p.act("own", map[string]any{"own": "mine"})
	app.free <- struct{}{}
	p.take(p.read(<-slow), shown)
	p.wants("after the slow action", "new", "own-mine")
	p.act("look", nil)
	p.wants("after one more click", "new", "own-mine")
}

// aheadServer is a server whose clock is ahead of the one of this process. All numbers that go
// in or out differ by this time.
func aheadServer(t *testing.T, h http.Handler, ahead time.Duration) http.Handler {
	by := uint64(ahead.Microseconds())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if shows, _ := strconv.ParseUint(r.Header.Get(showsHeader), 10, 64); shows > by {
			r.Header.Set(showsHeader, strconv.FormatUint(shows-by, 10))
		}
		answer := httptest.NewRecorder()
		h.ServeHTTP(answer, r)
		maps.Copy(w.Header(), answer.Header())
		w.WriteHeader(answer.Code)
		body := regexp.MustCompile(`"order":\d+`).ReplaceAllStringFunc(answer.Body.String(), func(text string) string {
			order, err := strconv.ParseUint(strings.TrimPrefix(text, `"order":`), 10, 64)
			if err != nil {
				t.Error(err)
			}
			return fmt.Sprint(`"order":`, order+by)
		})
		_, _ = w.Write([]byte(body))
	})
}

// A page shows each answer, also if the clocks of two servers differ, or if a server starts again
// with a clock that is behind.
func TestServersWithDifferentClocks(t *testing.T) {
	app := &plainApp{note: "old", busy: make(chan struct{}), free: make(chan struct{})}
	ahead := aheadServer(t, newPlainApp(t, app, AsState(&noteState{}), plainPage), time.Hour)
	behind := newPlainApp(t, app, AsState(&noteState{}), plainPage)
	p := openPlainTab(t, ahead, "g1")
	click := func(where http.Handler, note string) (message map[string]any) {
		t.Helper()
		p.h = where
		before := p.shows
		message = p.act("write", map[string]any{"note": note})
		p.wants("after the click", "<h1>"+note+"</h1>")
		if p.shows <= before {
			t.Errorf("the tab shows the number %d after %d", p.shows, before)
		}
		return message
	}
	for i := range 20 { // two servers in turns
		click([]http.Handler{ahead, behind}[i%2], fmt.Sprint("turn ", i))
	}
	click(behind, "after a restart")
	app.set(func() { app.mounts = 0 })
	for i := range 20 {
		if isFullPage(click(behind, fmt.Sprint("again ", i))) {
			t.Error("the server that has the page sends all of it")
		}
	}

	app.set(func() {
		if app.mounts != 20 {
			t.Errorf("Mount ran %d times for 20 clicks", app.mounts)
		}
	})

	// A slow answer that a fast one overtook does not take the page back.
	shown, slow := p.shows, make(chan *httptest.ResponseRecorder)
	request := p.request("slow", nil)
	go func() { slow <- p.second().do(request, "application/json") }()
	<-app.busy
	click(behind, "fast")
	app.free <- struct{}{}
	p.take(p.read(<-slow), shown)
	p.wants("after the slow answer", "<h1>fast</h1>")
	if p.asked != 0 {
		t.Errorf("the tab asked for the page %d times", p.asked)
	}
}

// Two servers whose clocks are behind the number of a tab answer two clicks at the same time. The
// page shows one of the two answers, and only the server that sent it has a copy with its number.
func TestTwoServersNeverGiveOneNumber(t *testing.T) {
	servers := []*httpTabs{newHTTPTabs(maxTabBytes, maxBrowserBytes), newHTTPTabs(maxTabBytes, maxBrowserBytes)}
	key := tabKey{owner: browserKey{groupID: "g1"}, name: "page", id: "tab"}
	shows := uint64(time.Now().Add(time.Hour).UnixMicro())
	var numbers []uint64
	for _, s := range servers {
		_, number, _ := s.take(key, shows, 0)
		s.put(key, &Page{template: bigPage20.template, copy: bigPage20.copy}, number)
		numbers = append(numbers, number)
		time.Sleep(time.Millisecond)
	}
	if numbers[0] == numbers[1] || min(numbers[0], numbers[1]) <= shows {
		t.Errorf("after %d, the servers give %d", shows, numbers)
	}
	if page, _, _ := servers[1].take(key, numbers[0], servers[1].now()); page != nil {
		t.Error("the second server makes changes from a page that the browser does not show")
	}
}

// Core can forget a tab while it builds an answer. A request with older data must still know that
// this answer went out.
func TestForgottenTabKnowsItsNewestAnswer(t *testing.T) {
	s, key := newHTTPTabs(maxTabBytes, maxBrowserBytes), tabKey{owner: browserKey{groupID: "g1"}, name: "page", id: "tab"}
	since := s.now()
	_, number, _ := s.take(key, 0, since)
	s.dropPage(key)
	s.put(key, &Page{template: bigPage20.template, copy: bigPage20.copy}, number)
	if _, _, took := s.take(key, 0, since); took {
		t.Error("an answer with older data goes out")
	}
}

// A browser can send any number. It changes nothing for the other tabs. The tab itself also goes
// on, although somebody sent the number with its id.
func TestWrongNumberOfABrowser(t *testing.T) {
	const javaScript = 1<<53 - 1 // the highest number that is exact there
	now := uint64(time.Now().UnixMicro())
	for _, wrong := range []uint64{math.MaxUint64, math.MaxUint64 - 1, 1 << 63, javaScript + 1, javaScript, now + maxAhead + 1<<40, now + maxAhead, now + 1<<40} {
		t.Run(fmt.Sprint(wrong), func(t *testing.T) {
			app := &plainApp{note: "old"}
			h := newPlainApp(t, app, AsState(&noteState{}), plainPage)
			p, other := openPlainTab(t, h, "g1"), openPlainTab(t, h, "g1")
			p.act("look", nil)
			other.act("look", nil)
			for range 2 {
				r := p.request("look", nil)
				r.Header.Set(showsHeader, strconv.FormatUint(wrong, 10))
				p.do(r, "application/json")
			}
			for i := range 5 {
				note, full := fmt.Sprint("click ", i), false
				for _, tab := range []*plainTab{p, other} {
					full = isFullPage(tab.act("write", map[string]any{"note": note}))
					tab.wants("after the wrong number", "<h1>"+note+"</h1>")
					if full && (tab == other || i > 0) {
						t.Errorf("click %d gets the full page", i)
					}
				}
			}
			if p.shows > javaScript {
				t.Errorf("the tab has the number %d, which JavaScript cannot count", p.shows)
			}
			if limit := uint64(time.Now().Add(time.Minute).UnixMicro()); other.shows > limit || tabsOfProcess.now() > limit {
				t.Errorf("the other tab has the number %d, and core %d", other.shows, tabsOfProcess.now())
			}
		})
	}
}

// A client that does not say what it shows gets the full page each time, and core keeps nothing.
func TestHTTPAnswerWithoutShows(t *testing.T) {
	h := newPlainApp(t, &plainApp{note: "old"}, AsState(&noteState{}), plainPage)
	p := openPlainTab(t, h, "g1")
	for name, change := range map[string]func(http.Header){
		"no X-Lvt-Shows":      func(header http.Header) { header.Del(showsHeader) },
		"a wrong X-Lvt-Shows": func(header http.Header) { header.Set(showsHeader, "-1") },
		"no page":             func(header http.Header) { header.Del(pageHeader) },
		"no id":               func(header http.Header) { header.Set(pageHeader, p.token[:pageIDSize]) },
	} {
		for range 2 {
			r := p.request("look", nil)
			r.Header.Del(numberHeader)
			change(r.Header)
			if message := p.read(p.do(r, "application/json")); !isFullPage(message) || message["order"] == nil {
				t.Errorf("%s: %v, want the full page and its number", name, message)
			}
		}
	}
	if n := len(keptTabs(h)); n != 0 {
		t.Errorf("core keeps %d tabs", n)
	}
}

// The id of a tab is no secret. A request of somebody else gets nothing of the tab, and it does not
// take the copy away.
func TestTabOfAnotherUser(t *testing.T) {
	h := newPlainApp(t, &plainApp{note: "old"}, AsState(&noteState{}), plainPage)
	p := openPlainTab(t, h, "g1")
	p.act("own", map[string]any{"own": "PRIVATE"})
	thief := openPlainTab(t, h, "g2")
	thief.token, thief.shows = p.token, p.shows
	for _, number := range []uint64{0, 1} { // a new action, and the one of p again
		thief.actions = number
		w := thief.do(thief.request("own", nil), "application/json")
		if body := w.Body.String(); w.Code != http.StatusGone && !isFullPage(thief.read(w)) || strings.Contains(body, "PRIVATE") {
			t.Errorf("another user gets status %d: %s", w.Code, body)
		}
	}
	if message := p.act("look", nil); isFullPage(message) {
		t.Errorf("the own tab lost its copy: %v", message)
	}
}

// After a sign-out, the next person at this browser has a new session. A request with the id of the
// old tab gets neither its copy nor its answer, also in the same group.
func TestTabAfterSignOutOverHTTP(t *testing.T) {
	h := newPlainApp(t, &plainApp{note: "old"}, AsState(&noteState{}), plainPage)
	p := openPlainTab(t, h, "g1")
	p.act("own", map[string]any{"own": "PRIVATE"})
	h.process.endSession(sessionKey(p.cookies[plainSessionCookie]), "", false, false, nil)
	if err := (coreStore{h.config.SessionStore}).end(t.Context(), "g1"); err != nil {
		t.Fatal(err)
	}
	next := openPlainTab(t, h, "g1")
	next.shows = p.shows
	page, _, _ := strings.Cut(next.token, ".")
	_, id, _ := strings.Cut(p.token, ".")
	for _, token := range []string{p.token, page + "." + id} {
		for _, number := range []uint64{0, 1} {
			r := next.request("look", nil)
			r.Header.Set(pageHeader, token)
			r.Header.Set(numberHeader, strconv.FormatUint(number, 10))
			w := next.do(r, "application/json")
			body := w.Body.String()
			if w.Code != http.StatusGone && !isFullPage(next.read(w)) || strings.Contains(body, "PRIVATE") {
				t.Errorf("the next person gets status %d: %s", w.Code, body)
			}
		}
	}
}

// Mount refuses a person after a while. No later answer has data, also the one of an action that
// started before.
func TestLostRightOverHTTP(t *testing.T) {
	app := &plainApp{note: "SECRET", busy: make(chan struct{}), free: make(chan struct{})}
	h := newPlainApp(t, app, AsState(&noteState{}), plainPage)
	p := openPlainTab(t, h, "g1")
	slow := make(chan *httptest.ResponseRecorder)
	request := p.request("slow", nil)
	go func() { slow <- p.second().do(request, "application/json") }()
	<-app.busy
	p.act("close", nil)
	app.free <- struct{}{}
	if w := <-slow; strings.Contains(w.Body.String(), "SECRET") || w.Header().Get(locationHeader) != "./" {
		t.Errorf("the slow action: status %d, %v: %s", w.Code, w.Header(), w.Body)
	}
	if w := p.do(p.request("look", nil), "application/json"); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "SECRET") {
		t.Errorf("the next action: status %d: %s", w.Code, w.Body)
	}
}

// One of 1,000 rows changes. The answer over HTTP has the same tree as the one of a WebSocket.
func TestOneRowOverHTTPAndWebSocket(t *testing.T) {
	app := func() *plainApp {
		a := &plainApp{note: "old"}
		for i := range 1000 {
			a.rows = append(a.rows, stepRow{fmt.Sprint(i), fmt.Sprint("row ", i)})
		}
		return a
	}
	change := func(send func(action string, data map[string]any) map[string]any) string {
		send("look", nil)
		tree, err := json.Marshal(send("rename", map[string]any{"row": 500, "text": "changed"})["tree"])
		if err != nil {
			t.Fatal(err)
		}
		return string(tree)
	}
	p := openPlainTab(t, newPlainApp(t, app(), AsState(&noteState{}), plainPage), "g1")
	got := change(p.act)

	srv, _, _ := setupTopicServerH(t, app(), AsState(&noteState{}), plainPage, WithAuthenticator(headerGroupAuth{}))
	ws := openTab(t, srv, "/", "g1")
	want := change(func(action string, data map[string]any) map[string]any {
		ws.send(t, action, data)
		return ws.next(t, action)
	})
	if got != want || !strings.Contains(got, "changed") || len(got) > 100 {
		t.Errorf("over HTTP %s, over a WebSocket %s", got, want)
	}
}

// The full page goes only one time to each tab: after the first tree, after a gap, and after a
// WebSocket.
func TestTabAfterAWebSocket(t *testing.T) {
	srv, _, live := setupTopicServerH(t, &plainApp{note: "old"}, AsState(&noteState{}), plainPage, WithAuthenticator(headerGroupAuth{}))
	h := live.(*liveHandler)
	p := openPlainTab(t, h, "g1")
	p.act("look", nil)
	browser := &browserPage{srv: srv, group: "g1", token: p.token, browser: &testBrowser{cookie: plainSessionCookie + "=" + p.cookies[plainSessionCookie]}}
	browser.connect(t, "/")
	if tabs := keptTabs(h)["g1"]; len(tabs) != 0 && tabs[0].page != nil {
		t.Error("core keeps a copy beside the WebSocket")
	}
	p.shows = 0 // the page shows a message of the WebSocket
	if !isFullPage(p.act("look", nil)) || isFullPage(p.act("look", nil)) {
		t.Error("want one full page, and then changes")
	}
}

// The browser asks for the first tree again after a gap. The tab keeps its id, and the next answer
// starts from the page that it shows now.
func TestFirstTreeStartsANewPage(t *testing.T) {
	h := newPlainApp(t, stepController{}, AsState(&stepState{}), stepPage)
	p := openPlainTab(t, h, "g1")
	p.act("show", map[string]any{"step": 1})
	p.ask()
	p.wants("the first tree", "two")
	if !isFullPage(p.act("show", map[string]any{"step": 1})) {
		t.Error("the answer has only changes from a page that the tab does not show")
	}
	p.wants("after the click", "second")
}

type leavingApp struct{ stepController }

func (leavingApp) Done(_ stepState, ctx *Context) (stepState, error) {
	return steps[1], ctx.Redirect("/done", http.StatusSeeOther)
}

// A redirect and an error of the template change nothing in the tab, so the next answer has only
// the changes from the page before.
func TestAnswersWithoutAnUpdate(t *testing.T) {
	h := newPlainApp(t, leavingApp{}, AsState(&stepState{}), stepPage)
	p := openPlainTab(t, h, "g1")
	p.act("show", map[string]any{"step": 0})
	if w := p.do(p.request("done", nil), "application/json"); w.Header().Get(locationHeader) != "/done" {
		t.Errorf("status %d, %v", w.Code, w.Header())
	}
	if message := p.act("show", map[string]any{"step": 1}); isFullPage(message) {
		t.Errorf("after a redirect: %v", message)
	}
	p.wants("after a redirect", "second")

	broken := newPlainApp(t, badPageController{}, AsState(&badPageState{N: 2}), badPage)
	q := openPlainTab(t, broken, "g1")
	q.act("set", map[string]any{"n": 3})
	if w := q.do(q.request("set", map[string]any{"n": 1}), "application/json"); w.Code != http.StatusInternalServerError {
		t.Errorf("a template with an error: status %d: %s", w.Code, w.Body)
	}
	if message := q.act("set", map[string]any{"n": 4}); isFullPage(message) {
		t.Errorf("after an error of the template: %v", message)
	}
}

func bigPage(t testing.TB, rows int) *Page {
	page := Must(New("test", WithParseText(stepPage))).NewPage()
	state := stepState{Title: "a page with a title"}
	for i := range rows {
		state.Rows = append(state.Rows, stepRow{fmt.Sprint("row-", i), fmt.Sprint("the text of the row ", i)})
	}
	if _, err := page.update(state, nil, send.Cause{}, nil); err != nil {
		t.Fatal(err)
	}
	return page
}

// 100,000 browsers without a cookie never need more than the limit, and neither does one browser
// with many page names. That one does not take the tabs of the others away.
func TestCopiesHaveALimit(t *testing.T) {
	h := newPlainApp(t, &plainApp{}, AsState(&noteState{}), plainPage)
	page := func() *Page { p := bigPage20; return &Page{template: p.template, copy: p.copy, title: p.title} }
	add := func(s *httpTabs, group string, i int) tabKey {
		key := h.tabOf(pageToken{name: "page", id: fmt.Sprint(i)}, visitor{groupID: group})
		_, order, _ := s.take(key, 0, 0)
		s.put(key, page(), order)
		if s.bytes > s.limit {
			t.Fatalf("%d bytes after %d tabs", s.bytes, i)
		}
		return key
	}
	has := func(s *httpTabs, key tabKey) bool { return s.tabs[key] != nil }

	s := newHTTPTabs(maxTabBytes, maxBrowserBytes)
	var keys []tabKey
	for i := range 100_000 {
		keys = append(keys, add(s, fmt.Sprint("browser ", i), i))
	}
	t.Logf("%d of 100,000 tabs with 20 rows have a copy, with %d bytes", len(s.tabs), s.bytes)
	if has(s, keys[0]) || !has(s, keys[len(keys)-1]) || len(s.tabs) != s.byAge.Len() || len(s.tabs) != len(s.browsers) {
		t.Error("the oldest tabs did not go first")
	}
	others := len(s.tabs)
	for i := range 100_000 {
		add(s, "one browser", 1_000_000+i)
	}
	mine := s.browsers["one browser"]
	t.Logf("one browser keeps %d tabs with %d bytes", mine.byAge.Len(), mine.bytes)
	if mine.bytes > maxBrowserBytes || !has(s, keys[len(keys)-1]) || len(s.tabs)-mine.byAge.Len() < others*9/10 {
		t.Errorf("one browser pushed out %d of %d tabs", others+mine.byAge.Len()-len(s.tabs), others)
	}
	for _, key := range slices.Collect(maps.Keys(s.tabs)) {
		s.dropPage(key)
	}
	if s.bytes != 0 || len(s.browsers) != 0 || s.byAge.Len() != 0 {
		t.Errorf("without tabs, %d bytes and %d browsers stay", s.bytes, len(s.browsers))
	}
}

var bigPage20 = func() *Page { return bigPage(discard{}, 20) }()

type discard struct{ testing.TB }

func (discard) Fatal(args ...any) { panic(fmt.Sprint(args...)) }

// The limit counts an estimate. It must not be much less than the memory that core really needs.
func TestTabBytes(t *testing.T) {
	for rows, count := range map[int]int{0: 3000, 20: 2000, 1000: 40} {
		s, h := newHTTPTabs(1<<40, 1<<40), newPlainApp(t, &plainApp{}, AsState(&noteState{}), plainPage)
		bigPage(t, rows) // the compiled template
		heap := func() uint64 {
			var m runtime.MemStats
			runtime.GC()
			runtime.GC()
			runtime.ReadMemStats(&m)
			return m.HeapAlloc
		}
		tmpl := Must(New("test", WithParseText(stepPage)))
		before := heap()
		for i := range count {
			page := tmpl.NewPage()
			state := stepState{Title: strings.Clone("a page with a title")}
			for r := range rows {
				state.Rows = append(state.Rows, stepRow{fmt.Sprint("row-", r), fmt.Sprint("the text of the row ", r)})
			}
			if _, err := page.update(state, nil, send.Cause{}, nil); err != nil {
				t.Fatal(err)
			}
			key := h.tabOf(pageToken{name: "page", id: fmt.Sprint(i)}, visitor{groupID: fmt.Sprint("browser ", i)})
			_, order, _ := s.take(key, 0, 0)
			s.put(key, page, order)
		}
		real, counted := int(heap()-before)/count, s.bytes/count
		t.Logf("%d rows: a tab needs %d bytes, and core counts %d", rows, real, counted)
		if counted < real*9/10 || counted > real*5/4 {
			t.Errorf("%d rows: a tab needs %d bytes, but core counts %d", rows, real, counted)
		}
		runtime.KeepAlive(s)
	}
}

// Idle tabs go after the time limit, and all with their handler.
func TestTabsGoAway(t *testing.T) {
	h := newPlainApp(t, stepController{}, AsState(&stepState{}), stepPage)
	openPlainTab(t, h, "g1").act("save", nil)
	openPlainTab(t, h, "g2").act("save", nil)
	keptTabs(h)["g1"][0].used = time.Now().Add(-time.Hour)
	h.sweepStaleHTTPPages()
	if kept := keptTabs(h); len(kept) != 1 || kept["g2"] == nil {
		t.Errorf("after the time limit: %v", kept)
	}

	other := newPlainApp(t, stepController{}, AsState(&stepState{}), stepPage)
	openPlainTab(t, h, "g1").act("save", nil)
	openPlainTab(t, other, "g1").act("save", nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := h.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	for ctx.Err() == nil && len(keptTabs(h)) != 0 {
		time.Sleep(time.Millisecond)
	}
	if len(keptTabs(h)) != 0 || len(keptTabs(other)) != 1 {
		t.Errorf("after Shutdown of one handler: %v and %v", keptTabs(h), keptTabs(other))
	}
}
