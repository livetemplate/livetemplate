package livetemplate

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
)

// stopApp has an action that waits for the test, and one that ends the program.
type stopApp struct {
	inside, goOn chan struct{}
	stop         func() error
	stopped      chan error
}

func (a *stopApp) Slow(s slowState, _ *Context) (slowState, error) {
	a.inside <- struct{}{}
	<-a.goOn
	s.N++
	return s, nil
}

func (a *stopApp) Stop(s slowState, _ *Context) (slowState, error) {
	a.stopped <- a.stop()
	return s, nil
}

func newStopApp() *stopApp {
	return &stopApp{inside: make(chan struct{}, 10), goOn: make(chan struct{}), stopped: make(chan error, 1)}
}

func (a *stopApp) handle(t testing.TB, p *process) *liveHandler {
	t.Helper()
	h := Must(New("stop", WithParseText(`<p>{{.N}}</p>`))).Handle(a, AsState(&slowState{})).(*liveHandler)
	p.add(h)
	return h
}

func (p *process) shutdownIn(t testing.TB, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	return p.shutdown(ctx)
}

func serve(t *testing.T, h http.Handler) (wsURL string) {
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http")
}

func wantNoSocket(t *testing.T, what, wsURL string) {
	t.Helper()
	if err := openUntilClosed(wsURL); err != errRefused {
		t.Errorf("a WebSocket of %s got %v, want %v", what, err, errRefused)
	}
}

// ownPages is a type of the app around a handler.
type ownPages struct{ LiveHandler }

func (o ownPages) ServeHTTP(w http.ResponseWriter, r *http.Request) { o.LiveHandler.ServeHTTP(w, r) }

// TestRestartOfProgram sends SIGTERM to a program that hides its handlers in different ways.
func TestRestartOfProgram(t *testing.T) {
	if os.Getenv("LVT_TEST_RESTART") != "" {
		runProgram()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestRestartOfProgram$")
	cmd.Env = append(os.Environ(), "LVT_TEST_RESTART=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	lines := bufio.NewScanner(out)
	next := func(want string) string {
		t.Helper()
		for lines.Scan() {
			if _, rest, found := strings.Cut(lines.Text(), want); found {
				return rest
			}
		}
		t.Fatalf("the program ended without %q", want)
		return ""
	}
	address := next("address ")
	var tabs []*tab
	paths := []string{"/plain", "/middleware", "/type"}
	for _, path := range paths {
		busy, idle := dialTab(t, "ws://"+address+path, nil), dialTab(t, "ws://"+address+path, nil)
		busy.send(t, "slow", nil)
		tabs = append(tabs, busy, idle)
	}
	for range paths {
		next("the action runs")
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	for i, tab := range tabs {
		if code := receive(t, "the close message", tab.closed); code != websocket.CloseGoingAway {
			t.Errorf("page %d got the close code %d, want %d", i, code, websocket.CloseGoingAway)
		}
	}
	if got := next("ended: "); got != "3 actions, error <nil>" {
		t.Errorf("at its end, the program had %s", got)
	}
}

type restartApp struct{ ended atomic.Int32 }

func (a *restartApp) Slow(s slowState, _ *Context) (slowState, error) {
	fmt.Println("the action runs")
	time.Sleep(time.Second)
	a.ended.Add(1)
	return s, nil
}

func runProgram() {
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGTERM)
	app := &restartApp{}
	page := func() LiveHandler {
		return Must(New("restart", WithParseText(`<p>{{.N}}</p>`))).Handle(app, AsState(&slowState{}))
	}
	http.Handle("/plain", page())
	hidden := page()
	http.HandleFunc("/middleware", func(w http.ResponseWriter, r *http.Request) { hidden.ServeHTTP(w, r) })
	http.Handle("/type", ownPages{page()})
	server := &http.Server{}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() { _ = server.Serve(l) }()
	fmt.Println("address", l.Addr())
	<-quit
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err = errors.Join(Shutdown(ctx), server.Shutdown(ctx))
	fmt.Printf("ended: %d actions, error %v\n", app.ended.Load(), err)
}

// TestShutdownRefuses: during the call, no handler opens a WebSocket, also one without a page
// and one that the app makes in the meantime. After it, a new handler works, and the log says one
// time that an old one does not.
func TestShutdownRefuses(t *testing.T) {
	logs := captureSlog(t)
	p, app := &process{}, newStopApp()
	busyURL, idleURL := serve(t, app.handle(t, p)), serve(t, app.handle(t, p))
	busy := dialTab(t, busyURL, nil)
	busy.send(t, "slow", nil)
	receive(t, "the action", app.inside)

	down := make(chan error, 1)
	go func() { down <- p.shutdownIn(t, 20*time.Second) }()
	for _, h := range p.all() {
		for !h.isShutdown.Load() {
			time.Sleep(time.Millisecond)
		}
	}
	newURL := serve(t, app.handle(t, p))
	wantNoSocket(t, "the handler with an action", busyURL)
	wantNoSocket(t, "a handler without a page", idleURL)
	wantNoSocket(t, "a new handler", newURL)
	resp, err := http.Get("http" + strings.TrimPrefix(idleURL, "ws"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("a page load got %d, want the page", resp.StatusCode)
	}
	select {
	case err := <-down:
		t.Fatalf("Shutdown did not wait for the action: %v", err)
	default:
	}
	close(app.goOn)
	if err := receive(t, "the end of Shutdown", down); err != nil {
		t.Error(err)
	}
	const warning = "Shutdown already closed its handler"
	if strings.Contains(logs.String(), warning) {
		t.Errorf("a warning during Shutdown:\n%s", logs)
	}
	for range 2 {
		wantNoSocket(t, "the old handler", idleURL)
	}
	if n := strings.Count(logs.String(), warning); n != 1 {
		t.Errorf("%d warnings that a handler has no live updates, want 1:\n%s", n, logs)
	}

	// A test program starts the app again.
	dialTab(t, serve(t, app.handle(t, p)), nil)
	dialTab(t, newURL, nil)
	if err := p.shutdownIn(t, 20*time.Second); err != nil {
		t.Errorf("the second end: %v", err)
	}
	wantNoSocket(t, "the new handler, after its end", newURL)
}

func TestShutdownErrors(t *testing.T) {
	run := func(name string, f func(t *testing.T, p *process, busy, idle *liveHandler, app *stopApp)) {
		t.Run(name, func(t *testing.T) {
			p, app := &process{}, newStopApp()
			busy, idle := app.handle(t, p), app.handle(t, p)
			dialTab(t, serve(t, busy), nil).send(t, "slow", nil)
			dialTab(t, serve(t, idle), nil)
			receive(t, "the action", app.inside)
			f(t, p, busy, idle, app)
			close(app.goOn)
			if err := p.shutdownIn(t, 20*time.Second); err != nil {
				t.Errorf("after the end of the action: %v", err)
			}
		})
	}
	wantLate := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, context.DeadlineExceeded) || err.Error() != context.DeadlineExceeded.Error() {
			t.Errorf("Shutdown gave %v, want %v one time", err, context.DeadlineExceeded)
		}
	}

	if err := (&process{}).shutdown(t.Context()); err != nil {
		t.Errorf("without a handler: %v", err)
	}
	run("the time is over", func(t *testing.T, p *process, _, idle *liveHandler, app *stopApp) {
		second := app.handle(t, p) // also with an action
		dialTab(t, serve(t, second), nil).send(t, "slow", nil)
		receive(t, "the action", app.inside)
		wantLate(t, p.shutdownIn(t, 100*time.Millisecond))
		if n := idle.registry.Count(); n != 0 {
			t.Errorf("the other handler has %d open pages", n)
		}
	})
	run("WithShutdownTimeout of one handler", func(t *testing.T, p *process, busy, _ *liveHandler, _ *stopApp) {
		busy.shutdownTimeout = 100 * time.Millisecond
		wantLate(t, p.shutdownIn(t, time.Minute))
	})
	run("an ended context", func(t *testing.T, p *process, _, idle *liveHandler, _ *stopApp) {
		ended, cancel := context.WithCancel(t.Context())
		cancel()
		if err := p.shutdown(ended); !errors.Is(err, context.Canceled) {
			t.Errorf("Shutdown gave %v, want %v", err, context.Canceled)
		}
		for start := time.Now(); idle.registry.Count() > 0; time.Sleep(time.Millisecond) {
			if time.Since(start) > 5*time.Second {
				t.Fatal("a page is still open")
			}
		}
	})
	run("two calls", func(t *testing.T, p *process, _, _ *liveHandler, app *stopApp) {
		wantLate(t, p.shutdownIn(t, 50*time.Millisecond))
		long := make(chan error, 1)
		go func() { long <- p.shutdownIn(t, 20*time.Second) }()
		wantLate(t, p.shutdownIn(t, 50*time.Millisecond))
		app.goOn <- struct{}{}
		if err := receive(t, "the longer call", long); err != nil {
			t.Error(err)
		}
	})
	for _, first := range []bool{true, false} {
		run(fmt.Sprintf("the method too, before=%v", first), func(t *testing.T, p *process, busy, idle *liveHandler, app *stopApp) {
			if first {
				if err := idle.Shutdown(t.Context()); err != nil {
					t.Error(err)
				}
			}
			wantLate(t, p.shutdownIn(t, 50*time.Millisecond))
			app.goOn <- struct{}{}
			for _, h := range []*liveHandler{busy, idle} {
				if err := shutdownIn(t, h, 20*time.Second); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

// TestShutdownInAnAction: an action on a WebSocket waits for itself until the time is over. One
// over HTTP does not, because Shutdown of the http.Server waits for it.
func TestShutdownInAnAction(t *testing.T) {
	for _, overHTTP := range []bool{false, true} {
		t.Run(fmt.Sprintf("over HTTP=%v", overHTTP), func(t *testing.T) {
			p, app := &process{}, newStopApp()
			app.stop = func() error { return p.shutdownIn(t, 200*time.Millisecond) }
			address := serve(t, app.handle(t, p))
			var want error
			if overHTTP {
				go func() {
					resp, err := http.Post("http"+strings.TrimPrefix(address, "ws"), "application/x-www-form-urlencoded", strings.NewReader("lvt-action=stop"))
					if err == nil {
						_ = resp.Body.Close()
					}
				}()
			} else {
				dialTab(t, address, nil).send(t, "stop", nil)
				want = context.DeadlineExceeded
			}
			if err := receive(t, "the end of the action", app.stopped); !errors.Is(err, want) {
				t.Errorf("Shutdown gave %v, want %v", err, want)
			}
			if err := p.shutdownIn(t, 20*time.Second); err != nil {
				t.Errorf("after the action: %v", err)
			}
		})
	}
}

// TestShutdownInGroupsOfAllHandlers: for the other servers, only the number of all pages counts.
func TestShutdownInGroupsOfAllHandlers(t *testing.T) {
	for _, c := range []struct {
		name            string
		handlers, pages int
		inGroups        bool
	}{
		{"1,000 handlers with one page", 1000, 1, true},
		{"20 handlers with 50 pages", 20, 50, true},
		{"3 handlers with 400 pages", 3, 400, true},
		{"3 handlers with 33 pages", 3, 33, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			synctest.Test(t, func(t *testing.T) {
				p := &process{}
				var sockets []*closingSockets
				for range c.handlers {
					h, s := openPages(t, c.pages, false)
					p.add(h)
					sockets = append(sockets, s)
				}
				alone, atOnce := openPages(t, 50, false, WithPubSubBroadcaster(nil)) // no other server has them
				p.add(alone)
				start := time.Now()
				if err := p.shutdownIn(t, 30*time.Second); err != nil {
					t.Error(err)
				}
				var after []time.Duration
				for _, s := range sockets {
					after = append(after, s.after(start)...)
				}
				slices.Sort(after)
				if len(after) != c.handlers*c.pages {
					t.Fatalf("%d pages got the close message, want %d", len(after), c.handlers*c.pages)
				}
				if own := atOnce.after(start); len(own) != 50 || own[49] != 0 {
					t.Errorf("without a broadcaster, %d pages were told, want 50 at once", len(own))
				}
				last := after[len(after)-1]
				if !c.inGroups {
					if last != 0 {
						t.Errorf("the last page was told after %v, want all at once", last)
					}
					return
				}
				if last < maxClosing*9/10 || last > maxClosing {
					t.Errorf("the last page was told after %v, want nearly %v", last, maxClosing)
				}
				inOne := map[time.Duration]int{}
				for _, d := range after {
					inOne[d]++
				}
				for d, n := range inOne {
					if n > len(after)/40 { // of 50 groups
						t.Errorf("%d of %d pages were told after %v", n, len(after), d)
					}
				}
			})
		})
	}
}

// TestShutdownFreesHandlers: the list of handlers keeps none of them in memory.
func TestShutdownFreesHandlers(t *testing.T) {
	p := &process{}
	const n = 200
	var freed atomic.Int32
	func() {
		app := newStopApp()
		for range n {
			runtime.AddCleanup(app.handle(t, p), func(int) { freed.Add(1) }, 0)
		}
	}()
	if err := p.shutdownIn(t, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	for start := time.Now(); freed.Load() < n; time.Sleep(10 * time.Millisecond) {
		if runtime.GC(); time.Since(start) > 10*time.Second {
			t.Fatalf("%d of %d handlers are free", freed.Load(), n)
		}
	}
	p.add(newStopApp().handle(t, &process{}))
	if len(p.handlers) != 1 {
		t.Errorf("the list has %d handlers, want 1", len(p.handlers))
	}
}
