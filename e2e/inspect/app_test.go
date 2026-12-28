package inspect

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
)

type appState struct{ N int }

type appCtrl struct{}

func (appCtrl) Mount(s appState, _ *lt.Context) (appState, error) {
	time.Sleep(150 * time.Millisecond) // a slow query without Async
	return s, nil
}

func (appCtrl) Add(s appState, _ *lt.Context) (appState, error) {
	s.N++
	return s, nil
}

func (appCtrl) DeleteAll(s appState, _ *lt.Context) (appState, error) {
	s.N = 0
	return s, nil
}

func (appCtrl) Archive(s appState, _ *lt.Context) (appState, error) { return s, nil }

// TestActionsAndMount: the tool shows each action of the app, with what its page offered,
// and marks the slow Mount.
func TestActionsAndMount(t *testing.T) {
	bundle := clientBundle(t)
	rec := inspect.NewRecorder(inspect.Info{Hosts: []string{"host.docker.internal"}}, nil)
	page := `<!DOCTYPE html><html><head><title>A</title></head><body><p>{{.N}}</p><button name="add">Add</button><script src="/client.js"></script></body></html>`
	app := serveApp(t, bundle, page, appCtrl{}, &appState{}, lt.WithInspect(rec))
	tool := serve(t, rec)
	ctx, _ := startTab(t, func() string { return "" })
	if err := chromedp.Run(ctx, chromedp.Navigate(app)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the page", `window.liveTemplateClient?.isReady()`)
	if err := chromedp.Run(ctx, chromedp.Click("button", chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the answer", `document.querySelector("p").textContent==="1"`)
	// A script sends an action that the page has no button for.
	if err := chromedp.Run(ctx, chromedp.Evaluate(`liveTemplateClient.send({action:"deleteAll"})`, nil)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the answer", `document.querySelector("p").textContent==="0"`)
	time.Sleep(500 * time.Millisecond)

	var text string
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1100, 800),
		chromedp.Navigate(tool),
		chromedp.Click(`[data-f="app"]`, chromedp.ByQuery),
		chromedp.WaitVisible("table.facts", chromedp.ByQuery),
		chromedp.Text("#template", &text, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	rows := strings.Join(strings.Fields(text), " ")
	for _, want := range []string{"add no offered", "archive no did not run", "delete_all no not offered (1 of 1 run)", "slow, without Async"} {
		if !strings.Contains(rows, want) {
			t.Errorf("the dialog has no %q: %s", want, rows)
		}
	}
	if strings.Contains(strings.ToLower(rows), "warning") {
		t.Errorf("the dialog has a warning: %s", rows)
	}
	if file := os.Getenv("LVT_SCREENSHOT"); file != "" {
		var png []byte
		if err := chromedp.Run(ctx, chromedp.CaptureScreenshot(&png)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, png, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
