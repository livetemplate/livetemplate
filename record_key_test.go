package livetemplate

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/inspect"
)

// TestRecordKeyWarning checks that New names the template, the line and what to write, and
// that it says nothing without WithInspect.
func TestRecordKeyWarning(t *testing.T) {
	var logs bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(before) })

	warnings := func() (own []string) { // a connection of an earlier test can still write to the log
		for line := range strings.Lines(logs.String()) {
			if strings.Contains(line, "at=people:") {
				own = append(own, line)
			}
		}
		return own
	}

	page := WithParseText(`<h1>People</h1>
<form name="save"><input name="city" value="{{.City}}">
<input type="hidden" name="id" value="{{.Person.ID}}"></form>
{{range .Notes}}<p><textarea name="note">{{.}}</textarea></p>{{end}}`)
	if _, err := New("people", page); err != nil || len(warnings()) > 0 {
		t.Fatalf("without WithInspect: error %v, log %s", err, &logs)
	}
	if _, err := New("people", page, WithInspect(inspect.NewRecorder(inspect.Info{}, nil))); err != nil {
		t.Fatal(err)
	}
	lines := warnings()
	if len(lines) != 2 {
		t.Fatalf("%d warnings, want one for the form and one for the list:\n%s", len(lines), &logs)
	}
	for i, want := range [][]string{
		{"at=people:3", `name=\"save\"`, `write="data-key=\"edit-{{.Person.ID}}\""`},
		{"at=people:4", "tag=<p>", `write="data-key=\"{{.ID}}\""`},
	} {
		for _, part := range want {
			if !strings.Contains(lines[i], part) {
				t.Errorf("warning %d has no %s: %s", i+1, part, lines[i])
			}
		}
	}
}
