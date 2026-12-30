package parse

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestNoRecordKeys checks which forms and rows the tool warns about. A warning that is
// wrong costs more than a missing one: a developer then stops to read them.
func TestNoRecordKeys(t *testing.T) {
	const id = `<input type="hidden" name="id" value="{{.ID}}">`
	const text = `<input name="title" value="{{.Title}}">`
	for _, c := range []struct {
		name, page string
		want       []string // line, tag and record
	}{
		{"a form for one record", "<div>\n<form name=\"save\">\n" + id + text + `</form></div>`, []string{`3 <form name="save"> {{.ID}}`}},
		{"values without quotes", `<form><input type=hidden name=id value={{.ID}}>` + text + `</form>`, []string{`1 <form> {{.ID}}`}},
		{"in an edit window", `{{if .Editing}}<dialog open><form>` + id + `</form></dialog>{{end}}`, []string{`1 <form> {{.ID}}`}},
		{"with a fixed key", `<form data-key="save">` + id + `</form>`, []string{`1 <form data-key="save"> {{.ID}}`}},
		{"in an element with a fixed key", `<div data-key="pane"><form>` + id + `</form></div>`, []string{`1 <form> {{.ID}}`}},
		{"after an element with a key", `<div data-key="{{.ID}}"><div></div></div><form>` + id + `</form>`, []string{`1 <form> {{.ID}}`}},
		{"after a list with keys", `{{range .L}}<li data-key="{{.ID}}">a{{end}}<form>` + id + `</form>`, []string{`1 <form> {{.ID}}`}},
		{"a row with a field", "<ul>\n{{range .L}}<li class=\"{{.C}}\">" + text + `</li>{{end}}</ul>`, []string{`2 <li class="…"> `}},
		{"a row with a form", `{{range .L}}<tr><td><form><button name="delete">x</button>` + id + `</form></td></tr>{{end}}`, []string{`1 <tr> {{.ID}}`}},
		{"a row with a field and a record", `{{range .L}}<li><form>` + text + id + `</form></li>{{end}}`, []string{`1 <li> {{.ID}}`}},
		{"a row that is the form", `{{range .L}}<form>` + id + text + `</form>{{end}}`, []string{`1 <form> {{.ID}}`}},
		{"a list in a list", `{{range .L}}<div>{{range .M}}<p>` + text + `</p>{{end}}</div>{{end}}`, []string{`1 <p> `}},
		{"a row in a template", `<ul>{{range .L}}{{template "row" .}}{{end}}</ul>{{define "row"}}<li>` + text + `</li>{{end}}`, []string{`1 <li> `}},
		{"a template that calls itself", `{{template "node" .}}{{define "node"}}<form>` + id + `</form>{{range .L}}{{template "node" .}}{{end}}{{end}}`, []string{`1 <form> {{.ID}}`}},

		{"a form with a key", `<form data-key="edit-{{.ID}}">` + id + text + `</form>`, nil},
		{"a form with an id", `<form id="edit-{{.ID}}">` + id + text + `</form>`, nil},
		{"in an element with a key", `<section data-key="{{.ID}}"><section></section><form>` + id + `</form></section>`, nil},
		{"a form for a new record", `<form name="add"><input name="title"><textarea name="text">{{.Draft}}</textarea></form>`, nil},
		{"a hidden field with a fixed id", `<form><input type="hidden" name="id" value="7"></form>`, nil},
		{"a hidden field that is no record", `<form><input type="hidden" name="page" value="{{.Page}}"></form>`, nil},
		{"a hidden field outside a form", `<div>` + id + `</div>`, nil},
		{"a row with a key", `{{range .L}}<li data-key="{{.ID}}"><form>` + id + text + `</form></li>{{end}}`, nil},
		{"a row with an id", `{{range .L}}<li id="{{.ID}}">` + text + `</li>{{end}}`, nil},
		{"a second element in a row with a key", `{{range .L}}<tr data-key="{{.ID}}"></tr><tr><td>` + text + `</td></tr>{{end}}`, nil},
		{"a list in a row with a key", `{{range .L}}<li data-key="{{.ID}}">{{range .M}}<form>` + id + `</form>{{end}}</li>{{end}}`, nil},
		{"a list in a form with a key", `<form data-key="{{.ID}}">{{range .L}}<p>` + text + `</p>{{end}}</form>`, nil},
		{"the only row of a list", `{{range .One}}<div data-key="one">` + text + `</div>{{end}}`, nil},
		{"choices", `{{range .L}}<label><input type="radio" name="size" value="{{.V}}"></label>{{end}}`, nil},
		{"a name for each field", `{{range .L}}<p><input name="limit_{{.Model}}" value="{{.Limit}}"></p>{{end}}`, nil},
		{"a field with an id", `{{range .L}}<p><input id="t-{{.ID}}" name="title"></p>{{end}}`, nil},
		{"rows that only show something", `{{range .L}}<li>{{.Title}}<button name="pick" value="{{.V}}">x</button></li>{{end}}`, nil},
		{"a search beside a list", `<form><input name="q" value="{{.Q}}"></form>{{range .L}}<li>{{.Title}}</li>{{end}}`, nil},
		{"an attribute with a list", `<div {{range .L}}data-{{.}}="1"{{end}}><input name="q"></div>`, nil},
		{"text in a script", `<script>var a = "<form>"; {{range .L}}f({{.}});{{end}}</script><input name="q">`, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := Compile("page", nil, []Source{{Name: "page.tmpl", Text: c.page}}, Options{Wrapper: "<div>", Record: true})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, k := range p.NoRecordKeys {
				if k.Place.File != "page.tmpl" {
					t.Errorf("the file is %q", k.Place.File)
				}
				got = append(got, fmt.Sprintf("%d %s %s", k.Place.Line, k.Tag, k.Record))
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
		})
	}
}
