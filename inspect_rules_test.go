package livetemplate

import (
	"fmt"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/inspect"
)

// TestListRules has one page for each rule of lists n and k, and the lists that
// take the place of the slot around them.
func TestListRules(t *testing.T) {
	type row struct {
		ID, Text string
		Sub      []row
	}
	type state struct {
		Show bool
		A, B []row
	}
	a := []row{{"a", "1", nil}, {"b", "2", nil}}
	for _, c := range []struct {
		page  string
		state state
		want  string
	}{
		{`<ul>{{range .A}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}</ul>`, state{A: a}, "0 n2|0 k2"},
		{`<ul>{{range .A}}<li data-key="r-{{.ID}}">{{.Text}}</li>{{end}}</ul>`, state{A: a}, "0 n2|0 k1"},
		{`<ul>{{range .A}}<li data-key="{{if .ID}}{{.ID}}{{end}}">{{.Text}}</li>{{end}}</ul>`, state{A: a}, "0 n2|0 k1"},
		{`<ul>{{range .A}}{{if .ID}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}{{end}}</ul>`, state{A: a}, "0 n2|0 k3"},
		{`<ul>{{range .A}}<li>{{.Text}}</li>{{end}}</ul>`, state{A: a}, "0 n2|0 k4"},
		{`<ul>{{range .A}}<li data-key="{{range .Sub}}{{.ID}}{{end}}">{{.Text}}</li>{{end}}</ul>`, state{A: []row{{"a", "1", a}}}, `0 n2|0["7d2b6f2226e9"].0 n2|0 k4|0["7d2b6f2226e9"].0 k4`},
		{`<ul>{{range .A}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}</ul>`, state{}, "0 n1"},
		{`<ul>{{range .A}}<li data-key="{{.ID}}">{{range .Sub}}<b data-key="{{.ID}}">{{.Text}}</b>{{end}}</li>{{end}}</ul>`, state{A: []row{{"x", "1", a}, {"y&", "1", nil}}},
			`0 n2|0["x"].1 n2|0["y&amp;"].1 n1|0 k2|0["x"].1 k2`},
		// The lists that take the place of the slot around them.
		{`{{range .A}}<li data-key="{{.ID}}">{{.Text}}</li>{{else}}{{range .B}}<b>{{.Text}}</b>{{end}}{{end}}`, state{B: a}, "0 n2|0 n1|0 k4"},
		{`<ul>{{range .A}}<li data-key="{{.ID}}">{{.Text}}</li>{{else}}{{range .B}}<b>{{.Text}}</b>{{end}}{{end}}</ul>`, state{B: a}, "0 n2|0 n1|0 k4"},
		{`<ul>{{range .A}}<li data-key="{{.ID}}">{{.Text}}</li>{{else}}{{range .B}}<b>{{.Text}}</b>{{end}}{{end}}</ul>`, state{}, "0 n1|0 n1"},
		{`<b>{{if .Show}}{{range .A}}<p>{{.ID}}</p>{{else}}none{{end}}{{end}}</b>`, state{Show: true}, "0.0 n1"},
		{`<b>{{if .Show}}{{range .A}}<p>{{.ID}}</p>{{else}}none{{end}}{{end}}</b>`, state{Show: true, A: a}, "0 n2|0 k4"},
	} {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		r := recordOf(t, rec, Must(New("page", WithInspect(rec), WithParseText(c.page))).NewPage(), c.state)
		var got []string
		for _, list := range []string{"n", "k"} {
			for _, d := range decisions(r, "build", list) {
				got = append(got, d.At+" "+d.Rule)
			}
		}
		if g := strings.Join(got, "|"); g != c.want {
			t.Errorf("%s with %+v\ngot  %s\nwant %s", c.page, c.state, g, c.want)
		}
	}
}

// TestListRulesLeftOut: a table can have thousands of lists in its rows. The record has
// 2,000 decisions, and its note says how many it leaves out.
func TestListRulesLeftOut(t *testing.T) {
	rows := make([][]string, 1200)
	for i := range rows {
		rows[i] = []string{fmt.Sprint(i)}
	}
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	r := recordOf(t, rec, Must(New("page", WithInspect(rec), WithParseText(`{{range .}}<p>{{range .}}<b>{{.}}</b>{{end}}</p>{{end}}`))).NewPage(), rows)
	n, k := decisions(r, "build", "n"), decisions(r, "build", "k")
	if len(n)+len(k) != 2000 || n[0].Because != "The list has 1200 rows." || k[0].Because != "Core finds no key for each row, or two rows have the same key." {
		t.Errorf("%d and %d decisions, the first ones are %+v and %+v", len(n), len(k), n[0], k[0])
	}
	if want := "The app sends its updates itself, so no browser answers. The record leaves out 402 decisions about lists."; r.Note != want {
		t.Errorf("the note is %q, want %q", r.Note, want)
	}
}

// TestExtraRules has one update for each rule that sends old values again.
func TestExtraRules(t *testing.T) {
	type row struct {
		ID, Text string
		On       bool
		Sub      []row
	}
	type state struct {
		On bool
		T  string
		A  []row
	}
	rows := func(ids ...string) (out []row) {
		for _, id := range ids {
			out = append(out, row{ID: id, Text: "text of " + id})
		}
		return out
	}
	const list = `<ul>{{range .A}}<li data-key="{{.ID}}">{{.Text}}{{if .On}}<b>{{.Text}}</b>{{else}}<i>{{.Text}}</i>{{end}}</li>{{end}}</ul>`
	const deep = `<ul>{{range .A}}<li data-key="{{.ID}}">{{.Text}}{{range .Sub}}<b data-key="{{.ID}}">{{.Text}}</b>{{end}}</li>{{end}}</ul>`
	on := rows("a", "b")
	on[1].On = true
	sub := func(ids ...string) []row {
		r := rows("a", "b")
		r[0].Sub = rows(ids...)
		r[1].Sub = rows("z")
		return r
	}
	for _, c := range []struct {
		name, page string
		from, to   state
		want       string
	}{
		{"a part with other HTML", `<p>{{if .On}}<b>{{.T}}</b>{{else}}<i>{{.T}}</i>{{end}}</p>`, state{false, "same", nil}, state{true, "same", nil}, "c5"},
		{"a hash", list, state{A: rows("a", "b")}, state{A: on}, "j1"},
		{"a repeated key", list, state{A: rows("a", "b")}, state{A: rows("a", "b", "b")}, "x5"},
		{"four places", list, state{A: rows("a", "b", "c", "d")}, state{A: rows("1", "a", "2", "b", "3", "c", "4", "d")}, "x6"},
		{"a list in a row", deep, state{A: sub("a", "b", "c", "d")}, state{A: sub("1", "a", "2", "b", "3", "c", "4", "d")}, "x8"},
		{"another list", `<ul>{{if .On}}{{range .A}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}{{else}}{{range .A}}<b data-key="{{.ID}}">{{.Text}}</b>{{end}}{{end}}</ul>`, state{A: rows("a")}, state{On: true, A: rows("a")}, "x2"},
		{"only new values", list, state{A: rows("a")}, state{A: rows("a", "b")}, ""},
		{"a hash in a list in a row", `<ul>{{range .A}}<li data-key="{{.ID}}"><ol>{{range .Sub}}<li data-key="{{.ID}}">{{if .On}}<b>{{.Text}}</b>{{else}}<i>{{.Text}}</i>{{end}}</li>{{end}}</ol></li>{{end}}</ul>`,
			state{A: []row{{ID: "r", Sub: rows("a")}}}, state{A: []row{{ID: "r", Sub: []row{{ID: "a", Text: "text of a", On: true}}}}}, "c5"},
		{"two rules, and the list has more bytes", `<p>{{if .On}}<b>{{.T}}</b>{{else}}<i>{{.T}}</i>{{end}}</p>` + list, state{false, "s", rows("a", "b", "c", "d")}, state{true, "s", rows("1", "a", "2", "b", "3", "c", "4", "d")}, "x6"},
		{"two rules, and the part has more bytes", `<p>{{if .On}}<b>{{.T}}</b>{{else}}<i>{{.T}}</i>{{end}}</p>` + list, state{false, strings.Repeat("s", 500), rows("a", "b", "c", "d")}, state{true, strings.Repeat("s", 500), rows("1", "a", "2", "b", "3", "c", "4", "d")}, "c5"},
		{"a byte that is not UTF-8", `<p>{{.T}}</p>`, state{T: "caf\xe9"}, state{T: "caf\xe8"}, "c8"},
	} {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		page := Must(New("page", WithInspect(rec), WithParseText(c.page))).NewPage()
		recordOf(t, rec, page, c.from)
		r := recordOf(t, rec, page, c.to)
		got := ""
		if r.Extra.Value != nil {
			got = r.Extra.Value.Rule
		}
		if got != c.want || !r.Stages["diff"].Check.Value.OK || !r.Stages["encode"].Check.Value.OK {
			t.Errorf("%s: the reason is %+v, want %s. %d bytes did not change. Checks %+v %+v", c.name, r.Extra.Value, c.want, *r.Unchanged.Value, r.Stages["diff"].Check.Value, r.Stages["encode"].Check.Value)
		}
		reasons := map[string]string{
			"c5": "Diff sends this part of the page with all its values. ", "c8": "The two texts differ only in bytes that are not UTF-8, and a message cannot have them. ",
			"j1": "Another part of the template shows in the row, and Diff sends this part with all its values. ",
			"x2": "Diff sends the full list. ", "x5": "Diff sends the full list. ", "x6": "Diff sends the full list. ", "x8": "Diff sends the full list. ",
		}
		if e := r.Extra.Value; e != nil && (!strings.HasPrefix(e.Because, strings.TrimSpace(reasons[c.want])) || c.want[0] == 'x' && e.Because == strings.TrimSpace(reasons[c.want]) || e.Code.File == "") {
			t.Errorf("%s: the reason is %+v", c.name, e)
		}
	}
}
