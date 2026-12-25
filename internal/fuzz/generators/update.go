package generators

import (
	"fmt"
	"html/template"
	"iter"
	"maps"
	"reflect"
	"slices"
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

// Shapes that GenUpdateCase does not draw yet, with the milestone that adds
// each:
//   - links, styles, scripts and typed values (none: TestEscapeParityLive has them)
//   - a range inside a key (none: the saved case list-in-a-key has it)
//   - {{template}}, {{block}}, {{else if}}, and a {{with}} around more than a
//     value (M3a)
//   - rows of more than one element, rows with text beside the element, lists
//     more than two levels deep, and two rows with one key (M3b)
//   - a full page with <head>, and a title (M4)
//   - forms, inputs and the attributes of the client (M5)

var (
	// The first value is the simplest: rapid shortens a failure to it.
	updateTexts = []string{"a", "b", "", "c & d", `"e"`, "<b>f</b>", "it's", "1+1"}
	// Keys with and without a special character stand in turns, because the old
	// bugs needed both in one list. A row that is not saved has no ID. The last
	// two are one key in a browser, which reads a carriage return as a line feed.
	updateKeys = []string{"a", "a&", "b", `b"`, "c", "c<", "", "d'", "d", "e+", "e", "f&amp;", "a\n", "a\r"}
	// Most lists have a key that the client reads, because the client changes
	// only rows for these. "" is a list without a key.
	updateKeyAttrs = []string{
		` data-key="{{.ID}}"`, ` data-key="row-{{.ID}}"`, ` data-key="{{if .ID}}{{.ID}}{{end}}"`,
		` id="{{.Text}}" data-key="{{.ID}}"`, ` data-user-id="{{.ID}}"`, ` data-key="{{.ID}}{{.Text}}"`, ` id="{{.ID}}"`, "",
	}
)

// UpdateFuncs are the functions that a drawn template can call.
var UpdateFuncs = template.FuncMap{"each": func(rows any) iter.Seq[any] {
	return func(yield func(any) bool) {
		for _, row := range reflect.ValueOf(rows).Seq2() {
			if !yield(row.Interface()) {
				return
			}
		}
	}
}}

// choices are numbers that a part of a case is made from. Only these are
// drawn, without a look at the rest of the case, and 0 is the simplest choice.
// So rapid can leave a part out or make a number smaller, and the other parts
// stay the same.
type choices struct {
	numbers []int
	next    int
}

func genChoices(n int) *rapid.Generator[*choices] {
	return rapid.Map(rapid.SliceOfN(rapid.IntRange(0, 839), n, n), func(numbers []int) *choices { // 839+1 divides by 2 to 8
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
		for _, c := range rapid.SliceOfN(genChoices(150), 1, 4).Draw(t, "parts") {
			p := g.part(&choices{numbers: c.numbers[:15]}, 0)
			p.fill(&choices{numbers: c.numbers[15:]}, state)
			parts = append(parts, p)
		}
		c := UpdateCase{States: []map[string]any{state}}
		for _, p := range parts {
			c.Template += p.html
		}
		// A page can be only a list, with no element around it.
		if len(parts) > 1 || !strings.HasPrefix(c.Template, "{{range") {
			c.Template = "<div>" + c.Template + "</div>"
		}
		changes := rapid.SliceOfN(genChoices(40), 1, 3)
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

type updateGen struct{ names int }

func (g *updateGen) name(prefix string) string {
	g.names++
	return fmt.Sprintf("%s%d", prefix, g.names)
}

func (g *updateGen) part(c *choices, depth int) part {
	kinds := []func(*choices, int) part{g.listInElement, g.list, g.text, g.branch, g.with, g.number}
	return kinds[c.pick(len(kinds))](c, depth)
}

func (g *updateGen) text(c *choices, _ int) part {
	name := g.name("T")
	return textPart(fmt.Sprintf([]string{"<p>{{.%s}}</p>", `<p title="{{.%s}}">x</p>`, "{{.%s}} "}[c.pick(3)], name), name)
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

func textPart(html, name string) part {
	set := func(c *choices, state map[string]any) { state[name] = c.text() }
	return part{html, set, set}
}

func (g *updateGen) branch(c *choices, depth int) part {
	name := g.name("If")
	inner := []func(*choices, int) part{g.listInElement, g.list, g.text, g.branch}
	if depth > 0 {
		inner = inner[:3]
	}
	in := []part{inner[c.pick(len(inner))](c, depth+1)}
	html := "{{if ." + name + "}}" + in[0].html
	if c.yes() {
		in = append(in, inner[c.pick(len(inner))](c, depth+1))
		html += "{{else}}" + in[1].html
	}
	return part{html + "{{end}}",
		func(c *choices, state map[string]any) {
			state[name] = !c.yes()
			for _, p := range in {
				p.fill(c, state)
			}
		},
		func(c *choices, state map[string]any) {
			if i := c.pick(len(in) + 1); i < len(in) {
				in[i].change(c, state)
			} else {
				state[name] = !state[name].(bool)
			}
		}}
}

func (g *updateGen) listInElement(c *choices, depth int) part {
	p := g.list(c, depth)
	p.html = "<ul>" + []string{"", "<li>head</li>"}[c.pick(2)] + p.html + "</ul>"
	return p
}

// list is a {{range}}. A row has a key, a text, a note behind a condition and,
// at the top level, sometimes a list of its own. Sometimes a condition stands
// around the whole row, or a {{continue}} or {{break}} ends the row or the list.
func (g *updateGen) list(c *choices, depth int) part {
	name := g.name("L")
	stop := "{{if not .Show}}%s{{" + []string{"continue", "break"}[c.pick(2)] + "}}{{end}}"
	shown := c.pick(8)
	html := "<li" + updateKeyAttrs[c.pick(len(updateKeyAttrs))] + ">{{.Text}}"
	if shown == 5 {
		html += fmt.Sprintf(stop, "</li>")
	}
	html += "{{if .Mark}}<b>{{.Note}}</b>{{end}}"
	otherwise := c.yes()
	var sub *part
	if depth == 0 && c.pick(4) == 3 {
		p := g.listInElement(c, depth+1)
		sub = &p
		html += p.html
	}
	html += "</li>"
	switch shown {
	case 6:
		html = fmt.Sprintf(stop, "") + html
	case 7:
		html = "{{if .Show}}" + html + "{{end}}"
	}
	source := []string{".", ".", ".", "each ."}[c.pick(4)]
	html = "{{range " + source + name + "}}" + html
	if otherwise {
		html += "{{else}}<li>none</li>"
	}
	newRow := func(c *choices, rows []map[string]any) map[string]any {
		free := slices.DeleteFunc(slices.Clone(updateKeys), func(k string) bool {
			return slices.ContainsFunc(rows, func(r map[string]any) bool { return r["ID"] == k })
		})
		row := map[string]any{"ID": free[c.pick(len(free))], "Text": c.text(), "Mark": c.yes(), "Note": c.text(), "Show": c.pick(4) != 3}
		if sub != nil {
			sub.fill(c, row)
		}
		return row
	}
	return part{html + "{{end}}",
		func(c *choices, state map[string]any) {
			rows := []map[string]any{}
			for range c.pick(6) {
				rows = append(rows, newRow(c, rows))
			}
			state[name] = rows
		},
		func(c *choices, state map[string]any) {
			rows := slices.Clone(state[name].([]map[string]any))
			change := "add"
			if len(rows) > 0 {
				change = []string{"move", "remove", "add", "text", "row", "spread", "clear"}[c.pick(7)]
				if sub != nil && c.yes() {
					change = "row" // the list in the row
				}
			}
			at := c.pick(len(rows) + 1)
			i := min(at, len(rows)-1)
			switch change {
			case "move":
				row := rows[i]
				rows = slices.Delete(rows, i, i+1)
				rows = slices.Insert(rows, c.pick(len(rows)+1), row)
			case "remove":
				rows = slices.Delete(rows, i, i+1)
			case "add":
				if len(rows) < 8 {
					rows = slices.Insert(rows, at, newRow(c, rows))
				}
			case "spread": // new rows in so many places that core sends the full list
				for i := 0; i <= len(rows) && len(rows) < 10; i += 2 {
					rows = slices.Insert(rows, i, newRow(c, rows))
				}
			case "clear":
				rows = []map[string]any{}
			default:
				row := maps.Clone(rows[i])
				switch {
				case change == "row" && sub != nil:
					sub.change(c, row)
				case change == "row":
					flag := []string{"Mark", "Show"}[c.pick(2)]
					row[flag] = !row[flag].(bool)
				default:
					row[[]string{"Text", "Note"}[c.pick(2)]] = c.text()
				}
				rows[i] = row
			}
			state[name] = rows
		}}
}
