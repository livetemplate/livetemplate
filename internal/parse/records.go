package parse

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template/parse"

	"golang.org/x/net/html"

	"github.com/livetemplate/livetemplate/internal/keys"
)

// NoRecordKey is a form or a row for one record that does not say which record it is.
// The browser then keeps what the user typed when a different record takes the place.
type NoRecordKey struct {
	Place  Place  // of the action that names the record, or of the {{range}}
	Tag    string // the start tag of the form or of the row
	Record string // the action in the hidden field, or empty
	Row    bool   // it is the row of a {{range}}
}

// noRecordKeys finds the forms with the id of a record in a hidden field, and the lists
// with such a field or a field to fill in, that have no key and no element with a key
// around them.
func (c *composed) noRecordKeys() (found []NoRecordKey) {
	lists := []*parse.ListNode{c.list}
	for _, name := range slices.Sorted(maps.Keys(c.called)) {
		lists = append(lists, c.called[name])
	}
	for _, list := range lists {
		m := markup{}
		m.add(list)
		m.records(func(n parse.Node, tag, record string) {
			k := NoRecordKey{Place{Line: lineOf(n)}, tag, record, n.Type() == parse.NodeRange}
			if f := c.files[n]; f != nil {
				k.Place.File = f.shown()
			}
			i := slices.IndexFunc(found, func(old NoRecordKey) bool { return old.Place == k.Place && old.Tag == tag })
			if i < 0 {
				found = append(found, k)
			} else if found[i].Record == "" {
				found[i].Record = record
			}
		})
	}
	return found
}

func lineOf(n parse.Node) int {
	if a, ok := n.(*parse.ActionNode); ok {
		return a.Line
	}
	if b := branchOf(n); b != nil {
		return b.Line
	}
	return 0
}

// markup is the HTML of a list with a mark in the place of each action, and a mark at the
// end of each {{range}}. It has all branches of a block.
type markup struct {
	strings.Builder
	actions []parse.Node
}

// These letters are for private use, so no template has them.
var (
	actionMark = regexp.MustCompile(" ?\ue000([0-9]+)\ue001")
	anyMark    = regexp.MustCompile("\ue000[0-9]+\ue001|" + rowEnd)
)

const rowEnd = "\ue002"

func (m *markup) add(list *parse.ListNode) {
	if list == nil {
		return
	}
	for _, n := range list.Nodes {
		if t, ok := n.(*parse.TextNode); ok {
			m.Write(t.Text)
			continue
		}
		m.WriteString(" \ue000" + strconv.Itoa(len(m.actions)) + "\ue001")
		m.actions = append(m.actions, n)
		if b := branchOf(n); b != nil {
			m.add(b.List)
			if n.Type() == parse.NodeRange {
				m.WriteString(rowEnd)
			}
			m.add(b.ElseList)
		}
	}
}

// records calls add for each form and each list that has no key.
func (m *markup) records(add func(n parse.Node, tag, record string)) {
	type element struct {
		name  string
		depth int
	}
	type row struct {
		list  parse.Node
		tag   string
		keyed []element // around the list
	}
	var rows []row
	var keyed []element // the elements with a key around this place
	form := ""
	text := func(s string) {
		for _, r := range anyMark.FindAllString(s, -1) {
			if r == rowEnd {
				if last := len(rows) - 1; last >= 0 {
					keyed, rows = rows[last].keyed, rows[:last]
				}
			} else if n := m.action(r); n.Type() == parse.NodeRange {
				rows = append(rows, row{n, "", slices.Clone(keyed)})
			}
		}
	}
	m.tags(text, func(t html.Token, raw string, end bool) {
		for i := range keyed {
			if keyed[i].name == t.Data {
				if end {
					keyed[i].depth--
				} else {
					keyed[i].depth++
				}
			}
		}
		keyed = slices.DeleteFunc(keyed, func(o element) bool { return o.depth == 0 })
		if t.Data == "form" {
			form = raw
		}
		if end {
			return
		}
		if len(rows) > 0 && rows[len(rows)-1].tag == "" {
			rows[len(rows)-1].tag = raw
			// The key of the first tag is the key of the row, also for a second element. A
			// row with a fixed data-key is the only one of its list.
			if hasKey(t) || attr(t, "data-key") != "" {
				keyed = append(keyed, element{"", 1})
				return
			}
		}
		if hasKey(t) {
			if t.Data != "input" { // it has no end tag
				keyed = append(keyed, element{t.Data, 1})
			}
			return
		}
		var n parse.Node
		record := ""
		if mark := recordOf(t); mark != "" {
			n = m.action(mark)
			record = n.String()
		}
		switch {
		case len(keyed) > 0:
		case len(rows) > 0 && (n != nil || isField(t)):
			last := rows[len(rows)-1]
			add(last.list, last.tag, record)
		case n != nil && form != "":
			add(n, form, record)
		}
	})
}

func (m *markup) action(mark string) parse.Node {
	i, _ := strconv.Atoi(actionMark.FindStringSubmatch(mark)[1])
	return m.actions[i]
}

// tags reads the HTML. raw is a start tag as in the template, with … for each action.
func (m *markup) tags(text func(string), tag func(t html.Token, raw string, end bool)) {
	z := html.NewTokenizer(strings.NewReader(m.String()))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return
		case html.TextToken:
			text(string(z.Raw()))
		case html.StartTagToken, html.SelfClosingTagToken:
			raw := actionMark.ReplaceAllString(string(z.Raw()), "…")
			t := z.Token()
			// In <input{{if .Bad}} class="bad"{{end}}>, the mark is not a part of the name.
			t.Data, _, _ = strings.Cut(t.Data, "\ue000")
			tag(t, raw, false)
		case html.EndTagToken:
			tag(z.Token(), "", true)
		}
	}
}

func hasKey(t html.Token) bool {
	return slices.ContainsFunc(t.Attr, func(a html.Attribute) bool {
		return slices.Contains(keys.Attributes, a.Key) && actionMark.MatchString(a.Val)
	})
}

// isField reports whether the user fills in t, and t does not say itself which record it
// shows. A name with an action does, and so does the value of a choice.
func isField(t html.Token) bool {
	switch t.Data {
	case "select", "textarea":
	case "input":
		switch strings.ToLower(attr(t, "type")) {
		case "hidden", "submit", "button", "reset", "image":
			return false
		case "checkbox", "radio":
			if actionMark.MatchString(attr(t, "value")) {
				return false
			}
		}
	default:
		return false
	}
	return !actionMark.MatchString(attr(t, "name"))
}

// recordOf returns the mark of the action in a hidden field with the name id.
func recordOf(t html.Token) string {
	if t.Data != "input" || !strings.EqualFold(attr(t, "type"), "hidden") || !strings.EqualFold(attr(t, "name"), "id") {
		return ""
	}
	return actionMark.FindString(attr(t, "value"))
}

func attr(t html.Token, name string) string {
	for _, a := range t.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}
