package parse

import (
	"strings"
	"testing"
)

func TestInline(t *testing.T) {
	for _, c := range []struct {
		name  string
		files []string // the last one is the page, and the others are parts
		want  string   // the text of the page, or the start of the error
	}{
		{"no call", []string{`<p>{{.A}}</p>`}, `<p>{{.A}}</p>`},
		{"same data", []string{`{{define "h"}}<h1>{{.T}}</h1>{{end}}{{template "h" .}}<p>{{.B}}</p>`}, `<h1>{{.T}}</h1><p>{{.B}}</p>`},
		{"other data", []string{`{{define "h"}}<h1>{{.}}</h1>{{end}}{{template "h" .T}}`}, `{{with .T}}<h1>{{.}}</h1>{{end}}`},
		{"no data", []string{`{{define "h"}}<h1></h1>{{end}}{{template "h"}}`}, `<h1></h1>`},
		{"call in a call", []string{`{{define "a"}}<i>{{template "b" .}}</i>{{end}}{{define "b"}}{{.V}}{{end}}{{template "a" .}}`}, `<i>{{.V}}</i>`},
		{"two calls", []string{`{{define "l"}}<b>{{.}}</b>{{end}}{{define "r"}}{{template "l" .A}}{{template "l" .B}}{{end}}{{template "r" .}}{{template "l" .C}}`},
			`{{with .A}}<b>{{.}}</b>{{end}}{{with .B}}<b>{{.}}</b>{{end}}{{with .C}}<b>{{.}}</b>{{end}}`},
		{"in branches", []string{`{{define "x"}}{{.N}}{{end}}{{if .A}}{{template "x" .}}{{else}}{{range .L}}{{template "x" .}}{{end}}{{end}}`}, `{{if .A}}{{.N}}{{else}}{{range .L}}{{.N}}{{end}}{{end}}`},
		{"block", []string{`{{block "b" .}}<p>{{.A}}</p>{{end}}`}, `<p>{{.A}}</p>`},
		{"the page replaces a part", []string{`{{define "x"}}old{{end}}`, `{{define "x"}}new{{end}}{{template "x" .}}`}, `new`},
		{"only defines", []string{`{{define "x"}}old{{end}}`, `{{define "page"}}<p>{{template "x" .}}</p>{{end}}{{define "x"}}new{{end}}`}, `<p>new</p>`},
		{"variable of the caller", []string{`{{define "x"}}{{$v := .B}}{{$v}}{{end}}{{$v := .A}}{{template "x" .}}{{$v}}`}, "{{$v := .A}}{{$v" + renamed + " := .B}}{{$v" + renamed + "}}{{$v}}"},
		{"variable in a chain", []string{`{{define "x"}}{{$v := .B}}{{($v).N}}{{end}}{{$v := .A}}{{template "x" .}}`}, "{{$v := .A}}{{$v" + renamed + " := .B}}{{($v" + renamed + ").N}}"},
		{"calls itself", []string{`{{define "n"}}<li>{{.N}}{{range .C}}{{template "n" .}}{{end}}</li>{{end}}{{template "n" .}}`},
			`{{template "n" .}}{{define "n"}}<li>{{.N}}{{range .C}}{{template "n" .}}{{end}}</li>{{end}}`},
		{"call each other", []string{`{{define "a"}}<i>{{template "b" .}}</i>{{end}}{{define "b"}}{{template "a" .}}{{end}}{{template "a" .}}`},
			`{{template "a" .}}{{define "a"}}<i>{{template "b" .}}</i>{{end}}{{define "b"}}{{template "a" .}}{{end}}`},
		{"the page calls itself", []string{`<i>{{if .A}}{{template "main" .A}}{{end}}</i>`}, `<i>{{if .A}}{{template "main" .A}}{{end}}</i>{{define "main"}}<i>{{if .A}}{{template "main" .A}}{{end}}</i>{{end}}`},
		{"no template", []string{"{{define \"a\"}}{{end}}\n<p>{{template \"b\" .}}</p>"}, `f0:2: no template has the name "b"`},
		{"two times in one file", []string{`{{define "a"}}1{{end}}{{define "a"}}2{{end}}`}, `f0:1: `},
	} {
		t.Run(c.name, func(t *testing.T) {
			var files []Source
			for i, text := range c.files {
				files = append(files, Source{Name: "f" + string(rune('0'+i)), Text: text})
			}
			last := len(files) - 1
			p, err := Compile("main", files[:last], files[last:], Options{})
			if err != nil {
				if !strings.HasPrefix(err.Error(), c.want) {
					t.Fatalf("got the error %v, want %s", err, c.want)
				}
				return
			}
			if p.Text != c.want {
				t.Errorf("got  %s\nwant %s", p.Text, c.want)
			}
		})
	}
}

func FuzzCompile(f *testing.F) {
	for _, s := range []string{
		`{{define "h"}}<h1>{{.T}}</h1>{{end}}{{template "h" .}}<p>{{.B}}</p>`,
		`{{define "l"}}<b>{{.}}</b>{{end}}{{define "r"}}{{template "l" .A}}{{template "l" .B}}{{end}}{{template "r" .}}`,
		`{{define "r"}}<li>{{.N}}{{range .C}}{{template "r" .}}{{end}}</li>{{end}}{{template "r" .}}`,
		`{{define "a"}}{{template "b" .}}{{end}}{{define "b"}}{{template "a" .}}{{end}}{{template "a" .}}`,
		`<div>{{template "main" .}}</div>`,
		`<html><head><title>{{.T}}</title></head><body>{{range .L}}{{if .}}{{continue}}{{end}}<i>{{.}}</i>{{end}}</body></html>`,
		`{{define "a"}}<a href="{{end}}{{template "a" .S}}`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		p, err := Compile("main", nil, []Source{{Name: "main", Text: text}}, Options{Wrapper: "<div>"})
		if (p == nil) == (err == nil) {
			t.Fatalf("got the program %v and the error %v", p, err)
		}
	})
}

// TestCallInFileThatEndsInBracket: the end of the file has no part in a call.
func TestCallInFileThatEndsInBracket(t *testing.T) {
	const page = `{{define "a"}}{{.}}{{end}}{{template "a" .X}} {`
	if got := lvtRender(t, page, map[string]any{"X": "x"}, nil); got != "x {" {
		t.Errorf("got %q", got)
	}
}

func TestCallThatSetsVariable(t *testing.T) {
	_, err := Parse("\n"+`{{define "a"}}{{.}}{{end}}{{template "a" $y := .X}}{{$y}}`, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "temp:2: {{template}} cannot set a variable") {
		t.Errorf("got %v", err)
	}
}

// TestWhichFileIsThePage: the first file, but with a {{define}} in a page file, the
// last one that has text outside it. Other files do not change this.
func TestWhichFileIsThePage(t *testing.T) {
	for _, c := range []struct {
		parts, files []string
		want         string
	}{
		{nil, []string{`A`, `B`}, "A"},
		{nil, []string{` `, `A`, `B`}, "A"},
		{nil, []string{`A{{template "x"}}`, `{{define "x"}}X{{end}}`}, "AX"},
		{nil, []string{`{{define "x"}}X{{end}}`, `B{{template "x"}}`}, "BX"},
		{nil, []string{`{{define "x"}}X{{end}}A`, `{{define "y"}}Y{{end}}B`}, "B"},
		{[]string{`{{define "x"}}X{{end}}`}, []string{`A`, `B`}, "A"},
		{[]string{`{{define "x"}}X{{end}}`}, []string{`A{{template "x"}}`, `B{{template "x"}}`}, "AX"},
		{[]string{`{{define "x"}}X{{end}}`}, []string{`A{{define "x"}}{{end}}`, `B`}, "B"},
	} {
		sources := func(texts []string) (out []Source) {
			for i, text := range texts {
				out = append(out, Source{Name: string(rune('a'+i)) + ".tmpl", Text: text})
			}
			return out
		}
		p, err := Compile("page", sources(c.parts), sources(c.files), Options{})
		if err != nil {
			t.Fatal(err)
		}
		if p.Text != c.want {
			t.Errorf("%q with parts %q: the page is %s, want %s", c.files, c.parts, p.Text, c.want)
		}
	}
}
