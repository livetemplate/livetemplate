package parse

import (
	"encoding/json"
	"fmt"
	"html/template"
	"reflect"
	"sort"
	"strings"
	"testing"
	"text/template/parse"
)

type escapeStringer struct{ s string }

func (e escapeStringer) String() string { return e.s }

type namedString string

// escapeParityValues are the values each place of the matrix runs with: plain
// strings that try to break out, every typed value of html/template, and values
// that are not a plain string.
func escapeParityValues() []any {
	ptr := `"><img src=x onerror=alert(1)>`
	return []any{
		"ok",
		"",
		"a+b c=d",
		"javascript:alert(1)",
		`"><img src=x onerror=alert(1)>`,
		`');alert(1);//`,
		"</script><img src=x onerror=alert(1)>",
		"x onclick=alert(1)",
		"\x00\ufdd0\xff",
		template.URL("javascript:alert(1)"),
		template.URL("https://example.com/?a=1&b=2"),
		template.URL("<img src=x onerror=alert(1)>"),
		template.JS("alert(1)"),
		template.JSStr(`a'b</script>`),
		template.CSS("color: red; background: url(x)"),
		template.HTMLAttr(`onclick="alert(1)"`),
		template.HTML(`<b onmouseover="alert(1)">b</b>`),
		template.Srcset("/a.png 1x, /b.png 2x"),
		42,
		3.5,
		nil,
		escapeStringer{"<s>"},
		namedString("<n>"),
		&ptr,
	}
}

// escapeParityPlaces are the places of the Contract matrix, each a template
// whose {{.V}} html/template escapes with the named chain. Key attributes are
// left out: their slots keep '+' (see TestEscapeKeySlotKeepsPlus).
var escapeParityPlaces = []struct{ name, src string }{
	{"text", `<p>{{.V}}</p>`},
	{"quoted attribute", `<p title="{{.V}}">x</p>`},
	{"single-quoted attribute", `<p title='{{.V}}'>x</p>`},
	{"unquoted attribute", `<p title={{.V}}>x</p>`},
	{"href", `<a href="{{.V}}">x</a>`},
	{"href path", `<a href="/p/{{.V}}">x</a>`},
	{"url query", `<a href="/s?q={{.V}}">x</a>`},
	{"onclick string", `<button onclick="f('{{.V}}')">b</button>`},
	{"script value", `<script>var a = {{.V}};</script>`},
	{"script string", `<script>var a = "{{.V}}";</script>`},
	{"js template literal", "<script>var a = `x{{.V}}y${ {{.V}} }`;</script>"},
	{"style attribute", `<p style="color: {{.V}}">x</p>`},
	{"style element", `<style>p { color: {{.V}} }</style>`},
	{"srcset", `<img srcset="{{.V}}">`},
	{"attribute name", `<p {{.V}}="1">x</p>`},
	{"textarea", `<textarea>{{.V}}</textarea>`},
	{"title", `<title>{{.V}}</title>`},
	{"js comment", `<script>/* {{.V}} */ var a = 1;</script>`},
	{"js line comment", "<script>// {{.V}}\nvar a = 1;</script>"},
	{"css string in style", `<style>p { font-family: "{{.V}}" }</style>`},
	{"css url in style", `<style>p { background: url({{.V}}) }</style>`},
	{"css url in attribute", `<p style="background: url('{{.V}}')">x</p>`},
	{"js regexp", `<script>var r = /{{.V}}/;</script>`},
	{"unquoted onclick", `<button onclick={{.V}}>b</button>`},
	{"srcdoc", `<iframe srcdoc="{{.V}}"></iframe>`},
	{"meta refresh content", `<meta http-equiv="refresh" content="{{.V}}">`},
	{"meta refresh url", `<meta http-equiv="refresh" content="0; url={{.V}}">`},
	{"print in href", `<a href="{{print .V}}">x</a>`},
	{"printf in text", `<p>{{printf "%v" .V}}</p>`},
	{"printf in onclick", `<button onclick="f({{printf "%v" .V}})">b</button>`},
	{"html func in href", `<a href="{{html .V}}">x</a>`},
	{"html pipe in href", `<a href="{{.V | html}}">x</a>`},
	{"urlquery pipe in text", `<p>{{.V | urlquery}}</p>`},
	{"template in text", `{{define "l"}}<a href="{{.}}">{{.}}</a>{{end}}<p>{{template "l" .V}}</p>`},
	{"template in attribute", `{{define "u"}}{{.}}{{end}}<a href="{{template "u" .V}}">x</a>`},
	{"template in text and attribute", `{{define "b"}}{{.}}{{end}}<p title="{{template "b" .V}}">{{template "b" .V}}</p>`},
	{"if branches", `{{if .B}}<a href="{{.V}}">{{else}}<a title="{{.V}}">{{end}}x</a>`},
	{"else branch", `{{if not .B}}<a href="{{.V}}">{{else}}<a title="{{.V}}">{{end}}x</a>`},
	{"with", `{{with .V}}<a href="{{.}}">{{.}}</a>{{else}}<p>none</p>{{end}}`},
	{"variable", `{{$u := .V}}<a href="{{$u}}">{{$u}}</a>`},
	{"range", `<ul>{{range .L}}<li title="{{.}}"><a href="{{.}}">{{.}}</a></li>{{end}}</ul>`},
}

// treeHTML writes a tree as the client would: statics around the slots, and
// each range item in the range's statics. Dynamics are not escaped again.
func treeHTML(n *TreeNode) string {
	var b strings.Builder
	writeTreeHTML(&b, n)
	return b.String()
}

func writeTreeHTML(b *strings.Builder, n *TreeNode) {
	if n.Range != nil {
		for _, item := range n.Range.Items {
			it := item.(*TreeNode)
			writeTreeHTML(b, &TreeNode{Statics: n.Range.Statics, Dynamics: it.Dynamics})
		}
		return
	}
	for i, s := range n.Statics {
		b.WriteString(s)
		if i >= len(n.Statics)-1 || i >= len(n.Dynamics) {
			continue
		}
		switch d := n.Dynamics[i].(type) {
		case nil:
		case string:
			b.WriteString(d)
		case *TreeNode:
			writeTreeHTML(b, d)
		default:
			fmt.Fprint(b, d)
		}
	}
}

func lvtTreeHTML(t *testing.T, src string, data any) string {
	t.Helper()
	tmpl, err := Parse(src, nil)
	if err != nil {
		t.Fatalf("Parse(%q): %v", src, err)
	}
	tree, err := BuildTree(tmpl, data, &Context{IncludeStatics: true})
	if err != nil {
		t.Fatalf("BuildTree(%q): %v", src, err)
	}
	return treeHTML(tree)
}

// TestEscapeParity: every place times every value gives the bytes that
// html/template Execute gives, and the matrix uses all 16 escapers.
func TestEscapeParity(t *testing.T) {
	used := map[string]bool{}
	for _, place := range escapeParityPlaces {
		tmpl, err := Parse(place.src, nil)
		if err != nil {
			t.Fatalf("%s: Parse: %v", place.name, err)
		}
		collectEscapers(tmpl, used)
		for _, v := range escapeParityValues() {
			data := map[string]any{"V": v, "B": true, "L": []any{v, "z"}}
			want := stdlibRender(t, place.src, data, nil)
			if got := lvtTreeHTML(t, place.src, data); got != want {
				t.Errorf("%s with %T %q\n page:   %s\n update: %s", place.name, v, fmt.Sprint(v), want, got)
			}
		}
	}
	for _, name := range escaperNames {
		if strings.HasPrefix(name, escaperPrefix) && !used[name] {
			t.Errorf("no place of the matrix uses %s", name)
		}
	}
}

func collectEscapers(tmpl *Template, used map[string]bool) {
	trees := []*parse.Tree{tmpl.ast}
	for _, tr := range tmpl.eval.templates {
		trees = append(trees, tr)
	}
	for _, tr := range trees {
		var visit func(parse.Node)
		visit = func(n parse.Node) {
			switch n := n.(type) {
			case *parse.ListNode:
				if n != nil {
					for _, c := range n.Nodes {
						visit(c)
					}
				}
			case *parse.ActionNode:
				for _, cmd := range n.Pipe.Cmds {
					if name := escaperIdent(cmd); name != "" {
						used[name] = true
					}
				}
			case *parse.IfNode:
				visit(n.List)
				visit(n.ElseList)
			case *parse.RangeNode:
				visit(n.List)
				visit(n.ElseList)
			case *parse.WithNode:
				visit(n.List)
				visit(n.ElseList)
			}
		}
		visit(tr.Root)
	}
}

// TestEscapeParityUserFuncs: a user func runs once per slot, before the
// escapers, and its typed result is escaped for the context.
func TestEscapeParityUserFuncs(t *testing.T) {
	calls := 0
	funcs := template.FuncMap{
		"link": func(s string) template.URL { calls++; return template.URL(s) },
		"up":   strings.ToUpper,
	}
	src := `<a href="{{link .V}}">{{link .V}}</a><p title="{{.V | up}}">{{up .V}}</p>`
	data := map[string]any{"V": "javascript:alert(1)<b>"}
	want := stdlibRender(t, src, data, funcs)
	calls = 0
	tmpl, err := Parse(src, funcs)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("Parse ran a user func %d times", calls)
	}
	tree, err := BuildTree(tmpl, data, &Context{IncludeStatics: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := treeHTML(tree); got != want {
		t.Errorf("page:   %s\nupdate: %s", want, got)
	}
	if calls != 2 {
		t.Errorf("link ran %d times in one build, want 2", calls)
	}
}

func TestEscaperFuncsPresent(t *testing.T) {
	table, err := stdlibEscapers()
	if err != nil {
		t.Fatalf("html/template escapers: %v", err)
	}
	if len(escaperNames) != 17 {
		t.Fatalf("want 16 escapers and _eval_args_, have %d names", len(escaperNames))
	}
	for _, name := range escaperNames {
		f, ok := table[name]
		if !ok || f == nil {
			t.Errorf("%s missing", name)
			continue
		}
		if reflect.TypeOf(f) != reflect.TypeOf((func(...any) string)(nil)) {
			t.Errorf("%s is a %T", name, f)
		}
	}
	var got []string
	for name := range table {
		got = append(got, name)
	}
	sort.Strings(got)
	want := append([]string(nil), escaperNames...)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("html/template has escapers %v, want %v", got, want)
	}
}

func TestEscaperMissingFailsParse(t *testing.T) {
	restore, err := WithoutEscaper("_html_template_urlfilter")
	if err != nil {
		t.Fatal(err)
	}
	defer restore()
	if _, err := Parse(`<a href="{{.V}}">x</a>`, nil); err == nil || !strings.Contains(err.Error(), "_html_template_urlfilter") {
		t.Fatalf("Parse with urlfilter missing: err %v, want one that names it", err)
	}
	if _, err := Parse(`<p>{{.V}}</p>`, nil); err != nil {
		t.Fatalf("a template that does not need urlfilter: %v", err)
	}
}

// TestEscapeRecursiveDefineInAttribute: a recursive define that is called only
// in an attribute keeps its unescaped original, which nothing runs; its copy
// for the attribute runs and is escaped.
func TestEscapeRecursiveDefineInAttribute(t *testing.T) {
	src := `{{define "u"}}{{if .Next}}{{template "u" .Next}}{{end}}{{.V}}{{end}}<a href="{{template "u" .}}">x</a>`
	data := map[string]any{"V": "javascript:alert(1)", "Next": map[string]any{"V": "/a", "Next": nil}}
	want := stdlibRender(t, src, data, nil)
	if got := lvtTreeHTML(t, src, data); got != want {
		t.Errorf("page:   %s\nupdate: %s", want, got)
	}
	tmpl, err := Parse(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := tmpl.eval.templates["u"]; ok {
		t.Error("the unescaped original of u is in the registry")
	}
}

// TestEscapeKeySlotKeepsPlus: a row key keeps '+' (decision 10), in every slot
// of the key attribute, and is otherwise escaped as html/template does.
func TestEscapeKeySlotKeepsPlus(t *testing.T) {
	cases := []struct{ src, want string }{
		{`<ul>{{range .L}}<li data-key="{{.}}">{{.}}</li>{{end}}</ul>`, `["a+b\u0026#34;c","a\u0026#43;b\u0026#34;c"]`},
		{`<ul>{{range .L}}<li id="{{.}}">x</li>{{end}}</ul>`, `["a+b\u0026#34;c"]`},
		{`<ul>{{range .L}}<li data-key="row-{{.}}">x</li>{{end}}</ul>`, `["a+b\u0026#34;c"]`},
		{`<ul>{{range .L}}<li data-key="{{.}}-{{.}}" title="{{.}}">x</li>{{end}}</ul>`, `["a+b\u0026#34;c","a+b\u0026#34;c","a\u0026#43;b\u0026#34;c"]`},
		// keys.FindKeyAttr reads only a double-quoted key, so these are not
		// row keys, and their slots are escaped as on the page.
		{`<ul>{{range .L}}<li data-key=row-{{.}} title="{{.}}">x</li>{{end}}</ul>`, `["a\u0026#43;b\u0026#34;c","a\u0026#43;b\u0026#34;c"]`},
		{`<ul>{{range .L}}<li data-key='row-{{.}}' title="{{.}}">x</li>{{end}}</ul>`, `["a\u0026#43;b\u0026#34;c","a\u0026#43;b\u0026#34;c"]`},
	}
	for _, c := range cases {
		tmpl, err := Parse(c.src, nil)
		if err != nil {
			t.Fatal(err)
		}
		tree, err := BuildTree(tmpl, map[string]any{"L": []any{`a+b"c`}}, &Context{IncludeStatics: true})
		if err != nil {
			t.Fatal(err)
		}
		item := tree.Dynamics[0].(*TreeNode).Range.Items[0].(*TreeNode)
		got, _ := json.Marshal(item.Dynamics)
		if string(got) != c.want {
			t.Errorf("%s: slots %s, want %s", c.src, got, c.want)
		}
	}
}
