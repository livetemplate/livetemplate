package parse

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/livetemplate/livetemplate/internal/context"
)

type markState struct {
	V    string
	Any  any
	T    bool
	L    []string
	Next *markState
}

// slowWriter is a value that writes one byte at a time.
type slowWriter string

func (s slowWriter) Format(f fmt.State, _ rune) {
	for i := range len(s) {
		_, _ = f.Write([]byte{s[i]})
	}
}

// TestMarkValues has values that are equal to a mark, to a static text beside
// the slot, empty or long, in each kind of slot.
func TestMarkValues(t *testing.T) {
	texts := []string{
		`{{.V}}`, `!{{.V}}!`, `{{.V}}{{.V}}`, `{{.V}}{{if .T}}{{.V}}{{end}}{{.V}}`, `{{if .V}}{{.V}}{{else}}{{.V}}{{end}}{{.V}}`,
		`{{.V}}{{range .L}}{{.}}{{end}}{{.V}}`, `{{range .L}}{{.}}{{range $.L}}{{.}}{{end}}{{end}}`,
		`{{range .L}}{{if .}}{{.}}{{break}}{{end}}{{.}}{{end}}{{.V}}`, `{{range .L}}{{if .}}{{continue}}{{end}}{{.}}{{end}}`,
		`{{with .V}}{{.}}{{else}}{{$.V}}{{end}}`, `{{.V}}{{range .L}}{{else}}{{.V}}{{end}}`,
		`{{define "r"}}{{.V}}{{with .Next}}{{template "r" .}}{{end}}{{.V}}{{end}}{{template "r" .}}{{.V}}`,
		`{{define "r"}}{{.V}}{{with .Next}}{{template "r" .}}{{end}}{{end}}<a title="{{template "r" .}}">{{.V}}</a>`,
		`<a title="{{.V}}" onclick="f({{.V}})">{{.V}}</a>{{.V}}`, `<script>f({{.V}})</script>`, `<style>a { color: {{.V}} }</style>`,
		`{{if .T}}{{block "b" .}}{{.V}}{{end}}{{end}}`, `{{.Any}}{{.V}}{{.Any}}`, `{{range .L}}<li data-key="{{.}}">{{.}}</li>{{end}}`,
	}
	for _, text := range texts {
		p, err := Parse(text, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range []string{"", "!", "!!", "1", "\x00", "<!-- ! -->", strings.Repeat("!", 1<<17)} {
			for _, l := range [][]string{nil, {v}, {v, "", v}} {
				for _, on := range []bool{false, true} {
					for _, value := range []any{v, []byte(v), slowWriter(v), template.HTML(v), errors.New(v), &v, nil, []string{v, v}} {
						if len(v) > 1000 && !strings.Contains(text, "Any") && value != any(v) {
							continue
						}
						d := markState{V: v, Any: value, T: on, L: l, Next: &markState{V: v}}
						want := stdlibRender(t, text, d, nil)
						out, err := p.Update(dataOf(d), nil, true)
						if err != nil {
							t.Fatalf("%s %.20q: %v", text, v, err)
						}
						html := treeHTML(out.Tree)
						if html != want || out.HTML != want {
							t.Fatalf("%s %.20q %T\ntree %.80q\nhtml %.80q\nwant %.80q", text, v, value, html, out.HTML, want)
						}
					}
				}
			}
		}
	}
}

// TestSlotCount changes the number of slots that a body has. The recorder must
// see it, and give no tree.
func TestSlotCount(t *testing.T) {
	d := markState{V: "v", T: true, L: []string{"a", "b"}, Next: &markState{V: "n"}}
	for _, text := range []string{
		`{{.V}}`, `<p>{{.V}}</p>{{if .T}}{{.V}}{{end}}`, `{{range .L}}<i>{{.}}</i>{{end}}`, `{{range .L}}{{range $.L}}{{.}}{{end}}{{end}}`,
		`{{define "r"}}{{.V}}{{with .Next}}{{template "r" .}}{{end}}{{end}}{{template "r" .}}`,
		`{{range .L}}{{if eq . "b"}}{{continue}}{{end}}<i>{{.}}</i>{{end}}`,
	} {
		p, err := Parse(text, nil)
		if err != nil {
			t.Fatal(err)
		}
		shapes := map[*shape]bool{}
		page, err := p.of(reflect.TypeOf(dataOf(d).State)).page()
		if err != nil {
			t.Fatal(err)
		}
		for _, known := range page.texts {
			if known.body != nil {
				shapes[known.body] = true
			}
		}
		tried := 0
		for s := range shapes {
			for _, by := range []int{-1, 1} {
				if s.slots() == 0 || s.list {
					continue // a body that is only a list has the statics of the list
				}
				right := s.statics
				s.statics = append(slices.Clone(right), "")[:len(right)+by]
				out, err := p.Update(dataOf(d), nil, false)
				s.statics = right
				if tried++; err == nil || !strings.Contains(err.Error(), "internal: html/template wrote") || out.Tree != nil {
					t.Errorf("%s: %d slots and not %d: tree %v, error %v", text, s.slots()+by, s.slots(), out.Tree, err)
				}
			}
		}
		if tried == 0 {
			t.Errorf("%s: no body was changed", text)
		}
		if _, err := p.Update(dataOf(d), nil, false); err != nil {
			t.Errorf("%s after the errors: %v", text, err)
		}
	}
}

func TestSkippedRowKeepsKeys(t *testing.T) {
	d := markState{L: []string{"a", "b", "c"}}
	for _, c := range []struct{ name, row, want string }{
		{"continue", `{{if eq . "b"}}{{continue}}{{end}}<li data-key="{{.}}">{{.}}</li>`, "a c"},
		{"space around it", "\n  {{if eq . \"b\"}}{{continue}}{{end}}\n  <li data-key=\"{{.}}\">{{.}}</li>\n", "a c"},
		{"cut space", "\n  {{- if eq . \"b\"}}{{continue}}{{end}}\n  <li data-key=\"{{.}}\">{{.}}</li>\n", "a c"},
		{"variable and break", "\n  {{$x := .}}\n  {{if eq $x \"b\"}}{{break}}{{end}}\n  <li data-key=\"{{.}}\">{{.}}</li>\n", "a"},
		{"two guards", `{{if eq . "a"}}{{continue}}{{end}} {{if eq . "c"}} {{break}} {{end}} <li data-key="{{.}}">{{.}}</li>`, "b"},
		{"in the row", `<li data-key="{{.}}">{{.}}{{if eq . "b"}}</li>{{continue}}{{end}}!</li>`, "a b c"},
		{"an else", `{{if eq . "b"}}{{continue}}{{end}}<li data-key="{{.}}">{{.}}</li>{{else}}<li>none</li>`, "a c"},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := "<ul>{{range .L}}" + c.row + "{{end}}</ul>"
			p, err := Parse(text, nil)
			if err != nil {
				t.Fatal(err)
			}
			out, err := p.Update(dataOf(d), nil, false)
			if err != nil {
				t.Fatal(err)
			}
			list := out.Tree.Dynamics[0].(*TreeNode)
			var keys []string
			for _, r := range list.Range.Items {
				row := r.(*TreeNode)
				key := row.AutoKey
				if key == "" {
					key = fmt.Sprint(row.Dynamics[0])
				}
				keys = append(keys, key)
			}
			if got := strings.Join(keys, " "); got != c.want {
				t.Errorf("the keys are %q, want %q", got, c.want)
			}
			html := treeHTML(out.Tree)
			lines := func(s string) string { return strings.Join(strings.Fields(s), "") }
			if want := stdlibRender(t, text, d, nil); lines(html) != lines(want) {
				t.Errorf("tree %q\nwant %q", html, want)
			}
		})
	}
}

func TestDepthLimit(t *testing.T) {
	const text = `{{define "r"}}{{.V}}{{with .Next}}{{template "r" .}}{{end}}{{end}}`
	nested := func(depth int) *markState {
		s := &markState{V: "x"}
		for range depth - 1 {
			s = &markState{V: "x", Next: s}
		}
		return s
	}
	for _, page := range []string{`{{template "r" .}}`, `<i>{{with .Next}}{{template "r" .}}{{end}}</i>`} {
		for _, limit := range []int{0, 5} {
			p, err := Compile("page", nil, []Source{{Name: "page", Text: text + page}}, Options{MaxDepth: limit, Wrapper: "<div>"})
			if err != nil {
				t.Fatal(err)
			}
			max := limit
			if max == 0 {
				max = defaultMaxDepth
			}
			for _, depth := range []int{max - 1, max, max + 1, max + 2} {
				d := nested(depth)
				_, first := p.first(io.Discard, dataOf(d))
				write := p.Write(io.Discard, dataOf(d), "")
				_, update := p.Update(dataOf(d), nil, false)
				if (first == nil) != (update == nil) || (write == nil) != (update == nil) {
					t.Errorf("%s, depth %d of %d: page %v, page without a tree %v, update %v", page, depth, max, first, write, update)
				}
				if depth == max+2 && (update == nil || !strings.Contains(update.Error(), "WithMaxTemplateDepth")) {
					t.Errorf("%s, depth %d of %d: %v", page, depth, max, update)
				}
				if depth == max-1 && update != nil {
					t.Errorf("%s, depth %d of %d: %v", page, depth, max, update)
				}
			}
		}
	}
}

// TestDepthLimitInText: html/template makes its own copy of a template that an
// attribute or a title calls. Only the limit of Go applies there.
func TestDepthLimitInText(t *testing.T) {
	endless := &markState{V: "x"}
	endless.Next = endless
	for _, page := range []string{`<a title="{{template "r" .}}">x</a>`, `<title>{{template "r" .}}</title>`} {
		p, err := Parse(`{{define "r"}}{{.V}}{{with .Next}}{{template "r" .}}{{end}}{{end}}`+page, nil)
		if err != nil {
			t.Fatal(err)
		}
		for name, err := range map[string]error{"page": p.Write(io.Discard, context.NewData(endless, nil), ""), "update": func() error { _, err := p.Update(dataOf(endless), nil, false); return err }()} {
			if err == nil || !strings.Contains(err.Error(), "exceeded maximum template depth") {
				t.Errorf("%s, %s: %v", page, name, err)
			}
		}
	}
}

// TestErrorsLeaveNothing runs a page many times at the same time. Some runs stop
// in the middle, and the others must not see it.
func TestErrorsLeaveNothing(t *testing.T) {
	funcs := template.FuncMap{"stop": func(s string) (string, error) {
		switch s {
		case "error":
			return "", errors.New("stopped")
		case "panic":
			panic("stopped")
		}
		return s, nil
	}}
	const text = `<title>{{.V}}</title>{{range .L}}<li data-key="{{.}}">{{if .}}{{stop .}}{{end}}</li>{{end}}`
	p, err := Parse(text, funcs)
	if err != nil {
		t.Fatal(err)
	}
	good := markState{V: "t", L: []string{"x", "y"}}
	want := stdlibRender(t, text, good, funcs)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for range 50 {
				for _, l := range []string{"error", "panic"} {
					if out, err := p.Update(dataOf(markState{L: []string{"x", l}}), nil, false); err == nil || out.Tree != nil {
						t.Errorf("%s: tree %v, error %v", l, out.Tree, err)
					}
				}
				out, err := p.Update(dataOf(good), nil, i%2 == 0)
				if err != nil {
					t.Error(err)
					return
				}
				html := treeHTML(out.Tree)
				if html != want {
					t.Errorf("tree %q, want %q", html, want)
				}
				var page bytes.Buffer
				if err := p.Write(&page, dataOf(good), ""); err != nil || page.String() != want+"</div>" {
					t.Errorf("page %q, %v", page.String(), err)
				}
			}
		})
	}
	wg.Wait()
}

// TestCallsOnce: a function of the page runs once for each update.
func TestCallsOnce(t *testing.T) {
	var calls []string
	funcs := template.FuncMap{"log": func(s string) string { calls = append(calls, s); return s }}
	p, err := Parse(`{{log "a"}}{{if log "b"}}{{log "c"}}{{else}}{{log "hidden"}}{{end}}{{range .L}}{{log .}}{{end}}`, funcs)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) > 0 {
		t.Errorf("Compile called %q", calls)
	}
	if _, err := p.Update(dataOf(markState{L: []string{"x", "y"}}), nil, true); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "c", "x", "y"}; !slices.Equal(calls, want) {
		t.Errorf("calls %q, want %q", calls, want)
	}
}

// TestCallInTextWithMarks: a template in a text can call one that has marks,
// because it left the text for a moment.
func TestCallInTextWithMarks(t *testing.T) {
	type node struct {
		X string
		Z bool
		K []node
	}
	data := node{X: "x", Z: true, K: []node{{X: "k", K: []node{{X: "l"}}}}}
	for _, text := range []string{
		`{{define "r"}}<textarea>{{.X}}</textarea>{{range .K}}{{template "r" .}}{{end}}{{end}}<textarea>{{template "r" .}}{{template "r" .}}`,
		`{{define "r"}}<b>{{.X}}</b>{{range .K}}{{template "r" .}}{{end}}{{end}}{{define "x"}}"></a>{{template "r" .}}<a title="{{if .Z}}{{with index .K 0}}{{template "x" .}}{{end}}{{end}}{{end}}<a title="{{template "x" .}}">k</a>{{template "r" .}}`,
	} {
		if got, want := lvtRender(t, text, data, nil), stdlibRender(t, text, data, nil); got != want {
			t.Errorf("%s\ngot  %s\nwant %s", text, got, want)
		}
	}
}
