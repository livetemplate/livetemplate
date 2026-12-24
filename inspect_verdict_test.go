package livetemplate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/inspect"
)

func TestSamePage(t *testing.T) {
	const list = `<ul><li data-key="1">a</li><li data-key="2">b</li><li data-key="3">c</li></ul>`
	for _, c := range []struct {
		name, correct, after string
		kept                 []inspect.Kept
		want                 string // the kind and path of each difference
	}{
		{name: "the same", correct: list, after: list},
		{name: "the sequence of attributes", correct: `<a href="x" id="y">z</a>`, after: `<a id="y" href="x">z</a>`},
		{name: "a double attribute", correct: `<p class="a" class="b">x</p>`, after: `<p class="a">x</p>`},
		{name: "a comment", correct: `<p>a<!-- x -->b</p>`, after: `<p>ab</p>`},
		{name: "line breaks", correct: "<p>a\r\nb\rc</p>", after: "<p>a\nb\nc</p>"},
		{name: "text entities", correct: `<p title="&quot;">&nbsp;&copy;</p>`, after: "<p title='\"'>\u00a0©</p>"},
		{name: "the first line of pre", correct: "<pre>\n\nx</pre>", after: "<pre>\nx</pre>"},
		{name: "the first line of textarea", correct: "<textarea>\n\nx</textarea>", after: "<textarea>\nx</textarea>"},
		{name: "text in a table", correct: `<table>x<tr><td>1</td></tr></table>`, after: `x<table><tbody><tr><td>1</td></tr></tbody></table>`},
		{name: "space around the page", correct: "\n <p>a</p> \n", after: "<p>a</p>"},

		{name: "another text", correct: `<p>a</p>`, after: `<p>b</p>`, want: "text p"},
		{name: "a text more", correct: `<p><b>a</b></p>`, after: `<p><b>a</b>x</p>`, want: "text p"},
		{name: "a text at the top", correct: `a`, after: `b`, want: "text the page"},
		{name: "a moved row", correct: `<ul><li data-key="3">c</li><li data-key="1">a</li></ul>`, after: `<ul><li data-key="1">a</li><li data-key="3">c</li></ul>`, want: `place ul > li[data-key="1"]`},
		{name: "only one row moved", correct: list, after: `<ul><li data-key="3">c</li><li data-key="1">a</li><li data-key="2">b</li></ul>`, want: `place ul > li[data-key="3"]`},
		{name: "a missing and an old row", correct: list, after: strings.Replace(list, `"2"`, `"4"`, 1), want: `missing ul > li[data-key="2"], extra ul > li[data-key="4"]`},
		{name: "a text in another place", correct: `<p>Total: <b>3</b><i>x</i></p>`, after: `<p><b>3</b><i>x</i>Total: </p>`, want: "place p"},
		{name: "more than three differences", correct: `<p>1</p><p>2</p><p>3</p><p>4</p>`, after: `<p>a</p><p>b</p><p>c</p><p>d</p>`, want: "text p:nth-of-type(1), text p:nth-of-type(2), text p:nth-of-type(3)"},
		{name: "a changed row after a missing row", correct: list, after: `<ul><li data-key="2">b</li><li data-key="3">x</li></ul>`, want: `missing ul > li[data-key="1"], text ul > li[data-key="3"]`},
		{name: "a lost attribute", correct: `<p>1</p><p class="a">2</p>`, after: `<p>1</p><p>2</p>`, want: `attribute p:nth-of-type(2)[class]`},
		{name: "another attribute and text", correct: `<p id="x" class="a">1</p>`, after: `<p id="x" class="b">2</p>`, want: `attribute p[class], text p`},
		{name: "another element", correct: `<b>a</b>`, after: `<i>a</i>`, want: "missing b, extra i"},
		{name: "a key that comes twice", correct: `<i id="a">1</i><i id="a">2</i>`, after: `<i id="a">1</i><i id="a">3</i>`, want: `text i:nth-of-type(2)`},

		{name: "the field with the focus", correct: `<form><input name="a"><input name="b" class="x"></form>`, after: `<form><input name="a"><input name="b"></form>`, kept: []inspect.Kept{{Path: "form/input[2]", Because: "focus"}}},
		{name: "another field", correct: `<form><input name="a" class="x"><input name="b"></form>`, after: `<form><input name="a"><input name="b"></form>`, kept: []inspect.Kept{{Path: "form/input[2]", Because: "focus"}}, want: "attribute form > input:nth-of-type(1)[class]"},
		{name: "a field with the focus and a new id", correct: `<input id="f-2">`, after: `<input id="f-1">`, kept: []inspect.Kept{{Path: "input", Because: "focus"}}},
		{name: "lvt-ignore with a new id", correct: `<div lvt-ignore id="b">1</div><div id="c">2</div>`, after: `<div lvt-ignore id="a"></div><div id="c">2</div>`},
		{name: "a guarded row that did not move", correct: `<ul><li id="b">b</li><li id="a">a</li></ul>`, after: `<ul><li id="a">a</li><li id="b">b</li></ul>`, kept: []inspect.Kept{{Path: "ul/li[1]", Because: "guard"}, {Path: "ul/li[2]", Because: "guard"}}},
		{name: "details that the user opened", correct: `<details><summary>s</summary>x</details>`, after: `<details open=""><summary>s</summary>x</details>`},
		{name: "a dialog that the user closed", correct: `<dialog open>b</dialog>`, after: `<dialog>b</dialog>`},
		{name: "bytes that are no text", correct: "<p title=\"caf\xe2\x82\">caf\xe2\x82</p>", after: "<p title=\"caf\ufffd\ufffd\">caf\ufffd\ufffd</p>"},
		{name: "noscript", correct: `<noscript><p title="it&#39;s">a &mdash; b</p></noscript>`, after: `<noscript><p title="it's">a — b</p></noscript>`},
		{name: "a class of the page", correct: `<div class="menu"></div>`, after: `<div class="menu open"></div>`, kept: []inspect.Kept{{Path: "div", Attr: "class", Because: "page"}}},
		{name: "only this attribute", correct: `<div class="menu" title="a"></div>`, after: `<div class="menu open"></div>`, kept: []inspect.Kept{{Path: "div", Attr: "class", Because: "page"}}, want: "attribute div[title]"},
		{name: "a redacted text", correct: `<span data-lvt-redact="k">placeholder</span><b>x</b>`, after: `<span data-lvt-redact="k"></span><b>y</b>`, want: "text b"},
		{name: "a redacted field that lost its class", correct: `<input data-lvt-redact class="a">`, after: `<input data-lvt-redact>`, want: "attribute input[class]"},
		{name: "lvt-ignore", correct: `<div lvt-ignore><p>a</p></div>`, after: `<div lvt-ignore class="x"><canvas></canvas></div>`},
		{name: "lvt-ignore-attrs", correct: `<div lvt-ignore-attrs title="a">1</div>`, after: `<div lvt-ignore-attrs title="b" class="x">2</div>`, want: "attribute div[title], text div"},
		{name: "marks of the client", correct: `<p data-lvt-force-update>a</p><dialog>b</dialog>`, after: `<p data-lvt-iv-done="1">a</p><dialog open="">b</dialog>`},
		{name: "a style", correct: `<p>a</p>`, after: `<p style="color:red">a</p>`, want: "attribute p[style]"},
	} {
		var got []string
		found, err := samePage(c.correct, c.after, c.kept)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		for _, d := range found {
			got = append(got, d.Kind+" "+d.Path)
		}
		if strings.Join(got, ", ") != c.want {
			t.Errorf("%s: %q, want %q", c.name, strings.Join(got, ", "), c.want)
		}
	}
	if d := differences(t, `<p class="a">x</p>`, `<p>y</p>`); d[0].Got != "" || d[0].Want != `class="a"` || d[1].Got != "y" || d[1].Want != "x" {
		t.Errorf("the values of the differences are %+v", d)
	}
}

func differences(t *testing.T, correct, after string) []inspect.Difference {
	t.Helper()
	d, err := samePage(correct, after, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestSamePageRefuses: a user of the app can send any page.
func TestSamePageRefuses(t *testing.T) {
	const many = 100_000
	var attributes strings.Builder
	for i := range many {
		fmt.Fprintf(&attributes, "<html a%d>", i)
	}
	for name, after := range map[string]string{
		"html tags":     attributes.String(),
		"body tags":     strings.Repeat("<body>", many),
		"end tags":      "<p>" + strings.Repeat("a</z>", many),
		"too many tags": strings.Repeat("<p>a</p>", 300_000),
		"too deep":      strings.Repeat("<div>", 520) + "wrong",
	} {
		start := time.Now()
		if d, err := samePage("<p>right</p>", after, nil); err == nil {
			t.Errorf("%s: no error, and %d differences", name, len(d))
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%s: %s", name, took)
		}
	}
	if _, err := samePage(strings.Repeat("<div>", 520), "<div></div>", nil); err == nil {
		t.Error("a correct page that is too deep gives no error")
	}
	if d := differences(t, "", `<p data-key="`+strings.Repeat("k", 5000)+`">`+strings.Repeat("a", 5000)); len(d[0].Path) > 400 || len(d[0].Got) > 400 {
		t.Errorf("a path has %d bytes, and a value %d", len(d[0].Path), len(d[0].Got))
	}
}

// TestSamePageSaved finds each change in each page of testdata/wire, and no
// difference between a page and itself.
func TestSamePageSaved(t *testing.T) {
	pages := 0
	files, err := filepath.Glob(filepath.Join(wireDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		var f wireFile
		if b, err := os.ReadFile(path); err != nil || json.Unmarshal(b, &f) != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for i, s := range f.Steps {
			pages++
			if d := differences(t, s.HTML, s.HTML); d != nil {
				t.Errorf("%s, step %d is not equal to itself: %+v", f.Name, i+1, d)
			}
			if i > 0 && strings.TrimSpace(s.HTML) != strings.TrimSpace(f.Steps[i-1].HTML) && differences(t, s.HTML, f.Steps[i-1].HTML) == nil {
				t.Errorf("%s, step %d changed the page, and no difference is found:\n%s\n%s", f.Name, i+1, f.Steps[i-1].HTML, s.HTML)
			}
		}
	}
	if pages < 60 {
		t.Errorf("only %d pages", pages)
	}
}

func TestLongestRise(t *testing.T) {
	for _, c := range []struct {
		in   []int
		want []bool
	}{
		{nil, []bool{}},
		{[]int{0, 1, 2}, []bool{true, true, true}},
		{[]int{1, 0}, []bool{true, false}},
		{[]int{1, 2, 0}, []bool{true, true, false}},
		{[]int{2, 0, 1}, []bool{false, true, true}},
		{[]int{0, 3, 1, 2, 4}, []bool{true, false, true, true, true}},
	} {
		if got := longestRise(c.in); !slices.Equal(got, c.want) {
			t.Error(fmt.Sprint(c.in, " gives ", got, ", want ", c.want))
		}
	}
}

// TestVerdictReadsTheText has a tree that lost one value. The browser then shows
// a wrong page. The correct page must come from the text that html/template
// wrote, because a page from the tree has the same fault.
func TestVerdictReadsTheText(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	for _, c := range []struct{ value, verdict string }{{"b", inspect.VerdictCorrect}, {"", inspect.VerdictWrong}} {
		tmpl := Must(New("page", WithInspect(rec), WithParseText(`<p>{{.A}}</p><i>{{.B}}</i>`)))
		page, tr := tmpl.NewPage(), newTrace(tmpl, "", "x")
		out, err := page.build(tmpl.data(map[string]string{"A": "a", "B": "b"}, nil, nil, false), tr)
		if err != nil {
			t.Fatal(err)
		}
		out.Tree.Dynamics[1] = c.value
		shown, err := treeHTML(slices.Concat([]byte(`{"tree":`), treeJSON(out.Tree), []byte("}")))
		if err != nil {
			t.Fatal(err)
		}
		page.retain(out, page.diff(out, tr), tr)
		found, err := samePage(*tr.r.Correct.Value, shown, nil)
		if err != nil {
			t.Fatal(err)
		}
		if wrong := len(found) > 0; wrong != (c.verdict == inspect.VerdictWrong) {
			t.Errorf("with the value %q the page is not %s: %+v", c.value, c.verdict, found)
		}
	}
}
