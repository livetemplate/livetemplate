package livetemplate

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/codeplace"
	"github.com/livetemplate/livetemplate/internal/parse"
	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/util"
)

// checked is what the checks of Diff and Encode compare. No tree in it changes
// after the update, so the checks need no lock.
type checked struct {
	old, new, changes *treeNode
	outside           send.Outside
	fault             *atomic.Uint64 // see Page
	before, ended     chan struct{}  // closed when the checks of the last and of this update end
}

// wrote records rule i: what the encoder did with the static HTML.
func (tr *updateTrace) wrote(html build.Statics) {
	if tr == nil {
		return
	}
	rule, because := "i2", fmt.Sprintf("The static HTML is in %d places, and each is different.", html.Parts)
	switch {
	case html.Parts == 0:
		tr.rules("encode", "i", nil)
		return
	case html.Table > 0:
		rule, because = "i1", fmt.Sprintf("The static HTML is in %d places, and %d texts occur more than one time.", html.Parts, html.Table)
	case html.Parts == 1:
		because = "The static HTML is in one place."
	}
	d := decided(rule, because, codeplace.Place{})
	d.Code = tableCode
	tr.rules("encode", "i", []inspect.Decision{d})
}

// tableCode is the code of list i. The encoder does not ask where it is, because it
// also runs without a record.
var tableCode = inspect.Location{File: "internal/build/encode.go", Func: "staticHTML.table"}

// lists records the rules of lists n and k.
func (tr *updateTrace) lists(built parse.Output) {
	by := map[string][]inspect.Decision{}
	for _, l := range built.Lists {
		d := decided(l.Rule, l.Because, l.Code)
		d.At = cmp.Or(l.At, "Page")
		by[l.Rule[:1]] = append(by[l.Rule[:1]], d)
	}
	tr.rules("build", "n", by["n"])
	tr.rules("build", "k", by["k"])
	if n := built.ListsLeftOut; n > 0 {
		tr.r.Note = fmt.Sprintf("The record leaves out %d decisions about lists.", n)
	}
}

// noChecks is for an update without a message.
func (tr *updateTrace) noChecks() {
	for _, id := range []string{"diff", "encode"} {
		s := tr.r.Stages[id]
		s.Check = noPart[inspect.Check]()
		tr.r.Stages[id] = s
	}
	tr.rules("encode", "i", nil)
	tr.r.Fault = noPart[inspect.Cause]()
	tr.r.Extra = tr.r.Fault
}

// beforeChecks is set only by tests.
var beforeChecks func()

// checks compares what Diff and Encode gave with what they got, and names the
// rule of the first fault. An error in a check is no error of the app.
func (tr *updateTrace) checks() {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("The checks of an update panicked", slog.String("component", "inspect"), slog.Any("panic", r))
			tr.rec.Change(tr.r.ID, func(r *inspect.Record) {
				r.Note = strings.TrimSpace(r.Note + " The checks of the server stopped with an error. The app wrote it to its log.")
			})
		}
	}()
	if beforeChecks != nil {
		beforeChecks()
	}
	c := tr.checked
	shown, err := send.Apply(c.old, c.changes)
	ofDiff, d := checkOf(shown, c.new, err)

	tree, outside, err := send.Decode(tr.message)
	ofEncode, e := checkOf(tree, c.changes, err)
	if ofEncode.OK {
		if e = sameOutside(outside, c.outside); e != nil {
			ofEncode = failedCheck(e)
		}
	}

	fault := noPart[inspect.Cause]()
	switch b := tr.r.Stages["build"].Check.Value; {
	case b != nil && !b.OK:
		fault = fromCore(inspect.Cause{Stage: "build", Because: "The HTML of the new tree is not the page of html/template at " + b.At + "."})
	case d != nil:
		fault = fromCore(tr.diffFault(d))
	case e != nil:
		fault = fromCore(tr.encodeFault(e))
	}
	if fault.Value != nil {
		c.fault.CompareAndSwap(0, tr.r.ID)
	}
	tr.rec.Change(tr.r.ID, func(r *inspect.Record) {
		r.Stages = maps.Clone(r.Stages)
		for id, c := range map[string]inspect.Check{"diff": ofDiff, "encode": ofEncode} {
			s := r.Stages[id]
			s.Check = fromCore(c)
			r.Stages[id] = s
		}
		r.Fault = fault
		if first := c.fault.Load(); first < tr.r.ID {
			r.Earlier = first
		}
	})
}

// sameOutside compares what two updates change outside the live part.
func sameOutside(got, want send.Outside) *send.Difference {
	if d := send.Same(text(got.Title), text(want.Title)); d != nil {
		d.Kind = "title"
		return d
	}
	if d := send.Same(linesOf(got.Tags), linesOf(want.Tags)); d != nil {
		d.Kind = "tags"
		return d
	}
	return nil
}

func linesOf(tags send.Tags) string {
	var lines []string
	for tag, attributes := range tags {
		lines = append(lines, "<"+tag+">")
		for name, value := range attributes {
			line := "<" + tag + "> without " + name
			if value != nil {
				line = "<" + tag + "> " + name + "=" + *value
			}
			lines = append(lines, line)
		}
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

func text(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func checkOf(got, want any, err error) (inspect.Check, *send.Difference) {
	d := (*send.Difference)(nil)
	var m *send.Misfit
	switch {
	case errors.As(err, &m):
		d = &send.Difference{At: m.At, Kind: "op", Op: m.Op, Got: m.Problem}
		if m.Want != nil {
			d = &send.Difference{At: m.At, Kind: "rows", Got: m.Rows, Want: m.Want}
		}
	case err != nil:
		d = &send.Difference{At: "Page", Kind: "message", Got: err.Error()}
	default:
		d = send.Same(got, want)
	}
	if d == nil {
		return inspect.Check{OK: true}, nil
	}
	return failedCheck(d), d
}

// sameTree is the check of Merge: got is the tree in the browser.
func sameTree(got, want json.RawMessage) inspect.Check {
	var g, w map[string]any
	err := errors.New("the tree of the browser is much larger than the tree of the server")
	if len(got) <= 2*len(want)+10_000 { // small parts need 50 times their size in memory
		err = errors.Join(json.Unmarshal(got, &g), json.Unmarshal(want, &w))
	}
	check, _ := checkOf(g, w, err)
	return check
}

func failedCheck(d *send.Difference) inspect.Check {
	show := func(v any) json.RawMessage {
		if s, ok := v.(string); ok {
			v = util.Excerpt(s, 80)
		}
		b, _ := json.Marshal(v)
		return b
	}
	return inspect.Check{At: d.At, Kind: d.Kind, Got: show(d.Got), Want: show(d.Want)}
}

// diffRules gives the decisions of Diff that fit, at the deepest place that holds at.
// The ones that say most about the change come first.
func (tr *updateTrace) diffRules(at string, fits func(inspect.Decision) bool) (ds []inspect.Decision) {
	best := -1
	for _, list := range []string{"l", "j", "x", "c"} {
		p := tr.r.Stages["diff"].Rules[list]
		if p.Value == nil {
			continue
		}
		for _, d := range *p.Value {
			n := len(d.At)
			if d.At == "Page" {
				n = 0
			} else if !holds(d.At, at) {
				continue
			}
			if !fits(d) || n < best {
				continue
			}
			if n > best {
				best, ds = n, nil
			}
			ds = append(ds, d)
		}
	}
	return ds
}

// holds says that the slot at is in the slot of the path in, or is this slot.
func holds(in, at string) bool {
	rest, ok := strings.CutPrefix(at, in)
	return ok && (rest == "" || rest[0] == '.' || rest[0] == '[')
}

// opRules is the rule of list l for each operation.
var opRules = map[string]string{"r": "l1", "u": "l2", "a": "l3", "p": "l3", "i": "l3", "o": "l4"}

// diffFault names the rule that gave a wrong change. A rule that was stopped comes
// first: the recorder found itself that its change was necessary.
func (tr *updateTrace) diffFault(d *send.Difference) inspect.Cause {
	ds := tr.diffRules(d.At, func(inspect.Decision) bool { return true })
	var rule inspect.Decision
	pick := func(ok func(inspect.Decision) bool) {
		if i := slices.IndexFunc(ds, ok); rule.Rule == "" && i >= 0 {
			rule = ds[i]
		}
	}
	want := ""
	switch {
	case d.Kind == "op":
		want = opRules[d.Op]
	case d.Kind == "rows":
		want = rowsRule(d, send.Rows(tr.checked.old, d.At))
	case strings.HasSuffix(d.At, "]") || inRow(ds, d.At):
		want = "l2"
	}
	pick(func(x inspect.Decision) bool { return x.Stopped })
	pick(func(x inspect.Decision) bool { return x.Applied && x.Rule[0] == 'x' && x.Rule != "x9" })
	pick(func(x inspect.Decision) bool { return want == "l2" && x.Applied && x.Rule[0] == 'j' })
	pick(func(x inspect.Decision) bool { return x.Rule == want })
	pick(func(x inspect.Decision) bool { return x.Applied })
	sent := "nothing"
	if s := sentAt(tr.checked.changes, rule.At); s != "" {
		sent = s
	}
	return inspect.Cause{Stage: "diff", Rule: rule.Rule, Because: cmp.Or(rule.Because, "The rule applied, and its change is wrong."), Sent: sent, NotSent: notSent(d), Code: rule.Code}
}

// inRow says that at is in a row of the list whose rules are ds.
func inRow(ds []inspect.Decision, at string) bool {
	return len(ds) > 0 && strings.HasPrefix(strings.TrimPrefix(at, ds[0].At), "[")
}

// rowsRule is the rule of list l that makes the rows of Got to those of Want.
func rowsRule(d *send.Difference, old []string) string {
	got, _ := d.Got.([]string)
	want, _ := d.Want.([]string)
	switch missing, extra := without(want, got), without(got, want); {
	case len(missing) > 0:
		return "l3"
	case len(extra) > 0:
		return "l1"
	case slices.Equal(without(got, without(got, old)), without(want, without(want, old))):
		return "l3" // only the new rows are in a wrong place
	}
	return "l4"
}

func without(a, b []string) (out []string) {
	for _, k := range a {
		if !slices.Contains(b, k) {
			out = append(out, k)
		}
	}
	return out
}

func names(keys []string) string {
	const most = 5
	more := ""
	if n := len(keys) - most; n > 0 {
		keys, more = keys[:most], fmt.Sprintf(" and %d more", n)
	}
	return util.Excerpt(strings.Join(keys, ", "), 200) + more
}

// notSent says what the browser still needs. It has no value of a slot, because a
// log can show it.
func notSent(d *send.Difference) string {
	got, _ := d.Got.([]string)
	want, _ := d.Want.([]string)
	switch d.Kind {
	case "rows":
		if m := without(want, got); len(m) > 0 {
			return "add row " + names(m)
		}
		if m := without(got, want); len(m) > 0 {
			return "remove row " + names(m)
		}
		return "the new order " + names(want)
	case "value":
		return "the new value of " + d.At
	case "html":
		return "the new HTML of " + d.At
	case "key":
		return "the slot of the key of the rows of " + d.At
	case "form":
		return fmt.Sprintf("%v at %s", d.Want, d.At)
	}
	return "an operation that fits: " + fmt.Sprint(d.Got)
}

// sentAt says in words what the changes have at a slot, without a value.
func sentAt(tree *treeNode, at string) string {
	var v any = tree
	for _, step := range strings.Split(at, ".") {
		n, ok := v.(*treeNode)
		i := 0
		if _, err := fmt.Sscan(step, &i); !ok || err != nil {
			return "" // a list in a row
		}
		v, _ = n.GetDynamic(i)
	}
	switch v := v.(type) {
	case string:
		return "a text"
	case *treeNode:
		return "a part of the page"
	case []any:
		verbs := map[string]string{"r": "remove row ", "u": "update row ", "a": "add rows", "p": "add rows", "i": "add a row after row ", "o": "the new order "}
		var out []string
		for _, o := range v {
			op := o.([]any)
			name, _ := op[0].(string)
			s := verbs[name]
			switch key := op[1].(type) {
			case string:
				s += key
			case []string:
				s += names(key)
			}
			out = append(out, s)
		}
		return names(out)
	}
	return ""
}

func (tr *updateTrace) encodeFault(d *send.Difference) inspect.Cause {
	c := inspect.Cause{Stage: "encode", Because: "The message has another " + d.Kind + " than the changes from Diff at " + d.At + "."}
	if i := tr.r.Stages["encode"].Rules["i"].Value; i != nil && (d.Kind == "message" || d.Kind == "html") {
		c.Rule, c.Code = (*i)[0].Rule, (*i)[0].Code
	}
	return c
}

// extra names the rule that sent the most bytes that did not change. same has
// these bytes by the path of their value.
func (tr *updateTrace) extra(same map[string]int) {
	if len(same) == 0 {
		tr.r.Extra = noPart[inspect.Cause]()
		return
	}
	bytes := map[string]int{}
	from := map[string]inspect.Decision{}
	for _, at := range slices.Sorted(maps.Keys(same)) {
		var d inspect.Decision
		if ds := tr.diffRules(at, sendsAll); len(ds) > 0 {
			d = ds[0]
		}
		bytes[d.Rule] += same[at]
		if _, ok := from[d.Rule]; !ok {
			from[d.Rule] = d
		}
	}
	worst := ""
	for _, rule := range slices.Sorted(maps.Keys(bytes)) {
		if bytes[rule] > bytes[worst] {
			worst = rule
		}
	}
	d := from[worst]
	why := map[byte]string{
		'j': "Another part of the template shows in the row, and Diff sends this part with all its values. ",
		'x': "Diff sends the full list. ",
		'c': "Diff sends this part of the page with all its values. ",
	}
	if d.Rule == "c8" {
		why['c'] = "The two texts differ only in bytes that are not UTF-8, and a message cannot have them. "
	}
	if worst == "" {
		tr.r.Extra = fromCore(inspect.Cause{Because: "No rule is known for these bytes."})
		return
	}
	tr.r.Extra = fromCore(inspect.Cause{Stage: "diff", Rule: d.Rule, Because: strings.TrimSpace(why[d.Rule[0]] + d.Because), Code: d.Code})
}

// sendsAll is true for a rule that sends a value which can be the old one.
func sendsAll(d inspect.Decision) bool {
	return d.Applied && slices.Contains([]string{"c5", "c8", "x2", "x5", "x6", "j1"}, d.Rule)
}
