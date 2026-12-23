package livetemplate

import (
	"bytes"
	"encoding/json"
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

// Range wrapped in {{if}} — its TreeNode sits under the conditional branch's
// Dynamics rather than at the root. Locks in the recursive transition.
const homoTodoConditionalTemplate = `<ul>{{if gt (len .Todos) 0}}{{range .Todos}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}{{end}}</ul>`

// renderTwice renders twice and returns the second render's JSON.
func renderTwice(t *testing.T, tmpl *Template, s1, s2 interface{}) string {
	t.Helper()
	page := tmpl.NewPage()
	var buf bytes.Buffer
	if err := page.Update(&buf, s1); err != nil {
		t.Fatalf("first render: %v", err)
	}
	buf.Reset()
	if err := page.Update(&buf, s2); err != nil {
		t.Fatalf("second render: %v", err)
	}
	return buf.String()
}

// Integration regression: a homogeneous range wrapped in {{if}} must still
// emit stream-mode ["u"] on the second render, not the legacy "d":[…] shape.
func TestStreamMode_FiresOnConditionalWrappedRange(t *testing.T) {
	tmpl := Must(New("stream-fires-conditional"))
	if _, err := tmpl.Parse(homoTodoConditionalTemplate); err != nil {
		t.Fatalf("parse: %v", err)
	}
	s1 := homoTodoState{Todos: []homoTodo{
		{ID: "1", Text: "first"},
		{ID: "2", Text: "second"},
	}}
	s2 := homoTodoState{Todos: []homoTodo{
		{ID: "1", Text: "FIRST"},
		{ID: "2", Text: "second"},
	}}

	out := renderTwice(t, tmpl, s1, s2)

	if !strings.Contains(out, `["u","1",`) {
		t.Fatalf("expected stream-mode [\"u\", \"1\", ...] op for wrapped range; got: %s", out)
	}
	// `"d":[` would mean the range came back as a full items array — and
	// not as changes of rows.
	if strings.Contains(out, `"d":[`) {
		t.Errorf("conditional-wrapped homogeneous range fell back to legacy full-items shape; got: %s", out)
	}
}

// TestStreamMode_FiresOnSecondRender — after a homogeneous first render, the second render must route through stream mode.
func TestStreamMode_FiresOnSecondRender(t *testing.T) {
	tmpl := Must(New("stream-fires"))
	if _, err := tmpl.Parse(homoTodoTemplate); err != nil {
		t.Fatalf("parse: %v", err)
	}
	s1 := homoTodoState{Todos: []homoTodo{
		{ID: "1", Text: "first"},
		{ID: "2", Text: "second"},
	}}
	s2 := homoTodoState{Todos: []homoTodo{
		{ID: "1", Text: "FIRST"}, // text changed
		{ID: "2", Text: "second"},
	}}

	out := renderTwice(t, tmpl, s1, s2)

	// Stream-mode emits whole-item dynamics; legacy emits partial deltas.
	if !strings.Contains(out, `["u","1",`) {
		t.Fatalf("expected stream-mode [\"u\", \"1\", ...] op, got: %s", out)
	}
	// Regression gate (test plan item 8): a stream-mode no-content-add render
	// must NOT emit ["a", ...], which would take the old list as an empty one.
	if strings.Contains(out, `["a",`) {
		t.Errorf("unexpected [\"a\", ...] op — the old list was taken as empty; output: %s", out)
	}
}

// TestStreamMode_ReconnectResyncEmitsFullTree : a browser that connects
// again has a new page, so it gets the full tree.
func TestStreamMode_ReconnectResyncEmitsFullTree(t *testing.T) {
	tmpl := Must(New("reconnect"))
	if _, err := tmpl.Parse(homoTodoTemplate); err != nil {
		t.Fatalf("parse: %v", err)
	}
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

// TestStreamMode_FullDynamicsMapInvariant (test plan item 9) — every stream-mode
// ["u"] payload must include every dynamic position (with "" for absent / nil),
// not just the changed positions. Proposal §5c.
func TestStreamMode_FullDynamicsMapInvariant(t *testing.T) {
	// Template with multiple dynamic positions per item — Done is intentionally
	// kept as a scalar boolean (no {{if}}) so items stay homogeneous and stream
	// mode actually fires.
	const tmplSrc = `<ul>{{range .Items}}<li data-key="{{.ID}}">{{.Text}} {{.Author}} {{.Tag}}</li>{{end}}</ul>`
	type item struct {
		ID, Text, Author, Tag string
	}
	type state struct {
		Items []item
	}

	tmpl := Must(New("full-dyn-map"))
	if _, err := tmpl.Parse(tmplSrc); err != nil {
		t.Fatalf("parse: %v", err)
	}

	s1 := state{Items: []item{
		{ID: "1", Text: "alpha", Author: "alice", Tag: "x"},
		{ID: "2", Text: "beta", Author: "bob", Tag: "y"},
	}}
	s2 := state{Items: []item{
		{ID: "1", Text: "ALPHA", Author: "alice", Tag: "x"}, // only Text changed
		{ID: "2", Text: "beta", Author: "bob", Tag: "y"},
	}}

	out := renderTwice(t, tmpl, s1, s2)

	// Locate the ["u","1",{...}] op and verify the payload map carries every
	// non-key position (1, 2, 3 — position 0 is the key column, omitted).
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json parse failed: %v\noutput: %s", err, out)
	}
	rangeOps := findRangeOps(parsed)
	if rangeOps == nil {
		t.Fatalf("no range ops found in output: %s", out)
	}
	var updateOp []interface{}
	for _, op := range rangeOps {
		if arr, ok := op.([]interface{}); ok && len(arr) >= 3 && arr[0] == "u" && arr[1] == "1" {
			updateOp = arr
			break
		}
	}
	if updateOp == nil {
		t.Fatalf(`no ["u", "1", ...] op found in: %s`, out)
	}
	payload, ok := updateOp[2].(map[string]interface{})
	if !ok {
		t.Fatalf("update op payload is not a map: %T", updateOp[2])
	}
	// Per §5c: every non-key position present. Item template positions: 0=ID
	// (key, omitted), 1=Text, 2=Author, 3=Tag. Payload must have 1, 2, 3 — not
	// just position 1 (the changed one).
	for _, pos := range []string{"1", "2", "3"} {
		if _, present := payload[pos]; !present {
			t.Errorf("payload missing position %q (full-dynamics-map invariant); payload: %v", pos, payload)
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

	tmpl := Must(New("new-item-other-shape"))
	if _, err := tmpl.Parse(tmplSrc); err != nil {
		t.Fatalf("parse: %v", err)
	}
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

// findRangeOps walks the parsed wire tree looking for a position whose value
// is an op-array (each element is itself a []interface{} op tuple). Skips
// reserved wire keys ("s" statics, "f" fingerprint, "m" metadata) — Go map
// iteration is randomized, so the candidate must be shape-validated.
func findRangeOps(node map[string]interface{}) []interface{} {
	for k, v := range node {
		if k == "s" || k == "f" || k == "m" {
			continue
		}
		if arr, ok := v.([]interface{}); ok && len(arr) > 0 {
			if _, isOpTuple := arr[0].([]interface{}); isOpTuple {
				return arr
			}
		}
		if nested, ok := v.(map[string]interface{}); ok {
			if found := findRangeOps(nested); found != nil {
				return found
			}
		}
	}
	return nil
}
