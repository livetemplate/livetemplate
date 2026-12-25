package inspect

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
)

type idState struct {
	Rows  []string
	Field string
}

type idCtrl struct{}

func (idCtrl) Top(s idState, _ *lt.Context) (idState, error) {
	s.Rows = append([]string{"top"}, s.Rows...)
	return s, nil
}

func (idCtrl) Fill(s idState, _ *lt.Context) (idState, error) {
	s.Rows = []string{"a", "b"}
	return s, nil
}

func (idCtrl) Rename(s idState, _ *lt.Context) (idState, error) {
	s.Field = "second"
	return s, nil
}

// TestRowIDsInChrome: the id of a row is its key, so a row keeps the text that the
// user types and the focus when another row comes before it. The id of an element
// outside a list is no key, so such an element stays when its id changes.
func TestRowIDsInChrome(t *testing.T) {
	bundle := clientBundle(t)
	ctx, _ := startTab(t, func() string { return "the server runs in the test" })
	run := func(t *testing.T, actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	send := func(action string) chromedp.Action {
		return chromedp.Evaluate(`liveTemplateClient.send({action:"`+action+`"})`, nil)
	}
	open := func(t *testing.T, body string, state *idState) *inspect.Recorder {
		t.Helper()
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		page := `<!DOCTYPE html><html><head><title>IDs</title></head><body>` + body + `<script src="/client.js"></script></body></html>`
		run(t, chromedp.Navigate(serveApp(t, bundle, page, idCtrl{}, state, lt.WithInspect(rec))), chromedp.WaitReady("body"))
		waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
		return rec
	}
	// typeIn puts the focus and a text into a field, and marks its element.
	typeIn := func(t *testing.T, field string) {
		t.Helper()
		run(t, chromedp.SendKeys(field, "typed"), chromedp.Evaluate(`document.querySelector("`+field+`").mine=true`, nil))
	}
	stays := func(t *testing.T, field string) {
		t.Helper()
		const state = `(e=>[e?.value,e?.mine===true,document.activeElement===e].join())(document.querySelector("FIELD"))`
		if got := eval[string](t, ctx, strings.Replace(state, "FIELD", field, 1)); got != "typed,true,true" {
			t.Errorf("the field %s has the text, the element and the focus %q, want typed,true,true", field, got)
		}
	}

	const row = `<li id="{{.}}"><input name="note"></li>`
	for name, tt := range map[string]struct {
		body string
		rows []string
	}{
		"alone in an element": {`<ul>{{range .Rows}}` + row + `{{end}}</ul>`, []string{"a", "b"}},
		"beside a heading":    {`<ul><li>first</li>{{range .Rows}}` + row + `{{end}}<li>last</li></ul>`, []string{"a", "b"}},
		"in the body":         {`{{range .Rows}}<p id="{{.}}"><input name="note"></p>{{end}}`, []string{"a", "b"}},
		"empty at first":      {`<h1>List</h1><ul>{{range .Rows}}` + row + `{{end}}</ul>`, nil},
		"in an if":            {`<ul>{{range .Rows}}{{if .}}` + row + `{{end}}{{end}}</ul>`, []string{"a", "b"}},
		"a list in the row":   {`<ul>{{range .Rows}}<li id="{{.}}"><input name="note">{{range $.Rows}}<i>{{.}}</i>{{end}}</li>{{end}}</ul>`, []string{"a", "b"}},
		"with data-key":       {`<ul>{{range .Rows}}<li id="{{len .}}" data-key="{{.}}"><p id="{{.}}"><input name="note"></p></li>{{end}}</ul>`, []string{"a", "b"}},
	} {
		t.Run(name, func(t *testing.T) {
			rec := open(t, tt.body, &idState{Rows: tt.rows})
			if tt.rows == nil {
				run(t, send("fill"))
			}
			waitFor(t, ctx, "row a", `!!document.getElementById("a")`)
			typeIn(t, "#a input")
			run(t, send("top"))
			waitFor(t, ctx, "the new row", `!!document.getElementById("top")`)
			stays(t, "#a input")
			for _, r := range recordsOf(t, rec, len(rec.Records())) {
				if v := verdict(r); v == inspect.VerdictWrong {
					t.Errorf("the page is wrong: %+v", r.Verdict)
				}
			}
		})
	}

	t.Run("an id outside a list changes", func(t *testing.T) {
		open(t, `<p><input id="{{.Field}}" name="note"></p><ul>{{range .Rows}}`+row+`{{end}}</ul>`, &idState{Field: "first", Rows: []string{"a"}})
		typeIn(t, "p input")
		run(t, send("rename"), send("top"))
		waitFor(t, ctx, "the new row", `!!document.getElementById("top")`)
		stays(t, "p input")

		// The field takes the new id when it has no focus.
		run(t, chromedp.Blur("p input"), send("top"))
		waitFor(t, ctx, "the new id", `document.querySelector("p input").id==="second"`)
		run(t, chromedp.Focus("p input"))
		stays(t, "p input")
	})
}
