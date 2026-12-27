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

type roomState struct{ Member bool }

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

// TestRefusedTopicAfterABreak: the user loses the right to a room while the page has no
// connection. The browser then loads the page one time and shows "Forbidden". With the guard
// of older docs, the page load works, so the page stays open.
func TestRefusedTopicAfterABreak(t *testing.T) {
	bundle := clientBundle(t)
	if bundle == nil {
		t.Skip("the released client does not know this rule")
	}
	for _, guarded := range []bool{false, true} {
		t.Run(fmt.Sprintf("guarded=%v", guarded), func(t *testing.T) {
			var refuses atomic.Bool
			var loads, sockets atomic.Int32
			tmpl := lt.Must(lt.New("room", lt.WithParseText(`<!DOCTYPE html><html><head><title>R</title></head><body>
<p>{{if .Member}}member{{else}}guest{{end}}</p><script src="/client.js"></script></body></html>`),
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
			breaks := func() {
				before := sockets.Load()
				wire.set(true)
				time.Sleep(200 * time.Millisecond)
				wire.set(false)
				for end := time.Now().Add(20 * time.Second); sockets.Load() == before; time.Sleep(50 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("the page did not connect again")
					}
				}
			}
			refuses.Store(true)
			breaks()
			if !guarded {
				waitFor(t, ctx, "Forbidden", `document.body.textContent.trim()==="Forbidden"`)
				time.Sleep(3 * time.Second) // a loop would load the page again
				if n := loads.Load(); n != 2 {
					t.Errorf("%d page loads, want 2", n)
				}
				return
			}
			// The page had a good connection before, so it loads one time. The new page has the
			// refusal from its start, and stays.
			waitFor(t, ctx, "the page of a guest", `document.querySelector("p")?.textContent==="guest"&&liveTemplateClient.isReady()`)
			time.Sleep(3 * time.Second)
			breaks()
			time.Sleep(3 * time.Second)
			if n := loads.Load(); n != 2 {
				t.Errorf("%d page loads, want 2", n)
			}
			waitFor(t, ctx, "the page of a guest", `document.querySelector("p")?.textContent==="guest"`)
		})
	}
}
