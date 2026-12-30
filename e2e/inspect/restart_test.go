package inspect

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/gorilla/websocket"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/pubsub"
)

type restartState struct {
	Clicks int `lvt:"persist"`
	News   string
}

// otherServers says that the app has more than one server. The test sends nothing over it.
type otherServers struct{ pubsub.Broadcaster }

func (otherServers) Start() error                                                 { return nil }
func (otherServers) RegisterServerActionHandler(pubsub.ServerActionHandler) error { return nil }

type restartCtrl struct{ sockets *atomic.Int32 }

func (c restartCtrl) Mount(s restartState, ctx *lt.Context) (restartState, error) {
	if ctx.IsNewConnect() || ctx.IsReconnect() {
		c.sockets.Add(1)
	}
	return s, ctx.Subscribe("news")
}

func (restartCtrl) Click(s restartState, _ *lt.Context) (restartState, error) {
	s.Clicks++
	return s, nil
}

func (restartCtrl) Tell(s restartState, ctx *lt.Context) (restartState, error) {
	s.News = ctx.GetString("text")
	return s, nil
}

// TestRestartDuringClicks: a user clicks during the restart of one of several servers. The
// page waits for its group, then works over HTTP, and then connects to the new server.
func TestRestartDuringClicks(t *testing.T) {
	store := lt.NewMemorySessionStore() // as Redis, both servers have it
	t.Cleanup(store.Close)
	start := func() (lt.LiveHandler, *atomic.Int32) {
		c := restartCtrl{new(atomic.Int32)}
		return lt.Must(lt.New("restart", lt.WithSessionStore(store), lt.WithPubSubBroadcaster(otherServers{}), lt.WithTopicACL(func(string, string, *http.Request) (bool, error) { return true, nil }),
			lt.WithParseText(`<!DOCTYPE html><html><head><title>R</title></head><body data-lvt-heartbeat-ms="1000">
<p>{{.Clicks}}</p><output>{{.News}}</output><button name="click">Click</button><form><textarea name="text"></textarea></form><script src="/client.js"></script></body></html>`))).
			Handle(c, lt.AsState(&restartState{})), c.sockets
	}
	old, oldSockets := start()
	fresh, freshSockets := start()
	var server atomic.Pointer[lt.LiveHandler]
	server.Store(&old)
	mux := http.NewServeMux()
	serveClient(mux, clientBundle(t))
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) { (*server.Load()).ServeHTTP(w, r) })
	url := serve(t, mux)

	ctx, _ := startTab(t, func() string {
		return fmt.Sprintf("%d connections to the old server, %d to the new one", oldSockets.Load(), freshSockets.Load())
	})
	if err := chromedp.Run(ctx, chromedp.Navigate(url)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the page", `liveTemplateClient?.isReady()`)
	if err := chromedp.Run(ctx, chromedp.SendKeys("textarea", "a long message", chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	for range 120 {
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(strings.Replace(url, "host.docker.internal", "127.0.0.1", 1), "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ws.Close() })
		go func() {
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					return
				}
			}
		}()
	}

	clicks, lost := 0, 0
	click := func() {
		t.Helper()
		clicks++
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); lost++ {
			time.Sleep(120 * time.Millisecond) // the limit is 10 actions a second
			// The client loses a click between a refused WebSocket and the JSON of the page, see the
			// known gaps of M5h.
			waitFor(t, ctx, "the end of a try to connect", `!liveTemplateClient.reconnecting&&(document.querySelector("button").click(),true)`)
			for range 30 {
				var shows bool
				if err := chromedp.Run(ctx, chromedp.Evaluate(fmt.Sprintf(`document.querySelector("p").textContent==="%d"`, clicks), &shows)); err != nil {
					t.Fatal(err)
				}
				if shows {
					return
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		t.Fatalf("click %d did not come", clicks)
	}
	began := time.Now()
	down := make(chan error, 1)
	go func() { down <- old.Shutdown(context.Background()) }()
	for ended := false; !ended; {
		click()
		select {
		case err := <-down:
			if err != nil {
				t.Error(err)
			}
			ended = true
		default:
		}
	}
	if took := time.Since(began); took < 4*time.Second || took > 7*time.Second {
		t.Errorf("Shutdown took %v, want about 5 seconds", took)
	}
	server.Store(&fresh)
	for end := time.Now().Add(20 * time.Second); freshSockets.Load() == 0; click() {
		if time.Now().After(end) {
			t.Fatal("the page did not connect to the new server")
		}
	}
	click()
	if err := fresh.Publish("news", "tell", map[string]any{"text": "after the restart"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the news of the new server", `document.querySelector("output").textContent==="after the restart"`)
	waitFor(t, ctx, "the typed text", `document.querySelector("textarea").value==="a long message"`)
	if lost > 1 { // one can meet the close message on its way
		t.Errorf("%d clicks got lost, want at most 1", lost)
	}
	t.Logf("%d clicks, %d lost, the page was back after %v", clicks, lost, time.Since(began))
	if err := fresh.Shutdown(t.Context()); err != nil {
		t.Error(err)
	}
}
