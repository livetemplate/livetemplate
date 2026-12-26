package livetemplate

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/fuzz/generators"
	"github.com/livetemplate/livetemplate/internal/send"
	"pgregory.net/rapid"
)

// firstRows finds the static HTML of the first rows of a list, in an operation "a".
var firstRows = regexp.MustCompile(`\],\{"idKey":"[^"]*"\}\]`)

// checkRecordParts holds the lines of M3b against the message.
func checkRecordParts(fail func(string, ...any), r inspect.Record, message string, rules, causes map[string]int) {
	for _, id := range []string{"diff", "encode"} {
		if c := r.Stages[id].Check.Value; c == nil || !c.OK {
			fail("the check of %s is %+v", id, c)
		}
	}
	if !r.Fault.None {
		fail("the fault is %+v", r.Fault.Value)
	}
	if none := *r.Unchanged.Value == 0; none != r.Extra.None {
		fail("%d bytes did not change, and the reason is %+v", *r.Unchanged.Value, r.Extra)
	}
	if e := r.Extra.Value; e != nil {
		if e.Rule == "" {
			fail("no rule for the extra data")
		}
		causes[e.Rule]++
	}
	i := decisions(r, "encode", "i")
	want := ""
	if strings.Contains(message, `"S":[`) {
		want = "i1"
	} else if strings.Contains(message, `"s":[`) || firstRows.MatchString(message) {
		want = "i2"
	}
	if len(i) > 1 || (len(i) == 0) != (want == "") || len(i) == 1 && i[0].Rule != want {
		fail("rule i is %+v, want %q", i, want)
	}
	if want != "" {
		rules[want]++
	}
	ids := map[string]bool{"Page": true}
	for _, s := range *r.Slots.Value {
		ids[s.ID] = true
	}
	n := map[string]string{}
	for _, d := range decisions(r, "build", "n") {
		rules[d.Rule]++
		if !ids[inspectRow.ReplaceAllString(d.At, "[]")] {
			fail("rule %s is at %s, and the slots are %v", d.Rule, d.At, ids)
		}
		if n[d.At] != "" {
			rules["two rules n at one place"]++
		}
		n[d.At] += d.Rule
	}
	for _, d := range decisions(r, "build", "k") {
		rules[d.Rule]++
		if !strings.Contains(n[d.At], "n2") {
			fail("rule %s is at %s, and list n has %v", d.Rule, d.At, n)
		}
		// Two rows with one key have one address, so take away one n2 for each k.
		n[d.At] = strings.Replace(n[d.At], "n2", "", 1)
	}
	for at, rule := range n {
		if strings.Contains(rule, "n2") {
			fail("the list at %s has rows and no rule k", at)
		}
	}
}

func TestChecksRandom(t *testing.T) {
	rules, causes, updates := map[string]int{}, map[string]int{}, 0
	rapid.Check(t, func(rt *rapid.T) {
		c := generators.GenUpdateCase().Draw(rt, "case")
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		tmpl, err := New("page", WithInspect(rec), WithFuncs(generators.UpdateFuncs), WithParseText(c.Template))
		if err != nil {
			rt.Fatal(err)
		}
		live := tmpl.NewPage()
		for i, state := range c.States {
			var message bytes.Buffer
			if err := live.Update(&message, state); err != nil {
				rt.Fatal(err)
			}
			updates++
			records := rec.Records()
			checkRecordParts(func(why string, args ...any) {
				rt.Helper()
				rt.Fatalf(why+"\n%s\nthe case:\n%s", append(args, message.String(), foundJSON(c, i))...)
			}, records[len(records)-1], message.String(), rules, causes)
		}
	})
	t.Logf("%d updates, rules %v, causes of extra data %v", updates, rules, causes)
}

// TestChecksFixtures makes the pages of testdata/wire with a record. The states are
// maps, so a typed value is a text.
func TestChecksFixtures(t *testing.T) {
	rules, causes := map[string]int{}, map[string]int{}
	for _, f := range wireFiles(t) {
		if f.Name == "todo" { // Text has a method in the real state
			continue
		}
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		tmpl, err := New("page", WithInspect(rec), WithParseText(f.Template))
		if err != nil {
			t.Fatal(err)
		}
		live := tmpl.NewPage()
		for i, s := range f.Steps {
			var state map[string]any
			if err := json.Unmarshal(s.State, &state); err != nil {
				t.Fatal(err)
			}
			var message bytes.Buffer
			if err := live.Update(&message, state); err != nil {
				t.Fatal(err)
			}
			records := rec.Records()
			checkRecordParts(func(why string, args ...any) {
				t.Helper()
				t.Errorf(f.Name+", step %d: "+why, append([]any{i + 1}, args...)...)
			}, records[len(records)-1], message.String(), rules, causes)
		}
	}
	t.Logf("rules %v, causes of extra data %v", rules, causes)
}

// TestChecksNameTheRule changes what Diff or Encode gave, and compares the fault that
// the record then has.
func TestChecksNameTheRule(t *testing.T) {
	type row struct{ ID, T string }
	type state struct {
		P    string
		Rows []row
	}
	rows := func(ids string) state {
		s := state{P: "old"}
		for _, id := range ids {
			s.Rows = append(s.Rows, row{string(id), "old"})
		}
		return s
	}
	with := func(s state, change func(*state)) state { change(&s); return s }
	const page = `<!DOCTYPE html><html lang="{{.P}}"><head><title>{{.P}}</title></head><body><ul>{{range .Rows}}<li data-key="{{.ID}}">{{.T}}</li>{{end}}</ul><p>{{.P}}</p></body></html>`
	list := func(ops ...any) func(*updateTrace) {
		return func(tr *updateTrace) { tr.checked.changes.Dynamics = []any{ops} }
	}
	nothing := func(tr *updateTrace) { tr.checked.changes = &treeNode{} }
	message := func(from, to string) func(*updateTrace) {
		return func(tr *updateTrace) {
			if !bytes.Contains(tr.message, []byte(from)) {
				t.Errorf("no %s in %s", from, tr.message)
			}
			tr.message = bytes.Replace(tr.message, []byte(from), []byte(to), 1)
		}
	}
	newP := with(rows("12"), func(s *state) { s.P = "new" })
	for _, c := range []struct {
		name               string
		from, to           state
		plant              func(*updateTrace)
		stage, rule        string
		sent, notSent      string
		diff, encode, kind string // the place of each failed check, and what is different
	}{
		{"a removed row that is not there", rows("12"), rows("2"), list([]any{"r", "9"}), "diff", "l1", "remove row 9", `an operation that fits: the operation "r" names the row "9", which the browser does not have`, "0", "0", "op"},
		{"no removed row", rows("12"), rows("1"), nothing, "diff", "l1", "nothing", "remove row 2", "0", "0", "rows"},
		{"no new row", rows("12"), rows("123"), nothing, "diff", "l3", "nothing", "add row 3", "0", "0", "rows"},
		{"a new row in a wrong place", rows("12"), rows("132"), list([]any{"i", "2", &treeNode{Dynamics: []any{"3", "old"}}}), "diff", "l3", "add a row after row 2", "the new order 1, 3, 2", "0", "0", "rows"},
		{"no new order", rows("123"), rows("312"), nothing, "diff", "l4", "nothing", "the new order 3, 1, 2", "0", "0", "rows"},
		{"a rule that a bug stopped", rows("123"), rows("312"), func(tr *updateTrace) {
			nothing(tr)
			tr.rules("diff", "l", []inspect.Decision{{Rule: "l4", At: "0", Applied: true}, {Rule: "l3", At: "0", Stopped: true, Because: "It was stopped.", Code: inspect.Location{File: "list.go"}}})
		}, "diff", "l3", "nothing", "the new order 3, 1, 2", "0", "0", "rows"},
		{"an order without a row that is still there", rows("123"), rows("312"), list([]any{"o", []string{"3", "1"}}), "diff", "l1", "the new order 3, 1", "remove row 2", "0", "0", "rows"},
		{"many rows", rows("a"), rows("abcdefgh"), nothing, "diff", "l3", "nothing", "add row b, c, d, e, f and 2 more", "0", "0", "rows"},
		{"an old value of a row", rows("12"), with(rows("12"), func(s *state) { s.Rows[1].T = "new" }), list([]any{"u", "2", &treeNode{Dynamics: []any{nil, "x"}}}), "diff", "j1", "update row 2", `the new value of 0["2"].1`, `0["2"].1`, `0["2"].1`, "value"},
		{"an old text", rows("12"), newP, nothing, "diff", "c8", "nothing", "the new value of 1", "1", "1", "value"},
		{"a part and no text", rows("12"), newP, func(tr *updateTrace) {
			tr.checked.changes = &treeNode{Dynamics: []any{nil, &treeNode{Statics: []string{"x"}}}}
		}, "diff", "c8", "a part of the page", "a text at 1", "1", "1", "form"},
		{"other HTML of the rows", state{}, rows("1"), func(tr *updateTrace) {
			tr.checked.changes.Dynamics[0].([]any)[0].([]any)[2] = []string{"<li data-key=\"", "\">", "</b>"}
		}, "diff", "l3", "add rows", "the new HTML of 0", "0", "0", "html"},
		{"another slot of the key", state{}, rows("1"), func(tr *updateTrace) {
			tr.checked.changes.Dynamics[0].([]any)[0].([]any)[3] = map[string]any{"idKey": "1"}
		}, "diff", "l3", "add rows", "the slot of the key of the rows of 0", "0", "0", "key"},
		{"another text in the message", rows("12"), newP, message(`"1":"new"`, `"1":"nwe"`), "encode", "", "", "", "", "1", "value"},
		{"another title in the message", rows("12"), newP, message(`"title":"new"`, `"title":"nwe"`), "encode", "", "", "", "", "Page", "title"},
		{"another attribute of <html>", rows("12"), newP, message(`"lang":"new"`, `"lang":"nwe"`), "encode", "", "", "", "", "Page", "tags"},
		{"a message that is no JSON", state{}, rows("1"), message(`}`, `]`), "encode", "i2", "", "", "", "Page", "message"},
		{"a wrong tree", rows("12"), newP, func(tr *updateTrace) {
			s := tr.r.Stages["build"]
			s.Check = fromCore(inspect.Check{At: "1"})
			tr.r.Stages["build"] = s
		}, "build", "", "", "", "", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := inspect.NewRecorder(inspect.Info{}, nil)
			tmpl := Must(New("page", WithInspect(rec), WithParseText(page)))
			p := tmpl.NewPage()
			if err := p.Update(io.Discard, c.from); err != nil {
				t.Fatal(err)
			}
			tr := newTrace(tmpl, "", "x")
			msg, err := p.update(c.to, nil, send.Cause{}, tr)
			if err != nil {
				t.Fatal(err)
			}
			if err := tr.send(msg, func([]byte) (string, error) { return "", nil }); err != nil {
				t.Fatal(err)
			}
			c.plant(tr)
			tr.finish()
			next := with(c.to, func(s *state) { s.P = "last" })
			if err := p.Update(io.Discard, next); err != nil {
				t.Fatal(err)
			}
			r, after := rec.Records()[1], rec.Records()[2]
			f := r.Fault.Value
			if f == nil {
				t.Fatalf("no fault, and the checks are %+v and %+v", r.Stages["diff"].Check.Value, r.Stages["encode"].Check.Value)
			}
			if f.Stage != c.stage || f.Rule != c.rule || f.Sent != c.sent || f.NotSent != c.notSent || f.Because == "" || (f.Code.File == "") != (f.Rule == "") {
				t.Errorf("the fault is %+v", f)
			}
			for stage, at := range map[string]string{"diff": c.diff, "encode": c.encode} {
				check := r.Stages[stage].Check.Value
				if check.OK != (at == "") || check.At != at {
					t.Errorf("the check of %s is %+v, want one at %q", stage, check, at)
				}
				if at != "" && stage == c.stage && check.Kind != c.kind {
					t.Errorf("the check of %s has the kind %q, want %q", stage, check.Kind, c.kind)
				}
			}
			if r.Earlier != 0 || !after.Fault.None || after.Earlier != r.ID {
				t.Errorf("update %d names the earlier update %d. The next one has the fault %+v and names %d", r.ID, r.Earlier, after.Fault, after.Earlier)
			}
			p.forget() // the browser asked for the full page
			if err := p.Update(io.Discard, next); err != nil {
				t.Fatal(err)
			}
			if full := rec.Records()[3]; full.Earlier != 0 {
				t.Errorf("the full page names the earlier update %d", full.Earlier)
			}
		})
	}
}

// TestChecksStop: an error in a check ends no request, no connection and no app, and
// the record is complete.
func TestChecksStop(t *testing.T) {
	failChecks.Store(true)
	defer failChecks.Store(false)
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	page := Must(New("page", WithInspect(rec), WithParseText(`<p>{{.}}</p>`))).NewPage()
	if err := page.Update(io.Discard, "a"); err != nil {
		t.Fatal(err)
	}
	if err := page.Update(writerFunc(func([]byte) (int, error) { return 0, errors.New("closed") }), "b"); err == nil {
		t.Error("the error of the writer is lost")
	}
	records := rec.Records()
	if len(records) != 2 {
		t.Fatalf("%d records", len(records))
	}
	for i, want := range []string{"The app sends its updates itself, so no browser answers.", "Core could not send the message."} {
		if n := records[i].Note; !strings.HasPrefix(n, want) || !strings.Contains(n, "The checks of the server stopped with an error.") {
			t.Errorf("the note of update %d is %q", i+1, n)
		}
	}
}

// TestChecksInOrder: over HTTP, the checks of a second request can start before those of
// the first one. The second record must still say that the first update was wrong.
func TestChecksInOrder(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	complete := make(chan inspect.Record, 3)
	rec.OnRecord(func(r inspect.Record) { complete <- r })
	tmpl := Must(New("page", WithInspect(rec), WithParseText(`<p>{{.}}</p>`)))
	page := tmpl.NewPage()
	var traces []*updateTrace
	for _, state := range []string{"a", "b", "c"} {
		tr := newTrace(tmpl, "http", "x")
		message, err := page.update(state, nil, send.Cause{}, tr)
		if err != nil {
			t.Fatal(err)
		}
		if err := tr.send(message, func([]byte) (string, error) { return "", nil }); err != nil {
			t.Fatal(err)
		}
		tr.noAnswer = "No browser answers."
		traces = append(traces, tr)
	}
	traces[0].finishLater()
	<-complete
	traces[1].checked.changes = &treeNode{}
	traces[2].finishLater()
	select {
	case r := <-complete:
		t.Fatalf("update %d did not wait for the checks of the one before it", r.ID)
	case <-time.After(50 * time.Millisecond):
	}
	traces[1].finishLater()
	second, third := <-complete, <-complete
	if second.Fault.None || third.Earlier != second.ID {
		t.Errorf("the second record has the fault %+v, and the third one names %d", second.Fault, third.Earlier)
	}
}

// TestSameTreeRefusesAFlood: small parts need much more memory than their text.
func TestSameTreeRefusesAFlood(t *testing.T) {
	flood := json.RawMessage(`{"0":[` + strings.Repeat(`{"0":0},`, 100_000) + `{}]}`)
	allocated := testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			if sameTree(flood, json.RawMessage(`{"0":"a"}`)).OK {
				b.Fatal("the trees are equal")
			}
		}
	}).AllocedBytesPerOp()
	if allocated > 100_000 {
		t.Errorf("the check needs %d bytes", allocated)
	}
}
