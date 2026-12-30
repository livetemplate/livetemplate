package inspect

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type longRow struct{ ID, Text string }

type longState struct {
	Intro, Note string
	Rows        []longRow
}

type longCtrl struct{}

func long(letter string) string { return strings.Repeat(letter+" & ", 200) }

func (longCtrl) Fill(s longState, _ *lt.Context) (longState, error) {
	s.Rows = []longRow{{"a", long("a")}, {"b", long("b")}}
	return s, nil
}

func (longCtrl) Top(s longState, _ *lt.Context) (longState, error) {
	s.Rows = append([]longRow{{"top", long("t")}}, s.Rows...)
	return s, nil
}

func (longCtrl) Change(s longState, _ *lt.Context) (longState, error) {
	s.Rows = append([]longRow(nil), s.Rows...)
	s.Rows[1].Text = long("x")
	return s, nil
}

func (longCtrl) Back(s longState, _ *lt.Context) (longState, error) {
	s.Rows = []longRow{s.Rows[2], s.Rows[0]}
	return s, nil
}

func (longCtrl) Intro(s longState, _ *lt.Context) (longState, error) {
	s.Intro = long("j")
	return s, nil
}

func (longCtrl) Note(s longState, _ *lt.Context) (longState, error) {
	s.Note = "second"
	return s, nil
}

func (longCtrl) Clear(s longState, _ *lt.Context) (longState, error) {
	s.Rows = nil
	return s, nil
}

// TestLongTextsInChrome: the server has only a sum of each long text that the browser shows.
// The page still shows each text of the state, in lists at different places.
func TestLongTextsInChrome(t *testing.T) {
	bundle := clientBundle(t)
	ctx, _ := startTab(t, func() string { return "the server runs in the test" })
	const row = `<li class="row" data-key="{{.ID}}">{{.Text}}</li>`
	for name, tt := range map[string]struct {
		body  string
		empty bool
	}{
		"empty at first":    {body: `<ul>{{range .Rows}}` + row + `{{end}}</ul>`, empty: true},
		"in the body":       {body: `{{range .Rows}}<p class="row" data-key="{{.ID}}">{{.Text}}</p>{{end}}`},
		"beside a heading":  {body: `<div><h2>List</h2>{{range .Rows}}<p class="row" data-key="{{.ID}}">{{.Text}}</p>{{end}}</div>`},
		"a list in the row": {body: `<ul>{{range .Rows}}<li class="row" data-key="{{.ID}}">{{.Text}}{{range $.Rows}}<i hidden></i>{{end}}</li>{{else}}<li>none</li>{{end}}</ul>`},
	} {
		t.Run(name, func(t *testing.T) {
			state := longState{Intro: long("i"), Note: "first"}
			if !tt.empty {
				state, _ = longCtrl{}.Fill(state, nil)
			}
			page := `<!DOCTYPE html><html><head><title>Long</title></head><body><p id="intro">{{.Intro}}</p>{{if .Note}}<b id="note">{{.Note}}</b><p id="again">{{.Intro}}</p>{{end}}` + tt.body + `<script src="/client.js"></script></body></html>`
			if err := chromedp.Run(ctx, chromedp.Navigate(serveApp(t, bundle, page, longCtrl{}, &state)), chromedp.WaitReady("body")); err != nil {
				t.Fatal(err)
			}
			waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
			for _, action := range []string{"fill", "note", "top", "change", "note", "intro", "back", "clear", "fill", "note"} {
				do := map[string]func(longState, *lt.Context) (longState, error){"fill": longCtrl{}.Fill, "note": longCtrl{}.Note, "top": longCtrl{}.Top,
					"change": longCtrl{}.Change, "intro": longCtrl{}.Intro, "back": longCtrl{}.Back, "clear": longCtrl{}.Clear}[action]
				state, _ = do(state, nil)
				want := []string{state.Intro, state.Note, state.Intro}
				for _, r := range state.Rows {
					want = append(want, r.Text)
				}
				b, err := json.Marshal(want)
				if err != nil {
					t.Fatal(err)
				}
				if err := chromedp.Run(ctx, chromedp.Evaluate(`liveTemplateClient.send({action:"`+action+`"})`, nil)); err != nil {
					t.Fatal(err)
				}
				waitFor(t, ctx, "the texts after "+action, `JSON.stringify([...document.querySelectorAll("#intro,#note,#again,.row")].map(e=>e.textContent))===JSON.stringify(`+string(b)+`)`)
			}
		})
	}
}
