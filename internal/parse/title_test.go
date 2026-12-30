package parse

import (
	"strings"
	"testing"
)

// FuzzPlainTitle: the short way gives the same title as the tokenizer.
func FuzzPlainTitle(f *testing.F) {
	for _, s := range []string{"", "Board", " a\r\n b ", "A &amp; B", "&#39;x&#x27;", "&notin &amp", "&#0;&#13;&#128;", "a<b", "</title><title>x", "\xff"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		page := "<title>" + s + "</title>"
		got, ok := plainTitle(page)
		if !ok {
			if !strings.ContainsAny(s, "<\x00") {
				t.Fatalf("%q takes the long way", page)
			}
			return
		}
		_, _, _, want := findTag(page, "title")
		if a, b := strings.Join(strings.Fields(got), " "), strings.Join(strings.Fields(want), " "); a != b {
			t.Errorf("%q gives %q, and the tokenizer %q", page, a, b)
		}
	})
}
