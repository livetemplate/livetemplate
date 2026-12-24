package livetemplate

import (
	"fmt"
	"testing"
)

// TestLastRowGoes removes rows from each form of a list until it is empty, and
// adds them again. After each message the client shows the page of html/template.
// TestShrunkListIsNotEmpty tests the comparison itself, for a case that Build
// never makes.
func TestLastRowGoes(t *testing.T) {
	forms := map[string]string{
		"alone":             `{{range .R}}<i data-key="{{.K}}">{{.T}}</i>{{end}}`,
		"alone in a tag":    `<ul>{{range .R}}<li data-key="{{.K}}">{{.T}}</li>{{end}}</ul>`,
		"with a sibling":    `<b>{{.N}}</b><ul>{{range .R}}<li data-key="{{.K}}">{{.T}}</li>{{end}}</ul>`,
		"two lists":         `{{range .R}}<i data-key="{{.K}}">{{.T}}</i>{{end}}{{range .R}}<u data-key="{{.K}}">{{.T}}</u>{{end}}`,
		"else":              `<ul>{{range .R}}<li data-key="{{.K}}">{{.T}}</li>{{else}}<li>none</li>{{end}}</ul>`,
		"else with a value": `<ul>{{range .R}}<li data-key="{{.K}}">{{.T}}</li>{{else}}<li>{{.N}}</li>{{end}}</ul>`,
		"if":                `{{if .On}}<ul>{{range .R}}<li data-key="{{.K}}">{{.T}}</li>{{end}}</ul>{{end}}`,
		"if on the list":    `{{if .R}}<ul>{{range .R}}<li data-key="{{.K}}">{{.T}}</li>{{end}}</ul>{{end}}`,
		"if with only it":   `{{if .On}}{{range .R}}<i data-key="{{.K}}">{{.T}}</i>{{end}}{{end}}`,
		"with":              `{{with .R}}{{range .}}<i data-key="{{.K}}">{{.T}}</i>{{end}}{{end}}`,
		"template with dot": `{{define "l"}}{{range .R}}<i data-key="{{.K}}">{{.T}}</i>{{end}}{{end}}<p>{{template "l" .}}</p>`,
		"template of list":  `{{define "l"}}{{range .}}<i data-key="{{.K}}">{{.T}}</i>{{end}}{{end}}<p>{{template "l" .R}}</p>`,
		"no key":            `<ul>{{range .R}}<li>{{.T}}</li>{{end}}</ul>`,
		"key of two values": `<ul>{{range .R}}<li data-key="{{.K}}-{{.T}}">{{.T}}</li>{{end}}</ul>`,
		"rows without data": `<ul>{{range .R}}<li>row</li>{{end}}</ul>`,
		"row is a text":     `<p>{{range .R}}{{.T}}{{end}}</p>`,
		"row has an if":     `<ul>{{range .R}}<li data-key="{{.K}}">{{if .D}}<s>{{.T}}</s>{{else}}{{.T}}{{end}}</li>{{end}}</ul>`,
		"row is an if":      `<ul>{{range .R}}{{if .D}}<li data-key="{{.K}}">{{.T}}</li>{{end}}{{end}}</ul>`,
		"row is a template": `{{define "r"}}<li data-key="{{.K}}">{{.T}}</li>{{end}}<ul>{{range .R}}{{template "r" .}}{{end}}</ul>`,
		"list in a row":     `<ul>{{range .R}}<li data-key="{{.K}}">{{.T}}<ol>{{range .In}}<li data-key="{{.K}}">{{.T}}</li>{{end}}</ol></li>{{end}}</ul>`,
		"row is a list":     `<ul>{{range .R}}{{range .In}}<li data-key="{{.K}}">{{.T}}</li>{{end}}{{end}}</ul>`,
		"only rows of rows": `{{range .R}}{{range .In}}<i>{{.T}}</i>{{end}}{{end}}`,
	}
	row := func(k int, inner int) map[string]any {
		r := map[string]any{"K": fmt.Sprint("k", k), "T": fmt.Sprint("text ", k), "D": k%2 == 0}
		in := []any{}
		for i := range inner {
			in = append(in, map[string]any{"K": fmt.Sprint("k", k, "-", i), "T": fmt.Sprint("in ", k, i)})
		}
		r["In"] = in
		return r
	}
	list := func(rows ...any) map[string]any {
		return map[string]any{"N": "n", "On": true, "R": append([]any{}, rows...)}
	}
	a, b, c := row(0, 2), row(1, 2), row(2, 2)
	a1, a0 := row(0, 1), row(0, 0)
	states := []map[string]any{
		list(a, b, c), list(a, b), list(a), list(), // the last row goes
		list(a), list(), list(a, b, c), list(), // all rows go
		list(c), list(b, c), list(c), list(), list(),
		list(b), {"N": "n", "On": false, "R": []any{b}}, list(b), list(),
		list(a), list(a1), list(a0), list(a1), list(a0, b), list(a0), list(), // the rows of a row go
		list(a, c), list(c), list(b), list(a), list(),
	}
	for name, page := range forms {
		t.Run(name, func(t *testing.T) { checkRangeSwitches(t, page, states) })
	}
}
