package livetemplate

import (
	"bytes"
	"fmt"
	"html/template"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// liveRow is one page of TestEscapeParityLive. body is the part of page that
// the wrapper holds, and so what the client shows from the tree.
type liveRow struct {
	name, page, body string
}

func fragmentRow(name, src string) liveRow { return liveRow{name: name, page: src, body: src} }

// breakFirst is a list whose second row stops the loop, and no row has text.
const breakFirst = `{{range .L}}{{if eq . "stop"}}{{break}}{{end}}{{end}}`

var liveRows = []liveRow{
	fragmentRow("href", `<a href="{{.V}}">x</a>`),
	fragmentRow("onclick", `<button onclick="f('{{.V}}')">x</button>`),
	fragmentRow("unquoted", `<div title={{.V}}>x</div>`),
	fragmentRow("text", `<p>{{.V}}</p>`),
	fragmentRow("srcset", `<img srcset="{{.V}}">`),
	fragmentRow("style attribute", `<p style="color: {{.V}}">x</p>`),
	fragmentRow("attribute name", `<p {{.V}}="1">x</p>`),
	fragmentRow("script value", `<script>var a = {{.V}};</script>`),
	fragmentRow("js template literal", "<script>var a = `{{.V}}`;</script>"),
	fragmentRow("js string", `<script>var a = "{{.V}}", b = '{{.V}}';</script>`),
	fragmentRow("js regexp", `<script>var a = /{{.V}}/;</script>`),
	fragmentRow("js comment", "<script>/* {{.V}} */ var a = 1;// {{.V}}\n</script>"),
	fragmentRow("css string and url", `<style>p { content: "{{.V}}"; background: url("{{.V}}") }</style>`),
	fragmentRow("single quotes", `<p title='{{.V}}'>x</p>`),
	fragmentRow("path and query", `<a href="/p/{{.V}}?q={{.V}}#{{.V}}">x</a>`),
	fragmentRow("unquoted onclick", `<button onclick={{.V}}>x</button>`),
	fragmentRow("srcdoc", `<iframe srcdoc="{{.V}}"></iframe>`),
	fragmentRow("html function", `<a href="{{.V | html}}">x</a>`),
	fragmentRow("textarea", `<textarea>{{.V}}</textarea>`),
	fragmentRow("meta refresh", `<meta http-equiv="refresh" content="0; url={{.V}}">`),
	fragmentRow("printf", `<a href="{{printf "%s" .V}}">{{print .V}}</a>`),
	fragmentRow("if and with", `{{if .V}}<a href="{{.V}}">x</a>{{end}}{{with .V}}<p title="{{.}}">{{.}}</p>{{end}}`),
	{name: "full document",
		page: "<!DOCTYPE html><html><head><title>t</title></head><body><script>/* c */ var a = {{.V}};</script><a href=\"{{.V}}\">x</a></body></html>",
		body: `<script>/* c */ var a = {{.V}};</script><a href="{{.V}}">x</a>`},
	{name: "composed",
		page: `{{define "l"}}<a href="{{.}}">l</a>{{end}}<div>{{template "l" .V}}</div>`,
		body: `<div>{{with .V}}<a href="{{.}}">l</a>{{end}}</div>`},
	{name: "recursive in attribute",
		page: `{{define "r"}}{{if .N}}{{.V}}-{{template "r" .N}}{{end}}{{end}}<p title="{{template "r" .}}">x</p>`,
		body: `{{define "r"}}{{if .N}}{{.V}}-{{template "r" .N}}{{end}}{{end}}<p title="{{template "r" .}}">x</p>`},

	fragmentRow("after-break-textarea", breakFirst+`<textarea>{{.V}}</textarea>`),
	fragmentRow("after-break-script", breakFirst+`<script>var a = {{.V}}; if (a < 1 && a > 2) {}</script><p>{{.V}}</p>`),
	fragmentRow("after-break-style", breakFirst+`<style>p > b { color: {{.V}} }</style><p>{{.V}}</p>`),
	fragmentRow("after-break-svg-style", breakFirst+`<svg><style>&lt;img src=x onerror=alert(1)&gt; {{.V}}</style></svg>`),
	fragmentRow("after-break-noscript", breakFirst+`<noscript>{{.V}}</noscript>`),
	fragmentRow("after-break-xmp", breakFirst+`<xmp>{{.V}}</xmp>`),
	fragmentRow("after-break-iframe", breakFirst+`<iframe>{{.V}}</iframe>`),
}

var liveValues = []any{
	"javascript:alert(1)",
	`<img src=x onerror=alert(1)>`,
	`');alert(1);//`,
	`x onclick=alert(1)`,
	template.URL(`<img src=x onerror=alert(1)>`),
	template.HTML(`<img src=x onerror=alert(1)>`),
	template.CSS(`&lt;img src=x onerror=alert(1)&gt;`),
	`</textarea><img src=x onerror=alert(1)>`,
	template.JS(`alert("1")`),
	template.JSStr(`a\x22b`),
	template.HTMLAttr(`onclick="alert(1)"`),
	template.Srcset(`a.png 1x, b.png 2x`),
	parityStringer{`"b"`},
	nil,
	42,
}

func liveData(v any) map[string]any {
	return map[string]any{
		"V": v,
		"N": map[string]any{"V": v, "N": map[string]any{"V": "end", "N": nil}},
		"L": []any{"a", "stop", "b"},
	}
}

// mergeWire applies an update to the tree the client holds: a node that comes
// with statics replaces the old one, else its slots replace the old slots.
func mergeWire(old, update map[string]any) map[string]any {
	if _, ok := update["s"]; ok || old == nil {
		return update
	}
	out := make(map[string]any, len(old))
	for k, v := range old {
		out[k] = v
	}
	for k, v := range update {
		if m, ok := v.(map[string]any); ok {
			if om, ok := out[k].(map[string]any); ok {
				out[k] = mergeWire(om, m)
				continue
			}
		}
		out[k] = v
	}
	return out
}

func wireHTML(t *testing.T, n map[string]any) string {
	t.Helper()
	var b strings.Builder
	if err := writeTree(&b, n, nil); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func renderWire(t *testing.T, page *Page, data any) map[string]any {
	t.Helper()
	tree, err := changesTo(page, data)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func stdlibPage(t *testing.T, src string, data any) string {
	t.Helper()
	var buf bytes.Buffer
	if err := template.Must(template.New("page").Parse(src)).Execute(&buf, data); err != nil {
		t.Fatalf("html/template Execute: %v", err)
	}
	return buf.String()
}

func newLiveTemplate(t *testing.T, page string) *Template {
	t.Helper()
	tmpl, err := New("live", WithParseText(page))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return tmpl
}

// TestEscapeParityLive: what the client shows on connect, and after an update,
// is what html/template writes on the first page. TestParityTable has the lists, because they need the client.
func TestEscapeParityLive(t *testing.T) {
	for _, row := range liveRows {
		master := newLiveTemplate(t, row.page)
		for _, v := range liveValues {
			want := stdlibPage(t, row.body, liveData(v))

			connect := master.NewPage()
			if got := wireHTML(t, renderWire(t, connect, liveData(v))); got != want {
				t.Errorf("%s connect with %T %q\n page:   %s\n client: %s", row.name, v, fmt.Sprint(v), want, got)
			}

			update := master.NewPage()
			tree := renderWire(t, update, liveData("ok"))
			tree = mergeWire(tree, renderWire(t, update, liveData(v)))
			if got := wireHTML(t, tree); got != want {
				t.Errorf("%s update with %T %q\n page:   %s\n client: %s", row.name, v, fmt.Sprint(v), want, got)
			}
		}
	}
}

// TestEscapeParityLiveTags: the attributes of <html> and <body> in a message are
// those that the browser reads on the first page.
func TestEscapeParityLiveTags(t *testing.T) {
	const page = `<!DOCTYPE html><html lang="{{.V}}" data-a='{{.V}}' data-b={{.V}}><head></head><body {{.V}} onload="f({{.V}})" style="color: {{.V}}" title="&amp;{{.V}}"><p>x</p></body></html>`
	master := newLiveTemplate(t, page)
	for _, v := range append([]any{`a"b&amp;c`}, liveValues...) {
		doc, err := html.Parse(strings.NewReader(stdlibPage(t, page, liveData(v))))
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]map[string]string{}
		for n := range doc.Descendants() {
			if n.Data == "html" || n.Data == "body" {
				want[n.Data] = map[string]string{}
				for _, a := range n.Attr {
					want[n.Data][a.Key] = a.Val
				}
			}
		}
		update := master.NewPage()
		got := map[string]map[string]string{"html": {}, "body": {}}
		for _, v := range []any{"ok", v} {
			message, err := sendTo(update, liveData(v))
			if err != nil {
				t.Fatal(err)
			}
			for tag, attributes := range message.Tags {
				for name, value := range attributes {
					if value == nil {
						delete(got[tag], name)
					} else {
						got[tag][name] = *value
					}
				}
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%T %q\n page:   %q\n client: %q", v, fmt.Sprint(v), want, got)
		}
	}
}

// TestEscapeParityLiveHref: the update for a javascript: link is html/template's
// #ZgotmplZ, on connect and on update.
func TestEscapeParityLiveHref(t *testing.T) {
	master := newLiveTemplate(t, `<a href="{{.V}}">x</a>`)
	connect := master.NewPage()
	if got := renderWire(t, connect, liveData("javascript:alert(1)"))["0"]; got != "#ZgotmplZ" {
		t.Errorf("connect slot %q, want #ZgotmplZ", got)
	}
	update := master.NewPage()
	renderWire(t, update, liveData("/ok"))
	if got := renderWire(t, update, liveData("javascript:alert(1)"))["0"]; got != "#ZgotmplZ" {
		t.Errorf("update slot %q, want #ZgotmplZ", got)
	}
}
