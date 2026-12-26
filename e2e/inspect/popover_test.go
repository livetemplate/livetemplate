package inspect

import (
	"testing"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
)

type menuState struct {
	Rows  []string
	Title string
}

type menuCtrl struct{}

func (menuCtrl) Add(s menuState, _ *lt.Context) (menuState, error) {
	s.Rows = append(s.Rows[:len(s.Rows):len(s.Rows)], "new")
	s.Title = "added"
	return s, nil
}

func (menuCtrl) Turn(s menuState, _ *lt.Context) (menuState, error) {
	s.Rows = []string{"c", "b", "a", "new"}
	s.Title = "turned"
	return s, nil
}

// TestOpenPopoverInChrome: the content of an open popover changes at once, and the
// popover stays open, also in a row that moves in a browser without moveBefore.
func TestOpenPopoverInChrome(t *testing.T) {
	bundle := clientBundle(t)
	const list = `<div id="menu" popover><h2>{{.Title}}</h2><input name="find"><ul>{{range .Rows}}<li data-key="{{.}}">{{.}}</li>{{end}}</ul></div>`
	const inRow = `<ul>{{range .Rows}}<li data-key="{{.}}"><div id="menu-{{.}}" popover><h2>{{$.Title}}</h2><input name="find">{{.}}</div></li>{{end}}</ul>`
	for name, tt := range map[string]struct{ body, menu string }{
		"a list in it": {list, "menu"},
		"in a row":     {inRow, "menu-a"},
	} {
		for _, old := range []bool{false, true} {
			if old {
				name += ", without moveBefore"
			}
			t.Run(name, func(t *testing.T) {
				ctx, _ := startTab(t, func() string { return "the server runs in the test" })
				script := ""
				if old {
					script = `<script>delete Element.prototype.moveBefore</script>`
				}
				rec := inspect.NewRecorder(inspect.Info{}, nil)
				page := `<!DOCTYPE html><html><head><title>Menu</title>` + script + `</head><body>` + tt.body + `<script src="/client.js"></script></body></html>`
				url := serveApp(t, bundle, page, menuCtrl{}, &menuState{Rows: []string{"a", "b", "c"}, Title: "first"}, lt.WithInspect(rec))
				if err := chromedp.Run(ctx, chromedp.Navigate(url), chromedp.WaitReady("body")); err != nil {
					t.Fatal(err)
				}
				waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
				eval[bool](t, ctx, `(()=>{menu=document.getElementById("`+tt.menu+`");menu.showPopover();menu.querySelector("input").focus();return true})()`)
				if err := chromedp.Run(ctx, chromedp.SendKeys(`#`+tt.menu+` input`, "typed")); err != nil {
					t.Fatal(err)
				}
				for _, step := range []struct{ action, title string }{{"add", "added"}, {"turn", "turned"}} {
					eval[bool](t, ctx, `(()=>{liveTemplateClient.send({action:"`+step.action+`"});return true})()`)
					waitFor(t, ctx, "the title "+step.title, `menu.querySelector("h2").textContent==="`+step.title+`"`)
					const state = `[menu.isConnected,menu.matches(":popover-open"),menu.querySelector("input").value,document.activeElement===menu.querySelector("input")].join()`
					if got := eval[string](t, ctx, state); got != "true,true,typed,true" {
						t.Errorf("after %s the popover is in the page, is open, has the text and the focus: %s", step.action, got)
					}
				}
				const keys = `[...document.querySelectorAll("li")].map(e=>e.dataset.key).join()`
				if got := eval[string](t, ctx, keys); got != "c,b,a,new" {
					t.Errorf("the rows are %s", got)
				}
				for _, r := range recordsOf(t, rec, 3) {
					if v := verdict(r); v == inspect.VerdictWrong {
						t.Errorf("the page is wrong: %+v", r.Verdict)
					}
				}
			})
		}
	}
}
