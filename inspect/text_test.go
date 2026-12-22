package inspect

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestTextOfAnotherApp has the cases that the example app does not have: a
// list in a list, more slots than the text shows, texts that a user chose, and
// a browser that did not answer.
func TestTextOfAnotherApp(t *testing.T) {
	tree := json.RawMessage(`{"s":["<main><p title=\"","\">","</p><section>","</section></main>"],
		"0":"a","1":"b","2":{"s":["<table><tbody>","</tbody></table>"],
		"0":{"d":[{"_k":"x y","0":"n"}],"m":{"idKey":"_k"},"s":["<tr><td class=\"","\">","</td></tr>"]}}}`)
	data := func(v any) Stage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		raw := json.RawMessage(b)
		return Stage{Data: Part[json.RawMessage]{Source: SourceCore, Value: &raw}}
	}
	diff := data(map[string]any{})
	diff.Rules = map[string]Part[[]Decision]{"c": {Source: SourceCore, Value: &[]Decision{
		{Rule: "c8", At: `2.0["x y"].1`, Applied: true, Because: "The value changed."},
		{Rule: "c3", At: "3", Applied: true},
	}}}
	r := Record{
		ID: 7, Template: "list\n", Note: "The browser did not answer in 5 seconds.", Kept: []Kept{{}},
		Sizes: Part[[]Size]{Value: &[]Size{
			{At: "0", Label: "changes", Bytes: 1}, {At: "1", Label: "changes", Bytes: 1},
			{At: `2.0["x y"].1`, Label: "changes", Bytes: 9}, {At: `2.0["x y"].0`, Label: "changes", Bytes: 8},
			{At: "4", Label: "changes", Bytes: 1},
		}},
		Stages: map[string]Stage{"click": data(ClickData{Action: "sell\x1b[2J"}), "build": data(map[string]any{"Tree": tree}), "diff": diff},
	}
	var b strings.Builder
	if err := WriteText(&b, Stages(), r, false); err != nil {
		t.Fatal(err)
	}
	const want = `update 7 of "list\n": "sell\x1b[2J"
  The page was not compared.
  The browser did not answer in 5 seconds.
  1 place not compared, because the browser keeps them.
  slot 2.0["x y"].1, the text in <td>: 9 bytes
    c8 sent: the new value
       because the value changed
  slot 2.0["x y"].0, the text in class of <td>: 8 bytes
  slot 0, the text in title of <p>: 1 byte
  2 slots more: 2 bytes
  1 slot not sent: equal
`
	if b.String() != want {
		t.Errorf("the text is\n%s\nwant\n%s", b.String(), want)
	}
}

func TestSentences(t *testing.T) {
	for in, want := range map[string][]string{
		"":                               nil,
		"No row is new.":                 {"no row is new"},
		`Row "a. \"b. c" is new. It is.`: {`row "a. \"b. c" is new`, "it is"},
		"It costs 1.5 bytes":             {"it costs 1.5 bytes"},
	} {
		if got := sentences(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q gives %q, want %q", in, got, want)
		}
	}
}

func TestPlaceOf(t *testing.T) {
	for in, want := range map[string]string{
		"":                                 "",
		"text":                             "",
		"<ul>":                             "<ul>",
		"<ul><li>a</li>":                   "<ul>",
		"<div><br><img src=x>":             "<div>",
		"<div></div>":                      "",
		`<li data-key="`:                   "data-key of <li>",
		`<li class="a b `:                  "class of <li>",
		`<li id=`:                          "id of <li>",
		`<li id="a" `:                      "<li>",
		"<div><p>one<p>two</div><section>": "<section>",
		"<svg><path d='M0'/><g><text>":     "<text>",
	} {
		if got := placeOf(in); got != want {
			t.Errorf("%s gives %q, want %q", in, got, want)
		}
	}
	if got := safe(`a"b`); got != `a"b` {
		t.Errorf("safe changes %s", got)
	}
	if got := safe("a\u202eb"); got != `"a\u202eb"` {
		t.Errorf("safe gives %s", got)
	}
}
