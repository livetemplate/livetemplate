package livetemplate

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/livetemplate/livetemplate/inspect"
)

// recordOf updates page with state, and returns the record.
func recordOf(t *testing.T, rec *inspect.Recorder, page *Page, state any) inspect.Record {
	t.Helper()
	if err := page.Update(io.Discard, state); err != nil {
		t.Fatal(err)
	}
	records := rec.Records()
	return records[len(records)-1]
}

func slotLines(r inspect.Record) (lines []string) {
	for _, s := range *r.Slots.Value {
		line := s.ID + " " + s.Place + " " + s.Source
		if len(s.Calls) > 0 {
			line += " < " + strings.Join(s.Calls, " < ")
		}
		lines = append(lines, line)
	}
	return lines
}

// TestPlaces: each slot of a page of several files has the file and the line of
// its action, and the calls that brought it there.
func TestPlaces(t *testing.T) {
	type row struct {
		ID, Text string
		Open     bool
	}
	type state struct {
		Rows   []row
		Title  string
		Owner  row
		Avatar struct {
			ID, SizeClass string
			ShowBadge     bool
			Styles        struct{ Root, Avatar, Badge string }
		}
	}
	page := `{{define "page"}}
<!-- a comment
  with {{.Nothing}}
  and three lines more
-->
<h1 title="{{.Title}}">{{.Title}}</h1>
<ul>
{{range .Rows}}
  <li data-key="{{.ID}}">{{if .Open}}
    {{.Text}}
  {{else}}<!--
    two lines -->
    closed {{.ID}}
  {{end}}</li>
{{end}}
</ul>
{{template "card" .Owner}}
{{template "foot" .}}
{{template "lvt:skeleton:avatar:v1" .Avatar}}
{{end}}`
	files := fstest.MapFS{
		"page.tmpl":       {Data: []byte(page)},
		"parts/card.tmpl": {Data: []byte("{{define \"card\"}}\n<b>{{.Text}}</b>{{end}}")},
		"parts/foot.tmpl": {Data: []byte("{{define \"foot\"}}\n\n<i>{{.Title}}</i>{{template \"card\" .Owner}}{{end}}")},
	}
	const avatar = "testdata/templates/components/skeleton/avatar.tmpl.txt"
	component := &TemplateSet{Namespace: "skeleton", Pattern: avatar, FS: corpusFiles}
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	tmpl := Must(New("page", WithInspect(rec), WithComponentTemplates(component), WithParseFS(files, "page.tmpl", "parts/*.tmpl")))
	r := recordOf(t, rec, tmpl.NewPage(), state{Title: "t", Owner: row{"o", "owner", true}, Rows: []row{{"1", "a", true}, {"2", "b", false}}})
	want := []string{
		"0 page.tmpl:6 {{.Title}}",
		"1 page.tmpl:6 {{.Title}}",
		"2 page.tmpl:8 {{range .Rows}}",
		"2[].0 page.tmpl:9 {{.ID}}",
		"2[].1 page.tmpl:9 {{if .Open}}",
		"2[].1.0 page.tmpl:10 {{.Text}}",
		"2[].1.0 page.tmpl:13 {{.ID}}",
		`3 page.tmpl:17 {{template "card" .Owner}}`,
		"3.0 parts/card.tmpl:2 {{.Text}} < page.tmpl:17",
		"4 parts/foot.tmpl:3 {{.Title}} < page.tmpl:18",
		`5 parts/foot.tmpl:3 {{template "card" .Owner}} < page.tmpl:18`,
		"5.0 parts/card.tmpl:2 {{.Text}} < page.tmpl:18 < parts/foot.tmpl:3",
		`6 page.tmpl:19 {{template "lvt:skeleton:avatar:v1" .Avatar}}`,
		"6.0 " + avatar + ":2 {{.Styles.Root}} < page.tmpl:19",
		"6.1 " + avatar + ":2 {{.ID}} < page.tmpl:19",
		"6.2 " + avatar + ":3 {{.SizeClass}} < page.tmpl:19",
		"6.3 " + avatar + ":3 {{.Styles.Avatar}} < page.tmpl:19",
		"6.4 " + avatar + ":4 {{if .ShowBadge}} < page.tmpl:19",
	}
	if got := slotLines(r); !slices.Equal(got, want) {
		t.Errorf("the slots are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// The tool shows the file as the developer wrote it.
	var info inspect.Template
	getJSON(t, rec, "/templates/page", &info)
	names := []string{}
	for _, f := range info.Files {
		names = append(names, f.Name)
		if f.Name == "page.tmpl" && f.Text != page {
			t.Errorf("page.tmpl is\n%s", f.Text)
		}
	}
	for _, s := range *r.Slots.Value {
		if file, _, _ := strings.Cut(s.Place, ":"); !slices.Contains(names, file) {
			t.Errorf("%s is in none of the files %v", s.Place, names)
		}
	}
}

// TestSlotsOfLists has the lists that take the place of the slot around them.
func TestSlotsOfLists(t *testing.T) {
	type state struct {
		Show bool
		L    [][]string
	}
	some, none := [][]string{{"a"}, {}}, [][]string(nil)
	for _, c := range []struct {
		page  string
		state state
		want  string
	}{
		{`{{range .L}}<p>{{len .}}</p>{{end}}`, state{L: some}, "0 {{range .L}}|0[].0 {{len .}}"},
		{`{{range .L}}<p>{{len .}}</p>{{end}}`, state{L: none}, "0 {{range .L}}"},
		{`{{range .L}}<p>{{len .}}</p>{{else}}{{.Show}}{{end}}`, state{L: none}, "0 {{range .L}}|0.0 {{.Show}}"},
		{`{{range .L}}{{range .}}<p>{{.}}</p>{{end}}{{end}}`, state{L: some}, "0 {{range .L}}|0[].0 {{range .}}|0[].0[].0 {{.}}"},
		{`<b>{{if .Show}}{{range .L}}<p>{{len .}}</p>{{end}}{{end}}</b>`, state{Show: true, L: some}, "0 {{range .L}}|0[].0 {{len .}}"},
		{`<b>{{if .Show}}{{range .L}}<p>{{len .}}</p>{{end}}{{end}}</b>`, state{Show: true, L: none}, "0 {{range .L}}"},
		{`<b>{{if .Show}}{{range .L}}<p>{{len .}}</p>{{end}}{{end}}</b>`, state{L: some}, "0 {{if .Show}}"},
		{`<b>{{if .Show}}{{range .L}}<p>{{len .}}</p>{{else}}{{.Show}}{{end}}{{end}}</b>`, state{Show: true, L: none}, "0 {{if .Show}}|0.0 {{range .L}}|0.0.0 {{.Show}}"},
		{`<b>{{if .Show}}{{range .L}}{{range .}}<p>{{.}}</p>{{end}}{{end}}{{end}}</b>`, state{Show: true, L: some}, "0 {{range .L}}|0[].0 {{range .}}|0[].0[].0 {{.}}"},
		{`<b>{{range .L}}<p>{{len .}}{{if not .}}</p>{{continue}}{{end}}{{index . 0}}</p>{{end}}</b>`, state{L: some}, "0 {{range .L}}|0[].0 {{len .}}|0[].1 {{if not .}}|0[].2 after {{if not .}}|0[].2.0 {{index . 0}}"},
	} {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		r := recordOf(t, rec, Must(New("page", WithInspect(rec), WithParseText(c.page))).NewPage(), c.state)
		var got []string
		for _, s := range *r.Slots.Value {
			got = append(got, s.ID+" "+s.Source)
		}
		if strings.Join(got, "|") != c.want {
			t.Errorf("%s with %+v\ngot  %s\nwant %s\ntree %s", c.page, c.state, strings.Join(got, "|"), c.want, data[inspect.BuildData](t, r, "build").Tree)
		}
		if !r.Stages["build"].Check.Value.OK {
			t.Errorf("%s: the check is %+v", c.page, r.Stages["build"].Check.Value)
		}
	}
}

func getJSON(t *testing.T, h http.Handler, path string, v any) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s gives %d: %s", path, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatal(err)
	}
}

// TestCheckFindsAPlantedBug: the tree and Compile share the static HTML, so a
// wrong space there is in the next tree, and html/template still writes the page
// without it.
func TestCheckFindsAPlantedBug(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	page := Must(New("page", WithInspect(rec), WithParseText(`<h1>{{.Title}}</h1><ul>{{range .Rows}}<li>{{.}} </li>{{end}}</ul>`))).NewPage()
	update := func() inspect.Check {
		t.Helper()
		r := recordOf(t, rec, page, map[string]any{"Title": "secret", "Rows": []string{"a", "b"}})
		return *r.Stages["build"].Check.Value
	}
	if c := update(); !c.OK || c.Got != nil || c.Want != nil {
		t.Errorf("the check of a correct tree is %+v", c)
	}
	list := page.copy.Dynamics[1].(*treeNode)
	if list.Statics[1] != " </li>" {
		t.Fatalf("the static HTML of a row is %q", list.Statics)
	}
	list.Statics[1] = "</li>"
	c := update()
	if c.OK || c.At != "1[].0" || string(c.Got) != jsonOf(t, "</li>") || string(c.Want) != jsonOf(t, " </li><li>b </li></ul>") {
		t.Errorf("the check of a tree without a space is OK %v at %s: %s, want %s", c.OK, c.At, c.Got, c.Want)
	}

	var text strings.Builder
	records := rec.Records()
	if err := inspect.WriteText(&text, inspect.Stages(), records[1], false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "THE NEW TREE IS WRONG at page:1 {{.}} in <li>.") || strings.Contains(text.String(), "secret") {
		t.Errorf("the log has\n%s", text.String())
	}
}

// TestCompileRules has one page for each rule of Compile.
func TestCompileRules(t *testing.T) {
	const doc = "<!DOCTYPE html><html><body>%s</body></html>"
	reached := map[string]inspect.Location{}
	for _, c := range []struct {
		rules string // in the order b, f, a
		files []string
		opts  []Option
	}{
		{"f0 a1", []string{"<p>{{.A}}</p>"}, nil},
		{"f0 a2", []string{fmt.Sprintf(doc, "<p>{{.A}}</p>")}, nil},
		{"f0 a0", []string{"<p>{{.A}}</p>"}, []Option{WithStaticPage()}},
		{"b2@0.tmpl:2 b3@0.tmpl:3 b3@0.tmpl:4 f1@0.tmpl:1 a1", []string{"<p>\n{{template \"x\" .A}}\n{{template \"x\" .}}\n{{template \"x\" $}}</p>", `{{define "x"}}<b>x</b>{{end}}`}, nil},
		{"b1@0.tmpl:1 b1@1.tmpl:1 f1@0.tmpl:1 a1", []string{`<p>{{template "x" .}}</p>`, `{{define "x"}}<b>x</b>{{with .A}}{{template "x" .}}{{end}}{{end}}`}, nil},
		{"f2@0.tmpl:1 a1", []string{`{{define "x"}}<b>{{.A}}</b>{{end}}`}, nil},
	} {
		files, names := fstest.MapFS{}, []string{}
		for i, text := range c.files {
			names = append(names, fmt.Sprintf("%d.tmpl", i))
			files[names[i]] = &fstest.MapFile{Data: []byte(text)}
		}
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		if _, err := New("a/b", append(c.opts, WithInspect(rec), WithParseFS(files, names...))...); err != nil {
			t.Fatal(err)
		}
		var info inspect.Template
		getJSON(t, rec, "/templates/a/b", &info)
		var got []string
		for _, list := range []string{"b", "f", "a"} {
			for _, d := range info.Rules[list] {
				if !d.Applied || d.Because == "" || d.Code.Line == 0 {
					t.Errorf("%v: a decision is %+v", c.files, d)
				}
				reached[d.Rule] = inspect.Location{File: d.Code.File, Func: d.Code.Func}
				if d.At != "Page" && d.Rule != "f0" {
					d.Rule += "@" + d.At
				}
				got = append(got, d.Rule)
			}
		}
		if strings.Join(got, " ") != c.rules {
			t.Errorf("%v has the rules %v, want %s", c.files, got, c.rules)
		}
	}
	for _, l := range inspect.Compile().Lists {
		for _, r := range l.Rules {
			if reached[r.ID] != r.Code {
				t.Errorf("rule %s is in %+v, and inspect/stages.json has %+v", r.ID, reached[r.ID], r.Code)
			}
			delete(reached, r.ID)
		}
	}
	if len(reached) > 0 {
		t.Errorf("inspect/stages.json does not have the rules %v", reached)
	}
}

type countingState struct {
	Title string `json:"-"`
	Bad   func() string
	Panic panicJSON
	calls *[]string
}

func (s countingState) Total() int     { *s.calls = append(*s.calls, "Total"); return 3 }
func (s countingState) Hidden() string { *s.calls = append(*s.calls, "Hidden"); return "h" }
func (s countingState) MarshalJSON() ([]byte, error) {
	*s.calls = append(*s.calls, "MarshalJSON")
	return []byte("1"), nil
}

type panicJSON struct{}

func (panicJSON) MarshalJSON() ([]byte, error) { panic("no JSON") }

// TestRecordCallsNoMethod: a record runs no method of the state, and has what the
// methods of the template gave.
func TestRecordCallsNoMethod(t *testing.T) {
	const page = `<p>{{.Title}} {{.Total}} {{.Total}}{{if not .Title}}{{.Hidden}}{{end}}{{if .Bad}}{{end}}{{if .Panic}}{{end}}</p>`
	run := func(opts ...Option) []string {
		t.Helper()
		var calls []string
		p := Must(New("page", append(opts, WithParseText(page))...)).NewPage()
		for range 2 {
			if err := p.Update(io.Discard, countingState{Title: "t", Bad: func() string { return "" }, calls: &calls}); err != nil {
				t.Fatal(err)
			}
		}
		return calls
	}
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	off, on := run(), run(WithInspect(rec))
	if want := []string{"Total", "Total"}; !slices.Equal(off, want) || !slices.Equal(on, want) {
		t.Errorf("without a record the methods are %v, and with one %v, want %v", off, on, want)
	}
	r := rec.Records()[0]
	got := jsonOf(t, data[inspect.NamesData](t, r, "data").Names)
	if want := `{"Bad":"a value of the type func() string","Panic":"a value of the type livetemplate.panicJSON","Title":"t","Total":3}`; got != want {
		t.Errorf("the names are\n%s\nwant\n%s", got, want)
	}
}

// TestDataRules has one state for each rule of list d.
func TestDataRules(t *testing.T) {
	type state struct{ A string }
	for _, c := range []struct {
		state   any
		rule    string
		because string
		names   string
	}{
		{nil, "d1", "There is no state.", `{}`},
		{(*state)(nil), "d1", "State is an empty pointer.", `{"A":""}`},
		{state{"a"}, "d2", "State is a struct.", `{"A":"a"}`},
		{&state{"a"}, "d3", "State is a pointer.", `{"A":"a"}`},
		{state{strings.Repeat("a", 70000)}, "d2", "State is a struct.", `{"A":"a value of 70002 bytes"}`},
		{map[string]any{"A": 1, "B": 2}, "d3", "State is a map.", `{"A":1}`},
	} {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		r := recordOf(t, rec, Must(New("page", WithInspect(rec), WithParseText(`<p>{{.A}}</p>`))).NewPage(), c.state)
		d := decisions(r, "data", "d")
		if len(d) != 1 || d[0].Rule != c.rule || d[0].Because != c.because {
			t.Errorf("%#v has %+v, want %s: %s", c.state, d, c.rule, c.because)
		}
		if got := jsonOf(t, data[inspect.NamesData](t, r, "data").Names); got != c.names {
			t.Errorf("%#v has the names %s, want %s", c.state, got, c.names)
		}
	}
}

// TestFileNames: a record has no folder of the machine.
func TestFileNames(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	if err := os.Mkdir(in, 0o755); err != nil {
		t.Fatal(err)
	}
	page, part := filepath.Join(dir, "page.tmpl"), filepath.Join(in, "part.tmpl")
	for file, text := range map[string]string{page: `<p>{{template "part" .}}</p>`, part: `{{define "part"}}{{.A}}{{end}}`} {
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	r := recordOf(t, rec, Must(New("page", WithInspect(rec), WithParseFiles(page, part))).NewPage(), map[string]any{"A": 1})
	if got := strings.Join(slotLines(r), "|"); got != "0 in/part.tmpl:1 {{.A}} < page.tmpl:1" {
		t.Errorf("the slots are %s", got)
	}
}
