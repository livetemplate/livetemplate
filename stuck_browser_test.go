package livetemplate

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type bigState struct{ Text string }

type bigController struct{}

func (bigController) Grow(s bigState, ctx *Context) (bigState, error) {
	s.Text = strings.Repeat(string(rune('a'+ctx.GetInt("n"))), 3<<20)
	return s, nil
}

// TestStuckBrowserStopsNobody: one browser takes no more bytes and keeps its
// socket. Other browsers can still open the page.
func TestStuckBrowserStopsNobody(t *testing.T) {
	t.Parallel()
	srv, wsURL, h := setupTopicServerH(t, bigController{}, AsState(&bigState{}), `<p>{{.Text}}</p>`,
		WithAuthenticator(headerGroupAuth{}), WithWebSocketBufferSize(1), WithMessageRateLimit(0, 0))
	stuck, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"X-Group": {"stuck"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stuck.Close() })
	for n := range 12 {
		sendWSAction(t, stuck, "grow", map[string]any{"n": n})
	}
	open := func(when string) {
		opened := make(chan struct{})
		go func() {
			ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), http.Header{"X-Group": {"other"}})
			if err != nil {
				return
			}
			defer func() { _ = ws.Close() }()
			if _, _, err := ws.ReadMessage(); err == nil {
				close(opened)
			}
		}()
		select {
		case <-opened:
		case <-time.After(3 * time.Second):
			t.Errorf("%s, another browser gets no page for 3 seconds", when)
		}
	}
	time.Sleep(500 * time.Millisecond)
	open("while an answer waits for room in the queue")
	time.Sleep(5 * time.Second)
	open("while core closes the page")
	// Core waits 5 seconds for the last messages, and then closes the socket.
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		found := make(chan int, 1)
		go func() { found <- len(h.(*liveHandler).registry.GetByGroup("stuck")) }()
		select {
		case n := <-found:
			if n == 0 {
				return
			}
		case <-time.After(time.Second):
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("the stuck page is still there")
}
