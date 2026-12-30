package session

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// feedPage plays a page. Its loop writes down what it gets, in the order of the queue.
type feedPage struct {
	conn    *Connection
	reloads atomic.Int32
	stop    chan struct{} // the loop waits for it, if it is not nil
	pause   func()

	mu  sync.Mutex
	got []any // the values of events, and each other *DispatchRequest
}

func newFeedPage(r *ConnectionRegistry) *feedPage {
	p := &feedPage{conn: &Connection{GroupID: "g"}}
	p.conn.Reload = func() { p.reloads.Add(1) }
	p.conn.Turn = func() {
		if p.stop != nil {
			<-p.stop
		}
		for {
			select {
			case req := <-p.conn.DispatchChan:
				p.run(req)
				if p.pause != nil {
					p.pause()
				}
			default:
				if p.conn.EndTurn() {
					return
				}
			}
		}
	}
	r.Register(p.conn, 1)
	return p
}

func (p *feedPage) run(req *DispatchRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if req.Events == nil {
		p.got = append(p.got, req)
		return
	}
	for _, e := range req.Events.Take() {
		p.got = append(p.got, e.Value)
	}
}

func (p *feedPage) list() []any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.got)
}

// text is what the page got, with the name of each request.
func (p *feedPage) text() string {
	var s []string
	for _, v := range p.list() {
		if req, ok := v.(*DispatchRequest); ok {
			v = req.Action
		}
		s = append(s, fmt.Sprint(v))
	}
	return strings.Join(s, " ")
}

func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !is(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("this never comes: " + what)
		}
	}
}

func feedRegistry(queue int) *ConnectionRegistry {
	r := NewConnectionRegistry()
	r.SetDispatchBufferSize(queue)
	return r
}

type numbered struct{ sender, n, published int }

// TestFeedOrder: for each sender, no event comes before an older request. The events of a
// feed keep their order, none is lost, and all pages have the same order.
func TestFeedOrder(t *testing.T) {
	for name, queue := range map[string]int{"room in the queue": 4096, "a full queue": 2} {
		t.Run(name, func(t *testing.T) {
			const senders, calls = 4, 1000
			r, f := feedRegistry(queue), &Feed{}
			pages := []*feedPage{newFeedPage(r), newFeedPage(r)}
			var arrived atomic.Int64 // at both pages
			for _, p := range pages {
				defer r.Unregister(p.conn)
				defer f.Leave(f.Follow(p.conn, "", "s"))
				random := rand.New(rand.NewPCG(1, uint64(queue)))
				p.pause = func() {
					if random.IntN(8) == 0 {
						time.Sleep(50 * time.Microsecond)
					}
				}
				p.conn.FirstTurn()
			}
			events := func(p *feedPage) (list []numbered) {
				for _, v := range p.list() {
					if e, ok := v.(numbered); ok {
						list = append(list, e)
					}
				}
				return list
			}
			// A page that is behind forgets events, so the senders wait before that.
			var sent atomic.Int64
			var over atomic.Bool
			defer over.Store(true)
			go func() {
				for !over.Load() {
					arrived.Store(int64(min(len(events(pages[0])), len(events(pages[1])))))
					time.Sleep(100 * time.Microsecond)
				}
			}()
			var all sync.WaitGroup
			var published [senders]int
			for s := range senders {
				random := rand.New(rand.NewPCG(uint64(s), uint64(queue)))
				all.Go(func() {
					n := 0
					for range calls {
						if random.IntN(2) == 0 {
							published[s]++
							for _, p := range pages {
								p.conn.EnqueueDispatch(&DispatchRequest{Action: fmt.Sprint("p", s), Data: map[string]any{"s": s, "n": published[s]}})
							}
							continue
						}
						for late := time.Now().Add(10 * time.Second); sent.Load()-arrived.Load() > maxWaiting-2*senders; time.Sleep(50 * time.Microsecond) {
							if time.Now().After(late) {
								t.Error("the events do not arrive")
								return
							}
						}
						sent.Add(1)
						n++
						f.Send("", numbered{s, n, published[s]})
					}
				})
			}
			all.Wait()
			for _, p := range pages {
				eventually(t, "the last event", func() bool { return len(events(p)) == int(sent.Load()) })
				var last, before, newest [senders]int
				for _, v := range p.list() {
					switch v := v.(type) {
					case numbered:
						if v.n != last[v.sender]+1 {
							t.Fatalf("event %d of sender %d comes after %d", v.n, v.sender, last[v.sender])
						}
						last[v.sender], before[v.sender] = v.n, v.published
					case *DispatchRequest:
						s, n := v.Data["s"].(int), v.Data["n"].(int)
						if n <= before[s] {
							t.Fatalf("sender %d: the event after request %d comes before request %d", s, before[s], n)
						}
						newest[s] = n
					}
				}
				if p.reloads.Load() > 0 {
					t.Error("a page was behind, so the test proves nothing")
				}
				eventually(t, "the last request of each sender", func() bool {
					list := p.list()
					for s := range senders {
						if !slices.ContainsFunc(list, func(v any) bool {
							req, ok := v.(*DispatchRequest)
							return ok && req.Data["s"] == s && req.Data["n"] == published[s]
						}) {
							return false
						}
					}
					return true
				})
			}
			if !slices.Equal(events(pages[0]), events(pages[1])) {
				t.Error("two pages have the events in a different order")
			}
		})
	}
}

// TestFeedSteps lets a Send come between two steps of core.
func TestFeedSteps(t *testing.T) {
	between := func(t *testing.T, do func()) {
		var did atomic.Bool // do comes to the hook again
		hook := func() {
			if !did.Swap(true) {
				do()
			}
		}
		afterFirstStep.Store(&hook)
		t.Cleanup(func() { afterFirstStep.Store(nil) })
	}
	for name, queue := range map[string]int{"room in the queue": 8, "a full queue": 1} {
		t.Run("a request counts after it is in line/"+name, func(t *testing.T) {
			r, f := feedRegistry(queue), &Feed{}
			p := newFeedPage(r)
			defer r.Unregister(p.conn)
			defer f.Leave(f.Follow(p.conn, "", "s"))
			p.conn.EnqueueDispatch(&DispatchRequest{Action: "old"})
			between(t, func() { f.Send("", "event1") })
			p.conn.EnqueueDispatch(&DispatchRequest{Action: "publish"})
			f.Send("", "event2")
			p.conn.FirstTurn()
			eventually(t, "event2", func() bool { return strings.Contains(p.text(), "event2") })
			if got := p.text(); strings.Index(got, "event2") < strings.Index(got, "publish") {
				t.Errorf("the page got %q, so event2 comes before an older request", got)
			}
		})
	}
	t.Run("the loop takes an entry with the lock", func(t *testing.T) {
		r, f := feedRegistry(8), &Feed{}
		p := newFeedPage(r)
		defer r.Unregister(p.conn)
		defer f.Leave(f.Follow(p.conn, "", "s"))
		f.Send("", "event1")
		between(t, func() { f.Send("", "event2") })
		p.conn.FirstTurn()
		eventually(t, "both events", func() bool { return p.text() == "event1 event2" })
	})
}

// TestFeedOneEntry: a stream has one entry in the queue while no request comes, and one entry
// in a full queue.
func TestFeedOneEntry(t *testing.T) {
	r, f := feedRegistry(4), &Feed{}
	p := newFeedPage(r)
	defer r.Unregister(p.conn)
	defer f.Leave(f.Follow(p.conn, "", "s"))
	for i := range 20 {
		f.Send("", i)
	}
	if n := len(p.conn.DispatchChan); n != 1 {
		t.Errorf("20 events have %d places in the queue, want 1", n)
	}
	for i := range 20 {
		p.conn.EnqueueDispatch(&DispatchRequest{Action: "publish"})
		f.Send("", 20+i)
	}
	p.conn.heldMu.Lock()
	held := len(p.conn.held)
	p.conn.heldMu.Unlock()
	if held > 2 {
		t.Errorf("the page holds %d requests, want at most the action and the stream", held)
	}
	p.conn.FirstTurn()
	eventually(t, "all events", func() bool {
		n := 0
		for _, v := range p.list() {
			if v == n {
				n++
			}
		}
		return n == 40
	})
}

// TestFeedTwoStreams: a noisy stream takes no event away from a quiet one of the same page.
func TestFeedTwoStreams(t *testing.T) {
	r := feedRegistry(1)
	var noisy, quiet Feed
	p := newFeedPage(r)
	defer r.Unregister(p.conn)
	loud := noisy.Follow(p.conn, "", "noisy")
	defer noisy.Leave(loud)
	defer quiet.Leave(quiet.Follow(p.conn, "", "quiet"))
	p.conn.EnqueueDispatch(&DispatchRequest{Action: "busy"})
	for i := range 100 {
		for range 10 {
			noisy.Send("", "noise")
		}
		quiet.Send("", i)
	}
	if p.reloads.Load() != 1 {
		t.Errorf("the page got %d marks, want 1 of the noisy stream", p.reloads.Load())
	}
	p.conn.FirstTurn()
	eventually(t, "the last event of the quiet stream", func() bool { return slices.Contains(p.list(), any(99)) })
	n := 0
	for _, v := range p.list() {
		if i, ok := v.(int); ok {
			if i != n {
				t.Fatalf("the quiet stream has %d after %d events", i, n)
			}
			n++
		}
	}
}

// TestFeedTwoStreamsHeld: in a full queue, the entry of one stream does not replace the entry
// of a different one.
func TestFeedTwoStreamsHeld(t *testing.T) {
	r := feedRegistry(1)
	var one, two Feed
	p := newFeedPage(r)
	defer r.Unregister(p.conn)
	defer one.Leave(one.Follow(p.conn, "", "one"))
	defer two.Leave(two.Follow(p.conn, "", "two"))
	for range 3 { // one is in the queue, and queueHeld has one more
		p.conn.EnqueueDispatch(&DispatchRequest{Action: "busy"})
	}
	one.Send("", "one")
	two.Send("", "two")
	p.conn.FirstTurn()
	eventually(t, "the event of each stream", func() bool { return strings.HasSuffix(p.text(), "one two") })
}

func TestFeedBehind(t *testing.T) {
	const kb = 1 << 10
	for name, c := range map[string]struct {
		events []any
		behind bool
	}{
		"256 events":                  {events: slices.Repeat([]any{1}, 256)},
		"257 events":                  {events: slices.Repeat([]any{1}, 257), behind: true},
		"1 MB":                        {events: []any{strings.Repeat("a", 1000*kb-16), strings.Repeat("a", 24*kb-16)}},
		"1 MB and one byte":           {events: []any{strings.Repeat("a", 1000*kb-16), strings.Repeat("a", 24*kb-15)}, behind: true},
		"one event of 2 MB":           {events: []any{strings.Repeat("a", 2048*kb)}},
		"one of 2 MB and a small one": {events: []any{make([]byte, 2048*kb), 1}, behind: true},
	} {
		t.Run(name, func(t *testing.T) {
			r, f := feedRegistry(4), &Feed{}
			p := newFeedPage(r)
			defer r.Unregister(p.conn)
			s := f.Follow(p.conn, "", "s")
			defer f.Leave(s)
			for _, e := range c.events {
				f.Send("", e)
			}
			if is := p.reloads.Load() == 1; is != c.behind {
				t.Fatalf("the page is behind: %v, want %v", is, c.behind)
			}
			if c.behind {
				for range 1_000_000 {
					f.Send("", 1)
				}
				if len(s.waiting) != 0 || s.size != 0 || p.reloads.Load() != 1 {
					t.Errorf("the page behind keeps %d events with %d bytes and got %d marks, want 0, 0 and 1", len(s.waiting), s.size, p.reloads.Load())
				}
				s.Resume()
				f.Send("", "after")
			}
			p.conn.FirstTurn()
			want := len(c.events)
			if c.behind {
				want = 1
			}
			eventually(t, "the events", func() bool { return len(p.list()) >= want })
			if got := p.list(); len(got) != want || c.behind && got[0] != "after" {
				t.Errorf("%d events arrive, want %d", len(got), want)
			}
			if !c.behind && p.reloads.Load() != 0 {
				t.Error("the page got a mark")
			}
			// What the loop took does not count any more.
			for range 3 {
				before := len(p.list())
				for range maxWaiting / 2 {
					f.Send("", 1)
				}
				eventually(t, "more events", func() bool { return len(p.list()) == before+maxWaiting/2 })
			}
			if s.size != 0 {
				t.Errorf("a stream without events counts %d bytes", s.size)
			}
		})
	}
}

// TestFeedTakesAPart: the events after a newer request stay, with their size.
func TestFeedTakesAPart(t *testing.T) {
	r, f := feedRegistry(8), &Feed{}
	p := newFeedPage(r)
	defer r.Unregister(p.conn)
	s := f.Follow(p.conn, "", "s")
	defer f.Leave(s)
	f.Send("", "a")
	f.Send("", "bb")
	p.conn.EnqueueDispatch(&DispatchRequest{Action: "publish"})
	f.Send("", "ccc")
	p.run(<-p.conn.DispatchChan)
	if want := sizeOf("ccc"); p.text() != "a bb" || s.size != want {
		t.Errorf("the page has %q, and %d bytes wait, want %d", p.text(), s.size, want)
	}
	p.conn.FirstTurn()
	eventually(t, "the rest", func() bool { return p.text() == "a bb publish ccc" })
}

type lockedEvent struct {
	mu   sync.Mutex
	text []string
}

// TestFeedReadsNoSharedMemory: the app changes an event under its own lock. With -race.
func TestFeedReadsNoSharedMemory(t *testing.T) {
	r, f := feedRegistry(4), &Feed{}
	p := newFeedPage(r)
	defer r.Unregister(p.conn)
	defer f.Leave(f.Follow(p.conn, "", "s"))
	e := &lockedEvent{}
	rows := []string{""}
	var all sync.WaitGroup
	all.Go(func() {
		for range 100 {
			e.mu.Lock()
			e.text = append(e.text, "text")
			rows[0] += "a"
			e.mu.Unlock()
		}
	})
	for range 100 {
		f.Send("", e)
		f.Send("", rows)
	}
	all.Wait()
}

func TestFeedEventSize(t *testing.T) {
	type inner struct {
		text string
		rows []int32
	}
	for _, c := range []struct {
		value any
		want  int
	}{
		{nil, 0},
		{int64(1), 8},
		{"abc", 16 + 3},
		{[]byte("abcd"), 24 + 4},
		{inner{"abc", make([]int32, 5)}, 40 + 3 + 20},
		{struct {
			a inner
			b *inner
			c map[string]int
			d any
		}{a: inner{text: "ab"}, b: &inner{text: "abc"}, d: "abc"}, 40 + 2 + 8 + 8 + 16},
		{&inner{text: "abc"}, 8},
	} {
		if got := sizeOf(c.value); got != c.want {
			t.Errorf("%#v has %d bytes, want %d", c.value, got, c.want)
		}
	}
}

// TestFeedRooms: an event reaches each page of its room, and no other page.
func TestFeedRooms(t *testing.T) {
	r := feedRegistry(4)
	var chat, audit Feed
	type place struct {
		feed *Feed
		room string
	}
	places := []place{{&chat, ""}, {&chat, "room/1"}, {&chat, "room/2"}, {&audit, "room/1"}, {&audit, ""}}
	pages := map[place][]*feedPage{}
	var streams []*Follower
	for range 3 {
		for _, at := range places {
			p := newFeedPage(r)
			defer r.Unregister(p.conn)
			p.conn.FirstTurn()
			pages[at] = append(pages[at], p)
			streams = append(streams, at.feed.Follow(p.conn, at.room, "s"))
		}
	}
	for i, at := range places {
		at.feed.Send(at.room, i)
	}
	chat.Send("room/3", "nobody")
	for i, at := range places {
		for _, p := range pages[at] {
			eventually(t, "the event of the room", func() bool { return p.text() == fmt.Sprint(i) })
		}
	}

	// A page moves from room 1 to room 2.
	moved := pages[places[1]][0]
	chat.Leave(streams[1])
	chat.Leave(streams[1])
	streams[1] = chat.Follow(moved.conn, "room/2", "s")
	chat.Send("room/1", "one")
	chat.Send("room/2", "two")
	eventually(t, "the event of the new room", func() bool { return moved.text() == "1 two" })
	for _, p := range pages[places[1]][1:] {
		eventually(t, "the event of the old room", func() bool { return p.text() == "1 one" })
	}
	for i, s := range streams {
		places[i%len(places)].feed.Leave(s)
	}
	if len(chat.rooms)+len(audit.rooms) != 0 {
		t.Errorf("empty rooms stay: %v %v", chat.rooms, audit.rooms)
	}
}

// TestFeedLeave: the events that wait for a page do not arrive after it left.
func TestFeedLeave(t *testing.T) {
	r, f := feedRegistry(4), &Feed{}
	p := newFeedPage(r)
	defer r.Unregister(p.conn)
	old := f.Follow(p.conn, "room/1", "s")
	f.Send("room/1", "old")
	f.Leave(old)
	defer f.Leave(f.Follow(p.conn, "room/2", "s"))
	f.Send("room/1", "old")
	f.Send("room/2", "new")
	p.conn.FirstTurn()
	eventually(t, "the event of the new room", func() bool { return strings.Contains(p.text(), "new") })
	if p.text() != "new" {
		t.Errorf("the page got %q", p.text())
	}
}

// TestFeedManySends: pages come and go while many goroutines send. A page gets each event
// that was sent while it was in the room.
func TestFeedManySends(t *testing.T) {
	const senders, rooms, pages, visits = 8, 10, 100, 10
	r, f := feedRegistry(4), &Feed{}
	type counts [senders]atomic.Int64
	var begun, done [rooms]counts
	var end atomic.Bool
	var sending, open sync.WaitGroup
	for s := range senders {
		random := rand.New(rand.NewPCG(uint64(s), 0))
		sending.Go(func() {
			for !end.Load() {
				room := random.IntN(rooms)
				n := begun[room][s].Add(1)
				f.Send(fmt.Sprint("room/", room), [3]int{room, s, int(n)})
				done[room][s].Store(n)
				time.Sleep(20 * time.Microsecond)
			}
		})
	}
	for i := range pages {
		random := rand.New(rand.NewPCG(uint64(i), 1))
		open.Go(func() {
			for range visits {
				room := random.IntN(rooms)
				p := newFeedPage(r)
				p.conn.FirstTurn()
				stream := f.Follow(p.conn, fmt.Sprint("room/", room), "s")
				var from, to [senders]int
				for s := range senders {
					from[s] = int(begun[room][s].Load())
				}
				time.Sleep(time.Duration(random.IntN(3000)) * time.Microsecond)
				for s := range senders {
					to[s] = int(done[room][s].Load())
				}
				var last [senders]int
				has := func() bool {
					last = [senders]int{}
					for _, v := range p.list() {
						e := v.([3]int)
						if e[0] != room || last[e[1]] == 0 && e[2] > from[e[1]]+1 || last[e[1]] != 0 && e[2] != last[e[1]]+1 {
							t.Errorf("a page of room %d has %v after %d, and it came at %d", room, e, last[e[1]], from[e[1]])
							return true
						}
						last[e[1]] = e[2]
					}
					for s := range senders {
						if to[s] > from[s] && last[s] < to[s] {
							return false
						}
					}
					return true
				}
				for late := time.Now().Add(20 * time.Second); !has(); time.Sleep(time.Millisecond) {
					if time.Now().After(late) {
						t.Errorf("a page of room %d has the events until %v, want %v (behind: %d)", room, last, to, p.reloads.Load())
						break
					}
				}
				f.Leave(stream)
				r.Unregister(p.conn)
			}
		})
	}
	open.Wait()
	end.Store(true)
	sending.Wait()
	if len(f.rooms) != 0 {
		t.Errorf("rooms without a page stay: %v", f.rooms)
	}
}

// TestFeedEmptyRoom: a page that follows a room while the last one leaves is in the room that
// the next Send finds.
func TestFeedEmptyRoom(t *testing.T) {
	var f Feed
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			for range 20_000 {
				p := f.Follow(&Connection{}, "room/1", "s")
				f.Send("room/1", 1)
				p.mu.Lock()
				got := len(p.waiting) > 0 || p.behind // of the events of the others
				p.mu.Unlock()
				f.Leave(p)
				if !got {
					t.Error("a page does not get the event of its room")
					return
				}
			}
		})
	}
	all.Wait()
	if len(f.rooms) != 0 {
		t.Error("an empty room stays")
	}
}

// TestFeedClosedPage: Send does not wait for a closed or a stuck page.
func TestFeedClosedPage(t *testing.T) {
	r, f := feedRegistry(1), &Feed{}
	closed, stuck, works := newFeedPage(r), newFeedPage(r), newFeedPage(r)
	stuck.stop = make(chan struct{})
	before := runtime.NumGoroutine()
	for _, p := range []*feedPage{closed, stuck, works} {
		defer f.Leave(f.Follow(p.conn, "", "s"))
	}
	r.Unregister(closed.conn)
	defer r.Unregister(works.conn)
	defer r.Unregister(stuck.conn)
	defer close(stuck.stop)
	stuck.conn.FirstTurn()
	works.conn.FirstTurn()
	for i := range 1000 {
		f.Send("", i)
		eventually(t, "the event at the page that works", func() bool { return len(works.list()) == i+1 })
	}
	if stuck.reloads.Load() != 1 {
		t.Errorf("the stuck page got %d marks, want 1", stuck.reloads.Load())
	}
	if n := runtime.NumGoroutine() - before; n > 5 {
		t.Errorf("1,000 events made %d goroutines", n)
	}
}
