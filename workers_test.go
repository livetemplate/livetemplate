package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/internal/benchharness"
	"github.com/livetemplate/livetemplate/internal/session"
)

type crowdState struct{ N, Seen, Last int }

// crowd is an app whose methods wait for each other, end their goroutine or panic.
type crowd struct {
	all     int           // Meet waits until so many pages are in it
	in      atomic.Int32  // pages in Meet
	met     chan struct{} // closed by the last one
	hold    chan struct{} // Hold waits for it
	left    atomic.Int32
	wrong   atomic.Int32 // two messages of one page at one time, or a wrong order
	busy    sync.Map     // by group
	events  int          // of each stream
	applied atomic.Int64
	room    atomic.Value
	mounts  atomic.Int32
}

type roomKey struct{}

func (c *crowd) Mount(s crowdState, ctx *Context) (crowdState, error) {
	if ctx.IsNewConnect() {
		for k := range 3 * min(c.events, 1) {
			Stream(ctx, fmt.Sprint("s", k), func(ctx context.Context) (<-chan int, error) {
				events := make(chan int)
				go func() {
					defer close(events)
					for n := range c.events {
						select {
						case events <- n:
						case <-ctx.Done():
							return
						}
					}
				}()
				return events, nil
			}, func(s crowdState, n int) (crowdState, error) {
				c.applied.Add(1)
				s.Seen++
				return s, nil
			})
		}
	}
	c.mounts.Add(1)
	return s, ctx.Subscribe("room")
}

func (c *crowd) alone(group string) func() {
	if _, two := c.busy.LoadOrStore(group, true); two {
		c.wrong.Add(1)
	}
	return func() { c.busy.Delete(group) }
}

func (c *crowd) Meet(s crowdState, ctx *Context) (crowdState, error) {
	if int(c.in.Add(1)) == c.all {
		close(c.met)
	}
	<-c.met
	s.N++
	return s, nil
}

func (c *crowd) Hold(s crowdState, ctx *Context) (crowdState, error) {
	<-c.hold
	return s, nil
}

func (c *crowd) Tick(s crowdState, ctx *Context) (crowdState, error) {
	defer c.alone(ctx.GroupID())()
	s.Seen++
	return s, nil
}

func (c *crowd) Next(s crowdState, ctx *Context) (crowdState, error) {
	defer c.alone(ctx.GroupID())()
	if n := ctx.GetInt("n"); n != s.Last+1 {
		c.wrong.Add(1)
	}
	s.Last++
	return s, nil
}

func (c *crowd) Leave(s crowdState, ctx *Context) (crowdState, error) {
	runtime.Goexit()
	return s, nil
}

func (c *crowd) Room(s crowdState, ctx *Context) (crowdState, error) {
	c.room.Store(string(*ctx.Value(roomKey{}).(*[]byte)))
	return s, nil
}

func (c *crowd) OnDisconnect() { c.left.Add(1) }

func openCrowd(tb testing.TB, c *crowd, pages int, opts ...Option) (*compositeApp, []*compositeSession) {
	discardLogs(tb)
	c.met, c.hold = make(chan struct{}), make(chan struct{})
	app := newCompositeApp(tb, `<p>{{.N}} {{.Seen}} {{.Last}}</p>`, c, AsState(&crowdState{}), append(opts, WithOpenTopics())...)
	all := make([]*compositeSession, pages)
	for i := range all {
		all[i] = app.connect(tb, "")
	}
	return app, all
}

// TestMethodsThatWaitForEachOther: each of 500 methods returns only when all of them run.
// So a limit for the number of workers would stop them all for ever.
func TestMethodsThatWaitForEachOther(t *testing.T) {
	for _, processors := range []int{1, 2, runtime.GOMAXPROCS(0)} {
		t.Run(fmt.Sprint(processors), func(t *testing.T) {
			defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(processors))
			c := &crowd{all: 500}
			app, pages := openCrowd(t, c, c.all)
			if err := app.handler.Publish("room", "Meet", nil); err != nil {
				t.Fatal(err)
			}
			select {
			case <-c.met:
			case <-time.After(20 * time.Second):
				t.Errorf("only %d of %d methods run", c.in.Load(), c.all)
				close(c.met)
			}
			awaitAll(t, pages)
		})
	}
}

// TestSlowMethodHoldsNobody: while a method of 50 pages waits, 50 other pages get 100
// updates.
func TestSlowMethodHoldsNobody(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(2))
	c := &crowd{}
	app, pages := openCrowd(t, c, 100)
	for _, p := range pages[:50] {
		if err := p.conn.FeedRead([]byte(`{"action":"Hold"}`)); err != nil {
			t.Fatal(err)
		}
	}
	for range 100 {
		for _, p := range pages[50:] {
			p.dispatch(t, []byte(`{"action":"Tick"}`))
		}
	}
	close(c.hold)
	awaitAll(t, pages[:50])
	if n := c.wrong.Load(); n > 0 {
		t.Errorf("%d messages ran beside another one of their page", n)
	}
	_ = app
}

// TestNoLostMessage: 20 pages get clicks, a push and three streams at the same time. Each
// event arrives, one at a time, and the clicks keep their order.
func TestNoLostMessage(t *testing.T) {
	const pages, clicks = 20, 200
	c := &crowd{events: 300}
	// The streams send without a pause, so a queue of 50 is not enough. Core then closes a
	// browser that reads at once, as before the workers. This test is not about that.
	app, all := openCrowd(t, c, pages, WithWebSocketBufferSize(1<<14))
	var senders sync.WaitGroup
	for _, p := range all {
		senders.Go(func() {
			for n := range clicks {
				if err := p.conn.FeedRead(fmt.Appendf(nil, `{"action":"Next","data":{"n":%d}}`, n+1)); err != nil {
					t.Error(err)
					return
				}
				if n%10 == 0 {
					_ = app.handler.Publish("room", "Tick", nil)
				}
			}
		})
	}
	senders.Wait()
	want := int64(pages * 3 * c.events)
	for start := time.Now(); c.applied.Load() < want; time.Sleep(time.Millisecond) {
		if time.Since(start) > 20*time.Second {
			t.Fatalf("%d events of %d arrived", c.applied.Load(), want)
		}
	}
	if n := c.wrong.Load(); n > 0 {
		t.Errorf("%d messages were in a wrong order, or beside another one", n)
	}
}

// TestMessageBeforeMount: other goroutines find a connection as soon as it is in the
// registry, before its Mount. Their messages wait for Mount, and one worker runs both.
func TestMessageBeforeMount(t *testing.T) {
	c := &crowd{}
	app, _ := openCrowd(t, c, 1, WithWebSocketBufferSize(1<<14))
	h := app.handler.(*liveHandler)
	stop := make(chan struct{})
	var sender sync.WaitGroup
	sender.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				for _, conn := range h.registry.GetAll() {
					conn.TryEnqueueDispatch(&session.DispatchRequest{Action: "Tick"})
				}
			}
		}
	})
	const pages = 300
	for range pages {
		app.connect(t, "").close()
	}
	close(stop)
	sender.Wait()
	if n := c.mounts.Load(); n != pages+1 {
		t.Errorf("Mount ran %d times for %d connections", n, pages+1)
	}
	if n := c.wrong.Load(); n > 0 {
		t.Errorf("%d messages ran beside another one of their page", n)
	}
}

// TestMethodEndsItsGoroutine: runtime.Goexit in a method closes this connection only.
func TestMethodEndsItsGoroutine(t *testing.T) {
	c := &crowd{}
	app, pages := openCrowd(t, c, 3)
	_ = pages[0].conn.FeedRead([]byte(`{"action":"Leave"}`))
	select {
	case <-pages[0].done:
	case <-time.After(5 * time.Second):
		t.Fatal("the connection stays open")
	}
	if c.left.Load() != 1 {
		t.Error("OnDisconnect did not run")
	}
	for range 10 {
		pages[1].dispatch(t, []byte(`{"action":"Tick"}`))
	}
	if n := app.handler.(*liveHandler).registry.Count(); n != 2 {
		t.Errorf("%d connections are open, want 2", n)
	}
}

type labelApp struct{ got chan string }

// Which gives the labels that a profiler sees for the goroutine of the method.
func (l *labelApp) Which(s crowdState, _ *Context) (crowdState, error) {
	var all strings.Builder
	_ = pprof.Lookup("goroutine").WriteTo(&all, 1)
	labels := ""
	for g := range strings.SplitSeq(all.String(), "\n\n") {
		if _, rest, ok := strings.Cut(g, "labels: "); ok && strings.Contains(g, "labelApp).Which") {
			labels, _, _ = strings.Cut(rest, "\n")
		}
	}
	l.got <- labels
	return s, nil
}

// TestLabelsOfTheRequest: middleware labels the goroutine of each request with its user, as
// tools for profiles do. A worker runs the pages of many users, and each method has the
// labels of its own one.
func TestLabelsOfTheRequest(t *testing.T) {
	discardLogs(t)
	l := &labelApp{got: make(chan string, 1)}
	h := Must(New("t", WithParseText(`<p>{{.N}}</p>`), WithPermissiveOriginCheck())).Handle(l, AsState(&crowdState{}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pprof.Do(r.Context(), pprof.Labels("user", r.URL.Path), func(ctx context.Context) { h.ServeHTTP(w, r.WithContext(ctx)) })
	}))
	defer server.Close()
	for range 10 {
		for _, user := range []string{"anna", "bob"} {
			ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/"+user, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ws.Close() }()
			if err := ws.WriteMessage(websocket.TextMessage, []byte(`{"action":"which"}`)); err != nil {
				t.Fatal(err)
			}
			if got := <-l.got; !strings.Contains(got, user) {
				t.Errorf("the method of %s has the labels %q", user, got)
			}
		}
	}
}

type brokenReader struct {
	*benchharness.Conn
	read atomic.Bool
}

func (b *brokenReader) ReadMessage() (int, []byte, error) {
	if b.read.Swap(true) {
		panic("the library has a fault")
	}
	return b.Conn.ReadMessage()
}

// TestReaderPanics: the connection ends, and the handler returns only after it.
func TestReaderPanics(t *testing.T) {
	discardLogs(t)
	c := &crowd{}
	conn := &brokenReader{Conn: benchharness.NewConn()}
	h := Must(New("t", WithParseText(`<p>{{.N}}</p>`), WithOpenTopics(), WithUpgrader(oneSocket{conn}))).Handle(c, AsState(&crowdState{}))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header = http.Header{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}, "Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="}}
	_ = conn.FeedRead([]byte(`{"action":"Tick"}`))
	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(httptest.NewRecorder(), r)
	}()
	if c.left.Load() != 1 || h.(*liveHandler).registry.Count() != 0 {
		t.Errorf("OnDisconnect ran %d times, and %d connections are open", c.left.Load(), h.(*liveHandler).registry.Count())
	}
}

type brokenClose struct{ *benchharness.Conn }

func (b *brokenClose) Close() error {
	_ = b.Conn.Close()
	panic("the library has a fault")
}

// TestCloseOfTheLibraryPanics: net/http does not catch a panic in a worker, so core must.
// The page of another browser goes on.
func TestCloseOfTheLibraryPanics(t *testing.T) {
	discardLogs(t)
	c := &crowd{}
	conn := &brokenClose{Conn: benchharness.NewConn()}
	h := Must(New("t", WithParseText(`<p>{{.N}}</p>`), WithOpenTopics(), WithUpgrader(oneSocket{conn}))).Handle(c, AsState(&crowdState{}))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header = http.Header{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}, "Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="}}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		h.ServeHTTP(httptest.NewRecorder(), r)
	}()
	<-conn.Writes()
	_ = conn.Conn.Close()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the handler did not return")
	}
	if n := h.(*liveHandler).registry.Count(); n != 0 || c.left.Load() != 1 {
		t.Errorf("%d connections are open, and OnDisconnect ran %d times", n, c.left.Load())
	}
	if err := h.Shutdown(t.Context()); err != nil {
		t.Error(err)
	}
}

// TestIdleWorkersEnd: a burst leaves no goroutines for long, and the last connection none.
func TestIdleWorkersEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &crowd{all: 40}
		store := NewMemorySessionStore()
		defer store.Close()
		app, pages := openCrowd(t, c, c.all, WithSessionStore(store))
		h := app.handler.(*liveHandler)
		_ = app.handler.Publish("room", "Meet", nil)
		awaitAll(t, pages)
		synctest.Wait()
		if idle, _ := h.registry.Workers(); idle < c.all {
			t.Fatalf("%d idle workers, so the test shows nothing", idle)
		}
		for range 5 { // one page works all the time
			time.Sleep(session.KeepIdle)
			pages[0].dispatch(t, []byte(`{"action":"Tick"}`))
		}
		synctest.Wait()
		if idle, _ := h.registry.Workers(); idle > 2 {
			t.Errorf("%d idle workers for one page", idle)
		}
		for _, p := range pages {
			_ = p.conn.Close()
		}
		synctest.Wait()
		if idle, open := h.registry.Workers(); idle != 0 || open != 0 {
			t.Errorf("%d idle workers and %d connections after the end", idle, open)
		}
		_ = h.Shutdown(t.Context())
		time.Sleep(time.Hour) // for the timers
	})
}

// TestRequestValuesAfterOpen: a router that uses all of its memory again, and changes it at
// once when its handler returns. An action sees the value of its own request, and the
// middleware sees the end of the connection.
func TestRequestValuesAfterOpen(t *testing.T) {
	discardLogs(t)
	c := &crowd{}
	h := Must(New("t", WithParseText(`<p>{{.N}}</p>`), WithOpenTopics(), WithPermissiveOriginCheck(), WithMessageRateLimit(0, 0))).Handle(c, AsState(&crowdState{}))
	var ended atomic.Int32
	pool := sync.Pool{New: func() any { b := make([]byte, 0, 64); return &b }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := pool.Get().(*[]byte)
		*v = append((*v)[:0], r.URL.Path...)
		ctx, cancel := context.WithCancelCause(context.WithValue(r.Context(), roomKey{}, v))
		defer func() {
			if WSIsUpgrade(r) {
				if c.left.Load() == 0 {
					t.Error("the handler returned before the end of the connection")
				}
				ended.Add(1)
			}
			copy((*v)[:cap(*v)], strings.Repeat("!", 64))
			pool.Put(v)
			cancel(errors.New("the handler returned"))
		}()
		h.ServeHTTP(w, r.WithContext(ctx))
	}))
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/mine", nil)
	if err != nil {
		t.Fatal(err)
	}
	var others sync.WaitGroup
	for i := range 100 {
		others.Go(func() {
			if r, err := http.Get(fmt.Sprintf("%s/other-%d", server.URL, i)); err == nil {
				_ = r.Body.Close()
			}
		})
	}
	for range 50 {
		if err := ws.WriteMessage(websocket.TextMessage, []byte(`{"action":"Room"}`)); err != nil {
			t.Fatal(err)
		}
		for {
			_, m, err := ws.ReadMessage()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(m), `"action":"Room"`) {
				break
			}
		}
		if got := c.room.Load(); got != "/mine" {
			t.Fatalf("the action of /mine has the value %q", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	others.Wait()
	_ = ws.Close()
	for start := time.Now(); ended.Load() == 0 && time.Since(start) < 5*time.Second; {
		time.Sleep(time.Millisecond)
	}
	if ended.Load() != 1 {
		t.Error("the handler did not return")
	}
}
