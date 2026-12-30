package session

import (
	"log/slog"
	"reflect"
	"slices"
	"sync"
)

// Feed brings the events of one source to the pages that follow it. Each page follows one
// room, and "" is the room of a feed without rooms. An event costs time only for the pages of
// its room. The zero value is ready.
//
// A page can be of any handler. No code of the app runs while Feed holds a lock.
type Feed struct {
	mu    sync.RWMutex
	rooms map[string]*feedRoom
}

type feedRoom struct {
	name  string
	users int // pages that are in it, or on their way in or out. Feed.mu guards it

	mu    sync.Mutex // Send has it until each page has the event, so all pages have one order
	pages []*Follower
}

// Event is one event of a Feed. All pages have the same one.
type Event struct {
	Value any
	size  int
}

const (
	// A page that has more events of one stream to apply is behind. The events that its loop
	// took do not count.
	maxWaiting      = 256
	maxWaitingBytes = 1 << 20
)

// Follower is one stream of one page. It has the events that wait for the loop of the page,
// so a stream with many events takes no room from a different one.
type Follower struct {
	conn *Connection
	key  string // of the stream, for the log
	room *feedRoom
	at   int // the place in room.pages, or -1 after Leave. room.mu guards it

	mu      sync.Mutex
	waiting []*Event
	size    int    // of waiting
	last    uint64 // the number of the last event that waited
	entry   *Entry // the newest one, until the loop takes it
	behind  bool   // it takes no events until Resume
}

// Entry is the place of a stream in the queue of its page. The loop applies there the events
// that wait, up to a number. So no event comes before an older request.
type Entry struct {
	req   DispatchRequest
	of    *Follower
	upTo  uint64
	after uint32    // the requests of the connection when the entry was made
	first [1]*Event // the memory of Follower.waiting for one event, which is the usual case
}

// Follow gives conn the events of a room from now on, until Leave. The caller must call Leave
// when the connection closes. key is the name of the stream in the log.
func (f *Feed) Follow(conn *Connection, room, key string) *Follower {
	f.mu.Lock()
	r := f.rooms[room]
	if r == nil {
		if f.rooms == nil {
			f.rooms = map[string]*feedRoom{}
		}
		r = &feedRoom{name: room}
		f.rooms[room] = r
	}
	r.users++
	f.mu.Unlock()

	p := &Follower{conn: conn, key: key, room: r}
	r.mu.Lock()
	p.at = len(r.pages)
	r.pages = append(r.pages, p)
	r.mu.Unlock()
	return p
}

// Leave ends the stream. Its waiting events go away. A second call does nothing.
func (f *Feed) Leave(p *Follower) {
	r := p.room
	r.mu.Lock()
	if p.at < 0 {
		r.mu.Unlock()
		return
	}
	end := len(r.pages) - 1
	r.pages[p.at] = r.pages[end]
	r.pages[p.at].at = p.at
	r.pages[end] = nil
	r.pages = r.pages[:end]
	p.at = -1
	r.mu.Unlock()

	p.mu.Lock()
	p.waiting, p.size = nil, 0
	p.mu.Unlock()

	f.mu.Lock()
	if r.users--; r.users == 0 {
		delete(f.rooms, r.name)
	}
	f.mu.Unlock()
}

// Send gives value to each page of a room. It never waits for a page.
func (f *Feed) Send(room string, value any) {
	f.mu.RLock()
	r := f.rooms[room]
	f.mu.RUnlock()
	if r == nil {
		return
	}
	e := &Event{Value: value, size: sizeOf(value)}
	var behind []*Follower
	r.mu.Lock()
	for _, p := range r.pages {
		if !p.add(e) {
			behind = append(behind, p)
		}
	}
	r.mu.Unlock()
	for _, p := range behind { // before the log, which can wait
		if p.conn.Reload != nil {
			p.conn.Reload()
		}
	}
	for _, p := range behind {
		slog.Warn("A page is too far behind a stream, so it forgets the waiting events and runs Mount again",
			slog.String("stream", p.key),
			slog.String("group_id", p.conn.GroupID))
	}
}

// add returns false if the page is now behind.
func (p *Follower) add(e *Event) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.behind {
		return true
	}
	if n := len(p.waiting); n == maxWaiting || n > 0 && p.size+e.size > maxWaitingBytes {
		p.waiting, p.size, p.behind = nil, 0, true
		return false
	}
	// Read before the entry goes into the queue. A request that comes between the two then
	// makes one entry more, and never one too few.
	if n := p.conn.requests.Load(); p.entry == nil || p.entry.after != n {
		p.entry = &Entry{of: p, after: n}
		p.entry.req.Events = p.entry
		if p.waiting == nil {
			p.waiting = p.entry.first[:0]
		}
		p.conn.EnqueueDispatchMerged(&p.entry.req)
	}
	p.waiting = append(p.waiting, e)
	p.size += e.size
	p.last++
	p.entry.upTo = p.last
	return true
}

// Take is for the loop, at the place of the entry in the queue. It gives nothing if an older
// entry had the events, or if they went away.
func (e *Entry) Take() []*Event {
	betweenSteps()
	p := e.of
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entry == e {
		p.entry = nil
	}
	later := int(p.last - e.upTo)
	n := len(p.waiting) - later
	if n <= 0 {
		return nil
	}
	taken := p.waiting[:n:n]
	if later == 0 {
		p.waiting, p.size = nil, 0
		return taken
	}
	p.waiting = slices.Clone(p.waiting[n:]) // so that the taken events can go away
	for _, e := range taken {
		p.size -= e.size
	}
	return taken
}

// Resume is for the start of a Mount, which reads the data after each event that a page
// behind forgot.
func (p *Follower) Resume() {
	p.mu.Lock()
	p.behind = false
	p.mu.Unlock()
}

// follower is nil for a request that is not of a stream.
func (e *Entry) follower() *Follower {
	if e == nil {
		return nil
	}
	return e.of
}

// sizeOf counts the value with its texts and slices. It does not look behind a pointer or
// into a slice: the app can change this memory under a lock that core does not know.
func sizeOf(value any) int {
	v := reflect.ValueOf(value)
	if !v.IsValid() {
		return 0
	}
	return int(v.Type().Size()) + sizeBehind(v)
}

func sizeBehind(v reflect.Value) (size int) {
	switch v.Kind() {
	case reflect.String:
		return v.Len()
	case reflect.Slice:
		return v.Len() * int(v.Type().Elem().Size())
	case reflect.Struct:
		for i := range v.NumField() {
			size += sizeBehind(v.Field(i))
		}
	}
	return size
}
