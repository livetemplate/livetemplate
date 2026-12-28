package inspect

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type roomState struct {
	Member bool
	News   string
}

// roomCtrl asks for the topic of a room. guarded is the way of older docs: the page load does
// not ask.
type roomCtrl struct{ guarded bool }

func (c roomCtrl) Mount(s roomState, ctx *lt.Context) (roomState, error) {
	if c.guarded && ctx.IsInitialMount() {
		return s, nil
	}
	if err := ctx.Subscribe("room/1"); err != nil {
		return s, err
	}
	s.Member = true
	return s, nil
}

func (roomCtrl) Announce(s roomState, _ *lt.Context) (roomState, error) {
	s.News = "news"
	return s, nil
}

// TestRefusedTopicAfterABreak: the user loses the right to a room while the page has no
// connection. The page stays open, and with it the text that the user typed.
func TestRefusedTopicAfterABreak(t *testing.T) {
	bundle := clientBundle(t)
	for _, guarded := range []bool{false, true} {
		t.Run(fmt.Sprintf("guarded=%v", guarded), func(t *testing.T) {
			var refuses atomic.Bool
			var loads, sockets atomic.Int32
			tmpl := lt.Must(lt.New("room", lt.WithParseText(`<!DOCTYPE html><html><head><title>R</title></head><body>
<p>{{if .Member}}member{{else}}guest{{end}}</p><output>{{.News}}</output><form><textarea name="text"></textarea></form><script src="/client.js"></script></body></html>`),
				lt.WithTopicACL(func(string, string, *http.Request) (bool, error) { return !refuses.Load(), nil })))
			room := tmpl.Handle(roomCtrl{guarded}, lt.AsState(&roomState{}))
			mux := http.NewServeMux()
			serveClient(mux, bundle)
			mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
				switch {
				case lt.WSIsUpgrade(r):
					sockets.Add(1)
				case r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html"):
					loads.Add(1)
				}
				room.ServeHTTP(w, r)
			})
			ln, err := net.Listen("tcp", ":0")
			if err != nil {
				t.Fatal(err)
			}
			wire := &droppedNet{Listener: ln}
			srv := &http.Server{Handler: mux}
			go func() { _ = srv.Serve(wire) }()
			t.Cleanup(func() { _ = srv.Close() })

			ctx, _ := startTab(t, func() string { return fmt.Sprintf("%d page loads, %d connections", loads.Load(), sockets.Load()) })
			if err := chromedp.Run(ctx, chromedp.Navigate(fmt.Sprintf("http://host.docker.internal:%d/", ln.Addr().(*net.TCPAddr).Port))); err != nil {
				t.Fatal(err)
			}
			waitFor(t, ctx, "the page of a member", `document.querySelector("p")?.textContent==="member"&&liveTemplateClient.isReady()`)
			if err := chromedp.Run(ctx, chromedp.SendKeys("textarea", "a long message", chromedp.ByQuery)); err != nil {
				t.Fatal(err)
			}
			announce := func() {
				t.Helper()
				if err := room.Publish("room/1", "announce", nil); err != nil {
					t.Fatal(err)
				}
			}
			announce()
			waitFor(t, ctx, "the news of the topic", `document.querySelector("output").textContent==="news"`)
			refuses.Store(true)
			for range 2 {
				before := sockets.Load()
				wire.set(true)
				time.Sleep(200 * time.Millisecond)
				wire.set(false)
				for end := time.Now().Add(20 * time.Second); sockets.Load() == before; time.Sleep(50 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("the page did not connect again")
					}
				}
				waitFor(t, ctx, "the page of a guest", `document.querySelector("p")?.textContent==="guest"&&liveTemplateClient.isReady()`)
			}
			announce()
			time.Sleep(2 * time.Second)
			waitFor(t, ctx, "no news", `document.querySelector("output").textContent===""`)
			waitFor(t, ctx, "the typed text", `document.querySelector("textarea")?.value==="a long message"`)
			if n := loads.Load(); n != 1 {
				t.Errorf("%d page loads, want 1", n)
			}
		})
	}
}
