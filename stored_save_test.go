package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// appStore is the store of an app, with a time for each call.
type appStore struct {
	SessionStore
	pause      time.Duration
	limit      int // of the size of a value, 0 for none
	gets, sets atomic.Int32
	before     func(set int32) error // before a Set
}

func (s *appStore) Get(ctx context.Context, groupID string) any {
	s.gets.Add(1)
	time.Sleep(s.pause)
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

// lateStore gives an old value for some time, as a copy of a database does.
type lateStore struct {
	SessionStore
	old any
}

func (s *lateStore) Get(ctx context.Context, groupID string) any {
	if s.old != nil {
		return s.old
	}
	return s.SessionStore.Get(ctx, groupID)
}

func TestSave_LateStore(t *testing.T) {
	store := &lateStore{SessionStore: NewMemorySessionStore()}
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
	store := &lateStore{SessionStore: NewMemorySessionStore()}
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	sendForm(t, srv.URL, "setNote", "note", "x")
	h := srv.Config.Handler.(*liveHandler)
	store.old = []byte(nil)
	_, known, ok, err := h.loadFields(t.Context(), "g1", "/", readByPage)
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
	last := uint64(0)
	seen := map[uint64]bool{}
	for range 1000 {
		next := newStamp(last)
		if next <= last {
			t.Fatalf("%x comes after %x", next, last)
		}
		last = next
		seen[newStamp(0)] = true
	}
	if len(seen) < 990 {
		t.Errorf("only %d of 1000 stamps differ", len(seen))
	}
	if future := uint64(1) << 63; newStamp(future) <= future {
		t.Error("a stamp of a server with a clock that is ahead")
	}
}
