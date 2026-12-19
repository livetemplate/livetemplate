package livetemplate

import (
	"bytes"
	"encoding/json"
	"html/template"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/compat"
	"github.com/livetemplate/livetemplate/internal/fuzz/invariants"
)

// TestRangeElseThatIsARange: a range whose {{else}} branch is itself a
// range must switch branches cleanly. When the outer list empties, the
// page shows the inner list, built with the inner list's own markup, and
// switching back shows the outer list again. The real client applies each
// update (the TypeScript oracle), and its HTML must equal html/template's.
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

// TestRangeElseWithAValue: an {{else}} that shows one value takes as many slots
// as the list, so the page's own markup has to be the same in both branches: the
// first row otherwise lands inside the {{else}} branch's tags.
func TestRangeElseWithAValue(t *testing.T) {
	one, none := []any{"ticket"}, []any{}
	states := func(wrap func(a []any, text string) map[string]any) []map[string]any {
		return []map[string]any{
			wrap(none, "nothing yet"), wrap(one, "nothing yet"), wrap(one, "still nothing"),
			wrap(none, "still nothing"), wrap(none, "nothing"), wrap(one, "nothing"),
		}
	}
	flat := func(a []any, text string) map[string]any {
		return map[string]any{"Show": true, "A": a, "Text": text, "After": "end"}
	}
	row := func(a []any, text string) map[string]any {
		return map[string]any{"Rows": []any{
			map[string]any{"ID": "r1", "A": a, "Text": text, "After": "end"},
			map[string]any{"ID": "r2", "A": one, "Text": text, "After": "end"},
		}}
	}
	const list = `{{range .A}}<p>{{.}}</p>{{else}}<div><em>{{$.Text}}</em></div>{{end}}`
	const inRow = `{{range .A}}<p>{{.}}</p>{{else}}<div><em>{{.Text}}</em></div>{{end}}`
	for name, tc := range map[string]struct {
		page   string
		states []map[string]any
	}{
		"top level":      {`<main>` + list + `</main>`, states(flat)},
		"alone":          {list, states(flat)},
		"before a value": {`<main>` + list + `<b>{{.After}}</b></main>`, states(flat)},
		"two values":     {`<main>{{range .A}}<p>{{.}}</p>{{else}}<i>{{.Text}}</i><b>{{.After}}</b>{{end}}<u>{{.After}}</u></main>`, states(flat)},
		"no value":       {`<main>{{range .A}}<p>{{.}}</p>{{else}}<i>none</i>{{end}}<u>{{.After}}</u></main>`, states(flat)},
		"inside an if":   {`<main>{{if .Show}}<section>` + list + `</section>{{end}}</main>`, states(flat)},
		"inside an item": {`<ul>{{range .Rows}}<li data-key="{{.ID}}">` + inRow + `<b>{{.After}}</b></li>{{end}}</ul>`, states(row)},
	} {
		t.Run(name, func(t *testing.T) { checkRangeSwitches(t, tc.page, tc.states) })
	}
}

// TestRangeAlone: a template that is only a range, with no text around it, shows
// its items after every update. The list starts with items because the oracle is a
// new client at each step, and only a list sent whole carries its key.
func TestRangeAlone(t *testing.T) {
	a, b, c := map[string]any{"ID": "a"}, map[string]any{"ID": "b"}, map[string]any{"ID": "c"}
	var states []map[string]any
	for _, items := range [][]any{{a}, {a, b}, {c, a, b}, {b, a, c}, {a}, {}, {b}} {
		states = append(states, map[string]any{"A": items})
	}
	for _, page := range []string{
		`{{range .A}}<p data-key="{{.ID}}">{{.ID}}</p>{{end}}`,
		`{{range .A}}<p>{{.ID}}</p>{{end}}`,
		`{{range .A}}<p>{{.ID}}</p>{{else}}<i>none</i>{{end}}`,
	} {
		t.Run(page, func(t *testing.T) { checkRangeSwitches(t, page, states) })
	}
}

// TestRangeAloneInBody: a full page whose <body> is only a range, rendered
// the way a live connection does it: by a clone, with ExecuteUpdates.
func TestRangeAloneInBody(t *testing.T) {
	const list = `{{range .Items}}<p data-key="{{.}}">{{.}}</p>{{else}}<i>none</i>{{end}}`
	for name, body := range map[string]string{"bare": list, "with line breaks": "\n  " + list + "\n"} {
		t.Run(name, func(t *testing.T) {
			oracle := getTSOracle(t)
			master, err := New("page")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := master.Parse(`<!DOCTYPE html><html><head><title>T</title></head><body>` + body + `</body></html>`); err != nil {
				t.Fatal(err)
			}
			tmpl, err := master.Clone()
			if err != nil {
				t.Fatal(err)
			}
			std := template.Must(template.New("std").Parse(body))
			var client map[string]any
			for i, items := range [][]string{{"a"}, {"a", "b"}, {"c", "a", "b"}, {"b", "c"}, {}, {"d"}} {
				data := map[string]any{"Items": items}
				var sent bytes.Buffer
				if err := tmpl.ExecuteUpdates(&sent, data); err != nil {
					t.Fatal(err)
				}
				var update map[string]any
				if err := json.Unmarshal(sent.Bytes(), &update); err != nil {
					t.Fatalf("step %d: %v in %s", i, err, sent.String())
				}
				if _, ok := update["d"]; ok {
					t.Fatalf("step %d: the list is at the root, not in a slot: %s", i, sent.String())
				}
				got, err := oracle.ApplyDiffRaw(client, update)
				if err != nil {
					t.Fatalf("step %d: oracle: %v", i, err)
				}
				var want strings.Builder
				if err := std.Execute(&want, data); err != nil {
					t.Fatal(err)
				}
				if !htmlEquivalent(got.HTML, want.String()) {
					t.Fatalf("step %d: the client shows\n  %s\nwant\n  %s\nupdate sent: %s", i, got.HTML, want.String(), sent.String())
				}
				client, _ = got.Tree.(map[string]any)
			}
		})
	}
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
	std := template.Must(template.New("std").Parse(page))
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
		var out strings.Builder
		if err := std.Execute(&out, state); err != nil {
			t.Fatal(err)
		}
		want := out.String()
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
