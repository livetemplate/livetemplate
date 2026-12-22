package livetemplate

import (
	"bytes"
	"encoding/json"
	"html/template"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var dataKeyAttr = regexp.MustCompile(`data-key="([^"]*)"`)

type escapedKeyRow struct{ ID any }

// TestRange_EscapedKeys: each key in a message is the text of the attribute, as
// html/template writes it. Only the browser decodes it.
func TestRange_EscapedKeys(t *testing.T) {
	strs := []any{"plain", `a"b`, "a&b", "a<b", "a>b", "a'b", "a+b", "&amp;", "a\x00b", "a\rb", "/u?a=1&reg=2"}
	for _, tmpl := range []string{
		`<ul>{{range .Rows}}<li data-key="{{.ID}}">x</li>{{end}}</ul>`,
		`<ul>{{range .Rows}}<li data-key="row-{{.ID}}">x</li>{{end}}</ul>`,
		`<ul>{{range .Rows}}<li data-key="{{if .ID}}{{.ID}}{{end}}">x</li>{{end}}</ul>`,
	} {
		checkEscapedKeys(t, tmpl, strs)
		typed := []any{template.HTML("1&notes"), template.HTML("a<b>c</b>&amp;"), template.URL("/u?a=1&reg=2"), "plain", 7, 2.5, true}
		checkEscapedKeys(t, tmpl, typed)
	}
}

// checkEscapedKeys renders the rows, turns them around, adds one after the
// first, and removes one. After each step it compares the keys of the
// operations with the attributes of html/template's page.
func checkEscapedKeys(t *testing.T, text string, ids []any) {
	t.Helper()
	std := template.Must(template.New("page").Parse(text))
	page := func(ids []any) (map[string]any, []string) {
		state := struct{ Rows []escapedKeyRow }{}
		for _, id := range ids {
			state.Rows = append(state.Rows, escapedKeyRow{id})
		}
		var b strings.Builder
		if err := std.Execute(&b, state); err != nil {
			t.Fatal(err)
		}
		var attrs []string
		for _, m := range dataKeyAttr.FindAllStringSubmatch(b.String(), -1) {
			attrs = append(attrs, m[1])
		}
		return map[string]any{"Rows": state.Rows}, attrs
	}
	tmpl, err := New("page")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmpl.Parse(text); err != nil {
		t.Fatal(err)
	}
	clone, err := tmpl.Clone()
	if err != nil {
		t.Fatal(err)
	}
	ops := func(state map[string]any) [][]any {
		var b bytes.Buffer
		tree, _, err := renderUpdateTree(&b, clone, state, nil)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(tree)
		if err != nil {
			t.Fatal(err)
		}
		var sent map[string]json.RawMessage
		if err := json.Unmarshal(raw, &sent); err != nil {
			t.Fatal(err)
		}
		var ops [][]any
		_ = json.Unmarshal(sent["0"], &ops) // the first tree is an object, not operations
		return ops
	}

	state, _ := page(ids)
	ops(state)

	slices.Reverse(ids)
	state, attrs := page(ids)
	order := ops(state)
	var got []string
	if len(order) == 1 && order[0][0] == "o" {
		for _, k := range order[0][1].([]any) {
			got = append(got, k.(string))
		}
	}
	if !slices.Equal(got, attrs) {
		t.Errorf("%s\nthe new order is %q\nthe attributes are %q", text, got, attrs)
	}

	for i := range ids {
		without := slices.Delete(slices.Clone(ids), i, i+1)
		state, _ := page(without)
		if got := ops(state); len(got) != 1 || got[0][0] != "r" || got[0][1] != attrs[i] {
			t.Errorf("%s\nto remove row %d the message has %q, and the attribute is %q", text, i, got, attrs[i])
		}
		state, _ = page(ids)
		if got := ops(state); i > 0 && i < len(ids)-1 && (len(got) == 0 || got[0][0] != "i" || got[0][1] != attrs[i-1]) {
			t.Errorf("%s\nto insert after row %d the message has %q, and the attribute is %q", text, i-1, got, attrs[i-1])
		}
	}
}
