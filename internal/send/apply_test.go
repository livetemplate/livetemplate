package send

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
)

func value(t *testing.T, text string) (v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return v
}

// TestSameFindsEachDifference has two values that are not equal for each comparison.
func TestSameFindsEachDifference(t *testing.T) {
	list := func(meta, html, rows string) string {
		return fmt.Sprintf(`{"0":{"d":[%s],"s":[%s],"m":{"idKey":%q}}}`, rows, html, meta)
	}
	for _, c := range []struct{ name, got, want, at, kind string }{
		{"a text", `{"0":"a"}`, `{"0":"b"}`, "0", "value"},
		{"a text in a part", `{"1":{"s":["<b>","</b>"],"0":"a"}}`, `{"1":{"s":["<b>","</b>"],"0":"b"}}`, "1.0", "value"},
		{"static HTML", `{"s":["<b>","</b>"]}`, `{"s":["<b>","</i>"]}`, "Page", "html"},
		{"no static HTML", `{"0":{"0":"a"}}`, `{"0":{"s":["",""],"0":"a"}}`, "0", "html"},
		{"a slot too few", `{"0":"a"}`, `{"0":"a","1":"b"}`, "1", "form"},
		{"a slot too many", `{"0":"a","12":"b"}`, `{"0":"a"}`, "12", "form"},
		{"a slot with null", `{"0":"a","1":null}`, `{"0":"a"}`, "1", "form"},
		{"a slot with null in an update of a row", `{"0":[["u","a",{"1":"x","2":null}]]}`, `{"0":[["u","a",{"1":"x"}]]}`, `0["a"].2`, "form"},
		{"a text and a part", `{"0":"a"}`, `{"0":{"s":["a"]}}`, "0", "form"},
		{"a list and a part", `{"0":{"d":[]}}`, `{"0":{"s":["a"]}}`, "0", "form"},
		{"an empty list", list("0", ``, ``), list("0", `"<li>"`, `{"0":"a"}`), "0", "html"},
		{"a list that must be empty", list("0", `"<li>"`, `{"0":"a"}`), list("0", ``, ``), "0", "html"},
		{"the HTML of the rows", list("0", `"<li>","</li>"`, `{"0":"a"}`), list("0", `"<li>","</p>"`, `{"0":"a"}`), "0", "html"},
		{"the slot of the key", list("0", `"<li>"`, `{"0":"a","1":"a"}`), list("1", `"<li>"`, `{"0":"a","1":"a"}`), "0", "key"},
		{"the order of the rows", list("0", `"<li>"`, `{"0":"a"},{"0":"b"}`), list("0", `"<li>"`, `{"0":"b"},{"0":"a"}`), "0", "rows"},
		{"a value of a row", list("0", `"<li>"`, `{"0":"a","1":"x"}`), list("0", `"<li>"`, `{"0":"a","1":"y"}`), `0["a"].1`, "value"},
		{"the key of a part", `{"0":{"_k":"a","s":["x"]}}`, `{"0":{"_k":"b","s":["x"]}}`, "0", "key"},
		{"no key of a part", `{"0":{"s":["x"]}}`, `{"0":{"_k":"b","s":["x"]}}`, "0", "key"},
		{"operations and a text", `{"0":[["r","a"]]}`, `{"0":"a"}`, "0", "form"},
		{"an operation too few", `{"0":[["r","a"]]}`, `{"0":[["r","a"],["r","b"]]}`, "0", "form"},
		{"another operation", `{"0":[["r","a"]]}`, `{"0":[["u","a"]]}`, "0", "form"},
		{"another row", `{"0":[["r","a"]]}`, `{"0":[["r","b"]]}`, "0", "form"},
		{"another order", `{"0":[["o",["a","b"]]]}`, `{"0":[["o",["b","a"]]]}`, "0", "rows"},
		{"a value of an update", `{"0":[["u","a",{"1":"x"}]]}`, `{"0":[["u","a",{"1":"y"}]]}`, `0["a"].1`, "value"},
		{"a value of a row after a row", `{"0":[["i","a",{"0":"b","1":"x"}]]}`, `{"0":[["i","a",{"0":"b","1":"y"}]]}`, "0", "value"},
		{"a value of a last row", `{"0":[["a",[{"0":"b","1":"x"}]]]}`, `{"0":[["a",[{"0":"b","1":"y"}]]]}`, "0", "value"},
		{"a row too few", `{"0":[["a",[{"0":"b"}]]]}`, `{"0":[["a",[{"0":"b"},{"0":"c"}]]]}`, "0", "form"},
		{"the HTML of the first rows", `{"0":[["a",[{"0":"b"}],["<b>"],{"idKey":"0"}]]}`, `{"0":[["a",[{"0":"b"}],["<i>"],{"idKey":"0"}]]}`, "0", "html"},
		{"the slot of the key of the first rows", `{"0":[["a",[{"0":"b"}],["<b>"],{"idKey":"0"}]]}`, `{"0":[["a",[{"0":"b"}],["<b>"],{"idKey":"1"}]]}`, "0", "key"},
	} {
		if d := Same(value(t, c.got), value(t, c.want)); d == nil || d.At != c.at || d.Kind != c.kind {
			t.Errorf("%s: %+v, want %s at %s", c.name, d, c.kind, c.at)
		}
		for _, v := range []string{c.got, c.want} {
			if d := Same(value(t, v), value(t, v)); d != nil {
				t.Errorf("%s is not equal to itself: %+v", v, d)
			}
		}
	}
	// The rows of the server are nodes, and they have a faster comparison first.
	node := func(html, text string) *build.TreeNode {
		row := &build.TreeNode{Dynamics: []any{"a", &build.TreeNode{Statics: []string{html, "</b>"}, Dynamics: []any{text}}}}
		return &build.TreeNode{Range: &build.RangeData{Items: []any{row}, Statics: []string{"<li>"}}, Metadata: &build.TreeMetadata{IDKey: "0"}}
	}
	for kind, got := range map[string]*build.TreeNode{"html": node("<i>", "x"), "value": node("<b>", "y"), "": node("<b>", "x")} {
		d := Same(got, node("<b>", "x"))
		if (d == nil) != (kind == "") || d != nil && d.Kind != kind {
			t.Errorf("two rows with a part give %+v, want %q", d, kind)
		}
	}
	if d := Same(nil, "a"); d == nil || d.At != "Page" {
		t.Errorf("nothing and a text: %+v", d)
	}
	if d := Same("a\xff", "a\ufffd"); d != nil {
		t.Errorf("a browser gets these two texts as one: %+v", d)
	}
}

const twoRows = `{"s":["<ul>","</ul>"],"0":{"d":[{"0":"a","1":"x"},{"0":"b","1":{"d":[{"0":"c"},{"0":"d"}],"s":["<b>"],"m":{"idKey":"0"}}}],"s":["<li>"],"m":{"idKey":"0"}},"1":"t"}`

// TestApplyMisfits has one change that a browser cannot do for each error.
func TestApplyMisfits(t *testing.T) {
	for _, c := range []struct{ change, at, op, problem string }{
		{`{"2":"a"}`, "Page", "", "the slot 2"},
		{`{"1":{"0":"a"}}`, "1", "", "changes a part"},
		{`{"0":{"0":"a"}}`, "0", "", "changes a part"},
		{`{"1":[["r","a"]]}`, "1", "", "changes a list"},
		{`{"0":[["r","z"]]}`, "0", "r", `names the row "z"`},
		{`{"0":[["u","z",{"1":"y"}]]}`, "0", "u", `names the row "z"`},
		{`{"0":[["i","z",{"0":"y"}]]}`, "0", "i", `names the row "z"`},
		{`{"0":[["r","a"],["u","a",{"1":"y"}]]}`, "0", "u", `names the row "a"`},
		{`{"0":[["u","a"]]}`, "0", "u", "has no row"},
		{`{"0":[["u","a",{"7":"y"}]]}`, `0["a"]`, "u", "the slot 7"},
		{`{"0":[["u","b",{"1":[["r","z"]]}]]}`, `0["b"].1`, "r", `names the row "z"`},
		{`{"0":[["a","x"]]}`, "0", "a", "has no rows"},
		{`{"0":[["o",["b"]]]}`, "0", "o", "has 1 rows, and the list has 2"},
		{`{"0":[["o",["b","b"]]]}`, "0", "o", `has the row "b"`},
		{`{"0":[["o",["b","z"]]]}`, "0", "o", `has the row "z"`},
		{`{"0":[["q","a"]]}`, "0", "q", "there is no operation"},
		{`{"0":[["r"]]}`, "0", "", "without a value"},
	} {
		old := value(t, twoRows)
		_, err := Apply(old, value(t, c.change))
		var m *Misfit
		if !errors.As(err, &m) || m.At != c.at || m.Op != c.op || !strings.Contains(m.Problem, c.problem) {
			t.Errorf("%s: %+v, want %q at %s", c.change, err, c.problem, c.at)
		}
		if d := Same(old, value(t, twoRows)); d != nil {
			t.Errorf("%s changed the old tree: %+v", c.change, d)
		}
	}
	if _, err := Apply(nil, value(t, `{"0":"a"}`)); err == nil {
		t.Error("a change of a page that the browser does not have gives no error")
	}
	for _, message := range []string{`{`, `{"tree":{"0":{"s":1},"S":[["a"]]}}`, `{"tree":{"0":{"s":-1},"S":[["a"]]}}`, `{"tree":{"0":[["a",[{"0":{"s":0}}]]]}}`} {
		if _, _, err := Decode([]byte(message)); err == nil {
			t.Errorf("%s gives no error", message)
		}
	}
}

// TestApplySequence does many operations on one list, also on a list with two rows of
// one key.
func TestApplySequence(t *testing.T) {
	for _, c := range []struct{ rows, ops, want string }{
		{"abcde", `["r","a"],["r","c"],["u","d",{"1":"new"}],["i","b",{"0":"x"}],["r","e"],["p",[{"0":"y"}]],["a",[{"0":"z"}]]`, "y b x d z"},
		{"abc", `["r","b"],["o",["c","a"]],["i","c",{"0":"b"}],["r","a"]`, "c b"},
		{"aba", `["r","a"],["u","a",{"1":"new"}]`, "b a"},
		{"aba", `["r","a"],["r","a"],["r","b"]`, ""},
	} {
		var rows []string
		for _, k := range c.rows {
			rows = append(rows, fmt.Sprintf(`{"0":%q,"1":"old"}`, string(k)))
		}
		next, err := Apply(value(t, `{"d":[`+strings.Join(rows, ",")+`],"s":["<li>"],"m":{"idKey":"0"}}`), value(t, "["+c.ops+"]"))
		if err != nil {
			t.Errorf("%s: %v", c.ops, err)
			continue
		}
		if got := strings.Join(Rows(next, ""), " "); got != c.want {
			t.Errorf("%s gives %q, want %q", c.ops, got, c.want)
		}
	}
	// The browser has one text for these two keys, so an update of the second row
	// changes the first one.
	next, err := Apply(value(t, `{"d":[{"0":"\ufffd","1":"old"},{"0":"\ufffd","1":"old"}],"s":["<li>"],"m":{"idKey":"0"}}`), []any{[]any{"u", "\xfe", map[string]any{"1": "new"}}})
	if err != nil {
		t.Fatal(err)
	}
	if d := Same(next, value(t, `{"d":[{"0":"\ufffd","1":"new"},{"0":"\ufffd","1":"old"}],"s":["<li>"],"m":{"idKey":"0"}}`)); d != nil {
		t.Errorf("%+v", d)
	}
}

func TestRows(t *testing.T) {
	tree := value(t, twoRows)
	for at, want := range map[string][]string{"0": {"a", "b"}, `0["b"].1`: {"c", "d"}, `0["z"].1`: nil, "1": nil, "9": nil} {
		if got := Rows(tree, at); !slices.Equal(got, want) {
			t.Errorf("%s has the rows %q, want %q", at, got, want)
		}
	}
}
