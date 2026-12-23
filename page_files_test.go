package livetemplate

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/livetemplate/livetemplate/internal/parse"
)

// TestNewReportsEachError has a page file with one fault each. New stops, and
// names the file and the line. Validate gives the same line and message.
func TestNewReportsEachError(t *testing.T) {
	for _, c := range []struct {
		name, page string
		line       int
		message    string
	}{
		{"unknown function", "<p>\n{{nope .X}}</p>", 2, `function "nope" not defined`},
		{"no such template", "<p>\n\n{{template \"gone\" .}}</p>", 3, `"gone"`},
		{"no such template, in a definition", "{{define \"a\"}}\n{{template \"gone\" .}}{{end}}{{template \"a\" .}}", 2, `"gone"`},
		{"no end", "<p>\n{{range .L}}\n<i></i></p>", 3, "unexpected EOF"},
		{"branches end at different places", "<p>\n{{if .X}}<a href=\"{{else}}<b>{{end}}</p>", 2, "branches end in different contexts"},
		{"document with no body", "<!DOCTYPE html>\n<html><p>{{.X}}</p></html>", 0, "no <body> tag"},
		{"body in an action", "<html>\n{{if .X}}<body>{{end}}<p></p></body></html>", 2, "<body>"},
		{"variable from before the body", "<html><head>{{$x := .X}}</head><body>\n<p>{{$x}}</p></body></html>", 2, "$x"},
		{"end inside an attribute", "<p>\n<a href=\"{{.X}}</p>", 0, "the page ends inside"},
		{"script that ends in a comment", "<html><head><script>// x</script></head><body>{{.X}}</body></html>", 0, "the page ends inside"},
		{"empty field name", "<p>\n{{.X.}}</p>", 2, "unexpected"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := New("page", WithParseFS(fstest.MapFS{"tpl/page.tmpl": {Data: []byte(c.page)}}, "tpl/page.tmpl"))
			var fault *parse.Error
			if !errors.As(err, &fault) {
				t.Fatalf("New gives %v", err)
			}
			if fault.File != "tpl/page.tmpl" || fault.Line != c.line || !strings.Contains(fault.Msg, c.message) {
				t.Errorf("New gives file %q, line %d, message %q", fault.File, fault.Line, fault.Msg)
			}
			place := "tpl/page.tmpl"
			if c.line > 0 {
				place = fmt.Sprintf("tpl/page.tmpl:%d:", c.line)
			}
			if !strings.Contains(err.Error(), place) {
				t.Errorf("the text of the error has no place: %v", err)
			}
			found, err := Validate(c.page)
			if err != nil || len(found) != 1 || found[0].Line != c.line || found[0].Message != fault.Msg {
				t.Errorf("Validate gives %+v, %v", found, err)
			}
		})
	}
}

// TestNewNamesTheRightFile: the fault is in the second file.
func TestNewNamesTheRightFile(t *testing.T) {
	files := fstest.MapFS{
		"a.tmpl": {Data: []byte("<p>{{template \"b\" .}}</p>")},
		"b.tmpl": {Data: []byte("{{define \"b\"}}\n\n{{template \"gone\" .}}{{end}}")},
	}
	_, err := New("page", WithParseFS(files, "a.tmpl", "b.tmpl"))
	var fault *parse.Error
	if !errors.As(err, &fault) || fault.File != "b.tmpl" || fault.Line != 3 {
		t.Errorf("New gives %v", err)
	}
}

// TestDefineOnlyPage: a page file with only {{define}} blocks shows the first
// one, each time.
func TestDefineOnlyPage(t *testing.T) {
	const page = `{{define "layout"}}<main>{{template "one" .}}{{template "two" .}}</main>{{end}}
{{define "one"}}<i>{{.X}}</i>{{end}}
{{define "two"}}<b>{{.X}}</b>{{end}}`
	components := &TemplateSet{FS: corpusFiles, Pattern: componentPattern, Funcs: corpusFuncs()}
	for name, opts := range map[string][]Option{"alone": nil, "with components": {WithComponentTemplates(components)}} {
		for range 50 {
			opts := append([]Option{WithParseFS(fstest.MapFS{"page.tmpl": {Data: []byte(page)}}, "page.tmpl")}, opts...)
			tmpl, err := New("page", opts...)
			if err != nil {
				t.Fatal(err)
			}
			var first, update bytes.Buffer
			data := map[string]any{"X": "x"}
			if err := tmpl.Execute(&first, data); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(first.String(), "<main><i>x</i><b>x</b></main>") {
				t.Fatalf("%s: the page is %s", name, first.String())
			}
			clone, err := tmpl.Clone()
			if err != nil {
				t.Fatal(err)
			}
			if err := clone.ExecuteUpdates(&update, data); err != nil {
				t.Fatal(err)
			}
			html, err := treeHTML(update.Bytes())
			if err != nil || html != "<main><i>x</i><b>x</b></main>" {
				t.Fatalf("%s: the update is %q, %v", name, html, err)
			}
		}
	}
}

// TestSkippedRowInNoMessage: a row that a {{continue}} skips sends nothing, and
// a change of one row sends only that row.
func TestSkippedRowInNoMessage(t *testing.T) {
	type row struct {
		ID, Text string
		Hidden   bool
	}
	tmpl := Must(Must(New("page")).Parse(`<ul>{{range .}}
  {{if .Hidden}}{{continue}}{{end}}
  <li data-key="{{.ID}}">{{.Text}}</li>
{{end}}</ul>`))
	update := func(rows ...row) string {
		t.Helper()
		var b bytes.Buffer
		if err := tmpl.ExecuteUpdates(&b, rows); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	a, hidden, c := row{"a", "A", false}, row{"secret", "S", true}, row{"c", "C", false}
	if got := update(a, hidden, c); strings.Contains(got, "secret") || !strings.Contains(got, `"C"`) {
		t.Errorf("the first message is %s", got)
	}
	c.Text, hidden.Text = "C2", "S2"
	if got := update(a, hidden, c); !strings.Contains(got, `"0":[["u","c",{"1":"C2"}]]`) {
		t.Errorf("the change of one row sends %s", got)
	}
	hidden.Hidden = false
	if got := update(a, hidden, c); !strings.Contains(got, `["i","a",`) || strings.Contains(got, "C2") {
		t.Errorf("a row that shows sends %s", got)
	}
	hidden.Hidden = true
	if got := update(a, hidden, c); !strings.Contains(got, `"0":[["r","secret"]]`) {
		t.Errorf("a row that hides sends %s", got)
	}
}
