package livetemplate

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestReplacedAttributesWarn(t *testing.T) {
	logs := quietLogs(t)
	files := fstest.MapFS{
		"page.tmpl": {Data: []byte("<form LVT-Form:Action=\"save\">\n{{template \"field\" .}}\n</form>")},
		"part.tmpl": {Data: []byte("{{define \"field\"}}\n<input name=a\n  lvt-debounce=500><i lvt-mod:debounce=\"5\" data-lvt-debounce=1>lvt-debounce</i>{{end}}")},
	}
	if _, err := New("page", WithParseFS(files, "page.tmpl", "part.tmpl")); err != nil {
		t.Fatal(err)
	}
	got := logs.String()
	for _, want := range []string{
		`attribute=lvt-form:action place=page.tmpl:1 use="the name of the submit button or of the form"`,
		`attribute=lvt-debounce place=part.tmpl:3 use=lvt-mod:debounce`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in the log, got %q", want, got)
		}
	}
	if n := strings.Count(got, "level=WARN"); n != 2 {
		t.Errorf("%d warnings, want 2: %s", n, got)
	}
}
