package livetemplate

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

type statePerson struct {
	Name string
	Boss *statePerson
}

func (p *statePerson) Ptr() string          { return "ptr-" + p.Name }
func (p statePerson) Val() string           { return "val-" + p.Name }
func (p statePerson) Greet(s string) string { return s + " " + p.Name }
func (p statePerson) Fail() (string, error) { return "", errors.New("boom") }
func (p statePerson) Panic() string         { panic("bang") }

type stateBase struct{ Base string }

func (stateBase) BaseM() string { return "basem" }

type pageState struct {
	stateBase
	Title  string `json:"title"`
	Hidden string `json:"-"`
	User   statePerson
	PUser  *statePerson
	Nobody *statePerson
	Any    any
	Items  []statePerson
	PItems []*statePerson
	M      map[string]string
	NilM   map[string]string
	F      func(string) string
	lower  string
}

func (s *pageState) Ptr() string                   { return "sptr" + s.lower }
func (s pageState) Val() string                    { return "sval" }
func (s pageState) Hint(k string) string           { return "hint-" + k }
func (s pageState) Tags(k ...string) string        { return fmt.Sprint(k) }
func (s pageState) Fail() (string, error)          { return "", errors.New("boom") }
func (s pageState) FailArg(string) (string, error) { return "", errors.New("boom") }
func (s pageState) Panic() string                  { panic("bang") }
func (s pageState) Nil() any                       { return nil }

func newPageState() *pageState {
	return &pageState{
		stateBase: stateBase{"b"}, Title: "T<", Hidden: "H", User: statePerson{Name: "u"}, PUser: &statePerson{Name: "p", Boss: &statePerson{Name: "boss"}},
		Any: statePerson{Name: "a"}, Items: []statePerson{{Name: "i"}, {Name: "j"}}, PItems: []*statePerson{{Name: "pi"}},
		M: map[string]string{"k": "v"}, F: func(s string) string { return "f" + s },
	}
}

// stateMap has the fields of the state as a map.
func stateMap() map[string]any {
	s := newPageState()
	return map[string]any{
		"Title": s.Title, "User": s.User, "PUser": s.PUser, "Nobody": s.Nobody, "Any": s.Any,
		"Items": s.Items, "PItems": s.PItems, "M": s.M, "NilM": s.NilM, "F": s.F,
	}
}

// noState is what a page without a state reads: a map that has nothing and shows nothing.
type noState map[string]any

func (noState) String() string { return "" }

// statePages are the pages of TestPageAndUpdateReadTheSame. like is the page that
// html/template runs in the place of a page that differs by decision: $ is always
// the state, a call with an empty value shows nothing, and lvt is a framework value.
var statePages = []struct{ page, like string }{
	{page: `{{.Title}}`}, {page: `{{.title}}`}, {page: `{{.Hidden}}`}, {page: `{{.Missing}}`}, {page: `{{if .Missing}}x{{end}}`},
	{page: `{{.lower}}`}, {page: `{{.Base}}`}, {page: `{{.BaseM}}`}, {page: `{{.User.Missing}}`}, {page: `{{.M.k}}`}, {page: `{{.M.zz}}`},
	{page: `{{.NilM.zz}}`}, {page: `{{.Nobody}}`}, {page: `{{.Nobody.Name}}`}, {page: `{{with .Nobody}}{{.Name}}{{else}}none{{end}}`},
	{page: `{{.PUser.Boss.Boss.Name}}`}, {page: `{{if .Nobody.Name}}y{{else}}n{{end}}`},
	{page: `{{.Ptr}}`}, {page: `{{.Val}}`}, {page: `{{.User.Ptr}}`}, {page: `{{.User.Val}}`}, {page: `{{.PUser.Ptr}}`},
	{page: `{{.Any.Name}}`}, {page: `{{.Any.Val}}`}, {page: `{{.Any.Ptr}}`}, {page: `{{range .Items}}{{.Name}}{{.Val}}{{end}}`},
	{page: `{{range .Items}}{{.Ptr}}{{end}}`}, {page: `{{range .PItems}}{{.Ptr}}{{end}}`},
	{page: `{{.Hint "x"}}`}, {page: `{{"x" | .Hint}}`}, {page: `{{$.Hint "x"}}`}, {page: `{{.Tags}}`}, {page: `{{.Tags "a" "b"}}`},
	{page: `{{.Hint}}`}, {page: `{{.User.Greet "x"}}`}, {page: `{{range .Items}}{{$.Hint .Name}}{{.Greet "y"}}{{end}}`}, {page: `{{.Title "x"}}`},
	{page: `{{.F "x"}}`}, {page: `{{call .F "x"}}`}, {page: `{{.Fail}}`}, {page: `{{if .Fail}}y{{else}}n{{end}}`}, {page: `{{.FailArg "x"}}`},
	{page: `{{.User.Fail}}`}, {page: `{{.Panic}}`}, {page: `{{.User.Panic}}`},
	{page: `{{.lvt.Error "f"}}`, like: `bad`},
	{page: `{{with .User}}{{$.lvt.Error "f"}}{{.lvt.Error "f"}}{{end}}`, like: `{{with .User}}badbad{{end}}`},
	{page: `{{range .Items}}{{$.lvt.Error "f"}}{{.lvt.Error "f"}}{{end}}`, like: `{{range .Items}}badbad{{end}}`},
	{page: `{{$p := .}}{{with .User}}{{$p.lvt.Error "f"}}{{end}}`, like: `{{with .User}}bad{{end}}`},
	{page: `{{define "c"}}[{{$.Title}}|{{$.lvt.Error "f"}}|{{.Name}}]{{end}}{{template "c" .User}}`, like: `{{with .User}}[{{$.Title}}|bad|{{.Name}}]{{end}}`},
	{page: `{{define "c"}}[{{.Title}}|{{.lvt.Error "f"}}]{{end}}{{template "c" .}}`, like: `[{{.Title}}|bad]`},
	{page: `{{define "c"}}[{{.lvt.Error "f"}}]{{end}}{{template "c" .User}}`, like: `{{with .User}}[bad]{{end}}`},
	{page: `{{define "c"}}[{{.}}]{{end}}{{template "c" ""}}`, like: `{{""}}`},
	{page: `{{define "c"}}<i>{{$.Title}}</i>{{end}}{{range .Items}}{{template "c" $}}{{end}}`, like: `{{range .Items}}<i>{{$.Title}}</i>{{end}}`},
	{page: `{{index . "Title"}}`}, {page: `{{index . "Val"}}`}, {page: `{{len .}}`}, {page: `{{range $k, $v := .}}{{$k}},{{end}}`},
	{page: `{{define "r"}}<b>{{.Name}}</b>{{with .Boss}}{{template "r" .}}{{end}}{{end}}{{template "r" .PUser}}`},
	{page: `{{define "r"}}<b>{{.Name}}</b>{{with .Boss}}{{template "r" .}}{{end}}{{end}}{{range .PItems}}{{template "r" .}}{{end}}`},
	{page: `{{define "r"}}<b>{{.Name}}{{.lvt.Error "f"}}{{$.lvt.Error "f"}}</b>{{with .Boss}}{{template "r" .}}{{end}}{{end}}{{template "r" .PUser}}`,
		like: `{{define "r"}}<b>{{.Name}}badbad</b>{{with .Boss}}{{template "r" .}}{{end}}{{end}}{{template "r" .PUser}}`},
	{page: `{{range .Items}}{{with .Name}}{{.}}{{.lvt.Error "f"}}{{end}}{{end}}`, like: `{{range .Items}}{{with .Name}}{{.}}bad{{end}}{{end}}`},
	{page: `{{with $x := .User}}{{$x.Name}}{{$.Title}}{{end}}`}, {page: `{{index .M "k"}}{{$.M.k}}`},
	{page: `{{range $k, $v := .M}}{{$k}}{{$v}}{{$.lvt.Error "f"}}{{end}}`, like: `{{range $k, $v := .M}}{{$k}}{{$v}}bad{{end}}`},
	{page: `{{with .Missing}}a{{else}}{{.Title}}{{end}}`}, {page: `{{if false}}{{.Missing}}{{end}}ok`}, {page: `{{(index .Items 0).Name}}`},
	{page: `{{printf "%s" .Val}}`}, {page: `{{.Val | printf "%s"}}`}, {page: `{{$x := .Val}}{{$x}}`}, {page: `{{eq .Val "sval"}}`},
	{page: `{{$x := .}}{{with $x}}{{.Title}}{{with .User}}{{.Name}}{{$x.Title}}{{end}}{{.}}{{end}}`},
	{page: `{{$x := .}}{{with .User}}{{$x := .}}{{$x.Name}}{{end}}{{$x.Title}}{{$x = .User}}{{$x.Name}}`},
	{page: `{{$x := .User}}{{if .Missing}}{{$x := .}}{{else}}{{$x.Name}}{{end}}{{if .Title}}{{$x := .}}{{$x.Title}}{{end}}{{$x.Name}}`},
	{page: `{{$x := .User}}{{if .Title}}{{$x := .}}{{$x.Title}}{{else}}{{$x.Name}}{{end}}{{$y := .}}{{$y := $y.User}}{{$y.Name}}`},
	{page: `{{$x := .User}}{{if .NilM}}{{$x := .}}{{else}}{{$x.Val}}{{end}}{{$y := .}}{{if .Title}}{{$y := .User}}{{$y.Val}}{{end}}{{$y.Val}}`},
	{page: `{{range $x := .Items}}{{$x.Name}}{{end}}{{if $x := .}}{{$x.Title}}{{end}}{{with $x := .}}{{$x.Title}}{{.Title}}{{end}}`},
	{page: `{{$x := .}}{{range $x := .Items}}{{$x.Name}}{{end}}{{$x.Title}}{{($x).Title}}{{($).Hint "h"}}{{(.).Hidden}}`},
	{page: `{{.Nil.X}}`}, {page: `{{if .Nil.X}}y{{else}}n{{end}}`}, {page: `{{.Nil}}`}, {page: `{{(.Nil).X}}`},
	{page: `{{($).lvt.Error "f"}}{{range .Items}}{{(.).lvt.Error "f"}}{{end}}`, like: `bad{{range .Items}}bad{{end}}`},
	{page: `{{.}}`}, {page: `{{if .}}y{{else}}n{{end}}`}, {page: `{{range .}}[{{.}}]{{end}}`},
}

// TestPageAndUpdateReadTheSame: the first page and an update read the same values
// from each kind of state, and html/template reads them too.
func TestPageAndUpdateReadTheSame(t *testing.T) {
	messages := map[string]string{"f": "bad"}
	for _, state := range []struct {
		name string
		make func() any
		ref  func() any // what html/template gets, if it is not the same
	}{
		{name: "pointer", make: func() any { return newPageState() }},
		// Core copies a struct, so that methods with a pointer receiver work.
		{name: "struct", make: func() any { return *newPageState() }, ref: func() any { return newPageState() }},
		{name: "nil pointer", make: func() any { return (*pageState)(nil) }, ref: func() any { return &pageState{} }},
		{name: "map", make: func() any { return stateMap() }},
		{name: "empty map", make: func() any { return map[string]any{} }},
		{name: "slice", make: func() any { return []string{"a", "<b>"} }},
		{name: "number", make: func() any { return 7 }},
		{name: "nil", make: func() any { return nil }, ref: func() any { return noState{} }},
	} {
		t.Run(state.name, func(t *testing.T) {
			if state.ref == nil {
				state.ref = state.make
			}
			for _, c := range statePages {
				if c.like == "" {
					c.like = c.page
				}
				var want bytes.Buffer
				wantErr := template.Must(template.New("page").Parse(c.like)).Execute(&want, state.ref())

				tmpl := Must(Must(New("page", WithLoadingDisabled())).Parse(c.page))
				page, update, pageErr, updateErr := pageAndUpdate(t, tmpl, state.make, messages)
				if (pageErr != nil) != (wantErr != nil) || (updateErr != nil) != (wantErr != nil) {
					t.Errorf("%s\nhtml/template: %v\nthe page:      %v\nan update:     %v", c.page, wantErr, pageErr, updateErr)
					continue
				}
				html := want.String()
				if wantErr != nil {
					html = "" // an error sends nothing
				}
				if hideAddresses(page) != hideAddresses(html) || hideAddresses(update) != hideAddresses(html) {
					t.Errorf("%s\nhtml/template: %q\nthe page:      %q\nan update:     %q", c.page, html, page, update)
				}
			}
		})
	}
}

type countState struct {
	Name  string
	Show  bool
	Items []int
	calls *[]string
}

func (s *countState) List() []int       { *s.calls = append(*s.calls, "List"); return s.Items }
func (s *countState) Self() *countState { *s.calls = append(*s.calls, "Self"); return s }
func (s *countState) Add(a, b int) int  { *s.calls = append(*s.calls, "Add"); return a + b }

// TestStateMethodRunsOnce: a method of the state runs one time for a page and one
// time for an update, and only if a part that runs has its name.
func TestStateMethodRunsOnce(t *testing.T) {
	const used = `{{range .Items}}<i>{{len $.List}}{{.}}</i>{{end}}`
	for _, c := range []struct {
		page string
		want []string
	}{
		{used, []string{"List"}},
		{`{{.List}}{{if .List}}{{$.List}}{{end}}{{range .List}}{{end}}`, []string{"List"}},
		{`{{if .Show}}{{.List}}{{end}}`, nil},
		{`{{.Self.Name}}{{$.Self.Name}}`, []string{"Self"}},
		{`{{.Self.Add 1 2}}{{$.Self.Add 1 2}}`, []string{"Self", "Add", "Add"}},
		{`{{.Add 1 2}}`, []string{"Add"}},
		{`{{$root := .}}{{range .Items}}{{len $root.List}}{{end}}`, []string{"List"}},
		{`{{$a := $}}{{$b := $a}}{{range .Items}}{{with $b}}{{len .List}}{{end}}{{len ($).List}}{{end}}{{(.).List}}`, []string{"List"}},
		{`{{with $x := .}}{{range .Items}}{{len $x.List}}{{end}}{{len .List}}{{end}}`, []string{"List"}},
		{`{{define "a"}}{{.List}}{{end}}{{$root := .}}{{range .Items}}{{template "a" ($)}}{{template "a" $root}}{{end}}`, []string{"List"}},
		{`{{define "a"}}{{$.List}}{{.}}{{end}}{{range .Items}}{{template "a" .}}{{end}}`, []string{"List"}},
	} {
		var calls []string
		state := &countState{Items: make([]int, 1000), calls: &calls}
		tmpl := Must(Must(New("page")).Parse(c.page))
		if err := tmpl.Execute(io.Discard, state); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(calls, c.want) {
			t.Errorf("%s: the page calls %q, want %q", c.page, calls, c.want)
		}
		clone, err := tmpl.Clone() // each session has a clone
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			calls = nil
			if err := clone.ExecuteUpdates(io.Discard, state); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(calls, c.want) {
				t.Errorf("%s: an update calls %q, want %q", c.page, calls, c.want)
			}
		}
	}
}

type failState struct {
	Mode string
	N    int
	Next *failState
}

func (s failState) Value() (string, error) {
	switch s.Mode {
	case "error":
		return "secret", errors.New("secret: no database")
	case "panic":
		panic("secret: bang")
	}
	return "value", nil
}

// TestStateErrorStopsTheUpdate: an update with an error sends nothing and keeps
// the server copy. The next good update has all changes.
func TestStateErrorStopsTheUpdate(t *testing.T) {
	tmpl := Must(Must(New("page")).Parse(`<b>{{.N}}</b>{{.Value}}{{if eq .Mode "nil"}}{{.Next.N}}{{end}}`))
	update := func(s failState) (string, error) {
		var b bytes.Buffer
		err := tmpl.ExecuteUpdates(&b, s)
		return b.String(), err
	}
	if _, err := update(failState{N: 1}); err != nil {
		t.Fatal(err)
	}
	for i, mode := range []string{"error", "panic", "nil"} {
		copy := tmpl.lastTree
		if msg, err := update(failState{Mode: mode, N: 10 + i}); err == nil || msg != "" || tmpl.lastTree != copy {
			t.Errorf("%s: message %q, error %v", mode, msg, err)
		}
		if msg, err := update(failState{N: 20 + i}); err != nil || msg != fmt.Sprintf(`{"0":"%d"}`, 20+i) {
			t.Errorf("after %s: message %q, error %v", mode, msg, err)
		}
	}
}

type failController struct{}

func (failController) Mount(s failState, ctx *Context) (failState, error) {
	s.Mode = ctx.GetString("mode")
	return s, nil
}

func (failController) Go(s failState, _ *Context) (failState, error) {
	s.Mode = "error"
	return s, nil
}

// TestErrorPageHasNoGoError: the answer to a request has a fixed text. Only the
// log has the error with the file and the line.
func TestErrorPageHasNoGoError(t *testing.T) {
	old := slog.Default()
	defer slog.SetDefault(old)

	tmpl := Must(Must(New("page")).Parse(`<b>{{.N}}</b>{{.Value}}`))
	srv := httptest.NewServer(tmpl.Handle(failController{}, AsState(&failState{})))
	defer srv.Close()
	for _, c := range []struct {
		name, method, accept, body string
	}{
		{"page", http.MethodGet, "text/html", ""},
		{"first tree", http.MethodGet, "application/json", ""},
		{"action", http.MethodPost, "application/json", `{"action":"go"}`},
	} {
		var log syncBuffer
		slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
		req, err := http.NewRequest(c.method, srv.URL+"/?mode=error", strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", c.accept)
		if c.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusInternalServerError || !strings.Contains(string(body), "An error occurred") ||
			strings.Contains(string(body), "secret") || strings.Contains(string(body), "Value") {
			t.Errorf("%s: %d %s", c.name, res.StatusCode, body)
		}
		if !strings.Contains(log.String(), "page:1:15") || !strings.Contains(log.String(), "no database") {
			t.Errorf("%s: the log has no error with its place: %s", c.name, log.String())
		}
	}
}

type plainState struct {
	Title string `json:"title"`
	Any   any
}

// TestHandleReportsMissingName: Handle stops for a name that the state does not
// have. TestCheckNames in internal/parse has the rules.
func TestHandleReportsMissingName(t *testing.T) {
	for _, c := range []struct {
		page string
		want []string // none when Handle must pass
	}{
		{"<p>\n{{if false}}{{.Titel}}{{end}}", []string{"page:2: {{.Titel}}: livetemplate.plainState has no field or method Titel"}},
		{"{{.title}}", []string{"{{.title}}", "the name in Go, which is Title"}},
		{"{{.A}}\n{{range .B}}{{end}}", []string{"page:1: {{.A}}", "page:2: {{.B}}"}},
		{"{{.Any.Deep.Name}}{{.Title}}{{.lvt.DevMode}}", nil},
	} {
		tmpl := Must(Must(New("page")).Parse(c.page))
		got := func() (got string) {
			defer func() {
				if r := recover(); r != nil {
					got = fmt.Sprint(r)
				}
			}()
			tmpl.Handle(&struct{}{}, AsState(&plainState{}))
			return ""
		}()
		if (got == "") != (len(c.want) == 0) {
			t.Errorf("%s: %q", c.page, got)
		}
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: %q does not have %q", c.page, got, want)
			}
		}
	}
}

// TestHandleOfOtherStates: the state can also be a map, a list or a number.
func TestHandleOfOtherStates(t *testing.T) {
	type list []string
	for _, c := range []struct {
		page  string
		state State
	}{
		{`{{.a}}{{.lvt.DevMode}}`, AsState(&map[string]any{"a": "ok "})},
		{`{{range .}}{{.}} {{end}}`, AsState(&list{"ok"})},
		{`{{if eq . 7}}ok {{end}}`, AsState(func() *int { n := 7; return &n }())},
	} {
		tmpl := Must(Must(New("page")).Parse(c.page))
		w := httptest.NewRecorder()
		tmpl.Handle(&struct{}{}, c.state).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ok ") {
			t.Errorf("%s: %d %s", c.page, w.Code, w.Body.String())
		}
	}
}

// TestDollarIsThePage: $ is the state of the page in each template.
func TestDollarIsThePage(t *testing.T) {
	const page = `{{define "called"}}<i>{{.Name}} of {{$.Title}}</i>{{end}}` +
		`{{define "self"}}<b>{{.Name}} of {{$.Title}}{{$.Hint "h"}}{{with .Boss}}{{template "self" .}}{{end}}</b>{{end}}` +
		`{{template "called" .User}}{{template "self" .PUser}}`
	const want = `<i>u of T&lt;</i><b>p of T&lt;hint-h<b>boss of T&lt;hint-h</b></b>`
	got, update, pageErr, updateErr := pageAndUpdate(t, Must(Must(New("page")).Parse(page)), func() any { return newPageState() }, nil)
	if err := errors.Join(pageErr, updateErr); err != nil {
		t.Fatal(err)
	}
	if got != want || update != want {
		t.Errorf("the page is  %s\nan update is %s\nwant         %s", got, update, want)
	}
}

type valState struct {
	Title string
	User  statePerson
}

func (s valState) Val() string { return "sval" }

// TestOneProgramForEachType: an app can call Handle in each request. Only the
// first one compiles the page for the type of the state.
func TestOneProgramForEachType(t *testing.T) {
	page := strings.Repeat(`<p class="{{.Title}}">{{.Val}}{{with .User}}{{.Name}}{{end}}</p>`, 300)
	tmpl := Must(Must(New("page", WithMetricsDisabled())).Parse(page))
	allocations := func(requests int) uint64 {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		var wg sync.WaitGroup
		for range requests {
			wg.Go(func() {
				clone, err := tmpl.Clone()
				if err != nil {
					t.Error(err)
					return
				}
				h := clone.Handle(&struct{}{}, AsState(&valState{}))
				defer func() { _ = h.Shutdown(t.Context()) }()
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
				if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "sval") {
					t.Errorf("%d %.200s", w.Code, w.Body.String())
				}
			})
		}
		wg.Wait()
		runtime.ReadMemStats(&after)
		return (after.Mallocs - before.Mallocs) / uint64(requests)
	}
	first := allocations(1)
	next := allocations(50)
	t.Logf("the first request makes %d allocations, and each next one %d", first, next)
	if next > first/3 {
		t.Errorf("a request makes %d allocations, and the first one %d", next, first)
	}
}

// TestFuncsWhileAPageRuns: Funcs on one session and a page of another one read no
// map that the other one writes. Run it with -race.
func TestFuncsWhileAPageRuns(t *testing.T) {
	one := template.FuncMap{"one": func() int { return 1 }}
	for range 20 {
		tmpl := Must(Must(New("page")).Funcs(one).Parse(`{{.Title}}{{.Val}}{{one}}`))
		var wg sync.WaitGroup
		for range 4 {
			clone, err := tmpl.Clone()
			if err != nil {
				t.Fatal(err)
			}
			wg.Go(func() { clone.Funcs(one) })
			wg.Go(func() {
				if err := clone.Execute(io.Discard, valState{}); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}
}

// TestFuncsOfTwoClones: a page that compiles later has the functions of both.
func TestFuncsOfTwoClones(t *testing.T) {
	number := func(n int) func() int { return func() int { return n } }
	tmpl := Must(Must(New("page")).Funcs(template.FuncMap{"a": number(1), "b": number(1)}).Parse(`{{.Val}} {{a}} {{b}}`))
	for name, n := range map[string]int{"a": 2, "b": 3} {
		clone, err := tmpl.Clone()
		if err != nil {
			t.Fatal(err)
		}
		clone.Funcs(template.FuncMap{name: number(n)})
	}
	var page bytes.Buffer
	if err := tmpl.Execute(&page, valState{}); err != nil || !strings.Contains(page.String(), "sval 2 3") {
		t.Errorf("%s %v", page.String(), err)
	}
}
