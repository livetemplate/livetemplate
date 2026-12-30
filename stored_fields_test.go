package livetemplate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

type storedState struct {
	Saved int            `lvt:"persist,sync"`
	Note  string         `json:"note" lvt:"persist,sync"`
	Tags  map[string]int `lvt:"persist,sync"`
	Text  string
}

const storedTemplate = `<p>saved-{{.Saved}} note-{{.Note}} tags-{{len .Tags}} text-{{.Text}}</p>`

// storedController starts with Saved 10, which AsState also gives a fresh page.
type storedController struct {
	inside  chan struct{} // Slow actions say here that they run
	release chan struct{}
	store   SessionStore // for SignOut
}

func (storedController) Mount(s storedState, ctx *Context) (storedState, error) {
	if ctx.GetString("fail") != "" {
		return s, errors.New("no database")
	}
	return s, nil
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
	return storedState{Text: "bye"}, c.store.Delete(ctx, ctx.GroupID())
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

// tableStore is a store of an app, as a table of a database.
type tableStore struct {
	mu   sync.Mutex
	rows map[[2]string]tableRow
}

type tableRow struct {
	version int64
	data    string
}

func newTableStore() *tableStore { return &tableStore{rows: map[[2]string]tableRow{}} }

func (s *tableStore) Get(_ context.Context, session, page string) ([]byte, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.rows[[2]string{session, page}]
	return []byte(row.data), row.version, nil
}

func (s *tableStore) Set(_ context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := [2]string{session, page}
	if s.rows[key].version != old {
		return false, nil
	}
	s.rows[key] = tableRow{new, string(data)}
	return true, nil
}

func (s *tableStore) Delete(_ context.Context, session string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.rows, func(key [2]string, _ tableRow) bool { return key[0] == session })
	return nil
}

func (s *tableStore) List(context.Context) (names []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key := range s.rows {
		if !slices.Contains(names, key[0]) {
			names = append(names, key[0])
		}
	}
	return names, nil
}

// inStore gives what a store has for a path of the handler "test" in the session g1.
func inStore(t *testing.T, store SessionStore, path string) storedRecord {
	t.Helper()
	data, version, err := store.Get(t.Context(), "g1", pageID("test", "", path))
	if err != nil {
		t.Fatal(err)
	}
	return readRecord(data, version)
}

func deleteSession(t *testing.T, store SessionStore) {
	t.Helper()
	if err := store.Delete(t.Context(), "g1"); err != nil {
		t.Fatal(err)
	}
}

func newRedisStore(t *testing.T, opts ...RedisSessionStoreOption) (*RedisSessionStore, *miniredis.Miniredis) {
	mr := miniredis.RunT(t)
	return redisStoreWith(t, redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1}), opts...), mr
}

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
	t.Run("app", func(t *testing.T) { test(t, newTableStore()) })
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

// keptPage gives the page as openPage, but the browser shows it already. The client then sends
// its name, so this is no visit, and an older record of the page stays.
func keptPage(t *testing.T, address string) string {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	at := path.Clean("/" + u.Path)
	return keptAs(t, &httptest.Server{URL: "http://" + u.Host}, at, pageID("test", "", at), "g1")
}

func keptAt(t *testing.T, srv *httptest.Server, prefix, path, group string) string {
	t.Helper()
	return keptAs(t, srv, prefix+path, pageID("test", prefix, path), group)
}

func keptAs(t *testing.T, srv *httptest.Server, address, name, group string) string {
	t.Helper()
	p := &browserPage{srv: srv, group: group}
	_, body := p.do(t, http.MethodGet, address+"?"+pageParam+"="+name, nil, http.Header{"Accept": {"application/json"}})
	var answer struct{ Tree map[string]any }
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	var text strings.Builder
	statics, _ := answer.Tree["s"].([]any)
	for i, static := range statics {
		fmt.Fprint(&text, static)
		if i < len(statics)-1 {
			fmt.Fprint(&text, answer.Tree[strconv.Itoa(i)])
		}
	}
	return strings.TrimSuffix(strings.TrimPrefix(text.String(), "<p>"), "</p>")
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
		b.next(t, "the sync")
		b.do(t, "setText", "text", "x")
		wantPage(t, openPage(t, srv.URL), "saved-1 note- tags-0 text-")
		b.do(t, "setNote", "note", "b")
		a.next(t, "the sync")
		wantPage(t, openPage(t, srv.URL), "saved-1 note-b tags-0 text-")
		// The value now has a field that is older in tab B, and tab B saves two times.
		b.do(t, "setNote", "note", "bb")
		a.next(t, "the sync")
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
		wantPage(t, keptPage(t, srv.URL+"/a/"), "saved-1 note- tags-0 text-")
		b := openTab(t, srv, "/b", "g1")
		assertTreeContains(t, b.first, "b", "the WebSocket of /b")
		b.do(t, "save", "n", 2)
		wantPage(t, keptPage(t, srv.URL+"/a"), "saved-1 note- tags-0 text-")
		wantPage(t, openPage(t, srv.URL+"/b"), "saved-2 note-b tags-0 text-")

		deleteSession(t, store)
		for _, path := range []string{"/a", "/b"} {
			wantPage(t, openPage(t, srv.URL+path), "saved-10 note- tags-0 text-")
		}
	})
}

// The JSON of a map has an order, so a load and a save without a change write nothing.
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
		b.next(t, "the sync")
		b.do(t, "setNote", "note", "x")
		wantPage(t, openPage(t, srv.URL), "saved-10 note-x tags-3 text-")
		b.do(t, "setNote", "note", "y")
		wantPage(t, openPage(t, srv.URL), "saved-10 note-y tags-3 text-")

		// The same for a tab that follows a sync: it takes only the sync fields.
		state, known, _, _ := h.loadFields(t.Context(), "/")
		connSt := &connState{groupID: "g1", state: state, known: known}
		sendForm(t, srv.URL, "setTags", "tags", "d")
		if !h.syncFromStore(connSt) || !h.saveFields(t.Context(), connSt, nil) {
			t.Fatal("no sync")
		}
		next := connSt.state.(storedState)
		next.Note = "z"
		connSt.state = next
		h.saveFields(t.Context(), connSt, nil)
		wantPage(t, openPage(t, srv.URL), "saved-10 note-z tags-1 text-")
	})
}

// slowReads gives a different request time to come between a read and a write.
type slowReads struct{ SessionStore }

func (s slowReads) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	defer time.Sleep(20 * time.Millisecond)
	return s.SessionStore.Get(ctx, session, page)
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

// releasedWrite writes a session as v0.39.12 does: in place of the whole hash.
func releasedWrite(t *testing.T, store *RedisSessionStore, state string) {
	t.Helper()
	releasedWriteTo(t, store, "g1", state)
}

func releasedWriteTo(t *testing.T, store *RedisSessionStore, session, state string) {
	t.Helper()
	key := sessionKeyPrefix + session
	if _, err := store.client.TxPipelined(t.Context(), func(pipe redis.Pipeliner) error {
		pipe.Del(t.Context(), key, sessionKeyPrefix+openedSessions+session)
		pipe.HSet(t.Context(), key, metaField, `{"version":"2","updated_at":1766750000}`, stateField, state, "counter", "of a much older version")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// A value of v0.39.12 has no page. The first page that saves takes it, also if this is a
// WebSocket after an update of the server.
func TestStoredFields_OldForm(t *testing.T) {
	const old = `{"Saved":3,"note":"old","Tags":null}`
	for _, restarted := range []bool{false, true} {
		t.Run(fmt.Sprint("restarted ", restarted), func(t *testing.T) {
			store, _ := newRedisStore(t)
			srv := storedServer(t, store)
			begin := func() string {
				releasedWrite(t, store, old)
				if restarted {
					srv = storedServer(t, store)
				}
				return srv.URL
			}
			url := begin()
			wantPage(t, openPage(t, url+"/a"), "saved-3 note-old tags-0 text-")
			wantPage(t, openPage(t, url+"/b"), "saved-10 note- tags-0 text-")
			wantPage(t, keptPage(t, url+"/a"), "saved-3 note-old tags-0 text-")

			url = begin()
			assertTreeContains(t, openTab(t, srv, "/a", "g1").first, "old", "the first WebSocket")
			wantPage(t, openPage(t, url+"/b"), "saved-10 note- tags-0 text-")
			wantPage(t, openPage(t, url+"/a"), "saved-3 note-old tags-0 text-")

			url = begin()
			sendForm(t, url+"/a", "save", "n", "5")
			wantPage(t, openPage(t, url+"/a"), "saved-5 note-old tags-0 text-")
			wantPage(t, openPage(t, url+"/b"), "saved-10 note- tags-0 text-")

			// A form without JavaScript says only with the Referer which page it is on.
			url = begin()
			form := &browserPage{srv: srv, group: "g1"}
			form.do(t, http.MethodPost, "/a/save", strings.NewReader("lvt-action=save&n=4"), http.Header{
				"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}, "Referer": {url + "/a"},
			})
			wantPage(t, openPage(t, url+"/a"), "saved-4 note-old tags-0 text-")
		})
	}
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
				for _, path := range []string{"/a", "/b"} {
					if r := inStore(t, store, path); strings.Contains(string(r.data), "secret") {
						t.Errorf("the store has %s", r.data)
					}
				}
				wantPage(t, openPage(t, srv.URL+"/a"), "saved-10 note- tags-0 text-")
				wantPage(t, keptPage(t, srv.URL+"/b"), "saved-0 note- tags-0 text-")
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
		deleteSession(t, store)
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
		wantPage(t, keptPage(t, next.URL), "new x")
		wantPage(t, openPage(t, srv.URL+"/other"), "saved-10 note- tags-0 text-")
	})
}

// A field that this version does not know stays: during an update, two versions of the app
// run at the same time.
func TestStoredFields_UnknownField(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		openPage(t, srv.URL)
		r := inStore(t, store, "/")
		next := bytes.Replace(r.data, []byte(recordKey), []byte(`"New":[1],`+recordKey), 1)
		if saved, err := store.Set(t.Context(), "g1", pageID("test", "", "/"), next, r.version, newVersion(r.version)); !saved || err != nil {
			t.Fatal(saved, err)
		}
		sendForm(t, srv.URL, "save", "n", "1")
		a := openTab(t, srv, "/", "g1")
		a.do(t, "setNote", "note", "x")
		a.do(t, "setNote", "note", "y")
		raw := rawFields(t, inStore(t, store, "/").data)
		if string(raw["New"]) != "[1]" || string(raw["note"]) != `"y"` || string(raw["Saved"]) != "1" {
			t.Errorf("the store has %s", raw)
		}
	})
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

		wantIn(t, "a file", request(t, http.MethodGet, srv.URL+"/favicon.ico", "image/*", nil), "saved-2 note-live tags-0 text-")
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
	if html := request(t, http.MethodGet, srv.URL+"/favicon.ico", "image/*,*/*;q=0.8", nil); nameInHTML(html) != "" {
		t.Errorf("the file has a name: %s", html)
	}
	if len(store.sessions) != 0 {
		t.Errorf("the store has %v", store.sessions)
	}

	// A page can have such an address too.
	loadPageOf(t, srv, "/files/a.txt", "g1").connect(t, "/files/a.txt").do(t, "setNote", "note", "of a.txt")
	b := loadPageOf(t, srv, "/files/b.js", "g1")
	if b.token == "" {
		t.Error("the page has no name")
	}
	b.connect(t, "/files/b.js").do(t, "setNote", "note", "of b.js")
	wantIn(t, "a.txt", loadPageOf(t, srv, "/files/a.txt", "g1").text, "note-of a.txt")
	wantIn(t, "a form of b.js", b.post(t, "/files/b.js", "setText", "text", "x"), "of b.js")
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
	wantPage(t, keptAs(t, servers[0], "/", pageID("one", "", "/"), "g1"), "saved-0 note-one tags-0 text-")
	keptAs(t, servers[1], "/", pageID("two", "", "/"), "g1")
	sendForm(t, servers[1].URL, "setNote", "note", "two")
	ws := openTab(t, servers[0], "/live", "g1")
	assertTreeContains(t, ws.first, "one", "the WebSocket of the first handler")
}

// The stores of core keep 50 pages and 1 MiB. The page that nobody changed for the longest time
// goes first, and an open tab of it writes it again.
func TestStoredFields_Limits(t *testing.T) {
	t.Parallel()
	memory := NewMemorySessionStore()
	inRedis, _ := newRedisStore(t)
	for name, test := range map[string]struct {
		store SessionStore
		size  func() (pages, bytes int)
	}{
		"memory": {memory, func() (pages, bytes int) {
			for _, r := range memory.sessions["g1"].pages {
				bytes += len(r.data)
			}
			return len(memory.sessions["g1"].pages), bytes
		}},
		"redis": {inRedis, func() (pages, bytes int) {
			for name, value := range inRedis.client.HGetAll(t.Context(), sessionKeyPrefix+"g1").Val() {
				if name == stateField || strings.HasPrefix(name, "d:") {
					pages, bytes = pages+1, bytes+len(value)
				}
			}
			return pages, bytes
		}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := storedServer(t, test.store)
			openPage(t, srv.URL+"/first")
			first := loadTab(t, srv, "/first")
			first.change(t, func(s *storedState) { s.Note = "first" })
			time.Sleep(2 * time.Millisecond) // two versions of one millisecond have no order
			for i := range 500 {
				openPage(t, fmt.Sprintf("%s/%d", srv.URL, i))
			}
			if pages, _ := test.size(); pages != maxStoredPages {
				t.Errorf("500 pages leave %d, want %d", pages, maxStoredPages)
			}
			if r := inStore(t, test.store, "/first"); r.version != 0 {
				t.Errorf("the oldest page is there: %s", r.data)
			}
			first.change(t, func(s *storedState) { s.Saved = 1 })
			wantPage(t, keptPage(t, srv.URL+"/first"), "saved-1 note-first tags-0 text-")

			for _, main := range []int{100, largeMove + 100} { // also with a main page that stays in its place
				openPage(t, srv.URL+"/main")
				loadTab(t, srv, "/main").change(t, func(s *storedState) { s.Note = strings.Repeat("m", main) })
				large := strings.Repeat("x", 60<<10)
				for i := range 40 {
					openPage(t, fmt.Sprint(srv.URL, "/large", i))
					loadTab(t, srv, fmt.Sprint("/large", i)).change(t, func(s *storedState) { s.Note = large })
				}
				if _, bytes := test.size(); bytes > maxOlderFields+largeMove+1000 || bytes < maxOlderFields-largeMove {
					t.Errorf("large pages take %d bytes, want approximately %d", bytes, maxOlderFields)
				}
				if got := has(t, srv, "/large39").Note; got != large {
					t.Errorf("the last page has %d bytes", len(got))
				}
			}
		})
	}
}

// Some stores remove a value that nobody writes, so a tab that changes no stored field
// writes too, but not each time.
func TestStoredFields_UnusedValueStays(t *testing.T) {
	store := &countingStore{SessionStore: NewMemorySessionStore()}
	srv := storedServer(t, store)
	h := srv.Config.Handler.(*liveHandler)
	a := openTab(t, srv, "/", "g1")
	waitFor(t, "the record of the open tab", func() bool {
		_, version, _ := store.Get(t.Context(), openedSessions+"g1", openedPageName)
		return version != 0
	})
	before := store.sets.Load()
	a.do(t, "setText", "text", "1")
	openPage(t, srv.URL) // the first page load marks the path
	openPage(t, srv.URL)
	if got := store.sets.Load() - before; got != 2 { // the other one says which page the browser shows
		t.Errorf("%d writes, want 2", got)
	}

	connSt := &connState{groupID: "g1", state: storedState{Saved: 10}}
	_, connSt.known, _, _ = h.loadFields(t.Context(), "/")
	writes := func(want int32) {
		t.Helper()
		connSt.known.used = time.Now().Add(-storedIsFresh)
		before := store.sets.Load()
		for range 2 {
			if !h.saveFields(t.Context(), connSt, nil) {
				t.Error("the save failed")
			}
		}
		if got := store.sets.Load() - before; got != want {
			t.Errorf("%d writes, want %d", got, want)
		}
	}
	writes(1)
	sendForm(t, srv.URL, "save", "n", "5") // a different tab, and its write counts for all
	writes(0)
	wantPage(t, openPage(t, srv.URL), "saved-5 note- tags-0 text-")
}

// A read fails while a page loads. As in v0.39.12, the page starts with its start values, and
// the log says why. A save of it removes nothing.
func TestStoredFields_FailedRead(t *testing.T) {
	inner, _ := newRedisStore(t)
	reads := &failingReads{UniversalClient: inner.client}
	inRedis := redisStoreWith(t, reads)
	app := newAppStore()
	for name, test := range map[string]struct {
		store SessionStore
		fail  func(bool)
	}{
		"redis": {inRedis, reads.on.Store},
		"app": {app, func(on bool) {
			app.answers = func(int32) error {
				if on {
					return io.ErrUnexpectedEOF
				}
				return nil
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			log := logged(t)
			srv := storedServer(t, test.store)
			openPage(t, srv.URL)
			sendForm(t, srv.URL, "setNote", "note", "x")
			test.fail(true)
			wantPage(t, openPage(t, srv.URL), "saved-10 note- tags-0 text-")
			tab := openTab(t, srv, "/", "g1")
			test.fail(false)
			if !strings.Contains(log.String(), "Failed to read the stored fields") {
				t.Errorf("the log has %s", log)
			}
			wantPage(t, openPage(t, srv.URL), "saved-10 note-x tags-0 text-")
			tab.do(t, "save", "n", 2)
			wantPage(t, openPage(t, srv.URL), "saved-2 note-x tags-0 text-")
		})
	}
}

// logged gives what core writes into the log during the test.
func logged(t *testing.T) *syncBuf {
	var log syncBuf
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &log
}

type failingReads struct {
	redis.UniversalClient
	on atomic.Bool
}

func (f *failingReads) HMGet(ctx context.Context, key string, names ...string) *redis.SliceCmd {
	if f.on.Load() {
		cmd := redis.NewSliceCmd(ctx)
		cmd.SetErr(io.ErrUnexpectedEOF)
		return cmd
	}
	return f.UniversalClient.HMGet(ctx, key, names...)
}

func (f *failingReads) HGetAll(ctx context.Context, key string) *redis.MapStringStringCmd {
	if f.on.Load() {
		cmd := redis.NewMapStringStringCmd(ctx)
		cmd.SetErr(io.ErrUnexpectedEOF)
		return cmd
	}
	return f.UniversalClient.HGetAll(ctx, key)
}

// The key of the oldest form of core is text and no hash. It counts as no record, and a save
// replaces it.
func TestRedisStore_OldestForm(t *testing.T) {
	store, mr := newRedisStore(t)
	srv := storedServer(t, store)
	for i := range 3 {
		if i == 2 {
			store.noScripts.Store(math.MaxInt64)
			store.noWatch.Store(math.MaxInt64)
		}
		mr.Del(sessionKeyPrefix + "g1")
		_ = mr.Set(sessionKeyPrefix+"g1", "legacy")
		wantPage(t, openPage(t, srv.URL), "saved-10 note- tags-0 text-")
		sendForm(t, srv.URL, "save", "n", fmt.Sprint(i))
		wantPage(t, openPage(t, srv.URL), fmt.Sprintf("saved-%d note- tags-0 text-", i))
		if i < 2 && (refusedNow(&store.noScripts) || refusedNow(&store.noHMGet)) {
			t.Error("an old key stops the scripts")
		}
	}
}

// stoppingStore reads nothing after the end of its context, as a database does.
type stoppingStore struct{ SessionStore }

func (s stoppingStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	if ctx.Err() != nil {
		return nil, 0, nil // it does not say why
	}
	return s.SessionStore.Get(ctx, session, page)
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
	state, known, _, _ := h.loadFields(t.Context(), "/b")
	next := state.(storedState)
	next.Saved = 5
	gone, leave := context.WithCancel(t.Context())
	leave()
	h.saveFields(gone, &connState{groupID: "g1", state: next, known: known}, state)
	wantPage(t, openPage(t, srv.URL+"/b"), "saved-5 note-/b tags-0 text-")
	wantPage(t, keptPage(t, srv.URL+"/a"), "saved-10 note-/a tags-0 text-")
}

// A record splits without a parse, and a store that writes the same JSON in a different form
// gives the same record.
func TestRecordForm(t *testing.T) {
	for _, object := range []string{`{"a":1}`, `{"x":"],\"lvt:record\":\"","y":{"z":[null]}}`, `{"é":""}`, `{}`} {
		for _, loaded := range []bool{false, true} {
			origin := newVersion(0)
			data := appendTail([]byte(object[:len(object)-1]), origin, 1766750000, loaded)
			if !json.Valid(data) {
				t.Fatalf("not JSON: %s", data)
			}
			var any map[string]any
			_ = json.Unmarshal(data, &any)
			loose, _ := json.MarshalIndent(any, "", "  ")
			for name, data := range map[string][]byte{"split": data, "parsed": loose} {
				r := readRecord(slices.Clone(data), 7)
				if split := r.origin != 0; split != (name == "split") {
					t.Errorf("%s: split without a parse is %v", data, split)
				}
				raw, err := r.fields()
				var want map[string]json.RawMessage
				_ = json.Unmarshal([]byte(object), &want)
				if err != nil || len(raw) != len(want) || r.origin != origin || r.used != 1766750000 || r.loaded != loaded || r.version != 7 {
					t.Errorf("%s: %s gives %+v, %v", name, data, r, err)
				}
			}
		}
	}
	for _, data := range []string{``, `{}`, `null`, `[]`, `{`, `"}`, `{"lvt:record":""}`, `{"lvt:record":7}`, `{` + recordKey + strings.Repeat("z", recordSize) + `"}`} {
		r := readRecord([]byte(data), 7)
		_, _ = r.fields() // must not panic
	}
}

func FuzzRecord(f *testing.F) {
	f.Add(appendTail([]byte(`{"a":1`), 5, 6, true))
	f.Add([]byte(`{"a":null}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		r := readRecord(data, 7)
		raw, err := r.fields()
		if err != nil {
			return
		}
		object := joinFields(nil, raw)
		again := readRecord(appendTail(object[:len(object)-1], r.origin, r.used, r.loaded), 7)
		if fields, err := again.fields(); err == nil && len(fields) != len(raw) {
			t.Errorf("%q", data)
		}
	})
}
