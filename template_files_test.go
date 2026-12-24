package livetemplate

import (
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func pageOf(t *testing.T, opts ...Option) string {
	t.Helper()
	tmpl, err := New("page", append(opts, WithStaticPage())...)
	if err != nil {
		t.Fatal(err)
	}
	return renderNormalized(t, tmpl, map[string]string{"X": "x"})
}

func word(s string) template.FuncMap {
	return template.FuncMap{"word": func() string { return s }}
}

// TestWithFuncs: the functions of all calls add up, in any order of the options,
// and also for a page that New finds itself.
func TestWithFuncs(t *testing.T) {
	const text = `{{word}} {{up .X}}`
	up := WithFuncs(template.FuncMap{"up": strings.ToUpper})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "found.tmpl"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, opts := range map[string][]Option{
		"functions first": {up, WithFuncs(word("app")), WithParseText(text)},
		"text first":      {WithParseText(text), WithFuncs(word("app")), up},
		"the last wins":   {WithFuncs(word("old")), up, WithFuncs(word("app")), WithParseText(text)},
		"a found file":    {WithTemplateBaseDir(dir), up, WithFuncs(word("app"))},
	} {
		t.Run(name, func(t *testing.T) {
			if got := pageOf(t, opts...); got != "app X" {
				t.Errorf("the page is %q", got)
			}
		})
	}
}

// TestFuncsWithOneName: a function of the app replaces one of a component and one
// of the framework, and the maps that the caller gave do not change.
func TestFuncsWithOneName(t *testing.T) {
	set := componentSet()
	set.Funcs = template.FuncMap{"word": func() string { return "component" }, "lvtClientStyleURL": func() string { return "component" }}
	const text = `{{word}} {{lvtClientStyleURL}}`
	if got, want := pageOf(t, WithComponentTemplates(set), WithParseText(text)), "component "+ClientStyleURL; got != want {
		t.Errorf("without functions of the app the page is %q, want %q", got, want)
	}
	app := word("app")
	own := WithFuncs(template.FuncMap{"lvtClientStyleURL": func() string { return "own" }})
	if got := pageOf(t, WithFuncs(app), own, WithComponentTemplates(set), WithParseText(text)); got != "app own" {
		t.Errorf("the page is %q", got)
	}
	if len(app) != 1 || len(set.Funcs) != 2 {
		t.Errorf("New changed a map of the caller: %d and %d functions", len(app), len(set.Funcs))
	}
}

// TestWithParseText: the text is the page, and it can call a component. New reads
// no other file.
func TestWithParseText(t *testing.T) {
	if got := pageOf(t, WithParseText(`{{template "test:button:v1"}}`), WithComponentTemplates(componentSet())); !strings.Contains(got, "Click me") {
		t.Errorf("the page has no component: %q", got)
	}
	if got := pageOf(t, WithParseText("")); got != "" {
		t.Errorf("the page of an empty text is %q", got)
	}
}

// TestOneSourceOfThePage: New stops if the app gives the page in two ways.
func TestOneSourceOfThePage(t *testing.T) {
	text := WithParseText("<p></p>")
	files := WithParseFiles("testdata/simple.html")
	fsys := WithParseFS(fstest.MapFS{"page.tmpl": {Data: []byte("<p></p>")}}, "page.tmpl")
	for _, c := range []struct {
		a, b Option
		want string
	}{
		{text, files, "WithParseText cannot be used with"},
		{text, fsys, "WithParseText cannot be used with"},
		{files, fsys, "WithParseFS cannot be used with"},
	} {
		for _, opts := range [][]Option{{c.a, c.b}, {c.b, c.a}} {
			if _, err := New("page", opts...); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("New gives %v, want %q", err, c.want)
			}
		}
	}
}

// TestFirstFileIsThePage: a component library does not change which of two page
// files is the page.
func TestFirstFileIsThePage(t *testing.T) {
	button := `{{template "test:button:v1"}}`
	for _, files := range []fstest.MapFS{
		{"a.tmpl": {Data: []byte("<p>first</p>")}, "b.tmpl": {Data: []byte("<p>last</p>")}},
		{"a.tmpl": {Data: []byte("<p>first</p>" + button)}, "b.tmpl": {Data: []byte("<p>last</p>" + button)}},
	} {
		if got := pageOf(t, WithParseFS(files, "*.tmpl"), WithComponentTemplates(componentSet())); !strings.Contains(got, "first") {
			t.Errorf("the page is %q", got)
		}
	}
}

// TestNewWithoutName: the template gets the name of its first file. A text has none.
func TestNewWithoutName(t *testing.T) {
	for want, opt := range map[string]Option{
		"simple.html": WithParseFiles("testdata/simple.html"),
		"page.tmpl":   WithParseFS(fstest.MapFS{"views/page.tmpl": {Data: []byte("<p></p>")}}, "views/*"),
		"":            WithParseText("<p></p>"),
	} {
		if tmpl := Must(New("", opt)); tmpl.name != want {
			t.Errorf("the name is %q, want %q", tmpl.name, want)
		}
	}
}
