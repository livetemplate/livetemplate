package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
)

type slowState struct{ N int }

// slowApp has a method that needs a long time, and one that needs a short time.
type slowApp struct {
	mount, click time.Duration
	mountErr     error
	clicks       int
	async        int32 // of Slow, that ran
}

func (a *slowApp) Mount(s slowState, _ *Context) (slowState, error) {
	time.Sleep(a.mount)
	return s, a.mountErr
}

func (a *slowApp) Slow(s slowState, ctx *Context) (slowState, error) {
	d, err := time.ParseDuration(ctx.GetString("time"))
	time.Sleep(d)
	Async(ctx, func(context.Context) (int, error) { atomic.AddInt32(&a.async, 1); return 0, nil }, func(s slowState, _ int, err error) (slowState, error) { return s, err })
	return s, err
}

func (a *slowApp) Click(s slowState, _ *Context) (slowState, error) {
	time.Sleep(a.click)
	a.clicks++
	s.N++
	return s, nil
}

func slow(d time.Duration) string { return `{"action":"slow","data":{"time":"` + d.String() + `"}}` }

const click = `{"action":"click"}`

// stalledSocket is a causeSocket whose browser takes no message until stall is
// closed. As with a real one, a write fails after the browser left and after the
// close message.
type stalledSocket struct {
	*causeSocket
	stall chan struct{}
	ended bool // the close message went out
}

func (s *stalledSocket) WriteMessage(kind int, data []byte) error {
	<-s.stall
	select {
	case <-s.closed:
		return net.ErrClosed
	default:
	}
	if s.ended {
		return websocket.ErrCloseSent
	}
	s.ended = kind == WSCloseMessage
	return s.causeSocket.WriteMessage(kind, data)
}

// ReadMessage gives first what arrived before the end, as a real socket does.
func (s *stalledSocket) ReadMessage() (int, []byte, error) {
	select {
	case m := <-s.in:
		return WSTextMessage, []byte(m), nil
	default:
		return s.causeSocket.ReadMessage()
	}
}

type oneSocket struct{ WSConn }

func (o oneSocket) Upgrade(http.ResponseWriter, *http.Request, http.Header) (WSConn, error) {
	return o.WSConn, nil
}

// inBubble opens a page whose network holds up to 2,000 messages. Time costs
// nothing in it.
func inBubble(t *testing.T, app *slowApp, run func(t *testing.T, s *stalledSocket, h *liveHandler), opts ...Option) {
	t.Chdir(t.TempDir()) // for .uploads
	synctest.Test(t, func(t *testing.T) {
		s := &stalledSocket{causeSocket: &causeSocket{in: make(chan string, 2000), closed: make(chan struct{})}, stall: make(chan struct{})}
		close(s.stall)
		store := NewMemorySessionStore()
		defer store.Close()
		h := Must(New("slow", append(opts, WithSessionStore(store), WithParseText(`<p>{{.N}}</p>`), WithUpgrader(oneSocket{s}))...)).Handle(app, AsState(&slowState{}))
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header = http.Header{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}, "Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="}}
		s.take()
		go h.ServeHTTP(httptest.NewRecorder(), r)
		synctest.Wait()
		run(t, s, h.(*liveHandler))
		_ = s.Close()
		if err := h.Shutdown(t.Context()); err != nil {
			t.Error(err)
		}
	})
}

func pongsIn(messages []string) (n int) {
	for _, m := range messages {
		n += strings.Count(m, "pong after")
	}
	return n
}

// TestPongDuringSlowAction: the client closes a connection without a pong for 2
// seconds. So a pong comes at least each 2 seconds, also if clicks wait.
func TestPongDuringSlowAction(t *testing.T) {
	for _, c := range []struct {
		name   string
		app    slowApp
		before []string
	}{
		{"no click waits", slowApp{}, []string{slow(20 * time.Second)}},
		{"one click waits", slowApp{}, []string{slow(20 * time.Second), click}},
		{"two clicks wait", slowApp{}, []string{slow(20 * time.Second), click, click}},
		{"three clicks wait", slowApp{}, []string{slow(20 * time.Second), click, click, click}},
		{"Mount", slowApp{mount: 20 * time.Second}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			inBubble(t, &c.app, func(t *testing.T, s *stalledSocket, _ *liveHandler) {
				for _, m := range c.before {
					s.in <- m
				}
				synctest.Wait()
				s.take()
				for at := 2; at < 20; at += 2 {
					s.in <- ping()
					time.Sleep(2*time.Second - time.Millisecond)
					synctest.Wait()
					if pongsIn(s.take()) == 0 {
						t.Errorf("no pong in the 2 seconds after second %d", at-2)
					}
					time.Sleep(time.Millisecond)
				}
			})
		})
	}
}

// TestPongDuringManyActions: the clicks have the ping behind them. Each of them needs
// less than a second, and all together need many seconds.
func TestPongDuringManyActions(t *testing.T) {
	for name, message := range map[string]string{"clicks": click, "slow and fast actions": slow(0)} {
		t.Run(name, func(t *testing.T) {
			inBubble(t, &slowApp{click: 900 * time.Millisecond}, func(t *testing.T, s *stalledSocket, _ *liveHandler) {
				for range 10 {
					s.in <- click
					s.in <- message
				}
				s.in <- ping()
				s.take()
				for at := range 8 {
					time.Sleep(time.Second + time.Millisecond)
					synctest.Wait()
					if pongsIn(s.take()) == 0 {
						t.Errorf("no pong in second %d", at+1)
					}
				}
			})
		})
	}
}

// TestLeaveDuringSlowAction: a user clicks some times during a slow action, and then
// the page closes. The Async of this action still starts, and the clicks that core
// can still read run. No goroutine stays, or the bubble of the test fails.
func TestLeaveDuringSlowAction(t *testing.T) {
	for _, clicks := range []int{0, 1, 2, 3, 5} {
		for name, leave := range map[string]func(*testing.T, *stalledSocket, *liveHandler){
			"the browser leaves": func(_ *testing.T, s *stalledSocket, _ *liveHandler) { _ = s.Close() },
			"Shutdown": func(t *testing.T, _ *stalledSocket, h *liveHandler) {
				go func() {
					if err := h.Shutdown(t.Context()); err != nil {
						t.Error(err)
					}
				}()
			},
		} {
			t.Run(fmt.Sprintf("%s after %d clicks", name, clicks), func(t *testing.T) {
				app := &slowApp{}
				inBubble(t, app, func(t *testing.T, s *stalledSocket, h *liveHandler) {
					s.in <- slow(closeAnswerWait + 2*time.Second)
					for range clicks {
						s.in <- click
					}
					synctest.Wait()
					leave(t, s, h)
					time.Sleep(20 * time.Second)
					synctest.Wait()
					if app.async != 1 || app.clicks != clicks {
						t.Errorf("%d Async and %d clicks ran", app.async, app.clicks)
					}
				})
			})
		}
	}
}

// TestCloseDuringSlowAction: Close signs a user out, so a click that waits does nothing.
func TestCloseDuringSlowAction(t *testing.T) {
	app := &slowApp{}
	inBubble(t, app, func(t *testing.T, s *stalledSocket, h *liveHandler) {
		s.in <- slow(3 * time.Second)
		for range 5 {
			s.in <- click
		}
		synctest.Wait()
		closeByServer(h.registry.GetAll()[0], WSCloseByServer, "signed out")
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if app.clicks != 0 || h.registry.Count() != 0 {
			t.Errorf("%d clicks ran, and %d connections are open", app.clicks, h.registry.Count())
		}
	})
}

// TestMountFailsWhileClicksWait: the loop never starts, and the reader has a click for
// it. The reader ends, or the bubble of the test fails.
func TestMountFailsWhileClicksWait(t *testing.T) {
	app := &slowApp{mount: time.Second, mountErr: errors.New("no database")}
	inBubble(t, app, func(t *testing.T, s *stalledSocket, h *liveHandler) {
		for range 5 {
			s.in <- click
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if app.clicks != 0 || h.registry.Count() != 0 {
			t.Errorf("%d clicks ran, and %d connections are open", app.clicks, h.registry.Count())
		}
	})
}

// TestNoPongAfterTheBrowserLeft: the reader has the end of the connection and waits
// for the slow action.
func TestNoPongAfterTheBrowserLeft(t *testing.T) {
	inBubble(t, &slowApp{}, func(t *testing.T, s *stalledSocket, _ *liveHandler) {
		s.in <- slow(10 * time.Second)
		s.in <- click
		synctest.Wait()
		_ = s.Close()
		time.Sleep(9 * time.Second)
		if n := pongsIn(s.take()); n > 0 {
			t.Errorf("%d pongs to a browser that left", n)
		}
	})
}

// TestPongFlood: a browser sends 1,000 pings and takes no message. A pong takes no
// place in the queue, so the connection stays open.
func TestPongFlood(t *testing.T) {
	app := &slowApp{}
	inBubble(t, app, func(t *testing.T, s *stalledSocket, h *liveHandler) {
		s.take()
		s.stall = make(chan struct{})
		for range 1000 {
			s.in <- ping()
		}
		synctest.Wait()
		s.in <- click // its answer fills the queue
		time.Sleep(20 * time.Second)
		if h.registry.Count() != 1 {
			t.Error("the pings closed the connection")
		}
		close(s.stall)
		synctest.Wait()
		got := s.take()
		if n := pongsIn(got); n != 1 && n != 2 { // at most one on its way, and one for all others
			t.Errorf("%d pongs, want 1 or 2", n)
		}
		if app.clicks != 1 || !strings.Contains(strings.Join(got, ""), `"action":"click"`) {
			t.Errorf("the click after the pings has no answer: %q", got)
		}
	}, WithWebSocketBufferSize(1))
}

// TestRateLimitAfterSlowAction: the network holds the clicks that come during a slow
// action. They get an answer if the browser sent them at a permitted speed, and a
// flood does not. The limit is the default: 10 in a second, and 20 at one moment.
func TestRateLimitAfterSlowAction(t *testing.T) {
	const second = time.Second
	sent := 0
	send := func(s *stalledSocket, n int, message string, pause time.Duration) {
		for range n {
			if message == click {
				sent++
			}
			s.in <- message
			time.Sleep(pause)
		}
	}
	for _, c := range []struct {
		name        string
		app         slowApp
		do          func(*stalledSocket)
		least, most int // clicks that pass
	}{
		{"41 clicks at 8 in a second", slowApp{}, func(s *stalledSocket) {
			send(s, 1, slow(5500*time.Millisecond), second/8)
			send(s, 41, click, second/8)
		}, 41, 41},
		{"the same, and one second later 41 at one moment", slowApp{}, func(s *stalledSocket) {
			send(s, 1, slow(5500*time.Millisecond), second/8)
			send(s, 41, click, second/8)
			time.Sleep(2 * second)
			send(s, 41, click, 0)
		}, 41 + 20, 41 + 20},
		{"1,000 clicks at one moment", slowApp{}, func(s *stalledSocket) {
			send(s, 1, slow(5500*time.Millisecond), second/8)
			send(s, 1000, click, 0)
		}, 41, 80},
		{"1,000 clicks at the end of the action", slowApp{}, func(s *stalledSocket) {
			send(s, 1, slow(5500*time.Millisecond), 5400*time.Millisecond)
			send(s, 1000, click, 0)
		}, 20, 22},
		{"41 clicks at one moment after an action during which none came", slowApp{}, func(s *stalledSocket) {
			send(s, 1, slow(5500*time.Millisecond), 6*second)
			send(s, 41, click, 0)
		}, 20, 20},
		{"40 clicks at 8 in a second, with a method of 200 ms", slowApp{click: second / 5}, func(s *stalledSocket) {
			send(s, 40, click, second/8)
		}, 40, 40},
		// 20, and 10 in each of the 10 seconds.
		{"a flood of 10 seconds, with a method of 50 ms", slowApp{click: second / 20}, func(s *stalledSocket) {
			send(s, 1000, click, second/100)
		}, 110, 121},
		{"41 clicks at 8 in a second during Mount", slowApp{mount: 5500 * time.Millisecond}, func(s *stalledSocket) {
			send(s, 41, click, second/8)
		}, 41, 41},
	} {
		t.Run(c.name, func(t *testing.T) {
			inBubble(t, &c.app, func(t *testing.T, s *stalledSocket, _ *liveHandler) {
				sent = 0
				c.do(s)
				time.Sleep(time.Minute)
				synctest.Wait()
				if n := c.app.clicks; n < c.least || n > c.most {
					t.Errorf("%d clicks pass, want %d to %d", n, c.least, c.most)
				}
				if n := strings.Count(strings.Join(s.take(), ""), "_rate_limit"); n+c.app.clicks != sent {
					t.Errorf("%d clicks pass and %d get a refusal, and the browser sent %d", c.app.clicks, n, sent)
				}
			})
		})
	}
}

// TestRateLimitAfterSlowActionOverTCP has a real network, where the reader and the
// loop run beside each other. All 30 clicks come during the action.
func TestRateLimitAfterSlowActionOverTCP(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(Must(New("slow", WithParseText(`<p>{{.N}}</p>`), WithMessageRateLimit(100, 5))).Handle(&slowApp{}, AsState(&slowState{})))
	defer server.Close()
	ws := connectWS(t, "ws"+strings.TrimPrefix(server.URL, "http"))
	defer func() { _ = ws.Close() }()
	sendWSAction(t, ws, "slow", map[string]any{"time": "400ms"})
	for range 30 {
		sendWSAction(t, ws, "click", nil)
	}
	for n := range 31 {
		if m := fmt.Sprint(readWSUpdate(t, ws, 5*time.Second)); strings.Contains(m, "_rate_limit") {
			t.Fatalf("answer %d is a refusal: %s", n, m)
		}
	}
}
