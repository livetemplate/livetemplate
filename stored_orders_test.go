package livetemplate

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// These tests run the real code of the saves in random orders of its store calls, with the
// clock of synctest. Two servers have one store, and their clocks can differ. A field says who
// wrote it: "old" is the person before the sign-out, and "new" the one after it.

type ordersState struct {
	F0 string `lvt:"persist,sync"`
	F1 string `lvt:"persist"`
	F2 string `lvt:"persist"`
}

func (s *ordersState) field(i int) *string { return []*string{&s.F0, &s.F1, &s.F2}[i] }

// orders decides which store call comes next.
type orders struct {
	*testing.T
	*rand.Rand
	*tableStore
	servers [2]*liveHandler
	sync    bool          // else a save replaces the changes of the other tab
	skew    time.Duration // of the second server
	running bool
	queue   sync.Mutex // the actors begin at the same moment
	waiting []chan struct{}
	lies    bool // a Set can work and give an error
	calls   []string
	faults  []string
}

func (o *orders) step(what string, args ...any) {
	if o.running {
		c := make(chan struct{})
		o.queue.Lock()
		o.waiting = append(o.waiting, c)
		o.queue.Unlock()
		<-c
	}
	o.calls = append(o.calls, fmt.Sprintf(what, args...))
}

// run runs the actors at the same time.
func (o *orders) run(actors ...func()) {
	o.running = true
	var left atomic.Int32
	left.Store(int32(len(actors)))
	for _, actor := range actors {
		go func() {
			defer left.Add(-1)
			actor()
		}()
	}
	for {
		synctest.Wait()
		if left.Load() == 0 {
			break
		}
		time.Sleep(time.Duration(1+o.IntN(5)) * time.Millisecond)
		if n := len(o.waiting); n > 0 {
			i := o.IntN(n)
			c := o.waiting[i]
			o.waiting = slices.Delete(o.waiting, i, i+1)
			close(c)
		}
	}
	o.running = false
}

func (o *orders) wait(most time.Duration) { time.Sleep(time.Duration(o.Int64N(int64(most)))) }

func (o *orders) fault(what string) {
	if !slices.Contains(o.faults, what) {
		o.faults = append(o.faults, what)
	}
}

// skewedStore is the store as a server sees it whose clock differs: all versions are shifted,
// so its own time is right.
type skewedStore struct {
	at     **orders
	server int
}

func (s skewedStore) shift(by time.Duration, data []byte, version int64) ([]byte, int64) {
	if s.server == 0 || version == 0 || by == 0 {
		return data, version
	}
	shift := by.Milliseconds() << versionRandom
	if r := readRecord(data, version); r.origin != 0 {
		data = appendTail(bytes.TrimSuffix(bytes.Clone(data[:len(data)-tailSize]), []byte(",")), r.origin+shift, r.used, r.loaded)
	}
	return data, version + shift
}

func (s skewedStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	o := *s.at
	o.step("server %d gets %s", s.server, session)
	data, version, err := o.Get(ctx, session, page)
	data, version = s.shift(-o.skew, data, version)
	return data, version, err
}

func (s skewedStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	o := *s.at
	o.step("server %d sets %s %x -> %x %s", s.server, session, old, new, data)
	_, old = s.shift(o.skew, nil, old)
	data, new = s.shift(o.skew, data, new)
	saved, err := o.Set(ctx, session, page, data, old, new)
	o.calls = append(o.calls, fmt.Sprint(saved))
	if o.lies && saved && o.IntN(4) == 0 {
		return false, io.ErrUnexpectedEOF
	}
	return saved, err
}

func (s skewedStore) Delete(ctx context.Context, session string) error {
	o := *s.at
	o.step("server %d deletes %s", s.server, session)
	return o.Delete(ctx, session)
}

func (s skewedStore) List(context.Context) ([]string, error) { return nil, nil }

type ordersTab struct {
	*orders
	h      *liveHandler
	connSt *connState
	who    string
	gone   bool // core refused it
}

const ordersPage = "page"

// load is a page load. If set is not negative, Mount sets this field.
func (o *orders) load(who string, server, set int) *ordersTab {
	h := o.servers[server]
	state, known, ok, err := h.loadPage(o.Context(), "u", ordersPage, "", readByPage)
	if err == nil && !ok {
		state, err = h.freshState("u", &known)
	}
	if err != nil {
		o.Fatal(err)
	}
	tab := &ordersTab{o, h, &connState{groupID: "u", state: state, known: known}, who, false}
	if who == "new" && strings.Contains(fmt.Sprint(state), "old") {
		o.fault("the next person sees an old field")
	}
	if set >= 0 {
		tab.set(set, "mount")
	}
	tab.gone = !h.saveFields(o.Context(), tab.connSt, nil)
	return tab
}

func (tab *ordersTab) set(i int, value string) {
	state := tab.connSt.state.(ordersState)
	*state.field(i) = tab.who + " " + value
	tab.connSt.state = state
}

// click is an action that sets a field.
func (tab *ordersTab) click(i int, value string) {
	before := tab.connSt.state
	tab.set(i, value)
	tab.gone = !tab.h.saveFields(tab.Context(), tab.connSt, before)
}

func (o *orders) end(server int) {
	if _, err := (coreStore{o.servers[server].config.SessionStore}).end(o.Context(), "u"); err != nil {
		o.fault(err.Error())
	}
}

// fields gives the fields in the store, or nil.
func (o *orders) fields() []string {
	data, version, _ := o.Get(o.Context(), "u", ordersPage)
	r := readRecord(data, version)
	raw, err := r.fields()
	if err != nil {
		o.Fatal(err)
	}
	if len(raw) == 0 {
		return nil
	}
	var fields []string
	for _, name := range []string{"F0", "F1", "F2"} {
		fields = append(fields, strings.Trim(string(raw[name]), `"`))
	}
	return fields
}

const changeIsLost = "a change is lost"

func (o *orders) want(what string, fields ...string) {
	if what == changeIsLost && !o.sync {
		return
	}
	for i, got := range o.fields() {
		if fields[i] != "" && got != fields[i] {
			o.fault(what)
		}
	}
	if o.fields() == nil {
		o.fault(what)
	}
}

func (o *orders) noOldField() {
	if strings.Contains(fmt.Sprint(o.fields()), "old") {
		o.fault("an old field is in the store")
	}
}

// v03912 is a save of v0.39.12, whose version is a part of a hash.
func (o *orders) v03912() {
	o.step("v0.39.12 sets")
	o.rows[[2]string{"u", ordersPage}] = tableRow{o.Int64N(1 << 40), `{"F0":"old 50","F1":"old 51","F2":"old 52"}`}
}

var orderTests = []struct {
	name string
	do   func(o *orders)
}{
	{"a sign-out, and then old tabs click", func(o *orders) {
		a, b := o.load("old", 0, 1), o.load("old", 1, 2)
		o.wait(5 * time.Minute)
		b.click(1, "5")
		o.wait(5 * time.Minute)
		o.run(func() { o.end(0) }, func() { a.click(0, "7") })
		o.wait(10 * time.Minute)
		var next *ordersTab
		if o.IntN(2) == 0 {
			next = o.load("new", o.IntN(2), 0)
		}
		for range 2 {
			a.click(0, "8")
			b.click(1, "9")
			o.wait(5 * time.Minute)
		}
		if next != nil {
			if next.click(2, "1"); next.gone {
				o.fault("the next person is refused")
			}
		}
		o.noOldField()
	}},
	{"a sign-out, the next person, and a sync reaches an old tab", func(o *orders) {
		a := o.load("old", 1, 1)
		o.wait(5 * time.Minute)
		o.end(0)
		o.wait(5 * time.Minute)
		o.load("new", 0, 0)
		a.h.syncFromStore(a.connSt)
		a.click(1, "9")
		_ = o.Delete(o.Context(), "u") // the limit of 50 pages, or a loss
		a.click(1, "10")
		o.noOldField()
	}},
	{"a second sign-out within a day", func(o *orders) {
		o.end(0)
		time.Sleep(2 * time.Minute)
		o.wait(time.Hour)
		a := o.load("old", 1, 1)
		time.Sleep(2 * time.Minute)
		o.wait(5 * time.Minute)
		o.end(0)
		o.wait(5 * time.Minute)
		a.click(0, "3")
		o.noOldField()
	}},
	{"a sign-out while two old tabs load again", func(o *orders) {
		o.load("old", 0, 0)
		o.wait(5 * time.Minute)
		var a, b *ordersTab
		o.run(func() { o.end(1) }, func() { a = o.load("old", 0, -1) }, func() { b = o.load("old", 1, -1); b.click(2, "1") })
		time.Sleep(2 * time.Minute)
		o.end(0) // a page can load before the browser has the new cookie, so only this one counts
		o.wait(5 * time.Minute)
		o.run(func() { a.click(1, "2") }, func() { b.click(1, "2") })
		if o.IntN(2) == 0 {
			a.click(2, "3")
		}
		// A tab that found no record at its start can store what it changes later.
		if got := fmt.Sprint(o.fields()); strings.Contains(got, "old mount") || strings.Contains(got, "old 1") {
			o.fault("an old field is in the store")
		}
	}},
	{"v0.39.12 writes beside two tabs, then a sign-out, and one click after it", func(o *orders) {
		a, b := o.load("old", 0, 1), o.load("old", 1, 2)
		o.run(func() { a.click(1, "3") }, o.v03912, func() { b.click(2, "3") })
		o.wait(5 * time.Minute)
		o.run(func() { o.end(0) }, func() { a.click(1, "4") }, func() { b.click(2, "4") })
		o.wait(5 * time.Minute)
		a.click(0, "9")
		b.click(0, "9")
		o.noOldField()
	}},
	{"pages load a value of v0.39.12, then a sign-out, the next person, and old clicks", func(o *orders) {
		if o.IntN(2) == 0 {
			o.end(o.IntN(2))
			time.Sleep(5 * time.Minute)
			o.wait(5 * time.Minute)
		}
		o.v03912()
		a, b := o.load("old", 0, -1), o.load("old", 1, -1)
		o.run(func() { a.click(1, "3") }, func() { b.click(2, "3") })
		if a.gone || b.gone {
			o.fault("a click before the sign-out is refused")
			return
		}
		o.want(changeIsLost, "", "old 3", "old 3")
		time.Sleep(2 * time.Minute)
		o.wait(10 * time.Minute)
		o.end(o.IntN(2))
		o.wait(5 * time.Minute)
		if o.IntN(2) == 0 {
			o.load("new", o.IntN(2), 0)
		}
		a.click(0, "9")
		b.click(0, "9")
		o.noOldField()
	}},
	{"a new sign-in within a minute, and two tabs load at the same moment", func(o *orders) {
		o.end(o.IntN(2))
		if o.skew == 0 {
			time.Sleep(time.Millisecond)
		} else {
			time.Sleep(time.Minute) // the clocks differ by less
		}
		o.wait(2 * time.Minute)
		var a, b *ordersTab
		o.run(func() { a = o.load("new", 0, 0); a.click(1, "1") }, func() { b = o.load("new", 1, 0); b.click(2, "1") })
		if a.gone || b.gone {
			o.fault("a click of the new session is refused")
		}
		o.want(changeIsLost, "new mount", "new 1", "new 1")
	}},
	{"two tabs, and the answers of the store get lost", func(o *orders) {
		a, b := o.load("old", 0, 0), o.load("old", 1, 0)
		o.lies = true
		clicks := func(tab *ordersTab, i int) func() {
			return func() {
				for n := range 3 {
					tab.click(i, fmt.Sprint(n+1))
				}
				for tab.gone {
					tab.click(i, "3")
				}
			}
		}
		o.run(clicks(a, 1), clicks(b, 2))
		o.want(changeIsLost, "old mount", "old 3", "old 3")
	}},
	{"three tabs, and the store loses all data or goes back", func(o *orders) {
		tabs := []*ordersTab{o.load("old", 0, -1), o.load("old", 1, -1), o.load("old", 0, -1)}
		for i, tab := range tabs {
			tab.click(i, "1")
		}
		key := [2]string{"u", ordersPage}
		older := o.rows[key]
		tabs[0].click(0, "2")
		time.Sleep(20 * time.Millisecond) // many saves in one millisecond have versions of a later one
		if delete(o.rows, key); o.IntN(2) == 0 {
			o.rows[key] = older
		}
		var clicks []func()
		for i, tab := range tabs {
			clicks = append(clicks, func() { tab.click(i, "3") })
		}
		o.run(clicks...)
		if o.skew == 0 { // see Known gaps
			o.want(changeIsLost, "old 3", "old 3", "old 3")
		}
	}},
	{"one tab, and the store goes back", func(o *orders) {
		a := o.load("old", 0, 0)
		key := [2]string{"u", ordersPage}
		older := o.rows[key]
		a.click(1, "1")
		o.wait(5 * time.Minute)
		o.rows[key] = older
		a.click(2, "1")
		o.want("a field that the tab shows is gone", "old mount", "old 1", "old 1")
	}},
}

func testOrders(t *testing.T, runs int, skew time.Duration) {
	old := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(old) })
	for i := range 2 * len(orderTests) {
		test, sync := orderTests[i/2], i%2 == 0 // the fields with sync, or alone
		t.Run(fmt.Sprintf("%s, sync %v", test.name, sync), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var at *orders
				var servers [2]*liveHandler
				for i := range servers {
					servers[i] = Must(New("orders", WithParseText(`<p>{{.F0}}</p>`), WithSessionStore(skewedStore{&at, i}))).
						Handle(&struct{}{}, AsState(&ordersState{})).(*liveHandler)
					fields := servers[i].persistable.PersistFields()
					for i := range fields {
						fields[i].sync = sync
					}
				}
				defer func() {
					for _, h := range servers {
						_ = h.Shutdown(t.Context())
					}
				}()
				failed := 0
				for seed := range uint64(runs) {
					at = &orders{T: t, sync: sync, Rand: rand.New(rand.NewPCG(seed, 1)), tableStore: newTableStore(), servers: servers}
					if skew > 0 {
						at.skew = time.Duration(at.Int64N(int64(2*skew))) - skew
					}
					test.do(at)
					if len(at.faults) == 0 {
						continue
					}
					if failed++; failed == 1 {
						t.Errorf("seed %d: %s, with a clock that differs by %v\n%s", seed, at.faults, at.skew, strings.Join(at.calls, "\n"))
					}
				}
				if failed > 0 {
					t.Errorf("%d of %d orders are wrong", failed, runs)
				}
			})
		})
	}
}

// A person signs out and signs in again as the same user. The mark is there, and a page load,
// a post and a WebSocket save their fields.
func TestEndMark_SameUserSignsInAgain(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		openPage(t, srv.URL)
		old := loadTab(t, srv, "/")
		old.change(t, func(s *storedState) { s.Note = "old" })
		for i := range 2 {
			if _, err := (coreStore{store}).end(t.Context(), "g1"); err != nil {
				t.Fatal(err)
			}
			time.Sleep(2 * time.Millisecond) // the new person needs longer
			if i == 0 {
				openPage(t, srv.URL)
				if old.try(t, func(s *storedState) { s.Tags = map[string]int{"old": 1} }) {
					t.Error("core stores the click of an old tab")
				}
				sendForm(t, srv.URL, "save", "n", "1")
				ws := openTab(t, srv, "/", "g1")
				ws.do(t, "setNote", "note", "new")
				wantPage(t, openPage(t, srv.URL), "saved-1 note-new tags-0 text-")
			} else { // without a page load
				ws := openTab(t, srv, "/", "g1")
				ws.do(t, "setNote", "note", "live")
				wantPage(t, openPage(t, srv.URL), "saved-10 note-live tags-0 text-")
			}
		}
		if names, err := store.List(t.Context()); err != nil {
			t.Error(err)
		} else if _, isApp := store.(*tableStore); !isApp && !slices.Equal(names, []string{"g1"}) {
			t.Errorf("List gives the marks as sessions: %v", names)
		}
	})
}

// A page takes over a value of v0.39.12. After a sign-out, a click in this tab stores nothing.
func TestEndMark_ValueOfV03912(t *testing.T) {
	store, _ := newRedisStore(t)
	srv := storedServer(t, store)
	releasedWrite(t, store, `{"Saved":3,"note":"old","Tags":null}`)
	a, b := loadTab(t, srv, "/"), loadTab(t, srv, "/")
	a.change(t, func(s *storedState) { s.Saved = 4 }) // b never saved, so it knows no origin
	time.Sleep(2 * time.Millisecond)
	if _, err := (coreStore{store}).end(t.Context(), "g1"); err != nil {
		t.Fatal(err)
	}
	for _, next := range []bool{false, true} {
		if next {
			openPage(t, srv.URL)
		}
		for _, tab := range []*serverTab{a, b} {
			if tab.try(t, func(s *storedState) { s.Tags = map[string]int{"old": 1} }) {
				t.Error("core stores the click of an old tab")
			}
		}
		wantPage(t, openPage(t, srv.URL), "saved-10 note- tags-0 text-")
	}
}

// In a Redis Cluster, the session and its mark can be on two servers. If only the one with the
// session starts again from an older file, the old fields are there, and the mark too.
func TestEndMark_OlderSession(t *testing.T) {
	store := newTableStore()
	srv := storedServer(t, store)
	openPage(t, srv.URL)
	tab := loadTab(t, srv, "/")
	tab.change(t, func(s *storedState) { s.Note = "old" })
	older := maps.Clone(store.rows)
	tab.change(t, func(s *storedState) { s.Note = "old too" })
	if _, err := (coreStore{store}).end(t.Context(), "g1"); err != nil {
		t.Fatal(err)
	}
	maps.Copy(store.rows, older)
	if tab.try(t, func(s *storedState) { s.Saved = 5 }) {
		t.Error("core stores the click of an old tab")
	}
}

// A user can choose a name that core uses, and a very long one.
func TestEndMark_NamesOfSessions(t *testing.T) {
	app, memory := coreStore{newTableStore()}, coreStore{NewMemorySessionStore()}
	long := strings.Repeat("a", 300)
	seen := map[string]string{}
	for _, group := range []string{"alice", "lvt-end:alice", "lvt-name:lvt-end:alice", long, long + "b", "lvt-long:x"} {
		name := app.session(group)
		for _, name := range []string{name, endSessions + sessionHash(name)} {
			if len(name) > maxSessionName {
				t.Errorf("%.20s has a name of %d bytes", group, len(name))
			}
			if other, ok := seen[name]; ok {
				t.Errorf("%.20s and %.20s have the same name %s", group, other, name)
			}
			seen[name] = group
		}
	}
	if got := memory.session(long); got != long {
		t.Errorf("the memory store gets the name %s", got)
	}
}

func TestEndMark_AllOrders(t *testing.T) { testOrders(t, 2000, 0) }

func TestEndMark_Clocks(t *testing.T) { testOrders(t, 2000, 30*time.Second) }
