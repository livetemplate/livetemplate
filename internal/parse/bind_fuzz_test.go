package parse

import (
	"bytes"
	"html/template"
	"maps"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// scopeNode is the state of a page, and each value in it. So a drawn template can
// read the same names from each value, and only the text shows which one it read.
type scopeNode struct {
	Name  string
	Boss  *scopeNode
	Kids  []scopeNode
	calls *int // how often Val ran, only for the state
}

func (n scopeNode) Val() string {
	if n.calls != nil {
		*n.calls++
	}
	return "val-" + n.Name
}

func (n scopeNode) Long() bool { return len(n.Name)%2 == 0 }

// scopeGen draws a template that sets, hides and changes two variables.
type scopeGen struct {
	t      *rapid.T
	called bool // in a called template $ is not what it is in Go (decision 9 of M3a)
}

func (g *scopeGen) of(name string, from ...string) string {
	return rapid.SampledFrom(from).Draw(g.t, name)
}

// value draws one of the values that this part of the template can read.
func (g *scopeGen) value(vars map[string]bool) string {
	from := []string{"."}
	if !g.called {
		from = append(from, "$")
	}
	return g.of("value", append(from, slices.Sorted(maps.Keys(vars))...)...)
}

// member draws a name of a value, also with the value in brackets.
func (g *scopeGen) member(vars map[string]bool, name string) string {
	switch v := g.value(vars); {
	case rapid.Bool().Draw(g.t, "brackets"):
		return "(" + v + ")." + name
	case v == ".":
		return "." + name
	default:
		return v + "." + name
	}
}

// node draws a value or its boss.
func (g *scopeGen) node(vars map[string]bool) string {
	switch g.of("node", "value", "brackets", "boss") {
	case "value":
		return g.value(vars)
	case "brackets":
		return "(" + g.value(vars) + ")"
	}
	return g.member(vars, "Boss")
}

func (g *scopeGen) body(depth int, around map[string]bool) string {
	vars := maps.Clone(around)
	var b strings.Builder
	kinds := []string{"val", "name", "declare", "declare", "assign"}
	if depth > 0 {
		kinds = append(kinds, "if", "with", "with $", "range", "range $", "if $")
		if !g.called {
			kinds = append(kinds, "call")
		}
	}
	for range rapid.IntRange(1, 4).Draw(g.t, "parts") {
		name := g.of("variable", "$a", "$b")
		inner := maps.Clone(vars)
		inner[name] = true
		switch g.of("kind", kinds...) {
		case "val":
			b.WriteString("{{" + g.member(vars, "Val") + "}} ")
		case "name":
			b.WriteString("{{" + g.member(vars, "Name") + "}} ")
		case "declare":
			b.WriteString("{{" + name + " := " + g.node(vars) + "}}")
			vars[name] = true
		case "assign":
			if vars[name] {
				b.WriteString("{{" + name + " = " + g.node(vars) + "}}")
			}
		case "if":
			b.WriteString("{{if " + g.member(vars, "Long") + "}}" + g.body(depth-1, vars) + "{{else}}{{" + g.member(vars, "Val") + "}}" + g.body(depth-1, vars) + "{{end}}")
		case "if $":
			b.WriteString("{{if " + name + " := " + g.node(vars) + "}}" + g.body(depth-1, inner) + "{{end}}")
		case "with":
			b.WriteString("{{with " + g.node(vars) + "}}" + g.body(depth-1, vars) + "{{end}}")
		case "with $":
			b.WriteString("{{with " + name + " := " + g.node(vars) + "}}" + g.body(depth-1, inner) + "{{end}}")
		case "range":
			b.WriteString("{{range " + g.member(vars, "Kids") + "}}" + g.body(depth-1, vars) + "{{end}}")
		case "range $":
			b.WriteString("{{range " + name + " := " + g.member(vars, "Kids") + "}}" + g.body(depth-1, inner) + "{{end}}")
		case "call":
			b.WriteString(`{{template "called" ` + g.node(vars) + "}}")
		}
	}
	return b.String()
}

// TestFuzzVariables: a variable, a dot and $ have the value that they have in Go, in
// each scope. A method of the state runs one time, by each way to the state.
func TestFuzzVariables(t *testing.T) {
	kid := func(name string) scopeNode {
		return scopeNode{Name: name, Boss: &scopeNode{Name: "boss of " + name}}
	}
	check := func(rt *rapid.T) {
		called := (&scopeGen{t: rt, called: true}).body(1, map[string]bool{})
		text := `{{define "called"}}` + called + "{{end}}<p></p>" + (&scopeGen{t: rt}).body(3, map[string]bool{})
		calls := 0
		state := kid("state")
		state.calls = &calls
		state.Kids = []scopeNode{kid("one"), kid("three")}
		state.Boss.Kids = []scopeNode{kid("four")}
		for _, n := range []*scopeNode{state.Boss, state.Boss.Kids[0].Boss, state.Kids[0].Boss, state.Kids[1].Boss} {
			n.Boss = &scopeNode{Name: "top"}
			n.Boss.Boss = n.Boss
		}
		var want bytes.Buffer
		if err := template.Must(template.New("page").Parse(text)).Execute(&want, &state); err != nil {
			rt.Fatalf("%s\n%v", text, err)
		}
		p, err := Parse(text, nil)
		if err != nil {
			rt.Fatalf("%s\n%v", text, err)
		}
		if err := p.Prepare(dataOf(&state)); err != nil {
			rt.Fatalf("%s\n%v", text, err)
		}
		calls = 0
		var page bytes.Buffer
		if _, err := p.first(&page, dataOf(&state)); err != nil {
			rt.Fatalf("%s\n%v", text, err)
		}
		if page.String() != want.String()+"</div>" {
			rt.Fatalf("%s\n got %s\nwant %s", text, page.String(), want.String())
		}
		if calls > 1 && !strings.Contains(text, " = ") {
			rt.Fatalf("%s\nthe method ran %d times", text, calls)
		}
	}
	// A fault in a scope needs a rare template: about one in 200 shows it.
	for range 20 {
		rapid.Check(t, check)
	}
}
