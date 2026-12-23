package parse

import (
	"fmt"
	"strings"
	"testing"
)

func TestStripComments(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"no comments untouched", `<div>{{.X}}</div>`, `<div>{{.X}}</div>`},
		{"line breaks stay", "a<!-- b\n{{/*\n*/}} -->c", "a{{/*\n\n*/}}c"},
		{"simple comment stripped", `<div><!-- secret -->{{.X}}</div>`, `<div>{{/**/}}{{.X}}</div>`},
		{"comment with action stripped wholesale", `<!-- {{.X}} -->after`, `{{/**/}}after`},
		{"action in attribute preserved", `<div class="{{.C}}">{{.X}}</div>`, `<div class="{{.C}}">{{.X}}</div>`},
		{
			"comment-like text in attribute preserved",
			`<div title="<!-- not a comment -->">x</div>`,
			`<div title="<!-- not a comment -->">x</div>`,
		},
		{
			"template comment preserved (parser strips it later)",
			`<div><!-- html -->{{/* tmpl */}}</div>`,
			`<div>{{/**/}}{{/* tmpl */}}</div>`,
		},
		{"IE conditional comment stripped", `<div><!--[if IE]>x<![endif]--></div>`, `<div>{{/**/}}</div>`},
		// RAWTEXT/RCDATA: tokenizer does not treat <!-- --> as a comment inside
		// these elements, so it is left verbatim (matches html/template keeping
		// <style> comments; <script>/<textarea> are documented residuals).
		{"style comment kept (RAWTEXT)", `<style>/* x */<!-- d -->.a{}</style>`, `<style>/* x */<!-- d -->.a{}</style>`},
		{"script comment kept (RAWTEXT)", `<script>var a=1;<!-- c --></script>`, `<script>var a=1;<!-- c --></script>`},
		{"textarea comment kept (RCDATA)", `<textarea><!-- keep --></textarea>`, `<textarea><!-- keep --></textarea>`},
		// `<!--` inside a {{...}} action must NOT be treated as an HTML comment:
		// the action span is masked before stripping, matching html/template
		// (which never strips inside an action).
		{"comment marker in action string preserved", `<div>{{"<!-- x -->"}}</div>`, `<div>{{"<!-- x -->"}}</div>`},
		{"comment marker in template comment preserved", `<div>{{/* <!-- */}}{{.X}}</div>`, `<div>{{/* <!-- */}}{{.X}}</div>`},
		{"comment marker in string literal preserved", `{{if eq .Sep "<!--"}}y{{end}}`, `{{if eq .Sep "<!--"}}y{{end}}`},
		{"action with }} in string preserved while stripping comment", `<div>{{"a}}b"}}<!-- c --></div>`, `<div>{{"a}}b"}}{{/**/}}</div>`},
		{"real comment stripped, action-internal marker kept", `<!-- gone -->{{"<!-- kept -->"}}`, `{{/**/}}{{"<!-- kept -->"}}`},
		{"action in a tag", `<textarea{{if .A}} disabled{{end}}><!-- {{.X}} --></textarea>`, `<textarea{{if .A}} disabled{{end}}><!-- {{.X}} --></textarea>`},
		{"no comments", `<!-- c --><![CDATA[{{.X}}]]><?{{.X}}?></>`, `{{/**/}}<![CDATA[{{.X}}]]><?{{.X}}?></>`},
		{"open tag at the end", `<!-- c -->{{define "o"}}<div class="{{end}}`, `{{/**/}}{{define "o"}}<div class="{{end}}`},
		{"open comment at the end", `a<!-- b`, `a{{/**/}}`},
		{"whole blocks in a comment", `<!-- {{if .A}}{{else if .B}}{{range .L}}{{end}}{{end}} -->`, `{{/**/}}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := stripComments(Source{Name: "p", Text: tc.in})
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("stripComments(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}

// A block that is only partly in a comment must not lose its condition.
func TestPartOfBlockInComment(t *testing.T) {
	const lost = "is in an HTML comment, and its block is not"
	for _, c := range []struct{ page, want string }{
		{"<!-- {{if .A}} -->\n<p>secret</p><!-- {{end}} -->", `temp:2: {{end}} ` + lost},
		{"<!-- {{- with .A -}} -->\n\n<!-- {{if .B}}{{end}} {{- end }} -->", `temp:3: {{end}} ` + lost},
		{"<!-- {{if .A}} -->a<!-- {{else}} -->b<!-- {{end}} -->", `temp:1: {{else}} ` + lost},
		{"{{if .A}}a\n<!--\n{{else}} -->b{{end}}", `temp:3: {{else}} ` + lost},
		{"{{if .A}}a<!-- {{end}} -->", `temp:1: unexpected EOF`},
		{"\n<!-- {{if .A}} -->a{{end}}", `temp:2: unexpected {{end}}`},
		{"a <!-- {{if .A}}b{{else if .B}}{{else}}c{{end}} -->", ""},
		{"<!-- the {{range}} below needs a data-key -->{{range .L}}<i>{{.}}</i>{{end}}<!-- the {{end}} of it -->", ""},
		{"<!-- see {{define \"x\"}} -->a<!-- {{.A}} {{template \"x\"}} -->", ""},
		{"<!-- the {{range .L}} below -->{{range .L}}<i>{{.}}</i>{{end}}", ""},
	} {
		_, err := Parse(c.page, nil)
		if got := fmt.Sprint(err); c.want == "" && err != nil || !strings.HasPrefix(got, c.want) && c.want != "" {
			t.Errorf("%s: got %v, want %s", c.page, err, c.want)
		}
	}
}

// TestPagesWithComments: html/template also removes comments, by its own rules.
func TestPagesWithComments(t *testing.T) {
	data := map[string]any{"A": true, "X": "one"}
	for _, page := range []string{
		`Hello <!-- n --> {{- .X}}`, `{{.X -}} <!-- n --> b`, `<p><!-- {{.X}} -->{{.X}}</p>`,
		`<script{{if .A}} async{{end}}>var a = "<!--"; f({{.X}}); var b = "-->";</script>`,
		`<textarea{{if .A}} disabled{{end}}><!-- keep {{.X}} --></textarea>`,
		`<!-- c --><svg><![CDATA[a {{.X}} b]]></svg>`,
	} {
		if got, want := lvtRender(t, page, data, nil), stdlibRender(t, page, data, nil); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", page, got, want)
		}
	}
}
