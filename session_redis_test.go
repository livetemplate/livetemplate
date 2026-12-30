package livetemplate

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/internal/testutil"
	"github.com/livetemplate/livetemplate/internal/testutil/partner"
	"github.com/redis/go-redis/v9"
)

// callHook sees each call that goes to Redis: one command, or the commands of one pipeline.
type callHook struct {
	calls atomic.Int32
	// around, if it is set, runs one time in place of a call that writes.
	around func(send func() error) error
	// afterRead, if it is set, runs one time after a read of the store.
	afterRead func()
	fault     atomic.Pointer[error] // each call that writes sends nothing and gives this error
	refuse    atomic.Bool           // a server or a proxy that permits no scripts
	tried     atomic.Int32
}

// redisError is an answer of Redis, and any other error is one of the network.
type redisError string

func (e redisError) Error() string { return string(e) }
func (redisError) RedisError()     {}

func (h *callHook) call(cmds []redis.Cmder, send func() error) error {
	if name := cmds[0].Name(); name == "hello" || name == "client" || name == "expire" {
		return send() // a new connection, or the worker that sets the TTL after a read
	}
	h.calls.Add(1)
	// A tab writes the record of the open tabs in the background, so this is no call of a test.
	ofTabs := strings.Contains(fmt.Sprint(cmds[0].Args()...), openedSessions)
	if name := cmds[0].Name(); !ofTabs && h.afterRead != nil && (name == "hmget" || name == "hgetall") {
		after := h.afterRead
		h.afterRead = nil
		defer after()
	}
	script := strings.HasPrefix(cmds[0].Name(), "eval")
	if !script && cmds[0].Name() != "del" {
		return send()
	}
	if script {
		h.tried.Add(1)
	}
	err := error(nil)
	if fault := h.fault.Load(); fault != nil {
		err = *fault
	} else if script && h.refuse.Load() {
		err = redisError("NOPERM this user has no permissions to run the 'evalsha' command")
	} else if !ofTabs && h.around != nil {
		around := h.around
		h.around = nil
		err = around(send)
	} else {
		return send()
	}
	if err != nil {
		for _, cmd := range cmds {
			cmd.SetErr(err)
		}
	}
	return err
}

func (h *callHook) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) { return next(ctx, network, addr) }
}

func (h *callHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		return h.call([]redis.Cmder{cmd}, func() error { return next(ctx, cmd) })
	}
}

func (h *callHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		return h.call(cmds[max(0, min(1, len(cmds)-1)):], func() error { return next(ctx, cmds) })
	}
}

func newHookedStore(t *testing.T) (*RedisSessionStore, *callHook) {
	store, _ := newRedisStore(t)
	hook := &callHook{}
	store.client.AddHook(hook)
	return store, hook
}

// serverTab is a tab without a connection, on one of several servers.
type serverTab struct {
	h      *liveHandler
	connSt *connState
}

func loadTab(t *testing.T, srv *httptest.Server, path string) *serverTab {
	t.Helper()
	h := srv.Config.Handler.(*liveHandler)
	state, known, ok, err := h.loadPage(t.Context(), "g1", pageID("test", "", path), "", readByLive)
	if !ok || err != nil {
		t.Fatalf("no stored fields of %s: %v", path, err)
	}
	return &serverTab{h, &connState{groupID: "g1", state: state, known: known}}
}

// startTab is loadTab for a page that can be new.
func startTab(t *testing.T, srv *httptest.Server, path string) *serverTab {
	t.Helper()
	h := srv.Config.Handler.(*liveHandler)
	state, known, ok, err := h.loadPage(t.Context(), "g1", pageID("test", "", path), "", readByPage)
	if err == nil && !ok {
		state, err = h.freshState("g1", &known)
	}
	if err != nil {
		t.Fatal(err)
	}
	return &serverTab{h, &connState{groupID: "g1", state: state, known: known}}
}

func (tb *serverTab) change(t *testing.T, change func(s *storedState)) {
	t.Helper()
	if !tb.try(t, change) {
		t.Error("the save failed")
	}
}

// try is change for a save that can fail.
func (tb *serverTab) try(t *testing.T, change func(s *storedState)) bool {
	before := tb.connSt.state
	state := before.(storedState)
	change(&state)
	tb.connSt.state = state
	return tb.h.saveFields(t.Context(), tb.connSt, before)
}

// has gives what the store has for the path of a tab.
func has(t *testing.T, srv *httptest.Server, path string) storedState {
	t.Helper()
	return loadTab(t, srv, path).connSt.state.(storedState)
}

// twoServers have one Redis. Only the calls of the first one go through the hook.
func twoServers(t *testing.T) (a, b *httptest.Server, store *RedisSessionStore, hook *callHook) {
	first, hook := newHookedStore(t)
	second := NewRedisSessionStore(redis.NewClient(&redis.Options{Addr: first.client.(*redis.Client).Options().Addr}))
	t.Cleanup(func() { _ = second.Close() })
	return storedServer(t, first), storedServer(t, second), first, hook
}

// toSave gives the save of a tab as the store gets it, without the queue.
func (tb *serverTab) toSave(t *testing.T) *fieldSave {
	t.Helper()
	fields, err := tb.h.encodeFields("g1", tb.connSt.state)
	if err != nil {
		t.Fatal(err)
	}
	return &fieldSave{h: tb.h, known: tb.connSt.known, next: tb.connSt.known, fields: fields}
}

// changeBeside is change on a different server, which does not know the queue of this one.
func (tb *serverTab) changeBeside(t *testing.T, change func(s *storedState)) {
	t.Helper()
	state := tb.connSt.state.(storedState)
	change(&state)
	tb.connSt.state = state
	save := tb.toSave(t)
	defer save.fields.free()
	tb.h.savePage(t.Context(), "g1", []*fieldSave{save})
	if save.err != nil {
		t.Fatal(save.err)
	}
	tb.connSt.known = save.next
}

func small(s *storedState) { s.Note = "b" }
func large(s *storedState) { s.Note = strings.Repeat("b", largeData) }
func huge(s *storedState)  { s.Note = strings.Repeat("b", largeMove) }

// The speed of a save is the number of its calls. The table in docs/references/session.md has
// the same numbers. The memory store gets the calls of a store of an app.
func TestStoredFields_Calls(t *testing.T) {
	inRedis, hook := newHookedStore(t)
	app := newAppStore()
	for name, test := range map[string]struct {
		store SessionStore
		calls func() int32
	}{
		"redis": {inRedis, hook.calls.Load},
		"app":   {app, func() int32 { return app.gets.Load() + app.sets.Load() }},
	} {
		for size, note := range map[string]func(*storedState){"small": small, "large": large} {
			t.Run(name+" "+size, func(t *testing.T) {
				srv := storedServer(t, test.store)
				for i := range 20 {
					path := fmt.Sprintf("%s/%d", srv.URL, i)
					openPage(t, path)
					sendForm(t, path, "save", "n", fmt.Sprint(i))
				}
				a, b := loadTab(t, srv, "/19"), loadTab(t, srv, "/19")
				other := loadTab(t, srv, "/3")
				a.change(t, note) // Redis knows the script now
				calls := func(what string, want int32, do func()) {
					t.Helper()
					before := test.calls()
					do()
					if got := test.calls() - before; got != want {
						t.Errorf("%s: %d calls, want %d", what, got, want)
					}
				}
				calls("a change", 1, func() { a.change(t, func(s *storedState) { s.Saved++ }) })
				calls("no change", 0, func() { a.change(t, func(*storedState) {}) })
				calls("a page that was not used last", 1, func() { other.change(t, func(s *storedState) { s.Saved++ }) })
				calls("two pages in turns", 6, func() {
					for range 3 {
						a.change(t, func(s *storedState) { s.Saved++ })
						other.change(t, func(s *storedState) { s.Saved++ })
					}
				})
				calls("the first change after one of a different tab", 3, func() { b.change(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} }) })
				if size == "small" {
					calls("the next one", 1, func() { b.change(t, func(s *storedState) { s.Tags = nil }) })
					calls("then two tabs in turns", 6, func() {
						for range 3 {
							a.change(t, func(s *storedState) { s.Saved++ })
							b.change(t, func(s *storedState) { s.Tags = map[string]int{"b": s.Tags["b"] + 1} })
						}
					})
				}
				calls("a sync field or a new tab", 1, func() { b = loadTab(t, srv, "/19") })
				calls("a change after it", 1, func() { b.change(t, func(s *storedState) { s.Saved++ }) })
				openPage(t, srv.URL+"/5")
				sendForm(t, srv.URL+"/5", "save", "n", "5")
				// Two of the calls of a page load find out and write which page the browser shows. They
				// run at the same time as the calls for the fields.
				calls("a load of a page again", 2, func() { openPage(t, srv.URL+"/5") })
				old := time.Now().Add(-storedIsFresh - time.Second)
				r := inStore(t, test.store, "/5")
				object, _, _ := strings.Cut(string(r.data), ","+recordKey)
				if saved, err := test.store.Set(t.Context(), "g1", pageID("test", "", "/5"), appendTail([]byte(object), r.origin, old.Unix(), r.loaded), r.version, r.version); !saved || err != nil {
					t.Fatal(saved, err)
				}
				calls("a load after a longer time", 3, func() { openPage(t, srv.URL+"/5") })
				calls("and one time more", 2, func() { openPage(t, srv.URL+"/5") })
				calls("a new page", 4, func() { openPage(t, srv.URL+"/new") })
				calls("a change over HTTP", 2, func() { sendForm(t, srv.URL+"/5", "save", "n", "77") })
				calls("no change over HTTP", 1, func() { sendForm(t, srv.URL+"/5", "setText", "text", "x") })
				wantPage(t, keptPage(t, srv.URL+"/5"), "saved-77 note- tags-0 text-")
				wantPage(t, keptPage(t, srv.URL+"/3"), "saved-7 note- tags-0 text-")
				deleteSession(t, test.store)
				calls("the first change after the store lost the data", 5, func() { a.change(t, func(s *storedState) { s.Saved++ }) })
				deleteSession(t, test.store)
				calls("a page after the end of a session", 4, func() { openPage(t, srv.URL+"/19") })
				deleteSession(t, test.store)
			})
		}
	}
}

// Two servers have one Redis, and the second one saves between the load and the script of
// the first, or while the first one tries again.
func TestStoredFields_TwoServers(t *testing.T) {
	for name, note := range map[string]func(*storedState){"small": small, "large": large, "huge": huge} {
		t.Run(name, func(t *testing.T) {
			srvA, srvB, first, hook := twoServers(t)
			openPage(t, srvA.URL+"/other")
			openPage(t, srvA.URL)
			a, b := loadTab(t, srvA, "/"), loadTab(t, srvB, "/")
			hook.around = func(send func() error) error {
				b.changeBeside(t, note)
				hook.around = func(send func() error) error {
					b.changeBeside(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} })
					return send()
				}
				return send()
			}
			a.change(t, func(s *storedState) { s.Saved = 1 })
			if hook.around != nil {
				t.Fatal("the second change did not run")
			}
			got := loadTab(t, srvB, "/").connSt.state.(storedState)
			if got.Saved != 1 || got.Note != b.connSt.state.(storedState).Note || len(got.Tags) != 1 {
				t.Errorf("one change is lost: %+v", got)
			}

			// The first pages of a session on two servers, at the same moment.
			deleteSession(t, first)
			hook.around = func(send func() error) error {
				startTab(t, srvB, "/b").changeBeside(t, func(s *storedState) { s.Saved = 5 })
				return send()
			}
			openPage(t, srvA.URL+"/a")
			wantPage(t, keptPage(t, srvB.URL+"/b"), "saved-5 note- tags-0 text-")
			wantPage(t, openPage(t, srvB.URL+"/a"), "saved-10 note- tags-0 text-")
		})
	}
}

// Many tabs on two servers change the same page at the same time.
func TestStoredFields_ManyAtTheSameTime(t *testing.T) {
	srvA, srvB, _, _ := twoServers(t)
	log := logged(t)
	defer func() {
		if t.Failed() {
			t.Log(log)
		}
	}()
	servers := []*httptest.Server{srvA, srvB}
	memory := storedServer(t, NewMemorySessionStore())
	for name, srv := range map[string][]*httptest.Server{"redis": servers, "memory": {memory, memory}} {
		t.Run(name, func(t *testing.T) {
			openPage(t, srv[0].URL)
			done := make(chan struct{})
			tabs := []*serverTab{loadTab(t, srv[0], "/"), loadTab(t, srv[1], "/"), loadTab(t, srv[1], "/")}
			for i, tab := range tabs {
				go func() {
					defer func() { done <- struct{}{} }()
					for n := range 50 {
						change := func(s *storedState) {
							switch i {
							case 0:
								s.Saved = 100 + n
							case 1:
								s.Note = fmt.Sprint(n)
							case 2:
								s.Tags = map[string]int{fmt.Sprint(n): 1}
							}
						}
						if i == 2 && name == "redis" {
							tab.changeBeside(t, change)
						} else {
							tab.change(t, change)
						}
					}
				}()
			}
			for range tabs {
				<-done
			}
			got := has(t, srv[0], "/")
			if got.Saved != 149 || got.Note != "49" || got.Tags["49"] != 1 {
				t.Errorf("a change is lost: %+v", got)
			}
		})
	}
}

// The script ran, but the network stopped before the answer. go-redis then sends the
// command again, and after some times core reads the store.
func TestRedisStore_LostAnswer(t *testing.T) {
	for name, note := range map[string]func(*storedState){"small": small, "large": large, "huge": huge} {
		for how, around := range map[string]func(send func() error, between func()) error{
			"go-redis sends it again": func(send func() error, between func()) error {
				_ = send()
				between()
				return send()
			},
			"core reads the store": func(send func() error, between func()) error {
				_ = send()
				between()
				return io.ErrUnexpectedEOF
			},
		} {
			t.Run(name+", "+how, func(t *testing.T) {
				store, hook := newHookedStore(t)
				srv := storedServer(t, store)
				openPage(t, srv.URL+"/other")
				openPage(t, srv.URL)
				a, b, other := loadTab(t, srv, "/"), loadTab(t, srv, "/"), loadTab(t, srv, "/other")
				tries := func(tab *serverTab, change func(*storedState), between func()) {
					t.Helper()
					first, found := int64(0), false
					hook.around = func(send func() error) error {
						return around(send, func() {
							first, found = loadTab(t, srv, "/").connSt.known.version, true
							between()
						})
					}
					tab.change(t, change)
					if version := tab.connSt.known.version; !found || version != first || loadTab(t, srv, "/").connSt.known.version != version {
						t.Error("the change was stored two times, or the tab does not know its version")
					}
				}
				tries(a, note, func() {})
				tries(a, func(s *storedState) { s.Saved = 2 }, func() {
					other.changeBeside(t, func(s *storedState) { s.Saved++ })
				})

				// A different server saves before the command arrives again. Both changes stay.
				hook.around = func(send func() error) error {
					return around(send, func() { b.changeBeside(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} }) })
				}
				a.change(t, func(s *storedState) { s.Saved = 3 })
				got := loadTab(t, srv, "/").connSt.state.(storedState)
				if got.Saved != 3 || len(got.Tags) != 1 || got.Note != a.connSt.state.(storedState).Note {
					t.Errorf("one change is lost: %+v", got)
				}
				if refusedNow(&store.noScripts) {
					t.Error("a fault of the network stops the scripts")
				}
			})
		}
	}
}

// A server or a proxy that permits no scripts gets WATCH and a transaction.
func TestRedisStore_NoScripts(t *testing.T) {
	for name, note := range map[string]func(*storedState){"small": small, "large": large, "huge": huge} {
		t.Run(name, func(t *testing.T) {
			store, hook := newHookedStore(t)
			hook.refuse.Store(true)
			srv := storedServer(t, store)
			for _, path := range []string{"/a", "/b"} {
				openPage(t, srv.URL+path)
				sendForm(t, srv.URL+path, "setNote", "note", path)
			}
			a, b := loadTab(t, srv, "/b"), loadTab(t, srv, "/b")
			a.change(t, func(s *storedState) { s.Saved = 4 })
			b.change(t, note)
			got := loadTab(t, srv, "/b").connSt.state.(storedState)
			if got.Saved != 4 || got.Note != b.connSt.state.(storedState).Note {
				t.Errorf("a change is lost: %+v", got)
			}
			wantPage(t, keptPage(t, srv.URL+"/a"), "saved-10 note-/a tags-0 text-")
			if n := hook.tried.Load(); n > 2 { // a page load writes two records at the same time
				t.Errorf("core sent the script %d times, want 1 or 2", n)
			}

			hook.refuse.Store(false)
			store.noScripts.Store(0) // a minute later
			calls := hook.calls.Load()
			a.change(t, func(s *storedState) { s.Saved = 5 }) // Redis does not know the script yet
			want := int32(2)
			if name == "huge" { // the server does not remember it, so the first Set is refused
				want = 4
			}
			if got := hook.calls.Load() - calls; got != want {
				t.Errorf("%d calls after Redis takes scripts again, want %d", got, want)
			}
			wantPage(t, keptPage(t, srv.URL+"/a"), "saved-10 note-/a tags-0 text-")
		})
	}
}

// secretStore is a store of an app that contains one of core and changes what it stores.
type secretRedis struct{ *RedisSessionStore }
type secretMemory struct{ *MemorySessionStore }

func scramble(data []byte) []byte {
	data = bytes.Clone(data)
	for i := range data {
		data[i] ^= 1
	}
	return data
}

func (s secretRedis) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	data, version, err := s.RedisSessionStore.Get(ctx, session, page)
	return scramble(data), version, err
}

func (s secretRedis) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	return s.RedisSessionStore.Set(ctx, session, page, scramble(data), old, new)
}

func (s secretMemory) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	data, version, err := s.MemorySessionStore.Get(ctx, session, page)
	return scramble(data), version, err
}

func (s secretMemory) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	return s.MemorySessionStore.Set(ctx, session, page, scramble(data), old, new)
}

func TestStoredFields_StoreInAStore(t *testing.T) {
	inner, _ := newRedisStore(t)
	memory := NewMemorySessionStore()
	for name, store := range map[string]SessionStore{"redis": secretRedis{inner}, "memory": secretMemory{memory}} {
		t.Run(name, func(t *testing.T) {
			srv := storedServer(t, store)
			openPage(t, srv.URL)
			sendForm(t, srv.URL, "setNote", "note", "secret")
			openTab(t, srv, "/", "g1").do(t, "save", "n", 1)
			wantPage(t, openPage(t, srv.URL), "saved-1 note-secret tags-0 text-")
			if name == "memory" {
				store = memory
			} else {
				store = inner
			}
			if r := inStore(t, store, "/"); len(r.data) == 0 || strings.Contains(string(r.data), "secret") {
				t.Errorf("core went around the store of the app: %q", r.data)
			}
		})
	}
}

// v0.39.12 on a different server, or after a step back: it reads the hash, and writes the
// whole hash.
func TestRedisStore_StepBack(t *testing.T) {
	store, _ := newRedisStore(t)
	srv := storedServer(t, store)
	key := sessionKeyPrefix + "g1"
	oldReads := func() storedState {
		t.Helper()
		hash := store.client.HGetAll(t.Context(), key).Val()
		if !strings.HasPrefix(hash["_meta"], `{"version":"2",`) {
			t.Fatalf("v0.39.12 reads %v", hash)
		}
		return releasedRead(t, []byte(hash["state"]))
	}
	for i, path := range []string{"/a", "/b"} {
		openPage(t, srv.URL+path)
		sendForm(t, srv.URL+path, "save", "n", fmt.Sprint(i+1))
	}
	if got := oldReads(); got.Saved != 2 {
		t.Errorf("v0.39.12 reads %+v, want the fields of the page that was saved last", got)
	}

	b := loadTab(t, srv, "/b")
	releasedWrite(t, store, `{"Saved":3,"note":"old","Tags":null}`)
	assertTreeContains(t, openTab(t, srv, "/c", "g1").first, "old", "a new tab")
	releasedWrite(t, store, `{"Saved":4,"note":"old","Tags":null}`) // between the Get and the Set of b
	b.change(t, func(s *storedState) { s.Note = "b" })
	wantPage(t, openPage(t, srv.URL+"/b"), "saved-2 note-b tags-0 text-")
	if store.client.HExists(t.Context(), key, "counter").Val() {
		t.Error("the save left a field of an older version")
	}
	if got := oldReads(); got.Saved != 2 {
		t.Errorf("v0.39.12 reads %+v after the save of /b", got)
	}

	// A page above 64 KB stays the one that v0.39.12 reads.
	b.change(t, func(s *storedState) { s.Saved, s.Note = 5, strings.Repeat("b", largeMove) })
	openPage(t, srv.URL+"/a")
	sendForm(t, srv.URL+"/a", "save", "n", "6")
	if got := oldReads(); got.Saved != 5 {
		t.Errorf("v0.39.12 reads the page with %d, want the large one", got.Saved)
	}
	wantPage(t, openPage(t, srv.URL+"/a"), "saved-6 note- tags-0 text-")
}

func TestStoredFields_TTL(t *testing.T) {
	store, mr := newRedisStore(t, WithSessionTTL(time.Hour))
	srv := storedServer(t, store)
	openPage(t, srv.URL+"/other")
	openPage(t, srv.URL)
	tab, other := loadTab(t, srv, "/"), loadTab(t, srv, "/other")
	for name, change := range map[string]func(){
		"small":        func() { tab.change(t, small) },
		"large":        func() { tab.change(t, large) },
		"another page": func() { other.change(t, small) },
		"no change": func() {
			tab.connSt.known.used = time.Now().Add(-storedIsFresh)
			tab.change(t, func(*storedState) {})
		},
	} {
		mr.SetTTL(sessionKeyPrefix+"g1", time.Minute)
		change()
		if got := mr.TTL(sessionKeyPrefix + "g1"); got != time.Hour {
			t.Errorf("%s: the TTL is %v, want an hour", name, got)
		}
	}
	short := redisStoreWith(t, store.client, WithSessionTTL(10*time.Millisecond))
	tab = loadTab(t, storedServer(t, short), "/")
	tab.change(t, func(s *storedState) { s.Saved++ })
	if got := mr.TTL(sessionKeyPrefix + "g1"); got != time.Second {
		t.Errorf("the TTL is %v, want a second, as EXPIRE of go-redis", got)
	}
}

// A write without a change keeps the version, so the other tabs of the page need no read.
func TestStoredFields_VersionStays(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		openPage(t, srv.URL)
		tab := loadTab(t, srv, "/")
		version := tab.connSt.known.version
		tab.connSt.known.used = time.Now().Add(-storedIsFresh)
		tab.change(t, func(*storedState) {})
		now := loadTab(t, srv, "/")
		if got := now.connSt.known.version; got != version || version == 0 {
			t.Errorf("the version was %x and is %x", version, got)
		}
		tab.change(t, small)
		if now = loadTab(t, srv, "/"); !now.connSt.known.marked {
			t.Error("the save of a WebSocket forgets that a page load made the page")
		}
	})
}

// A tab remembers what a different tab changed, but not without a limit. After the end of
// the session, it does not bring the fields of the other tab back.
func TestStoredFields_Kept(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		for _, size := range []int{5, maxKeptFields + 5} {
			openPage(t, srv.URL)
			a, b := loadTab(t, srv, "/"), loadTab(t, srv, "/")
			note := strings.Repeat("s", size)
			a.change(t, func(s *storedState) { s.Note = note })
			for i := range 3 {
				b.change(t, func(s *storedState) { s.Saved = 100 + i })
				if got := loadTab(t, srv, "/").connSt.state.(storedState); got.Note != note || got.Saved != 100+i {
					t.Errorf("a change is lost: %+v", got)
				}
			}
			if kept := len(b.connSt.known.kept["note"]); kept > maxKeptFields {
				t.Errorf("the tab keeps %d bytes", kept)
			}
			deleteSession(t, store)
			b.change(t, func(s *storedState) { s.Saved = 5 })
			if got := loadTab(t, srv, "/").connSt.state.(storedState); got.Note != "" || got.Saved != 5 {
				t.Errorf("after the end of the session: %+v", got)
			}

			a.change(t, func(s *storedState) { s.Note, s.Saved = "a"+note[1:], 6 })
			b.change(t, func(s *storedState) { s.Saved = 7 })
			b.change(t, func(s *storedState) { s.Note = "own" })
			b.change(t, func(s *storedState) { s.Saved = 8 })
			if got := loadTab(t, srv, "/").connSt.state.(storedState); got.Note != "own" || got.Saved != 8 {
				t.Errorf("the value of a different tab is back: %+v", got)
			}
			deleteSession(t, store)
		}
	})
}

// A form can save before any page has fields, beside a page load.
func TestStoredFields_FormsWithoutAPage(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		h := srv.Config.Handler.(*liveHandler)
		for range 50 {
			deleteSession(t, store)
			page := startTab(t, srv, "/page")
			_, known, _, err := h.loadPage(t.Context(), "g1", pageID("test", "", "/page/save"), "", readByOther)
			if err != nil {
				t.Fatal(err)
			}
			form := &serverTab{h, &connState{groupID: "g1", state: storedState{}, known: known}}
			var wg sync.WaitGroup
			for note, tab := range map[string]*serverTab{"page": page, "form": form} {
				wg.Go(func() { tab.change(t, func(s *storedState) { s.Note = note }) })
			}
			wg.Wait()
			if r := inStore(t, store, "/page"); !r.loaded || !strings.Contains(string(r.data), `"page"`) {
				t.Fatalf("the page load is lost: %s", r.data)
			}
		}
	})
}

// A form has a different address than its page, and the server started again without the
// stored fields of the page. The page must show what the form changed.
func TestStoredFields_PageInTheMeantime(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		form := &browserPage{srv: srv, group: "g1"}
		form.do(t, http.MethodPost, "/page/save", strings.NewReader("lvt-action=save&n=4"), http.Header{
			"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}, "Referer": {srv.URL + "/page"},
		})
		wantPage(t, openPage(t, srv.URL+"/page"), "saved-4 note- tags-0 text-")
		wantPage(t, openPage(t, srv.URL+"/other"), "saved-10 note- tags-0 text-")
	})
}

// A load at a different address reads two times. A save in between moves the fields.
func TestStoredFields_SaveDuringALoad(t *testing.T) {
	store, hook := newHookedStore(t)
	srv := storedServer(t, store)
	openPage(t, srv.URL+"/page")
	page := loadTab(t, srv, "/page")
	page.change(t, func(s *storedState) { s.Note = "old" })
	other := loadTab(t, srv, "/page") // of a different handler
	other.connSt.known = knownFields{id: pageID("other", "", "/")}
	other.change(t, small)

	read := false
	hook.afterRead = func() {
		read = true
		page.changeBeside(t, func(s *storedState) { s.Note = "new" })
	}
	if got := loadTab(t, srv, "/live").connSt.state.(storedState).Note; !read || got != "new" {
		t.Errorf("the WebSocket has the note %q", got)
	}
}

// swapScript and redisHash.set do the same for any list of calls, also if v0.39.12 writes
// between them. The hash has no field that nobody can find.
func TestRedisStore_Random(t *testing.T) {
	t.Parallel()
	mini, _ := newRedisStore(t)
	stores := map[string]*RedisSessionStore{"miniredis": mini}
	if !testutil.IsDockerAvailable() && partner.Required() {
		t.Error("without Docker, this test does not use a real Redis")
	}
	if testutil.IsDockerAvailable() && !testing.Short() {
		stores["Redis"] = NewRedisSessionStore(testutil.GetTestRedisClient(t))
	}
	for name, store := range stores {
		for limits, sizes := range map[int][]int{
			5: {5, 100, 3000, largeMove + 100}, maxStoredPages + 10: {5, 100}, 30: {60 << 10, 50 << 10, largeMove + 100, 5},
		} {
			t.Run(fmt.Sprint(name, " ", limits, " pages"), func(t *testing.T) {
				t.Parallel()
				group := fmt.Sprint("random", limits)
				key := sessionKeyPrefix + group
				random := rand.New(rand.NewPCG(1, uint64(limits)))
				want, saves := redisHash{}, 0
				for i := range 1500 {
					page := fmt.Sprintf("/%d é\"", random.IntN(limits))
					data := []byte(strings.Repeat("é", sizes[random.IntN(len(sizes))]/2))
					_, version, _ := want.find(quotedPage(page))
					old, _ := strconv.ParseInt(version, 16, 64)
					next := newVersion(old)
					switch random.IntN(12) {
					case 0:
						old = 0
					case 1:
						old = newVersion(0)
					case 2:
						next = max(old, 1) // it is only a sign of use
					case 3:
						if random.IntN(3) == 0 {
							state := fmt.Sprintf(`{"n":%d}`, i)
							releasedWriteTo(t, store, group, state)
							want = redisHash{metaField: `{"version":"2","updated_at":1766750000}`, stateField: state, "counter": "of a much older version"}
						}
					case 4:
						if random.IntN(10) == 0 {
							want = redisHash{}
							if err := store.Delete(t.Context(), group); err != nil {
								t.Fatal(err)
							}
						}
					}
					var saved [2]bool
					var err error
					// The answer of the first call can get lost.
					for n := range 1 + random.IntN(2) {
						if saved[0], err = store.Set(t.Context(), group, page, data, old, next); err != nil {
							t.Fatal(err)
						}
						saved[1] = want.set(quotedPage(page), string(data), hexVersion(old), hexVersion(next), time.Now())
						if saved[0] != saved[1] {
							t.Fatalf("call %d, try %d: saved is %v", i, n, saved)
						}
					}
					if saved[0] {
						saves++
					}
					have, err := store.client.HGetAll(t.Context(), key).Result()
					if err != nil {
						t.Fatal(err)
					}
					if len(want) == 0 { // after a refused large save, there is an empty state for a second
						if len(have) > 0 && (len(have) > 1 || have[stateField] != "") {
							t.Fatalf("call %d: Redis has %.200v, want nothing", i, have)
						}
						continue
					}
					have[metaField], want[metaField] = withoutTime(have[metaField]), withoutTime(want[metaField])
					if !maps.Equal(have, want) {
						t.Fatalf("call %d: Redis has\n%.2000v\nwant\n%.2000v", i, have, want)
					}
					if data, version, err := store.Get(t.Context(), group, page); err != nil {
						t.Fatal(err)
					} else if text, stamp, _ := want.find(quotedPage(page)); string(data) != text || hexVersion(version) != stamp {
						t.Fatalf("call %d: Get gives version %x and %.80q, want %s and %.80q", i, version, data, stamp, text)
					}
				}
				if saves < 800 {
					t.Errorf("only %d of the calls saved", saves)
				}
			})
		}
	}
}

func withoutTime(meta string) string {
	at := strings.Index(meta, metaTime)
	return meta[:at] + metaTime + strings.Repeat("0", numberSize) + "}"
}

// The script has one key, so each client of go-redis sends it to the server of this key.
func TestRedisStore_ClusterAndRing(t *testing.T) {
	store, _ := newRedisStore(t)
	addr := store.client.(*redis.Client).Options().Addr
	for name, client := range map[string]redis.UniversalClient{
		"cluster": redis.NewClusterClient(&redis.ClusterOptions{ClusterSlots: func(context.Context) ([]redis.ClusterSlot, error) {
			return []redis.ClusterSlot{{Start: 0, End: 16383, Nodes: []redis.ClusterNode{{Addr: addr}}}}, nil
		}}),
		"ring": redis.NewRing(&redis.RingOptions{Addrs: map[string]string{"one": addr}}),
	} {
		t.Run(name, func(t *testing.T) {
			hook := &callHook{}
			client.AddHook(hook)
			store := NewRedisSessionStore(client)
			defer func() { _ = store.Close() }()
			deleteSession(t, store)
			srv := storedServer(t, store)
			for _, path := range []string{"/a", "/b"} {
				openPage(t, srv.URL+path)
				sendForm(t, srv.URL+path, "setNote", "note", path)
				sendForm(t, srv.URL+path, "setNote", "note", path+strings.Repeat("x", largeData))
			}
			a := loadTab(t, srv, "/a")
			a.change(t, func(s *storedState) { s.Note = "a" })
			wantPage(t, keptPage(t, srv.URL+"/a"), "saved-10 note-a tags-0 text-")
			if got := loadTab(t, srv, "/b").connSt.state.(storedState).Note; len(got) != 2+largeData {
				t.Errorf("/b has %d bytes", len(got))
			}
			if hook.tried.Load() == 0 || refusedNow(&store.noScripts) {
				t.Error("the script did not run")
			}
		})
	}
}

// Users of a real server without the right to a command that older versions did not need.
func TestRedisStore_RefusedCommands(t *testing.T) {
	t.Parallel()
	testutil.SkipIfNoDocker(t)
	admin := testutil.GetTestRedisClient(t)
	for name, rights := range map[string][]any{
		"scripts": {"+@all", "-@scripting"},
		"hmget":   {"+@all", "-hmget"},
		"hsetnx":  {"+@all", "-hsetnx"},
		"hdel":    {"+@all", "-hdel"},
		"hstrlen": {"+@all", "-hstrlen"},
		"watch":   {"+@all", "-watch"},
		"v0.39":   {"-@all", "+@connection", "+get", "+hgetall", "+del", "+hset", "+expire", "+multi", "+exec", "+scan"},
	} {
		t.Run(name, func(t *testing.T) {
			user := append([]any{"ACL", "SETUSER", "u" + name, "reset", "on", ">pw", "~*"}, rights...)
			if err := admin.Do(t.Context(), user...).Err(); err != nil {
				t.Fatal(err)
			}
			options := *admin.(*redis.Client).Options()
			options.Username, options.Password = "u"+name, "pw"
			store := NewRedisSessionStore(redis.NewClient(&options), WithRetryDelay(time.Millisecond))
			defer func() { _ = store.Close() }()
			deleteSession(t, store)
			srv := storedServer(t, store)
			openPage(t, srv.URL+"/other")
			sendForm(t, srv.URL+"/other", "setNote", "note", "o")
			openPage(t, srv.URL)
			refused := false
			for _, note := range []string{"x", strings.Repeat("y", largeData), strings.Repeat("z", largeMove)} {
				store.noScripts.Store(0)
				sendForm(t, srv.URL, "setNote", "note", note)
				refused = refused || refusedNow(&store.noScripts) || refusedNow(&store.noHMGet)
				store.noScripts.Store(0)
				sendForm(t, srv.URL+"/other", "save", "n", fmt.Sprint(len(note)))
				refused = refused || refusedNow(&store.noScripts) || refusedNow(&store.noHMGet)
				store.noScripts.Store(0)
				wantPage(t, openPage(t, srv.URL), "saved-10 note-"+note+" tags-0 text-")
				refused = refused || refusedNow(&store.noScripts) || refusedNow(&store.noHMGet)
			}
			if !refused && name != "watch" { // the script needs no WATCH
				t.Error("the store sends the refused command again at once")
			}
			wantPage(t, keptPage(t, srv.URL+"/other"), fmt.Sprintf("saved-%d note-o tags-0 text-", largeMove))
		})
	}
}

// At a save of the first server, one command or its answer gets lost, and the second server
// saves before the next try. All changes stay, on the same path and on a different one.
func TestStoredFields_FaultOfTheNetwork(t *testing.T) {
	for name, note := range map[string]func(*storedState){"small": small, "large": large, "huge": huge} {
		for _, path := range []string{"/", "/other"} {
			t.Run(name+path, func(t *testing.T) {
				srvA, srvB, store, hook := twoServers(t)
				openPage(t, srvA.URL+"/other")
				openPage(t, srvA.URL)
				loadTab(t, srvA, "/").change(t, note)
				a, b := loadTab(t, srvA, "/"), loadTab(t, srvB, path)
				hook.around = func(func() error) error {
					hook.around = func(send func() error) error {
						b.changeBeside(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} })
						return send()
					}
					return io.ErrUnexpectedEOF
				}
				a.change(t, func(s *storedState) { s.Saved = 1 })
				if hook.around != nil {
					t.Fatal("the second server did not save")
				}
				if got := has(t, srvA, "/"); got.Saved != 1 || got.Note != a.connSt.state.(storedState).Note {
					t.Errorf("the change of the first server is lost: %.80v", got)
				}
				if got := has(t, srvA, path); len(got.Tags) != 1 {
					t.Errorf("the change of the second server is lost: %.80v", got)
				}

				// All tries fail. The save says so, and writes nothing over the second server.
				lost := error(io.ErrUnexpectedEOF)
				hook.fault.Store(&lost)
				if a.try(t, func(s *storedState) { s.Saved = 2 }) {
					t.Error("a save without an answer reports success")
				}
				hook.fault.Store(nil)
				b.changeBeside(t, func(s *storedState) { s.Tags = nil })
				a.change(t, func(*storedState) {})
				if has(t, srvA, "/").Saved != 2 || len(has(t, srvA, path).Tags) != 0 || refusedNow(&store.noScripts) {
					t.Error("the next save does not repair it")
				}
			})
		}
	}
}

// If the hash lost the fields of a page, a save writes them again.
func TestStoredFields_MissingFields(t *testing.T) {
	store, _ := newRedisStore(t)
	srv := storedServer(t, store)
	openPage(t, srv.URL+"/other")
	openPage(t, srv.URL)
	key := sessionKeyPrefix + "g1"
	for path, field := range map[string]string{"/": stateField, "/other": "d:" + quotedPage(pageID("test", "", "/other"))} {
		knows, knowsNot, empty := loadTab(t, srv, path), loadTab(t, srv, path), loadTab(t, srv, path)
		knowsNot.connSt.known.version, empty.connSt.known.version = 0, 0
		for i, tab := range []*serverTab{knows, knowsNot, empty} {
			store.client.HDel(t.Context(), key, field)
			if tab == empty {
				store.client.HSet(t.Context(), key, field, "")
			}
			tab.change(t, func(s *storedState) { s.Saved = i })
			if got := has(t, srv, path).Saved; got != i {
				t.Errorf("%s has %d, want %d", path, got, i)
			}
			openPage(t, srv.URL)
		}
	}
}

// A save is refused by a record of a server whose clock is ahead. Before the next try, the
// session ends and starts again. The save then does not take the new record for an older one.
func TestStoredFields_NewSessionBetweenTwoTries(t *testing.T) {
	srvA, srvB, store, hook := twoServers(t)
	openPage(t, srvA.URL)
	a := loadTab(t, srvA, "/")
	r := inStore(t, store, "/")
	if saved, err := store.Set(t.Context(), "g1", pageID("test", "", "/"), r.data, r.version, r.version+1<<50); !saved || err != nil {
		t.Fatal(saved, err)
	}
	hook.afterRead = func() {
		deleteSession(t, store)
		openPage(t, srvB.URL)
		loadTab(t, srvB, "/").change(t, func(s *storedState) { s.Note = "new" })
	}
	a.change(t, func(s *storedState) { s.Saved = 1 })
	if got := has(t, srvA, "/"); hook.afterRead != nil || got.Saved != 1 || got.Note != "new" {
		t.Errorf("the new session has %+v", got)
	}
}

// Two servers save at the same moment, and the save of the first one needs WATCH.
func TestStoredFields_TwoServersWithoutTheScript(t *testing.T) {
	tests := map[string]func(t *testing.T, srvA *httptest.Server, store *RedisSessionStore, hook *callHook) *serverTab{
		"a large page": func(t *testing.T, srvA *httptest.Server, _ *RedisSessionStore, hook *callHook) *serverTab {
			loadTab(t, srvA, "/").change(t, huge)
			hook.refuse.Store(true)
			return loadTab(t, srvA, "/")
		},
		"the script fails in itself": func(t *testing.T, srvA *httptest.Server, _ *RedisSessionStore, hook *callHook) *serverTab {
			hook.around = func(func() error) error {
				return redisError("ERR user_script:9: attempt to index a nil value script: 9f1, on @user_script:9.")
			}
			return loadTab(t, srvA, "/")
		},
	}
	for name, prepare := range tests {
		t.Run(name, func(t *testing.T) {
			log := logged(t)
			srvA, srvB, store, hook := twoServers(t)
			openPage(t, srvA.URL+"/other")
			openPage(t, srvA.URL)
			a := prepare(t, srvA, store, hook)
			b, other := loadTab(t, srvB, "/"), loadTab(t, srvB, "/other")
			hook.afterRead = func() {
				hook.afterRead = func() { other.changeBeside(t, func(s *storedState) { s.Saved = 7 }) }
				b.changeBeside(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} })
			}
			a.change(t, func(s *storedState) { s.Saved = 1 })
			if hook.afterRead != nil {
				t.Fatal("the second server did not save")
			}
			if got := has(t, srvA, "/"); got.Saved != 1 || len(got.Tags) != 1 {
				t.Errorf("a change is lost: %.80v", got)
			}
			if got := has(t, srvA, "/other"); got.Saved != 7 {
				t.Errorf("the change of a different path is lost: %.80v", got)
			}
			if inItself := strings.HasPrefix(name, "the script"); inItself == refusedNow(&store.noScripts) {
				t.Errorf("the scripts stop: %v", !inItself)
			}
			if !strings.Contains(log.String(), "Redis refused a command") {
				t.Errorf("the log has %s", log)
			}
		})
	}
}

// The transaction after WATCH ran, but its answer gets lost, and a different server saves
// before the next try.
func TestStoredFields_LostAnswerOfATransaction(t *testing.T) {
	srvA, srvB, store, hook := twoServers(t)
	for _, path := range []string{"/other", "/"} {
		openPage(t, srvA.URL+path)
		loadTab(t, srvA, path).change(t, huge)
	}
	a, b := loadTab(t, srvA, "/other"), loadTab(t, srvB, "/other")
	store.noScripts.Store(math.MaxInt64)
	hook.around = func(send func() error) error {
		if err := send(); err != nil {
			return err
		}
		b.changeBeside(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} })
		return io.ErrUnexpectedEOF
	}
	a.change(t, func(s *storedState) { s.Saved = 1 })
	got := has(t, srvA, "/other")
	if hook.around != nil || got.Saved != 1 || len(got.Tags) != 1 || len(got.Note) != largeMove {
		t.Errorf("a change is lost: %.80v", got)
	}
	a.change(t, func(s *storedState) { s.Saved = 2 })
	if got := has(t, srvA, "/other"); got.Saved != 2 || len(got.Tags) != 1 {
		t.Errorf("a change is lost after the next save: %.80v", got)
	}
}

// A store took a change, but the tab does not know it. Then the user takes the change back.
func TestStoredFields_UnknownResult(t *testing.T) {
	redisStore, hook := newHookedStore(t)
	app := &lateStore{SessionStore: NewMemorySessionStore()}
	for name, test := range map[string]struct {
		store SessionStore
		late  func(bool)
	}{
		"app": {app, func(late bool) {
			if app.late = nil; late {
				app.late = context.DeadlineExceeded
			}
		}},
		"redis": {redisStore, func(late bool) {
			hook.fault.Store(nil)
			if late {
				hook.around = func(send func() error) error {
					lost := error(io.ErrUnexpectedEOF)
					hook.fault.Store(&lost)
					_ = send()
					return lost
				}
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := storedServer(t, test.store)
			openPage(t, srv.URL)
			a := loadTab(t, srv, "/")
			a.change(t, func(s *storedState) { s.Note = "off" })
			test.late(true)
			if a.try(t, func(s *storedState) { s.Note = "on" }) {
				t.Error("a save without an answer reports success")
			}
			test.late(false)
			if got := has(t, srv, "/").Note; got != "on" {
				t.Fatalf("the store has %q, so this test proves nothing", got)
			}
			a.change(t, func(s *storedState) { s.Note = "off" })
			if got := has(t, srv, "/").Note; got != "off" {
				t.Errorf("the tab shows off, and the store has %q", got)
			}
		})
	}
}

// lateStore gives an error, but it stored the value.
type lateStore struct {
	SessionStore
	late error
}

func (l *lateStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	saved, err := l.SessionStore.Set(ctx, session, page, data, old, new)
	if l.late != nil {
		return false, l.late
	}
	return saved, err
}

// The errors of Redis that end by themselves stop no scripts, and no page gets lost.
func TestRedisStore_ErrorsThatPass(t *testing.T) {
	t.Parallel()
	testutil.SkipIfNoDocker(t)
	admin := testutil.GetTestRedisClient(t)
	do := func(args ...any) {
		t.Helper()
		if err := admin.Do(t.Context(), args...).Err(); err != nil {
			t.Error(args, err)
		}
	}
	do("CONFIG", "SET", "busy-reply-threshold", "20")
	for name, during := range map[string]struct{ begin, end func() }{
		"OOM": {
			func() { do("CONFIG", "SET", "maxmemory", "1") },
			func() { do("CONFIG", "SET", "maxmemory", "0") },
		},
		"READONLY": {
			func() { do("REPLICAOF", "127.0.0.1", "1") },
			func() { do("REPLICAOF", "NO", "ONE") },
		},
		"BUSY": {
			func() {
				options := *admin.(*redis.Client).Options()
				options.MaxRetries = -1
				other := redis.NewClient(&options)
				t.Cleanup(func() { _ = other.Close() })
				go other.Eval(context.Background(), "while true do end", nil)
				for !redis.HasErrorPrefix(admin.Get(t.Context(), "x").Err(), "BUSY") {
					time.Sleep(10 * time.Millisecond)
				}
			},
			func() {
				do("SCRIPT", "KILL")
			},
		},
	} {
		for size, note := range map[string]func(*storedState){"small": small, "large": large, "huge": huge} {
			t.Run(name+" "+size, func(t *testing.T) {
				options := *admin.(*redis.Client).Options()
				options.MaxRetries = -1
				store := NewRedisSessionStore(redis.NewClient(&options), WithRetryDelay(time.Millisecond))
				defer func() { _ = store.Close() }()
				deleteSession(t, store)
				srv := storedServer(t, store)
				openPage(t, srv.URL+"/other")
				openPage(t, srv.URL)
				a, other := loadTab(t, srv, "/"), loadTab(t, srv, "/other")
				a.change(t, note)
				during.begin()
				saved := a.try(t, func(s *storedState) { s.Saved = 1 })
				other.try(t, func(s *storedState) { s.Saved = 2 }) // works with OOM, if the script first removes something
				_, _, _, _ = a.h.loadPage(t.Context(), "g1", pageID("test", "", "/"), "", readByLive)
				plain := refusedNow(&store.noScripts) || refusedNow(&store.noHMGet) || refusedNow(&store.noWatch)
				during.end()
				if plain || saved {
					t.Errorf("no scripts for a minute: %v, saved: %v", plain, saved)
				}
				a.change(t, func(*storedState) {})
				other.change(t, func(*storedState) {})
				if got := has(t, srv, "/"); got.Saved != 1 || got.Note != a.connSt.state.(storedState).Note || has(t, srv, "/other").Saved != 2 {
					t.Errorf("a change is lost: %.80v", got)
				}

				// The error ends while the save tries again.
				store.retryDelay = 40 * time.Millisecond
				during.begin()
				ended := make(chan struct{})
				time.AfterFunc(20*time.Millisecond, func() { during.end(); close(ended) })
				a.change(t, func(s *storedState) { s.Saved = 3 })
				<-ended
				if refusedNow(&store.noScripts) || has(t, srv, "/").Saved != 3 {
					t.Errorf("no scripts for a minute: %v, the store has %.80v", refusedNow(&store.noScripts), has(t, srv, "/"))
				}
			})
		}
	}
}

func TestFaultOf(t *testing.T) {
	const redis6 = "ERR Error running script (call to f_1): @user_script:9: @user_script: 9: "
	for text, want := range map[string]redisFault{
		"LOADING Redis is loading the dataset in memory":                                                               faultPasses,
		"MASTERDOWN Link with MASTER is down and replica-serve-stale-data is set to 'no'.":                             faultPasses,
		"READONLY You can't write against a read only replica. script: 1, on @user_script:9.":                          faultPasses,
		"CLUSTERDOWN The cluster is down":                                                                              faultPasses,
		"TRYAGAIN Multiple keys request during rehashing of slot":                                                      faultPasses,
		"ERR max number of clients reached":                                                                            faultPasses,
		"MISCONF Redis is configured to save RDB snapshots, but it's currently unable to persist":                      faultPasses,
		redis6 + "-OOM command not allowed when used memory > 'maxmemory'.":                                            faultPasses,
		redis6 + "Script attempted to access nonexistent global variable 'x'":                                          faultOfOneSave,
		"WRONGTYPE Operation against a key holding the wrong kind of value":                                            faultOfOneSave,
		"NOPERM User OOM has no permissions to run the 'evalsha' command":                                              faultRefused,
		"ERR ACL failure in script: User u has no permissions to run the 'hdel' command script: 1, on @user_script:9.": faultRefused,
		redis6 + "The user executing the script can't run this command or subcommand script: 1, on @user_script:9.":    faultRefused,
		"ERR unknown command 'EVALSHA', with args beginning with: ":                                                    faultRefused,
	} {
		if got := faultOf(fmt.Errorf("redis failed after 3 retries: %w", redisError(text))); got != want {
			t.Errorf("%s: %d, want %d", text, got, want)
		}
	}
	if faultOf(io.EOF) != faultPasses {
		t.Error("a fault of the network is not one that passes")
	}
}

// If Redis gives no answer, only one tab of a session waits for it.
func TestStoredFields_NoAnswer(t *testing.T) {
	store, hook := newHookedStore(t)
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	loadTab(t, srv, "/").change(t, small) // Redis knows the script now
	tabs := make([]*serverTab, 20)
	for i := range tabs {
		tabs[i] = loadTab(t, srv, "/")
	}
	lost := error(io.ErrUnexpectedEOF)
	hook.around = func(func() error) error {
		for queueUsers(keyOf(srv, "/")) < len(tabs) {
			time.Sleep(time.Millisecond)
		}
		hook.fault.Store(&lost)
		return lost
	}
	calls := hook.calls.Load()
	var wg sync.WaitGroup
	for i, tab := range tabs {
		wg.Go(func() {
			if tab.try(t, func(s *storedState) { s.Saved = 100 + i }) {
				t.Error("a save without an answer reports success")
			}
		})
	}
	wg.Wait()
	if got := hook.calls.Load() - calls; got != 4 {
		t.Errorf("Redis got %d calls, want the 4 tries of one save", got)
	}
	hook.fault.Store(nil)
	for i, tab := range tabs {
		tab.change(t, func(*storedState) {})
		if got := has(t, srv, "/").Saved; got != 100+i {
			t.Errorf("tab %d saved %d", i, got)
		}
	}
}

// Redis lost the script, and the network stops after the first call of a new session.
func TestRedisStore_LostScript(t *testing.T) {
	store, hook := newHookedStore(t)
	srv := storedServer(t, store)
	tab := startTab(t, srv, "/")
	hook.around = func(send func() error) error {
		lost := error(io.ErrUnexpectedEOF)
		hook.fault.Store(&lost)
		return send()
	}
	if tab.try(t, large) {
		t.Fatal("the save worked")
	}
	key := sessionKeyPrefix + "g1"
	if n := store.client.Exists(t.Context(), key).Val(); n != 1 {
		t.Fatal("Redis has no part of the session, so this test proves nothing")
	}
	if ttl := store.client.TTL(t.Context(), key).Val(); ttl <= 0 {
		t.Errorf("the session never ends: the TTL is %v", ttl)
	}
	hook.fault.Store(nil)
	tab.change(t, func(*storedState) {})
	if got := has(t, srv, "/").Note; len(got) != largeData {
		t.Errorf("the page has %d bytes", len(got))
	}
}

// A click without a change keeps a session with a short TTL.
func TestStoredFields_ShortTTL(t *testing.T) {
	redisStore, _ := newRedisStore(t, WithSessionTTL(6*time.Second))
	memory := NewMemorySessionStore(WithCleanupTTL(6 * time.Second))
	for name, store := range map[string]SessionStore{"redis": redisStore, "memory": memory} {
		t.Run(name, func(t *testing.T) {
			srv := storedServer(t, store)
			openPage(t, srv.URL)
			tab := loadTab(t, srv, "/")
			tab.connSt.known.used = time.Now().Add(-4 * time.Second)
			tab.change(t, func(*storedState) {})
			if time.Since(tab.connSt.known.used) > time.Second {
				t.Error("the store did not hear of the click")
			}
		})
	}
}

// storeWithCopy is a store that can go back to an older copy of its data.
type storeWithCopy struct {
	SessionStore
	copy func() (restore func())
}

func storesWithCopy(t *testing.T) map[string]storeWithCopy {
	redisStore, _ := newRedisStore(t)
	app := newTableStore()
	key := sessionKeyPrefix + "g1"
	return map[string]storeWithCopy{
		"redis": {redisStore, func() func() {
			hash := redisStore.client.HGetAll(t.Context(), key).Val()
			return func() {
				redisStore.client.Del(t.Context(), key)
				redisStore.client.HSet(t.Context(), key, hash)
			}
		}},
		"app": {app, func() func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			rows := maps.Clone(app.rows)
			return func() {
				app.mu.Lock()
				defer app.mu.Unlock()
				app.rows = rows
			}
		}},
	}
}

// The store loses the last changes, as Redis does after a crash or on a new server. The tab
// that still shows them gives them back. No tab writes over a change that came after that.
func TestStoredFields_OlderStore(t *testing.T) {
	for name, test := range storesWithCopy(t) {
		t.Run(name, func(t *testing.T) {
			srv := storedServer(t, test.SessionStore)
			openPage(t, srv.URL+"/other")
			openPage(t, srv.URL)
			a, b, other := loadTab(t, srv, "/"), loadTab(t, srv, "/"), loadTab(t, srv, "/other")
			for _, tab := range []*serverTab{a, other} {
				tab.change(t, func(s *storedState) { s.Note = "old" })
			}
			restore := test.copy()
			b.change(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} })
			for _, tab := range []*serverTab{a, other} {
				tab.change(t, func(s *storedState) { s.Note = "new" })
			}
			restore()
			// Without a change of its own, a tab gives them back at the next write.
			late := loadTab(t, srv, "/other")
			other.connSt.known.used = time.Time{}
			other.change(t, func(*storedState) {})
			wantPage(t, keptPage(t, srv.URL+"/other"), "saved-10 note-new tags-0 text-")
			if known := other.connSt.known; known.origin != inStore(t, test.SessionStore, "/other").origin {
				t.Error("the tab repairs the store again at each save")
			}
			late.change(t, func(s *storedState) { s.Tags = map[string]int{"late": 1} })
			wantPage(t, keptPage(t, srv.URL+"/other"), "saved-10 note-new tags-1 text-")

			a.change(t, func(s *storedState) { s.Saved = 1 })
			wantPage(t, keptPage(t, srv.URL), "saved-1 note-new tags-1 text-")
			b.change(t, func(s *storedState) { s.Tags = map[string]int{"b": 1, "c": 1} })
			wantPage(t, keptPage(t, srv.URL), "saved-1 note-new tags-2 text-")

			// The user signs out, and the page has new fields. An open tab knows the old ones.
			deleteSession(t, test.SessionStore)
			openPage(t, srv.URL)
			loadTab(t, srv, "/").change(t, func(s *storedState) { s.Note = "of the next user" })
			a.change(t, func(s *storedState) { s.Saved = 2 })
			wantPage(t, openPage(t, srv.URL), "saved-2 note-of the next user tags-0 text-")
		})
	}
}

// A tab that follows a sync does not take older data. The next save then gives all fields back.
func TestTabSync_OlderStore(t *testing.T) {
	for name, test := range storesWithCopy(t) {
		t.Run(name, func(t *testing.T) {
			srv := storedServer(t, test.SessionStore)
			openPage(t, srv.URL)
			a := loadTab(t, srv, "/")
			set := func(note string, tags map[string]int) {
				a.change(t, func(s *storedState) { s.Note, s.Tags = note, tags })
			}
			set("old", nil)
			restore := test.copy()
			set("new", map[string]int{"new": 1})
			restore()
			if !a.h.syncFromStore(a.connSt, "note") {
				t.Error("the store has the page, but the sync found nothing")
			}
			a.change(t, func(s *storedState) { s.Saved = 1 })
			wantPage(t, openPage(t, srv.URL), "saved-1 note-new tags-1 text-")
		})
	}
}
