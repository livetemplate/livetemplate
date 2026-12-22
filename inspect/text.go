package inspect

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// shownSlots is the number of slots that a short text shows, largest first.
const shownSlots = 3

// WriteText writes a record as text for a person: if the page is correct, the
// bytes of each slot, and the rule that sent it. A rule that was necessary but
// did not apply is there too, because it shows the bug. With all, the text has
// each rule.
//
// The text has the keys of rows, and no other value of the app.
func WriteText(w io.Writer, stages []StageInfo, r Record, all bool) error {
	t := &text{r: r, all: all, rules: map[string]Rule{}}
	for _, s := range stages {
		for _, l := range s.Lists {
			for _, q := range l.Rules {
				t.rules[q.ID] = q
			}
		}
	}
	t.head()
	t.verdict()
	t.noMessage()
	t.slots()
	if all {
		for _, s := range stages {
			for _, l := range s.Lists {
				if s.ID != "diff" {
					t.list(s.ID, l.ID)
				}
			}
		}
	}
	_, err := w.Write(t.b.Bytes())
	return err
}

type text struct {
	b     bytes.Buffer
	r     Record
	all   bool
	rules map[string]Rule
}

func (t *text) line(depth int, format string, args ...any) {
	fmt.Fprintf(&t.b, "%*s"+format+"\n", append([]any{depth, ""}, args...)...)
}

// data reads the data of a stage, and says if there is any.
func (t *text) data(stage string, v any) bool {
	p := t.r.Stages[stage].Data
	return p.Value != nil && json.Unmarshal(*p.Value, v) == nil
}

func (t *text) decisions(stage, list string) []Decision {
	if p := t.r.Stages[stage].Rules[list]; p.Value != nil {
		return *p.Value
	}
	return nil
}

func (t *text) head() {
	name := t.r.Title
	var click ClickData
	if t.data("click", &click) {
		name = click.Action
	}
	of := ""
	if t.r.Template != "" {
		of = " of " + safe(t.r.Template)
	}
	size := ""
	var msg MessageData
	if t.data("encode", &msg) {
		size = ", " + count(msg.Bytes, "byte")
	}
	t.line(0, "update %d%s: %s%s", t.r.ID, of, safe(name), size)
}

var kinds = map[string]string{
	"text":      "has another text",
	"attribute": "has another attribute",
	"missing":   "is missing",
	"extra":     "must not be there",
	"place":     "is in the wrong place",
}

func (t *text) verdict() {
	unchanged := ""
	if n := t.r.Unchanged.Value; n != nil && *n > 0 {
		unchanged = count(*n, "byte") + " did not change."
	}
	switch v := t.r.Verdict.Value; {
	case v == nil:
		t.line(2, "The page was not compared.")
	case *v == VerdictWrong:
		t.line(2, "THE PAGE IS WRONG.")
		for _, d := range t.r.Differences {
			t.line(2, "%s %s", safe(d.Path), cmp.Or(kinds[d.Kind], "is different"))
		}
	default:
		t.line(2, "The page is correct.")
		if *v == VerdictTooLarge {
			unchanged = "TOO LARGE: " + unchanged
		}
	}
	if t.r.Note != "" {
		t.line(2, "%s", safe(t.r.Note))
	}
	if n := len(t.r.Kept); n > 0 {
		t.line(2, "%s not compared, because the browser keeps them.", count(n, "place"))
	}
	if unchanged != "" {
		t.line(2, "%s", unchanged)
	}
}

// noMessage says why an update has no message, or has the full page. The
// reason in the record is the text of an error, which can have a value of the
// app, so it is not in the text.
func (t *text) noMessage() {
	for _, d := range t.decisions("retain", "p") {
		if d.Applied && slices.Contains([]string{"p0", "p1", "p5"}, d.Rule) {
			t.line(2, "%s: %s", d.Rule, t.rules[d.Rule].When)
			t.line(5, "%s", t.rules[d.Rule].Then)
		}
	}
}

func (t *text) slots() {
	bytesOf := map[string]int{}
	var sent []string
	html, rest := 0, 0
	if t.r.Sizes.Value != nil {
		for _, s := range *t.r.Sizes.Value {
			switch {
			case s.At != "":
				if _, ok := bytesOf[s.At]; !ok {
					sent = append(sent, s.At)
				}
				bytesOf[s.At] += s.Bytes
			case strings.HasSuffix(s.Label, "HTML"):
				html += s.Bytes
			default:
				rest += s.Bytes
			}
		}
	}
	slices.SortStableFunc(sent, func(a, b string) int { return cmp.Compare(bytesOf[b], bytesOf[a]) })

	// A decision about a value in a row belongs to the list that was sent.
	owner := func(at string) string {
		best := ""
		for _, s := range sent {
			if rest, ok := strings.CutPrefix(at, s); ok && len(s) > len(best) && (rest == "" || rest[0] == '.' || rest[0] == '[') {
				best = s
			}
		}
		return best
	}
	at := map[string][]Decision{}
	equal := 0
	for _, list := range []string{"c", "x", "l", "j"} {
		for _, d := range t.decisions("diff", list) {
			switch o := owner(d.At); {
			case d.At == "Page" || o != "":
				at[cmp.Or(o, d.At)] = append(at[cmp.Or(o, d.At)], d)
			case d.Applied && list == "c":
				equal++
			}
		}
	}
	for _, d := range at["Page"] {
		t.decision(2, d)
	}
	for i, s := range sent {
		if i == shownSlots && !t.all {
			more := 0
			for _, s := range sent[i:] {
				more += bytesOf[s]
			}
			t.line(2, "%s more: %s", count(len(sent)-i, "slot"), count(more, "byte"))
			break
		}
		t.line(2, "%s: %s", t.describe(s), count(bytesOf[s], "byte"))
		for _, d := range at[s] {
			t.decision(4, d)
		}
	}
	if html > 0 {
		t.line(2, "HTML of the template: %s", count(html, "byte"))
	}
	if rest > 0 {
		number := ""
		if t.r.Number.Value != nil {
			number = " and number"
		}
		t.line(2, "reply%s: %s", number, count(rest, "byte"))
	}
	if equal > 0 {
		t.line(2, "%s not sent: equal", count(equal, "slot"))
	}
}

// decision writes a rule that sent something, or that was stopped. With all,
// it writes each rule.
func (t *text) decision(depth int, d Decision) {
	q := t.rules[d.Rule]
	what, sends := sending(q.Then)
	switch {
	case d.Applied && sends:
		t.line(depth, "%s sent: %s", d.Rule, what)
	case d.Stopped, !d.Applied && t.all && sends:
		t.line(depth, "%s NOT sent: %s", d.Rule, what)
	case t.all && d.Applied:
		t.line(depth, "%s: %s", d.Rule, q.Then)
	default:
		return
	}
	because := d.Because
	if because == "" && !strings.HasPrefix(q.When, "None of these") {
		because = q.When
	}
	for i, s := range sentences(because) {
		if i == 0 && d.Applied {
			s = "because " + s
		}
		t.line(depth+3, "%s", s)
	}
}

func (t *text) list(stage, list string) {
	for _, d := range t.decisions(stage, list) {
		say := "yes"
		if !d.Applied {
			say = "no"
		}
		q := t.rules[d.Rule]
		t.line(2, "%s %s: %s", d.Rule, say, cmp.Or(q.Then, "unknown rule"))
	}
}

// sending returns what a rule sends, from its text in the list of rules.
func sending(then string) (what string, ok bool) {
	if strings.HasPrefix(then, "no") || strings.HasSuffix(then, "send nothing") {
		return "", false
	}
	if name, ok := strings.CutPrefix(then, "yes"); ok {
		return "the full list" + name, true
	}
	_, what, ok = strings.Cut(then, "send")
	return strings.TrimLeft(what, ": "), ok
}

// sentences splits a reason at each full stop that is not in a quoted key, and
// starts each sentence with a small letter.
func sentences(s string) []string {
	var out []string
	start, quoted := 0, false
	for i := 0; i < len(s); i++ {
		switch {
		case quoted && s[i] == '\\':
			i++
		case s[i] == '"':
			quoted = !quoted
		case s[i] == '.' && !quoted && (i+1 == len(s) || s[i+1] == ' '):
			out = append(out, s[start:i])
			start = min(i+2, len(s))
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	for i, s := range out {
		out[i] = strings.ToLower(s[:1]) + s[1:]
	}
	return out
}

func count(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return strconv.Itoa(n) + " " + word
}

// safe quotes a text that can change the terminal or start a new line. A user
// of the app can choose the name of an action and the key of a row.
func safe(s string) string {
	if strings.ContainsFunc(s, func(r rune) bool { return !strconv.IsPrint(r) }) || !utf8.ValidString(s) {
		return strconv.Quote(s)
	}
	return s
}

// describe names a slot by the HTML before it, such as "slot 2, the list in
// <ul>", because a slot has no name yet.
func (t *text) describe(at string) string {
	var build struct{ Tree map[string]any }
	name := "slot " + safe(at)
	if !t.data("build", &build) {
		return name
	}
	var html strings.Builder
	var node any = build.Tree
	for _, step := range pathStep.FindAllStringSubmatch(at, -1) {
		m, _ := node.(map[string]any)
		if step[1] != "" { // the key of a row: go on with the HTML of the rows
			var key string
			_ = json.Unmarshal([]byte(step[1]), &key)
			node = rowOf(m, key)
			continue
		}
		i, _ := strconv.Atoi(step[2])
		parts, _ := m["s"].([]any)
		for _, p := range parts[:min(i+1, len(parts))] {
			s, _ := p.(string)
			html.WriteString(s)
		}
		node = m[step[2]]
	}
	kind := "the text"
	if m, ok := node.(map[string]any); ok {
		kind = "the part"
		if _, ok := m["d"]; ok {
			kind = "the list"
		}
	}
	if in := placeOf(html.String()); in != "" {
		return name + ", " + kind + " in " + in
	}
	return name + ", " + kind
}

var pathStep = regexp.MustCompile(`\[("(?:[^"\\]|\\.)*")\]|(\d+)`)

// rowOf returns a row of a list, with the HTML that all rows share.
func rowOf(list map[string]any, key string) map[string]any {
	rows, _ := list["d"].([]any)
	meta, _ := list["m"].(map[string]any)
	field, _ := meta["idKey"].(string)
	for _, r := range rows {
		row, _ := r.(map[string]any)
		if k, _ := row[field].(string); k == key {
			row["s"] = cmp.Or[any](row["s"], list["s"])
			return row
		}
	}
	return nil
}

var (
	tagOrText = regexp.MustCompile(`<(/?)([a-zA-Z][\w-]*)([^>]*)(>|$)`)
	attrName  = regexp.MustCompile(`([\w:.@-]+)\s*=\s*(?:"[^"]*|'[^']*|[^\s"']*)$`)
	voidTags  = []string{"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "source", "track", "wbr"}
)

// placeOf returns the element or the attribute that is open at the end of a
// piece of HTML.
func placeOf(html string) string {
	var open []string
	for _, m := range tagOrText.FindAllStringSubmatch(html, -1) {
		closing, name, attrs := m[1] != "", strings.ToLower(m[2]), m[3]
		switch {
		case m[4] == "":
			if a := attrName.FindStringSubmatch(attrs); a != nil {
				return a[1] + " of <" + name + ">"
			}
			return "<" + name + ">"
		case closing:
			if i := slices.Index(open, name); i >= 0 {
				open = open[:len(open)-1-slices.Index(reversed(open), name)]
			}
		case !slices.Contains(voidTags, name) && !strings.HasSuffix(attrs, "/"):
			open = append(open, name)
		}
	}
	if len(open) == 0 {
		return ""
	}
	return "<" + open[len(open)-1] + ">"
}

func reversed(s []string) []string {
	s = slices.Clone(s)
	slices.Reverse(s)
	return s
}
