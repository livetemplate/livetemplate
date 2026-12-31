package inspect

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	lt "github.com/livetemplate/livetemplate"
)

type sharedState struct {
	Rows []int
	Note string
}

type sharedCtrl struct{ clickCtrl }

func (c *sharedCtrl) Mount(s sharedState, _ *lt.Context) (sharedState, error) { return s, nil }

func (c *sharedCtrl) did(name string, s sharedState, ctx *lt.Context) (sharedState, error) {
	c.note(name, ctx)
	return s, nil
}

func (c *sharedCtrl) Submit(s sharedState, ctx *lt.Context) (sharedState, error) {
	return c.did("submit", s, ctx)
}
func (c *sharedCtrl) Preview(s sharedState, ctx *lt.Context) (sharedState, error) {
	return c.did("preview", s, ctx)
}
func (c *sharedCtrl) Choose(s sharedState, ctx *lt.Context) (sharedState, error) {
	return c.did("choose", s, ctx)
}
func (c *sharedCtrl) Open(s sharedState, ctx *lt.Context) (sharedState, error) {
	return c.did("open", s, ctx)
}

func (c *sharedCtrl) Check(s sharedState, ctx *lt.Context) (sharedState, error) {
	if err := ctx.ValidateForm(); err != nil {
		var all lt.MultiError
		if errors.As(err, &all) {
			c.note("refused", ctx)
		}
		return s, err
	}
	return c.did("check", s, ctx)
}

func (c *sharedCtrl) Fill(s sharedState, _ *lt.Context) (sharedState, error) {
	s.Rows = []int{1, 2, 3, 4, 5, 6}
	return s, nil
}

func (c *sharedCtrl) Turn(s sharedState, _ *lt.Context) (sharedState, error) {
	s.Rows = slices.Clone(s.Rows)
	slices.Reverse(s.Rows)
	s.Note += "turned "
	return s, nil
}

// TestSharedNamesInChrome: fields that share a name, and a picture as the button of a form.
func TestSharedNamesInChrome(t *testing.T) {
	const page = `<!DOCTYPE html><html><head><title>N</title></head><body>
<form><input id="text" name="text"><button lvt-on:click="preview">Preview</button><input type="image" alt="Save"></form>
<form name="choose"><select multiple name="after"><option selected>a</option><option selected>b</option></select><input type="hidden" name="after" value="">
<input type="hidden" name="none" value="nothing"><select multiple name="none"><option>a</option></select>
<select multiple name="empty"><option>a</option></select><input type="hidden" name="empty" value=""><button id="choose">Choose</button></form>
<form name="check" novalidate><input type="checkbox" name="kind" value="a" checked><input name="kind" minlength="3" required value="other"><button id="check">Check</button></form>
<script src="/client.js"></script></body></html>`
	bundle := clientBundle(t)
	for name, opts := range map[string][]lt.Option{"WebSocket": nil, "HTTP": {lt.WithWebSocketDisabled()}} {
		t.Run(name, func(t *testing.T) {
			ctx, _ := startTab(t, func() string { return "the server runs in the test" })
			ctrl := &sharedCtrl{}
			if err := chromedp.Run(ctx, chromedp.Navigate(serveApp(t, bundle, page, ctrl, &sharedState{}, opts...))); err != nil {
				t.Fatal(err)
			}
			waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
			for _, tc := range []struct {
				name string
				do   chromedp.Action
				want string
			}{
				{"Enter", chromedp.SendKeys("#text", "abc"+kb.Enter), `submit{"text":"abc"}`},
				{"the selects", chromedp.Click("#choose"), `choose{"after":["a","b"],"empty":[],"none":["nothing"]}`},
				{"a tick beside a text with a rule", chromedp.Click("#check"), `check{"kind":"a"}`},
			} {
				if err := chromedp.Run(ctx, tc.do); err != nil {
					t.Fatal(err)
				}
				time.Sleep(400 * time.Millisecond)
				if got := ctrl.take(); !slices.Equal(got, []string{tc.want}) {
					t.Errorf("%s: the server got %q, want %q", tc.name, got, tc.want)
				}
			}
		})
	}
}

// TestSortDuringAClick: the server sorts the list while the button of the mouse is down on a
// row. The click goes to this row, and the list gets its new order after it.
func TestSortDuringAClick(t *testing.T) {
	const row = `{{range .Rows}}<div data-key="{{.}}" class="row" style="height:30px"><button name="open" value="{{.}}">{{.}}</button></div>{{end}}`
	const head, end = `<!DOCTYPE html><html><head><title>S</title></head><body>`, `<script src="/client.js"></script></body></html>`
	bundle := clientBundle(t)
	for name, list := range map[string]string{
		"in an element":    `<section>` + row + `</section><i>{{.Note}}</i>`,
		"in the body":      row + `<i>{{.Note}}</i>`,
		"beside a heading": `<h1>Rows</h1>` + row + `<p>end</p><i>{{.Note}}</i>`,
		"with a scrollbar": `<section id="box" style="height:90px;overflow:auto">` + row + `</section><i>{{.Note}}</i>`,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, _ := startTab(t, func() string { return "the server runs in the test" })
			ctrl := &sharedCtrl{}
			run := func(actions ...chromedp.Action) {
				t.Helper()
				if err := chromedp.Run(ctx, actions...); err != nil {
					t.Fatal(err)
				}
			}
			order := func() string {
				t.Helper()
				return eval[string](t, ctx, `[...document.querySelectorAll(".row")].map(el=>el.textContent).join("")`)
			}
			run(chromedp.Navigate(serveApp(t, bundle, head+list+end, ctrl, &sharedState{})))
			waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
			run(chromedp.Evaluate(`liveTemplateClient.send({action:"fill",data:{}})`, nil))
			waitFor(t, ctx, "the rows", `document.querySelectorAll(".row").length===6`)
			run(chromedp.Evaluate(`{const box=document.getElementById("box"); if(box) box.scrollTop=20}`, nil))
			time.Sleep(100 * time.Millisecond)
			at := eval[[]float64](t, ctx, `(()=>{const r=document.querySelector('[data-key="2"] button').getBoundingClientRect();return [r.x+r.width/2,r.y+r.height/2]})()`)
			run(chromedp.MouseEvent(input.MousePressed, at[0], at[1], chromedp.ButtonLeft, chromedp.ClickCount(1)))
			run(chromedp.Evaluate(`liveTemplateClient.send({action:"turn",data:{}})`, nil))
			waitFor(t, ctx, "the update", `document.querySelector("i").textContent==="turned "`)
			if got := order(); got != "123456" {
				t.Errorf("the rows are %s while the button is down", got)
			}
			run(chromedp.MouseEvent(input.MouseReleased, at[0], at[1], chromedp.ButtonLeft, chromedp.ClickCount(1)))
			time.Sleep(300 * time.Millisecond)
			if got := ctrl.take(); !slices.Equal(got, []string{`open{"value":"2"}`}) {
				t.Errorf("the server got %q", got)
			}
			if got := order(); got != "654321" {
				t.Errorf("the rows are %s at the end", got)
			}
		})
	}
}
