package diff

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/parse"
)

type todo struct {
	ID, Text string
	Done     bool
	Tags     []todo
}

type page struct {
	Title string
	On    bool
	List  []todo
	Other []todo
}

// buildTree makes a tree as an app does, so no test has a tree that Build
// cannot make.
func buildTree(t testing.TB, src string, data any) *TreeNode {
	t.Helper()
	program, err := parse.Compile("page", nil, []parse.Source{{Name: "page", Text: src}}, parse.Options{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := program.Update(context.NewData(data, nil), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return out.Tree
}

// changes gives what the client gets when the page goes from one state to the
// next. With hashes, the server copy has only keys and hashes.
func changes(t testing.TB, src string, from, to page, hashes bool) string {
	t.Helper()
	oldTree := buildTree(t, src, from)
	if hashes {
		TransitionToStreamMode(oldTree)
	}
	b, err := json.Marshal(Compare(oldTree, buildTree(t, src, to), nil))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	texts    = `<h1>{{.Title}}</h1>{{if .On}}<b title="{{.Title}}">on</b>{{end}}<p>{{len .List}}</p>`
	branch   = `<div>{{if .On}}<b>{{.Title}}</b>{{else}}<i>{{.Title}}</i>{{end}}</div>`
	rows     = `<ul>{{range .List}}<li data-key="{{.ID}}">{{.Text}}{{if .Done}}<b>!</b>{{end}}</li>{{else}}<li>none</li>{{end}}</ul>`
	rowParts = `<ul>{{range .List}}<li data-key="{{.ID}}">{{if .Done}}<b>{{.Text}}</b>{{else}}<i>{{.Text}}</i>{{end}}</li>{{end}}</ul>`
	nested   = `<ul>{{range .List}}<li data-key="{{.ID}}">{{.Text}}<ol>{{range .Tags}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}</ol></li>{{end}}</ul>`
	twoKey   = `<ul>{{range .List}}<li data-key="{{.ID}}{{.Text}}">{{.Done}}</li>{{end}}</ul>`
	ifKey    = `<ul>{{range .List}}<li data-key="{{if .Done}}{{.ID}}{{end}}">{{.Text}}</li>{{end}}</ul>`
	swap     = `<ul>{{if .On}}{{range .List}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}{{else}}{{range .List}}<li data-key="{{.ID}}"><b>{{.Text}}</b></li>{{end}}{{end}}</ul>`
	same     = `<ul>{{range .List}}<li>x</li>{{else}}<li>x</li>{{end}}</ul>`
	sameIn   = `<ul>{{range .List}}<li data-key="{{.ID}}">{{range .Tags}}<i>x</i>{{else}}<i>x</i>{{end}}</li>{{end}}</ul>`
	parts    = `<ul>{{range .List}}<li data-key="{{.ID}}">{{if .ID}}<p>{{if .ID}}<u>{{.Text}}</u>{{end}}{{if .Done}}<b>!</b>{{end}}</p>{{end}}</li>{{end}}</ul>`
	inIf     = `<div>{{if .On}}<ul>{{range .List}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}</ul>{{end}}</div>`
	inner    = `<ul>{{range .List}}<li data-key="{{.ID}}"><ol>{{range .Tags}}<li data-key="{{.ID}}">{{.Text}}{{if .Done}}<b>!</b>{{end}}</li>{{end}}</ol></li>{{end}}</ul>`
	alone    = `{{range .List}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}`
)

func TestCompare(t *testing.T) {
	a, b, c, d := todo{ID: "a", Text: "A"}, todo{ID: "b", Text: "B"}, todo{ID: "c", Text: "C"}, todo{ID: "d", Text: "D"}
	list := func(l ...todo) page { return page{List: l} }
	edit := func(r todo, text string) todo { r.Text = text; return r }
	done := func(r todo) todo { r.Done = true; return r }
	tags := func(r todo, l ...todo) todo { r.Tags = l; return r }

	for _, c := range []struct {
		name, src string
		from, to  page
		want      string
	}{
		{"nothing", texts, page{Title: "x"}, page{Title: "x"}, `{}`},
		{"a text", texts, page{Title: "x"}, page{Title: "y"}, `{"0":"y"}`},
		{"a text became a part", texts, page{Title: "x"}, page{Title: "x", On: true}, `{"1":{"0":"x","s":["\u003cb title=\"","\"\u003eon\u003c/b\u003e"]}}`},
		{"a part became a text", texts, page{Title: "x", On: true}, page{Title: "x"}, `{"1":""}`},
		{"a value in a part", texts, page{Title: "x", On: true}, page{Title: "y", On: true}, `{"0":"y","1":{"0":"y"}}`},
		{"the other branch", branch, page{Title: "x", On: true}, page{Title: "x"}, `{"0":{"0":"x","s":["\u003ci\u003e","\u003c/i\u003e"]}}`},

		{"the same list", rows, list(a, b), list(a, b), `{}`},
		{"the same list without a key", hashKeys, list(a, b), list(a, b), `{}`},
		{"a row is gone", rows, list(a, b, c), list(a, c), `{"0":[["r","b"]]}`},
		{"two rows are gone", rows, list(c, a, b), list(b), `{"0":[["r","a"],["r","c"]]}`},
		{"a value of a row", rows, list(a, b), list(a, edit(b, "x")), `{"0":[["u","b",{"1":"x"}]]}`},
		{"a part of a row", rows, list(a, b), list(a, done(b)), `{"0":[["u","b",{"2":{"s":["\u003cb\u003e!\u003c/b\u003e"]}}]]}`},
		{"a row at the end", rows, list(a), list(a, b), `{"0":[["a",[{"0":"b","1":"B","2":""}]]]}`},
		{"a row at the start", rows, list(a), list(b, a), `{"0":[["p",[{"0":"b","1":"B","2":""}]]]}`},
		{"two rows at the start", rows, list(a), list(b, c, a), `{"0":[["p",[{"0":"b","1":"B","2":""},{"0":"c","1":"C","2":""}]]]}`},
		{"a row between", rows, list(a, b), list(a, c, b), `{"0":[["i","a",{"0":"c","1":"C","2":""}]]}`},
		{"two rows between", rows, list(a, b), list(a, c, d, b), `{"0":[["i","a",{"0":"c","1":"C","2":""}],["i","c",{"0":"d","1":"D","2":""}]]}`},
		{"rows at the start and between", rows, list(a, b), list(c, a, d, b), `{"0":[["p",[{"0":"c","1":"C","2":""}]],["i","a",{"0":"d","1":"D","2":""}]]}`},
		{"another order", rows, list(a, b, c), list(c, a, b), `{"0":[["o",["c","a","b"]]]}`},
		{"a row is gone, and another order (#622)", rows, list(a, b, c), list(c, a), `{"0":[["r","b"],["o",["c","a"]]]}`},
		{"each kind of change", rows, list(a, b, c), list(c, edit(a, "x"), d), `{"0":[["r","b"],["u","a",{"1":"x"}],["a",[{"0":"d","1":"D","2":""}]],["o",["c","a","d"]]]}`},
		{"the list became its else part", rows, list(a), list(), `{"0":{"s":["\u003cli\u003enone\u003c/li\u003e"]}}`},
		{"the else part became a list", rows, list(), list(a), `{"0":{"d":[{"0":"a","1":"A","2":""}],"m":{"idKey":"0"},"s":["\u003cli data-key=\"","\"\u003e","","\u003c/li\u003e"]}}`},
		{"the first rows of a list without an else part", nested, list(), list(a), `{"0":[["a",[{"0":"a","1":"A","2":{"d":[],"s":[""]}}],["\u003cli data-key=\"","\"\u003e","\u003col\u003e","\u003c/ol\u003e\u003c/li\u003e"],{"idKey":"0"}]]}`},
		{"the last rows of a list without an else part", nested, list(a), list(), `{"0":[["r","a"]]}`},
		{"two rows have one key", rows, list(a, b), list(a, edit(a, "x")), `{"0":{"d":[{"0":"a","1":"A","2":""},{"0":"a","1":"x","2":""}],"m":{"idKey":"0"},"s":["\u003cli data-key=\"","\"\u003e","","\u003c/li\u003e"]}}`},
		{"a key as it is in the HTML", rows, list(todo{ID: `a"&b`}, b), list(b), `{"0":[["r","a\u0026#34;\u0026amp;b"]]}`},
		{"a key with two values", twoKey, list(todo{ID: "1", Text: "23"}), list(todo{ID: "12", Text: "3"}), `{"0":[["u","123",{"0":"12","1":"3"}]]}`},
		{"an empty key", ifKey, list(todo{Done: true, Text: "x"}, done(a)), list(todo{Done: true, Text: "y"}, done(a)), `{"0":[["u","",{"1":"y"}]]}`},
		{"the key is in another slot", ifKey, list(todo{ID: "a"}), list(done(a)), `{"0":{"d":[{"0":{"0":"a","s":["",""]},"1":"A","_k":"a"}],"m":{"idKey":"_k"},"s":["\u003cli data-key=\"","\"\u003e","\u003c/li\u003e"]}}`},
		{"the template of the rows", swap, page{On: true, List: []todo{a}}, page{List: []todo{a}}, `{"0":{"d":[{"0":"a","1":"A"}],"m":{"idKey":"0"},"s":["\u003cli data-key=\"","\"\u003e\u003cb\u003e","\u003c/b\u003e\u003c/li\u003e"]}}`},

		{"a template that is only a list", alone, list(a, b), list(b), `{"0":[["r","a"]]}`},
		{"the last two rows change places", rows, list(a, b, c), list(a, c, b), `{"0":[["o",["a","c","b"]]]}`},
		{"rows between and at the end", rows, list(a, b), list(a, c, b, d), `{"0":[["i","a",{"0":"c","1":"C","2":""}],["i","b",{"0":"d","1":"D","2":""}]]}`},
		{"four rows at the end", rows, list(a), list(a, b, c, d, todo{ID: "e", Text: "E"}), `{"0":[["a",[{"0":"b","1":"B","2":""},{"0":"c","1":"C","2":""},{"0":"d","1":"D","2":""},{"0":"e","1":"E","2":""}]]]}`},
		{"two old rows had one key", rows, list(a, a), list(a), `{"0":{"d":[{"0":"a","1":"A","2":""}],"m":{"idKey":"0"},"s":["\u003cli data-key=\"","\"\u003e","","\u003c/li\u003e"]}}`},
		{"an else part with the HTML of a row", same, list(), list(a, b), `{"0":{"d":[{"_k":"cbf29ce48422"},{"_k":"cbf29ce48422-2"}],"m":{"idKey":"_k"},"s":["\u003cli\u003ex\u003c/li\u003e"]}}`},
		{"the same in a row", sameIn, list(a), list(tags(a, b)), `{"0":[["u","a",{"1":{"d":[{"_k":"cbf29ce48422"}],"m":{"idKey":"_k"},"s":["\u003ci\u003ex\u003c/i\u003e"]}}]]}`},
		{"a part in a part of a row", parts, list(a, b), list(edit(a, "x"), b), `{"0":[["u","a",{"1":{"0":{"0":"x"}}}]]}`},
		{"one of two parts in a part of a row", parts, list(a, b), list(done(a), b), `{"0":[["u","a",{"1":{"1":{"s":["\u003cb\u003e!\u003c/b\u003e"]}}}]]}`},
		{"the same list in a part", inIf, page{On: true, List: []todo{a}}, page{On: true, List: []todo{a}}, `{}`},
		{"the HTML of a part of an inner row", inner, list(tags(a, c)), list(tags(a, done(c))), `{"0":[["u","a",{"1":[["u","c",{"2":{"s":["\u003cb\u003e!\u003c/b\u003e"]}}]]}]]}`},
		{"a list in a row", nested, list(tags(a, c, d), b), list(tags(a, c, edit(d, "x")), b), `{"0":[["u","a",{"2":[["u","d",{"1":"x"}]]}]]}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := changes(t, c.src, c.from, c.to, true); got != c.want {
				t.Errorf("with hashes of the old rows:\n  %s\nwant\n  %s", got, c.want)
			}
			if got := changes(t, c.src, c.from, c.to, false); got != c.want {
				t.Errorf("with the full old rows:\n  %s\nwant\n  %s", got, c.want)
			}
		})
	}
}

// TestCompareManyPlaces adds single rows between old rows. From four places
// on, the full list is sent. Rows that stand together are one place.
func TestCompareManyPlaces(t *testing.T) {
	var old []todo
	for i := range 6 {
		old = append(old, todo{ID: string(rune('a' + i))})
	}
	between := func(places, each int) (l []todo) {
		for i, r := range old {
			l = append(l, r)
			for j := range each {
				if i < places {
					l = append(l, todo{ID: r.ID + string(rune('1'+j))})
				}
			}
		}
		return l
	}
	for _, c := range []struct {
		places, each int
		full         bool
	}{{3, 1, false}, {4, 1, true}, {1, 5, false}, {3, 4, false}, {4, 2, true}} {
		got := changes(t, rows, page{List: old}, page{List: between(c.places, c.each)}, true)
		if full := strings.HasPrefix(got, `{"0":{"d":[`); full != c.full {
			t.Errorf("%d new rows in each of %d places: the full list is sent: %v, want %v", c.each, c.places, full, c.full)
		}
		// The same change in the list of a row: the update of the row has the
		// full inner list, and the other rows stay.
		row := func(l []todo) page { return page{List: []todo{{ID: "x", Tags: l}, {ID: "y"}}} }
		got = changes(t, nested, row(old), row(between(c.places, c.each)), true)
		if full := strings.HasPrefix(got, `{"0":[["u","x",{"2":{"d":[`); full != c.full || !strings.HasPrefix(got, `{"0":[["u","x",{`) {
			t.Errorf("%d new rows in each of %d places of an inner list: the inner list is sent in full: %v, want %v. The message is %s", c.each, c.places, full, c.full, got)
		}
	}
}

// TestShrunkListIsNotEmpty: the server copy of a list has no rows, only keys and
// hashes. It never equals a list without rows, also when both have the
// same HTML.
func TestShrunkListIsNotEmpty(t *testing.T) {
	list := func(rows ...interface{}) *TreeNode {
		n := build.NewTreeNodeWithStatics([]string{"<ul>", "</ul>"})
		n.Range = keyedRange([]string{`<li data-key="`, `">`, "</li>"}, rows...)
		n.Metadata = build.NewTreeMetadata("0")
		return n
	}
	row := func(id, text string) *TreeNode {
		n := build.NewTreeNode()
		n.AddDynamic(id)
		n.AddDynamic(text)
		return n
	}
	old := list(row("1", "one"))
	TransitionToStreamMode(old)
	if !old.Range.IsStreamMode() {
		t.Fatal("the list kept its rows")
	}
	if TreeNodeEqual(old, list()) {
		t.Error("a list with one row equals an empty list")
	}
	page := func(n *TreeNode) *TreeNode { p := build.NewTreeNode(); p.AddDynamic(n); return p }
	if changes := Compare(page(old), page(list()), nil); !changes.HasDynamics() {
		t.Error("the last row goes, and the message has no change")
	}
}
