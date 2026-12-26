package livetemplate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type storedState struct {
	Saved int            `lvt:"persist"`
	Note  string         `json:"note" lvt:"persist"`
	Tags  map[string]int `lvt:"persist"`
	Text  string
}

const storedTemplate = `<p>saved-{{.Saved}} note-{{.Note}} tags-{{len .Tags}} text-{{.Text}}</p>`

// storedController starts with Saved 10, which AsState also gives a fresh page.
type storedController struct {
	inside  chan struct{} // Slow actions say here that they run
	release chan struct{}
	store   SessionStore // for SignOut
}

func (storedController) Save(s storedState, ctx *Context) (storedState, error) {
	s.Saved = ctx.GetInt("n")
	return s, nil
}

func (storedController) SetNote(s storedState, ctx *Context) (storedState, error) {
	s.Note = ctx.GetString("note")
	return s, nil
}

func (storedController) SetText(s storedState, ctx *Context) (storedState, error) {
	s.Text = ctx.GetString("text")
	return s, nil
}

func (storedController) Tag(s storedState, _ *Context) (storedState, error) {
	s.Tags = map[string]int{"a": 1}
	return s, nil
}

func (storedController) SetTags(s storedState, ctx *Context) (storedState, error) {
	s.Tags = map[string]int{}
	for _, tag := range strings.Split(ctx.GetString("tags"), ",") {
		s.Tags[tag] = 1
	}
	return s, nil
}

// SignOut does what the docs say about the end of a session.
func (c storedController) SignOut(_ storedState, ctx *Context) (storedState, error) {
	c.store.Delete(ctx, ctx.GroupID())
	return storedState{Text: "bye"}, nil
}

func (storedController) Clear(s storedState, _ *Context) (storedState, error) {
	s.Saved, s.Note, s.Tags = 0, "", nil
	return s, nil
}

func (c storedController) SlowSave(s storedState, ctx *Context) (storedState, error) {
	c.inside <- struct{}{}
	<-c.release
	return c.Save(s, ctx)
}

func (c storedController) SlowNote(s storedState, ctx *Context) (storedState, error) {
	c.inside <- struct{}{}
	<-c.release
	return c.SetNote(s, ctx)
}

// looseStore is a store of an app that keeps JSON and not bytes, as a database can. It
// gives new memory with other spaces and another order of the keys.
type looseStore struct{ SessionStore }

func (l looseStore) Get(ctx context.Context, groupID string) any {
	data, ok := l.SessionStore.Get(ctx, groupID).([]byte)
	if !ok {
		return nil
	}
	return looseJSON(data)
}

func looseJSON(data []byte) []byte {
	var object map[string]any
	if json.Unmarshal(data, &object) != nil {
		return data
	}
	loose, _ := json.MarshalIndent(object, "", "  ")
	return loose
}

func newRedisStore(t *testing.T, opts ...RedisSessionStoreOption) (*RedisSessionStore, *miniredis.Miniredis) {
	mr := miniredis.RunT(t)
	return redisStoreWith(t, redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1}), opts...), mr
}

// redisStoreWith needs all settings now, because the store has a worker that reads them.
func redisStoreWith(t *testing.T, client redis.UniversalClient, opts ...RedisSessionStoreOption) *RedisSessionStore {
	store := NewRedisSessionStore(client, append([]RedisSessionStoreOption{WithRetryDelay(time.Millisecond)}, opts...)...)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// withEachStore runs a test with the built-in stores and with one of an app.
func withEachStore(t *testing.T, test func(t *testing.T, store SessionStore)) {
	t.Run("memory", func(t *testing.T) { test(t, NewMemorySessionStore()) })
	t.Run("redis", func(t *testing.T) {
		store, _ := newRedisStore(t)
		test(t, store)
	})
	t.Run("app", func(t *testing.T) { test(t, looseStore{NewMemorySessionStore()}) })
}

func storedServer(t *testing.T, store SessionStore) *httptest.Server {
	t.Helper()
	srv, _ := setupTopicServer(t, storedController{store: store}, AsState(&storedState{Saved: 10}), storedTemplate,
		WithAuthenticator(headerGroupAuth{}), WithSessionStore(store))
	t.Cleanup(srv.Close)
	return srv
}

func request(t *testing.T, method, address, accept string, form url.Values) string {
	t.Helper()
	req, _ := http.NewRequest(method, address, strings.NewReader(form.Encode()))
	req.Header.Set("X-Group", "g1")
	req.Header.Set("Accept", accept)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Error(err)
		return ""
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 400 {
		t.Errorf("%s %s: status %d: %s", method, address, res.StatusCode, body)
	}
	return string(body)
}

// openPage opens a page and gives its text, for example "saved-1 note-x tags-0 text-".
func openPage(t *testing.T, address string) string {
	t.Helper()
	_, text, _ := strings.Cut(request(t, http.MethodGet, address, "text/html", nil), "<p>")
	text, _, _ = strings.Cut(text, "</p>")
	return text
}

func sendForm(t *testing.T, address, action, name, value string) {
	t.Helper()
	request(t, http.MethodPost, address, "application/json", url.Values{"lvt-action": {action}, name: {value}})
}

func (tb *tab) do(t *testing.T, action, name string, value any) {
	t.Helper()
	tb.send(t, action, map[string]any{name: value})
	tb.next(t, action)
}

func wantPage(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("the page has %q, want %q", got, want)
	}
}

func TestM5OldValueOfAnotherTab(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		a, b := openTab(t, srv, "/", "g1"), openTab(t, srv, "/", "g1")
		a.do(t, "save", "n", 1)
		b.do(t, "setText", "text", "x")
		wantPage(t, openPage(t, srv.URL), "saved-1 note- tags-0 text-")
		b.do(t, "setNote", "note", "b")
		wantPage(t, openPage(t, srv.URL), "saved-1 note-b tags-0 text-")
		// The value now has a field that is older in tab B, and tab B saves two times.
		b.do(t, "setNote", "note", "bb")
		wantPage(t, openPage(t, srv.URL), "saved-1 note-bb tags-0 text-")
		a.do(t, "tag", "", nil)
		wantPage(t, openPage(t, srv.URL), "saved-1 note-bb tags-1 text-")
	})
}

func TestM5OtherPathDropsStoredFields(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		openPage(t, srv.URL+"/a")
		sendForm(t, srv.URL+"/a", "save", "n", "1")
		wantPage(t, openPage(t, srv.URL+"/b"), "saved-10 note- tags-0 text-")
		sendForm(t, srv.URL+"/b", "setNote", "note", "b")
		wantPage(t, openPage(t, srv.URL+"/a/"), "saved-1 note- tags-0 text-")
		b := openTab(t, srv, "/b", "g1")
		assertTreeContains(t, b.first, "b", "the WebSocket of /b")
		b.do(t, "save", "n", 2)
		wantPage(t, openPage(t, srv.URL+"/a"), "saved-1 note- tags-0 text-")
		wantPage(t, openPage(t, srv.URL+"/b"), "saved-2 note-b tags-0 text-")

		store.Delete(t.Context(), "g1")
		for _, path := range []string{"/a", "/b"} {
			wantPage(t, openPage(t, srv.URL+path), "saved-10 note- tags-0 text-")
		}
	})
}

// A store can give the JSON of a map in a different form. This is no change of the tab.
func TestStoredFields_FormOfAMap(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		counting := &countingStore{SessionStore: store}
		srv := storedServer(t, counting)
		h := srv.Config.Handler.(*liveHandler)
		openPage(t, srv.URL)
		sendForm(t, srv.URL, "setTags", "tags", "b,a")
		sets := counting.sets.Load()
		sendForm(t, srv.URL, "setText", "text", "x")
		openPage(t, srv.URL)
		if got := counting.sets.Load() - sets; got != 0 {
			t.Errorf("%d writes without a change", got)
		}

		b := openTab(t, srv, "/", "g1")
		sendForm(t, srv.URL, "setTags", "tags", "b,a,c")
		b.do(t, "setNote", "note", "x")
		wantPage(t, openPage(t, srv.URL), "saved-10 note-x tags-3 text-")
		b.do(t, "setNote", "note", "y")
		wantPage(t, openPage(t, srv.URL), "saved-10 note-y tags-3 text-")

		// The same for a tab that follows a sync: it takes only the sync fields.
		state, known, _, _ := h.loadFields(t.Context(), "g1", "/", readByLive)
		connSt := &connState{groupID: "g1", state: state, known: known}
		sendForm(t, srv.URL, "setTags", "tags", "d")
		if !h.syncFromStore(connSt) || !h.saveFields(t.Context(), connSt) {
			t.Fatal("no sync")
		}
		next := connSt.state.(storedState)
		next.Note = "z"
		connSt.state = next
		h.saveFields(t.Context(), connSt)
		wantPage(t, openPage(t, srv.URL), "saved-10 note-z tags-1 text-")
	})
}

// slowReads gives a different request time to come between a read and a write.
type slowReads struct{ SessionStore }

func (s slowReads) Get(ctx context.Context, groupID string) any {
	defer time.Sleep(20 * time.Millisecond)
	return s.SessionStore.Get(ctx, groupID)
}

// Two requests that change different fields run at the same moment.
func TestTwoPostsKeepBothFields(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		c := storedController{inside: make(chan struct{}), release: make(chan struct{})}
		srv, _ := setupTopicServer(t, c, AsState(&storedState{}), storedTemplate,
			WithAuthenticator(headerGroupAuth{}), WithSessionStore(slowReads{store}))
		defer srv.Close()
		openPage(t, srv.URL)
		done := make(chan struct{})
		go func() { sendForm(t, srv.URL, "slowSave", "n", "1"); done <- struct{}{} }()
		go func() { sendForm(t, srv.URL, "slowNote", "note", "x"); done <- struct{}{} }()
		<-c.inside
		<-c.inside
		close(c.release)
		<-done
		<-done
		wantPage(t, openPage(t, srv.URL), "saved-1 note-x tags-0 text-")
	})
}

// A value without a path is from an older version or from the app. The first path that
// reads it takes it, also if this is a WebSocket after an update of the server.
func TestStoredFields_OldForm(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		old := []byte(`{"Saved":3,"note":"old","Tags":null}`)
		_ = store.Set(t.Context(), "g1", old)
		wantPage(t, openPage(t, srv.URL+"/a"), "saved-3 note-old tags-0 text-")
		wantPage(t, openPage(t, srv.URL+"/b"), "saved-10 note- tags-0 text-")
		wantPage(t, openPage(t, srv.URL+"/a"), "saved-3 note-old tags-0 text-")

		_ = store.Set(t.Context(), "g1", old)
		assertTreeContains(t, openTab(t, srv, "/a", "g1").first, "old", "the first WebSocket")
		wantPage(t, openPage(t, srv.URL+"/b"), "saved-10 note- tags-0 text-")
		wantPage(t, openPage(t, srv.URL+"/a"), "saved-3 note-old tags-0 text-")

		_ = store.Set(t.Context(), "g1", old)
		sendForm(t, srv.URL+"/a", "save", "n", "5")
		wantPage(t, openPage(t, srv.URL+"/b"), "saved-10 note- tags-0 text-")
		wantPage(t, openPage(t, srv.URL+"/a"), "saved-5 note-old tags-0 text-")

		// A form without JavaScript does not say which page it is on.
		_ = store.Set(t.Context(), "g1", old)
		request(t, http.MethodPost, srv.URL+"/a/save", "text/html", url.Values{"lvt-action": {"save"}, "n": {"4"}})
		wantPage(t, openPage(t, srv.URL+"/a"), "saved-4 note-old tags-0 text-")
	})
}

// releasedRead is InjectPersistFields of v0.39.12 without the setting of the fields: an
// older server reads the names that it knows from one object.
func releasedRead(t *testing.T, data []byte) (s storedState) {
	t.Helper()
	raw := rawFields(t, data)
	for name, field := range map[string]any{"Saved": &s.Saved, "note": &s.Note, "Tags": &s.Tags} {
		if value := raw[name]; len(value) > 0 {
			if err := json.Unmarshal(value, field); err != nil {
				t.Fatal(err)
			}
		}
	}
	return s
}

func TestStoredFields_StepBack(t *testing.T) {
	store := NewMemorySessionStore()
	srv := storedServer(t, store)
	for i, path := range []string{"/a", "/b"} {
		openPage(t, srv.URL+path)
		sendForm(t, srv.URL+path, "save", "n", fmt.Sprint(i+1))
	}
	if got := releasedRead(t, store.Get(t.Context(), "g1").([]byte)); got.Saved != 2 {
		t.Errorf("v0.39.12 reads %+v, want the fields of the page that was used last", got)
	}
}

func TestStoredFields_Clear(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		a := openTab(t, srv, "/", "g1")
		a.do(t, "setNote", "note", "x")
		a.do(t, "tag", "", nil)
		a.do(t, "clear", "", nil)
		wantPage(t, openPage(t, srv.URL), "saved-0 note- tags-0 text-")
		openTab(t, srv, "/", "g1").do(t, "setNote", "note", "y")
		wantPage(t, openPage(t, srv.URL), "saved-0 note-y tags-0 text-")
	})
}

// An action ends the session: no path has a field of the user after it.
func TestStoredFields_SignOut(t *testing.T) {
	for _, over := range []string{"WebSocket", "HTTP"} {
		t.Run(over, func(t *testing.T) {
			withEachStore(t, func(t *testing.T, store SessionStore) {
				srv := storedServer(t, store)
				for _, path := range []string{"/a", "/b"} {
					openPage(t, srv.URL+path)
					sendForm(t, srv.URL+path, "setNote", "note", "secret")
				}
				if over == "HTTP" {
					sendForm(t, srv.URL+"/b", "signOut", "", "")
				} else {
					openTab(t, srv, "/b", "g1").do(t, "signOut", "", nil)
				}
				if data, _ := store.Get(t.Context(), "g1").([]byte); strings.Contains(string(data), "secret") {
					t.Errorf("the store has %s", data)
				}
				wantPage(t, openPage(t, srv.URL+"/a"), "saved-10 note- tags-0 text-")
				wantPage(t, openPage(t, srv.URL+"/b"), "saved-0 note- tags-0 text-")
			})
		})
	}
}

// The store lost the session while a tab was open. The tab has all its fields.
func TestStoredFields_LostSession(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		a := openTab(t, srv, "/", "g1")
		a.do(t, "save", "n", 1)
		store.Delete(t.Context(), "g1")
		a.do(t, "setNote", "note", "x")
		wantPage(t, openPage(t, srv.URL), "saved-1 note-x tags-0 text-")
	})
}

type renamedState struct {
	Saved string `lvt:"persist"` // it was a number
	Note  string `json:"note" lvt:"persist"`
}

type renamedController struct{}

func (renamedController) SetNote(s renamedState, ctx *Context) (renamedState, error) {
	s.Note = ctx.GetString("note")
	return s, nil
}

// After a change of the type of a field, a page starts with fresh fields, as before, and
// the next save replaces the bad one.
func TestStoredFields_TypeOfAFieldChanged(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		openPage(t, srv.URL)
		sendForm(t, srv.URL, "save", "n", "1")
		openPage(t, srv.URL+"/other")

		next, _ := setupTopicServer(t, renamedController{}, AsState(&renamedState{Saved: "new"}), `<p>{{.Saved}} {{.Note}}</p>`,
			WithAuthenticator(headerGroupAuth{}), WithSessionStore(store))
		defer next.Close()
		sendForm(t, next.URL, "setNote", "note", "x")
		wantPage(t, openPage(t, next.URL), "new x")
		wantPage(t, openPage(t, srv.URL+"/other"), "saved-10 note- tags-0 text-")
	})
}

// A field that this version does not know stays: during an update, two versions of the app
// run at the same time.
func TestStoredFields_UnknownField(t *testing.T) {
	store := NewMemorySessionStore()
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	v, err := parseStored(store.Get(t.Context(), "g1").([]byte))
	if err != nil {
		t.Fatal(err)
	}
	page := v.storedPage
	page.fields = append(slices.Clone(page.fields[:len(page.fields)-1]), `,"New":[1]}`...)
	v.put(page, time.Now())
	_ = store.Set(t.Context(), "g1", v.bytes())
	sendForm(t, srv.URL, "save", "n", "1")
	a := openTab(t, srv, "/", "g1")
	a.do(t, "setNote", "note", "x")
	a.do(t, "setNote", "note", "y")
	raw := rawFields(t, store.Get(t.Context(), "g1").([]byte))
	if string(raw["New"]) != "[1]" || string(raw["note"]) != `"y"` || string(raw["Saved"]) != "1" {
		t.Errorf("the store has %s", raw)
	}
}

// The server started again, and its store is empty. Each tab keeps its own fields.
func TestStoredFields_TabsAfterRestart(t *testing.T) {
	srv := storedServer(t, NewMemorySessionStore())
	a := openTab(t, srv, "/a", "g1")
	a.do(t, "setNote", "note", "of-a")
	b := openTab(t, srv, "/b", "g1")
	if raw, _ := json.Marshal(b.first); strings.Contains(string(raw), "of-a") {
		t.Errorf("tab /b has the fields of /a: %s", raw)
	}
	b.do(t, "setNote", "note", "of-b")
	wantPage(t, openPage(t, srv.URL+"/a"), "saved-10 note-of-a tags-0 text-")
	wantPage(t, openPage(t, srv.URL+"/b"), "saved-10 note-of-b tags-0 text-")
}

// The option wsUrl of the client gives the WebSocket a different address than the page, and
// a form can have its own address too. Both use the fields of the page that was opened last.
func TestStoredFields_OtherAddress(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		openPage(t, srv.URL+"/page")
		sendForm(t, srv.URL+"/page", "save", "n", "1")
		ws := openTab(t, srv, "/live", "g1")
		assertTreeContains(t, ws.first, "1", "the WebSocket")
		ws.do(t, "setNote", "note", "live")
		wantPage(t, openPage(t, srv.URL+"/page"), "saved-1 note-live tags-0 text-")

		request(t, http.MethodPost, srv.URL+"/page/save", "text/html", url.Values{"lvt-action": {"save"}, "n": {"2"}})
		wantPage(t, openPage(t, srv.URL+"/page"), "saved-2 note-live tags-0 text-")

		wantPage(t, openPage(t, srv.URL+"/favicon.ico"), "saved-2 note-live tags-0 text-")
		openPage(t, srv.URL+"/next")
		openTab(t, srv, "/live", "g1").do(t, "setNote", "note", "next")
		wantPage(t, openPage(t, srv.URL+"/next"), "saved-10 note-next tags-0 text-")
		wantPage(t, openPage(t, srv.URL+"/page"), "saved-2 note-live tags-0 text-")
	})
}

// A file such as /favicon.ico is no page, so it gets no stored fields.
func TestStoredFields_Asset(t *testing.T) {
	store := NewMemorySessionStore()
	srv := storedServer(t, store)
	openPage(t, srv.URL+"/favicon.ico")
	if got := store.Get(t.Context(), "g1"); got != nil {
		t.Errorf("the store has %s", got)
	}
}

// Two handlers with one store and one session have their own fields on the same path.
func TestStoredFields_TwoHandlers(t *testing.T) {
	store := NewMemorySessionStore()
	var servers []*httptest.Server
	for _, name := range []string{"one", "two"} {
		h := Must(New(name, WithParseText(storedTemplate), WithAuthenticator(headerGroupAuth{}), WithSessionStore(store))).
			Handle(storedController{}, AsState(&storedState{}))
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		servers = append(servers, srv)
		openPage(t, srv.URL)
		sendForm(t, srv.URL, "setNote", "note", name)
	}
	wantPage(t, openPage(t, servers[0].URL), "saved-0 note-one tags-0 text-")
	openPage(t, servers[1].URL)
	sendForm(t, servers[1].URL, "setNote", "note", "two")
	ws := openTab(t, servers[0], "/live", "g1")
	assertTreeContains(t, ws.first, "one", "the WebSocket of the first handler")
}

func TestStoredFields_Limits(t *testing.T) {
	store := NewMemorySessionStore()
	srv := storedServer(t, store)
	size := func() int { return len(store.Get(t.Context(), "g1").([]byte)) }

	// Small pages: the ones that were not used for the longest time go first.
	for i := range maxStoredPages + 5 {
		path := fmt.Sprintf("%s/%d", srv.URL, i)
		openPage(t, path)
		sendForm(t, path, "save", "n", fmt.Sprint(i))
		openPage(t, srv.URL+"/0") // in use all the time
	}
	last := maxStoredPages + 4
	wantPage(t, openPage(t, srv.URL+"/0"), "saved-0 note- tags-0 text-")
	wantPage(t, openPage(t, fmt.Sprintf("%s/%d", srv.URL, last)), fmt.Sprintf("saved-%d note- tags-0 text-", last))
	// A tab of a page that lost its fields starts fresh, and does not take a different page.
	first := openTab(t, srv, "/1", "g1").first
	assertTreeContains(t, first, "10", "the tab of /1")
	wantPage(t, openPage(t, srv.URL+"/1"), "saved-10 note- tags-0 text-")
	for i := range maxStoredPaths + 5 {
		openPage(t, fmt.Sprintf("%s/many/%d", srv.URL, i))
	}
	if limit := maxStoredPaths * 75; size() > limit {
		t.Errorf("%d paths take %d bytes, want at most %d", maxStoredPaths+5, size(), limit)
	}

	// Large pages: the two that were used last stay, and the others have one limit.
	large := strings.Repeat("x", maxOlderFields*2)
	for _, path := range []string{"/x", "/y", "/z"} {
		openPage(t, srv.URL+path)
		sendForm(t, srv.URL+path, "setNote", "note", large)
	}
	if limit := 2*len(large) + maxOlderFields + 20<<10; size() > limit {
		t.Errorf("large pages take %d bytes, want at most %d", size(), limit)
	}
	for path, want := range map[string]string{"/z": large, "/y": large} {
		wantPage(t, openPage(t, srv.URL+path), "saved-10 note-"+want+" tags-0 text-")
	}
	wantPage(t, openPage(t, srv.URL+"/x"), "saved-10 note- tags-0 text-")
}

// Some stores remove a value that nobody writes, so a tab that changes no stored field
// writes too, but not each time.
func TestStoredFields_UnusedValueStays(t *testing.T) {
	store := &countingStore{SessionStore: NewMemorySessionStore()}
	srv := storedServer(t, store)
	h := srv.Config.Handler.(*liveHandler)
	a := openTab(t, srv, "/", "g1")
	before := store.sets.Load()
	a.do(t, "setText", "text", "1")
	openPage(t, srv.URL) // the first page load marks the path
	openPage(t, srv.URL)
	if got := store.sets.Load() - before; got != 1 {
		t.Errorf("%d writes, want 1", got)
	}

	connSt := &connState{groupID: "g1", state: storedState{Saved: 10}}
	_, connSt.known, _, _ = h.loadFields(t.Context(), "g1", "/", readByLive)
	connSt.known.used = time.Now().Add(-storedIsFresh)
	sendForm(t, srv.URL, "save", "n", "5") // a different tab
	before = store.sets.Load()
	for range 2 {
		if !h.saveFields(t.Context(), connSt) {
			t.Error("the save failed")
		}
	}
	if got := store.sets.Load() - before; got != 1 {
		t.Errorf("%d writes, want 1", got)
	}
	wantPage(t, openPage(t, srv.URL), "saved-5 note- tags-0 text-")
}

// A save that cannot read the store must not write, because it would remove all pages.
func TestStoredFields_FailedRead(t *testing.T) {
	var fails atomic.Int32
	inner, mr := newRedisStore(t)
	store := redisStoreWith(t, failingReads{inner.client, &fails})
	srv := storedServer(t, store)
	openPage(t, srv.URL+"/a")
	sendForm(t, srv.URL+"/a", "save", "n", "1")
	openPage(t, srv.URL+"/b")
	b := openTab(t, srv, "/b", "g1")

	store.plainUntil.Store(math.MaxInt64) // a script needs no read
	fails.Store(2)                        // as often as a write may fail
	b.do(t, "setNote", "note", "x")
	if fails.Load() > 0 {
		t.Error("the save read nothing, so this test proves nothing")
	}
	wantPage(t, openPage(t, srv.URL+"/b"), "saved-10 note-x tags-0 text-")
	fails.Store(100)
	b.do(t, "setNote", "note", "y")
	b.do(t, "save", "n", 2)
	fails.Store(0)
	wantPage(t, openPage(t, srv.URL+"/a"), "saved-1 note- tags-0 text-")
	b.do(t, "setText", "text", "z")
	wantPage(t, openPage(t, srv.URL+"/b"), "saved-2 note-y tags-0 text-")

	// The value of a version before v2 is text. A save replaces it.
	for i, plainUntil := range []int64{math.MaxInt64, 0} {
		store.plainUntil.Store(plainUntil)
		mr.Del(sessionKeyPrefix + "g1")
		_ = mr.Set(sessionKeyPrefix+"g1", "legacy")
		b.do(t, "save", "n", 3+i)
		wantPage(t, openPage(t, srv.URL+"/b"), fmt.Sprintf("saved-%d note-y tags-0 text-", 3+i))
	}
	if store.plain() {
		t.Error("an old value stops the scripts")
	}
}

// stoppingStore reads nothing after the end of its context, as a database does.
type stoppingStore struct{ SessionStore }

func (s stoppingStore) Get(ctx context.Context, groupID string) any {
	if ctx.Err() != nil {
		return nil
	}
	return s.SessionStore.Get(ctx, groupID)
}

// The browser leaves during an action. Its save must not take the store for empty.
func TestStoredFields_BrowserLeaves(t *testing.T) {
	store := stoppingStore{NewMemorySessionStore()}
	srv := storedServer(t, store)
	for _, path := range []string{"/a", "/b"} {
		openPage(t, srv.URL+path)
		sendForm(t, srv.URL+path, "setNote", "note", path)
	}
	h := srv.Config.Handler.(*liveHandler)
	state, known, _, _ := h.loadFields(t.Context(), "g1", "/b", readByLive)
	next := state.(storedState)
	next.Saved = 5
	gone, leave := context.WithCancel(t.Context())
	leave()
	h.saveFields(gone, &connState{groupID: "g1", state: next, known: known})
	wantPage(t, openPage(t, srv.URL+"/b"), "saved-5 note-/b tags-0 text-")
	wantPage(t, openPage(t, srv.URL+"/a"), "saved-10 note-/a tags-0 text-")
}

type failingReads struct {
	redis.UniversalClient
	fails *atomic.Int32
}

func (f failingReads) HGetAll(ctx context.Context, key string) *redis.MapStringStringCmd {
	if f.fails.Add(-1) >= 0 {
		cmd := redis.NewMapStringStringCmd(ctx)
		cmd.SetErr(io.ErrUnexpectedEOF)
		return cmd
	}
	return f.UniversalClient.HGetAll(ctx, key)
}

// Each value that core writes splits without a parse, and a store that writes the same
// JSON in a different form gives the same pages.
func TestStoredValueForm(t *testing.T) {
	fields := [][]byte{[]byte(`{"a":1}`), []byte(`{"x":"],\"lvt:page\":\"","y":{"z":[null]}}`), []byte(`{"é":""}`), []byte(`{}`)}
	var v storedValue
	v.none = true
	want := map[string]string{}
	for i := range 12 {
		page := storedPage{id: pageID("h", fmt.Sprint("/", i%7)), stamp: newStamp(0), loaded: i%2 == 0, fields: fields[i%4]}
		v.put(page, time.Now())
		want[page.id] = fmt.Sprintf("%v %x %s", page.loaded, page.stamp, page.fields)
		data := v.bytes()
		if !json.Valid(data) {
			t.Fatalf("not JSON: %s", data)
		}
		if _, ok := splitStored(data); !ok {
			t.Fatalf("no split: %s", data)
		}
		if _, ok := splitStored(looseJSON(data)); ok {
			t.Fatal("the loose form splits, so this test proves nothing")
		}
		for name, data := range map[string][]byte{"split": data, "parsed": looseJSON(data)} {
			got, err := parseStored(slices.Clone(data))
			if err != nil {
				t.Fatal(err)
			}
			pages := map[string]string{}
			for p := range got.pages {
				var compact bytes.Buffer
				_ = json.Compact(&compact, p.fields)
				pages[p.id] = fmt.Sprintf("%v %x %s", p.loaded, p.stamp, compact.String())
			}
			if !maps.Equal(pages, want) || got.id != page.id || got.stamp != v.stamp || got.used != v.used {
				t.Errorf("%s: %d pages: got %v, want %v", name, i, pages, want)
			}
		}
	}
	for _, data := range []string{``, `{}`, `null`, `[]`, `{`, `"}`, `{"lvt:page":""}`, `{"lvt:page":"` + strings.Repeat("9", markSize) + `"}`,
		`{"lvt:others":["x"],"lvt:page":"` + strings.Repeat("0", markSize) + `"}`} {
		v, err := parseStored([]byte(data)) // must not panic
		if err == nil {
			for range v.pages {
				continue
			}
		}
	}
}

func FuzzStoredValue(f *testing.F) {
	v := storedValue{none: true}
	v.put(storedPage{id: pageID("h", "/a"), fields: []byte(`{"a":1}`)}, time.Now())
	v.put(storedPage{id: pageID("h", "/b"), fields: []byte(`{"b":{}}`)}, time.Now())
	f.Add(v.bytes())
	f.Add([]byte(`{"a":null}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		v, err := parseStored(data)
		if err != nil {
			return
		}
		v.put(storedPage{id: pageID("h", "/c"), fields: []byte(`{"c":1}`)}, time.Now())
		if again, err := parseStored(v.bytes()); err == nil && !reflect.DeepEqual(again.id, v.id) {
			t.Errorf("%q", v.bytes())
		}
	})
}

func TestLockGroup(t *testing.T) {
	key := lockKey{groupID: "lock-test"}
	n := 0
	done := make(chan struct{})
	for range 50 {
		go func() {
			for range 100 {
				lock, _ := lockGroup(t.Context(), key)
				n++
				lock.unlock(nil)
			}
			done <- struct{}{}
		}()
	}
	other, _ := lockGroup(t.Context(), lockKey{groupID: "a different session"}) // does not wait
	defer other.unlock(nil)
	for range 50 {
		<-done
	}
	if n != 5000 || lockUsers(key) != 0 {
		t.Errorf("n is %d, and %d users have the lock", n, lockUsers(key))
	}

	// A caller stops with its context, or gets the error of the one that has the lock.
	first, _ := lockGroup(t.Context(), key)
	gone, leave := context.WithCancel(t.Context())
	leave()
	if _, err := lockGroup(gone, key); !errors.Is(err, context.Canceled) {
		t.Errorf("after the end of the context: %v", err)
	}
	for range 3 {
		go func() {
			_, err := lockGroup(t.Context(), key)
			if errors.Is(err, io.EOF) {
				done <- struct{}{}
			}
		}()
	}
	for lockUsers(key) < 4 {
		time.Sleep(time.Millisecond)
	}
	first.unlock(io.EOF)
	next, err := lockGroup(gone, key) // a free one, so the context does not matter
	if err != nil {
		t.Errorf("a new caller gets the old error: %v", err)
	}
	for range 3 {
		<-done
	}
	next.unlock(nil)
	if n := lockUsers(key); n != 0 {
		t.Errorf("%d users have the lock at the end", n)
	}
}

func lockUsers(key lockKey) int {
	groupLocks.Lock()
	defer groupLocks.Unlock()
	if lock := groupLocks.groups[key]; lock != nil {
		return lock.users
	}
	return 0
}
