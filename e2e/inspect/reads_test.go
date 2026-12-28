package inspect

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type readsState struct{ Rows []string }

type readsCtrl struct {
	mu     sync.Mutex
	rows   []string
	mounts atomic.Int32
}

func (c *readsCtrl) Mount(s readsState, ctx *lt.Context) (readsState, error) {
	lt.Reads(ctx, "hidden-rows")
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mounts.Add(1)
	s.Rows = append([]string(nil), c.rows...)
	return s, nil
}

func (c *readsCtrl) add(row string) {
	c.mu.Lock()
	c.rows = append(c.rows, row)
	c.mu.Unlock()
	lt.Changed(context.Background(), "hidden-rows")
}

// window minimizes the window of the tab, or shows it again. Its page is then hidden, or
// visible.
func window(state browser.WindowState) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		id, _, err := browser.GetWindowForTarget().Do(ctx)
		if err != nil {
			return err
		}
		return browser.SetWindowBounds(id, &browser.Bounds{WindowState: state}).Do(ctx)
	})
}

// TestReadsHidden: a page that the user does not see waits up to 30 seconds for its
// refresh, and is right at once when it shows. This also holds for a page that opens in
// the background.
func TestReadsHidden(t *testing.T) {
	bundle := clientBundle(t)
	if bundle == nil {
		t.Skip("needs the client of this change in LVT_CLIENT_BUNDLE")
	}
	log := &syncBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	app := &readsCtrl{rows: []string{"first"}}
	url := serveApp(t, bundle, `<!DOCTYPE html><html><head><title>{{len .Rows}} tasks</title></head><body>
<ul>{{range .Rows}}<li data-key="{{.}}">{{.}}</li>{{end}}</ul><script src="/client.js"></script></body></html>`,
		app, &readsState{})

	for _, background := range []bool{false, true} {
		t.Run(fmt.Sprintf("opens in the background %t", background), func(t *testing.T) {
			ctx, s := startTab(t, log.String)
			// A hidden page draws no frames, so the poll must not wait for one.
			connected := chromedp.Poll(`document.querySelector("[data-lvt-id]") && !document.querySelector("[data-lvt-loading]")`, nil, chromedp.WithPollingInterval(100*time.Millisecond))
			open := []chromedp.Action{chromedp.Navigate(url), connected}
			hide := window(browser.WindowStateMinimized)
			if background {
				open = append([]chromedp.Action{chromedp.Navigate("about:blank"), hide}, open...)
			}
			if err := chromedp.Run(ctx, open...); err != nil {
				t.Fatal(err)
			}
			if !background {
				if err := chromedp.Run(ctx, hide); err != nil {
					t.Fatal(err)
				}
			}
			waitFor(t, ctx, "a hidden page", `document.visibilityState==="hidden"`)
			time.Sleep(time.Second) // the ping of the client arrives

			before := app.mounts.Load()
			row := "while-hidden-" + strconv.FormatBool(background)
			start := time.Now()
			app.add(row)
			app.add(row + "-2")
			time.Sleep(3 * time.Second)
			if got := app.mounts.Load() - before; got != 0 {
				t.Errorf("Mount ran %d times within 4 s while the page was hidden", got)
			}
			shown := `document.body.textContent.includes(` + quote(row) + `)`
			if !background { // the refresh comes 30 s after the last Mount, also while hidden
				waitLong(t, ctx, 35*time.Second, `document.title.startsWith(String(document.querySelectorAll("li").length)) && `+shown)
				if got := app.mounts.Load() - before; got != 1 {
					t.Errorf("Mount ran %d times for 2 changes while hidden, want 1", got)
				}
				t.Logf("the hidden page was right after %v", time.Since(start))
				row = "after-the-pause"
				shown = `document.body.textContent.includes(` + quote(row) + `)`
				app.add(row)
				time.Sleep(time.Second)
			}
			var has bool
			if err := chromedp.Run(ctx, chromedp.Evaluate(shown, &has)); err != nil {
				t.Fatal(err)
			}
			if has {
				t.Fatal("the hidden page has the row already")
			}
			start = time.Now()
			if err := chromedp.Run(ctx, window(browser.WindowStateNormal)); err != nil {
				t.Fatal(err)
			}
			waitFor(t, ctx, "the row on the shown page", shown)
			if got := time.Since(start); got > 2*time.Second {
				t.Errorf("the page was right %v after it showed", got)
			}
			checkConsole(t, s)
		})
	}
}

func waitLong(t *testing.T, ctx context.Context, limit time.Duration, js string) {
	t.Helper()
	if err := chromedp.Run(ctx, chromedp.Poll(js, nil, chromedp.WithPollingTimeout(limit), chromedp.WithPollingInterval(100*time.Millisecond))); err != nil {
		t.Fatalf("%s: %v", js, err)
	}
}
