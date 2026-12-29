package inspect

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type goneState struct{ Case string }

type goneCtrl struct {
	gone         atomic.Bool
	socket, work atomic.Int32 // the runs that the two "only" cases must have
}

func (c *goneCtrl) Mount(s goneState, ctx *lt.Context) (goneState, error) {
	s.Case = ctx.GetString("case")
	if err := ctx.Subscribe("all"); err != nil {
		return s, err
	}
	switch s.Case {
	case "missing":
		return s, lt.ErrNotFound
	case "secret":
		return s, ctx.Subscribe("secret")
	case "removed":
		if c.gone.Load() {
			return s, lt.ErrNotFound
		}
	case "only on the socket":
		if !ctx.IsInitialMount() {
			c.socket.Add(1)
			return s, lt.ErrNotFound
		}
	case "only in the work":
		lt.Async(ctx, func(context.Context) (int, error) { c.work.Add(1); return 0, lt.ErrNotFound },
			func(s goneState, _ int, err error) (goneState, error) { return s, err })
	}
	return s, nil
}

// TestGoneInChrome: a link and a Remount end on the 404 or the 403 of the address. A Mount
// that fails only for the socket, or work that fails on the first load, loads the page one time.
func TestGoneInChrome(t *testing.T) {
	bundle := clientBundle(t)
	if bundle == nil {
		t.Skip("needs the client of this change in LVT_CLIENT_BUNDLE")
	}
	log := &syncBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	tmpl, err := lt.New("page", lt.WithParseFS(fstest.MapFS{"page.tmpl": {Data: []byte(`<!DOCTYPE html><html><head><title>gone</title></head><body>
<h1>{{.Case}}</h1><a id="missing" href="?case=missing">m</a><a id="secret" href="?case=secret">s</a><script src="/client.js"></script></body></html>`)}}, "page.tmpl"),
		lt.WithPermissiveOriginCheck(),
		lt.WithTopicACL(func(topic, _ string, _ *http.Request) (bool, error) { return topic != "secret", nil }))
	if err != nil {
		t.Fatal(err)
	}
	app := &goneCtrl{}
	handler := tmpl.Handle(app, lt.AsState(&goneState{}))
	mux := http.NewServeMux()
	serveClient(mux, bundle)
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Without a Referer, core cannot see that a page loads its own address again.
		w.Header().Set("Referrer-Policy", "no-referrer")
		// Chrome sends this header only to a secure address. With it, the page load does not
		// wait for the work of Mount.
		if r.Header.Get("Upgrade") == "" && strings.Contains(r.Header.Get("Accept"), "text/html") {
			r.Header.Set("Sec-Fetch-Dest", "document")
		}
		handler.ServeHTTP(w, r)
	}))
	address := serve(t, mux)

	connected := chromedp.Poll(`document.querySelector("[data-lvt-id]") && !document.querySelector("[data-lvt-loading]")`, nil)
	open := func(t *testing.T, which string) context.Context {
		ctx, _ := startTab(t, log.String)
		if err := chromedp.Run(ctx, chromedp.Navigate(address+"?case="+url.QueryEscape(which)), connected); err != nil {
			t.Fatal(err)
		}
		return ctx
	}
	ends := func(t *testing.T, ctx context.Context, want string) {
		t.Helper()
		waitFor(t, ctx, "the answer "+want, `document.body.textContent.trim()===`+quote(want))
	}

	t.Run("a link to a missing record", func(t *testing.T) {
		ctx := open(t, "")
		if err := chromedp.Run(ctx, chromedp.Click("#missing", chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
		ends(t, ctx, "404 page not found")
	})
	t.Run("a link to a refused topic", func(t *testing.T) {
		ctx := open(t, "")
		if err := chromedp.Run(ctx, chromedp.Click("#secret", chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
		ends(t, ctx, "Forbidden")
	})
	t.Run("a Remount after the record went", func(t *testing.T) {
		ctx := open(t, "removed")
		app.gone.Store(true)
		if err := handler.Remount("all"); err != nil {
			t.Fatal(err)
		}
		ends(t, ctx, "404 page not found")
	})
	for which, ran := range map[string]*atomic.Int32{"only on the socket": &app.socket, "only in the work": &app.work} {
		t.Run(which, func(t *testing.T) {
			ctx, _ := startTab(t, log.String)
			var loads atomic.Int32
			chromedp.ListenTarget(ctx, func(ev any) {
				if e, ok := ev.(*page.EventFrameNavigated); ok && e.Frame.ParentID == "" {
					loads.Add(1)
				}
			})
			if err := chromedp.Run(ctx, chromedp.Navigate(address+"?case="+url.QueryEscape(which))); err != nil {
				t.Fatal(err)
			}
			time.Sleep(5 * time.Second)
			waitFor(t, ctx, "the page, not an error page", `!!document.querySelector("h1")`)
			if got := loads.Load(); got != 1 {
				t.Errorf("the browser loaded the page %d times, want 1", got)
			}
			if ran.Load() == 0 {
				t.Error("the failure did not happen")
			}
		})
	}
}
