package livetemplate

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/pubsub"
)

// closingSocket is a browser that notes when the close message came. If it does not sleep,
// it answers at once.
type closingSocket struct {
	*causeSocket
	sleeps bool
	mu     sync.Mutex
	told   time.Time
}

func (s *closingSocket) WriteMessage(kind int, data []byte) error {
	if kind != WSCloseMessage {
		return s.causeSocket.WriteMessage(kind, data)
	}
	s.mu.Lock()
	s.told = time.Now()
	s.mu.Unlock()
	if !s.sleeps {
		return s.Close()
	}
	return nil
}

// closingSockets gives each page a socket of its own.
type closingSockets struct {
	sleeps bool
	mu     sync.Mutex
	all    []*closingSocket
}

func (c *closingSockets) Upgrade(http.ResponseWriter, *http.Request, http.Header) (WSConn, error) {
	s := &closingSocket{causeSocket: &causeSocket{in: make(chan string, 10), closed: make(chan struct{})}, sleeps: c.sleeps}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.all = append(c.all, s)
	return s, nil
}

// after gives how long after start each page got the close message, in order.
func (c *closingSockets) after(start time.Time) (all []time.Duration) {
	for _, s := range c.all {
		s.mu.Lock()
		if !s.told.IsZero() {
			all = append(all, s.told.Sub(start))
		}
		s.mu.Unlock()
	}
	slices.Sort(all)
	return all
}

func openPages(t *testing.T, n int, sleeps bool, opts ...Option) (*liveHandler, *closingSockets) {
	t.Helper()
	store := NewMemorySessionStore()
	t.Cleanup(store.Close)
	c := &closingSockets{sleeps: sleeps}
	opts = append([]Option{WithPubSubBroadcaster(&fakeBroadcaster{})}, opts...)
	h := Must(New("groups", append(opts, WithSessionStore(store), WithParseText(`<p>{{.N}}</p>`), WithUpgrader(c))...)).Handle(&slowApp{}, AsState(&slowState{})).(*liveHandler)
	for range n {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header = http.Header{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}, "Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="}}
		go h.ServeHTTP(httptest.NewRecorder(), r)
	}
	synctest.Wait()
	if got := h.registry.Count(); got != n {
		t.Fatalf("%d pages are open, want %d", got, n)
	}
	return h, c
}

// withPages opens n pages in a bubble, where time costs nothing.
func withPages(t *testing.T, n int, sleeps bool, run func(t *testing.T, h *liveHandler, c *closingSockets), opts ...Option) {
	t.Chdir(t.TempDir()) // for .uploads
	synctest.Test(t, func(t *testing.T) {
		h, c := openPages(t, n, sleeps, opts...)
		run(t, h, c)
		if err := h.Shutdown(t.Context()); err != nil {
			t.Error(err)
		}
		if got := h.registry.Count(); got != 0 {
			t.Errorf("%d pages are open after Shutdown", got)
		}
		if got := len(c.after(time.Now())); got != n {
			t.Errorf("%d of %d pages got the close message", got, n)
		}
	})
}

// shutdownIn calls Shutdown with a time limit, or without one if it is 0.
func shutdownIn(t *testing.T, h LiveHandler, limit time.Duration) error {
	ctx := t.Context()
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	return h.Shutdown(ctx)
}

func TestShutdownInGroups(t *testing.T) {
	const s = time.Second
	for _, c := range []struct {
		name          string
		pages         int
		limit, option time.Duration
		last          time.Duration // after it, no page is told
		perSecond     int
	}{
		{"without a limit", 1000, 0, 0, 5 * s, 220},
		{"30 seconds", 1000, 30 * s, 0, 5 * s, 220},
		{"8 seconds", 1000, 8 * s, 0, 4 * s, 275},
		{"2 seconds", 1000, 2 * s, 0, s, 1000},
		{"2 seconds of the option", 1000, 0, 2 * s, s, 1000},
		{"100 pages", 100, 30 * s, 0, 5 * s, 22},
		{"99 pages", 99, 30 * s, 0, 0, 99},
		{"no time for groups", 1000, 150 * time.Millisecond, 0, 0, 1000},
	} {
		t.Run(c.name, func(t *testing.T) {
			withPages(t, c.pages, false, func(t *testing.T, h *liveHandler, pages *closingSockets) {
				start := time.Now()
				if err := shutdownIn(t, h, c.limit); err != nil {
					t.Error(err)
				}
				if d := time.Since(start); d > c.last {
					t.Errorf("Shutdown took %v, want at most %v", d, c.last)
				}
				after := pages.after(start)
				last := after[len(after)-1]
				if last > c.last || last < c.last*9/10 {
					t.Errorf("the last page was told after %v, want nearly %v", last, c.last)
				}
				for i, first := range after {
					inSecond := 0
					for _, d := range after[i:] {
						if d < first+s {
							inSecond++
						}
					}
					if inSecond > c.perSecond {
						t.Fatalf("%d pages in the second after %v, want at most %d", inSecond, first, c.perSecond)
					}
				}
			}, WithShutdownTimeout(c.option))
		})
	}

	// With one server, the new process starts after the end of this one.
	for _, sleeps := range []bool{false, true} {
		t.Run(fmt.Sprintf("without a broadcaster, the browsers sleep=%v", sleeps), func(t *testing.T) {
			withPages(t, 1000, sleeps, func(t *testing.T, h *liveHandler, pages *closingSockets) {
				start, want := time.Now(), time.Duration(0)
				if sleeps {
					want = closeAnswerWait
				}
				if err := shutdownIn(t, h, 30*s); err != nil || time.Since(start) != want {
					t.Errorf("Shutdown gave %v after %v, want %v", err, time.Since(start), want)
				}
				if after := pages.after(start); len(after) != 1000 || after[999] != 0 {
					t.Errorf("%d pages were told, the last one after %v, want 1000 at once", len(after), after[len(after)-1])
				}
			}, WithPubSubBroadcaster(nil))
		})
	}

	// A page can leave by itself in the meantime.
	t.Run("all pages leave", func(t *testing.T) {
		withPages(t, 200, false, func(t *testing.T, h *liveHandler, pages *closingSockets) {
			start := time.Now()
			time.AfterFunc(s, func() {
				for _, p := range pages.all {
					p.mu.Lock()
					p.told = time.Now() // not by Shutdown
					p.mu.Unlock()
					_ = p.Close()
				}
			})
			if err := shutdownIn(t, h, 0); err != nil || time.Since(start) != s {
				t.Errorf("Shutdown gave %v after %v, want the moment when the last page left", err, time.Since(start))
			}
		})
	})
}

// An action that runs ends first, also after the close message of its page and after the time
// for the answer.
func TestShutdownInGroupsWaitsForAnAction(t *testing.T) {
	for _, sleeps := range []bool{false, true} {
		t.Run(fmt.Sprintf("the browser sleeps=%v", sleeps), func(t *testing.T) {
			withPages(t, 300, sleeps, func(t *testing.T, h *liveHandler, pages *closingSockets) {
				start := time.Now()
				for _, p := range pages.all[:10] {
					p.in <- slow(20 * time.Second)
				}
				synctest.Wait()
				if err := shutdownIn(t, h, 30*time.Second); err != nil {
					t.Error(err)
				}
				if d := time.Since(start); d != 20*time.Second {
					t.Errorf("Shutdown took %v, want the 20s of the actions", d)
				}
				synctest.Wait() // for the Async that each action starts at its end
				if n := atomic.LoadInt32(&h.config.Controller.(*slowApp).async); n != 10 {
					t.Errorf("%d of 10 actions ended", n)
				}
			})
		})
	}
}

// Two handlers that shut down at the same time need as long as one.
func TestShutdownOfTwoHandlers(t *testing.T) {
	withPages(t, 300, false, func(t *testing.T, h *liveHandler, _ *closingSockets) {
		second, _ := openPages(t, 300, false)
		start := time.Now()
		var both sync.WaitGroup
		for _, h := range []*liveHandler{h, second} {
			both.Go(func() {
				if err := shutdownIn(t, h, 30*time.Second); err != nil {
					t.Error(err)
				}
			})
		}
		both.Wait()
		if d := time.Since(start); d > maxClosing {
			t.Errorf("both took %v, want at most %v", d, maxClosing)
		}
	})
}

// A laptop that sleeps does not answer. Shutdown still ends inside the time of the app.
func TestShutdownInGroupsWithoutAnswer(t *testing.T) {
	for limit, want := range map[time.Duration]time.Duration{
		0:                10 * time.Second,
		10 * time.Second: 10 * time.Second,
		2 * time.Second:  2 * time.Second,
	} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			withPages(t, 300, true, func(t *testing.T, h *liveHandler, pages *closingSockets) {
				start := time.Now()
				if err := shutdownIn(t, h, limit); err != nil {
					t.Error(err)
				}
				// The last group also has the full time for its answer.
				if d := time.Since(start); d >= want || d < want*9/10 {
					t.Errorf("Shutdown took %v, want nearly %v", d, want)
				}
			})
		})
	}
}

// A second call can only make the first one faster.
func TestShutdownInGroupsTwice(t *testing.T) {
	for _, c := range []struct {
		name          string
		first, second time.Duration
		pause         time.Duration // between the two
		last          time.Duration
	}{
		{"the second has less time", 30 * time.Second, 2 * time.Second, 0, time.Second},
		{"the second has more time", 2 * time.Second, 30 * time.Second, 0, time.Second},
		{"the second comes later", 30 * time.Second, 2 * time.Second, 2 * time.Second, 3 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			withPages(t, 1000, false, func(t *testing.T, h *liveHandler, pages *closingSockets) {
				start := time.Now()
				var both sync.WaitGroup
				for i, limit := range []time.Duration{c.first, c.second} {
					both.Go(func() {
						time.Sleep(time.Duration(i) * c.pause)
						if err := shutdownIn(t, h, limit); err != nil {
							t.Errorf("call %d: %v", i+1, err)
						}
						if d := time.Since(start); d > c.last {
							t.Errorf("call %d ended after %v, want at most %v", i+1, d, c.last)
						}
					})
				}
				both.Wait()
				if after := pages.after(start); after[len(after)-1] < c.last*9/10 {
					t.Errorf("the last page was told after %v, want nearly %v", after[len(after)-1], c.last)
				}
			})
		})
	}

	// withPages also checks that each page gets the close message.
	for name, before := range map[string]bool{"an ended context": false, "an ended context in the second call": true} {
		t.Run(name, func(t *testing.T) {
			withPages(t, 1000, false, func(t *testing.T, h *liveHandler, pages *closingSockets) {
				if before {
					go func() { _ = shutdownIn(t, h, 0) }()
					time.Sleep(time.Second)
				}
				ended, cancel := context.WithCancel(t.Context())
				cancel()
				start := time.Now()
				if err := h.Shutdown(ended); err != nil && err != context.Canceled {
					t.Error(err)
				}
				synctest.Wait()
				if n := h.registry.Count(); n != 0 || time.Since(start) != 0 {
					t.Errorf("%d pages are open after %v", n, time.Since(start))
				}
			})
		})
	}
}

// waitingPage opens a page that gets the close message last, and starts Shutdown. All pages
// are in one session, so they are told in the order in which they came.
func waitingPage(t *testing.T, s *endServer) (*browserPage, *tab) {
	t.Helper()
	if s.h.config.PubSubBroadcaster == nil {
		s.h.config.PubSubBroadcaster = &fakeBroadcaster{}
	}
	for range minForGroups {
		openTab(t, s.Server, "/", "g1")
	}
	p, own := s.open(t, "/")
	go func() { _ = s.h.Shutdown(context.Background()) }()
	t.Cleanup(func() {
		ended, cancel := context.WithCancel(context.Background())
		cancel()
		_ = s.h.Shutdown(ended)
	})
	for !s.h.isShutdown.Load() {
		time.Sleep(time.Millisecond)
	}
	return p, own
}

func connOf(t *testing.T, s *endServer, p *browserPage) *session.Connection {
	t.Helper()
	conns := s.h.registry.GetByGroup("g1")
	conn := conns[len(conns)-1]
	if !strings.Contains(p.token, conn.PageID) {
		t.Fatalf("the last connection has the page id %s, want the one of %s", conn.PageID, p.token)
	}
	return conn
}

// wireOfApp is a wire that a handler can have.
type wireOfApp struct {
	pubsub.Broadcaster
	*wire
}

// TestWaitingPageWorks: until its turn, a page works as before, and so does the rest of the app.
func TestWaitingPageWorks(t *testing.T) {
	t.Run("its state", func(t *testing.T) {
		s := newEndFileServer(t, nil)
		p, own := waitingPage(t, s)
		conn := connOf(t, s, p)
		own.do(t, "set", "text", "by click")
		if got := p.sendForm(t, 5, "set", "note", "by form"); got.status != http.StatusOK {
			t.Errorf("the form over HTTP got %d %s", got.status, got.body)
		}
		if got := conn.CurrentState().(endState); got.Text != "by click" || got.Note != "by form" {
			t.Errorf("the page has %+v, want the text of the click and the note of the form", got)
		}
		if s.load(t, "/") == "" {
			t.Error("a new page load got nothing")
		}
		if err := openUntilClosed("ws" + strings.TrimPrefix(s.URL, "http")); err != errRefused {
			t.Errorf("a new WebSocket got %v, want %v", err, errRefused)
		}

		conn.IsClosing.Store(true) // the message is on its way, and the browser did not answer yet
		start := time.Now()
		if got := p.sendForm(t, 6, "set", "note", "later"); got.status != http.StatusOK || time.Since(start) > 2*time.Second {
			t.Errorf("a form of a page that was told got %d %s after %v", got.status, got.body, time.Since(start))
		}
	})
	t.Run("a sign-out in a different handler", func(t *testing.T) {
		store := NewMemorySessionStore()
		t.Cleanup(store.Close)
		s, other := newEndServer(t, store), newEndServer(t, store)
		_, own := waitingPage(t, s)
		_, second := other.open(t, "/")
		second.send(t, "signOut", nil)
		own.wantClosed(t, "the page that waits for Shutdown")
	})
	t.Run("a change for the other servers", func(t *testing.T) {
		w := &wire{sent: make(chan string, 1000)}
		w.fails.Store(1)
		s := newEndServer(t, nil)
		s.h.config.PubSubBroadcaster = wireOfApp{wire: w}
		thisProcess.add(s.h) // Changed goes through its handlers
		waitingPage(t, s)
		publishChange(changeOf("a"))
		if got := []string{w.next(t), w.next(t)}; got[0] != changeA || got[1] != "all" {
			t.Errorf("sent %v, want the change, and after the error the message to wake all pages", got)
		}
	})
}
