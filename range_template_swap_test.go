package livetemplate

import (
	"bytes"
	"encoding/json"
	"html/template"
	"strings"
	"testing"
)

// TestRangeTemplateSwap: one slot shows the same rows in one of two lists.
// When the list changes, the keys and the values of the rows stay the same,
// and only the HTML of a row changes. The update must still show the new
// list. Each state runs through a clone with ExecuteUpdates, as a live
// connection does, and the TS oracle applies each update.
func TestRangeTemplateSwap(t *testing.T) {
	tasks := []map[string]any{{"ID": "1", "Text": "a"}, {"ID": "2", "Text": "b"}}
	changed := []map[string]any{{"ID": "1", "Text": "a"}, {"ID": "2", "Text": "c"}}
	states := []map[string]any{
		{"Grid": true, "Tasks": tasks},
		{"Grid": false, "Tasks": tasks},
		{"Grid": true, "Tasks": tasks},
		{"Grid": true, "Tasks": changed},
		{"Grid": false, "Tasks": changed},
		{"Grid": false, "Tasks": tasks},
		{"Grid": true, "Tasks": []map[string]any{}},
		{"Grid": false, "Tasks": tasks},
		{"Grid": true, "Tasks": append([]map[string]any{{"ID": "0", "Text": "z"}}, tasks...)},
		{"Grid": false, "Tasks": tasks[:1]},
	}
	for name, page := range map[string]string{
		"root": `{{if .Grid}}{{range .Tasks}}<b data-key="{{.ID}}">{{.Text}}</b>{{end}}` +
			`{{else}}{{range .Tasks}}<i data-key="{{.ID}}">{{.Text}}</i>{{end}}{{end}}`,
		"in a div": `<div>{{if .Grid}}{{range .Tasks}}<b data-key="{{.ID}}">{{.Text}}</b>{{end}}` +
			`{{else}}{{range .Tasks}}<i data-key="{{.ID}}">{{.Text}}</i>{{end}}{{end}}</div>`,
		"beside a value": `<h1>{{len .Tasks}}</h1><ul>{{if .Grid}}{{range .Tasks}}<li class="grid" data-key="{{.ID}}">{{.Text}}</li>{{end}}` +
			`{{else}}{{range .Tasks}}<li class="list" data-key="{{.ID}}">{{.Text}}</li>{{end}}{{end}}</ul>`,
		"auto keys": `<div>{{if .Grid}}{{range .Tasks}}<b>{{.Text}}</b>{{end}}` +
			`{{else}}{{range .Tasks}}<i>{{.Text}}</i>{{end}}{{end}}</div>`,
	} {
		t.Run(name, func(t *testing.T) { checkClonedUpdates(t, page, states) })
	}
}

// checkClonedUpdates renders each state through a clone of a parsed master
// and checks that the client, after it applies the update, shows what
// html/template renders for that state.
func checkClonedUpdates(t *testing.T, page string, states []map[string]any) {
	t.Helper()
	oracle := getTSOracle(t)
	master, err := New("page")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := master.Parse(page); err != nil {
		t.Fatal(err)
	}
	tmpl, err := master.Clone()
	if err != nil {
		t.Fatal(err)
	}
	std := template.Must(template.New("std").Parse(page))
	var client map[string]any
	for i, data := range states {
		var sent bytes.Buffer
		if err := tmpl.ExecuteUpdates(&sent, data); err != nil {
			t.Fatal(err)
		}
		var update map[string]any
		if err := json.Unmarshal(sent.Bytes(), &update); err != nil {
			t.Fatalf("step %d: %v in %s", i, err, sent.String())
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
			t.Fatalf("step %d (%v): the client shows\n  %s\nwant\n  %s\nupdate sent: %s", i, data, normalizeHTMLForTest(got.HTML), normalizeHTMLForTest(want.String()), sent.String())
		}
		client, _ = got.Tree.(map[string]any)
	}
}
