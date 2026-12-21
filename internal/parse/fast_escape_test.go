package parse

import (
	"html/template"
	"math"
	"strings"
	"testing"
)

// fastEscaperOracles pairs each of core's fast escapers with the html/template
// func that it stands for, for a plain string.
func fastEscaperOracles(t testing.TB) []struct {
	name   string
	fast   func(string) string
	stdlib func(string) string
} {
	table, err := stdlibEscapers()
	if err != nil {
		t.Fatal(err)
	}
	call := func(name string) func(string) string {
		return func(s string) string { return table[name](s) }
	}
	out := []struct {
		name   string
		fast   func(string) string
		stdlib func(string) string
	}{
		{"key attrescaper", escapeHTMLKeepPlus, func(s string) string {
			return strings.ReplaceAll(table["_html_template_attrescaper"](s), "&#43;", "+")
		}},
	}
	for name, fast := range plainEscapers {
		out = append(out, struct {
			name   string
			fast   func(string) string
			stdlib func(string) string
		}{name, fast, call(name)})
	}
	return out
}

func FuzzFastEscaperParity(f *testing.F) {
	for _, s := range []string{"", "plain", "a+b", `<a href="x">'&'</a>`, "\x00", "\t\n\v\f\r =`", "\ufdd0\ufdef\ufff0\uffff\ufffd", "\xff\xfe", "é中\U0001F600", "&#43;", "a\xedb"} {
		f.Add(s)
	}
	oracles := fastEscaperOracles(f)
	f.Fuzz(func(t *testing.T, s string) {
		for _, o := range oracles {
			if got, want := o.fast(s), o.stdlib(s); got != want {
				t.Errorf("%s(%q) = %q, html/template gives %q", o.name, s, got, want)
			}
		}
	})
}

func TestFastEscaperNoAlloc(t *testing.T) {
	for _, o := range fastEscaperOracles(t) {
		s := "a plain value, é中, with nothing to escape"
		if o.name == "_html_template_nospaceescaper" {
			s = "a-plain-value-é中"
		}
		if n := testing.AllocsPerRun(100, func() { _ = o.fast(s) }); n != 0 {
			t.Errorf("%s allocates %v times for %q", o.name, n, s)
		}
		if got := o.fast(s); got != o.stdlib(s) {
			t.Errorf("%s(%q) = %q, html/template gives %q", o.name, s, got, o.stdlib(s))
		}
	}
}

// TestPlainSlotNoAlloc: a slot whose value is a plain string that needs no
// escaping costs no allocation in the escaper.
func TestPlainSlotNoAlloc(t *testing.T) {
	tmpl, err := Parse(`<p title="{{.A}}">{{.B}}</p><p title={{.C}}>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	var v any = "plain"
	for node, slot := range tmpl.eval.slots {
		if slot.plain == nil {
			t.Fatalf("%s has no fast escaper", node)
		}
		if n := testing.AllocsPerRun(100, func() { _ = slot.escape(v) }); n != 0 {
			t.Errorf("%s allocates %v times", node, n)
		}
	}
}

// TestPlainSlotScalars: nil, an int, an int64, a bool or a float in a slot
// with a fast escaper gives html/template's bytes, and a small int costs no
// allocation.
func TestPlainSlotScalars(t *testing.T) {
	table, err := stdlibEscapers()
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := Parse(`<p title="{{.A}}">{{.B}}</p><p title={{.C}}>{{range .L}}<i data-key="{{.}}"></i>{{end}}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	values := []any{nil, 0, -1, 7, math.MaxInt, math.MinInt, int64(math.MinInt64), int64(math.MaxInt64), true, false,
		0.0, math.Copysign(0, -1), 3.0, -2.5, 1e6, 1e21, 1e-7, 123456789.125, math.MaxFloat64, math.SmallestNonzeroFloat64,
		math.Inf(1), math.Inf(-1), math.NaN(), float32(0.1), float32(1e10), float32(math.Inf(1)),
		template.HTML(`<b class="x">a & b</b>`), template.HTML(""), template.HTMLAttr(`a="b"`), template.URL("javascript:x")}
	for node, slot := range tmpl.eval.slots {
		if slot.plain == nil {
			t.Fatalf("%s has no fast escaper", node)
		}
		name := escaperIdent(node.Pipe.Cmds[len(node.Pipe.Cmds)-1])
		for _, v := range values {
			want := table[name](v)
			if slot.key {
				want = strings.ReplaceAll(want, "&#43;", "+")
			}
			if got := slot.escape(v); got != want {
				t.Errorf("%s with %T %v gives %q, html/template gives %q", node, v, v, got, want)
			}
		}
		var small any = 42
		if n := testing.AllocsPerRun(100, func() { _ = slot.escape(small) }); n != 0 {
			t.Errorf("%s allocates %v times for an int", node, n)
		}
		if slot.html {
			var markup any = template.HTML("<b>x</b>")
			if n := testing.AllocsPerRun(100, func() { _ = slot.escape(markup) }); n != 0 {
				t.Errorf("%s allocates %v times for a template.HTML", node, n)
			}
		}
	}
}
