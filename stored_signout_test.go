package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// Tab b has a private field that tab a keeps for it. Tab b closes and tab a signs out, but one
// or more calls to Redis fail. The field must not come back, also not with a later save.
func TestSignOut_LostAnswer(t *testing.T) {
	t.Parallel()
	for name, private := range map[string]string{"small": "PRIVATE", "large": "PRIVATE" + strings.Repeat("x", largeData)} {
		for how, fails := range map[string]func(call, nth int) (sent, fault bool){
			"no fault":              func(int, int) (bool, bool) { return true, false },
			"one answer gets lost":  func(call, nth int) (bool, bool) { return true, call == nth },
			"one call never comes":  func(call, nth int) (bool, bool) { return call != nth, call == nth },
			"all calls after it":    func(call, nth int) (bool, bool) { return call <= nth, call > nth },
			"all answers after it":  func(call, nth int) (bool, bool) { return true, call > nth },
			"four answers after it": func(call, nth int) (bool, bool) { return true, call > nth && call <= nth+4 },
		} {
			t.Run(name+" "+how, func(t *testing.T) {
				for nth := 1; nth <= 6; nth++ {
					store, hook := newHookedStore(t)
					srv := storedServer(t, store)
					openPage(t, srv.URL)
					b := loadTab(t, srv, "/")
					a := openTab(t, srv, "/", "g1")
					b.change(t, func(s *storedState) { s.Note = private })
					a.do(t, "save", "n", 3) // a now keeps the note of b
					call := 0
					var around func(send func() error) error
					around = func(send func() error) error {
						hook.around = around
						call++
						sent, fault := fails(call, nth)
						err := error(nil)
						if sent {
							err = send()
						}
						if fault {
							return io.ErrUnexpectedEOF
						}
						return err
					}
					hook.around = around
					a.do(t, "signOut", "", nil)
					hook.around = nil
					if inStore(t, store, "/").version == 0 && call < 2 {
						t.Fatal("no save after the end of the session, so this test proves nothing")
					}
					// If Redis is away for longer than the Delete, the app gets an error of it.
					deleted := !strings.Contains(how, "all calls") || nth > 1
					for i := range 2 {
						if got := openPage(t, srv.URL); deleted && strings.Contains(got, "PRIVATE") {
							t.Errorf("call %d, load %d: the next person sees %.60s", nth, i, got)
						}
						a.do(t, "setText", "text", "later")
						a.do(t, "tag", "", nil)
					}
				}
			})
		}
	}
}

// An app does not call Delete at a sign-out, and only empties its state. Tab a does not know
// the private field of tab b, so nothing says that this field changed.
func TestSignOut_EmptyState(t *testing.T) {
	empty := map[string]func(s *storedState){
		"a new state":       func(s *storedState) { *s = storedState{Text: "bye"} },
		"the start values":  func(s *storedState) { *s = storedState{Saved: 10} },
		"each field":        func(s *storedState) { s.Saved, s.Note, s.Tags = 0, "", nil },
		"an empty map":      func(s *storedState) { *s = storedState{Tags: map[string]int{}} },
		"nothing was there": func(s *storedState) { *s = storedState{} },
		"nothing changed":   func(s *storedState) { *s = storedState{Saved: 10} },
	}
	withEachStore(t, func(t *testing.T, store SessionStore) {
		for name, clear := range empty {
			srv := storedServer(t, store)
			openPage(t, srv.URL)
			a, b := loadTab(t, srv, "/"), loadTab(t, srv, "/")
			if strings.HasPrefix(name, "nothing") {
				a.connSt.state = storedState{Saved: 10, Text: "of the user"} // no stored field
			} else {
				a.change(t, func(s *storedState) { s.Saved = 5 })
			}
			b.change(t, func(s *storedState) { s.Note = "PRIVATE" })
			a.change(t, func(s *storedState) { s.Text = "x" }) // a usual save keeps it
			if got := has(t, srv, "/"); got.Note != "PRIVATE" {
				t.Errorf("%s: a click of tab a removes the newer field of tab b: %+v", name, got)
			}
			a.change(t, clear)
			for range 2 {
				if got := openPage(t, srv.URL); strings.Contains(got, "PRIVATE") {
					t.Errorf("%s: the next person sees %s", name, got)
				}
				a.change(t, func(s *storedState) { s.Text += "later" })
			}
			deleteSession(t, store)
		}
	})
}

// The first try to store the empty state fails, and the next click stores it.
func TestSignOut_EmptyStateAfterAnError(t *testing.T) {
	store := newAppStore()
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	a, b := loadTab(t, srv, "/"), loadTab(t, srv, "/")
	b.change(t, func(s *storedState) { s.Note = "PRIVATE" })
	a.change(t, func(s *storedState) { s.Saved = 5 })
	store.before = func(int32) error { return errors.New("no connection") }
	if a.try(t, func(s *storedState) { *s = storedState{} }) {
		t.Error("a save with an error reports success")
	}
	store.before = nil
	a.change(t, func(s *storedState) { s.Tags = map[string]int{"next": 1} })
	wantPage(t, openPage(t, srv.URL), "saved-0 note- tags-1 text-")
}

// A click on the page a and a sign-out with Delete at the same moment. The field of a closed
// page never comes back, and also not the one of a closed tab of the page a.
func TestSignOut_AtTheMomentOfASave(t *testing.T) {
	t.Parallel()
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		for i := range 100 {
			deleteSession(t, store)
			for _, path := range []string{"/closed", "/a"} {
				openPage(t, srv.URL+path)
				loadTab(t, srv, path).change(t, func(s *storedState) { s.Note = "PRIVATE" })
			}
			a := loadTab(t, srv, "/a")
			a.connSt.state = storedState{Saved: 10} // as a tab that loaded before the note came
			a.connSt.known.prints = nil
			if fields, err := a.h.encodeFields("g1", a.connSt.state); err == nil {
				a.connSt.known.prints = fields.prints
				fields.free()
			}
			var wg sync.WaitGroup
			wg.Go(func() {
				time.Sleep(time.Duration(rand.IntN(300)) * time.Microsecond)
				a.change(t, func(s *storedState) { s.Saved = i })
			})
			wg.Go(func() {
				time.Sleep(time.Duration(rand.IntN(300)) * time.Microsecond)
				if err := store.Delete(context.Background(), "g1"); err != nil {
					t.Error(err)
				}
			})
			wg.Wait()
			a.change(t, func(s *storedState) { s.Tags = map[string]int{"a": 1} })
			for _, path := range []string{"/closed", "/a"} {
				if r := inStore(t, store, path); strings.Contains(string(r.data), "PRIVATE") {
					t.Fatalf("%d: %s has %s", i, path, r.data)
				}
			}
		}
	})
}

// columnStore keeps only the fields that it knows, as a table with a column for each does. So
// core finds no origin in its records.
type columnStore struct{ *tableStore }

func (s columnStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	object, _, _ := strings.Cut(string(data), ","+recordKey)
	return s.tableStore.Set(ctx, session, page, []byte(object+"}"), old, new)
}

// CheckSessionStore finds such a store. An app that does not use the check still gets what
// v0.39.12 gave it, and the page /b never shows the fields of /a.
func TestSave_StoreWithColumns(t *testing.T) {
	store := columnStore{newTableStore()}
	srv := storedServer(t, store)
	for i, path := range []string{"/a", "/b"} {
		wantPage(t, openPage(t, srv.URL+path), "saved-10 note- tags-0 text-")
		tab := openTab(t, srv, path, "g1")
		tab.do(t, "save", "n", i)
		tab.do(t, "setNote", "note", "x")
	}
	wantPage(t, openPage(t, srv.URL+"/a"), "saved-0 note-x tags-0 text-")
	wantPage(t, openPage(t, srv.URL+"/b"), "saved-1 note-x tags-0 text-")
	if CheckSessionStore(t.Context(), store) == nil {
		t.Error("the check finds nothing")
	}
}

// The store gives no answer for a long time, while each of four tabs changes its field two
// times. The first values must not go over the second ones.
func TestSave_NoOldValueAfterAHang(t *testing.T) {
	store := newAppStore()
	srv := storedServer(t, store)
	synctest.Test(t, func(t *testing.T) {
		for trial := range 60 {
			random := rand.New(rand.NewPCG(uint64(trial), 1))
			openPageOf := func() { startTab(t, srv, "/").change(t, func(*storedState) {}) }
			openPageOf()
			tabs := []*serverTab{loadTab(t, srv, "/"), loadTab(t, srv, "/"), loadTab(t, srv, "/")}
			fields := []func(s *storedState, v int){
				func(s *storedState, v int) { s.Saved = v },
				func(s *storedState, v int) { s.Note = fmt.Sprint(v) },
				func(s *storedState, v int) { s.Tags = map[string]int{"v": v} },
			}
			back := time.Now().Add(time.Duration(4+random.IntN(30)) * time.Second)
			var one sync.Mutex
			hang := func(int32) error {
				one.Lock()
				wait := time.Until(back) + time.Duration(random.IntN(100))*time.Millisecond
				one.Unlock()
				time.Sleep(wait)
				return nil
			}
			store.before, store.answers = hang, hang
			var wg sync.WaitGroup
			for i, tab := range tabs {
				wg.Go(func() {
					time.Sleep(time.Duration(i*50) * time.Millisecond)
					tab.try(t, func(s *storedState) { fields[i](s, 1) })
					tab.try(t, func(s *storedState) { fields[i](s, 2) })
				})
			}
			wg.Wait()
			store.before, store.answers = nil, nil
			for _, tab := range tabs { // each clicks one more time
				tab.change(t, func(s *storedState) { s.Text += "x" })
			}
			if got := has(t, srv, "/"); got.Saved != 2 || got.Note != "2" || got.Tags["v"] != 2 {
				t.Errorf("trial %d: the store has %+v", trial, got)
			}
			deleteSession(t, store)
		}
	})
}
