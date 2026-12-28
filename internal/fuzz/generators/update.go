package generators

import (
	"fmt"
	"html/template"
	"iter"
	"maps"
	"reflect"
	"strings"

	"pgregory.net/rapid"
)

// UpdateCase is a template and the states that one page goes through. Each
// state is a change of the state before it, so that lists keep rows: two
// states that are drawn alone share none. The values are strings and
// booleans, which JSON keeps, so that a case can be saved.
type UpdateCase struct {
	Template string
	States   []map[string]any
}

// Shapes that GenUpdateCase does not draw yet:
//   - links, styles, scripts and typed values (none: TestEscapeParityLive has them)
//   - a range inside a key (none: the saved case list-in-a-key has it)
//   - what the user types, picks or focuses between two updates (M4b Phase B)
//   - open dialogs and popovers, MathML and the attributes of the client (M5)

var (
	// The first value is the simplest: rapid shortens a failure to it.
	updateTexts = []string{"a", "b", "", "c & d", `"e"`, "<b>f</b>", "it's", "1+1", " ", "\nb"}
	// Keys with and without a special character stand in turns, because the old
	// bugs needed both in one list. A row that is not saved has no ID. The last
	// two are one key in a browser, which reads a carriage return as a line feed.
	updateKeys = []string{"a", "a&", "b", `b"`, "c", "c<", "", "d'", "d", "e+", "e", "f&amp;", "a\n", "a\r"}
)

// UpdateFuncs are the functions that a drawn template can call.
var UpdateFuncs = template.FuncMap{
	"each": func(rows any) iter.Seq[any] {
		return func(yield func(any) bool) {
			for _, row := range reflect.ValueOf(rows).Seq2() {
				if !yield(row.Interface()) {
					return
				}
			}
		}
	},
	"byID": func(rows []map[string]any) map[string]any {
		byID := map[string]any{}
		for _, row := range rows {
			byID[row["ID"].(string)] = row
		}
		return byID
	},
	"raw": func(text string) template.HTML { return template.HTML(text) },
}

// choices are numbers that a part of a case is made from. Only these are
// drawn, without a look at the rest of the case, and 0 is the simplest choice.
// So rapid can leave a part out or make a number smaller, and the other parts
// stay the same.
type choices struct {
	numbers []int
	next    int
}

func genChoices(n int) *rapid.Generator[*choices] {
	return rapid.Map(rapid.SliceOfN(rapid.IntRange(0, 839), n, n), func(numbers []int) *choices { // 839+1 divides by most of the numbers that pick gets
		return &choices{numbers: numbers}
	})
}

// pick gives a number under n. When the numbers are used up, it is 0.
func (c *choices) pick(n int) int {
	if c.next == len(c.numbers) {
		return 0
	}
	c.next++
	return c.numbers[c.next-1] % n
}

func (c *choices) yes() bool    { return c.pick(2) == 1 }
func (c *choices) text() string { return updateTexts[c.pick(len(updateTexts))] }

// GenUpdateCase draws a template and between two and six states.
func GenUpdateCase() *rapid.Generator[UpdateCase] {
	return rapid.Custom(func(t *rapid.T) UpdateCase {
		g := &updateGen{}
		var parts []part
		state := map[string]any{}
		// The numbers of a part and of its first values are drawn together, so
		// that rapid can remove a part.
		draw := func(name string, least, most int, make func(*choices) part) (html string) {
			for _, c := range rapid.SliceOfN(genChoices(180), least, most).Draw(t, name) {
				p := make(&choices{numbers: c.numbers[:40]})
				p.fill(&choices{numbers: c.numbers[40:]}, state)
				parts = append(parts, p)
				html += p.html
			}
			return html
		}
		html := draw("parts", 1, 4, func(c *choices) part { return g.part(c, 0) })
		// A page can be only a list, with no element around it.
		if len(parts) > 1 || !strings.HasPrefix(html, "{{range") {
			html = "<div>" + html + "</div>"
		}
		if rapid.SampledFrom([]bool{false, false, false, true}).Draw(t, "is full page") {
			html = strings.Replace(draw("full page", 1, 1, g.fullPage), "{content}", html, 1)
		}
		c := UpdateCase{Template: html + g.templates, States: []map[string]any{state}}
		changes := rapid.SliceOfN(genChoices(50), 1, 3)
		for _, update := range rapid.SliceOfN(changes, 1, 5).Draw(t, "updates") {
			state = maps.Clone(state)
			for _, change := range update {
				parts[change.pick(len(parts))].change(change, state)
			}
			c.States = append(c.States, state)
		}
		return c
	})
}

// part is a piece of a template. fill gives its values in a state, and change
// makes one change to them.
type part struct {
	html         string
	fill, change func(c *choices, state map[string]any)
}

// together has the values of some parts. A change is a change of one of them.
func together(html string, parts ...part) part {
	return part{html,
		func(c *choices, state map[string]any) {
			for _, p := range parts {
				p.fill(c, state)
			}
		},
		func(c *choices, state map[string]any) {
			if len(parts) > 0 {
				parts[c.pick(len(parts))].change(c, state)
			}
		}}
}

func textPart(html, name string) part {
	set := func(c *choices, state map[string]any) { state[name] = c.text() }
	return part{html, set, set}
}

func flagPart(name string) part {
	return part{"",
		func(c *choices, state map[string]any) { state[name] = !c.yes() },
		func(c *choices, state map[string]any) { state[name] = !state[name].(bool) }}
}

type updateGen struct {
	names     int
	templates string // the {{define}}s
}

func (g *updateGen) name(prefix string) string {
	g.names++
	return fmt.Sprintf("%s%d", prefix, g.names)
}

// deepest is the depth of a part that holds no other part.
const deepest = 2

func (g *updateGen) part(c *choices, depth int) part {
	kinds := []func(*choices, int) part{g.listInElement, g.list, g.text, g.oneRow, g.branch, g.box, g.call, g.with, g.number}
	if depth == deepest {
		kinds = kinds[:4]
	}
	return kinds[c.pick(len(kinds))](c, depth)
}

func (g *updateGen) text(c *choices, _ int) part {
	name := g.name("T")
	return textPart(fmt.Sprintf([]string{
		"<p>{{.%s}}</p>", `<p title="{{.%s}}">x</p>`, "{{.%s}} ", "<pre>{{.%s}}</pre>", "<p>{{raw .%s}}</p>",
		`<input type="number" name="n" value="{{.%s}}">`,
	}[c.pick(6)], name), name)
}

func (g *updateGen) with(c *choices, _ int) part {
	name := g.name("With")
	if c.yes() {
		return textPart("{{with $x := ."+name+"}}<p>{{$x}}</p>{{else}}<i>none</i>{{end}}", name)
	}
	return textPart("{{with ."+name+"}}<p>{{.}}</p>{{else}}<i>none</i>{{end}}", name)
}

// number is a loop over a number, which is the length of a text.
func (g *updateGen) number(_ *choices, _ int) part {
	name := g.name("Len")
	return textPart("<ol>{{range $i := len ."+name+`}}<li data-key="n{{$i}}">{{$i}}</li>{{end}}</ol>`, name)
}

// branch is an {{if}}, sometimes with an {{else}}, and an {{else if}} before it.
func (g *updateGen) branch(c *choices, depth int) part {
	in := []part{g.part(c, depth+1)}
	add := func(html, when string) string {
		in = append(in, g.part(c, depth+1))
		return html + "{{else" + when + "}}" + in[len(in)-1].html
	}
	name := g.name("If")
	flags := []part{flagPart(name)}
	html := "{{if ." + name + "}}" + in[0].html
	n := c.pick(4)
	if n == 3 {
		name := g.name("If")
		flags = append(flags, flagPart(name))
		html = add(html, " if ."+name)
	}
	if n >= 2 {
		html = add(html, "")
	}
	return together(html+"{{end}}", append(in, flags...)...)
}

// boxes are elements around other parts.
var boxes = []string{
	`<section title="{{.{text}}}">{content}</section>`,
	`<div{{if .{flag}}} hidden{{end}} class="x {{.{text}}}">{content}</div>`,
	`<div data-key="{{.{text}}}">{content}</div>`,
	`<details{{if .{flag}}} open{{end}}><summary>{{.{text}}}</summary>{content}</details>`,
	`<template>{content}</template>`,
	`<fieldset{{if .{flag}}} disabled{{end}}>{content}<button name="save" value="{{.{text}}}">Save</button></fieldset>`,
	`<dialog id="d">{content}</dialog>`,
	`<x-box>{content}</x-box>`,
}

func (g *updateGen) box(c *choices, depth int) part {
	in := g.part(c, depth+1)
	box := g.withFields(boxes[c.pick(len(boxes))])
	return together(strings.Replace(box.html, "{content}", in.html, 1), in, box)
}

// withFields gives {text} and {flag} the names of new fields of the state.
func (g *updateGen) withFields(html string) part {
	var parts []part
	if strings.Contains(html, "{text}") {
		name := g.name("T")
		html = strings.ReplaceAll(html, "{text}", name)
		parts = append(parts, textPart("", name))
	}
	if strings.Contains(html, "{flag}") {
		name := g.name("If")
		html = strings.ReplaceAll(html, "{flag}", name)
		parts = append(parts, flagPart(name))
	}
	return together(html, parts...)
}

// call puts a part in a template of its own, and shows it one or two times.
func (g *updateGen) call(c *choices, depth int) part {
	p := g.part(c, depth+1)
	p.html = strings.Repeat(g.define(p.html), 1+c.pick(2))
	return p
}

// define adds a template, and returns the call of it.
func (g *updateGen) define(html string) string {
	name := g.name("t")
	g.templates += `{{define "` + name + `"}}` + html + "{{end}}"
	return `{{template "` + name + `" .}}`
}

// fullPage is what stands around the {content} of a page.
func (g *updateGen) fullPage(c *choices) part {
	return g.withFields("<!DOCTYPE html>" +
		[]string{"<html>", `<html lang="{{.{text}}}">`, `<html lang="en"{{if .{flag}}} class="dark"{{end}}>`}[c.pick(3)] +
		"<head>" + []string{"<title>t</title>", "<title>{{.{text}}}</title>", "<title>{{if .{flag}}}dark {{end}}t</title>"}[c.pick(3)] + "</head>" +
		[]string{"<body>", `<body class="page {{.{text}}}">`, `<body{{if .{flag}}} data-dark{{end}} title="{{.{text}}}">`}[c.pick(3)] +
		"{content}</body></html>")
}
