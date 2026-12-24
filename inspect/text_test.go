package inspect

import (
	"encoding/json"
	"io"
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
		ID: 7, Template: "list\n", Slots: fromClient([]Slot{{ID: "0", Source: "{{.Title}}", Place: Place{"page.tmpl", 3}}}), Note: "The browser did not answer in 5 seconds.", Kept: []Kept{{}},
		Sizes: Part[[]Size]{Value: &[]Size{
			{At: "0", Label: "changes", Bytes: 1}, {At: "1", Label: "changes", Bytes: 1},
			{At: `2.0["x y"].1`, Label: "changes", Bytes: 9}, {At: `2.0["x y"].0`, Label: "changes", Bytes: 8},
			{At: "4", Label: "changes", Bytes: 1},
		}},
		Stages: map[string]Stage{"click": data(ClickData{Action: "sell\x1b[2J"}), "build": data(map[string]any{"Tree": tree}), "diff": diff},
	}
	checkText(t, r, false, `update 7 of "list\n": "sell\x1b[2J"
  The page was not compared.
  The browser did not answer in 5 seconds.
  1 place not compared, because the browser keeps them.
  slot 2.0["x y"].1 in <td>: 9 bytes
    c8 sent: the new value
       because the value changed
  slot 2.0["x y"].0 in class of <td>: 8 bytes
  page.tmpl:3 {{.Title}} in title of <p>: 1 byte
  2 slots more: 2 bytes
  1 slot not sent: equal
`)

	// A rule in a row has the action, the element and the key of the row. Two rows
	// can show different actions in one slot. A long action is cut.
	long := "{{" + strings.Repeat("é", 90) + "}}"
	r.Note, r.Kept, r.Stages["diff"].Rules["l"] = "", nil, Part[[]Decision]{Value: &[]Decision{{Rule: "l2", At: `2.0["x y"].1`, Applied: true}}}
	r.Sizes = Part[[]Size]{Value: &[]Size{{At: "2.0", Label: "changes", Bytes: 9}}}
	r.Slots = fromClient([]Slot{
		{ID: "2.0", Source: "{{range .Rows}}", Place: Place{"page.tmpl", 4}, Calls: []Place{{"app.tmpl", 1}, {"app.tmpl", 2}}},
		{ID: "2.0[].1", Source: "{{.Text}}", Place: Place{"page.tmpl", 5}}, {ID: "2.0[].1", Source: long, Place: Place{"page.tmpl", 6}},
	})
	checkText(t, r, false, `update 7 of "list\n": "sell\x1b[2J"
  The page was not compared.
  page.tmpl:4 {{range .Rows}}, called at app.tmpl:2 in <tbody>: 9 bytes
    c8 sent at page.tmpl:5 {{.Text}} or page.tmpl:6 `+long[:2+2*78]+`… in <td> of row "x y": the new value
       because the value changed
    l2 sent at page.tmpl:5 {{.Text}} or page.tmpl:6 `+long[:2+2*78]+`… in <td> of row "x y": update the row
       because a row has different values
  1 slot not sent: equal
`)

	// A bug can stop the only change of a slot, or stand in a small slot. A
	// list in a row says where it is. A made-up reason starts no new line.
	verdict, big := VerdictWrong, func(at string) Size { return Size{At: at, Label: "changes", Bytes: 9} }
	r = Record{ID: 8, Title: "tidy", Verdict: Part[string]{Value: &verdict},
		Sizes: Part[[]Size]{Value: &[]Size{big("0"), big("1"), big("2"), {At: "3", Label: "changes", Bytes: 1}, {At: "4", Label: "changes", Bytes: 1}, {Label: "title", Bytes: 5}, {Label: "the reply", Bytes: 4}}},
		Stages: map[string]Stage{"diff": {Rules: map[string]Part[[]Decision]{
			"c": {Value: &[]Decision{{Rule: "c4", At: "5", Applied: true}, {Rule: "c4", At: "6", Applied: true}, {Rule: "c3", At: "7", Applied: true}, {Rule: "c8", At: "0", Applied: true, Because: "X\n  The page is correct."}}},
			"l": {Value: &[]Decision{{Rule: "l4", At: "5", Stopped: true, Because: "It was stopped."}, {Rule: "l1", At: `3["b"].1`, Stopped: true, Because: "It was stopped."}}},
		}}},
	}
	checkText(t, r, false, `update 8: tidy
  THE PAGE IS WRONG.
  slot 0: 9 bytes
    c8 sent: the new value
       "because x\n  The page is correct"
  slot 1: 9 bytes
  slot 2: 9 bytes
  slot 3: 1 byte
    l1 NOT sent at slot 3["b"].1: remove the row
       it was stopped
  1 slot more: 1 byte
  slot 5: not sent
    l4 NOT sent: the new order
       it was stopped
  title of the page: 5 bytes
  reply: 4 bytes
  2 slots not sent: equal
`)
	r.Stages["diff"].Rules["l"] = Part[[]Decision]{}
	unknown := "incorrect"
	r.Verdict.Value, r.Sizes = &unknown, Part[[]Size]{}
	checkText(t, r, true, `update 8: tidy
  The page was not compared.
  slot 5: not sent
    c4 applied: use the list rules
       because the old value and the new value are lists
  slot 6: not sent
    c4 applied: use the list rules
       because the old value and the new value are lists
  slot 7: not sent
    c3 applied: send nothing
       because the two values are equal
  slot 0: not sent
    c8 sent: the new value
       "because x\n  The page is correct"
`)

	// A browser can send any path.
	tree = json.RawMessage(`{"s":["<p>","</p>"],"0":{"d":["a"],"s":["<i>","</i>"],"m":{"idKey":"0"}}}`)
	r = Record{Sizes: Part[[]Size]{Value: &[]Size{big("9223372036854775807"), big(`0[""]`), big("x"), big("")}}, Stages: map[string]Stage{"build": data(map[string]any{"Tree": tree})}}
	if err := WriteText(io.Discard, Stages(), r, true); err != nil {
		t.Error(err)
	}
}

func checkText(t *testing.T, r Record, all bool, want string) {
	t.Helper()
	var b strings.Builder
	if err := WriteText(&b, Stages(), r, all); err != nil {
		t.Fatal(err)
	}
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
		"Foo. . Élan.":                   {"foo", "élan"},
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
