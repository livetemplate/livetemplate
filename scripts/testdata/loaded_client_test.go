// Package loadedclient is no package of core. scripts/use-client.sh copies this
// file into lvt or docs, where CI runs it before the browser tests.
package loadedclient

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/livetemplate/livetemplate"
	e2etest "github.com/livetemplate/lvt/testing"
)

type controller struct{}

type state struct{ N int }

func (controller) More(s state, _ *livetemplate.Context) (state, error) {
	s.N++
	return s, nil
}

// TestLoadedClient: Chrome loads the client under test, byte for byte, and it works. A page
// gets the client in one of two ways: a test serves it, or the page has the address in core.
func TestLoadedClient(t *testing.T) {
	want := os.Getenv("CLIENT_UNDER_TEST_SHA256")
	if want == "" {
		t.Fatal("CLIENT_UNDER_TEST_SHA256 is not set, see scripts/use-client.sh of core")
	}
	for name, script := range map[string]string{"served by the test": "/client.js", "at the address in core": livetemplate.ClientScriptURL} {
		t.Run(name, func(t *testing.T) {
			page := `<!DOCTYPE html><html><head><title>L</title></head><body><p>{{.N}}</p><button name="more">More</button><script src="` + script + `"></script></body></html>`
			tmpl := livetemplate.Must(livetemplate.New("loaded", livetemplate.WithParseText(page), livetemplate.WithPermissiveOriginCheck()))
			mux := http.NewServeMux()
			mux.Handle("/", tmpl.Handle(controller{}, livetemplate.AsState(&state{})))
			mux.HandleFunc("/client.js", e2etest.ServeClientLibrary)
			port, err := e2etest.GetFreePort()
			if err != nil {
				t.Fatal(err)
			}
			server := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: mux}
			go func() { _ = server.ListenAndServe() }()
			t.Cleanup(func() { _ = server.Close() })

			chrome, cleanup := e2etest.SetupDockerChrome(t, time.Minute)
			defer cleanup()
			scripts, faults := make(chan network.RequestID, 10), make(chan string, 10)
			chromedp.ListenTarget(chrome.Context, func(ev any) {
				switch e := ev.(type) {
				case *network.EventResponseReceived:
					if e.Type == network.ResourceTypeScript {
						scripts <- e.RequestID
					}
				case *runtime.EventExceptionThrown:
					select {
					case faults <- e.ExceptionDetails.Error():
					default:
					}
				}
			})
			var body []byte
			if err := chromedp.Run(chrome.Context,
				network.Enable(),
				chromedp.Navigate(e2etest.GetChromeTestURL(port)),
				chromedp.Poll(`window.liveTemplateClient?.isReady()`, nil),
				chromedp.Click("button"),
				chromedp.Poll(`document.querySelector("p").textContent === "1"`, nil),
				chromedp.ActionFunc(func(ctx context.Context) (err error) {
					body, err = network.GetResponseBody(<-scripts).Do(ctx)
					return err
				}),
			); err != nil {
				for len(faults) > 0 {
					t.Log("in the browser:", <-faults)
				}
				t.Fatalf("the client under test does not work in the page with %s: %v", script, err)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(body)); got != want {
				t.Fatalf("Chrome loaded a different client from %s: %s, %d bytes, starts with %q. The client under test is %s",
					script, got, len(body), strings.TrimSpace(string(body[:min(80, len(body))])), want)
			}
		})
	}
}
