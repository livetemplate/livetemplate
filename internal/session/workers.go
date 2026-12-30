package session

import (
	"context"
	"runtime"
	"runtime/pprof"
	"slices"
	"sync"
	"time"
)

// Workers are goroutines that wait for the next piece of work, so that an idle connection
// needs none of its own. A new goroutine would do the same work, but each new one has a
// small stack, and Go must copy it to a larger one before a message goes out.
//
// There is no limit for their number, because a piece of work can wait: a method of the
// app for a database, or a writer for a slow browser. While work is left, a worker is
// always on its way to it, so work that waits holds up no other.
type Workers struct {
	mu     sync.Mutex
	users  int       // connections. The idle workers end with the last one
	ready  []func()  // the work that no worker has yet. The first one came first
	next   int       // the start of ready
	coming int       // the workers that are called and do not run yet
	most   int       // of coming. For an update of many pages, more of them are slower
	called time.Time // the last one for which there was no place in most
	idle   []*worker // the last one worked last
	unused int       // how many of idle had no work since the last trim
	trims  bool      // trim runs again later
}

type worker struct{ wake chan func() } // nil ends it

const (
	// KeepIdle is how long a worker waits for work before it ends.
	KeepIdle = 5 * time.Second

	// fullTurn is how long a worker works before it lets the other goroutines go first. The
	// first piece of work does not count, because a look at the clock costs time. Go itself
	// does this only after 10 ms, and until then the timers of the app wait too.
	fullTurn = time.Millisecond

	// callAgain is how long most can hold up a call. If all processors are busy, the
	// workers that are called wait for them for a long time.
	callAgain = 100 * time.Microsecond
)

func newWorkers() *Workers { return &Workers{most: runtime.GOMAXPROCS(0)} }

// join counts one more connection.
func (p *Workers) join() {
	p.mu.Lock()
	p.users++
	p.mu.Unlock()
}

// leave is for a connection that joined. Its last work can still come.
func (p *Workers) leave() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.users--; p.users == 0 {
		p.endIdle(len(p.idle))
	}
}

// Go runs f in a worker, as a go statement would.
func (p *Workers) Go(f func()) {
	p.mu.Lock()
	if p.coming < p.most || p.waited() {
		p.callAndUnlock(f)
		return
	}
	if p.next > len(p.ready)/2 { // under a constant load, ready is never empty
		p.ready, p.next = slices.Delete(p.ready, 0, p.next), 0
	}
	p.ready = append(p.ready, f)
	p.mu.Unlock()
}

// waited reports whether one more worker can come, although most are on their way.
func (p *Workers) waited() bool {
	now := time.Now()
	if now.Sub(p.called) < callAgain {
		return false
	}
	p.called = now
	return true
}

// callAndUnlock calls a worker, which does f first.
func (p *Workers) callAndUnlock(f func()) {
	p.coming++
	last := len(p.idle) - 1
	if last < 0 {
		p.mu.Unlock()
		go p.work(f)
		return
	}
	w := p.idle[last]
	p.idle[last] = nil
	p.idle = p.idle[:last]
	p.unused = min(p.unused, last)
	p.mu.Unlock()
	w.wake <- f
}

// take gives the work that waits for the longest time. There must be some.
func (p *Workers) take() func() {
	f := p.ready[p.next]
	p.ready[p.next] = nil
	if p.next++; p.next == len(p.ready) {
		p.ready, p.next = p.ready[:0], 0
	}
	return f
}

func (p *Workers) work(f func()) {
	pprof.SetGoroutineLabels(context.Background()) // not the ones of the page that started it
	w := &worker{wake: make(chan func(), 1)}
	for f != nil {
		var start time.Time // it stays zero for the most common case, one piece of work
		p.mu.Lock()
		p.coming--
		for f != nil {
			if p.next < len(p.ready) && p.coming < p.most { // f can wait, so one more comes
				p.callAndUnlock(p.take())
			} else {
				p.mu.Unlock()
			}
			f()
			f = nil
			p.mu.Lock()
			if p.next == len(p.ready) {
				break
			}
			if now := time.Now(); start.IsZero() {
				start = now
			} else if now.Sub(start) > fullTurn {
				p.mu.Unlock()
				runtime.Gosched()
				start = time.Now()
				p.mu.Lock()
			}
			if p.next < len(p.ready) {
				f = p.take()
			}
		}
		if p.users == 0 {
			p.mu.Unlock()
			return
		}
		p.idle = append(p.idle, w)
		if !p.trims {
			p.trims = true
			time.AfterFunc(KeepIdle, p.trim)
		}
		p.mu.Unlock()
		f = <-w.wake
	}
}

// trim ends the workers that had no work since the last time.
func (p *Workers) trim() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.endIdle(p.unused)
	p.unused = len(p.idle)
	if p.trims = p.unused > 0; p.trims {
		time.AfterFunc(KeepIdle, p.trim)
	}
}

// endIdle ends the first n idle workers. The caller has mu.
func (p *Workers) endIdle(n int) {
	for _, w := range p.idle[:n] {
		w.wake <- nil // it has room, so this does not wait
	}
	p.idle = slices.Delete(p.idle, 0, n)
	p.unused = max(p.unused-n, 0)
}

// Workers returns how many workers wait for work, and how many connections use them.
func (r *ConnectionRegistry) Workers() (idle, users int) {
	r.workers.mu.Lock()
	defer r.workers.mu.Unlock()
	return len(r.workers.idle), r.workers.users
}
