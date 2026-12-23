package livetemplate

import (
	"bytes"
	"strings"
	"testing"
)

// A row whose body has a nested template that writes nothing for an empty
// argument gets other HTML when the argument is not empty. Diff once found no
// list to compare with then, and sent an empty update. The page kept the old
// row, and no error told about it. The change must reach the client.
func TestRangeItemStaticsChange_UpdateIsNotDropped(t *testing.T) {
	// The second list matters. With only one list on the page, the old code
	// compared the two lists all the same.
	const src = `<ul>{{range .Tags}}<li class="tag">{{.}}</li>{{end}}</ul>
<ul>{{range .Items}}<li data-key="{{.ID}}"><span>{{.Body}}</span>{{template "note" .Note}}</li>{{end}}</ul>
{{define "note"}}{{if .}}<em class="note">{{.}}</em>{{end}}{{end}}`

	type item struct {
		ID   string
		Body string
		Note string
	}
	type state struct {
		Tags  []string
		Items []item
	}

	tmpl := Must(New("notes"))
	if _, err := tmpl.Parse(src); err != nil {
		t.Fatalf("parse: %v", err)
	}

	// First render: the note is empty, so {{template "note"}} contributes no slot.
	page := tmpl.NewPage()
	var buf bytes.Buffer
	if err := page.Update(&buf, state{Tags: []string{"go"}, Items: []item{{ID: "a", Body: "hello"}}}); err != nil {
		t.Fatalf("first Update: %v", err)
	}

	// Second render: the same row, with a note.
	const note = "now it has a note"
	buf.Reset()
	if err := page.Update(&buf, state{Tags: []string{"go"}, Items: []item{{ID: "a", Body: "hello", Note: note}}}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !strings.Contains(buf.String(), note) {
		t.Errorf("the changed item never reaches the client: it is absent from the update payload, "+
			"so the rendered list stays stale until a full page load.\npayload: %s", buf.String())
	}
}
