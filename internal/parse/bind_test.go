package parse

import (
	"bytes"
	"errors"
	"html/template"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
)

type bindUser struct {
	Name string
	Next *bindUser
	Any  any
	Err  error
}

func (u *bindUser) Ptr() string                { return "ptr-" + u.Name }
func (u bindUser) Greet(s string) string       { return s + " " + u.Name }
func (u bindUser) Same(v bindUser) string      { return "same-" + v.Name }
func (u bindUser) Fail() (string, error)       { return "", errBind }
func (u bindUser) Panic() string               { panic("bang") }
func (u bindUser) Nothing()                    {}
func (u bindUser) Two() (int, int)             { return 1, 2 }
func (u bindUser) Call() (string, error)       { return "", errBind }
func (u bindUser) Nil() any                    { return nil }
func (u bindUser) Friend() bindUser            { return bindUser{Name: "friend of " + u.Name} }
func (u bindUser) FriendOf(s string) *bindUser { return &bindUser{Name: "friend of " + s} }

var errBind = errors.New("boom")

type bindState struct {
	bindUser
	Title string `json:"title"`
	User  bindUser
	Row   []bindUser
	Rest  []any
	Func  func() string
	M     map[string]bindUser
	Any   any
	small string
}

func (s *bindState) Fail() (string, error) { return s.small, errBind }

// TestErrorPlace: an error of a run has the file, the line and the name that the
// developer wrote, also far down in a second file and in the copy that
// html/template makes of a template for an attribute.
func TestErrorPlace(t *testing.T) {
	long := strings.Repeat("<p>text {{.Title}}</p>\n", 200)
	for _, c := range []struct{ body, want string }{
		{`{{.Any.Title}}`, `row.tmpl:201:6: executing "page" at <.Any.Title>: can't evaluate field Title in type interface {}`},
		{`{{$.User.Next.Name}}`, `row.tmpl:201:3: executing "page" at <$.User.Next.Name>: nil pointer evaluating *parse.bindUser.Name`},
		{`{{.Fail}}`, `row.tmpl:201:2: executing "page" at <.Fail>: error calling Fail: boom`},
		{`{{range .Row}}{{$.Fail}}{{end}}`, `row.tmpl:201:17: executing "page" at <$.Fail>: error calling Fail: boom`},
		{`{{range .Row}}{{.Fail}}{{end}}`, `row.tmpl:201:16: executing "page" at <.Fail>: error calling Fail: boom`},
		{`{{.Panic}}`, `row.tmpl:201:2: executing "page" at <.Panic>: error calling Panic: bang`},
		{`{{index . "Title"}}`, `row.tmpl:201:2: executing "page" at <index . "Title">: error calling index: can't index item of type parse.bindState`},
		{`{{index .Row 9}}`, `row.tmpl:201:2: executing "page" at <index .Row 9>: error calling index: index out of range: 9`},
		{`{{.Missing}}`, `row.tmpl:201:2: executing "page" at <.Missing>: can't evaluate field Missing in type *parse.bindState`},
		{`{{$.Missing.Name}}`, `can't evaluate field Missing in type *parse.bindState`},
		{`{{(.Friend).Missing}}`, `can't evaluate field Missing in type parse.bindUser`},
		{`{{.Friend.Missing}}`, `at <.Friend.Missing>: can't evaluate field Missing in type parse.bindUser`},
		{`{{range .Row}}{{.lvt.Missing}}{{end}}`, `at <.lvt.Missing>: can't evaluate field Missing in type *context.TemplateContext`},
		{`{{.Nil.Title}}`, `at <.Nil.Title>: nil pointer evaluating interface {}.Title`},
		{`{{$.Nil.Title.X}}`, `at <$.Nil.Title.X>: nil pointer evaluating interface {}.Title`},
		{`{{range .Rest}}{{.Missing}}{{end}}`, `at <.Missing>: can't evaluate field Missing in type interface {}`},
		{`{{range $x := .Rest}}{{$x.Missing}}{{end}}`, `at <$x.Missing>: can't evaluate field Missing in type interface {}`},
		{`{{$x := .}}{{range .Row}}{{$x.Missing}}{{end}}`, `at <$x.Missing>: can't evaluate field Missing in type *parse.bindState`},
		{`{{.User.Call}}`, `at <.User.Call>: error calling Call: boom`},
		{`{{.Call}}`, `at <.Call>: error calling Call: boom`},
		{`{{.small}}`, `small is an unexported field of struct type *parse.bindState`},
		{`{{call .Friend}}`, `non-function .Friend of type parse.bindUser`},
		{`{{call .Func 1}}`, `wrong number of args for .Func: got 1 want 0`},
		{`{{(index .M "k").Ptr}}`, `executing "page" at <"k">: can't evaluate field Ptr`},
		{`<i title="{{template "node" .User}}"></i>`, `row.tmpl:202:34: executing "node$htmltemplate_stateAttr_delimDoubleQuote" at <.Any.Bad>: can't evaluate field Bad`},
	} {
		page := Source{Name: "page.tmpl", Text: `<main>{{template "row" .}}</main>`}
		row := Source{Name: "row.tmpl", Text: strings.Replace(long, "<p>text", `{{define "row"}}<p>text`, 1) + c.body + "{{end}}\n" +
			`{{define "node"}}{{if .Any}}{{.Any.Bad}}{{end}}{{with .Next}}{{template "node" .}}{{end}}{{end}}`}
		p, err := Compile("page", nil, []Source{row, page}, Options{Wrapper: "<div>"})
		if err != nil {
			t.Fatalf("%s: %v", c.body, err)
		}
		state := bindState{Any: 3, Rest: []any{3}, Func: func() string { return "" }, M: map[string]bindUser{"k": {}}, User: bindUser{Any: 3}, Row: []bindUser{{}}}
		_, err = p.first(&bytes.Buffer{}, dataOf(state))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("the page with %s\n got %v\nwant %s", c.body, err, c.want)
		}
		_, err = p.Update(dataOf(state), nil, false)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("an update with %s\n got %v\nwant %s", c.body, err, c.want)
		}
		if strings.Contains(c.body, ".Fail") && !errors.Is(err, errBind) {
			t.Errorf("%s: %v is not the error of the method", c.body, err)
		}
	}
}

// TestCheckNames: the check finds each name that Go refuses, also in a part that
// does not run, and passes each other one.
func TestCheckNames(t *testing.T) {
	const cycle = `{{define "node"}}{{.Name}}{{$.Title}}{{.lvt.DevMode}}{{with .Next}}{{template "node" .}}{{end}}{{end}}`
	funcs := template.FuncMap{
		"user": func() bindUser { return bindUser{} },
		"some": func(...any) any { return nil },
		"sure": func() (*bindUser, error) { return nil, nil },
	}
	for _, c := range []struct {
		page string
		want string // "" when each name is right
	}{
		{`{{.Title}}{{.Name}}{{.Ptr}}{{.User.Ptr}}{{$.User.Next.Next.Name}}{{.Friend.Name}}{{.Greet "x"}}`, ""},
		{`{{.Any.X.Y}}{{(index .M "a").Name}}{{.M.a.Name}}{{.User.Any.X}}{{.Err.Foo}}`, ""},
		{`{{range .Row}}{{.Ptr}}{{$.Title}}{{.lvt.Pending}}{{end}}{{range $k, $v := .M}}{{$v.Name}}{{$k}}{{end}}`, ""},
		{`{{with $u := .User}}{{$u.Name}}{{.Name}}{{$u.lvt.DevMode}}{{else}}{{.Title}}{{end}}`, ""},
		{`{{$x := .User}}{{if .Any}}{{$x = .}}{{end}}{{$x.Title}}`, ""},
		{`{{$x := .User}}{{range .Row}}{{$x.Title}}{{$x = $}}{{end}}`, ""},
		{`{{(or .User .).Title}}{{(some 1).X}}{{user.Name}}{{sure.Next.Name}}`, ""},
		{cycle + `{{template "node" .User}}{{range .Row}}{{template "node" .}}{{end}}{{template "node" $}}`, ""},
		{`{{define "a"}}{{.Title}}{{$.User.Name}}{{end}}{{template "a" .}}{{range .Row}}{{template "a" $}}{{end}}`, ""},
		{`{{range $i, $n := 3}}{{$n}}{{end}}`, ""},
		{`{{with 0 | index .Row}}{{.Name}}{{end}}{{("a" | index .M).Name}}{{$x := 0 | index .Row}}{{$x.Name}}`, ""},
		{`{{($).lvt.DevMode}}{{(.).lvt.DevMode}}{{with (.).lvt}}{{.DevMode}}{{end}}{{range .Row}}{{(.).lvt.DevMode}}{{end}}`, ""},

		{`{{if false}}{{.Titel}}{{end}}`, `p:1: {{.Titel}}: parse.bindState has no field or method Titel`},
		{"\n\n{{.title}}", `p:3: {{.title}}: parse.bindState has no field or method title. A template reads the name in Go, which is Title`},
		{`{{$.User.Naem}}`, `{{$.User.Naem}}: parse.bindUser has no field or method Naem`},
		{`{{range .Row}}{{.Title}}{{end}}`, `{{.Title}}: parse.bindUser has no field or method Title`},
		{`{{range $k, $v := .M}}{{$v.X}}{{end}}`, `{{$v.X}}: parse.bindUser has no field`},
		{`{{(index .Row 0).X}}`, `parse.bindUser has no field or method X`},
		{`{{.small}}`, `the field small of parse.bindState is not exported`},
		{`{{.Nothing}}`, `the method Nothing of parse.bindState gives no value`},
		{`{{.Two}}`, `the method Two of parse.bindState gives 2 values`},
		{`{{with 0 | index .Row}}{{.X}}{{end}}`, `parse.bindUser has no field or method X`},
		{`{{($).lvt.Eror}}`, `context.TemplateContext has no field or method Eror`},
		{`{{.lvt.Eror "x"}}`, `{{.lvt.Eror}}: context.TemplateContext has no field or method Eror`},
		{`{{user.X}}{{sure.Y}}`, "{{user.X}}: parse.bindUser has no field or method X\np:1: {{sure.Y}}: parse.bindUser has no field or method Y"},
		{`{{.Title.X}}`, `string has no field or method X`},
		{cycle + `{{template "node" .Title}}`, `{{.Name}}: string has no field or method Name`},
		{`{{define "a"}}{{.X}}{{end}}{{template "a" .}}{{template "a" .User}}`, "p:1: {{.X}}: parse.bindState has no field or method X\np:1: {{.X}}: parse.bindUser has no field or method X"},
	} {
		p, err := Compile("p", nil, []Source{{Name: "p", Text: c.page}}, Options{Funcs: funcs})
		if err != nil {
			t.Errorf("%s: %v", c.page, err)
			continue
		}
		err = p.Prepare(dataOf(bindState{}))
		if (c.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s\n got %v\nwant %s", c.page, err, c.want)
		}
	}
}

// TestCheckNamesOfOtherTypes: a type without methods has a check too, and a map or
// no state has none.
func TestCheckNamesOfOtherTypes(t *testing.T) {
	type plain struct{ A string }
	p, err := Parse(`{{.B}}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		state any
		wrong bool
	}{{plain{}, true}, {&plain{}, true}, {3, true}, {map[int]string{}, true}, {map[string]any{}, false}, {nil, false}} {
		if err := p.Prepare(dataOf(c.state)); (err != nil) != c.wrong {
			t.Errorf("%T: %v", c.state, err)
		}
	}
}

// TestPageForEachType: each type of state has one page, and a type without methods
// uses the page of New.
func TestPageForEachType(t *testing.T) {
	p, err := Parse(`{{.Title}}{{with .User}}{{.Ptr}}{{end}}{{.Friend.Name}}{{.FriendOf "x"}}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	pages := make([]*page, 20)
	for i := range pages {
		wg.Go(func() {
			if _, err := p.Update(dataOf(bindState{Title: "t"}), nil, false); err != nil {
				t.Error(err)
			}
			pages[i], _ = p.of(reflect.TypeFor[*bindState]()).page()
		})
	}
	wg.Wait()
	general, _ := p.of(nil).page()
	for _, page := range pages {
		if page != pages[0] || page == general {
			t.Fatal("a type of state has more than one page, or none of its own")
		}
	}
	if m, _ := p.of(reflect.TypeFor[map[string]any]()).page(); m != general {
		t.Error("a map has a page of its own")
	}
}

// TestRowKeepsItsAddress: a method with a pointer receiver works on a row in a
// template that calls itself, as in Go.
func TestRowKeepsItsAddress(t *testing.T) {
	text := `{{define "node"}}[{{.Ptr}}{{.Same .}}{{with .Next}}{{template "node" .}}{{end}}]{{end}}{{range .Row}}{{template "node" .}}{{end}}`
	state := &bindState{Row: []bindUser{{Name: "a", Next: &bindUser{Name: "b"}}}}
	if got, want := lvtRender(t, text, state, nil), stdlibRender(t, text, state, nil); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestTreeOfTemplateThatCallsItself: the value that Compile adds to such a
// template is no part of its tree, also when the body is only a list.
func TestTreeOfTemplateThatCallsItself(t *testing.T) {
	type node struct {
		Name string
		Kids []node
	}
	p, err := Parse(`{{define "n"}}{{range .}}<li>{{.Name}}{{template "n" .Kids}}</li>{{end}}{{end}}<ul>{{template "n" .}}</ul>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Update(dataOf([]node{{Name: "a", Kids: []node{{Name: "b"}}}}), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	list, ok := out.Tree.Dynamics[0].(*build.TreeNode)
	if !ok || list.Range == nil {
		t.Fatalf("the call is not a list: %#v", out.Tree.Dynamics[0])
	}
	row := list.Range.Items[0].(*build.TreeNode)
	if kids, ok := row.Dynamics[1].(*build.TreeNode); !ok || kids.Range == nil {
		t.Errorf("the call in a row is not a list: %#v", row.Dynamics[1])
	}
}

// TestNoOtherDollar: $ is always the state of the page. So a template that gives it
// another value stops at the start.
func TestNoOtherDollar(t *testing.T) {
	for _, page := range []string{
		`{{$ := .User}}{{.Title}}`, `{{$ = .User}}`, `{{with $ := .User}}{{end}}`, `{{range $ := .Row}}{{end}}`,
		`{{range $i, $ := .Row}}{{end}}`, `{{define "a"}}{{$ := .}}{{end}}{{template "a" .User}}`,
	} {
		if _, err := Parse(page, nil); err == nil || !strings.Contains(err.Error(), ":1: $ is the state of the page") {
			t.Errorf("%s: %v", page, err)
		}
	}
}
