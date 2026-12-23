package livetemplate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"iter"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/fuzz/invariants"
)

// parityCase is one page of TestParityTable. html/template's page of it is the
// reference. like is the page that html/template runs in its place, for the calls
// that differ from Go by decision: $ is always the state of the page, a call with
// an empty value shows nothing, except in a template that calls itself, and a
// call without a value passes the dot.
type parityCase struct {
	page, like string
}

var parityCases = []parityCase{
	// loops
	{page: `{{range 3}}<i>{{.}}</i>{{end}}`},
	{page: `{{range $i := .In.N}}{{$i}}{{end}}`},
	{page: `{{range .Zero}}x{{else}}none{{end}}`},
	{page: `{{range .U8 | printf "%d" | len}}{{.}},{{end}}`},
	{page: `{{range $i, $x := 3}}{{$i}}{{$x}}{{end}}`},
	{page: `{{range .Seq}}<i>{{.}}</i>{{end}}`},
	{page: `{{range $x := .Seq}}<i>{{$x}}</i>{{end}}`},
	{page: `{{range .Seq2}}<i>{{.}}</i>{{end}}`},
	{page: `{{range $k, $v := .Seq2}}<i>{{$k}}={{$v}}</i>{{end}}`},
	{page: `{{range $i, $x := .Ch}}{{$i}}={{$x}} {{end}}`},
	{page: `{{range .NilAny}}x{{else}}none{{end}}`},
	{page: `{{range .MNil}}x{{else}}none{{end}}`},
	{page: `{{range .PP}}x{{end}}`},
	{page: `{{range .S}}x{{end}}`},
	{page: `{{range $k, $v := .MI}}{{$k}}={{$v}} {{end}}`},
	{page: `{{range .MA}}[{{.}}]{{end}}`},

	// break and continue
	{page: `{{range .L}}<i>{{.}}</i>{{break}}{{end}}`},
	{page: `{{range .L}}{{if eq . "y&"}}{{continue}}{{end}}<i>{{.}}</i>{{end}}`},
	{page: `{{range .L}}<i>{{.}}</i>{{if eq . "y&"}}{{break}}{{end}}{{end}}`},
	{page: `{{range .L}}<i>{{.}}{{if eq . "y&"}}!</i>{{continue}}{{end}}</i>{{end}}`},
	{page: `{{range .L}}{{if eq . "x"}}{{continue}}{{end}}<b>{{.}}</b>{{else}}none{{end}}`},
	{page: `{{range .L}}{{with .}}{{if eq . "x"}}{{continue}}{{end}}<b>{{.}}</b>{{end}}!{{end}}`},
	{page: `{{range .LA}}{{if .}}{{range $.L}}{{if eq . "y&"}}{{break}}{{end}}{{.}}{{end}}{{else}}{{break}}{{end}}|{{end}}`},

	// variables
	{page: `{{with $x := .S}}{{$x}}{{end}}`},
	{page: `{{if $x := .S}}{{$x}}{{end}}`},
	{page: `{{if $x := .Empty}}a{{else}}[{{$x}}]{{end}}`},
	{page: `{{with $x := .P}}{{$x.Name}}{{.Name}}{{end}}`},
	{page: `{{if .Empty}}a{{else if $y := .S}}{{$y}}{{end}}`},
	{page: `{{$x := 1}}{{if true}}{{$x = 2}}{{end}}{{$x}}`},
	{page: `{{$x := 1}}{{range .L}}{{$x = add $x 1}}{{end}}{{$x}}`},
	{page: `{{$x := 1}}{{if true}}{{$x := 5}}{{$x}}{{end}}{{$x}}`},
	{page: `{{$x := 1}}{{with $x = 2}}{{$x}}{{end}}{{$x}}`},
	{page: `{{$x := 0}}{{if $x = 3}}{{$x}}{{end}}{{$x}}`},
	{page: `{{$x := .S | len}}{{$x}}`},
	{page: `{{$e := ""}}{{range $e = .L}}{{end}}{{$e}}`},
	{page: `{{$i := 9}}{{range $i, $e := .L}}{{$i}}{{end}}{{$i}}`},
	{page: `{{define "a"}}{{.}}{{end}}{{$z := 1}}{{template "a" ($z)}}`},

	// methods and functions of the state
	{page: `{{.In.Hint "save"}}`},
	{page: `{{.P.Add 1 2}}`},
	{page: `{{"z" | .P.Hint}}`},
	{page: `{{.P.Many "a" 1 2 3}}`},
	{page: `{{.In.Ptr}}`},
	{page: `{{range .LS}}{{.Ptr}} {{end}}`},
	{page: `{{range $r := .LS}}{{$r.Ptr}} {{end}}`},
	{page: `{{(index .LS 0).Ptr}}`},
	{page: `{{range .LS}}{{.Hint .Name}} {{end}}`},
	{page: `{{with .In}}{{.Ptr}}{{end}}`},
	{page: `{{.In.Fail}}`},
	{page: `{{.P.F64 1}}`},
	{page: `{{.P.Any nil}}`},
	{page: `{{.Fn "x"}}`},
	{page: `{{call .Fn "x"}}`},
	{page: `{{.Fn0}}`},
	{page: `{{.NilP.Hint "x"}}`},
	{page: `{{(.P).Name}}`},
	{page: `{{print (.P).Name}}`},
	{page: `{{if (index .LS 0).Tags}}y{{end}}`},
	{page: `{{(index .LS 0).Hint "q"}}`},
	{page: `{{html (.P).Name}}`},
	{page: `{{eq (index .LS 0).Name "in"}}`},

	// names and keys that are not there
	{page: `{{.Missing}}`},
	{page: `{{if .Missing}}a{{end}}`},
	{page: `{{.M.miss}}`},
	{page: `{{.MA.miss}}`},
	{page: `{{.MA.miss.deeper}}`},
	{page: `{{print .MA.miss}}`},
	{page: `{{.MNil.x}}`},
	{page: `{{index .M "miss"}}`},
	{page: `{{index .MA "miss"}}`},
	{page: `{{index .MNil "x"}}`},
	{page: `{{index .L 9}}`},
	{page: `{{.NilP.Name}}`},
	{page: `{{if .NilP}}a{{else}}b{{end}}`},
	{page: `{{.NilAny.Name}}`},
	{page: `{{.S.Name}}`},
	{page: `{{.MI.x}}`},

	// empty values
	{page: `{{with .Struct0}}a{{else}}b{{end}}`},
	{page: `{{with .In}}a{{else}}b{{end}}`},
	{page: `{{with .St}}a{{else}}b{{end}}`},
	{page: `{{with .Arr}}a{{else}}b{{end}}`},
	{page: `{{if .Struct0}}a{{else}}b{{end}}`},
	{page: `{{with .Zero}}a{{else}}b{{end}}`},
	{page: `{{with .Fn}}a{{else}}b{{end}}`},

	// comparisons
	{page: `{{eq .I 42.0}}`},
	{page: `{{eq .I8 .I}}`},
	{page: `{{eq .U8 200}}`},
	{page: `{{lt 1 .U64}}`},
	{page: `{{lt .I 1.5}}`},
	{page: `{{eq .NM "nm"}}`},
	{page: `{{eq .S .H}}`},
	{page: `{{eq .NilP nil}}`},
	{page: `{{eq .NilAny nil}}`},
	{page: `{{eq .P .P}}`},
	{page: `{{eq .L .L}}`},
	{page: `{{eq .I "42"}}`},
	{page: `{{ne .I "42"}}`},
	{page: `{{lt "a" "b"}}`},
	{page: `{{lt true false}}`},
	{page: `{{eq 1 2 3 1}}`},
	{page: `{{eq .Arr .Arr}}`},
	{page: `{{eq 1}}`},
	{page: `{{"x" | eq "x"}}`},
	{page: `{{not .Struct0}}`},
	{page: `{{and 1 0 2}}{{or 0 "" "z"}}`},
	{page: `{{and}}`},
	{page: `{{and true .Missing}}`},
	{page: `{{or true .Missing}}`},
	{page: `{{or (index .L 9) 1}}`},

	// printed values
	{page: `{{.H}}{{.U}}{{.JS}}{{.St}}{{.PSt}}{{.PtrSt}}{{.Err}}{{.By}}{{.C}}{{.F32}}{{.U64}}`},
	{page: `{{.PP}}`},
	{page: `{{.NilP}}`},
	{page: `{{.NilAny}}`},
	{page: `{{print .NilAny}}`},
	{page: `{{.Struct0}}`},
	{page: `{{.Fn}}`},
	{page: `{{range .LA}}{{.}},{{end}}`},
	{page: `{{1e3}}{{0x1F}}{{'x'}}{{1_000}}{{2i}}{{-3}}`},
	{page: `{{18446744073709551615}}`},
	{page: `{{nil}}`},
	{page: `{{nothing}}`},
	{page: `{{nothing | print}}`},

	// the functions of Go
	{page: `{{printf "%d" .I}}{{printf "%5.2f" .F}}{{printf "%s" .NilAny}}`},
	{page: `{{print 1 2 "a" "b" 3}}`},
	{page: `{{println "a"}}`},
	{page: `{{html "<"}}{{js "'"}}{{urlquery "a b"}}`},
	{page: `{{"<" | html | print}}`},
	{page: `{{len .S}}{{len .M}}{{len .NilAny}}`},
	{page: `{{len .P}}`},
	{page: `{{slice .S 1 2}}{{slice .L 1}}`},
	{page: `{{slice .L 1 9}}`},
	{page: `{{slice .S 0 1 2}}`},
	{page: `{{slice .Arr 1}}`},
	{page: `{{index .S 1}}`},
	{page: `{{index .L 1.0}}`},
	{page: `{{index .L .U8}}`},
	{page: `{{index .MI 2}}`},
	{page: `{{index .MN "q"}}`},
	{page: `{{index .MA "in" "Name"}}`},
	{page: `{{index .MA "f"}}`},
	{page: `{{index .LA 0 | add 1}}`},
	{page: `{{index (index .LA 5) 0}}`},

	// arguments and brackets
	{page: `{{add 1 .I8}}`},
	{page: `{{half 3}}`},
	{page: `{{half .I}}`},
	{page: `{{upper .NM}}`},
	{page: `{{upper .NilAny}}`},
	{page: `{{bad}}`},
	{page: `{{typ 'a'}}{{typ 1e0}}{{typ .F32}}{{typ .}}`},
	{page: `{{(.P)}}`},
	{page: `{{((.S))}}`},
	{page: `{{(1) | add 2}}`},
	{page: `{{true}}{{false | not}}`},
	{page: `{{.}}`},
	{page: `{{print .Any.Name}}`},
	{page: `{{.Any.Ptr}}`},
	{page: `{{.AnyMap.k}}{{.AnyMap.z}}`},

	// one value in more than one place of the HTML
	{page: `{{range .L}}<a href="{{$.Bad}}" title="{{.}}">{{.}}</a>{{end}}`},
	{page: `{{if .Zero}}<a href="{{.S}}">{{else}}<a title="{{.S}}">{{end}}x</a>`},
	{page: `{{if .Empty}}a{{else if .Zero}}b{{else}}c{{end}}`},
	{page: `<span>{{print "  a \n   b  "}}{{.S}}</span>`},

	// called templates
	{page: `{{define "a"}}[{{.}}|{{$}}]{{end}}{{template "a" .S}}`, like: `[{{.S}}|{{$}}]`},
	{page: `{{define "a"}}[{{.}}]{{end}}{{template "a" .Empty}}`, like: `{{with .Empty}}[{{.}}]{{end}}`},
	{page: `{{define "a"}}<p>head</p>{{end}}{{template "a" .Zero}}`, like: `{{with .Zero}}<p>head</p>{{end}}`},
	{page: `{{define "a"}}<p>head</p>{{end}}{{template "a" .LE}}`, like: `{{with .LE}}<p>head</p>{{end}}`},
	{page: `{{define "a"}}<p>head</p>{{end}}{{template "a" nil}}`},
	{page: `{{define "a"}}<p>head{{.}}</p>{{end}}{{template "a"}}`, like: `<p>head{{.}}</p>`},
	{page: `{{define "a"}}{{with .}}x{{else}}none{{end}}{{end}}{{template "a"}}`, like: `{{with .}}x{{else}}none{{end}}`},
	{page: `{{define "a"}}{{.S}}{{end}}{{template "a"}}`, like: `{{.S}}`},
	{page: `{{define "a"}}{{$.S}}{{end}}{{template "a" .In}}`, like: `{{$.S}}`},
	{page: `{{define "a"}}{{$.Name}}{{end}}{{template "a" .In}}`, like: `{{$.Name}}`},
	{page: `{{define "a"}}{{$x := 2}}{{$x}}{{end}}{{$x := 1}}{{template "a" .}}{{$x}}`},
	{page: `{{define "a"}}{{range .L}}{{$.Tags}}{{end}}{{end}}{{template "a" .}}`},
	{page: `{{block "b" .S}}[{{.}}]{{end}}`},
	{page: `{{block "b" .}}[{{.S}}]{{end}}`},
	{page: `{{define "r"}}{{.Name}}{{with .Next}}({{template "r" .}}){{end}}{{end}}{{template "r" .P}}`},
	{page: `{{define "r"}}{{.Name}}{{$.S}}{{with .Next}}({{template "r" .}}){{end}}{{end}}{{template "r" .P}}`, like: `{{with .P}}{{.Name}}{{$.S}}{{with .Next}}({{.Name}}{{$.S}}){{end}}{{end}}`},
	{page: `{{define "r"}}[{{if .}}{{template "r" .Next}}{{end}}]{{end}}{{template "r" .P}}`},
	{page: `{{define "b"}}{{.}}{{end}}<a href="{{template "b" .Bad}}">{{template "b" .Bad}}</a>`},
	{page: `{{define "r"}}{{.Name}}{{with .Next}}({{template "r" .}}){{end}}{{end}}<p title="{{template "r" .P}}">{{template "r" .P}}</p>`},
	{page: `{{template "nope"}}`},
	{page: `{{if false}}{{template "nope"}}{{end}}`},
}

type parityName string

type parityStringer struct{ V string }

func (s parityStringer) String() string { return "<" + s.V + ">" }

type parityPtrStringer struct{ V string }

func (s *parityPtrStringer) String() string { return "p" + s.V }

type parityInner struct {
	Name string
	N    int
	Next *parityInner
	Tags []string
}

func (p parityInner) Hint(s string) string           { return "hint-" + s + "-" + p.Name }
func (p *parityInner) Ptr() string                   { return "ptr-" + p.Name }
func (p parityInner) Add(a, b int) int               { return a + b + p.N }
func (p parityInner) Any(v any) string               { return fmt.Sprintf("%T", v) }
func (p parityInner) Many(s string, v ...int) string { return s + fmt.Sprint(v) }
func (p parityInner) Fail() (string, error)          { return "", errors.New("fail") }
func (p parityInner) F64(f float64) float64          { return f }

type parityState struct {
	S, Empty string
	Bad      string // a link that is safe in the first state only
	H        template.HTML
	U        template.URL
	JS       template.JS
	I        int
	I8       int8
	U8       uint8
	U64      uint64
	F        float64
	F32      float32
	C        complex128
	NM       parityName
	P, NilP  *parityInner
	In       parityInner
	PP       **parityInner
	Any      any
	NilAny   any
	AnyMap   any
	L, LE    []string
	LS       []parityInner
	LA       []any
	Arr      [3]int
	M        map[string]string
	MA       map[string]any
	MI       map[int]string
	MN       map[parityName]int
	MNil     map[string]int
	St       parityStringer
	PSt      parityPtrStringer
	PtrSt    *parityPtrStringer
	Err      error
	By       []byte
	Fn       func(string) string
	Fn0      func() string
	Seq      iter.Seq[string]
	Seq2     iter.Seq2[int, string]
	Zero     int
	Struct0  struct{}
	Ch       chan int
}

// newParityState makes the first state of a page, or a second one with other
// values. A channel is empty after one read, so each run gets a new state.
func newParityState(second bool) *parityState {
	leaf := &parityInner{Name: "leaf", N: 3, Tags: []string{"x"}}
	in := parityInner{Name: "in", N: 7, Next: leaf, Tags: []string{"a", "b"}}
	p := &parityInner{Name: "p&q", N: 1, Next: leaf}
	ch := make(chan int, 3)
	ch <- 4
	ch <- 5
	s := &parityState{
		Bad: "/ok",
		S:   `a "b" <c> & 'd'+`, H: "<b>h</b>", U: "http://x/?a=b&c", JS: "alert(1)",
		I: 42, I8: -8, U8: 200, U64: 1 << 63, F: 1.5, F32: 2.25, C: 2 + 3i, NM: "nm",
		P: p, In: in, PP: &p, Any: in, AnyMap: map[string]any{"k": 1, "z": nil},
		L: []string{"x", "y&", "z"}, LS: []parityInner{in, *leaf},
		LA: []any{1, "two", nil, 3.5, in, []string{"n"}}, Arr: [3]int{1, 0, 2},
		M:  map[string]string{"b": "2", "a": "1"},
		MA: map[string]any{"k": "v", "n": nil, "f": 1.0, "in": in, "Name": "mapname"},
		MI: map[int]string{10: "ten", 2: "two"}, MN: map[parityName]int{"q": 1},
		St: parityStringer{"s"}, PSt: parityPtrStringer{"t"}, PtrSt: &parityPtrStringer{"u"},
		Err: errors.New("e<rr>"), By: []byte("by"),
		Fn: func(s string) string { return "fn" + s }, Fn0: func() string { return "fn0" },
		Seq:  func(yield func(string) bool) { _ = yield("s1") && yield("s2") && yield("s3") },
		Seq2: func(yield func(int, string) bool) { _ = yield(1, "one") && yield(2, "two") },
		Ch:   ch,
	}
	if second {
		ch <- 6
		s.Bad = "javascript:alert(1)"
		p.Name, p.N, leaf.Name = "other", 2, "leaf2"
		s.In.Name, s.In.N = "in2", 3
		s.S, s.Empty, s.H, s.U, s.JS = "y&", "full", "<i>i</i>", "javascript:x", "f()"
		s.I, s.I8, s.U8, s.U64, s.F, s.F32, s.C, s.NM = 7, 7, 3, 1, 2.5, 1, 1i, "x"
		s.NilP, s.NilAny, s.Any, s.AnyMap = leaf, "any", *leaf, map[string]any{"k": "two", "z": 1}
		s.L, s.LE = []string{"y&", "w", "x"}, []string{"one"}
		s.LS = []parityInner{*leaf, s.In, *p}
		s.LA = []any{"two", 2, false, in, 1, []string{"m", "o"}}
		s.Arr, s.M = [3]int{0, 0, 0}, map[string]string{"b": "3", "miss": "here"}
		s.MA = map[string]any{"k": "w", "miss": map[string]any{"deeper": 1}, "f": 2.0, "in": *p}
		s.MI, s.MN, s.MNil = map[int]string{2: "zwei", 3: "drei"}, map[parityName]int{"q": 2}, map[string]int{"x": 1}
		s.St, s.PSt, s.PtrSt = parityStringer{"s2"}, parityPtrStringer{"t2"}, &parityPtrStringer{"u2"}
		s.Err, s.By, s.Zero = errors.New("other"), []byte("BY"), 2
		s.Fn, s.Fn0 = func(s string) string { return s + "fn" }, func() string { return "FN0" }
		s.Seq = func(yield func(string) bool) { _ = yield("s2") && yield("s4") }
		s.Seq2 = func(yield func(int, string) bool) { _ = yield(2, "two") && yield(3, "three") }
	}
	close(ch)
	return s
}

var parityFuncs = template.FuncMap{
	"upper":   strings.ToUpper,
	"add":     func(a, b int) int { return a + b },
	"nothing": func() any { return nil },
	"bad":     func() (int, error) { return 0, errors.New("bad") },
	"typ":     func(v any) string { return fmt.Sprintf("%T", v) },
	"half":    func(f float64) float64 { return f / 2 },
}

var addresses = regexp.MustCompile(`0x[0-9a-f]{6,}`)

func hideAddresses(s string) string { return addresses.ReplaceAllString(s, "ADDRESS") }

// goPage is html/template's page of the case.
func (c parityCase) goPage(second bool) (string, error) {
	src := c.page
	if c.like != "" {
		src = c.like
	}
	t, err := template.New("page").Funcs(parityFuncs).Parse(src)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	err = t.Execute(&b, newParityState(second))
	return hideAddresses(b.String()), err
}

func (c parityCase) template() (*Template, error) {
	tmpl, err := New("page")
	if err != nil {
		return nil, err
	}
	if _, err := tmpl.Funcs(parityFuncs).Parse(c.page); err != nil {
		return nil, err
	}
	return tmpl.Clone()
}

// pageAndUpdate runs the page two times for the state: as the first page of a
// browser, without the element that core puts around it, and as the HTML of the
// first update of a session.
func pageAndUpdate(t *testing.T, tmpl *Template, state func() any, messages map[string]string) (page, update string, pageErr, updateErr error) {
	t.Helper()
	var first, message bytes.Buffer
	pageErr = tmpl.Execute(&first, state(), messages)
	_, page, _ = strings.Cut(first.String(), ">")
	page = strings.TrimSuffix(page, "</div>")
	clone, err := tmpl.Clone()
	if err != nil {
		t.Fatal(err)
	}
	if updateErr = clone.ExecuteUpdates(&message, state(), messages); updateErr != nil {
		return page, message.String(), pageErr, updateErr
	}
	if update, err = treeHTML(message.Bytes()); err != nil {
		t.Fatal(err)
	}
	return page, update, pageErr, updateErr
}

// treeHTML is the HTML of a message that has a full tree, byte for byte.
func treeHTML(message []byte) (string, error) {
	var tree map[string]any
	if err := json.Unmarshal(message, &tree); err != nil {
		return "", err
	}
	var b strings.Builder
	err := writeTree(&b, tree, nil)
	return b.String(), err
}

// writeTree writes a node. statics is the HTML of a row that has none itself.
func writeTree(b *strings.Builder, node map[string]any, statics any) error {
	if own, ok := node["s"]; ok {
		statics = own
	}
	if rows, ok := node["d"].([]any); ok {
		for _, row := range rows {
			row, ok := row.(map[string]any)
			if !ok {
				return fmt.Errorf("a row is not a node: %v", node)
			}
			if err := writeTree(b, row, statics); err != nil {
				return err
			}
		}
		return nil
	}
	parts, ok := statics.([]any)
	if !ok {
		return fmt.Errorf("a node has no static HTML: %v", node)
	}
	for i, s := range parts {
		b.WriteString(s.(string))
		if i == len(parts)-1 {
			break
		}
		switch d := node[strconv.Itoa(i)].(type) {
		case nil:
		case string:
			b.WriteString(d)
		case map[string]any:
			if err := writeTree(b, d, nil); err != nil {
				return err
			}
		default:
			return fmt.Errorf("slot %d has a value of the type %T: %v", i, d, node)
		}
	}
	return nil
}

// firstTree compares the tree that a new page gets with html/template's page.
func (c parityCase) firstTree(second bool) error {
	want, wantErr := c.goPage(second)
	tmpl, err := c.template()
	var b strings.Builder
	if err == nil {
		err = tmpl.ExecuteUpdates(&b, newParityState(second))
	}
	if err != nil || wantErr != nil {
		if (err == nil) != (wantErr == nil) {
			return fmt.Errorf("html/template: %q, error %v\nthe tree: %s, error %v", want, wantErr, b.String(), err)
		}
		return nil
	}
	got, err := treeHTML([]byte(b.String()))
	if err != nil {
		return err
	}
	if got = hideAddresses(got); got != want {
		return fmt.Errorf("html/template: %q\nthe tree:      %q", want, got)
	}
	return nil
}

// updates gives the whole client the first tree, an update to the second state
// and an update back. After each message the page must be html/template's. A
// state that html/template cannot show must give an error and no message.
func (c parityCase) updates(oracle *invariants.TypeScriptOracle) error {
	tmpl, err := c.template()
	if err != nil {
		if _, wantErr := c.goPage(false); wantErr == nil {
			return err
		}
		return nil
	}
	var session *invariants.Session
	for i, second := range []bool{false, true, false} {
		want, wantErr := c.goPage(second)
		var b strings.Builder
		if err := tmpl.ExecuteUpdates(&b, newParityState(second)); err != nil || wantErr != nil {
			if (err == nil) != (wantErr == nil) {
				return fmt.Errorf("update %d: html/template: %q, error %v\nthe update: %s, error %v", i, want, wantErr, b.String(), err)
			}
			if b.Len() > 0 {
				return fmt.Errorf("update %d: an error and the message %s", i, b.String())
			}
			continue
		}
		if session == nil {
			if session, err = oracle.OpenSession(want); err != nil {
				return err
			}
			defer func() { _ = session.Close() }()
		}
		message := hideAddresses(`{"tree":` + b.String() + `,"meta":{"success":true}}`)
		got, err := session.Apply(json.RawMessage(message), want)
		if err != nil {
			return fmt.Errorf("update %d: %w", i, err)
		}
		if len(got.Errors) > 0 || got.Page != got.Want || got.HTML != got.Want {
			return fmt.Errorf("update %d: html/template: %q\nthe page: %q\nrebuilt:  %q\nmessage %s\nerrors %q", i, got.Want, got.Page, got.HTML, message, got.Errors)
		}
	}
	return nil
}

// TestParityTable compares the first tree and two updates of each case with
// html/template's page. The tree must have the same bytes. The updates need the
// client, which compares pages as a browser parses them.
func TestParityTable(t *testing.T) {
	check := func(t *testing.T, c parityCase, run func() error) {
		t.Helper()
		if err := run(); err != nil {
			t.Errorf("%s\n%v", c.page, err)
		}
	}
	t.Run("first tree", func(t *testing.T) {
		for _, c := range parityCases {
			check(t, c, func() error {
				return errors.Join(c.firstTree(false), c.firstTree(true))
			})
		}
	})
	t.Run("updates", func(t *testing.T) {
		oracle := getSessionOracle(t)
		for _, c := range parityCases {
			check(t, c, func() error { return c.updates(oracle) })
		}
	})
}
