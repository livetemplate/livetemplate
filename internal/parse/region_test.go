package parse

import (
	"encoding/json"
	"html/template"
	"strings"
	"testing"
	"text/template/parse"
)

// In want, | stands before and after the live part. An error has no |.
func TestLivePart(t *testing.T) {
	const noBody = "p.tmpl: the page has no <body> tag"
	for _, c := range []struct{ name, page, want string }{
		{"no </body>", `<!DOCTYPE html><html><head></head><body><p>{{.V}}</p>`, `<!DOCTYPE html><html><head></head><body>|<p>{{.V}}</p>|`},
		{"no </body>, </html>", `<html><body><p>{{.V}}</p></html>`, `<html><body>|<p>{{.V}}</p>|</html>`},
		{"no </body>, script at the end", `<html><body><p>{{.V}}</p><script>x()</script></html>`, `<html><body>|<p>{{.V}}</p>|<script>x()</script></html>`},
		{"doctype, no <body>", `<!DOCTYPE html><title>t</title><p>{{.V}}</p>`, noBody},
		{"html, no <body>", `<html><head></head><p>{{.V}}</p></html>`, noBody},
		{"lower-case doctype, no <body>", `<!doctype html><title>t</title><p>{{.V}}</p>`, noBody},
		{"lower-case doctype", `<!doctype html><body><p>{{.V}}</p></body>`, `<!doctype html><body>|<p>{{.V}}</p>|</body>`},
		{"upper case", `<!DOCTYPE html><HTML><BODY><p>{{.V}}</p></BODY></HTML>`, `<!DOCTYPE html><HTML><BODY>|<p>{{.V}}</p>|</BODY></HTML>`},
		{"<body> alone", `<body><p>{{.V}}</p></body>`, `<body>|<p>{{.V}}</p>|</body>`},
		{"scripts at the end", "<html><body><p>{{.V}}</p>\n<script src=\"a\"></script>\n<script>b</script>\n</body></html>", "<html><body>|<p>{{.V}}</p>|\n<script src=\"a\"></script>\n<script>b</script>\n</body></html>"},
		{"script with an action at the end", `<html><body><p>{{.V}}</p><script>var a={{.V}}</script></body></html>`, `<html><body>|<p>{{.V}}</p>|<script>var a={{.V}}</script></body></html>`},
		{"script in an if at the end", `<html><body><p>{{.V}}</p>{{if .V}}<script>x</script>{{end}}</body></html>`, `<html><body>|<p>{{.V}}</p>{{if .V}}<script>x</script>{{end}}|</body></html>`},
		{"script, comment, script", `<html><body><p>{{.V}}</p><script>a</script><!-- c --><script>b</script></body></html>`, `<html><body>|<p>{{.V}}</p>|<script>a</script><script>b</script></body></html>`},
		{"noscript after a script", `<html><body><p>{{.V}}</p><script>a</script><noscript>n</noscript></body></html>`, `<html><body>|<p>{{.V}}</p><script>a</script><noscript>n</noscript>|</body></html>`},
		{"html in a JS string", `<p>{{.V}}</p><script>var s="<html><body>x</body>"</script>`, `|<p>{{.V}}</p><script>var s="<html><body>x</body>"</script>|`},
		{"html in an attribute", `<p title="<html><body>">{{.V}}</p>`, `|<p title="<html><body>">{{.V}}</p>|`},
		{"html in text", `<p>{{.V}}</p><pre>&lt;html&gt;</pre>`, `|<p>{{.V}}</p><pre>&lt;html&gt;</pre>|`},
		{"html in a textarea", `<textarea><html><body>{{.V}}</body></textarea>`, `|<textarea><html><body>{{.V}}</body></textarea>|`},
		{"</body> in an action", `<html><body class="{{if eq .V "</body>"}}a{{end}}"><p>{{.V}}</p></body></html>`, `<html><body class="{{if eq .V "</body>"}}a{{end}}">|<p>{{.V}}</p>|</body></html>`},
		{"action in the <body> tag", `<html><body class="{{.V}}" data-x="a>b"><p>{{.V}}</p></body></html>`, `<html><body class="{{.V}}" data-x="a>b">|<p>{{.V}}</p>|</body></html>`},
		{"if in the <body> tag", `<html><body class="{{if gt .N 1}}x{{end}}"><p>{{.V}}</p></body></html>`, `<html><body class="{{if gt .N 1}}x{{end}}">|<p>{{.V}}</p>|</body></html>`},
		{"</body> two times", `<html><body><p>{{.V}}</p><template></body></template><i>{{.V}}</i></body></html>`, `<html><body>|<p>{{.V}}</p><template></body></template><i>{{.V}}</i>|</body></html>`},
		{"<body> in a comment", `<html><!-- <body> --><body><p>{{.V}}</p></body></html>`, `<html><body>|<p>{{.V}}</p>|</body></html>`},
		{"<header>", `<header>{{.V}}</header>`, `|<header>{{.V}}</header>|`},
		{"text after </body>", `<html><body><p>{{.V}}</p></body>tail {{.V}}</html>`, `<html><body>|<p>{{.V}}</p>|</body>tail {{.V}}</html>`},
		{"only scripts", `<html><body><script>a</script></body></html>`, `<html><body>||<script>a</script></body></html>`},
		{"scripts at the start and at the end", `<html><body><script>a</script><p>{{.V}}</p><script>b</script></body></html>`, `<html><body>|<script>a</script><p>{{.V}}</p>|<script>b</script></body></html>`},
		{"attribute in an if in the <body> tag", `<html><body {{if .V}}class="d"{{end}}><p>{{.V}}</p></body></html>`, `<html><body {{if .V}}class="d"{{end}}>|<p>{{.V}}</p>|</body></html>`},
		{"<body> two times", `<html><body><body><p>{{.V}}</p></body></body></html>`, `<html><body>|<body><p>{{.V}}</p></body>|</body></html>`},
		{"no actions", `<html><body><p>x</p></body></html>`, `<html><body>|<p>x</p>|</body></html>`},
		{"</body> in a called template", `{{define "f"}}</body></html>{{end}}<html><body><p>{{.V}}</p>{{template "f" .}}`, `<html><body>|<p>{{.V}}</p>|</body></html>`},
		{"script in an svg", `<html><body><p>{{.V}}</p><svg><script>a</script></svg></body></html>`, `<html><body>|<p>{{.V}}</p><svg><script>a</script></svg>|</body></html>`},

		{"<body> in an action", "<html>\n{{if .V}}<body>{{end}}<p>{{.V}}</p></body></html>", "p.tmpl:2: "},
		{"space at the two ends", "<body>\n {{range .L}}{{.}}{{end}} \n</body>", "<body>\n |{{range .L}}{{.}}{{end}}| \n</body>"},
		{"variable of the head in the body", "<html><head>{{$x := .V}}</head><body>\n<p>{{$x}}</p></body></html>", "p.tmpl:2: "},
		{"variable after a bracket", `<html><body><style>a { {{- $x := .V}}color: {{$x}} }</style><p>{{.V}}</p></body></html>`, `<html><body>|<style>a {{{$x := .V}}color: {{$x}} }</style><p>{{.V}}</p>|</body></html>`},
		{"variable of an if in the body", `<html><head>{{$x := .V}}</head><body>{{if $x := .V}}{{$x}}{{else}}{{$x}}{{end}}</body></html>`, `<html><head>{{$x := .V}}</head><body>|{{if $x := .V}}{{$x}}{{else}}{{$x}}{{end}}|</body></html>`},
		{"variable after an if in the body", `<html><head>{{$x := .V}}</head><body>{{if $x := .V}}{{end}}{{$x}}</body></html>`, "p.tmpl:1: "},
		{"variable that the body changes", `<html><head>{{$x := .V}}</head><body>{{$x = .V}}</body></html>`, "p.tmpl:1: "},
		{"if after the name of the tag", `<!DOCTYPE html><html><head{{if .V}} id="h"{{end}}></head><body{{if .V}} class="d"{{end}}><p>{{.V}}</p></body></html>`, `<!DOCTYPE html><html><head{{if .V}} id="h"{{end}}></head><body{{if .V}} class="d"{{end}}>|<p>{{.V}}</p>|</body></html>`},
		{"if in a script tag", `<html><head><script{{if .V}} async{{end}}>var s = "<body>"</script></head><body><p>{{.V}}</p></body></html>`, `<html><head><script{{if .V}} async{{end}}>var s = "<body>"</script></head><body>|<p>{{.V}}</p>|</body></html>`},
		{"tags in a script in an if, fragment", `{{if .V}}<script>w.write("<html><body>x</body>")</script>{{end}}<p>{{.V}}</p>`, `|{{if .V}}<script>w.write("<html><body>x</body>")</script>{{end}}<p>{{.V}}</p>|`},
		{"</body> in a script in an if", `<html><body>{{if .V}}<script>w.write("</body>")</script>{{end}}<p>{{.V}}</p>`, `<html><body>|{{if .V}}<script>w.write("</body>")</script>{{end}}<p>{{.V}}</p>|`},
		{"tag with a longer name", `{{if .V}}<body-copy>{{.V}}</body-copy>{{end}}`, `|{{if .V}}<body-copy>{{.V}}</body-copy>{{end}}|`},
		{"<body> in an attribute in an if", `<div {{if .V}}title="<body>"{{end}}>{{.V}}</div>`, `|<div {{if .V}}title="<body>"{{end}}>{{.V}}</div>|`},
		{"action after the scripts", `<html><body><p></p><script>a</script>{{.V}}</body></html>`, `<html><body>|<p></p><script>a</script>{{.V}}|</body></html>`},
		{"</body> in an if", "<html><body>\n{{if .V}}</body>{{end}}</html>", "p.tmpl:2: "},
		{"variable that has its own name as value", `<html><head>{{$x := .V}}</head><body>{{$x := $x}}{{$x}}</body></html>`, "p.tmpl:1: "},
		{"range variable that has its own name as value", `<html><head>{{$x := .V}}</head><body>{{range $x := $x}}{{$x}}{{end}}</body></html>`, "p.tmpl:1: "},
		{"variables of two parts", `{{define "a"}}{{$x := .}}{{$x}}{{end}}<html><head>{{template "a" .V}}</head><body>{{template "a" .V}}</body></html>`, `<html><head>{{with .V}}{{$x := .}}{{$x}}{{end}}</head><body>|{{with .V}}{{$x := .}}{{$x}}{{end}}|</body></html>`},
	} {
		t.Run(c.name, func(t *testing.T) {
			comp, root, err := compose("p", nil, []Source{{Name: "p.tmpl", Text: c.page}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			list, err := comp.inline(root, &composed{files: map[parse.Node]*file{}, page: map[parse.Node]bool{}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			r, err := cutLive(list, "p.tmpl")
			if !strings.Contains(c.want, "|") {
				if err == nil || !strings.HasPrefix(err.Error(), c.want) {
					t.Fatalf("got the error %v, want %s", err, c.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			text := func(nodes []parse.Node) string { return composedText(&parse.ListNode{Nodes: nodes}, nil) }
			if got := text(r.before) + r.lead + "|" + text(r.live) + "|" + r.tail + text(r.after); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// TestLivePartAfterHead has text in the <head> that looks like the tags of the
// body.
func TestLivePartAfterHead(t *testing.T) {
	heads := []string{
		`<style>/* <body> is bad */ .x { color: red; }</style>`, `<style>/* <script>alert(1)</script> */</style>`,
		`<script>var x = "<body";</script>`, "<script>// </body>\n</script>", `<noscript><body></noscript>`,
		`<meta property="og:description" content="contains <body literally">`, `<meta name="x" content="<body></body>">`,
		`<title>About the <body> tag</title>`, `<!-- <body> -->`, `<!-- </body> -->`, `{{/* <body> */}}`,
	}
	for _, head := range append(heads, strings.Join(heads, "")) {
		p, err := Compile("p", nil, []Source{{Name: "p", Text: `<html><head>` + head + `</head><body><b>{{.V}}</b><script>x()</script></body></html>`}}, Options{Wrapper: "<div>"})
		if err != nil {
			t.Errorf("%s: %v", head, err)
			continue
		}
		var page strings.Builder
		out, err := p.first(&page, dataOf(map[string]string{"V": "v"}))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(page.String(), `</head><body><div><b>v</b></div><script>x()</script></body></html>`) || len(out.Tree.Statics) != 2 || out.Tree.Statics[0] != "<b>" {
			t.Errorf("%s: the page is %s, the live part %q", head, page.String(), out.Tree.Statics)
		}
	}
}

// TestTitleRunsNoLoop: an update runs of the <head> only what the title needs.
func TestTitleRunsNoLoop(t *testing.T) {
	calls := 0
	funcs := template.FuncMap{"count": func(s string) string { calls++; return s }}
	p, err := Parse(`<html><head>{{range $l := .L}}<link href="{{count $l}}">{{end}}<title>{{.V}}</title></head><body>{{.V}}</body></html>`, funcs)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Update(dataOf(map[string]any{"V": "v", "L": []string{"a", "b"}}), nil, false)
	if err != nil || out.Title == nil || *out.Title != "v" || calls != 0 {
		t.Errorf("the title is %v, and the loop called its function %d times: %v", out.Title, calls, err)
	}
}

// TestStaticPageHasNoTree: a page with no live part gives an error for an
// update, and not an empty tree.
func TestStaticPageHasNoTree(t *testing.T) {
	p, err := Compile("p", nil, []Source{{Name: "p", Text: "<p>{{.}}</p>"}}, Options{Static: true})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := p.Update(dataOf("v"), nil, false); err == nil {
		t.Errorf("got the tree %v and no error", out.Tree)
	}
}

func TestTitle(t *testing.T) {
	for _, c := range []struct{ name, head, want string }{
		{"no action", `<title>a</title>`, "none"},
		{"action", `<title>a {{.V}}</title>`, "a v"},
		{"empty start", `<title>{{.V}}</title>`, "v"},
		{"attribute", `<title lang="x">{{.V}} b</title>`, "v b"},
		{"variable", `{{$x := .V}}<title>{{$x}}</title>`, "v"},
		{"variable that changes", `{{$x := "a"}}{{if .V}}{{$x = .V}}{{end}}<title>{{$x}}</title>`, "v"},
		{"in an if", `{{if .V}}<title>{{.V}}</title>{{else}}<title>none</title>{{end}}`, "v"},
		{"in a with", `{{with .V}}<title>{{.}}</title>{{end}}`, "v"},
		{"else with no action", `{{if not .V}}<title>{{.V}}</title>{{else}}<title>Static</title>{{end}}`, "Static"},
		{"two ifs", `{{if not .V}}<title>{{.V}} admin</title>{{end}}{{if .V}}<title>{{.V}}</title>{{end}}`, "v"},
		{"action in the tag", `<title lang="{{.H}}">{{.V}}</title>`, "v"},
		{"tag in an if", `{{if .V}}<title>A {{else}}<title>B {{end}}{{.V}}</title>`, "A v"},
		{"script before it", `<script>var t = "<title>{{.H}}</title>"</script><title>{{.V}}</title>`, "v"},
		{"script with no action before it", `<script>var t = "<title>x</title>"</script><title>{{.V}}</title>`, "v"},
		{"bracket in an attribute", `<title data-x="a>b">{{.V}}</title>`, "v"},
		{"in one action with <html>", `</head>{{with .}}<html><head><title>{{.V}}</title></head>{{end}}<head>`, "v"},
		{"no title now", `{{if not .V}}<title>x</title>{{end}}`, ""},
		{"text after it", `<title>{{.V}}</title><style>a{}</style>{{.V}}`, "v"},
		{"entities", `<title>&lt;{{.H}}</title>`, "<<i>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tmpl, err := Parse(`<html><head>`+c.head+`</head><body><p>{{.V}}</p></body></html>`, nil)
			if err != nil {
				t.Fatal(err)
			}
			data := map[string]any{"V": "v", "H": "<i>"}
			first, err := tmpl.first(&strings.Builder{}, dataOf(data))
			if err != nil {
				t.Fatal(err)
			}
			update, err := tmpl.Update(dataOf(data), nil, true)
			if err != nil {
				t.Fatal(err)
			}
			for _, title := range []*string{first.Title, update.Title} {
				got := "none"
				if title != nil {
					got = *title
				}
				if got != c.want {
					t.Errorf("title %q, want %q", got, c.want)
				}
			}
			if update.HTML != "<p>v</p>" {
				t.Errorf("live part %q", update.HTML)
			}
			a, _ := json.Marshal(first.Tree)
			b, _ := json.Marshal(update.Tree)
			if string(a) != string(b) {
				t.Errorf("the first tree is %s, and the update has %s", a, b)
			}
		})
	}
}

// A called template with other data gets a {{with}}, so it cannot leave a tag open.
func TestOpenTagInPart(t *testing.T) {
	_, err := Parse("{{define \"a\"}}<a href=\"{{end}}\n{{template \"a\" .S}}x\">{{.S}}</a>", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "temp:2: ") || !strings.Contains(err.Error(), "different contexts") {
		t.Fatalf("got %v", err)
	}
}
