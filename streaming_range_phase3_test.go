package livetemplate

import (
	"bytes"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
)

// homoTodo is a homogeneous range item (no conditional inside).
type homoTodo struct {
	ID   string
	Text string
}

type homoTodoState struct {
	Todos []homoTodo
}

const homoTodoTemplate = `<ul>{{range .Todos}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}</ul>`

// TestStreamMode_ReconnectResyncEmitsFullTree : a browser that connects
// again has a new page, so it gets the full tree.
func TestStreamMode_ReconnectResyncEmitsFullTree(t *testing.T) {
	tmpl := Must(New("reconnect", WithParseText(homoTodoTemplate)))
	page := tmpl.NewPage()
	state := homoTodoState{Todos: []homoTodo{
		{ID: "1", Text: "first"},
		{ID: "2", Text: "second"},
	}}

	var buf bytes.Buffer
	if err := page.Update(&buf, state); err != nil {
		t.Fatalf("initial render: %v", err)
	}
	if err := page.Update(&bytes.Buffer{}, state); err != nil {
		t.Fatalf("second render: %v", err)
	}

	buf.Reset()
	if err := tmpl.NewPage().Update(&buf, state); err != nil {
		t.Fatalf("post-reconnect render: %v", err)
	}
	resync := buf.String()

	// First render after reconnect MUST include statics — the client lost them.
	if !strings.Contains(resync, `"s":[`) {
		t.Errorf("post-reconnect render missing statics; got: %s", resync)
	}
	// MUST NOT contain stream-mode update ops — those would assume the client
	// has retained item state, but a reconnected client has nothing.
	if strings.Contains(resync, `["u","1",`) || strings.Contains(resync, `["u","2",`) {
		t.Errorf("post-reconnect render should NOT contain stream-mode update ops; got: %s", resync)
	}
}

// TestStreamMode_OnlyChangedValues: the server keeps no rows, and the ["u"] of a
// row has only the value that changed.
func TestStreamMode_OnlyChangedValues(t *testing.T) {
	const list = `<ul>{{range .Items}}<li data-key="{{.ID}}">{{.Text}} {{.Author}} {{.Tag}}</li>{{end}}</ul>`
	type item struct{ ID, Text, Author, Tag string }
	type state struct{ Items []item }
	for name, c := range map[string][2]string{
		"alone":    {list, `{"tree":{"0":[["u","1",{"1":"ALPHA"}]]}}`},
		"in an if": {`{{if .Items}}` + list + `{{end}}`, `{"tree":{"0":{"0":[["u","1",{"1":"ALPHA"}]]}}}`},
	} {
		page := newLiveTemplate(t, c[0]).NewPage()
		var out bytes.Buffer
		for _, text := range []string{"alpha", "ALPHA"} {
			out.Reset()
			if err := page.Update(&out, state{[]item{{"1", text, "alice", "x"}, {"2", "beta", "bob", "y"}}}); err != nil {
				t.Fatal(err)
			}
		}
		if got := strings.TrimSpace(out.String()); got != c[1] {
			t.Errorf("%s: the message is %s, want %s", name, got, c[1])
		}
		node := page.copy
		for node.Range == nil {
			node = node.Dynamics[0].(*treeNode)
		}
		if !node.Range.IsStreamMode() {
			t.Errorf("%s: the copy has rows", name)
		}
	}
}

// A new item whose nested shape differs from the stream-mode range's (its {{if}}
// is false where the others' is true) is appended with a granular ["a"], not a
// het-fallback full-range replace: it uses the range's own item template, and an
// insert carries whatever nested statics it needs.
func TestStreamMode_NewItemOfAnotherShape_Appends(t *testing.T) {
	const tmplSrc = `<ul>{{range .Items}}<li data-key="{{.ID}}">{{.Text}}{{if .Flagged}}<span>!</span>{{end}}</li>{{end}}</ul>`
	type item struct {
		ID, Text string
		Flagged  bool
	}
	type state struct {
		Items []item
	}

	tmpl := Must(New("new-item-other-shape", WithParseText(tmplSrc)))
	page := tmpl.NewPage()

	// Render 1: one item, all flagged → trivially homogeneous → transitions.
	s1 := state{Items: []item{{ID: "1", Text: "a", Flagged: true}}}
	// Render 2: add an unflagged item → heterogeneous (flagged vs non-flagged
	// items have different child-tree structure → divergent statics fingerprints).
	s2 := state{Items: []item{
		{ID: "1", Text: "a", Flagged: true},
		{ID: "2", Text: "b", Flagged: false},
	}}

	var buf bytes.Buffer
	if err := page.Update(&buf, s1); err != nil {
		t.Fatalf("render 1: %v", err)
	}
	buf.Reset()
	if err := page.Update(&buf, s2); err != nil {
		t.Fatalf("render 2: %v", err)
	}
	out := buf.String()

	// The retained tree holds the full new range (two items), now heterogeneous,
	// so the next render takes the differential path.
	rangeNode := page.copy.Dynamics[0].(*build.TreeNode)
	if rangeNode.Range == nil || len(rangeNode.Range.Items) != 2 {
		t.Fatalf("retained range should have 2 items after the append; got: %#v", rangeNode.Range)
	}
	item2 := rangeNode.Range.Items[1].(*build.TreeNode)
	if got := item2.Dynamics[0]; got != "2" {
		t.Errorf("item[1] key should be %q, got %q", "2", got)
	}
	if got := item2.Dynamics[1]; got != "b" {
		t.Errorf("item[1] text should be %q, got %q", "b", got)
	}
	// Wire output: one granular append for item 2, not the whole range.
	if !strings.Contains(out, `["a",`) || !strings.Contains(out, `"2"`) || strings.Contains(out, `"a","1"`) {
		t.Errorf("want a granular [\"a\"] for item 2 only; got: %s", out)
	}
}
