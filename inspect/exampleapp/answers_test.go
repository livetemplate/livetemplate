package exampleapp

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"iter"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/inspect"
)

const (
	repos = "https://github.com/livetemplate/"
	// oldRecording is the recording on v0.39.6, with bug #622.
	oldRecording = "../../docs/plans/update-flow/research/mockup-recorder/recording.json"
)

func load[T any](t *testing.T, name string) T {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

func answers(t *testing.T) (inspect.Catalogue, []inspect.Record, []Step) {
	t.Helper()
	return inspect.Catalogue{Compile: inspect.Compile(), Stages: inspect.Stages()}, load[[]inspect.Record](t, "data/answers.json"), load[[]Step](t, "data/recording.json")
}

func bug622(t *testing.T) (inspect.Catalogue, []inspect.Record, []Step) {
	t.Helper()
	saved := load[inspect.Saved](t, "data/bug-622.json")
	var steps []Step
	for _, o := range load[[]oldStep](t, oldRecording) {
		var tree struct {
			S []string `json:"s"`
		}
		if err := json.Unmarshal(o.FullTree, &tree); err != nil {
			t.Fatal(err)
		}
		_, controls, ok := strings.Cut(tree.S[len(tree.S)-1], "</ul>")
		if !ok {
			t.Fatalf("the static HTML after the list is %q", tree.S[len(tree.S)-1])
		}
		o.Expected, o.Page = o.ExpectedList+controls, o.PageList+controls
		steps = append(steps, o.Step)
	}
	return saved.Catalogue, saved.Records, steps
}

// oldStep is a step of the recording on v0.39.6. It has the page only from
// <h1> to </ul>. The rest of the live part is static, so the test takes it
// from the tree.
type oldStep struct {
	Step
	ExpectedList string `json:"expectedList"`
	PageList     string `json:"pageList"`
}

// decisions yields each decision of a record with the id of its rule list.
func decisions(r inspect.Record) iter.Seq2[string, inspect.Decision] {
	return func(yield func(string, inspect.Decision) bool) {
		for _, s := range r.Stages {
			for id, list := range s.Rules {
				if list.Value == nil {
					continue
				}
				for _, d := range *list.Value {
					if !yield(id, d) {
						return
					}
				}
			}
		}
	}
}

func hasRule(cat inspect.Catalogue, rule string) bool {
	for _, s := range cat.Stages {
		for _, l := range s.Lists {
			if slices.ContainsFunc(l.Rules, func(r inspect.Rule) bool { return r.ID == rule }) {
				return true
			}
		}
	}
	return false
}

func find(r inspect.Record, rule string) inspect.Decision {
	for _, d := range decisions(r) {
		if d.Rule == rule {
			return d
		}
	}
	return inspect.Decision{}
}

func TestAnswersMatchRecording(t *testing.T) {
	t.Run("answers", func(t *testing.T) {
		cat, records, steps := answers(t)
		checkRecords(t, cat, records, steps, "keys and hashes", nil)

		var changes []int
		for _, s := range steps {
			changes = append(changes, len(s.Mutations))
		}
		if want := []int{0, 2, 1, 4, 4}; !slices.Equal(changes, want) {
			t.Errorf("updateDOM makes %v changes of the page, want %v", changes, want)
		}

		// #623 repaired update 4.
		r := records[3]
		if *r.Verdict.Value != inspect.VerdictCorrect {
			t.Errorf("update 4 is %s", *r.Verdict.Value)
		}
		for rule, fn := range map[string]string{
			"l1": "removeRows",
			"l4": "orderRows",
			"v4": "mergeList",
		} {
			if d := find(r, rule); !d.Applied || d.Code.Func != fn {
				t.Errorf("update 4: %s does not apply at %s: %+v", rule, fn, d)
			}
		}
	})

	t.Run("bug-622", func(t *testing.T) {
		cat, records, steps := bug622(t)
		// The old recorder kept no page changes for update 1, and kept those
		// of the later updates more than one time.
		checkRecords(t, cat, records, steps, "keys and a hash of each row", []string{"patch"})

		r := records[3]
		if *r.Verdict.Value != inspect.VerdictWrong || r.Fault.Value == nil {
			t.Fatalf("update 4 is %s, with fault %v", *r.Verdict.Value, r.Fault.Value)
		}
		if l4 := find(r, "l4"); !l4.Stopped {
			t.Errorf("the rule of the bug is %+v, want Stopped", l4)
		}
		if f := *r.Fault.Value; f.Stage != "diff" || f.Rule != "l4" || f.Sent == "" || f.NotSent == "" {
			t.Errorf("the fault of update 4 is %+v, want stage diff and rule l4", f)
		}
		follow := map[string]string{"diff": "", "merge": "diff", "render": "diff"}
		for _, s := range cat.Stages {
			if _, ok := follow[s.ID]; s.Check != nil && !ok && !r.Stages[s.ID].Check.Value.OK {
				t.Errorf("the check of %s is not OK", s.ID)
			}
		}
		for stage, follows := range follow {
			c := *r.Stages[stage].Check.Value
			if c.OK || c.Follows != follows || string(squeeze(t, c.Got)) != `["1","3"]` || string(squeeze(t, c.Want)) != `["3","1"]` {
				t.Errorf("the check of %s is %+v", stage, c)
			}
		}
	})
}

func checkRecords(t *testing.T, cat inspect.Catalogue, records []inspect.Record, steps []Step, small string, notRecorded []string) {
	t.Helper()
	if len(records) != 5 || len(steps) != 5 {
		t.Fatalf("%d records and %d recorded updates, want 5 of each", len(records), len(steps))
	}
	for i, r := range records {
		t.Run(r.Title, func(t *testing.T) {
			if r.Version != inspect.Version || r.ID != uint64(i+1) || r.Number.Value == nil || *r.Number.Value != i+1 {
				t.Fatalf("version %d, id %d, number %v", r.Version, r.ID, r.Number.Value)
			}
			checkComplete(t, r, notRecorded)
			if t.Failed() {
				return // the other checks read each value
			}
			checkSlots(t, r)
			checkDecisions(t, cat, r, steps[i])
			checkVerdict(t, cat, r, steps[i])
			var prev *Step
			if i > 0 {
				prev = &steps[i-1]
			}
			checkRecorded(t, r, steps[i], prev, small, notRecorded)
		})
	}
}

// checkComplete asserts that each line has a value or says None. Only the
// data of a stage in notRecorded can be empty.
func checkComplete(t *testing.T, r inspect.Record, notRecorded []string) {
	t.Helper()
	record := normal(t, r)
	for _, l := range inspect.Lines() {
		at := record
		for seg := range strings.SplitSeq(l.Path, ".") {
			m, _ := at.(map[string]any)
			at = m[seg]
		}
		p, _ := at.(map[string]any)
		if p["Source"] == "" && slices.ContainsFunc(notRecorded, func(s string) bool { return l.Path == "Stages."+s+".Data" }) {
			continue
		}
		if none, _ := p["None"].(bool); p["Source"] != inspect.SourceExample || none == (p["Value"] != nil) {
			t.Errorf("%s has at %s: %v", l.Name, l.Path, p)
		}
	}
}

// checkSlots asserts each slot of the page and of a row, with the action at its
// line of the template file.
func checkSlots(t *testing.T, r inspect.Record) {
	t.Helper()
	want := []string{"0", "1", "2", "2[].0", "2[].1", "2[].2", "2[].3"}
	if r.ID == 5 { // the list is empty
		want = want[:3]
	}
	lines := strings.Split(Template, "\n")
	var got []string
	for _, s := range *r.Slots.Value {
		got = append(got, s.ID)
		if s.Place.File != "page.tmpl" || s.Source == "" || !strings.Contains(lines[s.Place.Line-1], s.Source) {
			t.Errorf("slot %s is %+v", s.ID, s)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("the slots are %v, want %v", got, want)
	}
}

// checkDecisions asserts the rules of each list. In the mode "first", one rule
// applies at each place. The rules of a list change must agree with the
// operations of the recorded message.
func checkDecisions(t *testing.T, cat inspect.Catalogue, r inspect.Record, s Step) {
	t.Helper()
	tree, ops := changes(t, s)
	places := map[string][]string{}
	for id, d := range decisions(r) {
		if !strings.Contains(d.At, "[") {
			places[id] = append(places[id], d.At)
		}
	}
	var all, sent []string
	for _, slot := range *r.Slots.Value {
		if strings.Contains(slot.ID, "[]") {
			continue // the lists are about the slots of the page
		}
		all = append(all, slot.ID)
		if _, ok := tree[slot.ID]; ok {
			sent = append(sent, slot.ID)
		}
	}
	compared := all
	if find(r, "c0").Applied {
		compared = []string{"Page"}
	}
	if find(r, "u3").At == "Page" { // a message with the page in full
		sent = []string{"Page"}
	}
	for id, want := range map[string][]string{"c": compared, "u": sent, "w": all} {
		if !slices.Equal(places[id], want) {
			t.Errorf("list %s has decisions for %v, want %v", id, places[id], want)
		}
	}
	var texts []string
	for _, todo := range s.State.Todos {
		texts = append(texts, todo.Text)
	}
	for _, stage := range cat.Stages {
		for _, list := range stage.Lists {
			ds := r.Stages[stage.ID].Rules[list.ID]
			if ds.None {
				continue
			}
			if len(*ds.Value) == 0 {
				t.Errorf("list %s has no decision, and is not None", list.ID)
			}
			applied := map[string]int{}
			for _, d := range *ds.Value {
				if !slices.ContainsFunc(list.Rules, func(r inspect.Rule) bool { return r.ID == d.Rule }) {
					t.Errorf("list %s has no rule %q", list.ID, d.Rule)
				}
				if d.At == "" || !d.Applied && d.Because == "" {
					t.Errorf("rule %s needs a place, and a reason when it did not apply: %+v", d.Rule, d)
				}
				for _, text := range append(texts, s.State.Title, "(done)") {
					if strings.Contains(d.Because, text) {
						t.Errorf("the reason of rule %s has the value %q: %s", d.Rule, text, d.Because)
					}
				}
				if d.Stopped && (d.Applied || *r.Verdict.Value != inspect.VerdictWrong) {
					t.Errorf("rule %s is stopped in a %s update: %+v", d.Rule, *r.Verdict.Value, d)
				}
				if d.Applied {
					applied[d.At]++
				} else {
					applied[d.At] += 0
				}
			}
			for at, n := range applied {
				if list.Mode == "first" && n != 1 {
					t.Errorf("%d rules of list %s apply at %s, want 1", n, list.ID, at)
				}
			}
		}
	}
	for i, op := range []string{"r", "u", "a", "o"} {
		n := strconv.Itoa(i + 1)
		if got, want := find(r, "l"+n).Applied, slices.Contains(ops, op); got != want {
			t.Errorf("l%s applied is %v, and the message has the operations %v", n, got, ops)
		}
		if got, want := find(r, "v"+n).Applied, slices.Contains(ops, op); got != want {
			t.Errorf("v%s applied is %v, and the message has the operations %v", n, got, ops)
		}
	}
	if ops != nil && len(*r.Stages["diff"].Rules["l"].Value) != 4 {
		t.Error("list l must say of each of its 4 rules if it applied")
	}

	// The other rules, from the recording.
	first := r.ID == 1
	applies := func(rule, at string, want bool) {
		t.Helper()
		if got := slices.ContainsFunc(everyDecision(r), func(d inspect.Decision) bool { return d.Rule == rule && d.At == at && d.Applied }); got != want {
			t.Errorf("%s applied at %s is %v, want %v", rule, at, got, want)
		}
	}
	for _, slot := range all {
		_, isSent := tree[slot]
		applies("c3", slot, !first && !isSent)
	}
	applies("p2", "Page", first)
	applies("p4", "Page", !first)
	applies("n1", "2", len(s.State.Todos) == 0)
	if n2 := find(r, "n2"); n2.Applied && !strings.Contains(n2.Because, strconv.Itoa(len(s.State.Todos))) {
		t.Errorf("the reason of n2 is %q, and the list has %d rows", n2.Because, len(s.State.Todos))
	}
	rows, full := "y3", first
	if hasRule(cat, "y8") { // the rules of v0.39.6
		rows, full = "y8", ops == nil
	}
	for _, rule := range []string{"x9", "u1", rows, "w2"} {
		applies(rule, "2", ops != nil)
	}
	applies("z7", "Page", !full)
	applies("z3", "Page", full)
	if !first {
		var click struct{ Action string }
		if err := json.Unmarshal(s.Frames[0].Data, &click); err != nil {
			t.Fatal(err)
		}
		e := map[string][2]string{"add": {"e4", "form"}, "toggle": {"e2", "li"}, "tidy": {"e3", "button"}, "clear": {"e3", "button"}}[click.Action]
		if hasRule(cat, "y8") { // the rules of v0.39.6
			e[0] = map[string]string{"add": "e4", "toggle": "e1", "tidy": "e2", "clear": "e2"}[click.Action]
		}
		applies(e[0], e[1], true)
	}
	var kept struct {
		List struct{ D []map[string]any } `json:"2"`
	}
	if err := json.Unmarshal(s.FullTree, &kept); err != nil {
		t.Fatal(err)
	}
	for _, row := range kept.List.D {
		if _, isText := row["3"].(string); !isText {
			applies("q4", "2", true)
			if want := `"` + row["0"].(string) + `"`; !strings.Contains(find(r, "q4").Because, want) {
				t.Errorf("the reason of q4 is %q, and row %s is different", find(r, "q4").Because, want)
			}
		}
	}
}

func everyDecision(r inspect.Record) (ds []inspect.Decision) {
	for _, d := range decisions(r) {
		ds = append(ds, d)
	}
	return ds
}

// changes returns the tree of the message, and the names of its list
// operations.
func changes(t *testing.T, s Step) (map[string]json.RawMessage, []string) {
	t.Helper()
	var msg struct{ Tree map[string]json.RawMessage }
	if err := json.Unmarshal(s.Frames[len(s.Frames)-1].Data, &msg); err != nil {
		t.Fatal(err)
	}
	var ops [][]any
	if json.Unmarshal(msg.Tree["2"], &ops) != nil {
		return msg.Tree, nil
	}
	var names []string
	for _, op := range ops {
		names = append(names, op[0].(string))
	}
	return msg.Tree, names
}

func checkVerdict(t *testing.T, cat inspect.Catalogue, r inspect.Record, s Step) {
	t.Helper()
	unchanged, total, slots, parts := 0, 0, map[string]int{}, map[string]int{}
	for _, p := range *r.Sizes.Value {
		total += p.Bytes
		if p.Label == "did not change" {
			unchanged += p.Bytes
		}
		if p.At != "" {
			slots[p.At] += p.Bytes
		} else {
			parts[p.Label] = p.Bytes
		}
	}
	tree, _ := changes(t, s)
	for id, v := range tree {
		if n := len(squeeze(t, v)); id != "s" && slots[id] != n {
			t.Errorf("the sizes of slot %s add up to %d, and its value has %d bytes", id, slots[id], n)
		}
	}
	var msg struct{ Meta, Number json.RawMessage }
	if err := json.Unmarshal(s.Frames[len(s.Frames)-1].Data, &msg); err != nil {
		t.Fatal(err)
	}
	reply := len(squeeze(t, msg.Meta))
	want := map[string]int{"the reply": reply, "the rest": total - reply - len(msg.Number)}
	if n := len(msg.Number); n > 0 { // the old recording has no numbers
		want["the update number"] = n
	}
	for _, n := range slots {
		want["the rest"] -= n
	}
	if html, ok := tree["s"]; ok {
		want["page HTML"] = len(squeeze(t, html))
		want["the rest"] -= want["page HTML"]
	}
	if !reflect.DeepEqual(parts, want) {
		t.Errorf("the parts outside the slots are %v, want %v", parts, want)
	}
	if sent := s.Frames[len(s.Frames)-1].Size; total != sent {
		t.Errorf("the sizes add up to %d, and the message has %d bytes", total, sent)
	}
	if *r.Unchanged.Value != unchanged {
		t.Errorf("Unchanged is %d, and the sizes have %d", *r.Unchanged.Value, unchanged)
	}
	verdict := inspect.VerdictCorrect
	switch {
	case s.Page != s.Expected:
		verdict = inspect.VerdictWrong
	case 2*unchanged > total:
		verdict = inspect.VerdictTooLarge
	}
	if *r.Verdict.Value != verdict {
		t.Errorf("the verdict is %s, want %s", *r.Verdict.Value, verdict)
	}
	if r.Fault.None != (verdict != inspect.VerdictWrong) || r.Extra.None != (unchanged == 0) {
		t.Errorf("a %s update with %d unchanged bytes has fault %v and extra %v", verdict, unchanged, r.Fault.Value, r.Extra.Value)
	}
	for _, c := range []*inspect.Cause{r.Fault.Value, r.Extra.Value} {
		if c == nil {
			continue
		}
		known := slices.ContainsFunc(cat.Stages, func(s inspect.StageInfo) bool {
			return s.ID == c.Stage && slices.ContainsFunc(s.Lists, func(l inspect.RuleList) bool {
				return slices.ContainsFunc(l.Rules, func(r inspect.Rule) bool { return r.ID == c.Rule })
			})
		})
		d := find(r, c.Rule)
		if !known || c.Because == "" || c.Code != d.Code || c.Code == (inspect.Location{}) || c == r.Fault.Value && !d.Stopped || c == r.Extra.Value && (!d.Applied || c.Rule != "j1") {
			t.Errorf("the cause is %+v, and its rule is %+v", *c, d)
		}
	}
	failed := map[string]bool{}
	for _, stage := range cat.Stages {
		if stage.Check == nil {
			continue
		}
		c := *r.Stages[stage.ID].Check.Value
		if c.OK && (c.Follows != "" || c.Got != nil || c.Want != nil) || !c.OK && verdict != inspect.VerdictWrong {
			t.Errorf("the check of %s in a %s update is %+v", stage.ID, verdict, c)
		}
		if c.Follows != "" && !failed[c.Follows] {
			t.Errorf("the check of %s follows %q, which did not fail before it", stage.ID, c.Follows)
		}
		failed[stage.ID] = !c.OK
	}
}

// checkRecorded compares each value with what the recorder saw in Chrome. small
// is the name of the small form of a list in that version.
func checkRecorded(t *testing.T, r inspect.Record, s Step, prev *Step, small string, notRecorded []string) {
	t.Helper()
	type obj = map[string]any
	sent := func(f Frame) obj {
		msg := squeeze(t, f.Data)
		if len(msg) != f.Size {
			t.Fatalf("the frame has %d bytes, and was sent with %d", len(msg), f.Size)
		}
		return obj{"Transport": "websocket", "Bytes": f.Size, "Message": string(msg)}
	}
	var msg struct{ Tree, Meta json.RawMessage }
	down := s.Frames[len(s.Frames)-1]
	if err := json.Unmarshal(down.Data, &msg); err != nil {
		t.Fatal(err)
	}

	var click, up, action, serverCopy, browserCopy any
	before := s.Page // the first message changes nothing, because the page came with the first request
	if prev != nil {
		var c struct {
			Action string
			Data   any
		}
		if err := json.Unmarshal(s.Frames[0].Data, &c); err != nil {
			t.Fatal(err)
		}
		click, up = c, sent(s.Frames[0])
		action = obj{"Before": prev.State, "After": s.State, "Reply": msg.Meta}
		before, serverCopy, browserCopy = prev.Page, prev.FullTree, inPageOrder(t, *prev)
	}
	forms := obj{}
	for _, q := range []struct{ rule, form string }{{"q4", "full rows"}, {"q5", small}} {
		if find(r, q.rule).Applied {
			forms["2"] = q.form
		}
	}
	out := sent(down)
	want := obj{
		"click":  click,
		"up":     up,
		"action": action,
		"data":   obj{"Names": obj{"Title": s.State.Title, "Todos": s.State.Todos}},
		"build":  obj{"Tree": s.FullTree},
		"diff":   obj{"Old": serverCopy, "Changes": msg.Tree},
		"encode": obj{"Bytes": out["Bytes"], "Message": out["Message"]},
		"retain": obj{"Tree": s.FullTree, "Forms": forms},
		"down":   out,
		"decode": obj{"Changes": msg.Tree},
		"merge":  obj{"Before": browserCopy, "After": inPageOrder(t, s)},
		"render": obj{"HTML": s.Page},
		"patch":  obj{"Changes": s.Mutations},
	}
	for _, stage := range notRecorded {
		delete(want, stage)
	}
	equal := func(what string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(normal(t, got), normal(t, want)) {
			t.Errorf("%s is\n  %s\nthe recording has\n  %s", what, marshal(t, got), marshal(t, want))
		}
	}
	for stage, w := range want {
		equal("the data of "+stage, r.Stages[stage].Data.Value, w)
	}
	equal("the page before", r.Before.Value, before)
	equal("the page after", r.After.Value, s.Page)
	equal("the correct page", r.Correct.Value, s.Expected)
	for _, p := range []inspect.Part[string]{r.Before, r.After, r.Correct} {
		if p.Value != nil && !strings.Contains(*p.Value, `<form name="add">`) {
			t.Errorf("a page is not the full live part: %s", *p.Value)
		}
	}
}

var rowKey = regexp.MustCompile(`<li data-key="(\d+)"`)

// inPageOrder is the full tree with its rows in the order of the page. The
// browser copy has this order, also when it is wrong.
func inPageOrder(t *testing.T, s Step) any {
	t.Helper()
	tree := normal(t, s.FullTree).(map[string]any)
	list, _ := tree["2"].(map[string]any)
	rows, _ := list["d"].([]any)
	if rows == nil {
		return tree
	}
	byKey := map[string]any{}
	for _, row := range rows {
		byKey[row.(map[string]any)["0"].(string)] = row
	}
	var ordered []any
	for _, m := range rowKey.FindAllStringSubmatch(s.Page, -1) {
		ordered = append(ordered, byKey[m[1]])
	}
	list["d"] = ordered
	return tree
}

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// normal is v as JSON gives it back.
func normal(t *testing.T, v any) any {
	t.Helper()
	var out any
	if err := json.Unmarshal(marshal(t, v), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// squeeze removes the spaces between the parts of a JSON text, so a recorded
// frame has its bytes from the wire again.
func squeeze(t *testing.T, raw json.RawMessage) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCatalogueMatchesLines(t *testing.T) {
	var want []string
	for _, l := range inspect.Lines() {
		if strings.HasPrefix(l.Path, "Stages.") {
			want = append(want, l.Path)
		}
	}
	now, _, _ := answers(t)
	old, _, _ := bug622(t)
	for name, cat := range map[string]inspect.Catalogue{"catalogue": now, "bug-622": old} {
		var got []string
		ids := map[string]bool{}
		for _, s := range cat.Stages {
			got = append(got, "Stages."+s.ID+".Data")
			for _, l := range s.Lists {
				got = append(got, "Stages."+s.ID+".Rules."+l.ID)
				if l.Title == "" || l.Mode != "first" && l.Mode != "all" {
					t.Errorf("%s: list %s has title %q and mode %q", name, l.ID, l.Title, l.Mode)
				}
				for _, r := range l.Rules {
					if ids[r.ID] || !strings.HasPrefix(r.ID, l.ID) || r.When == "" || r.Then == "" {
						t.Errorf("%s: rule %+v of list %s has an empty text, or an id that is not its own", name, r, l.ID)
					}
					ids[r.ID] = true
				}
			}
			if s.Check != nil {
				got = append(got, "Stages."+s.ID+".Check")
			}
			if s.Name == "" || s.Work == "" || s.Promise == "" || len(s.Code) == 0 || !slices.Contains([]string{"browser", "connection", "server"}, s.Side) {
				t.Errorf("%s: stage %s is not complete: %+v", name, s.ID, s)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s has the lines\n%v\nthe table has\n%v", name, got, want)
		}
	}
}

func locations(cat inspect.Catalogue, records []inspect.Record) map[inspect.Location]bool {
	locs := map[inspect.Location]bool{}
	for _, s := range append(cat.Stages, cat.Compile) {
		for _, c := range s.Code {
			locs[c] = true
		}
		for _, l := range s.Lists {
			for _, r := range l.Rules {
				locs[r.Code] = true
			}
		}
	}
	for _, r := range records {
		for _, d := range decisions(r) {
			locs[d.Code] = true
		}
		for _, c := range []*inspect.Cause{r.Fault.Value, r.Extra.Value} {
			if c != nil {
				locs[c.Code] = true
			}
		}
	}
	return locs
}

func TestCodeLocationsExist(t *testing.T) {
	cat, records, _ := answers(t)
	now := locations(cat, records)
	cat, records, _ = bug622(t)
	for l := range locations(cat, records) {
		repo := "livetemplate"
		if strings.HasSuffix(l.File, ".ts") {
			repo = "client"
		}
		line, ok := strings.CutPrefix(l.URL, repos+repo+"/blob/v0.39.6/"+l.File+"#L")
		if _, err := strconv.Atoi(line); !ok || err != nil || l.Func == "" {
			t.Errorf("the URL of %s :: %s is %s", l.File, l.Func, l.URL)
		}
	}
	for l := range now {
		if l.URL != "" || l.Line != 0 {
			t.Errorf("%s :: %s has the URL %q and the line %d. The code can change, so the catalogue has none.", l.File, l.Func, l.URL, l.Line)
		}
	}

	core := 0
	for l := range now {
		if strings.HasSuffix(l.File, ".ts") {
			continue // the client is another repo
		}
		core++
		if !declared(t, "../../"+l.File)[l.Func] {
			t.Errorf("%s has no function %s", l.File, l.Func)
		}
	}
	t.Logf("%d locations in core exist. The functions of %d locations in the client are not examined.", core, len(now)-core)
}

// TestCodeNamesInDocs finds a name of a file, a function or a type that the
// documents about the code still have after the code lost it. It also finds a file
// that docs/design/CODE_STRUCTURE.md does not have.
func TestCodeNamesInDocs(t *testing.T) {
	name := regexp.MustCompile("`([\\w/.-]+\\.go)(?: :: ([^`]+))?`")
	named := map[string]bool{}
	for _, doc := range []string{"docs/guides/new-contributor-walkthrough.md", "docs/design/ARCHITECTURE.md", "docs/design/update-flow-details.md", "docs/design/CODE_STRUCTURE.md"} {
		text, err := os.ReadFile("../../" + doc)
		if err != nil {
			t.Fatal(err)
		}
		clear(named)
		for _, m := range name.FindAllStringSubmatch(string(text), -1) {
			named[m[1]] = true
			file := "../../" + m[1]
			if _, err := os.Stat(file); err != nil {
				t.Errorf("%s: there is no file %s", doc, m[1])
			} else if m[2] != "" && !declared(t, file)[m[2]] {
				t.Errorf("%s: %s has no %s", doc, m[1], m[2])
			}
		}
		if len(named) < 5 {
			t.Errorf("%s has only %d names of files", doc, len(named))
		}
	}

	forTests := []string{"internal/fuzz", "internal/testutil", "internal/benchharness", "e2e", "docs", "testdata"}
	err := fs.WalkDir(os.DirFS("../.."), ".", func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && (slices.Contains(forTests, path) || path != "." && strings.HasPrefix(d.Name(), ".")):
			return fs.SkipDir
		case strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") && !named[path]:
			t.Errorf("docs/design/CODE_STRUCTURE.md does not have the file %s", path)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

var declaredIn = map[string]map[string]bool{} // what declared found, for each file

// declared returns the names that a Go file declares, and a method as Type.Method.
func declared(t *testing.T, file string) map[string]bool {
	t.Helper()
	if names := declaredIn[file]; names != nil {
		return names
	}
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	declaredIn[file] = names
	for _, d := range f.Decls {
		if gen, ok := d.(*ast.GenDecl); ok {
			for _, s := range gen.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					names[s.Name.Name] = true
				case *ast.ValueSpec:
					for _, name := range s.Names {
						names[name.Name] = true
					}
				}
			}
		}
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		name := fn.Name.Name
		if fn.Recv != nil {
			typ := fn.Recv.List[0].Type
			if star, ok := typ.(*ast.StarExpr); ok {
				typ = star.X
			}
			if id, ok := typ.(*ast.Ident); ok {
				name = id.Name + "." + name
			}
		}
		names[name] = true
	}
	return names
}

func TestRulesReached(t *testing.T) {
	cat, records, _ := answers(t)
	reached := map[string]bool{}
	for _, r := range records {
		for _, d := range decisions(r) {
			if d.Applied {
				reached[d.Rule] = true
			}
		}
	}
	total := 0
	for _, s := range cat.Stages {
		for _, l := range s.Lists {
			var ids []string
			for _, r := range l.Rules {
				if reached[r.ID] {
					ids = append(ids, r.ID)
				}
			}
			total += len(l.Rules)
			t.Logf("list %s: %d of %d rules %v", l.ID, len(ids), len(l.Rules), ids)
		}
	}
	t.Logf("%d of %d rules", len(reached), total)
	if len(reached) != 46 || total != 114 {
		t.Errorf("the five updates get to %d of %d rules, want 46 of 114", len(reached), total)
	}
}
