package livetemplate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/internal/session"
)

// tabSyncState has a field that follows the session's tabs, a field that only
// survives a reload, a field Mount loads from the first, and a field that lives
// as long as its tab.
type tabSyncState struct {
	Count  int    `lvt:"persist,sync"`
	Search string `lvt:"persist"`
	Loaded string
	Draft  string
}

// tabSyncController has no Subscribe, no Publish and no action for peers.
type tabSyncController struct {
	mounts atomic.Int32
}

func (c *tabSyncController) Mount(s tabSyncState, _ *Context) (tabSyncState, error) {
	c.mounts.Add(1)
	s.Loaded = fmt.Sprintf("items-for-%d", s.Count)
	return s, nil
}

func (c *tabSyncController) Increment(s tabSyncState, _ *Context) (tabSyncState, error) {
	s.Count++
	return s, nil
}

func (c *tabSyncController) SetDraft(s tabSyncState, ctx *Context) (tabSyncState, error) {
	s.Draft = ctx.GetString("draft")
	return s, nil
}

func (c *tabSyncController) SetSearch(s tabSyncState, ctx *Context) (tabSyncState, error) {
	s.Search = ctx.GetString("search")
	return s, nil
}

// SearchAndIncrement changes both kinds of persist field at once.
func (c *tabSyncController) SearchAndIncrement(s tabSyncState, ctx *Context) (tabSyncState, error) {
	s.Search = ctx.GetString("search")
	s.Count++
	return s, nil
}

const tabSyncTemplate = `<div>{{printf "count-%d" .Count}}|{{printf "search-%s" .Search}}|{{.Loaded}}|{{printf "draft-%s" .Draft}}</div>`

// headerGroupAuth puts each request in the session group its X-Group header
// names, so one test can open tabs of two sessions on any path.
type headerGroupAuth struct{}

func (headerGroupAuth) Identify(*http.Request) (string, error) { return "", nil }
func (headerGroupAuth) GetSessionGroup(r *http.Request, _ string) (string, error) {
	return r.Header.Get("X-Group"), nil
}

func newTabSyncServer(t *testing.T, controller interface{}, opts ...Option) *httptest.Server {
	t.Helper()
	opts = append([]Option{WithAuthenticator(headerGroupAuth{})}, opts...)
	srv, _ := setupTopicServer(t, controller, AsState(&tabSyncState{}), tabSyncTemplate, opts...)
	t.Cleanup(srv.Close)
	return srv
}

// twoTabs opens the page in two tabs of one session.
func twoTabs(t *testing.T, controller interface{}, opts ...Option) (a, b *tab) {
	t.Helper()
	srv := newTabSyncServer(t, controller, opts...)
	return openTab(t, srv, "/", "g1"), openTab(t, srv, "/", "g1")
}

// tab is one WebSocket connection. A goroutine reads every frame into
// updates, so a test can assert that nothing arrived without a read deadline.
type tab struct {
	ws      *websocket.Conn
	first   map[string]interface{} // the first render
	updates chan map[string]interface{}
	closed  chan int     // the close code, or 0
	page    *browserPage // gets each new name, as in the client
	conn    *session.Connection
}

func openTab(t *testing.T, srv *httptest.Server, path, group string) *tab {
	t.Helper()
	header := http.Header{"X-Group": {group}}
	browserOf(t, group).send(header)
	return dialTab(t, "ws"+strings.TrimPrefix(srv.URL, "http")+path, header)
}

func dialTab(t *testing.T, address string, header http.Header) *tab {
	t.Helper()
	ws, res, err := websocket.DefaultDialer.Dial(address, header)
	if err != nil {
		t.Fatalf("dial %s: %v", address, err)
	}
	if group := header.Get("X-Group"); group != "" {
		browserOf(t, group).take(res)
	}
	t.Cleanup(func() { _ = ws.Close() })
	tb := &tab{ws: ws, updates: make(chan map[string]interface{}, 16), closed: make(chan int, 1)}
	go func() {
		defer close(tb.updates)
		for {
			_, msg, err := ws.ReadMessage()
			if err != nil {
				var end *websocket.CloseError
				if errors.As(err, &end) {
					tb.closed <- end.Code
				} else {
					tb.closed <- 0
				}
				return
			}
			var update map[string]interface{}
			if json.Unmarshal(msg, &update) == nil {
				tb.updates <- update
			}
		}
	}()
	tb.first = tb.next(t, "the first render")
	return tb
}

func (tb *tab) send(t *testing.T, action string, data map[string]interface{}) {
	t.Helper()
	sendWSAction(t, tb.ws, action, data)
}

func (tb *tab) next(t *testing.T, what string) map[string]interface{} {
	t.Helper()
	select {
	case update, ok := <-tb.updates:
		if !ok {
			t.Fatalf("the connection closed while waiting for %s", what)
		}
		if token, ok := update["page"].(string); ok && tb.page != nil {
			tb.page.token = token
		}
		return update
	case <-time.After(3 * time.Second):
		t.Fatalf("no update arrived for %s", what)
		return nil
	}
}

func (tb *tab) expectNothing(t *testing.T, what string) {
	t.Helper()
	select {
	case update := <-tb.updates:
		t.Fatalf("%s: got an update, want none: %v", what, update)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestTabSync_PeerFollows(t *testing.T) {
	a, b := twoTabs(t, &tabSyncController{})

	a.send(t, "increment", nil)
	assertTreeContains(t, a.next(t, "tab A's own update"), "count-1", "tab A")
	assertTreeContains(t, b.next(t, "tab B's sync"), "count-1", "tab B")
}

func TestTabSync_UntaggedFieldStaysLocal(t *testing.T) {
	t.Parallel()
	a, b := twoTabs(t, &tabSyncController{})

	b.send(t, "setDraft", map[string]interface{}{"draft": "mine"})
	assertTreeContains(t, b.next(t, "tab B's draft"), "draft-mine", "tab B")
	a.expectNothing(t, "a draft is not a persist field")

	a.send(t, "increment", nil)
	a.next(t, "tab A's own update")
	b.next(t, "tab B's sync")

	b.send(t, "setDraft", map[string]interface{}{"draft": "mine too"})
	assertTreeContains(t, b.next(t, "tab B's second draft"), "draft-mine too", "tab B")
	a.send(t, "setDraft", map[string]interface{}{"draft": "theirs"})
	assertTreeContains(t, a.next(t, "tab A's draft"), "draft-theirs", "tab A")
	b.expectNothing(t, "tab B keeps its own draft")
}

func TestTabSync_MountRunsOnPeer(t *testing.T) {
	a, b := twoTabs(t, &tabSyncController{})

	a.send(t, "increment", nil)
	a.next(t, "tab A's own update")
	assertTreeContains(t, b.next(t, "tab B's sync"), "items-for-1", "tab B")
}

func TestTabSync_NoChangeNoSync(t *testing.T) {
	t.Parallel()
	controller := &tabSyncController{}
	a, b := twoTabs(t, controller)
	mounts := controller.mounts.Load()

	a.send(t, "setDraft", map[string]interface{}{"draft": "x"})
	a.next(t, "tab A's own update")
	b.expectNothing(t, "no sync field changed")

	if extra := controller.mounts.Load() - mounts; extra != 0 {
		t.Errorf("Mount ran %d more times, want 0", extra)
	}
}

func TestTabSync_OneHop(t *testing.T) {
	t.Parallel()
	srv := newTabSyncServer(t, &tabSyncController{})
	a, b, c := openTab(t, srv, "/", "g1"), openTab(t, srv, "/", "g1"), openTab(t, srv, "/", "g1")

	a.send(t, "increment", nil)
	a.next(t, "tab A's own update")
	b.next(t, "tab B's sync")
	c.next(t, "tab C's sync")
	a.expectNothing(t, "the sync does not come back to tab A")
	b.expectNothing(t, "tab B gets one update")
	c.expectNothing(t, "tab C gets one update")
}

func TestTabSync_HTTPPostReachesTab(t *testing.T) {
	srv := newTabSyncServer(t, &tabSyncController{})
	b := openTab(t, srv, "/", "g1")

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/", strings.NewReader(url.Values{"increment": {""}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Group", "g1")
	req.Header.Set("Origin", srv.URL)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		t.Fatalf("POST status %d", resp.StatusCode)
	}
	assertTreeContains(t, b.next(t, "the sync after a form POST"), "count-1", "tab B")
}

func TestTabSync_OtherSessionAndPath(t *testing.T) {
	t.Parallel()
	srv := newTabSyncServer(t, &tabSyncController{})
	a := openTab(t, srv, "/", "g1")
	sameSession := openTab(t, srv, "/", "g1")
	otherSession := openTab(t, srv, "/", "g2")
	otherPath := openTab(t, srv, "/other", "g1")

	a.send(t, "increment", nil)
	a.next(t, "tab A's own update")
	sameSession.next(t, "the sync in the same session and path")
	otherSession.expectNothing(t, "a tab of another session")
	otherPath.expectNothing(t, "a tab on another path")
}

// A field tagged only lvt:"persist" survives a reload and stays in its tab.
func TestTabSync_PersistOnlyStaysLocal(t *testing.T) {
	t.Parallel()
	controller := &tabSyncController{}
	srv := newTabSyncServer(t, controller)
	a, b := openTab(t, srv, "/", "g1"), openTab(t, srv, "/", "g1")
	mounts := controller.mounts.Load()

	a.send(t, "setSearch", map[string]interface{}{"search": "milk"})
	assertTreeContains(t, a.next(t, "tab A's own update"), "search-milk", "tab A")
	b.expectNothing(t, "the search has no sync word")
	if extra := controller.mounts.Load() - mounts; extra != 0 {
		t.Errorf("Mount ran %d more times, want 0", extra)
	}

	assertTreeContains(t, openTab(t, srv, "/", "g1").first, "search-milk", "a tab opened later")
}

// A tab that follows one field keeps its own value of the persist fields that
// do not sync, on its page and in the state its next action starts from.
func TestTabSync_PeerKeepsItsPersistFields(t *testing.T) {
	a, b := twoTabs(t, &tabSyncController{})

	b.send(t, "setSearch", map[string]interface{}{"search": "bread"})
	b.next(t, "tab B's own update")

	a.send(t, "searchAndIncrement", map[string]interface{}{"search": "milk"})
	a.next(t, "tab A's own update")
	update := b.next(t, "tab B's sync")
	assertTreeContains(t, update, "count-1", "tab B")
	if raw, _ := json.Marshal(update); strings.Contains(string(raw), "milk") {
		t.Errorf("tab B took tab A's search: %s", raw)
	}

	b.send(t, "searchAndIncrement", map[string]interface{}{"search": "bread!"})
	update = b.next(t, "tab B's second update")
	assertTreeContains(t, update, "count-2", "tab B")
	assertTreeContains(t, update, "search-bread!", "tab B")
}

// An app with no sync field sends nothing, whatever its tabs change.
// A tab that follows a sync does not take the other fields, so it also does not write its
// old value of them.
func TestTabSync_FieldsOfOneTabGoTogether(t *testing.T) {
	store := NewMemorySessionStore()
	srv := newTabSyncServer(t, &tabSyncController{}, WithSessionStore(store))
	a, b := openTab(t, srv, "/", "g1"), openTab(t, srv, "/", "g1")
	a.send(t, "setSearch", map[string]any{"search": "of-a"})
	a.next(t, "setSearch of a")
	a.send(t, "increment", nil)
	a.next(t, "increment of a")
	b.next(t, "the sync")
	b.send(t, "increment", nil)
	b.next(t, "increment of b")
	if raw := rawFields(t, inStore(t, store, "/").data); string(raw["Search"]) != `""` || string(raw["Count"]) != "2" {
		t.Errorf("the store has %s", raw)
	}
}

// Mount of an HTTP request changed a sync field, and the action did not. The other tabs do
// not have to run Mount.
func TestTabSync_ChangeOfMountOverHTTP(t *testing.T) {
	c := &tabSyncController{}
	srv := newTabSyncServer(t, c)
	a := openTab(t, srv, "/", "g1")
	h := srv.Config.Handler.(*liveHandler)
	_, known, _, _ := h.loadFields(t.Context(), "/")
	mounts := c.mounts.Load()
	p := &livePage{connState: &connState{groupID: "g1", state: tabSyncState{Count: 5}, known: known}, path: "/"}
	h.beginTabSync(p).persist(t.Context())
	a.send(t, "setDraft", map[string]any{"draft": "x"})
	a.next(t, "setDraft")
	if got := c.mounts.Load() - mounts; got != 0 {
		t.Errorf("Mount ran %d times", got)
	}
}

func TestTabSync_NoSyncField(t *testing.T) {
	type persistOnly struct {
		Count int `lvt:"persist"`
	}
	if AsState(&persistOnly{}).(persistableState).HasSyncFields() {
		t.Error("a field without the sync word counts as a sync field")
	}
}

// encodeCounter counts how often the library encodes it.
type encodeCounter struct{ N int }

var encodes atomic.Int32

func (e encodeCounter) MarshalJSON() ([]byte, error) {
	encodes.Add(1)
	return json.Marshal(e.N)
}

func (e *encodeCounter) UnmarshalJSON(data []byte) error { return json.Unmarshal(data, &e.N) }

type encodeState struct {
	Count encodeCounter `lvt:"persist,sync"`
	Rows  encodeCounter `lvt:"persist"`
}

type encodeController struct{}

func (encodeController) Increment(s encodeState, _ *Context) (encodeState, error) {
	s.Count.N++
	return s, nil
}

// An action encodes each saved field once: the same bytes go to the store and
// tell whether a field that the other tabs follow changed.
func TestTabSync_ActionEncodesOnce(t *testing.T) {
	srv, _ := setupTopicServer(t, encodeController{}, AsState(&encodeState{}),
		`<div>{{printf "count-%d" .Count.N}}</div>`, WithAuthenticator(headerGroupAuth{}))
	defer srv.Close()
	a := openTab(t, srv, "/", "g1")
	openTab(t, srv, "/other", "g1") // a listener on another path, which does not follow
	a.send(t, "increment", nil)
	a.next(t, "the first update") // the first action also encodes the state before it

	before := encodes.Load()
	a.send(t, "increment", nil)
	assertTreeContains(t, a.next(t, "the second update"), "count-2", "tab A")
	if got := encodes.Load() - before; got != 2 {
		t.Errorf("the action encoded %d fields, want 2: each of the two saved fields once", got)
	}
}

// What the store holds is plain JSON, whatever the field names are.
func TestEncodePersistFields(t *testing.T) {
	type named struct {
		Quoted string `json:"a<b" lvt:"persist"`
		Page   int    `json:"page,omitempty" lvt:"persist,sync"`
		Draft  string
	}
	data, err := encodedPersistFields(AsState(&named{}).(persistableState), &named{Quoted: "<x>", Page: 2, Draft: "d"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	if want := (map[string]any{"a<b": "<x>", "page": 2.0}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// tabSyncPublishController also keeps its tabs in step by hand, as apps did
// before tab sync.
type tabSyncPublishController struct{}

func (c *tabSyncPublishController) Mount(s tabSyncState, ctx *Context) (tabSyncState, error) {
	return s, ctx.Subscribe(ctx.SelfTopic())
}

func (c *tabSyncPublishController) Increment(s tabSyncState, ctx *Context) (tabSyncState, error) {
	s.Count++
	return s, ctx.Publish(ctx.SelfTopic(), "Sync", map[string]interface{}{"count": s.Count})
}

func (c *tabSyncPublishController) Sync(s tabSyncState, ctx *Context) (tabSyncState, error) {
	s.Count = ctx.GetInt("count")
	return s, nil
}

// ownLogs is logs without the lines that servers of earlier tests write: a server with a shared
// store writes to it again 30 s after a broken connection, see brokenTabTime. The test must use
// the memory store, whose server never writes such a line.
func ownLogs(logs string) string {
	var own strings.Builder
	for line := range strings.Lines(logs) {
		if !strings.Contains(line, "Failed to store which page is open") {
			own.WriteString(line)
		}
	}
	return own.String()
}

func TestTabSync_WithExplicitPublish(t *testing.T) {
	var logs syncBuffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	a, b := twoTabs(t, &tabSyncPublishController{})

	for want := 1; want <= 3; want++ {
		a.send(t, "increment", nil)
		assertTreeContains(t, a.next(t, "tab A's own update"), fmt.Sprintf("count-%d", want), "tab A")
		// Tab B gets the app's Sync and the handler's sync. The second changes
		// nothing, so it can arrive as an update with no tree, or not at all.
		assertTreeContains(t, b.next(t, "tab B's update"), fmt.Sprintf("count-%d", want), "tab B")
		for more := true; more; {
			select {
			case <-b.updates:
			case <-time.After(300 * time.Millisecond):
				more = false
			}
		}
	}
	a.expectNothing(t, "tab A gets nothing back")
	if out := ownLogs(logs.String()); out != "" {
		t.Errorf("the server logged at WARN or above:\n%s", out)
	}
}

// countingStore counts the writes to a session store.
type countingStore struct {
	SessionStore
	sets   atomic.Int32
	fields atomic.Int32 // the part of sets without the record of the open tabs
}

func (c *countingStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	saved, err := c.SessionStore.Set(ctx, session, page, data, old, new)
	if saved {
		c.sets.Add(1)
		if page != openedPageName {
			c.fields.Add(1)
		}
	}
	return saved, err
}

// A tab that follows must not write the fields it just read back to the
// store: that write can land after a newer one and put the old value back.
func TestTabSync_FollowerDoesNotWriteBack(t *testing.T) {
	store := &countingStore{SessionStore: NewMemorySessionStore()}
	a, b := twoTabs(t, &tabSyncController{}, WithSessionStore(store))
	// The store now holds tab B's search, which tab A does not have.
	b.send(t, "setSearch", map[string]interface{}{"search": "bread"})
	b.next(t, "tab B's own update")
	before := store.fields.Load()

	a.send(t, "increment", nil)
	a.next(t, "tab A's own update")
	assertTreeContains(t, b.next(t, "tab B's sync"), "count-1", "tab B")

	if got := store.fields.Load() - before; got != 1 {
		t.Errorf("one action made %d store writes, want 1", got)
	}
}

// failingStore refuses every write while fail is set.
type failingStore struct {
	SessionStore
	fail atomic.Bool
}

func (f *failingStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	if f.fail.Load() {
		return false, errors.New("store is down")
	}
	return f.SessionStore.Set(ctx, session, page, data, old, new)
}

// After a failed save the store holds an older value. The other tabs must not
// be told to take it.
func TestTabSync_FailedSaveSendsNoSync(t *testing.T) {
	t.Parallel()
	store := &failingStore{SessionStore: NewMemorySessionStore()}
	a, b := twoTabs(t, &tabSyncController{}, WithSessionStore(store))

	a.send(t, "increment", nil)
	a.next(t, "tab A's first update")
	b.next(t, "tab B's first sync")

	store.fail.Store(true)
	b.send(t, "increment", nil)
	assertTreeContains(t, b.next(t, "tab B's own update"), "count-2", "tab B")
	a.expectNothing(t, "tab B's save failed")
	a.send(t, "increment", nil)
	assertTreeContains(t, a.next(t, "tab A's own update"), "count-2", "tab A")
	b.expectNothing(t, "tab A's save failed, and tab B holds a newer value than the store")

	store.fail.Store(false)
	a.send(t, "increment", nil)
	assertTreeContains(t, a.next(t, "tab A's update after the store is back"), "count-3", "tab A")
	assertTreeContains(t, b.next(t, "tab B's sync after the store is back"), "count-3", "tab B")
}

// tabSyncFailingMount fails the next Mount when fail is set.
type tabSyncFailingMount struct {
	tabSyncController
	fail atomic.Bool
}

func (c *tabSyncFailingMount) Mount(s tabSyncState, ctx *Context) (tabSyncState, error) {
	if c.fail.CompareAndSwap(true, false) {
		return s, errors.New("database is down")
	}
	return c.tabSyncController.Mount(s, ctx)
}

// A tab whose Mount fails during a sync still holds the stored fields, so its
// next action builds on them and does not undo the other tab's change.
func TestTabSync_FailedMountKeepsStoredFields(t *testing.T) {
	t.Parallel()
	controller := &tabSyncFailingMount{}
	a, b := twoTabs(t, controller)

	controller.fail.Store(true)
	a.send(t, "increment", nil)
	a.next(t, "tab A's own update")
	b.expectNothing(t, "tab B's Mount failed")

	b.send(t, "increment", nil)
	assertTreeContains(t, b.next(t, "tab B's own update"), "count-2", "tab B")
	assertTreeContains(t, a.next(t, "tab A's sync"), "count-2", "tab A")
}

// An older client can open the WebSocket on a different address than the page. Such a tab
// belongs to the page that the browser opened, so it follows the other tabs of this page.
func TestTabSync_OtherAddress(t *testing.T) {
	srv := newTabSyncServer(t, &tabSyncController{})
	openPage(t, srv.URL+"/page")
	a, b := openTab(t, srv, "/live", "g1"), openTab(t, srv, "/page", "g1")
	b.do(t, "increment", "", nil)
	assertTreeContains(t, a.next(t, "the tab with the other address"), "count-1", "the tab with the other address")
	a.do(t, "increment", "", nil)
	assertTreeContains(t, b.next(t, "the tab of the page"), "count-2", "the tab of the page")
}

func TestTabSync_ReservedAction(t *testing.T) {
	if err := validatePublishAction(actionSync); err == nil {
		t.Error("Publish accepted the reserved sync action")
	}
}

func TestMergeSyncFields(t *testing.T) {
	type merged struct {
		Count  int            `lvt:"persist,sync"`
		Tags   map[string]int `lvt:"persist,sync"`
		Search string         `lvt:"persist"`
		Draft  string
	}
	state := AsState(&merged{}).(persistableState)
	current := merged{Count: 1, Tags: map[string]int{"old": 1}, Search: "bread", Draft: "mine"}

	got, err := state.MergeFields(current, rawFields(t, []byte(`{"Count":7,"Tags":{"new":2},"Search":"milk"}`)), isSync)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	m := got.(merged)
	if m.Count != 7 || m.Search != "bread" || m.Draft != "mine" || len(m.Tags) != 1 || m.Tags["new"] != 2 {
		t.Errorf("merged = %+v, want Count 7, Tags {new:2}, Search bread, Draft mine", m)
	}
	if len(current.Tags) != 1 || current.Tags["old"] != 1 {
		t.Errorf("the merge changed the state it started from: %+v", current)
	}

	got, err = state.MergeFields(current, rawFields(t, []byte(`{"Count":7,"Tags":null}`)), isSync)
	if err != nil {
		t.Fatalf("merge of a null field: %v", err)
	}
	if m := got.(merged); m.Tags != nil {
		t.Errorf("Tags = %v after a stored null, want nil", m.Tags)
	}

	for _, bad := range []interface{}{nil, (*merged)(nil), "not the state"} {
		if _, err := state.MergeFields(bad, rawFields(t, []byte(`{"Count":7}`)), isSync); err == nil {
			t.Errorf("merge into %T returned no error", bad)
		}
	}
}

// During a deployment, an older version writes a value without a path and sends the sync.
func TestTabSync_OldForm(t *testing.T) {
	store, _ := newRedisStore(t)
	srv := newTabSyncServer(t, &tabSyncController{}, WithSessionStore(store))
	a := openTab(t, srv, "/", "g1")
	releasedWrite(t, store, `{"Count":7,"Search":"milk"}`)
	h := srv.Config.Handler.(*liveHandler)
	enqueueSync(h.registry.GetByGroupExcept("g1", nil), "", "/")
	assertTreeContains(t, a.next(t, "the sync"), "count-7", "the tab")
}

func isSync(f persistFieldInfo) bool { return f.sync }
