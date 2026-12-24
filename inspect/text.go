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
	"unicode"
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
	t := &text{r: r, all: all, rules: map[string]Rule{}, names: slotNames(r), elements: map[string]string{}}
	for _, s := range stages {
		for _, l := range s.Lists {
			for _, q := range l.Rules {
				t.rules[q.ID] = q
			}
		}
	}
	var build struct{ Tree map[string]any }
	if t.data("build", &build) {
		t.tree = build.Tree
	}
	t.head()
	t.verdict()
	t.build()
	t.fault(stages)
	t.noMessage()
	t.slots()
	if all {
		for _, s := range stages {
			for _, l := range s.Lists {
				if s.ID == "diff" {
					continue
				}
				for _, d := range t.decisions(s.ID, l.ID) {
					t.rule(2, " at "+safe(d.At), d)
				}
			}
		}
	}
	_, err := w.Write(t.b.Bytes())
	return err
}

type text struct {
	b        bytes.Buffer
	r        Record
	all      bool
	rules    map[string]Rule
	names    map[string][]string // the actions of each slot, by Slot.ID
	elements map[string]string   // the element of each slot, by Slot.ID
	tree     map[string]any      // the new tree, which has the element of a slot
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
	verdict := ""
	if v := t.r.Verdict.Value; v != nil {
		verdict = *v
	}
	switch verdict {
	case VerdictWrong:
		t.line(2, "THE PAGE IS WRONG.")
		for _, d := range t.r.Differences {
			t.line(2, "%s %s", safe(d.Path), cmp.Or(kinds[d.Kind], "is different"))
		}
	case VerdictCorrect:
		t.line(2, "The page is correct.")
	case VerdictTooLarge:
		t.line(2, "The page is correct.")
		unchanged = strings.TrimSpace("TOO LARGE. " + unchanged)
	default:
		t.line(2, "The page was not compared.")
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

// build says at which slot the new tree is not the page of html/template. The HTML
// there can have a value of the app, so it is not in the text.
func (t *text) build() {
	c := t.r.Stages["build"].Check.Value
	if c == nil || c.OK {
		return
	}
	at := "the start of the page"
	if c.At != "Page" {
		at = t.describe(c.At)
	}
	t.line(2, "THE NEW TREE IS WRONG at %s.", at)
}

// fault says which stage and which rule made the page wrong.
func (t *text) fault(stages []StageInfo) {
	if f := t.r.Fault.Value; f != nil && f.Stage != "build" { // build tells it itself
		name := f.Stage
		if i := slices.IndexFunc(stages, func(s StageInfo) bool { return s.ID == f.Stage }); i >= 0 {
			name = stages[i].Name
		}
		in := ""
		if c := t.r.Stages[f.Stage].Check.Value; c != nil && !c.OK && c.At != "" && c.At != "Page" {
			in = " at " + t.describe(c.At)
		}
		t.line(2, "THE FAULT IS IN %s%s.", name, in)
		if f.Rule != "" {
			t.line(5, "rule: %s", safe(f.Rule))
		}
		if f.Sent != "" {
			t.line(5, "sent: %s", safe(f.Sent))
		}
		if f.NotSent != "" {
			t.line(5, "not sent: %s", safe(f.NotSent))
		}
	} else if t.r.serverIsRight() {
		if t.r.Earlier != 0 {
			t.line(2, "The server sent a wrong update %d, and this page can be wrong since then.", t.r.Earlier)
			return
		}
		t.line(2, "The checks of the server passed, so the fault is in the browser.")
	}
}

// noMessage says why an update has no message. The reason in the record is the
// text of an error, which can have a value of the app, so it is not in the text.
func (t *text) noMessage() {
	for _, d := range t.decisions("retain", "p") {
		if d.Applied && d.Rule == "p0" {
			t.line(2, "%s: %s", d.Rule, t.rules[d.Rule].When)
			t.line(5, "%s", t.rules[d.Rule].Then)
		}
	}
}

func (t *text) slots() {
	bytesOf := map[string]int{}
	var sent []string
	html, title, rest := 0, 0, 0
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
			case s.Label == "title":
				title += s.Bytes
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
		return cmp.Or(best, at)
	}
	rules := map[string][]Decision{}
	var notSent []string
	for _, list := range []string{"c", "x", "l", "j"} {
		for _, d := range t.decisions("diff", list) {
			o := owner(d.At)
			if _, isSent := bytesOf[o]; !isSent && rules[o] == nil && o != "Page" {
				notSent = append(notSent, o)
			}
			rules[o] = append(rules[o], d)
		}
	}
	stopped := func(at string) bool {
		return slices.ContainsFunc(rules[at], func(d Decision) bool { return d.Stopped })
	}

	for _, d := range rules["Page"] {
		t.decision(2, "Page", d)
	}
	more, moreBytes := 0, 0
	for i, s := range sent {
		if i >= shownSlots && !t.all && !stopped(s) {
			more++
			moreBytes += bytesOf[s]
			continue
		}
		t.line(2, "%s: %s", t.describe(s), count(bytesOf[s], "byte"))
		for _, d := range rules[s] {
			t.decision(4, s, d)
		}
	}
	if more > 0 {
		t.line(2, "%s more: %s", count(more, "slot"), count(moreBytes, "byte"))
	}
	equal := 0
	for _, s := range notSent {
		if t.all || stopped(s) {
			t.line(2, "%s: not sent", t.describe(s))
			for _, d := range rules[s] {
				t.decision(4, s, d)
			}
		} else if slices.ContainsFunc(rules[s], func(d Decision) bool { return d.Rule == "c3" || d.Rule == "c4" }) {
			equal++
		}
	}
	if html > 0 {
		t.line(2, "HTML of the template: %s", count(html, "byte"))
	}
	if title > 0 {
		t.line(2, "title of the page: %s", count(title, "byte"))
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
// it writes each rule. at is the slot of the lines before it.
func (t *text) decision(depth int, at string, d Decision) {
	q := t.rules[d.Rule]
	what, sends := sending(q.Then)
	sent := d.Applied && sends
	stopped := d.Stopped || !d.Applied && t.all && sends
	if !sent && !stopped && !t.all {
		return
	}
	in := ""
	if d.At != at {
		in = " at " + t.describe(d.At)
	}
	switch {
	case sent:
		t.line(depth, "%s sent%s: %s", safe(d.Rule), in, what)
	case stopped:
		t.line(depth, "%s NOT sent%s: %s", safe(d.Rule), in, what)
	default:
		t.rule(depth, in, d)
	}
	because := d.Because
	if because == "" && !strings.HasPrefix(q.When, "None of these") {
		because = q.When
	}
	for i, s := range sentences(because) {
		if i == 0 && d.Applied {
			s = "because " + s
		}
		t.line(depth+3, "%s", safe(s))
	}
}

// rule writes a rule that sends nothing itself.
func (t *text) rule(depth int, in string, d Decision) {
	say := "applied"
	if !d.Applied {
		say = "did not apply"
	}
	t.line(depth, "%s %s%s: %s", safe(d.Rule), say, in, cmp.Or(t.rules[d.Rule].Then, "a rule that is not in the list"))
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
			if start < i {
				out = append(out, s[start:i])
			}
			start = min(i+2, len(s))
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	for i, s := range out {
		first, n := utf8.DecodeRuneInString(s)
		out[i] = string(unicode.ToLower(first)) + s[n:]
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

// maxSource is how much of an action a text shows.
const maxSource = 80

// rowKey is the key of a row in a path.
var rowKey = regexp.MustCompile(`\["(?:[^"\\]|\\.)*"\]`)

// slotNames gives the places and the actions of each slot, by Slot.ID.
func slotNames(r Record) map[string][]string {
	names := map[string][]string{}
	if r.Slots.Value == nil {
		return names
	}
	for _, s := range *r.Slots.Value {
		source := []rune(s.Source)
		if len(source) > maxSource {
			source = append(source[:maxSource], '…')
		}
		name := s.Place.String() + " " + string(source)
		if n := len(s.Calls); n > 0 {
			name += ", called at " + s.Calls[n-1].String()
		}
		names[s.ID] = append(names[s.ID], name)
	}
	return names
}

// nameOf returns the name of the slot at a path. The rows of a list can show
// different actions there.
func nameOf(names map[string][]string, at string) string {
	return strings.Join(names[slotOf(at)], " or ")
}

// slotOf returns the Slot.ID of a path.
func slotOf(at string) string { return rowKey.ReplaceAllString(at, "[]") }

// describe names a slot by its action and its element:
//
//	page.tmpl:2 {{.Text}} in <li> of row "3"
//
// A record of another program can have no actions. The name is then the path.
func (t *text) describe(at string) string {
	id, name := slotOf(at), nameOf(t.names, at)
	element, ok := t.elements[id]
	if !ok {
		element = t.element(at)
		if element != "" && len(t.names[id]) == 1 { // the rows have the same HTML
			t.elements[id] = element
		}
	}
	if name == "" {
		name = "slot " + at
	} else if keys := rowKey.FindAllString(at, -1); len(keys) > 0 {
		key := keys[len(keys)-1]
		element += " of row " + key[1:len(key)-1]
	}
	return safe(name + element)
}

// element returns the element or the attribute that has the slot.
func (t *text) element(at string) string {
	var html strings.Builder
	var node any = t.tree
	for _, step := range pathStep.FindAllStringSubmatch(at, -1) {
		m, _ := node.(map[string]any)
		if step[1] != "" { // the key of a row: go on with the HTML of the rows
			var key string
			_ = json.Unmarshal([]byte(step[1]), &key)
			node = rowOf(m, key)
			continue
		}
		parts, _ := m["s"].([]any)
		i, err := strconv.Atoi(step[2])
		if err != nil || i >= len(parts) {
			return ""
		}
		for _, p := range parts[:i+1] {
			s, _ := p.(string)
			html.WriteString(s)
		}
		node = m[step[2]]
	}
	if in := placeOf(html.String()); in != "" {
		return " in " + in
	}
	return ""
}

var pathStep = regexp.MustCompile(`\[("(?:[^"\\]|\\.)*")\]|(\d+)`)

// rowOf returns a row of a list, with the HTML that all rows share.
func rowOf(list map[string]any, key string) map[string]any {
	rows, _ := list["d"].([]any)
	meta, _ := list["m"].(map[string]any)
	field, _ := meta["idKey"].(string)
	for _, r := range rows {
		row, _ := r.(map[string]any)
		if k, ok := row[field].(string); ok && k == key {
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
			for i := len(open) - 1; i >= 0; i-- {
				if open[i] == name {
					open = open[:i]
					break
				}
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
