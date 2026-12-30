package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/redis/go-redis/v9"
)

// appStore is the store of an app, with a time for each call.
type appStore struct {
	*tableStore
	pause      time.Duration
	limit      int // of the size of a value, 0 for none
	gets, sets atomic.Int32
	before     func(set int32) error // before a Set
	answers    func(get int32) error // before a Get
}

func (s *appStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	n := s.gets.Add(1)
	time.Sleep(s.pause)
	if !strings.HasPrefix(session, openedSessions) && s.answers != nil { // else it is in the background
		if err := s.answers(n); err != nil {
			return nil, 0, err
		}
	}
	return s.tableStore.Get(ctx, session, page)
}

func (s *appStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	n := s.sets.Add(1)
	time.Sleep(s.pause)
	if !strings.HasPrefix(session, openedSessions) && s.before != nil {
		if err := s.before(n); err != nil {
			return false, err
		}
	}
	if s.limit > 0 && len(data) > s.limit {
		return false, errors.New("the value is too long")
	}
	return s.tableStore.Set(ctx, session, page, data, old, new)
}

func newAppStore() *appStore { return &appStore{tableStore: newTableStore()} }

func (s *appStore) openTabs(t *testing.T, n int) (srv *httptest.Server, tabs []*serverTab) {
	srv = storedServer(t, s)
	openPage(t, srv.URL)
	for range n {
		tabs = append(tabs, loadTab(t, srv, "/"))
	}
	s.gets.Store(0)
	s.sets.Store(0)
	return srv, tabs
}

// Many users can have one session group. Before, none of them waited for the others.
func TestSave_ManyUsersOfOneGroup(t *testing.T) {
	t.Parallel()
	store := newAppStore()
	srv, tabs := store.openTabs(t, 100)
	store.pause = 20 * time.Millisecond
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var wg sync.WaitGroup
		for i, tab := range tabs {
			wg.Go(func() {
				tab.change(t, func(s *storedState) {
					if i == 0 {
						s.Saved = 1
					} else {
						s.Note = fmt.Sprint(i)
					}
				})
			})
		}
		wg.Wait()
		if took := time.Since(start); took > 4*store.pause {
			t.Errorf("100 saves took %v", took)
		}
	})
	if gets, sets := store.gets.Load(), store.sets.Load(); gets+sets > 4 {
		t.Errorf("%d times Get and %d times Set", gets, sets)
	}
	last := loadTab(t, srv, "/").connSt.state.(storedState)
	if last.Saved != 1 || last.Note == "" {
		t.Errorf("the store has %+v", last)
	}
	for _, tab := range tabs[1:] {
		tab.change(t, func(s *storedState) { s.Tags = map[string]int{"a": 1} })
	}
	if last := loadTab(t, srv, "/").connSt.state.(storedState); last.Saved != 1 {
		t.Errorf("a second save removed the change of a different tab: %+v", last)
	}
}

// A browser that starts again opens all its tabs at the same moment. Nobody has read the store
// for this page then, also not the mark of a sign-out.
func TestSave_ManyNewTabs(t *testing.T) {
	store := newAppStore()
	srv := storedServer(t, store)
	tabs := make([]*serverTab, 10)
	for i := range tabs {
		tabs[i] = startTab(t, srv, "/")
	}
	store.gets.Store(0)
	store.pause = 20 * time.Millisecond
	synctest.Test(t, func(t *testing.T) {
		var wg sync.WaitGroup
		for i, tab := range tabs {
			wg.Go(func() {
				tab.change(t, func(s *storedState) {
					if i == 0 {
						s.Saved = 1
					} else {
						s.Note = fmt.Sprint(i)
					}
				})
			})
		}
		wg.Wait()
	})
	// At most two groups: the first tabs, and all that wait for them.
	if gets, sets := store.gets.Load(), store.sets.Load(); gets+sets > 7 {
		t.Errorf("%d times Get and %d times Set", gets, sets)
	}
	if last := has(t, srv, "/"); last.Saved != 1 || last.Note == "" {
		t.Errorf("the store has %+v", last)
	}
}

// A call of the store that never ends stops only its own save, and not the group.
func TestSave_StoreHangs(t *testing.T) {
	store := newAppStore()
	_, tabs := store.openTabs(t, 4)
	synctest.Test(t, func(t *testing.T) {
		hang := make(chan struct{})
		store.before = func(set int32) error {
			if set == 1 {
				<-hang
			}
			return nil
		}
		var wg sync.WaitGroup
		wg.Go(func() { tabs[0].change(t, func(s *storedState) { s.Saved = 1 }) })
		synctest.Wait()
		for i, tab := range tabs[1:3] {
			wg.Go(func() { tab.change(t, func(s *storedState) { s.Note = fmt.Sprint(i) }) })
		}
		time.Sleep(maxSaveWait + time.Second)
		synctest.Wait()
		if sets := store.sets.Load(); sets != 2 {
			t.Errorf("%d times Set while one hangs, want 2", sets)
		}
		start := time.Now()
		tabs[3].change(t, func(s *storedState) { s.Note = "now" })
		if took := time.Since(start); took > 0 {
			t.Errorf("the next save waited %v", took)
		}
		close(hang)
		wg.Wait()
	})
	saveQueues.Lock()
	defer saveQueues.Unlock()
	if len(saveQueues.groups) != 0 {
		t.Errorf("%d queues stay", len(saveQueues.groups))
	}
}

// The save that hangs took a second one with it. The second one gets an error in time, and
// its tab saves the field again with the next action.
func TestSave_TakenByOneThatHangs(t *testing.T) {
	store := newAppStore()
	_, tabs := store.openTabs(t, 3)
	synctest.Test(t, func(t *testing.T) {
		hang, first := make(chan struct{}), make(chan struct{})
		store.before = func(set int32) error {
			switch set {
			case 1:
				<-first
			case 2:
				<-hang
			}
			return nil
		}
		var wg sync.WaitGroup
		wg.Go(func() { tabs[0].change(t, func(s *storedState) { s.Saved = 1 }) })
		synctest.Wait()
		var failed atomic.Int32
		for i, tab := range tabs[1:] {
			wg.Go(func() {
				tab.connSt.state = storedState{Saved: 10, Note: fmt.Sprint(i)}
				if !tab.h.saveFields(t.Context(), tab.connSt, tab.connSt.state) {
					failed.Add(1)
					tab.connSt.known.used = time.Time{}
					if !tab.h.saveFields(t.Context(), tab.connSt, tab.connSt.state) {
						t.Error("the second try failed too")
					}
				}
			})
		}
		synctest.Wait()
		close(first)
		time.Sleep(2*maxSaveWait + time.Second)
		synctest.Wait()
		if failed.Load() != 1 {
			t.Errorf("%d saves ended with an error, want 1", failed.Load())
		}
		close(hang)
		wg.Wait()
	})
}

// Each page has a value of its own, so many pages do not reach the limit of a store.
func TestSave_LimitOfTheStore(t *testing.T) {
	store := newAppStore()
	store.limit = 1200
	srv := storedServer(t, store)
	note := strings.Repeat("x", 1000)
	for i := range 5 {
		path := fmt.Sprintf("%s/%d", srv.URL, i)
		openPage(t, path)
		sendForm(t, path, "setNote", "note", note+fmt.Sprint(i))
	}
	for i := range 5 {
		wantPage(t, keptPage(t, fmt.Sprintf("%s/%d", srv.URL, i)), fmt.Sprintf("saved-10 note-%s%d tags-0 text-", note, i))
	}
}

// Set gives some errors one after the other. The fields of the other pages stay, and the next
// save writes what the user changed.
func TestSave_ShortErrors(t *testing.T) {
	for k := range int32(5) {
		store := newAppStore()
		srv := storedServer(t, store)
		for _, path := range []string{"/x", "/y", "/"} {
			openPage(t, srv.URL+path)
			loadTab(t, srv, path).change(t, func(s *storedState) { s.Note = path })
		}
		tab, first := loadTab(t, srv, "/"), store.sets.Load()
		store.before = func(set int32) error {
			if set <= first+k {
				return errors.New("bad connection")
			}
			return nil
		}
		for i := range k + 1 {
			if saved := tab.try(t, func(s *storedState) { s.Saved = 1 }); saved != (i == k) {
				t.Errorf("save %d after %d errors: %v", i, k, saved)
			}
		}
		if got := has(t, srv, "/"); got.Saved != 1 {
			t.Errorf("after %d errors, the store has %+v", k, got)
		}
		for _, path := range []string{"/x", "/y"} {
			if got := has(t, srv, path); got.Note != path {
				t.Errorf("after %d errors, %s has %+v", k, path, got)
			}
		}
	}
}

// inPlaceStore encrypts the bytes that it gets, and not a copy of them.
type inPlaceStore struct {
	*tableStore
	fails atomic.Int32
}

func (s *inPlaceStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	for i := range data {
		data[i] ^= 1
	}
	if s.fails.Add(-1) == 0 {
		return false, errors.New("bad connection")
	}
	return s.tableStore.Set(ctx, session, page, data, old, new)
}

func (s *inPlaceStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	data, version, err := s.tableStore.Get(ctx, session, page)
	return scramble(data), version, err
}

// No save gives the same bytes to Set two times, also after a refusal or an error.
func TestSave_StoreChangesTheBytes(t *testing.T) {
	store := &inPlaceStore{tableStore: newTableStore()}
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	a, b := loadTab(t, srv, "/"), loadTab(t, srv, "/")
	a.change(t, func(s *storedState) { s.Note = "important" })
	b.change(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} })
	store.fails.Store(1)
	if b.try(t, func(s *storedState) { s.Saved = 1 }) {
		t.Error("a save with an error reports success")
	}
	a.change(t, func(s *storedState) { s.Saved = 2 })
	b.change(t, func(*storedState) {})
	wantPage(t, openPage(t, srv.URL), "saved-1 note-important tags-1 text-")
}

// copyStore gives an old record for some time, as a copy of a database does.
type copyStore struct {
	*tableStore
	old func() ([]byte, int64)
}

func (s *copyStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	if s.old != nil {
		data, version := s.old()
		return data, version, nil
	}
	return s.tableStore.Get(ctx, session, page)
}

func TestSave_LateStore(t *testing.T) {
	store := &copyStore{tableStore: newTableStore()}
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	a := loadTab(t, srv, "/")
	old := inStore(t, store, "/")
	a.change(t, func(s *storedState) { s.Note = "mine" })
	store.old = func() ([]byte, int64) { return bytes.Clone(old.data), old.version }
	a.change(t, func(s *storedState) { s.Saved = 1 })
	store.old = nil
	wantPage(t, openPage(t, srv.URL), "saved-1 note-mine tags-0 text-")
}

// Get hides a record that stops the Set, or it is always late. The save must end, and say
// what is wrong with the store.
func TestSave_StoreThatHidesARecord(t *testing.T) {
	log := logged(t)
	store := newAppStore()
	hiding := &copyStore{tableStore: store.tableStore}
	srv := storedServer(t, hiding)
	openPage(t, srv.URL)
	r := inStore(t, store, "/")
	for name, old := range map[string]func() ([]byte, int64){
		"hidden": func() ([]byte, int64) { return nil, 0 },
		"late":   func() ([]byte, int64) { return bytes.Clone(r.data), r.version },
	} {
		loadTab(t, srv, "/").change(t, func(s *storedState) { s.Saved++ })
		tab := loadTab(t, srv, "/")
		tab.connSt.known.version = r.version // it loaded before the last save
		gets := 0
		hiding.old = func() ([]byte, int64) { gets++; return old() }
		if tab.try(t, func(s *storedState) { s.Note = "x" }) {
			t.Errorf("%s: the save reports success", name)
		}
		if gets > maxStoreTries+1 {
			t.Errorf("%s: %d times Get", name, gets)
		}
		if !strings.Contains(log.String(), "Get must read what the last Set wrote") {
			t.Errorf("%s: the log has %s", name, log)
		}
		log.buf.Reset()
		hiding.old = nil
	}
}

// A read failed one time while a page loaded, so the page is empty. Before, a save of an
// open tab or of the page brought the fields back.
func TestSave_AfterAFailedLoad(t *testing.T) {
	store := &copyStore{tableStore: newTableStore()}
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	sendForm(t, srv.URL, "setNote", "note", "x")
	h := srv.Config.Handler.(*liveHandler)
	store.old = func() ([]byte, int64) { return nil, 0 }
	_, known, ok, err := h.loadPage(t.Context(), "g1", pageID("test", "", "/"), "", readByPage)
	if ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	state, err := h.freshState("g1", &known)
	if err != nil {
		t.Fatal(err)
	}
	store.old = nil
	page := &serverTab{h, &connState{groupID: "g1", state: state, known: known}}
	page.change(t, func(*storedState) {})
	wantPage(t, openPage(t, srv.URL), "saved-10 note-x tags-0 text-")
	page.change(t, func(s *storedState) { s.Saved = 2 })
	wantPage(t, openPage(t, srv.URL), "saved-2 note-x tags-0 text-")
}

func TestNewVersion(t *testing.T) {
	ahead := newVersion(0) + 1<<50 // the clock of a different server
	for _, last := range []int64{0, 5, newVersion(0), ahead, 1 << 60} {
		for i := range 1000 {
			next := newVersion(last)
			if next <= last {
				t.Fatalf("version %d is %x after %x", i, next, last)
			}
			last = next
		}
	}
	if since := time.Since(versionTime(newVersion(0))).Abs(); since > time.Minute {
		t.Errorf("a version has a time %v from now", since)
	}
	seen := map[int64]bool{}
	for range 1000 {
		seen[newVersion(0)] = true
	}
	if len(seen) < 990 {
		t.Errorf("only %d of 1000 versions differ", len(seen))
	}
}

// keyOf names the queue of a page in the session g1.
func keyOf(srv *httptest.Server, path string) queueKey {
	return queueKey{srv.Config.Handler.(*liveHandler), "g1", pageID("test", "", path)}
}

func queueUsers(key queueKey) int {
	saveQueues.Lock()
	defer saveQueues.Unlock()
	if q := saveQueues.groups[key]; q != nil {
		return q.users
	}
	return 0
}

// Only one save of a page at a time uses a store of an app, and a different session does
// not wait for it.
func TestSaveQueue(t *testing.T) {
	store := newAppStore()
	srv, tabs := store.openTabs(t, 50)
	other := &serverTab{tabs[0].h, &connState{groupID: "a different session", state: storedState{}, known: knownFields{id: pageID("test", "", "/")}}}
	busy, free := make(chan struct{}), make(chan struct{})
	store.before = func(int32) error {
		close(busy)
		<-free
		return nil
	}
	var wg sync.WaitGroup
	wg.Go(func() { other.change(t, func(s *storedState) { s.Saved = 1 }) })
	<-busy
	var inUse atomic.Int32
	store.before = func(int32) error {
		if inUse.Add(1) > 1 {
			t.Error("two saves use the store")
		}
		time.Sleep(10 * time.Microsecond)
		inUse.Add(-1)
		return nil
	}
	var all sync.WaitGroup
	for i, tab := range tabs {
		all.Go(func() {
			for n := range 20 {
				tab.change(t, func(s *storedState) {
					if i == 0 {
						s.Saved = 100 + n
					} else {
						s.Note = fmt.Sprint(i, n)
					}
				})
			}
		})
	}
	all.Wait()
	close(free)
	wg.Wait()
	if got := has(t, srv, "/"); got.Saved != 119 || got.Note == "" {
		t.Errorf("the store has %+v", got)
	}
	if n := queueUsers(keyOf(srv, "/")); n != 0 {
		t.Errorf("%d users have the queue at the end", n)
	}
}

// The browser leaves while its save waits. The save goes on, alone or with others.
func TestSaveQueue_BrowserLeaves(t *testing.T) {
	redisStore, hook := newHookedStore(t)
	app := newAppStore()
	for name, test := range map[string]struct {
		store SessionStore
		block func(until func())
	}{
		"redis": {redisStore, func(until func()) {
			hook.around = func(send func() error) error { until(); return send() }
		}},
		"app": {app, func(until func()) {
			first := app.sets.Load() + 1
			app.before = func(set int32) error {
				if set == first {
					until()
				}
				return nil
			}
		}},
	} {
		for _, others := range []int{1, 2} {
			t.Run(fmt.Sprint(name, others), func(t *testing.T) {
				srv := storedServer(t, test.store)
				openPage(t, srv.URL)
				first, last := loadTab(t, srv, "/"), loadTab(t, srv, "/")
				tabs := []*serverTab{loadTab(t, srv, "/"), loadTab(t, srv, "/")}[:others]
				started := make(chan struct{})
				ctx, leave := context.WithCancel(t.Context())
				test.block(func() {
					close(started)
					for queueUsers(keyOf(srv, "/")) < 1+others {
						time.Sleep(time.Millisecond)
					}
					leave()
				})
				var wg sync.WaitGroup
				wg.Go(func() { first.change(t, func(s *storedState) { s.Saved = others }) })
				<-started
				for i, tab := range tabs {
					wg.Go(func() {
						state := tab.connSt.state.(storedState)
						if i == 0 {
							state.Note = "left"
						} else {
							state.Tags = map[string]int{"left": 1}
						}
						tab.connSt.state = state
						if !tab.h.saveFields(ctx, tab.connSt, tab.connSt.state) {
							t.Error("the save failed")
						}
					})
				}
				wg.Wait()
				last.change(t, func(*storedState) {})
				if got := has(t, srv, "/"); got.Saved != others || got.Note != "left" || len(got.Tags) != others-1 {
					t.Errorf("a change is lost: %+v", got)
				}
			})
			app.before = nil
			deleteSession(t, test.store)
		}
	}
}

// leavingStore is a store of an app that stops if the browser leaves, and it leaves now.
type leavingStore struct {
	SessionStore
	leave func()
}

func (s *leavingStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	s.leave()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return s.SessionStore.Set(ctx, session, page, data, old, new)
}

// The browser leaves whose save takes a different one with it.
func TestSaveQueue_FirstBrowserLeaves(t *testing.T) {
	store := &leavingStore{SessionStore: NewMemorySessionStore(), leave: func() {}}
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	first, other := loadTab(t, srv, "/").toSave(t), loadTab(t, srv, "/").toSave(t)
	ctx, leave := context.WithCancel(t.Context())
	store.leave = leave
	key := keyOf(srv, "/")
	defer other.join(key).leave(key)
	if err := first.write(ctx, key); err != nil || !other.taken || other.err != nil {
		t.Errorf("the saves give %v and %v, taken %v", err, other.err, other.taken)
	}
}

// A different tab changed the page. If the store has a panic or the browser leaves, core does
// not try again, and the fields stay.
func TestSave_CallsAfterAFault(t *testing.T) {
	broken := func(int32) error { panic("the store is broken") }
	ctx, leave := context.WithCancel(t.Context())
	for name, test := range map[string]struct {
		ctx    context.Context
		before func(set int32) error
		get    func(get int32) error
	}{
		"panic in Set":   {ctx: t.Context(), before: broken},
		"panic in Get":   {ctx: t.Context(), get: broken},
		"browser leaves": {ctx: ctx, before: func(int32) error { leave(); return ctx.Err() }},
	} {
		t.Run(name, func(t *testing.T) {
			store := newAppStore()
			srv := storedServer(t, store)
			for _, path := range []string{"/a", "/b"} {
				openPage(t, srv.URL+path)
				loadTab(t, srv, path).change(t, func(s *storedState) { s.Note = path })
			}
			tab := loadTab(t, srv, "/b")
			loadTab(t, srv, "/b").change(t, func(s *storedState) { s.Saved = 5 })
			tab.connSt.state = storedState{Saved: 1, Note: "/b"}
			store.sets.Store(0)
			store.before, store.answers = test.before, test.get
			if tab.h.saveFields(test.ctx, tab.connSt, tab.connSt.state) {
				t.Error("the save reports success")
			}
			if sets := store.sets.Load(); sets != 1 {
				t.Errorf("%d times Set, want 1", sets)
			}
			store.before, store.answers = nil, nil
			for _, path := range []string{"/a", "/b"} {
				if got := has(t, srv, path); got.Note != path {
					t.Errorf("%s has %+v", path, got)
				}
			}
		})
	}
}

// A fault of core itself in a save must not report success to the saves that go with it.
func TestSave_PanicOfCore(t *testing.T) {
	store := newAppStore()
	srv, tabs := store.openTabs(t, 2)
	first, other := tabs[0].toSave(t), tabs[1].toSave(t)
	other.fields = nil
	key := keyOf(srv, "/")
	defer other.join(key).leave(key)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("no panic, so this test proves nothing")
			}
		}()
		_ = first.write(t.Context(), key)
	}()
	<-other.done
	if other.err != errPanicked {
		t.Errorf("the other save gives %v", other.err)
	}
}

// refusedRead refuses the read of a whole hash.
type refusedRead struct {
	*callHook
	on atomic.Bool
}

func (h *refusedRead) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if h.on.Load() && cmd.Name() == "hgetall" {
			cmd.SetErr(redisError("NOPERM this user has no permissions to run the 'hgetall' command"))
			return cmd.Err()
		}
		return next(ctx, cmd)
	}
}

// A save that needs WATCH cannot read the session, so it writes nothing.
func TestSave_FailedReadWithWatch(t *testing.T) {
	store, _ := newRedisStore(t)
	hook := &refusedRead{callHook: &callHook{}}
	store.client.AddHook(hook)
	srv := storedServer(t, store)
	for _, path := range []string{"/a", "/b"} {
		openPage(t, srv.URL+path)
		loadTab(t, srv, path).change(t, func(s *storedState) { s.Note = path })
	}
	store.noScripts.Store(math.MaxInt64)
	hook.on.Store(true)
	r := inStore(t, store, "/b")
	if saved, err := store.Set(t.Context(), "g1", pageID("test", "", "/b"), []byte("{}"), r.version, newVersion(r.version)); saved || err == nil {
		t.Error("the save reports success")
	}
	hook.on.Store(false)
	if got := has(t, srv, "/a"); got.Note != "/a" {
		t.Errorf("/a has %+v", got)
	}
}

// The memory of a save goes to the next save, so the store must have a copy.
func TestSave_MemoryStoreHasACopy(t *testing.T) {
	store := NewMemorySessionStore()
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	tab := loadTab(t, srv, "/")
	tab.change(t, func(s *storedState) { s.Note = "first" })
	for range 20 {
		fields, err := tab.h.encodeFields("g1", storedState{Note: "later"})
		if err != nil {
			t.Fatal(err)
		}
		fields.free()
	}
	if r := inStore(t, store, "/"); !bytes.Contains(r.data, []byte(`"first"`)) {
		t.Errorf("the store has %s", r.data)
	}
}

// 100 users of one group click at the same moment. Redis gets the changes of one page together,
// and those of different pages at the same time. Before, each user waited for all others.
func TestSave_ManyUsersInRedis(t *testing.T) {
	for paths, limit := range map[int]int32{1: 4, 10: 40} {
		t.Run(fmt.Sprint(paths, " paths"), func(t *testing.T) {
			store, hook := newHookedStore(t)
			srv := storedServer(t, store)
			var tabs []*serverTab
			for i := range paths {
				openPage(t, fmt.Sprint(srv.URL, "/", i))
			}
			for i := range 100 {
				tabs = append(tabs, loadTab(t, srv, fmt.Sprint("/", i%paths)))
			}
			tabs[0].change(t, func(s *storedState) { s.Text = "" }) // Redis knows the script now
			started := make(chan struct{})
			hook.around = func(send func() error) error {
				close(started)
				for queueUsers(keyOf(srv, "/0")) < len(tabs)/paths {
					time.Sleep(time.Millisecond)
				}
				return send()
			}
			calls := hook.calls.Load()
			var wg sync.WaitGroup
			for i, tab := range tabs {
				wg.Go(func() {
					tab.change(t, func(s *storedState) {
						switch i / paths {
						case 0:
							s.Saved = i
						case 1:
							s.Tags = map[string]int{"a": i}
						default:
							s.Note = fmt.Sprint(i)
						}
					})
				})
				if i == 0 {
					<-started
				}
			}
			wg.Wait()
			if got := hook.calls.Load() - calls; got > limit && paths == 1 { // only the first path waits for all its saves
				t.Errorf("Redis got %d calls, want at most %d", got, limit)
			}
			for i := range paths {
				got := has(t, srv, fmt.Sprint("/", i))
				if got.Saved != i || got.Tags["a"] != paths+i || got.Note == "" {
					t.Errorf("/%d has %+v", i, got)
				}
			}
			// What a tab knows after such a save is right, also if a later one of the group is in the store.
			for i, tab := range tabs {
				tab.change(t, func(s *storedState) { s.Text = fmt.Sprint(i) })
				tab.connSt.known.used = time.Time{}
				tab.change(t, func(*storedState) {})
			}
			for i := range paths {
				if got := has(t, srv, fmt.Sprint("/", i)); got.Saved != i || got.Tags["a"] != paths+i {
					t.Errorf("/%d has %+v after the second save", i, got)
				}
			}
		})
	}
}

// Two saves of one page go together, and the first one knows a field of a session that ended.
func TestSave_TogetherAfterTheEndOfTheSession(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		openPage(t, srv.URL)
		a, b, c := loadTab(t, srv, "/"), loadTab(t, srv, "/"), loadTab(t, srv, "/")
		c.change(t, func(s *storedState) { s.Note = "of c" })
		a.change(t, func(s *storedState) { s.Saved = 1 }) // a now knows the note of c
		deleteSession(t, store)
		set := func(tab *serverTab, change func(s *storedState)) *fieldSave {
			state := tab.connSt.state.(storedState)
			change(&state)
			tab.connSt.state = state
			return tab.toSave(t)
		}
		saves := []*fieldSave{
			set(a, func(s *storedState) { s.Saved = 2 }),
			set(b, func(s *storedState) { s.Tags = map[string]int{"b": 1} }),
		}
		a.h.savePage(t.Context(), "g1", saves)
		for _, s := range saves {
			if s.err != nil {
				t.Error(s.err)
			}
		}
		if got := has(t, srv, "/"); got.Saved != 2 || len(got.Tags) != 1 || got.Note != "" {
			t.Errorf("the store has %+v", got)
		}
	})
}

// The session ended, and a tab saves its page again: first an empty record, and then its
// fields. A tab that loads the page between the two starts with its start values.
func TestSave_LoadBetweenTheTwoWritesOfANewSession(t *testing.T) {
	store, hook := newHookedStore(t)
	srv := storedServer(t, store)
	for _, saved := range []int{1, 2} { // the save changes no field, or one
		openPage(t, srv.URL)
		a := loadTab(t, srv, "/")
		loadTab(t, srv, "/").change(t, func(s *storedState) { s.Note = "of c" })
		a.change(t, func(s *storedState) { s.Saved = 1 }) // a now knows the note of c
		deleteSession(t, store)
		var b *serverTab
		hook.around = func(send func() error) error { // it is refused
			hook.around = func(send func() error) error { // the empty record
				err := send()
				b = startTab(t, srv, "/")
				if r := inStore(t, store, "/"); r.version == 0 || b.connSt.state.(storedState).Note != "" {
					t.Fatalf("the store has %s, so this test proves nothing", r.data)
				}
				return err
			}
			return send()
		}
		a.connSt.known.used = time.Time{} // so it also saves without a change
		a.change(t, func(s *storedState) { s.Saved = saved })
		b.change(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} })
		if got := has(t, srv, "/"); got.Saved != saved || got.Note != "" || got.Tags["b"] != 1 {
			t.Errorf("the store has %+v", got)
		}
		deleteSession(t, store)
	}
}

// Two saves go together to WATCH, and a different server saves before their transaction.
func TestSave_TogetherWithWatch(t *testing.T) {
	srvA, srvB, _, hook := twoServers(t)
	openPage(t, srvA.URL)
	loadTab(t, srvA, "/").change(t, huge)
	a1, a2 := loadTab(t, srvA, "/"), loadTab(t, srvA, "/")
	loadTab(t, srvA, "/").change(t, func(s *storedState) { s.Tags = map[string]int{"first": 1} })
	b := loadTab(t, srvB, "/")
	hook.refuse.Store(true)
	hook.afterRead = func() { b.changeBeside(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} }) }
	var saves []*fieldSave
	for i, tab := range []*serverTab{a1, a2} {
		state := tab.connSt.state.(storedState)
		if i == 0 {
			state.Saved = 5
		} else {
			state.Note = "short"
		}
		tab.connSt.state = state
		saves = append(saves, tab.toSave(t))
	}
	a1.h.savePage(t.Context(), "g1", saves)
	if hook.afterRead != nil || saves[0].err != nil || saves[1].err != nil {
		t.Fatalf("%v %v, or the second server did not save", saves[0].err, saves[1].err)
	}
	if got := has(t, srvA, "/"); got.Saved != 5 || got.Note != "short" || got.Tags["b"] != 1 {
		t.Errorf("a change is lost: %.80v", got)
	}
}

// The store hangs with the save of a tab, and the user clicks again. The old save ends while
// the new ones run, and it must not write over them.
func TestSave_TabGoesOnAfterAHang(t *testing.T) {
	for _, call := range []string{"Get", "Set"} {
		t.Run(call, func(t *testing.T) {
			store := newAppStore()
			srv, tabs := store.openTabs(t, 4)
			a, first, taker := tabs[1], tabs[2], tabs[3]
			tabs[0].change(t, func(s *storedState) { s.Note, s.Tags = "a", map[string]int{"a": 1} })
			a.change(t, func(s *storedState) { s.Saved = 1 }) // it now keeps the fields of the first tab
			if call == "Set" {
				first = loadTab(t, srv, "/") // its save needs no Get
			} else { // the server remembers no record, so that each save needs a Get
				h := srv.Config.Handler.(*liveHandler)
				clear(h.shared.records)
				h.shared.bytes = maxSharedBytes
			}
			kept := a.connSt.known.kept
			store.gets.Store(0)
			store.sets.Store(0)
			synctest.Test(t, func(t *testing.T) {
				go1, hang := make(chan struct{}), make(chan struct{})
				wait := func(n int32) error {
					switch n {
					case 1:
						<-go1
					case 2:
						<-hang
					}
					return nil
				}
				if call == "Get" {
					store.answers = wait
				} else {
					store.before = wait
				}
				var wg sync.WaitGroup
				wg.Go(func() { first.change(t, func(s *storedState) { s.Saved = 2 }) })
				synctest.Wait()
				wg.Go(func() { taker.try(t, func(s *storedState) { s.Saved = 3 }) })
				synctest.Wait()
				wg.Go(func() {
					if a.try(t, func(s *storedState) { s.Note = "on" }) {
						t.Error("a save that hangs reports success")
					}
					close(hang)
					for i := range 3 {
						a.change(t, func(s *storedState) { s.Note = fmt.Sprint(i) })
					}
				})
				synctest.Wait()
				close(go1)
				wg.Wait()
			})
			if kept["note"] == nil || kept["Tags"] == nil {
				t.Errorf("a save changed what the tab keeps: %s", kept)
			}
			if got := has(t, srv, "/"); got.Note != "2" || got.Tags["a"] != 1 {
				t.Errorf("the store has %+v", got)
			}
			a.change(t, func(s *storedState) { s.Saved = 4 })
			if got := has(t, srv, "/"); got.Saved != 4 || got.Note != "2" || got.Tags["a"] != 1 {
				t.Errorf("after one more save, the store has %+v", got)
			}
		})
	}
}

// Two handlers have a store of their own each, and the same session. A slow store stops only
// its own handler.
func TestSaveQueue_TwoStores(t *testing.T) {
	stores := []*appStore{newAppStore(), newAppStore()}
	_, slow := stores[0].openTabs(t, 1)
	srv, fast := stores[1].openTabs(t, 1)
	hang := make(chan struct{})
	started := make(chan struct{})
	stores[0].before = func(int32) error { close(started); <-hang; return nil }
	var wg sync.WaitGroup
	wg.Go(func() { slow[0].change(t, func(s *storedState) { s.Saved = 1 }) })
	<-started
	fast[0].change(t, func(s *storedState) { s.Saved = 2 })
	close(hang)
	wg.Wait()
	if got := has(t, srv, "/").Saved; got != 2 {
		t.Errorf("the second store has %d", got)
	}
}

// meetHook lets the scripts go on only when as many as meet are on their way.
type meetHook struct {
	redis.Hook
	meet  atomic.Int32
	here  atomic.Int32
	alone atomic.Bool
}

func (h *meetHook) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *meetHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (h *meetHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if want := h.meet.Load(); want > 0 && cmd.Name() == "evalsha" {
			h.here.Add(1)
			for end := time.Now().Add(5 * time.Second); h.here.Load() < want; time.Sleep(time.Millisecond) {
				if time.Now().After(end) {
					h.alone.Store(true)
					break
				}
			}
		}
		return next(ctx, cmd)
	}
}

// The saves of different pages do not wait for each other.
func TestSave_PagesAtTheSameTime(t *testing.T) {
	store, _ := newRedisStore(t)
	hook := &meetHook{}
	store.client.(*redis.Client).AddHook(hook)
	srv := storedServer(t, store)
	var tabs []*serverTab
	for i := range 5 {
		path := fmt.Sprint("/", i)
		openPage(t, srv.URL+path)
		tabs = append(tabs, loadTab(t, srv, path))
	}
	hook.meet.Store(5)
	var wg sync.WaitGroup
	for i, tab := range tabs {
		wg.Go(func() { tab.change(t, func(s *storedState) { s.Saved = i }) })
	}
	wg.Wait()
	if hook.alone.Load() {
		t.Error("a page waits for a different one")
	}
	for i := range tabs {
		if got := has(t, srv, fmt.Sprint("/", i)).Saved; got != i {
			t.Errorf("/%d has %d", i, got)
		}
	}
}

// Only a save that waits for a Redis without an answer gets the error of the one before it.
func TestSave_ErrorsThatAreNotShared(t *testing.T) {
	srv, srvB, _, hook := twoServers(t)
	openPage(t, srv.URL)
	loadTab(t, srv, "/").change(t, small)
	key := keyOf(srv, "/")
	others := 0
	for name, test := range map[string]struct {
		err  error
		fail func(leave func())
	}{
		"the error of a save that hung, and a different one has the turn": {io.ErrUnexpectedEOF, func(func()) {
			saveQueues.Lock()
			defer saveQueues.Unlock()
			saveQueues.groups[key].turn = make(chan struct{}, 1) // as after maxSaveWait
		}},
		"the browser left": {io.ErrUnexpectedEOF, func(leave func()) { leave() }},
		"changes all the time": {nil, func(func()) {
			loadTab(t, srvB, "/").changeBeside(t, func(s *storedState) { others++; s.Tags = map[string]int{"other": others} })
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a, b := loadTab(t, srv, "/"), loadTab(t, srv, "/")
			ctx, leave := context.WithCancel(t.Context())
			defer leave()
			started, tries := make(chan struct{}), 0
			var around func(func() error) error
			around = func(send func() error) error {
				if tries++; tries == 1 {
					close(started)
				}
				for queueUsers(key) < 2 {
					time.Sleep(time.Millisecond)
				}
				err := test.err
				test.fail(leave)
				if ctx.Err() == nil && (err == nil && tries <= maxSwaps || err != nil && tries < 4) { // Redis gets 4 tries
					hook.around = around
				}
				if err == nil {
					return send()
				}
				return err
			}
			hook.around = around
			var wg sync.WaitGroup
			wg.Go(func() {
				state := a.connSt.state.(storedState)
				state.Saved++
				a.connSt.state = state
				if a.h.saveFields(ctx, a.connSt, state) {
					t.Error("the first save worked")
				}
			})
			<-started
			b.change(t, func(s *storedState) { s.Note = name })
			wg.Wait()
			if got := has(t, srv, "/").Note; got != name {
				t.Errorf("the store has %q", got)
			}
		})
	}
}

// busyStore refuses each Set, as if other servers write all the time.
type busyStore struct {
	*tableStore
	others atomic.Int32
}

func (s *busyStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	if s.others.Add(-1) >= 0 {
		s.mu.Lock()
		defer s.mu.Unlock()
		row := s.rows[[2]string{session, page}]
		row.version = newVersion(old)
		s.rows[[2]string{session, page}] = row
		return false, nil
	}
	return s.tableStore.Set(ctx, session, page, data, old, new)
}

func TestChangesAllTheTime(t *testing.T) {
	for others, want := range map[int]error{300: nil, 1 << 30: errChangesAllTheTime} {
		store := &busyStore{tableStore: newTableStore()}
		srv := storedServer(t, store)
		openPage(t, srv.URL)
		tab := loadTab(t, srv, "/")
		tab.connSt.state = storedState{Saved: 1}
		save := tab.toSave(t)
		store.others.Store(int32(others))
		save.h.savePage(t.Context(), "g1", []*fieldSave{save})
		if save.err != want {
			t.Errorf("after %d others, err is %v, want %v", others, save.err, want)
		}
	}
}

// A handler remembers the last record of a page with several tabs. The memory for it has a
// limit, and the record of a session that ended goes.
func TestSave_SharedPages(t *testing.T) {
	store := newAppStore()
	srv := storedServer(t, store)
	h := srv.Config.Handler.(*liveHandler)
	turns := func(path, note string) {
		startTab(t, srv, path).change(t, func(s *storedState) { s.Saved = 1 })
		a, b := loadTab(t, srv, path), loadTab(t, srv, path)
		a.change(t, func(s *storedState) { s.Note = note })
		b.change(t, func(s *storedState) { s.Saved++ })
	}
	size := func() (n int) {
		for _, r := range h.shared.records {
			n += r.size()
		}
		if n != h.shared.bytes {
			t.Errorf("the count is %d bytes, and the records have %d", h.shared.bytes, n)
		}
		return n
	}
	turns("/large", strings.Repeat("x", maxSharedData+1))
	if len(h.shared.records) != 0 {
		t.Error("the handler remembers a large record")
	}
	for i := range 700 {
		turns(fmt.Sprint("/", i), strings.Repeat("x", 7<<10))
	}
	if n := size(); n > maxSharedBytes || n < maxSharedBytes/2 {
		t.Errorf("%d bytes, want at most %d", n, maxSharedBytes)
	}
	h.sweepStaleHTTPPages()
	if size() == 0 {
		t.Error("the records of a session in use go")
	}
	deleteSession(t, store)
	h.sweepStaleHTTPPages()
	if size() != 0 {
		t.Error("the records of a session that ended stay")
	}
}
