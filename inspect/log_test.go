package inspect

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestLogHoldsNoPageText: a log goes to files and to other people.
func TestLogHoldsNoPageText(t *testing.T) {
	const private = "private"
	const control = "\u009b\u202e\U000e0001"
	str := func(v string) Part[string] { return Part[string]{Source: SourceCore, Value: &v} }
	raw := func(v any) Part[json.RawMessage] {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return fromClient(json.RawMessage(b))
	}
	tree := map[string]any{"s": []string{"<ul title='" + private + "'>", "</ul>"}, "0": private}
	r := Record{
		Title: "save" + control, Template: "app", Before: str(private), After: str(private), Correct: str(private), Verdict: str(VerdictWrong),
		Differences: []Difference{{Path: "ul > li[data-key=\"a\\nb\"]", Kind: "text", Got: private, Want: private}},
		Kept:        []Kept{{Path: "form/input", Because: "focus"}},
		Fault:       fromClient(Cause{Stage: "diff", Rule: "c8", Because: private, Sent: "a text" + control, NotSent: "the new value of 0" + control}),
		Slots:       fromClient([]Slot{{ID: "0", Source: "{{.Text}}", Place: Place{"page.tmpl", 7}}}),
		Sizes:       Part[[]Size]{Value: &[]Size{{At: "0", Label: "changes", Bytes: 9}, {Label: "the rest", Bytes: 3}}},
		Stages: map[string]Stage{
			"click":  {Data: raw(ClickData{Action: "save", Data: map[string]string{"text": private}})},
			"up":     {Data: raw(WireData{Message: private})},
			"data":   {Data: raw(map[string]any{"Names": map[string]string{"Text": private}})},
			"build":  {Data: raw(BuildData{Tree: *raw(tree).Value}), Check: fromClient(Check{At: "0", Got: *raw(private).Value, Want: *raw(private).Value})},
			"diff":   {Data: raw(DiffData{Old: *raw(tree).Value, Changes: *raw(tree).Value}), Check: fromClient(Check{At: "0", Got: *raw(private).Value, Want: *raw(private).Value}), Rules: map[string]Part[[]Decision]{"c": fromClient([]Decision{{Rule: "c8", At: "0", Applied: true}})}},
			"encode": {Data: raw(MessageData{Bytes: 12, Message: private})},
			"patch":  {Rules: map[string]Part[[]Decision]{"z": fromClient([]Decision{{Rule: "z3", At: "Page", Applied: true, Because: private}})}},
			"retain": {Rules: map[string]Part[[]Decision]{"p": fromClient([]Decision{{Rule: "p0", At: "Page", Applied: true, Because: private}})}},
		},
	}
	for _, asJSON := range []bool{false, true} {
		var log bytes.Buffer
		rec := NewLog(&log, asJSON)
		rec.Add(r)
		text := log.String()
		if !strings.Contains(text, "the new value of 0") || !strings.Contains(text, "save") || !strings.Contains(text, "c8") || !strings.Contains(text, "li[data-key=") || strings.Count(text, "page.tmpl:7 {{.Text}}") < 2 {
			t.Errorf("the log is\n%s", text)
		}
		if strings.Contains(text, private) {
			t.Errorf("the log has a value of the app:\n%s", text)
		}
		if strings.ContainsAny(text, control) {
			t.Errorf("the log has a control character: %q", text)
		}
		if asJSON {
			var line logLine
			if err := json.Unmarshal([]byte(text), &line); err != nil || line.Action != "save"+control || *line.Fault != (logFault{"diff", "c8", "a text" + control, "the new value of 0" + control}) {
				t.Errorf("the line is not the same JSON: %v, %q, %+v", err, line.Action, line.Fault)
			}
		}
		if asJSON && strings.Count(text, "\n") != 1 {
			t.Errorf("the record has more than one line:\n%s", text)
		}
		if len(rec.Records()) != 0 {
			t.Error("a recorder that only writes a log keeps a record")
		}
	}
}

// TestLogNamesTheFault: the text says which stage is wrong, and blames the browser only
// if no earlier update of the page was wrong.
func TestLogNamesTheFault(t *testing.T) {
	wrong := VerdictWrong
	check := func(ok bool, at string) Stage { return Stage{Check: Part[Check]{Value: &Check{OK: ok, At: at}}} }
	none := Part[Cause]{Source: SourceCore, None: true}
	for _, c := range []struct {
		name string
		r    Record
		want string
		line logLine
	}{
		{"a rule", Record{Fault: Part[Cause]{Value: &Cause{Stage: "diff", Rule: "l4", Sent: "remove row 1", NotSent: "the new order 3, 2"}}, Stages: map[string]Stage{"build": check(true, ""), "diff": check(false, "0"), "encode": check(true, "")}},
			"  THE FAULT IS IN Diff at slot 0.\n     rule: l4\n     sent: remove row 1\n     not sent: the new order 3, 2\n", logLine{Fault: &logFault{"diff", "l4", "remove row 1", "the new order 3, 2"}}},
		{"no slot and no rule", Record{Fault: Part[Cause]{Value: &Cause{Stage: "encode"}}, Stages: map[string]Stage{"diff": check(true, ""), "encode": check(false, "Page")}},
			"  THE FAULT IS IN Encode.\n", logLine{Fault: &logFault{Stage: "encode"}}},
		{"a wrong tree", Record{Fault: Part[Cause]{Value: &Cause{Stage: "build"}}, Stages: map[string]Stage{"build": check(false, "0")}},
			"  THE NEW TREE IS WRONG at slot 0.\n", logLine{Fault: &logFault{Stage: "build"}, WrongTree: &logSlot{At: "0"}}},
		{"the browser", Record{Fault: none, Stages: map[string]Stage{"diff": check(true, ""), "encode": check(true, "")}},
			"  The checks of the server passed, so the fault is in the browser.\n", logLine{}},
		{"an earlier update", Record{Fault: none, Earlier: 3, Stages: map[string]Stage{"diff": check(true, ""), "encode": check(true, "")}},
			"  The server sent a wrong update 3, and this page can be wrong since then.\n", logLine{Earlier: 3}},
		{"no check", Record{Fault: none, Stages: map[string]Stage{"diff": check(true, "")}}, "", logLine{}},
	} {
		c.r.Title, c.r.Verdict = "save", Part[string]{Value: &wrong}
		var text, line bytes.Buffer
		NewLog(&text, false).Add(c.r)
		NewLog(&line, true).Add(c.r)
		if _, after, _ := strings.Cut(text.String(), "  THE PAGE IS WRONG.\n"); after != c.want {
			t.Errorf("%s: the text is\n%s\nwant\n%s", c.name, after, c.want)
		}
		var l logLine
		if err := json.Unmarshal(line.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		if l.Earlier != c.line.Earlier || !reflect.DeepEqual(l.Fault, c.line.Fault) || !reflect.DeepEqual(l.WrongTree, c.line.WrongTree) {
			t.Errorf("%s: the line is %s", c.name, line.String())
		}
	}
}

func TestRecorderLimits(t *testing.T) {
	rec := NewRecorder(Info{}, nil)
	page := func(mib int) Record {
		p := strings.Repeat("a", mib<<20)
		return Record{After: Part[string]{Value: &p}}
	}
	size := func() (n int) {
		for _, r := range rec.Records() {
			n += len(*r.After.Value)
		}
		return n
	}
	for range maxRecords + 5 {
		rec.Add(page(0))
	}
	if n := len(rec.Records()); n != maxRecords {
		t.Errorf("%d records", n)
	}
	for range 12 {
		rec.Add(page(10))
	}
	if n := size(); n != 60<<20 {
		t.Errorf("the records hold %d bytes, want 6 of 10 MiB", n)
	}
	large := rec.Add(page(70))
	if l := rec.Records(); len(l) != 1 || l[0].ID != large {
		t.Errorf("a record that is larger than the limit must stay alone: %d records", len(l))
	}
	small := rec.Add(page(1))
	if l := rec.Records(); len(l) != 1 || l[0].ID != small || rec.bytes != l[0].weight() {
		t.Errorf("%d records, and %d bytes", len(l), rec.bytes)
	}
}
