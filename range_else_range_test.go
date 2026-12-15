package livetemplate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/compat"
	"github.com/livetemplate/livetemplate/internal/fuzz/invariants"
	"github.com/livetemplate/livetemplate/internal/render"
)

// TestRangeElseThatIsARange: a range whose {{else}} branch is itself a
// range must switch branches cleanly. When the outer list empties, the
// page shows the inner list, built with the inner list's own markup, and
// switching back shows the outer list again. The real client applies each
// update (the TypeScript oracle), and its HTML must equal a fresh render.
func TestRangeElseThatIsARange(t *testing.T) {
	const page = `<div>{{range .A}}<p>{{.}}</p><b>give up</b>{{else}}{{range .B}}<i>{{.}}</i><em>take</em>{{end}}{{end}}</div>`
	checkRangeSwitches(t, page, []map[string]any{
		{"A": []any{"ticket"}, "B": []any{"line"}},
		{"A": []any{}, "B": []any{"line"}},
		{"A": []any{"ticket"}, "B": []any{"line"}},
		{"A": []any{}, "B": []any{"line", "other"}},
		{"A": []any{}, "B": []any{}},
		{"A": []any{"ticket"}, "B": []any{}},
		{"A": []any{}, "B": []any{}},
	})
}

// TestRangeElseThatIsARange_InsideAnIf: the switch inside an {{if}}, so the
// range sits in a nested dynamic slot rather than at the top level.
func TestRangeElseThatIsARange_InsideAnIf(t *testing.T) {
	const page = `<main>{{if .Show}}<section>{{range .A}}<p>{{.}}</p>{{else}}{{range .B}}<i>{{.}}</i><em>x</em>{{end}}{{end}}</section>{{end}}</main>`
	checkRangeSwitches(t, page, []map[string]any{
		{"Show": true, "A": []any{"ticket"}, "B": []any{"line"}},
		{"Show": true, "A": []any{}, "B": []any{"line"}},
		{"Show": true, "A": []any{"ticket"}, "B": []any{"line"}},
	})
}

// TestRangeElseThatIsARange_InsideAnItem: the same switch one level down,
// inside an item of an outer keyed list that keeps the item, so the inner
// switch reaches the diff through the kept item's update.
func TestRangeElseThatIsARange_InsideAnItem(t *testing.T) {
	const page = `<ul>{{range .Rows}}<li data-key="{{.ID}}">{{range .A}}<p>{{.}}</p>{{else}}{{range .B}}<i>{{.}}</i><em>x</em>{{end}}{{end}}</li>{{end}}</ul>`
	row := func(a ...any) map[string]any { return map[string]any{"ID": "r1", "A": a, "B": []any{"line"}} }
	checkRangeSwitches(t, page, []map[string]any{
		{"Rows": []any{row("ticket")}},
		{"Rows": []any{row()}},
		{"Rows": []any{row("ticket")}},
	})
}

func checkRangeSwitches(t *testing.T, page string, states []map[string]any) {
	t.Helper()
	oracle := getTSOracle(t)
	tmpl := &Template{templateStr: page}
	if _, err := tmpl.Parse(page); err != nil {
		t.Fatal(err)
	}
	first, err := compat.ParseTemplateToTree("test", page, states[0])
	if err != nil {
		t.Fatal(err)
	}
	tmpl.lastTree = first
	client := invariants.TreeToMap(convertToBuildTree(first))
	for i, state := range states[1:] {
		next, err := compat.ParseTemplateToTree("test", page, state)
		if err != nil {
			t.Fatal(err)
		}
		diff := onTheWire(t, invariants.TreeToMap(convertToBuildTree(tmpl.compareTreesAndGetChanges(tmpl.lastTree, next))))
		got, err := oracle.ApplyDiffRaw(client, diff)
		if err != nil {
			t.Fatalf("step %d: oracle: %v", i+1, err)
		}
		want, err := render.TreeToHTML(invariants.TreeToMap(convertToBuildTree(next)))
		if err != nil {
			t.Fatal(err)
		}
		if !htmlEquivalent(got.HTML, want) {
			sent, _ := json.Marshal(diff)
			t.Fatalf("step %d (%v): the client shows\n  %s\nwant\n  %s\nupdate sent: %s", i+1, state, normalizeHTMLForTest(got.HTML), normalizeHTMLForTest(want), sent)
		}
		if m, ok := got.Tree.(map[string]any); ok {
			client = m
		}
		tmpl.lastTree = next
	}
}

// TestRangeItemWithIf_KeepsOps: an {{if}} that flips inside a list item
// changes that item's nested node, not the list's item template, so the
// update is one ["u"] op for the item, not the list sent whole.
func TestRangeItemWithIf_KeepsOps(t *testing.T) {
	const page = `<ul>{{range .Items}}<li data-key="{{.ID}}">{{if .Done}}<s>{{.T}}</s>{{else}}{{.T}}{{end}}</li>{{end}}</ul>`
	items := func(done bool) map[string]any {
		return map[string]any{"Items": []any{
			map[string]any{"ID": "a", "T": "milk", "Done": done},
			map[string]any{"ID": "b", "T": "eggs", "Done": false},
		}}
	}
	tmpl := &Template{templateStr: page}
	if _, err := tmpl.Parse(page); err != nil {
		t.Fatal(err)
	}
	before, err := compat.ParseTemplateToTree("test", page, items(false))
	if err != nil {
		t.Fatal(err)
	}
	after, err := compat.ParseTemplateToTree("test", page, items(true))
	if err != nil {
		t.Fatal(err)
	}
	diff, err := json.Marshal(onTheWire(t, invariants.TreeToMap(convertToBuildTree(tmpl.compareTreesAndGetChanges(before, after)))))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(diff), `["u","a"`) || strings.Contains(string(diff), `"b"`) {
		t.Errorf("flipping one item's {{if}} sent %s, want one [\"u\",\"a\", …] op", diff)
	}
	checkRangeSwitches(t, page, []map[string]any{items(false), items(true), items(false)})
}
