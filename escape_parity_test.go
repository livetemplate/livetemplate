package livetemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/livetemplate/livetemplate/internal/parse"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// liveRow is one page of TestEscapeParityLive. body is the part of page that
// the wrapper holds, and so what the client shows from the tree. A fallback
// row is served by the HTML fallback, whose HTML is parsed and written again,
// so it is compared with the page as a DOM and not byte for byte.
type liveRow struct {
	name, page, body string
	fallback         bool
}

func fragmentRow(name, src string) liveRow { return liveRow{name: name, page: src, body: src} }

func fallbackRow(name, src string) liveRow {
	return liveRow{name: name, page: src, body: src, fallback: true}
}

// breakFirst makes the update program fail at build time, so the page goes to
// the HTML fallback: it cannot build {{break}}.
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
	fragmentRow("textarea", `<textarea>{{.V}}</textarea>`),
	fragmentRow("meta refresh", `<meta http-equiv="refresh" content="0; url={{.V}}">`),
	fragmentRow("printf", `<a href="{{printf "%s" .V}}">{{print .V}}</a>`),
	fragmentRow("if and with", `{{if .V}}<a href="{{.V}}">x</a>{{end}}{{with .V}}<p title="{{.}}">{{.}}</p>{{end}}`),
	{name: "full document",
		page: "<!DOCTYPE html><html><head><title>t</title></head><body><script>/* c */ var a = {{.V}};</script><a href=\"{{.V}}\">x</a></body></html>",
		body: `<script>/* c */ var a = {{.V}};</script><a href="{{.V}}">x</a>`},
	{name: "composed",
		page: `{{define "l"}}<a href="{{.}}">l</a>{{end}}<div>{{template "l" .V}}</div>`,
		body: `<div><a href="{{.V}}">l</a></div>`},
	{name: "recursive in attribute",
		page: `{{define "r"}}{{if .N}}{{.V}}-{{template "r" .N}}{{end}}{{end}}<p title="{{template "r" .}}">x</p>`,
		body: `{{define "r"}}{{if .N}}{{.V}}-{{template "r" .N}}{{end}}{{end}}<p title="{{template "r" .}}">x</p>`},

	fallbackRow("fallback-break-fragment", `{{range .L}}{{if eq . "stop"}}{{break}}{{end}}<p>{{$.V}}</p>{{end}}`),
	{name: "fallback-break-fulldoc",
		page:     "<!DOCTYPE html><html><head><title>t</title></head><body>{{range .L}}{{if eq . \"stop\"}}{{break}}{{end}}<p>{{$.V}}</p>{{end}}</body></html>",
		body:     `{{range .L}}{{if eq . "stop"}}{{break}}{{end}}<p>{{$.V}}</p>{{end}}`,
		fallback: true},
	fallbackRow("fallback-continue", `{{range .L}}{{if eq . "stop"}}{{continue}}{{end}}<p>{{$.V}}</p>{{end}}`),
	fallbackRow("fallback-textarea", breakFirst+`<textarea>{{.V}}</textarea>`),
	fallbackRow("fallback-script", breakFirst+`<script>var a = {{.V}}; if (a < 1 && a > 2) {}</script><p>{{.V}}</p>`),
	fallbackRow("fallback-style", breakFirst+`<style>p > b { color: {{.V}} }</style><p>{{.V}}</p>`),
	fallbackRow("fallback-svg-style", breakFirst+`<svg><style>&lt;img src=x onerror=alert(1)&gt; {{.V}}</style></svg>`),
	fallbackRow("fallback-noscript", breakFirst+`<noscript>{{.V}}</noscript>`),
	fallbackRow("fallback-xmp", breakFirst+`<xmp>{{.V}}</xmp>`),
	fallbackRow("fallback-iframe", breakFirst+`<iframe>{{.V}}</iframe>`),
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
	statics, ok := n["s"].([]any)
	if !ok {
		t.Fatalf("node without statics: %v", n)
	}
	var b strings.Builder
	for i, s := range statics {
		b.WriteString(s.(string))
		if i == len(statics)-1 {
			break
		}
		switch d := n[strconv.Itoa(i)].(type) {
		case nil:
		case string:
			b.WriteString(d)
		case map[string]any:
			b.WriteString(wireHTML(t, d))
		default:
			t.Fatalf("slot %d holds %T", i, d)
		}
	}
	return b.String()
}

func renderWire(t *testing.T, tmpl *Template, data any) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	if err := tmpl.ExecuteUpdates(&buf, data); err != nil {
		t.Fatalf("ExecuteUpdates: %v", err)
	}
	var tree map[string]any
	if err := json.Unmarshal(buf.Bytes(), &tree); err != nil {
		t.Fatalf("wire %s: %v", buf.String(), err)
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

// captureLogs sends slog to a buffer until the test ends. slog's default is
// global, so a test that uses this must not run in parallel.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &logs
}

func newLiveTemplate(t *testing.T, page string) *Template {
	t.Helper()
	tmpl, err := New("live", WithParseFS(fstest.MapFS{"page.tmpl": &fstest.MapFile{Data: []byte(page)}}, "page.tmpl"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return tmpl
}

// TestEscapeParityLive: what the client shows on connect, and after an update,
// is what html/template writes on the first page. Both run on clones, as
// sessions do. Only the fallback rows go to the HTML fallback.
func TestEscapeParityLive(t *testing.T) {
	logs := captureLogs(t)
	for _, row := range liveRows {
		logs.Reset()
		master := newLiveTemplate(t, row.page)
		same := func(a, b string) bool { return a == b }
		if row.fallback {
			same = func(a, b string) bool { return sameDOM(t, a, b) }
		}
		for _, v := range liveValues {
			want := stdlibPage(t, row.body, liveData(v))

			connect, err := master.Clone()
			if err != nil {
				t.Fatal(err)
			}
			if got := wireHTML(t, renderWire(t, connect, liveData(v))); !same(got, want) {
				t.Errorf("%s connect with %T %q\n page:   %s\n client: %s", row.name, v, fmt.Sprint(v), want, got)
			}

			update, err := master.Clone()
			if err != nil {
				t.Fatal(err)
			}
			tree := renderWire(t, update, liveData("ok"))
			tree = mergeWire(tree, renderWire(t, update, liveData(v)))
			if got := wireHTML(t, tree); !same(got, want) {
				t.Errorf("%s update with %T %q\n page:   %s\n client: %s", row.name, v, fmt.Sprint(v), want, got)
			}
		}
		if fell := strings.Contains(logs.String(), "falling back"); fell != row.fallback {
			t.Errorf("%s: went to the HTML fallback %v, want %v:\n%s", row.name, fell, row.fallback, logs.String())
		}
	}
}

// sameDOM reports whether the client's HTML parses to the same nodes as the
// page's. The page must be one that html.Render can write back, or the rows
// would compare nothing.
func sameDOM(t *testing.T, client, page string) bool {
	t.Helper()
	want, err := normalizeHTML(t, page)
	if err != nil {
		t.Fatalf("the page cannot be written back as HTML: %v\n%s", err, page)
	}
	// The parser can make a tree that cannot be written back, as for an <img>
	// inside <svg><style>. That counts as a different DOM.
	got, err := normalizeHTML(t, client)
	return err == nil && got == want
}

func normalizeHTML(t *testing.T, s string) (string, error) {
	t.Helper()
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(s), body)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	var b strings.Builder
	for _, n := range nodes {
		if err := html.Render(&b, n); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

// TestEscapeParityLiveHref: the update for a javascript: link is html/template's
// #ZgotmplZ, on connect and on update.
func TestEscapeParityLiveHref(t *testing.T) {
	logs := captureLogs(t)
	master := newLiveTemplate(t, `<a href="{{.V}}">x</a>`)
	connect, _ := master.Clone()
	if got := renderWire(t, connect, liveData("javascript:alert(1)"))["0"]; got != "#ZgotmplZ" {
		t.Errorf("connect slot %q, want #ZgotmplZ", got)
	}
	update, _ := master.Clone()
	renderWire(t, update, liveData("/ok"))
	if got := renderWire(t, update, liveData("javascript:alert(1)"))["0"]; got != "#ZgotmplZ" {
		t.Errorf("update slot %q, want #ZgotmplZ", got)
	}
	if strings.Contains(logs.String(), "falling back") {
		t.Errorf("the page went to the HTML fallback:\n%s", logs.String())
	}
}

// TestEscaperMissingFallsBack: when Parse cannot get an escaper, New still
// succeeds. The first Clone builds the program on the master and logs the
// error once, and every render is served by the HTML fallback without parsing
// again.
func TestEscaperMissingFallsBack(t *testing.T) {
	restore, err := parse.WithoutEscaper("_html_template_htmlescaper")
	if err != nil {
		t.Fatal(err)
	}
	defer restore()
	logs := captureLogs(t)

	master := newLiveTemplate(t, `<p>{{.V}}</p>`)
	if _, err := master.Clone(); err != nil {
		t.Fatal(err)
	}
	parseErr := master.cachedParseErr
	if parseErr == nil || !strings.Contains(parseErr.Error(), "_html_template_htmlescaper") {
		t.Fatalf("the master kept Parse error %v, want one that names the escaper", parseErr)
	}
	if n := strings.Count(logs.String(), "falling back"); n != 1 || !strings.Contains(logs.String(), "_html_template_htmlescaper") {
		t.Fatalf("the first Clone logged %d fallback lines, want 1 that names the escaper:\n%s", n, logs.String())
	}
	for s := 0; s < 2; s++ {
		session, err := master.Clone()
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 11; i++ {
			v := fmt.Sprintf("<img src=x onerror=alert(%d)>", i)
			want := stdlibPage(t, `<p>{{.V}}</p>`, liveData(v))
			if got := wireHTML(t, renderWire(t, session, liveData(v))); got != want {
				t.Errorf("session %d render %d: client shows %q, want %q", s, i, got, want)
			}
		}
		if session.cachedParseErr != parseErr || session.cachedParseTemplate != nil {
			t.Errorf("session %d parsed again: error %v, program %p", s, session.cachedParseErr, session.cachedParseTemplate)
		}
	}
	if n := strings.Count(logs.String(), "falling back"); n != 1 {
		t.Errorf("%d fallback lines after New and two sessions, want 1:\n%s", n, logs.String())
	}
}

// TestFuncsRebuildsSharedProgram: Funcs marks the master's update program
// stale. The next Clone builds it again on the master with the new funcs, so
// clones share it, use the new funcs, and never build their own.
func TestFuncsRebuildsSharedProgram(t *testing.T) {
	const page = `<p>{{tag .V}}</p><a href="{{tag .V}}">x</a>`
	master := Must(New("live"))
	master.Funcs(template.FuncMap{"tag": func(s string) string { return "v1:" + s }})
	if _, err := master.Parse(page); err != nil {
		t.Fatal(err)
	}
	if _, err := master.Clone(); err != nil {
		t.Fatal(err)
	}
	before := master.cachedParseTemplate
	if before == nil {
		t.Fatal("Clone did not build the master's update program")
	}
	v2 := template.FuncMap{"tag": func(s string) template.HTML { return template.HTML("<b>v2:" + s + "</b>") }}
	master.Funcs(v2)
	if master.cachedParseTemplate != nil {
		t.Fatal("Funcs kept the update program that was built with the old funcs")
	}
	a, err := master.Clone()
	if err != nil {
		t.Fatal(err)
	}
	program := master.cachedParseTemplate
	if program == nil || program == before {
		t.Fatalf("Clone did not build the update program again: before %p, after %p", before, program)
	}
	b, err := master.Clone()
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := template.Must(template.New("page").Funcs(v2).Parse(page)).Execute(&want, liveData("x")); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*Template{"a": a, "b": b} {
		if got := wireHTML(t, renderWire(t, c, liveData("x"))); got != want.String() {
			t.Errorf("clone %s shows %q, want %q", name, got, want.String())
		}
		if c.cachedParseTemplate != program {
			t.Errorf("clone %s has update program %p, want the master's %p", name, c.cachedParseTemplate, program)
		}
	}
}
