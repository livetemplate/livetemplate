package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/internal/testutil"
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
	if after := h.afterRead; after != nil && (cmds[0].Name() == "hmget" || cmds[0].Name() == "hgetall") {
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
	} else if around := h.around; around != nil {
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
	state, known, ok, err := h.loadFields(t.Context(), path, readByLive)
	if !ok || err != nil {
		t.Fatalf("no stored fields of %s: %v", path, err)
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
	state := tb.connSt.state.(storedState)
	change(&state)
	tb.connSt.state = state
	return tb.h.saveFields(t.Context(), tb.connSt)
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
	tb.h.writeSaves(t.Context(), "g1", []*fieldSave{save})
	if save.err != nil {
		t.Fatal(save.err)
	}
	tb.connSt.known = save.next
}

func small(s *storedState) { s.Note = "b" }
func large(s *storedState) { s.Note = strings.Repeat("b", largeState) }
func huge(s *storedState)  { s.Note = strings.Repeat("b", largeMove) }

// The speed of a save is the number of its calls. Before each path had its own fields, a
// save was one call, and an HTTP action two.
func TestStoredFields_Calls(t *testing.T) {
	for name, note := range map[string]func(*storedState){"small": small, "large": large} {
		t.Run(name, func(t *testing.T) {
			store, hook := newHookedStore(t)
			srv := storedServer(t, store)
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
				before := hook.calls.Load()
				do()
				if got := hook.calls.Load() - before; got != want {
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
			calls("the first change after one of a different tab", 2, func() { b.change(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} }) })
			if name == "small" {
				calls("the next one", 1, func() { b.change(t, func(s *storedState) { s.Tags = nil }) })
			}
			calls("a sync field or a new tab", 1, func() { b = loadTab(t, srv, "/19") })
			calls("a change after it", 1, func() { b.change(t, func(s *storedState) { s.Saved++ }) })
			calls("a load of a page again", 2, func() { openPage(t, srv.URL+"/5") })
			calls("and one time more", 1, func() { openPage(t, srv.URL+"/5") })
			calls("a new page", 2, func() { openPage(t, srv.URL+"/new") })
			calls("a change over HTTP", 2, func() { sendForm(t, srv.URL+"/5", "save", "n", "77") })
			calls("no change over HTTP", 1, func() { sendForm(t, srv.URL+"/5", "setText", "text", "x") })
			wantPage(t, openPage(t, srv.URL+"/5"), "saved-77 note- tags-0 text-")
			wantPage(t, openPage(t, srv.URL+"/3"), "saved-7 note- tags-0 text-")
		})
	}
}

// What a store of an app gets stays the same: a save is one Get and one Set.
func TestStoredFields_CallsOfAnAppStore(t *testing.T) {
	store := &callingStore{SessionStore: NewMemorySessionStore()}
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	sendForm(t, srv.URL, "save", "n", "1")
	a := loadTab(t, srv, "/")
	store.gets, store.sets = 0, 0
	a.change(t, func(s *storedState) { s.Saved++ })
	if store.gets != 1 || store.sets != 1 {
		t.Errorf("%d times Get, %d times Set, want 1 and 1", store.gets, store.sets)
	}
}

type callingStore struct {
	SessionStore
	gets, sets int
}

func (c *callingStore) Get(ctx context.Context, groupID string) any {
	c.gets++
	return c.SessionStore.Get(ctx, groupID)
}

func (c *callingStore) Set(ctx context.Context, groupID string, state any) error {
	c.sets++
	return c.SessionStore.Set(ctx, groupID, state)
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
			first.Delete(t.Context(), "g1")
			hook.around = func(send func() error) error {
				fresh := &serverTab{srvB.Config.Handler.(*liveHandler), &connState{groupID: "g1", state: storedState{Saved: 5},
					known: knownFields{own: pageID("test", "", "/b"), id: pageID("test", "", "/b"), loaded: true}}}
				fresh.changeBeside(t, func(*storedState) {})
				return send()
			}
			openPage(t, srvA.URL+"/a")
			wantPage(t, openPage(t, srvB.URL+"/b"), "saved-5 note- tags-0 text-")
			wantPage(t, openPage(t, srvB.URL+"/a"), "saved-10 note- tags-0 text-")
		})
	}
}

// Many tabs on two servers change the same page at the same time.
func TestStoredFields_ManyAtTheSameTime(t *testing.T) {
	srvA, srvB, _, _ := twoServers(t)
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)
	defer func() {
		if t.Failed() {
			t.Log(log.String())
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
			got := loadTab(t, srv[0], "/").connSt.state.(storedState)
			if got.Saved != 149 || got.Note != "49" || got.Tags["49"] != 1 {
				t.Errorf("a change is lost: %+v", got)
			}
		})
	}
}

// The script ran, but the network stopped before the answer. go-redis then sends the
// command again, and after some times core reads the store.
func TestStoredFields_LostAnswer(t *testing.T) {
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
					first, found := uint64(0), false
					hook.around = func(send func() error) error {
						return around(send, func() {
							first, found = loadTab(t, srv, "/").connSt.known.stamp, true
							between()
						})
					}
					tab.change(t, change)
					if stamp := tab.connSt.known.stamp; !found || stamp != first || loadTab(t, srv, "/").connSt.known.stamp != stamp {
						t.Error("the change was stored two times, or the tab does not know its stamp")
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
				if store.plain() {
					t.Error("a fault of the network stops the scripts")
				}
			})
		}
	}
}

// A server or a proxy that permits no scripts gets a read and a write, as each other store.
func TestStoredFields_NoScripts(t *testing.T) {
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
			wantPage(t, openPage(t, srv.URL+"/a"), "saved-10 note-/a tags-0 text-")
			if n := hook.tried.Load(); n != 1 {
				t.Errorf("core sent the script %d times, want 1", n)
			}

			hook.refuse.Store(false)
			store.plainUntil.Store(0) // a minute later
			calls := hook.calls.Load()
			a.change(t, func(s *storedState) { s.Saved = 5 }) // Redis does not know the script yet, and the page changed
			want := int32(3)
			if name == "huge" {
				want = 6 // the script with and without its text, WATCH, HGETALL, the transaction, UNWATCH
			}
			if got := hook.calls.Load() - calls; got != want {
				t.Errorf("%d calls after Redis takes scripts again, want %d", got, want)
			}
			wantPage(t, openPage(t, srv.URL+"/a"), "saved-10 note-/a tags-0 text-")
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

func (s secretRedis) Get(ctx context.Context, groupID string) any {
	data, _ := s.RedisSessionStore.Get(ctx, groupID).([]byte)
	return scramble(data)
}

func (s secretRedis) Set(ctx context.Context, groupID string, state any) error {
	return s.RedisSessionStore.Set(ctx, groupID, scramble(state.([]byte)))
}

func (s secretMemory) Get(ctx context.Context, groupID string) any {
	data, _ := s.MemorySessionStore.Get(ctx, groupID).([]byte)
	return scramble(data)
}

func (s secretMemory) Set(ctx context.Context, groupID string, state any) error {
	return s.MemorySessionStore.Set(ctx, groupID, scramble(state.([]byte)))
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
			raw := inner.Get(t.Context(), "g1")
			if name == "memory" {
				raw = memory.Get(t.Context(), "g1")
			}
			if data, _ := raw.([]byte); len(data) == 0 || strings.Contains(string(data), "secret") {
				t.Errorf("core went around the store of the app: %q", data)
			}
		})
	}
}

// Get gives an app the same bytes as before, and Set takes them back, for example from a
// copy that the app made.
func TestStoredFields_CopyOfAValue(t *testing.T) {
	redisStore, _ := newRedisStore(t)
	for name, store := range map[string]SessionStore{"redis": redisStore, "memory": NewMemorySessionStore()} {
		t.Run(name, func(t *testing.T) {
			srv := storedServer(t, store)
			for _, path := range []string{"/a", "/b"} {
				openPage(t, srv.URL+path)
				sendForm(t, srv.URL+path, "setNote", "note", path)
			}
			copied, ok := store.Get(t.Context(), "g1").([]byte)
			if v, split := splitStored(copied); !ok || !split || !strings.Contains(string(v.packed), "/a") {
				t.Fatalf("Get gives %q", copied)
			}
			tab := loadTab(t, srv, "/b")
			store.Delete(t.Context(), "g1")
			if err := store.Set(t.Context(), "g1", copied); err != nil {
				t.Fatal(err)
			}
			if got, _ := store.Get(t.Context(), "g1").([]byte); !bytes.Equal(got, copied) {
				t.Errorf("Get gives %q after Set of %q", got, copied)
			}
			tab.change(t, func(s *storedState) { s.Saved = 1 })
			tab.change(t, func(s *storedState) { s.Saved = 2 })
			wantPage(t, openPage(t, srv.URL+"/a"), "saved-10 note-/a tags-0 text-")
			wantPage(t, openPage(t, srv.URL+"/b"), "saved-2 note-/b tags-0 text-")
		})
	}
}

// v0.39.12 on a different server: it reads the hash, and writes the whole hash.
func TestStoredFields_OldVersionInRedis(t *testing.T) {
	store, _ := newRedisStore(t)
	srv := storedServer(t, store)
	for i, path := range []string{"/a", "/b"} {
		openPage(t, srv.URL+path)
		sendForm(t, srv.URL+path, "save", "n", fmt.Sprint(i+1))
	}
	key := sessionKeyPrefix + "g1"
	hash := store.client.HGetAll(t.Context(), key).Val()
	if !strings.HasPrefix(hash["_meta"], `{"version":"2",`) || releasedRead(t, []byte(hash["state"])).Saved != 2 {
		t.Errorf("v0.39.12 reads %v, want the fields of the page that was used last", hash)
	}

	b := loadTab(t, srv, "/b")
	releasedWrite := func(state string) {
		store.client.Del(t.Context(), key)
		store.client.HSet(t.Context(), key, "_meta", `{"version":"2","updated_at":1766750000}`, "state", state, "counter", "of a much older version")
	}
	releasedWrite(`{"Saved":3,"note":"old","Tags":null}`)
	assertTreeContains(t, openTab(t, srv, "/c", "g1").first, "old", "a new tab")
	releasedWrite(`{"Saved":4,"note":"old","Tags":null}`)
	b.change(t, func(s *storedState) { s.Note = "b" })
	wantPage(t, openPage(t, srv.URL+"/b"), "saved-2 note-b tags-0 text-")
	if store.client.HExists(t.Context(), key, "counter").Val() {
		t.Error("the save left a field of an older version")
	}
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

// A write without a change keeps the stamp, so the other tabs of the page need no read.
func TestStoredFields_StampStays(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		openPage(t, srv.URL)
		tab := loadTab(t, srv, "/")
		stamp := tab.connSt.known.stamp
		tab.connSt.known.used = time.Now().Add(-storedIsFresh)
		tab.change(t, func(*storedState) {})
		now := loadTab(t, srv, "/")
		if got := now.connSt.known.stamp; got != stamp || stamp == 0 {
			t.Errorf("the stamp was %x and is %x", stamp, got)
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
			store.Delete(t.Context(), "g1")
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
			store.Delete(t.Context(), "g1")
		}
	})
}

// A form can save before any page has fields, beside other forms and beside a page load.
func TestStoredFields_FormsWithoutAPage(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		h := srv.Config.Handler.(*liveHandler)
		for range 200 {
			store.Delete(t.Context(), "g1")
			_, known, _, err := h.loadFields(t.Context(), "/page/save", readByOther)
			if err != nil {
				t.Fatal(err)
			}
			page, form := known, known
			page.own = pageID(h.config.Template.name, "", "/page")
			page.id, page.loaded = page.own, true
			var wg sync.WaitGroup
			for _, tab := range []*connState{
				{state: storedState{Note: "page"}, known: page},
				{state: storedState{Note: "form"}, known: form},
			} {
				tab.groupID = "g1"
				wg.Go(func() {
					if !h.saveFields(t.Context(), tab) {
						t.Error("the save failed")
					}
				})
			}
			wg.Wait()
			v, err := asValue(store.Get(t.Context(), "g1"), "g1")
			if err != nil || v.id != page.id {
				t.Fatalf("the page load is lost: %s", v.bytes())
			}
		}
	})
}

// A form with a different address than its page can come before the page has fields.
func TestStoredFields_PageInTheMeantime(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		h := srv.Config.Handler.(*liveHandler)
		_, known, ok, err := h.loadFields(t.Context(), "/page/save", readByOther)
		if ok || err != nil {
			t.Fatalf("an empty store has fields: %v", err)
		}
		form := &serverTab{h, &connState{groupID: "g1", state: storedState{Saved: 10}, known: known}}
		openPage(t, srv.URL+"/page")
		sendForm(t, srv.URL+"/page", "save", "n", "1")
		openPage(t, srv.URL+"/other")
		openPage(t, srv.URL+"/page")
		form.change(t, func(s *storedState) { s.Note = "form" })
		if got := loadTab(t, srv, "/page").connSt.state.(storedState).Note; got != "form" {
			t.Errorf("the page has the note %q", got)
		}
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
	other.connSt.known = knownFields{own: pageID("other", "", "/"), id: pageID("other", "", "/")}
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

// swapScript and storedValue.put give the same pages for any list of saves.
func TestSwapScript(t *testing.T) {
	mini, _ := newRedisStore(t)
	stores := map[string]*RedisSessionStore{"miniredis": mini}
	if testutil.IsDockerAvailable() && !testing.Short() {
		stores["Redis"] = NewRedisSessionStore(testutil.GetTestRedisClient(t))
	}
	for name, store := range stores {
		t.Run(name, func(t *testing.T) {
			for group, limits := range map[string]struct{ paths, size int }{
				"few": {5, 20}, "large": {12, 3 * largeState}, "many": {maxStoredPaths + 20, 20}, "larger": {5, 2 * maxOlderFields},
			} {
				memory := NewMemorySessionStore()
				random := rand.New(rand.NewPCG(1, 2))
				known, byChange := map[string]storedPage{}, 0
				for i := range 3 * limits.paths {
					id := pageID("h", "", fmt.Sprint(random.IntN(limits.paths)))
					page := storedPage{id: id, stamp: newStamp(0), loaded: random.IntN(2) == 0, fields: []byte(`{}`)}
					if n := random.IntN(limits.size); n > 0 {
						page.fields = fmt.Appendf(nil, `{"a":"%s"}`, strings.Repeat("é", n/2))
					}
					base := known[id].stamp
					if random.IntN(4) == 0 {
						base = newStamp(0) // a different tab was faster
					}
					want, wantResult, _ := memory.swapPage(t.Context(), group, base, page, time.Now())
					got, result, err := store.swapPage(t.Context(), group, base, page, time.Now())
					if errors.Is(err, errNeedsChange) {
						byChange++
						err = store.change(t.Context(), group, err, func(v *storedValue) {
							got, result = v.swap(base, page, time.Now())
						})
					}
					if err != nil || result != wantResult || got.stamp != want.stamp || got.loaded != want.loaded || !bytes.Equal(got.fields, want.fields) {
						t.Fatalf("%s %d: got %v %v (%v), want %v %v", group, i, result, got, err, wantResult, want)
					}
					if result != swapRefused {
						known[id] = page
					}
					v := memory.getValue(group).(storedValue)
					stored, err := store.getToChange(t.Context(), group)
					if err != nil {
						t.Fatal(err)
					}
					have := stored.(storedValue)
					if v.used = have.used; !bytes.Equal(have.bytes(), v.bytes()) {
						t.Fatalf("%s %d: Redis has\n%.2000s\nwant\n%.2000s", group, i, have.bytes(), v.bytes())
					}
				}
				if want := limits.size > largeMove; want != (byChange > 0) {
					t.Errorf("%s: the script left %d saves to change", group, byChange)
				}
				// The hash has no field that nobody can find.
				v := memory.getValue(group).(storedValue)
				fields := 3
				for _, p := range v.others {
					if p.fields != nil {
						fields++
					}
				}
				if n := store.client.HLen(t.Context(), sessionKeyPrefix+group).Val(); int(n) != fields {
					t.Errorf("%s: the hash has %d fields, want %d", group, n, fields)
				}
				if err := store.setValue(t.Context(), group, v); err != nil {
					t.Fatal(err)
				}
				stored, _ := store.getToChange(t.Context(), group)
				if have := stored.(storedValue); !bytes.Equal(have.bytes(), v.bytes()) {
					t.Errorf("%s: a write of all pages gives a different value", group)
				}
			}
		})
	}
}

// The script has one key, so each client of go-redis sends it to the server of this key.
func TestStoredFields_ClusterAndRing(t *testing.T) {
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
			store.Delete(t.Context(), "g1")
			srv := storedServer(t, store)
			for _, path := range []string{"/a", "/b"} {
				openPage(t, srv.URL+path)
				sendForm(t, srv.URL+path, "setNote", "note", path)
				sendForm(t, srv.URL+path, "setNote", "note", path+strings.Repeat("x", largeState))
			}
			a := loadTab(t, srv, "/a")
			a.change(t, func(s *storedState) { s.Note = "a" })
			wantPage(t, openPage(t, srv.URL+"/a"), "saved-10 note-a tags-0 text-")
			if got := loadTab(t, srv, "/b").connSt.state.(storedState).Note; len(got) != 2+largeState {
				t.Errorf("/b has %d bytes", len(got))
			}
			if hook.tried.Load() == 0 || store.plain() {
				t.Error("the script did not run")
			}
		})
	}
}

// Users of a real server without the right to a command that older versions did not need.
func TestStoredFields_RefusedCommands(t *testing.T) {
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
			store.Delete(t.Context(), "g1")
			srv := storedServer(t, store)
			openPage(t, srv.URL+"/other")
			sendForm(t, srv.URL+"/other", "setNote", "note", "o")
			openPage(t, srv.URL)
			refused := false
			for _, note := range []string{"x", strings.Repeat("y", largeState), strings.Repeat("z", largeMove)} {
				store.plainUntil.Store(0)
				sendForm(t, srv.URL, "setNote", "note", note)
				refused = refused || store.plain()
				store.plainUntil.Store(0)
				sendForm(t, srv.URL+"/other", "save", "n", fmt.Sprint(len(note)))
				refused = refused || store.plain()
				store.plainUntil.Store(0)
				wantPage(t, openPage(t, srv.URL), "saved-10 note-"+note+" tags-0 text-")
				refused = refused || store.plain()
			}
			if !refused {
				t.Error("the store sends the refused command again at once")
			}
			wantPage(t, openPage(t, srv.URL+"/other"), fmt.Sprintf("saved-%d note-o tags-0 text-", largeMove))
		})
	}
}

func TestChangesAllTheTime(t *testing.T) {
	srv := storedServer(t, NewMemorySessionStore())
	openPage(t, srv.URL)
	for others, want := range map[int]error{300: nil, math.MaxInt: errChangesAllTheTime} {
		tab := loadTab(t, srv, "/")
		save := tab.toSave(t)
		defer save.fields.free()
		err := swapSaves(t.Context(), func(_ context.Context, _ string, _ uint64, page storedPage, _ time.Time) (storedPage, swapResult, error) {
			if others--; others < 0 {
				return page, swapped, nil
			}
			return storedPage{stamp: newStamp(0), fields: []byte(`{"Saved":1}`)}, swapRefused, nil
		}, "g1", []*fieldSave{save}, time.Now())
		if !errors.Is(err, want) {
			t.Errorf("err is %v, want %v", err, want)
		}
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
				if has(t, srvA, "/").Saved != 2 || len(has(t, srvA, path).Tags) != 0 || store.plain() {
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
	for path, field := range map[string]string{"/": stateField, "/other": pageID("test", "", "/other")} {
		knows, knowsNot, empty := loadTab(t, srv, path), loadTab(t, srv, path), loadTab(t, srv, path)
		knowsNot.connSt.known.stamp, empty.connSt.known.stamp = 0, 0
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

// The script leaves a large page to WATCH, also if it only has to return it.
func TestSwapScript_DoesNotReadALargePage(t *testing.T) {
	store, _ := newRedisStore(t)
	srv := storedServer(t, store)
	for _, path := range []string{"/other", "/"} {
		openPage(t, srv.URL+path)
		loadTab(t, srv, path).change(t, huge)
	}
	for _, path := range []string{"/other", "/"} {
		page := storedPage{id: pageID("test", "", path), stamp: newStamp(0), fields: []byte(`{}`)}
		if _, _, err := store.swapPage(t.Context(), "g1", newStamp(0), page, time.Now()); !errors.Is(err, errNeedsChange) {
			t.Errorf("%s: the script gives %v", path, err)
		}
	}
}

// A save with WATCH reads the page of a server whose clock is ahead. Before it writes, the
// session ends and starts again. The second try does not take the new page for an older one.
func TestStoredFields_NewSessionBetweenTwoTries(t *testing.T) {
	srvA, srvB, store, hook := twoServers(t)
	openPage(t, srvA.URL)
	a := loadTab(t, srvA, "/")
	page := storedPage{id: pageID("test", "", "/"), stamp: newStamp(0) + 1<<50, fields: []byte(`{}`)}
	if _, _, err := store.swapPage(t.Context(), "g1", a.connSt.known.stamp, page, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.Set(t.Context(), "g1", store.Get(t.Context(), "g1")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	hook.afterRead = func() {
		store.Delete(t.Context(), "g1")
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
		"a large page": func(t *testing.T, srvA *httptest.Server, _ *RedisSessionStore, _ *callHook) *serverTab {
			loadTab(t, srvA, "/").change(t, huge)
			a := loadTab(t, srvA, "/")
			openPage(t, srvA.URL+"/new")
			loadTab(t, srvA, "/new").change(t, huge)
			return a
		},
		"after Set of the app": func(t *testing.T, srvA *httptest.Server, store *RedisSessionStore, _ *callHook) *serverTab {
			a := loadTab(t, srvA, "/")
			if err := store.Set(t.Context(), "g1", store.Get(t.Context(), "g1")); err != nil {
				t.Fatal(err)
			}
			return a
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
			var log bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
			defer slog.SetDefault(old)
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
			if store.plain() {
				t.Error("the scripts stop")
			}
			if want := strings.HasPrefix(name, "the script"); want != strings.Contains(log.String(), "The script for the stored fields failed") {
				t.Errorf("the log has %s", log.String())
			}
		})
	}
}

// The transaction after WATCH ran, but its answer gets lost, and a different server saves
// before the next try.
func TestStoredFields_LostAnswerOfATransaction(t *testing.T) {
	srvA, srvB, _, hook := twoServers(t)
	for _, path := range []string{"/other", "/"} {
		openPage(t, srvA.URL+path)
		loadTab(t, srvA, path).change(t, huge)
	}
	a, b := loadTab(t, srvA, "/other"), loadTab(t, srvB, "/other")
	hook.around = func(send func() error) error { // the script, which leaves it to WATCH
		hook.around = func(send func() error) error {
			if err := send(); err != nil {
				return err
			}
			b.changeBeside(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} })
			return io.ErrUnexpectedEOF
		}
		return send()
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

func (l *lateStore) Set(ctx context.Context, groupID string, state any) error {
	err := l.SessionStore.Set(ctx, groupID, state)
	if l.late != nil {
		return l.late
	}
	return err
}

// An app changes a stored field with Get and Set. A tab that is open does not write the old
// value back, on the path that was used last and on a different one.
func TestStoredFields_EditOfTheApp(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		for _, path := range []string{"/other", "/"} {
			openPage(t, srv.URL+path)
			loadTab(t, srv, path).change(t, func(s *storedState) { s.Note = "price10" })
		}
		a, a2, other := loadTab(t, srv, "/"), loadTab(t, srv, "/"), loadTab(t, srv, "/other")
		value := bytes.ReplaceAll(store.Get(t.Context(), "g1").([]byte), []byte("price10"), []byte("price20"))
		if err := store.Set(t.Context(), "g1", value); err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			a.change(t, func(s *storedState) { s.Saved = 11 + i })
			other.change(t, func(s *storedState) { s.Saved = 21 + i })
			a2.change(t, func(s *storedState) { s.Tags = map[string]int{"a": i} })
		}
		wantPage(t, openPage(t, srv.URL), "saved-12 note-price20 tags-1 text-")
		wantPage(t, openPage(t, srv.URL+"/other"), "saved-22 note-price20 tags-0 text-")
	})
}

// The errors of Redis that end by themselves stop no scripts, and no page gets lost.
func TestStoredFields_ErrorsThatPass(t *testing.T) {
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
				store.Delete(t.Context(), "g1")
				srv := storedServer(t, store)
				openPage(t, srv.URL+"/other")
				openPage(t, srv.URL)
				a, other := loadTab(t, srv, "/"), loadTab(t, srv, "/other")
				a.change(t, note)
				during.begin()
				saved := a.try(t, func(s *storedState) { s.Saved = 1 })
				other.try(t, func(s *storedState) { s.Saved = 2 }) // works with OOM, if the script first removes something
				_, _, _, _ = a.h.loadFields(t.Context(), "/", readByLive)
				plain := store.plain()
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
				if store.plain() || has(t, srv, "/").Saved != 3 {
					t.Errorf("no scripts for a minute: %v, the store has %.80v", store.plain(), has(t, srv, "/"))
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
		for queueUsers(queueKey{store, "g1"}) < len(tabs) {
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
func TestStoredFields_LostScript(t *testing.T) {
	store, hook := newHookedStore(t)
	srv := storedServer(t, store)
	h := srv.Config.Handler.(*liveHandler)
	tab := &serverTab{h, &connState{groupID: "g1", state: storedState{}, known: knownFields{own: pageID("test", "", "/"), id: pageID("test", "", "/"), loaded: true}}}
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
	if got := has(t, srv, "/").Note; len(got) != largeState {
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
	inner := NewMemorySessionStore()
	key := sessionKeyPrefix + "g1"
	return map[string]storeWithCopy{
		"redis": {redisStore, func() func() {
			hash := redisStore.client.HGetAll(t.Context(), key).Val()
			return func() {
				redisStore.client.Del(t.Context(), key)
				redisStore.client.HSet(t.Context(), key, hash)
			}
		}},
		"app": {looseStore{inner}, func() func() {
			value := inner.Get(t.Context(), "g1")
			return func() { _ = inner.Set(t.Context(), "g1", value) }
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
			// The stamps of many changes in one millisecond are ahead of the clock.
			time.Sleep(20 * time.Millisecond)

			// Without a change of its own, a tab gives them back at the next write.
			late := loadTab(t, srv, "/other")
			other.connSt.known.used = time.Time{}
			other.change(t, func(*storedState) {})
			wantPage(t, openPage(t, srv.URL+"/other"), "saved-10 note-new tags-0 text-")
			if other.connSt.known.back != 0 {
				t.Error("the tab repairs the store again at each save")
			}
			late.change(t, func(s *storedState) { s.Tags = map[string]int{"late": 1} })
			wantPage(t, openPage(t, srv.URL+"/other"), "saved-10 note-new tags-1 text-")

			a.change(t, func(s *storedState) { s.Saved = 1 })
			wantPage(t, openPage(t, srv.URL), "saved-1 note-new tags-1 text-")
			b.change(t, func(s *storedState) { s.Tags = nil })
			wantPage(t, openPage(t, srv.URL), "saved-1 note-new tags-0 text-")

			// The user signs out, and the page has new fields. An open tab knows the old ones.
			time.Sleep(20 * time.Millisecond)
			test.Delete(t.Context(), "g1")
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

// A tab that does not know the stamp of its page follows a sync in each year. The highest bit
// of a stamp changes after about one year.
func TestTabSync_UnknownStamp(t *testing.T) {
	for _, stamp := range []uint64{1, 1<<63 | 1} {
		store := NewMemorySessionStore()
		srv := storedServer(t, store)
		openPage(t, srv.URL)
		a := loadTab(t, srv, "/")
		loadTab(t, srv, "/").change(t, func(s *storedState) { s.Note = "synced" })
		store.groups["g1"].(*storedValue).stamp = stamp
		a.connSt.known.stamp = 0
		if !a.h.syncFromStore(a.connSt, "note") || a.connSt.state.(storedState).Note != "synced" {
			t.Errorf("with the stamp %x, the tab has %+v", stamp, a.connSt.state)
		}
	}
}
