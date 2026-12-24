package inspect

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/inspect/exampleapp"
)

// TestToolShowsTemplate clicks on the place of a slot. The tool shows the file at
// that line, in a saved set and in a running app.
func TestToolShowsTemplate(t *testing.T) {
	live := startLive(t)
	rec := live.restart(inspect.Info{}, nil)
	saved, err := exampleapp.Saved()
	if err != nil {
		t.Fatal(err)
	}
	rec.Save("example", saved["example"])
	old := saved["example"]
	old.Templates = nil
	rec.Save("no-files", old)

	files := fstest.MapFS{
		"page.tmpl":       {Data: []byte("<main>\n" + strings.Repeat("<p>line</p>\n", 80) + "<ul>{{range .Rows}}\n<li data-key=\"{{.ID}}\">{{template \"card\" .}}</li>{{end}}</ul>\n<b>{{.Total}}</b>\n</main>")},
		"parts/card.tmpl": {Data: []byte("{{define \"card\"}}\n<i>{{.Text}}</i> <s>&lt;b&gt;</s>{{end}}")},
	}
	page := lt.Must(lt.New("shop/list", lt.WithInspect(rec), lt.WithParseFS(files, "page.tmpl", "parts/card.tmpl"))).NewPage()
	type row struct{ ID, Text string }
	for i := range 2 {
		state := map[string]any{"Total": i, "Rows": []row{{"a", fmt.Sprint("text ", i)}, {"b", "same"}}}
		if err := page.Update(io.Discard, state); err != nil {
			t.Fatal(err)
		}
	}
	records := rec.Records()
	id := records[len(records)-1].ID

	ctx, s := startTab(t, func() string { return "the server runs in the test" })
	const marked = `[...document.querySelectorAll('#template[open] [aria-current]')].map(e=>e.closest('details').dataset.file+'|'+e.textContent).join()`
	open := func(button string) string {
		t.Helper()
		if err := chromedp.Run(ctx, chromedp.Click(button, chromedp.ByQuery), chromedp.WaitVisible(`#template [aria-current]`, chromedp.ByQuery)); err != nil {
			t.Fatalf("%s: %v", button, err)
		}
		if !eval[bool](t, ctx, `(r=>r.top>=0&&r.bottom<=innerHeight&&r.right<=innerWidth)(document.querySelector('#template [aria-current]').getBoundingClientRect())`) {
			t.Errorf("%s: the line is not in the window", button)
		}
		return eval[string](t, ctx, marked)
	}
	shut := func() {
		t.Helper()
		if err := chromedp.Run(ctx, chromedp.Click(`#template .top button`, chromedp.ByQuery), chromedp.WaitNotVisible(`#template`, chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
	}
	for _, size := range sizes {
		html := openPage(t, ctx, s, live.base+"saved/example#u4-diff", "#sheet h2", size[0], size[1])
		contains(t, html, "{{range .Todos}}", "page.tmpl:2")
		if got := open(`.sn1 [data-place="page.tmpl:2"]`); got != "page.tmpl|"+strings.Split(exampleapp.Template, "\n")[1] {
			t.Errorf("at %d, the example shows %q", size[0], got)
		}
		contains(t, eval[string](t, ctx, `document.querySelector('#template').textContent`), "No page file has a {{define}}.", "page.tmpl:1", "The page has a <body>.")
		shut()

		html = openPage(t, ctx, s, fmt.Sprintf("%s#u%d-diff", live.base, id), "#sheet h2", size[0], size[1])
		contains(t, html, "{{range .Rows}}", "{{.Total}}", "page.tmpl:84")
		if got := open(`.sn1 [data-place="page.tmpl:84"]`); got != "page.tmpl|<b>{{.Total}}</b>" {
			t.Errorf("at %d, the app shows %q", size[0], got)
		}
		shut()
		if f := eval[string](t, ctx, `document.activeElement.dataset.place`); f != "page.tmpl:84" {
			t.Errorf("after Close, the focus is on %q", f)
		}
		// A slot of a row is in another file, and has the line that calls it.
		if got := open(`.sc [data-place="parts/card.tmpl:2"]`); got != "parts/card.tmpl|<i>{{.Text}}</i> <s>&lt;b&gt;</s>{{end}}" {
			t.Errorf("at %d, the row shows %q", size[0], got)
		}
		shut()
		if got := open(`.sc .by [data-place="page.tmpl:83"]`); !strings.HasPrefix(got, `page.tmpl|<li data-key="{{.ID}}">{{template "card" .}}`) {
			t.Errorf("at %d, the call shows %q", size[0], got)
		}
		shut()

		html = openPage(t, ctx, s, live.base+"saved/no-files#u4-diff", "#sheet h2", size[0], size[1])
		contains(t, html, "page.tmpl:2")
		if n := eval[int](t, ctx, `document.querySelectorAll('[data-place]').length`); n != 0 {
			t.Errorf("a set without files has %d buttons to open one", n)
		}
	}
	checkConsole(t, s)
}
