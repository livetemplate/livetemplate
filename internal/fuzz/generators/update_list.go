package generators

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

// view is one way to show rows. In its HTML, {key} is the key of a row, {content}
// what is in it, and {chosen} the mark of the row that the page chose.
type view struct {
	around []string // the elements around the {rows}
	row    string
	second string // an element that can stand after a row
	chosen string
	inner  *view // how a row shows a list of its own, at the {rows} in it
	html   bool  // a row can have elements in it
	text   bool  // a text can stand beside a row
}

var (
	tableRows = view{
		around: []string{
			"<table>{rows}</table>", "<table><tbody>{rows}</tbody></table>",
			"<table><thead><tr><th>h</th></tr></thead>{rows}</table>", "<table><tr><th>h</th></tr>{rows}</table>",
			"<table><caption>c</caption>{rows}<tfoot><tr><td>f</td></tr></tfoot></table>",
		},
		row:    "<tr{key}><td>{content}</td>{{if .Mark}}<td>{{.Note}}</td>{{end}}</tr>",
		second: "<tr{key}><td>{{.Note}}</td></tr>", html: true,
	}
	options = view{
		around: []string{
			`<select name="s">{rows}</select>`, `<select name="s"><option>head</option>{rows}</select>`,
			`<select name="s"><optgroup label="g">{rows}</optgroup></select>`,
		},
		row: `<option{key} value="{{.ID}}"{chosen}>{content}</option>`, second: "<option{key}>{{.Note}}</option>", chosen: " selected",
	}
	views = []view{
		{
			around: []string{"<ul>{rows}</ul>", "<ul><li>head</li>{rows}</ul>", "<ul>{rows}<li>foot</li></ul>"},
			row:    "<li{key}>{content}</li>", second: "<li{key}>{{.Note}}</li>", html: true, text: true,
		},
		tableRows,
		options,
		{
			around: []string{
				`<select name="s" multiple>{rows}</select>`,
				`<input name="q" list="d"><datalist id="d">{rows}</datalist>`,
			},
			row: `<option{key} value="{{.ID}}"{{if .Mark}} selected{{end}}>{content}</option>`, second: "<option{key}>{{.Note}}</option>",
		},
		{
			around: []string{"<form>{rows}</form>"},
			row:    `<label{key}><input type="radio" name="r" value="{{.ID}}"{chosen}>{content}</label>`, second: "<label{key}>{{.Note}}</label>", chosen: " checked",
		},
		{
			around: []string{"<dl>{rows}</dl>"},
			row:    "<dt{key}>{content}</dt><dd>{{.Note}}</dd>", second: "<dd{key}>{{.Note}}</dd>", html: true,
		},
		{
			around: []string{"<svg>{rows}</svg>"},
			row:    `<g{key}><circle r="{{.Note}}"/><text>{content}</text></g>`, second: "<g{key}><text>{{.Note}}</text></g>",
		},
		{
			around: []string{`<select name="s">{rows}</select>`},
			row:    `<optgroup{key} label="{{.Text}}">{rows}</optgroup>`, second: "<option{key}>{{.Note}}</option>", inner: &options,
		},
		{
			around: tableRows.around[:1],
			row:    "<tbody{key}><tr><th>{content}</th></tr>{rows}</tbody>", second: tableRows.second, inner: &tableRows,
		},
	}
)

var (
	// Most lists have a key that the client reads, because the client changes
	// only rows for these. "" is a list without a key.
	rowKeys = []string{
		` data-key="{{.ID}}"`, ` data-key="row-{{.ID}}"`, ` data-key="{{if .ID}}{{.ID}}{{end}}"`,
		` id="{{.Text}}" data-key="{{.ID}}"`, ` data-user-id="{{.ID}}"`, ` data-key="{{.ID}}{{.Text}}"`, ` id="{{.ID}}"`, "",
		` data-key="{{.ID}}" class="{{.Note}}"`, ` data-key="{{.ID}}"{{if .Mark}} hidden{{end}}`, ` data-key="{{$i}}"`,
	}
	// What a row has after its text.
	rowContents = []string{
		"", "{{if .Mark}}<b>{{.Note}}</b>{{end}}", "{{if .Mark}}<b>{{.Note}}</b>{{end}}",
		"{{if .Mark}}<b>x</b>{{else if .Note}}<i>{{.Note}}</i>{{else}}-{{end}}",
		`<b data-key="{{.Note}}">x</b>`,
		`<input name="{{.ID}}" value="{{.Note}}">`, `<input name="q" value="{{.Note}}"{{if .Mark}} disabled{{end}}>`,
		`<input type="{{if .Mark}}text{{else}}password{{end}}" name="p" value="{{.Note}}">`,
		`<input type="checkbox" name="c"{{if .Mark}} checked{{end}}>`,
		`<form><input type="radio" name="r" value="y"{{if .Mark}} checked{{end}}><input type="radio" name="r" value="n"{{if not .Mark}} checked{{end}}></form>`,
		`<textarea name="t">{{.Note}}</textarea>`,
		`<select name="s"><option>x</option><option{{if .Mark}} selected{{end}}>y</option></select>`,
		`<select name="s"><option value="">-</option><option value="a"{{if eq .Note "a"}} selected{{end}}>A</option><option value="b"{{if eq .Note "b"}} selected{{end}}>B</option></select>`,
		`{{if .Mark}}<form><input name="q" value="{{.Note}}"><button>Save</button></form>{{else}}<i>{{.Note}}</i><button name="edit" value="{{.ID}}">Edit</button>{{end}}`,
		`<details{{if .Mark}} open{{end}}><summary>x</summary>{{.Note}}</details>`,
		`<svg><circle r="{{.Note}}"/></svg>`,
		`<img alt="{{.Note}}"><progress value="1" max="{{len .Note}}"></progress>`,
	}
	// A select in each row, with the same options in all rows.
	peopleSelect = `<select name="who">{{$who := .Note}}{{range $people}}<option data-key="{{.ID}}" value="{{.ID}}"{{if eq .ID $who}} selected{{end}}>{{.Text}}</option>{{end}}</select>`
	listContents = append(slices.Clone(rowContents), peopleSelect)

	rowField = regexp.MustCompile(`\.(ID|Text|Mark|Note)\b`)
	variable = regexp.MustCompile(`\$(chosen|people|i)\b`)
)

// oneRow is what a row has, without a list. In a {{with}}, there can be no record.
func (g *updateGen) oneRow(c *choices, _ int) part {
	r := records{name: g.name("R")}
	content := "{{.Text}}" + rowContents[c.pick(len(rowContents))]
	with := c.yes()
	if with {
		content = "{{with ." + r.name + "}}<p" + rowKeys[c.pick(3)] + ">x</p>" + content + "{{else}}none{{end}}"
	} else {
		content = rowField.ReplaceAllString(content, "."+r.name+".$1")
	}
	return part{content,
		func(c *choices, state map[string]any) { state[r.name] = r.row(c, nil) },
		func(c *choices, state map[string]any) {
			row, _ := state[r.name].(map[string]any)
			switch what := c.pick(6); {
			case what == 5 && with:
				state[r.name] = nil
			case what == 4 || row == nil:
				state[r.name] = r.row(c, nil)
			default:
				row = maps.Clone(row)
				r.changeRow(c, row)
				state[r.name] = row
			}
		}}
}

// listInElement is a list and the elements around it. Sometimes there are two lists,
// of the same records or not, and in one element or not.
func (g *updateGen) listInElement(c *choices, depth int) part {
	v := views[c.pick(len(views))]
	r := g.rowsOf(c, v, depth)
	frame := func(v view, rows string) string {
		return strings.Replace(v.around[c.pick(len(v.around))], "{rows}", rows, 1)
	}
	rows := g.view(c, v, r)
	unmarked := v // two marked rows in one element say nothing
	unmarked.chosen = ""
	switch c.pick(8) {
	case 4: // the same records in one element
		again := g.view(c, unmarked, r)
		return together(frame(v, again.html+rows.html), rows, again)
	case 5: // other records in one element
		other := g.view(c, unmarked, g.rowsOf(c, v, deepest))
		return together(frame(v, other.html+rows.html), rows, other)
	case 6, 7: // the same records in other elements
		w := views[c.pick(len(views))]
		if v.inner != w.inner {
			w = v // the rows have a list of their own only for v
		}
		again := g.view(c, w, r)
		return together(frame(v, rows.html)+frame(w, again.html), rows, again)
	}
	rows.html = frame(v, rows.html)
	return rows
}

// list is a list with no element around it.
func (g *updateGen) list(c *choices, depth int) part { return g.view(c, views[0], g.records(c, depth)) }

// view is a {{range}} over records. Sometimes a condition stands around the whole row,
// a {{continue}} or {{break}} ends the row or the list, or the row has a second element.
func (g *updateGen) view(c *choices, v view, r records) part {
	key, content, before, chosen := rowKeys[c.pick(len(rowKeys))], "", "", ""
	values := []part{r.part()}
	if v.html {
		content = listContents[c.pick(len(listContents))]
		if content == peopleSelect {
			people := records{name: g.name("People")}
			values = append(values, people.part())
			before = "{{$people := ." + people.name + "}}"
		}
		content += r.sub.html
	}
	if v.chosen != "" && !r.repeat && c.yes() {
		name := g.name("Choice")
		values = append(values, r.choice(name))
		before += "{{$chosen := ." + name + "}}"
		chosen = "{{if eq .ID $chosen}}" + v.chosen + "{{end}}"
	}
	withKey := strings.NewReplacer("{key}", key, "{chosen}", chosen)
	open, end, _ := strings.Cut(strings.Replace(withKey.Replace(v.row), "{rows}", r.sub.html, 1), "{content}")
	if end != "" {
		open += "{{.Text}}"
	}
	second := v.second
	if c.yes() {
		second = withKey.Replace(second) // the key of the row two times
	}
	second = strings.Replace(second, "{key}", "", 1)
	stop := "{{if not .Show}}%{{" + []string{"continue", "break"}[c.pick(2)] + "}}{{end}}"

	row := open + content + end
	switch shape := c.pick(14); {
	case shape == 5:
		row = open + strings.Replace(stop, "%", end, 1) + content + end
	case shape == 6:
		row = strings.Replace(stop, "%", "", 1) + row
	case shape == 7:
		row = "{{if .Show}}" + row + "{{end}}"
	case shape == 8:
		row += second
	case shape == 9:
		row += "{{if .Show}}" + second + "{{end}}"
	case shape == 10:
		row = "{{if .Show}}" + row + "{{else}}" + second + "{{end}}"
	case shape == 11:
		row = "\n  " + row + "\n"
	case shape == 12 && !variable.MatchString(row): // a template does not see them
		row = g.define(row)
	case shape == 13 && v.text:
		row = "{{.Note}}" + row
	}
	source := []string{".", ".", ".", ".", "each .", "byID ."}[c.pick(6)]
	if strings.Contains(row, "$i") {
		source = "$i, $row := ."
	}
	html := before + "{{range " + source + r.name + "}}" + row
	if c.yes() {
		html += "{{else}}" + strings.NewReplacer("{key}", "", "{{.Note}}", "none").Replace(v.second)
	}
	return together(html+"{{end}}", values...)
}

// records are the rows of a list in the state. A row has a key, two texts, two flags
// and sometimes a list of its own.
type records struct {
	name   string
	sub    part
	repeat bool // two rows can have one key
}

// rowsOf are records for a view, which can need a list in each row.
func (g *updateGen) rowsOf(c *choices, v view, depth int) records {
	if v.inner == nil {
		return g.records(c, depth)
	}
	inner := *v.inner
	inner.chosen = "" // each group could have a marked row
	r := g.records(c, deepest)
	r.sub = g.view(c, inner, g.records(c, deepest))
	return r
}

func (g *updateGen) records(c *choices, depth int) records {
	r := records{name: g.name("L"), repeat: c.pick(8) == 7}
	if depth == deepest {
		return r
	}
	switch c.pick(8) {
	case 6:
		r.sub = g.listInElement(c, deepest)
	case 7:
		r.sub = g.tree()
	}
	return r
}

// tree is a list whose rows hold the same list again, two levels deep.
func (g *updateGen) tree() part {
	name := g.name("t")
	rows := `<ul>{{range .Rows}}{{template "` + name + `" .}}{{end}}</ul>`
	g.templates += `{{define "` + name + `"}}<li data-key="{{.ID}}">{{.Text}}` + rows + "</li>{{end}}"
	in := records{name: "Rows"}
	p := records{name: "Rows", sub: in.part()}.part()
	p.html = rows
	return p
}

// choice is the ID of one row of the list.
func (r records) choice(name string) part {
	set := func(c *choices, state map[string]any) {
		state[name] = "a"
		if rows := state[r.name].([]map[string]any); len(rows) > 0 {
			state[name] = rows[c.pick(len(rows))]["ID"]
		}
	}
	return part{"", set, set}
}

func (r records) row(c *choices, others []map[string]any) map[string]any {
	row := map[string]any{"ID": r.key(c, others), "Text": c.text(), "Mark": c.yes(), "Note": c.text(), "Show": c.pick(4) != 3}
	if r.sub.fill != nil {
		r.sub.fill(c, row)
	}
	return row
}

func (r records) key(c *choices, others []map[string]any) string {
	keys := updateKeys
	if !r.repeat {
		keys = slices.DeleteFunc(slices.Clone(keys), func(k string) bool {
			return slices.ContainsFunc(others, func(o map[string]any) bool { return o["ID"] == k })
		})
	}
	return keys[c.pick(len(keys))]
}

func (r records) changeRow(c *choices, row map[string]any) {
	switch field := []string{"Text", "Note", "Mark", "Show"}[c.pick(4)]; {
	case r.sub.change != nil && c.yes():
		r.sub.change(c, row)
	case field == "Mark" || field == "Show":
		row[field] = !row[field].(bool)
	default:
		row[field] = c.text()
	}
}

func (r records) part() part {
	return part{"",
		func(c *choices, state map[string]any) {
			rows := []map[string]any{}
			for range c.pick(6) {
				rows = append(rows, r.row(c, rows))
			}
			state[r.name] = rows
		},
		func(c *choices, state map[string]any) {
			state[r.name] = r.changed(c, slices.Clone(state[r.name].([]map[string]any)))
		}}
}

func (r records) changed(c *choices, rows []map[string]any) []map[string]any {
	change := "add"
	if len(rows) > 0 {
		change = []string{"move", "remove", "add", "row", "row", "row", "key", "page", "filter", "reverse", "spread", "clear"}[c.pick(12)]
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
			rows = slices.Insert(rows, at, r.row(c, rows))
		}
	case "spread": // new rows in so many places that core sends the full list
		for i := 0; i <= len(rows) && len(rows) < 10; i += 2 {
			rows = slices.Insert(rows, i, r.row(c, rows))
		}
	case "row":
		rows[i] = maps.Clone(rows[i])
		r.changeRow(c, rows[i])
	case "key": // a row that is saved gets its ID
		rows[i] = maps.Clone(rows[i])
		rows[i]["ID"] = r.key(c, rows)
	case "page":
		for i := range rows {
			rows[i] = r.row(c, rows)
		}
	case "filter":
		show := rows[i]["Mark"]
		rows = slices.DeleteFunc(rows, func(row map[string]any) bool { return row["Mark"] != show })
	case "reverse":
		slices.Reverse(rows)
	case "clear":
		rows = []map[string]any{}
	}
	return rows
}
