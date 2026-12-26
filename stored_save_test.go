package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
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
	SessionStore
	pause      time.Duration
	limit      int // of the size of a value, 0 for none
	gets, sets atomic.Int32
	before     func(set int32) error // before a Set
	answers    func(get int32) bool  // before a Get, and whether it gives the value
}

func (s *appStore) Get(ctx context.Context, groupID string) any {
	n := s.gets.Add(1)
	time.Sleep(s.pause)
	if s.answers != nil && !s.answers(n) {
		return nil
	}
	return s.SessionStore.Get(ctx, groupID)
}

func (s *appStore) Set(ctx context.Context, groupID string, state any) error {
	n := s.sets.Add(1)
	time.Sleep(s.pause)
	if s.before != nil {
		if err := s.before(n); err != nil {
			return err
		}
	}
	if s.limit > 0 && len(state.([]byte)) > s.limit {
		return errors.New("the value is too long")
	}
	return s.SessionStore.Set(ctx, groupID, state)
}

func newAppStore() *appStore { return &appStore{SessionStore: NewMemorySessionStore()} }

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
	if gets, sets := store.gets.Load(), store.sets.Load(); gets > 2 || sets > 2 {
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
				if !tab.h.saveFields(t.Context(), tab.connSt) {
					failed.Add(1)
					tab.connSt.known.used = time.Time{}
					if !tab.h.saveFields(t.Context(), tab.connSt) {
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

// A store of an app can have a limit for the size of a value. Before each path had its own
// fields, the value was small.
func TestSave_LimitOfTheStore(t *testing.T) {
	store := newAppStore()
	store.limit = 3000
	srv := storedServer(t, store)
	note := strings.Repeat("x", 1000)
	for i := range 5 {
		path := fmt.Sprintf("%s/%d", srv.URL, i)
		openPage(t, path)
		sendForm(t, path, "setNote", "note", note+fmt.Sprint(i))
		wantPage(t, openPage(t, path), fmt.Sprintf("saved-10 note-%s%d tags-0 text-", note, i))
	}

	// An error of one moment is no limit, so the other paths keep their fields.
	store = newAppStore()
	srv = storedServer(t, store)
	for _, path := range []string{"/a", "/b"} {
		openPage(t, srv.URL+path)
		sendForm(t, srv.URL+path, "setNote", "note", path)
	}
	fails := store.sets.Load() + 1
	store.before = func(set int32) error {
		if set == fails {
			return errors.New("no connection")
		}
		return nil
	}
	sendForm(t, srv.URL+"/b", "save", "n", "1")
	wantPage(t, openPage(t, srv.URL+"/a"), "saved-10 note-/a tags-0 text-")
	wantPage(t, openPage(t, srv.URL+"/b"), "saved-1 note-/b tags-0 text-")
}

// Two paths save together, and the store takes only one of them. The other tab must know that
// its change is not in the store.
func TestSave_LimitOfTheStoreForTwoPaths(t *testing.T) {
	store := newAppStore()
	srv := storedServer(t, store)
	var saves []*fieldSave
	for _, path := range []string{"/a", "/b"} {
		openPage(t, srv.URL+path)
		tab := loadTab(t, srv, path)
		tab.connSt.state = storedState{Saved: 1, Note: strings.Repeat("x", 1000)}
		saves = append(saves, tab.toSave(t))
	}
	store.limit = 1500
	saves[0].h.writeSaves(t.Context(), "g1", saves)
	if saves[0].err != errOnlyOne || saves[1].err != nil {
		t.Errorf("the saves give %v and %v", saves[0].err, saves[1].err)
	}
	if got := has(t, srv, "/b"); got.Saved != 1 {
		t.Errorf("the store has %+v", got)
	}
}

// copyStore gives an old value for some time, as a copy of a database does.
type copyStore struct {
	SessionStore
	old any
}

func (s *copyStore) Get(ctx context.Context, groupID string) any {
	if s.old != nil {
		return s.old
	}
	return s.SessionStore.Get(ctx, groupID)
}

func TestSave_LateStore(t *testing.T) {
	store := &copyStore{SessionStore: NewMemorySessionStore()}
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	a := loadTab(t, srv, "/")
	old := bytes.Clone(store.Get(t.Context(), "g1").([]byte))
	a.change(t, func(s *storedState) { s.Note = "mine" })
	store.old = old
	a.change(t, func(s *storedState) { s.Saved = 1 })
	store.old = nil
	wantPage(t, openPage(t, srv.URL), "saved-1 note-mine tags-0 text-")
}

// A read failed one time while a page loaded, so the page is empty. Before, a save of an
// open tab or of the page brought the fields back.
func TestSave_AfterAFailedLoad(t *testing.T) {
	store := &copyStore{SessionStore: NewMemorySessionStore()}
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	sendForm(t, srv.URL, "setNote", "note", "x")
	h := srv.Config.Handler.(*liveHandler)
	store.old = []byte(nil)
	_, known, ok, err := h.loadFields(t.Context(), "/", readByPage)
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

func TestNewStamp(t *testing.T) {
	ahead := newStamp(0) + 1<<50 // the clock of a different server
	for _, last := range []uint64{0, newStamp(0), ahead, 1 << 63, 1<<64 - 1} {
		for i := range 1000 {
			next := newStamp(last)
			if next == 0 || last != 0 && !olderStamp(last, next) {
				t.Fatalf("stamp %d is %x after %x", i, next, last)
			}
			last = next
		}
	}
	seen := map[uint64]bool{}
	for range 1000 {
		seen[newStamp(0)] = true
	}
	if len(seen) < 990 {
		t.Errorf("only %d of 1000 stamps differ", len(seen))
	}
	// Half of the time, the first bit of a stamp is set.
	knows := knownFields{prints: []uint64{}}
	if knows.onto(storedPage{stamp: 1 << 63, fields: []byte(`{"other":1}`)}, nil); knows.kept["other"] == nil {
		t.Error("a tab that knows no stamp takes the store for an older one, and removes a field")
	}
	// A page whose fields a limit removed starts again, with a new stamp.
	knows = knownFields{prints: []uint64{}}
	if knows.onto(storedPage{stamp: 8}, nil); knows.stamp != 0 {
		t.Error("a tab keeps the stamp of a page without fields")
	}
	// The store lost the page of a server whose clock is ahead.
	fields, err := (&jsonState[storedState]{}).EncodePersistFields(storedState{})
	if err != nil {
		t.Fatal(err)
	}
	knows = knownFields{stamp: ahead}
	knows.onto(storedPage{stamp: newStamp(0), fields: []byte(`{}`)}, nil)
	if p := knows.page(fields); !olderStamp(ahead, p.stamp) {
		t.Errorf("the new stamp %x is older than the lost one %x", p.stamp, ahead)
	}
}

func queueUsers(key queueKey) int {
	saveQueues.Lock()
	defer saveQueues.Unlock()
	if q := saveQueues.groups[key]; q != nil {
		return q.users
	}
	return 0
}

// Only one save of a session at a time uses a store of an app, and a different session does
// not wait for it.
func TestSaveQueue(t *testing.T) {
	store := newAppStore()
	srv, tabs := store.openTabs(t, 50)
	other := &serverTab{tabs[0].h, &connState{groupID: "a different session", state: storedState{}}}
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
	if n := queueUsers(queueKey{groupID: "g1"}); n != 0 {
		t.Errorf("%d users have the queue at the end", n)
	}
}

// The browser leaves while its save waits. The save goes on, alone or with others.
func TestSaveQueue_BrowserLeaves(t *testing.T) {
	redisStore, hook := newHookedStore(t)
	app := newAppStore()
	for name, test := range map[string]struct {
		store SessionStore
		key   queueKey
		block func(until func())
	}{
		"redis": {redisStore, queueKey{redisStore, "g1"}, func(until func()) {
			hook.around = func(send func() error) error { until(); return send() }
		}},
		"app": {app, queueKey{groupID: "g1"}, func(until func()) {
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
					for queueUsers(test.key) < 1+others {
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
						if !tab.h.saveFields(ctx, tab.connSt) {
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
			if s, ok := test.store.(*RedisSessionStore); ok {
				s.Delete(t.Context(), "g1")
			} else {
				app.before = nil
				app.Delete(t.Context(), "g1")
			}
		}
	}
}

// leavingStore is a store of an app that stops if the browser leaves, and it leaves now.
type leavingStore struct {
	SessionStore
	leave func()
}

func (s *leavingStore) Set(ctx context.Context, groupID string, state any) error {
	s.leave()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return s.SessionStore.Set(ctx, groupID, state)
}

// The browser leaves whose save takes a different one with it.
func TestSaveQueue_FirstBrowserLeaves(t *testing.T) {
	store := &leavingStore{SessionStore: NewMemorySessionStore(), leave: func() {}}
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	first, other := loadTab(t, srv, "/").toSave(t), loadTab(t, srv, "/").toSave(t)
	ctx, leave := context.WithCancel(t.Context())
	store.leave = leave
	key := queueKey{groupID: "g1"}
	defer other.join(key).leave(key)
	if err := first.write(ctx, key); err != nil || !other.taken || other.err != nil {
		t.Errorf("the saves give %v and %v, taken %v", err, other.err, other.taken)
	}
}

// Two paths have fields. If the store has a panic or the browser leaves, core does not try
// again, and the fields of both paths stay.
func TestSave_CallsAfterAFault(t *testing.T) {
	broken := func(int32) error { panic("the store is broken") }
	ctx, leave := context.WithCancel(t.Context())
	for name, test := range map[string]struct {
		ctx    context.Context
		before func(set int32) error
		get    func(get int32) bool
		sets   int32
	}{
		"panic in Set":   {ctx: t.Context(), before: broken, sets: 1},
		"panic in Get":   {ctx: t.Context(), get: func(int32) bool { return broken(0) == nil }, sets: 0},
		"browser leaves": {ctx: ctx, before: func(int32) error { leave(); return ctx.Err() }, sets: 1},
	} {
		t.Run(name, func(t *testing.T) {
			store := newAppStore()
			srv := storedServer(t, store)
			for _, path := range []string{"/a", "/b"} {
				openPage(t, srv.URL+path)
				loadTab(t, srv, path).change(t, func(s *storedState) { s.Note = path })
			}
			tab := loadTab(t, srv, "/b")
			tab.connSt.state = storedState{Saved: 1, Note: "/b"}
			store.sets.Store(0)
			store.before, store.answers = test.before, test.get
			if tab.h.saveFields(test.ctx, tab.connSt) {
				t.Error("the save reports success")
			}
			if sets := store.sets.Load(); sets != test.sets {
				t.Errorf("%d times Set, want %d", sets, test.sets)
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
	_, tabs := store.openTabs(t, 2)
	first, other := tabs[0].toSave(t), tabs[1].toSave(t)
	other.fields = nil
	key := queueKey{groupID: "g1"}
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
	page := storedPage{id: loadTab(t, srv, "/b").connSt.known.id, stamp: newStamp(0), fields: []byte("{}")}
	hook.on.Store(true)
	if store.change(t.Context(), "g1", errNeedsChange, func(v *storedValue) { v.put(page, time.Now()) }) == nil {
		t.Error("the save reports success")
	}
	hook.on.Store(false)
	if got := has(t, srv, "/a"); got.Note != "/a" {
		t.Errorf("/a has %+v", got)
	}
}

// The memory of a save goes to the next save, so the store must have a copy.
func TestSave_MemoryStoreHasACopy(t *testing.T) {
	for _, by := range []storeReader{readByPage, readByOther} { // with a page, and without one
		store := NewMemorySessionStore()
		h := storedServer(t, store).Config.Handler.(*liveHandler)
		_, known, _, err := h.loadFields(t.Context(), "/", by)
		if err != nil {
			t.Fatal(err)
		}
		if (known.id == "") != (by == readByOther) {
			t.Fatalf("the tab has the page %q", known.id)
		}
		tab := &serverTab{h, &connState{groupID: "g1", state: storedState{}, known: known}}
		tab.change(t, func(s *storedState) { s.Note = "first" })
		for range 20 {
			fields, err := h.encodeFields("g1", storedState{Note: "later"})
			if err != nil {
				t.Fatal(err)
			}
			fields.free()
		}
		if v := store.getValue("g1").(storedValue); !bytes.Contains(v.fields, []byte(`"first"`)) || v.raw != nil {
			t.Errorf("the store has %s", v.fields)
		}
	}
}

// 100 users of one group click at the same moment. Redis gets the changes of one page together,
// and those of different pages at the same time. Before, each user waited for all others.
func TestSave_ManyUsersInRedis(t *testing.T) {
	for paths, limit := range map[int]int32{1: 3, 10: 21} {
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
				for queueUsers(queueKey{store, "g1"}) < len(tabs) {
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
			if got := hook.calls.Load() - calls; got > limit {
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
		// In the millisecond of the first page load, b can take the new page of a for an older one.
		time.Sleep(20 * time.Millisecond)
		store.Delete(t.Context(), "g1")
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
		if memory, ok := store.(*MemorySessionStore); ok {
			for _, s := range saves { // it gets each save alone
				_, s.err = memory.save(t.Context(), "g1", *s)
			}
		} else {
			a.h.writeSaves(t.Context(), "g1", saves)
		}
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

// The session ended, and a tab saves its page again: first with the note of a different tab,
// and then without it. A tab that loads the page between the two does not bring the note back.
func TestSave_LoadBetweenTheTwoWritesOfANewSession(t *testing.T) {
	store, hook := newHookedStore(t)
	srv := storedServer(t, store)
	for _, saved := range []int{1, 2} { // the save changes no field, or one
		openPage(t, srv.URL)
		a := loadTab(t, srv, "/")
		loadTab(t, srv, "/").change(t, func(s *storedState) { s.Note = "of c" })
		a.change(t, func(s *storedState) { s.Saved = 1 }) // a now knows the note of c
		store.Delete(t.Context(), "g1")
		var b *serverTab
		hook.around = func(send func() error) error {
			hook.around = nil
			err := send()
			b = loadTab(t, srv, "/")
			return err
		}
		a.connSt.known.used = time.Time{} // so it also saves without a change
		a.change(t, func(s *storedState) { s.Saved = saved })
		if state := b.connSt.state.(storedState); state.Note != "of c" {
			t.Fatalf("the tab loaded %+v, so this test proves nothing", state)
		}
		b.change(t, func(s *storedState) { s.Tags = map[string]int{"b": 1} })
		if got := has(t, srv, "/"); got.Saved != saved || got.Note != "" || got.Tags["b"] != 1 {
			t.Errorf("the store has %+v", got)
		}
		store.Delete(t.Context(), "g1")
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
	a1.h.writeSaves(t.Context(), "g1", saves)
	if hook.afterRead != nil || saves[0].err != nil || saves[1].err != nil {
		t.Fatalf("%v %v, or the second server did not save", saves[0].err, saves[1].err)
	}
	if got := has(t, srvA, "/"); got.Saved != 5 || got.Note != "short" || got.Tags["b"] != 1 {
		t.Errorf("a change is lost: %.80v", got)
	}
}

// A store that takes the value and gives an error has no limit for the size. The other paths
// stay.
func TestSave_UnknownResultIsNoLimit(t *testing.T) {
	for name, late := range map[string]error{"timeout": context.DeadlineExceeded, "other": errors.New("a copy failed")} {
		t.Run(name, func(t *testing.T) {
			inner := NewMemorySessionStore()
			store := &lateStore{SessionStore: inner}
			srv := storedServer(t, store)
			for _, path := range []string{"/other", "/"} {
				openPage(t, srv.URL+path)
				loadTab(t, srv, path).change(t, func(s *storedState) { s.Note = path })
			}
			a := loadTab(t, srv, "/")
			store.late = late
			if a.try(t, func(s *storedState) { s.Saved = 1 }) {
				t.Error("a save with an error reports success")
			}
			store.late = nil
			if got := has(t, srv, "/other"); got.Note != "/other" {
				t.Errorf("the other path has %+v", got)
			}
			// A store that did not take the value in time can still take it later.
			slow := newAppStore()
			slow.SessionStore = inner
			slow.before = func(int32) error { return late }
			b := loadTab(t, storedServer(t, slow), "/")
			slow.sets.Store(0)
			b.try(t, func(s *storedState) { s.Saved = 2 })
			if sets, want := slow.sets.Load(), map[string]int32{"timeout": 2, "other": 3}[name]; sets != want {
				t.Errorf("%d times Set, want %d", sets, want)
			}
		})
	}
	// The store also does not answer to the read after the two errors.
	store := newAppStore()
	srv := storedServer(t, store)
	for _, path := range []string{"/other", "/"} {
		openPage(t, srv.URL+path)
		loadTab(t, srv, path).change(t, func(s *storedState) { s.Note = path })
	}
	a := loadTab(t, srv, "/")
	store.gets.Store(0)
	store.sets.Store(0)
	store.answers = func(get int32) bool { return get == 1 }
	store.before = func(set int32) error {
		if set <= 2 {
			return errors.New("no connection")
		}
		return nil
	}
	if a.try(t, func(s *storedState) { s.Saved = 1 }) {
		t.Error("a save without an answer reports success")
	}
	store.answers = nil
	if got := has(t, srv, "/other"); got.Note != "/other" {
		t.Errorf("the other path has %+v", got)
	}
	if !valueToSave([]byte(`{"broken`), "g1").none {
		t.Error("a value that nobody can read counts as a value of a different save")
	}
}

// The store hangs with the save of a tab, and the user clicks again. The old save ends while
// the new ones run.
func TestSave_TabGoesOnAfterAHang(t *testing.T) {
	for _, call := range []string{"Get", "Set"} {
		t.Run(call, func(t *testing.T) {
			store := newAppStore()
			srv, tabs := store.openTabs(t, 2)
			openPage(t, srv.URL+"/other")
			first, taker := loadTab(t, srv, "/other"), loadTab(t, srv, "/other")
			tabs[0].change(t, func(s *storedState) { s.Note, s.Tags = "a", map[string]int{"a": 1} })
			tabs[1].change(t, func(s *storedState) { s.Saved = 1 }) // it now keeps the fields of the first tab
			kept := tabs[1].connSt.known.kept
			store.gets.Store(0)
			store.sets.Store(0)
			synctest.Test(t, func(t *testing.T) {
				go1, hang := make(chan struct{}), make(chan struct{})
				wait := func(n int32) {
					switch n {
					case 1:
						<-go1
					case 2:
						<-hang
					}
				}
				if call == "Get" {
					store.answers = func(get int32) bool { wait(get); return true }
				} else {
					store.before = func(set int32) error { wait(set); return nil }
				}
				var wg sync.WaitGroup
				wg.Go(func() { first.change(t, func(s *storedState) { s.Saved = 2 }) })
				synctest.Wait()
				wg.Go(func() { taker.try(t, func(s *storedState) { s.Saved = 3 }) })
				synctest.Wait()
				wg.Go(func() {
					if tabs[1].try(t, func(s *storedState) { s.Note = "on" }) {
						t.Error("a save that hangs reports success")
					}
					close(hang)
					for i := range 3 {
						tabs[1].change(t, func(s *storedState) { s.Note = fmt.Sprint(i) })
					}
				})
				synctest.Wait()
				close(go1)
				wg.Wait()
			})
			if kept["Note"] == nil && kept["note"] == nil || kept["Tags"] == nil {
				t.Errorf("a save changed what the tab keeps: %s", kept)
			}
			// The old save can write over the new ones, as in each store without a compare. The
			// next save of the tab repairs it.
			tabs[1].change(t, func(s *storedState) { s.Saved = 4 })
			// But after a Get that hung, the old save counts as a newer change of a different tab.
			got := has(t, srv, "/")
			if note := got.Note == "2" || call == "Get" && got.Note == "on"; got.Saved != 4 || !note || got.Tags["a"] != 1 {
				t.Errorf("the store has %+v", got)
			}
		})
	}
}

// Two handlers have a store of their own each, and the same session.
func TestSaveQueue_TwoStores(t *testing.T) {
	stores := []*appStore{newAppStore(), newAppStore()}
	_, tabs := stores[0].openTabs(t, 2)
	_, more := stores[1].openTabs(t, 1)
	started := make(chan struct{})
	stores[0].before = func(set int32) error {
		if set == 1 {
			close(started)
			for queueUsers(queueKey{groupID: "g1"}) < 3 {
				time.Sleep(time.Millisecond)
			}
		}
		return nil
	}
	var wg sync.WaitGroup
	for i, tab := range append(tabs, more...) {
		wg.Go(func() { tab.change(t, func(s *storedState) { s.Saved = 100 + i }) })
		if i == 0 {
			<-started
		}
	}
	wg.Wait()
	if stores[1].sets.Load() != 1 {
		t.Errorf("the second store got %d saves", stores[1].sets.Load())
	}
	if v, err := parseStored(stores[1].Get(t.Context(), "g1").([]byte)); err != nil || !bytes.Contains(v.fields, []byte(`"Saved":102`)) {
		t.Errorf("the second store has %s %v", v.fields, err)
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

// The saves of different pages that go together do not wait for each other.
func TestSave_PagesAtTheSameTime(t *testing.T) {
	store, _ := newRedisStore(t)
	hook := &meetHook{}
	store.client.(*redis.Client).AddHook(hook)
	srv := storedServer(t, store)
	var saves []*fieldSave
	for i := range 5 {
		path := fmt.Sprint("/", i)
		openPage(t, srv.URL+path)
		tab := loadTab(t, srv, path)
		tab.connSt.state = storedState{Saved: i}
		saves = append(saves, tab.toSave(t))
	}
	hook.meet.Store(5)
	saves[0].h.writeSaves(t.Context(), "g1", saves)
	if hook.alone.Load() {
		t.Error("a page waits for a different one")
	}
	for i, s := range saves {
		if got := has(t, srv, fmt.Sprint("/", i)).Saved; got != i || s.err != nil {
			t.Errorf("/%d has %d, %v", i, got, s.err)
		}
	}
}

// Only a save that waits for a Redis without an answer gets the error of the one before it.
func TestSave_ErrorsThatAreNotShared(t *testing.T) {
	store, hook := newHookedStore(t)
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	loadTab(t, srv, "/").change(t, small)
	key := queueKey{store, "g1"}
	for name, fail := range map[string]func(leave func()) error{
		"the error of a save that hung, and a different one has the turn": func(func()) error {
			saveQueues.Lock()
			defer saveQueues.Unlock()
			saveQueues.groups[key].turn = make(chan struct{}, 1) // as after maxSaveWait
			return io.ErrUnexpectedEOF
		},
		"the browser left":     func(leave func()) error { leave(); return io.ErrUnexpectedEOF },
		"changes all the time": func(func()) error { return errChangesAllTheTime },
	} {
		t.Run(name, func(t *testing.T) {
			a, b := loadTab(t, srv, "/"), loadTab(t, srv, "/")
			ctx, leave := context.WithCancel(t.Context())
			defer leave()
			started, tries := make(chan struct{}), 0
			var around func(func() error) error
			around = func(func() error) error {
				if tries++; tries == 1 {
					close(started)
				}
				for queueUsers(key) < 2 {
					time.Sleep(time.Millisecond)
				}
				err := fail(leave)
				if tries < 4 && ctx.Err() == nil { // a save tries 4 times
					hook.around = around
				}
				return err
			}
			hook.around = around
			var wg sync.WaitGroup
			wg.Go(func() {
				state := a.connSt.state.(storedState)
				state.Saved++
				a.connSt.state = state
				if a.h.saveFields(ctx, a.connSt) {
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
