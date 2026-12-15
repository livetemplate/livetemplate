package livetemplate

import (
	"encoding/json"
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
	oracle := getTSOracle(t)
	tmpl := &Template{templateStr: page}
	if _, err := tmpl.Parse(page); err != nil {
		t.Fatal(err)
	}
	states := []map[string]any{
		{"A": []any{"ticket"}, "B": []any{"line"}},
		{"A": []any{}, "B": []any{"line"}},
		{"A": []any{"ticket"}, "B": []any{"line"}},
		{"A": []any{}, "B": []any{"line", "other"}},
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
