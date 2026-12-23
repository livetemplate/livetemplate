package livetemplate

import (
	"bytes"
	"html/template"
	"testing"
)

// TestVarAssign_EachItemSeesTheLastValue: a value assigned in one range
// item is seen by the next, in the tree that updates the page, as
// html/template renders it. The internal/parse parity tests cover the
// other cases; their helper cannot render a range's items.
func TestVarAssign_EachItemSeesTheLastValue(t *testing.T) {
	const src = `<ul>{{$prev := "-"}}{{range .L}}<li>{{$prev}}&gt;{{.}}</li>{{$prev = .}}{{end}}</ul>`
	data := map[string]any{"L": []string{"x", "y", "z"}}
	var want bytes.Buffer
	if err := template.Must(template.New("t").Parse(src)).Execute(&want, data); err != nil {
		t.Fatal(err)
	}
	tmpl := Must(New("t"))
	if _, err := tmpl.Parse(src); err != nil {
		t.Fatal(err)
	}
	tree, err := changesTo(tmpl.NewPage(), data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := htmlOf(tree)
	if err != nil {
		t.Fatal(err)
	}
	if got != want.String() {
		t.Errorf("tree renders %q, html/template %q", got, want.String())
	}
}
