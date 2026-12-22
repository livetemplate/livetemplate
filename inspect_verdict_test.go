package livetemplate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
		{name: "a changed row after a missing row", correct: list, after: `<ul><li data-key="2">b</li><li data-key="3">x</li></ul>`, want: `missing ul > li[data-key="1"], text ul > li[data-key="3"]`},
		{name: "a lost attribute", correct: `<p>1</p><p class="a">2</p>`, after: `<p>1</p><p>2</p>`, want: `attribute p:nth-of-type(2)[class]`},
		{name: "another attribute and text", correct: `<p id="x" class="a">1</p>`, after: `<p id="x" class="b">2</p>`, want: `attribute p[id="x"][class], text p[id="x"]`},
		{name: "another element", correct: `<b>a</b>`, after: `<i>a</i>`, want: "missing b, extra i"},
		{name: "a key that comes twice", correct: `<i id="a">1</i><i id="a">2</i>`, after: `<i id="a">1</i><i id="a">3</i>`, want: `text i[id="a"]`},

		{name: "the field with the focus", correct: `<form><input name="a"><input name="b" class="x"></form>`, after: `<form><input name="a"><input name="b"></form>`, kept: []inspect.Kept{{Path: "form/input[2]", Because: "focus"}}},
		{name: "another field", correct: `<form><input name="a" class="x"><input name="b"></form>`, after: `<form><input name="a"><input name="b"></form>`, kept: []inspect.Kept{{Path: "form/input[2]", Because: "focus"}}, want: "attribute form > input:nth-of-type(1)[class]"},
		{name: "a class of the page", correct: `<div class="menu"></div>`, after: `<div class="menu open"></div>`, kept: []inspect.Kept{{Path: "div", Attr: "class", Because: "page"}}},
		{name: "only this attribute", correct: `<div class="menu" title="a"></div>`, after: `<div class="menu open"></div>`, kept: []inspect.Kept{{Path: "div", Attr: "class", Because: "page"}}, want: "attribute div[title]"},
		{name: "a redacted text", correct: `<span data-lvt-redact="k">placeholder</span><b>x</b>`, after: `<span data-lvt-redact="k"></span><b>y</b>`, want: "text b"},
		{name: "a redacted field that lost its class", correct: `<input data-lvt-redact class="a">`, after: `<input data-lvt-redact>`, want: "attribute input[class]"},
		{name: "lvt-ignore", correct: `<div lvt-ignore><p>a</p></div>`, after: `<div lvt-ignore class="x"><canvas></canvas></div>`},
		{name: "lvt-ignore-attrs", correct: `<div lvt-ignore-attrs title="a">1</div>`, after: `<div lvt-ignore-attrs title="b" class="x">2</div>`, want: "attribute div[title], text div"},
		{name: "marks of the client", correct: `<p data-lvt-force-update lvt-fx:highlight="flash">a</p><dialog>b</dialog>`, after: `<p lvt-fx:highlight="flash" style="color:red" data-lvt-iv-done="1">a</p><dialog open="">b</dialog>`},
		{name: "a dialog that must be open", correct: `<dialog open>b</dialog>`, after: `<dialog>b</dialog>`, want: "attribute dialog[open]"},
		{name: "a style without lvt-fx", correct: `<p>a</p>`, after: `<p style="color:red">a</p>`, want: "attribute p[style]"},
	} {
		var got []string
		for _, d := range samePage(c.correct, c.after, c.kept) {
			got = append(got, d.Kind+" "+d.Path)
		}
		if strings.Join(got, ", ") != c.want {
			t.Errorf("%s: %q, want %q", c.name, strings.Join(got, ", "), c.want)
		}
	}
	if d := samePage(`<p class="a">x</p>`, `<p>y</p>`, nil); d[0].Got != "" || d[0].Want != `class="a"` || d[1].Got != "y" || d[1].Want != "x" {
		t.Errorf("the values of the differences are %+v", d)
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
			if d := samePage(s.HTML, s.HTML, nil); d != nil {
				t.Errorf("%s, step %d is not equal to itself: %+v", f.Name, i+1, d)
			}
			if i > 0 && strings.TrimSpace(s.HTML) != strings.TrimSpace(f.Steps[i-1].HTML) && samePage(s.HTML, f.Steps[i-1].HTML, nil) == nil {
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
