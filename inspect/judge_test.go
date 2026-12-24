package inspect

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func load[T any](t *testing.T, file string) (v T) {
	t.Helper()
	b, err := os.ReadFile("exampleapp/data/" + file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return v
}

func readAnswers(t *testing.T) []Record { return load[[]Record](t, "answers.json") }

// fromCore returns the answers as if core recorded the parts of the lines
// that keep reports true for.
func fromCore(t *testing.T, keep func(Line) bool) []Record {
	t.Helper()
	var out []Record
	for _, a := range readAnswers(t) {
		r, err := decode(a)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range Lines() {
			p := partAt(r, l.Path)
			if keep(l) {
				p["Source"] = SourceCore
			} else {
				p["Source"], p["None"], p["Value"] = "", false, nil
			}
		}
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var rec Record
		if err := json.Unmarshal(b, &rec); err != nil {
			t.Fatal(err)
		}
		out = append(out, rec)
	}
	return out
}

func isGreen(l Line) bool { return l.Green }

// problems returns the names of the lines with a problem, and the problems.
func problems(t *testing.T, records []Record) (names, texts []string) {
	t.Helper()
	results, err := Judge(Lines(), records, readAnswers(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != len(Lines()) {
		t.Fatalf("%d results for %d lines", len(results), len(Lines()))
	}
	for _, r := range results {
		if r.Problem != "" {
			names, texts = append(names, r.Name), append(texts, r.Problem)
		}
		if !r.Green && (r.Missing == "") != (r.Problem != "") {
			t.Errorf("the red line %s has the problem %q and misses %q", r.Name, r.Problem, r.Missing)
		}
	}
	return names, texts
}

func TestJudgeAcceptsTheTable(t *testing.T) {
	if names, texts := problems(t, fromCore(t, isGreen)); names != nil {
		t.Errorf("%v: %v", names, texts)
	}
}

// changePart changes the part of a line in one record, as JSON.
func changePart(t *testing.T, r *Record, path string, change func(p map[string]any)) {
	t.Helper()
	m, err := decode(*r)
	if err != nil {
		t.Fatal(err)
	}
	change(partAt(m, path))
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	*r = Record{}
	if err := json.Unmarshal(b, r); err != nil {
		t.Fatal(err)
	}
}

func TestJudgeCatchesLostValue(t *testing.T) {
	for _, l := range Lines() {
		if !l.Green {
			continue
		}
		for name, change := range map[string]func(p map[string]any){
			"lost":    func(p map[string]any) { p["Source"], p["None"], p["Value"] = "", false, nil },
			"example": func(p map[string]any) { p["Source"] = SourceExample },
			"another value": func(p map[string]any) {
				switch v := p["Value"].(type) {
				case float64:
					p["Value"] = v + 1
				case string:
					p["Value"] = v + "x"
				case []any:
					p["Value"] = v[:len(v)-1]
				default:
					p["Value"] = map[string]any{"Bytes": 1}
				}
			},
			"does not apply": func(p map[string]any) { p["None"], p["Value"] = true, nil },
		} {
			records, at := fromCore(t, isGreen), -1
			for i := range records { // an update in which the part applies
				if m, err := decode(records[i]); err != nil {
					t.Fatal(err)
				} else if partAt(m, l.Path)["Value"] != nil {
					at = i
				}
			}
			if at < 0 { // it applies in no update of the example app
				lostInMore(t, l, name, change)
				continue
			}
			changePart(t, &records[at], l.Path, change)
			if names, texts := problems(t, records); len(names) != 1 || names[0] != l.Name || !strings.HasPrefix(texts[0], fmt.Sprintf("update %d: ", at+1)) {
				t.Errorf("%s, %s: the judge finds %v %v", l.Name, name, names, texts)
			}
		}
	}
}

// lostInMore is TestJudgeCatchesLostValue for the reasons of a fault and of extra data,
// which only the updates with bug 622 have.
func lostInMore(t *testing.T, l Line, name string, change func(p map[string]any)) {
	t.Helper()
	for i, a := range load[Saved](t, "bug-622.json").Records {
		if m, err := decode(a); err != nil {
			t.Fatal(err)
		} else if partAt(m, l.Path)["Value"] == nil {
			continue
		}
		record := a
		changePart(t, &record, l.Path, func(p map[string]any) { p["Source"] = SourceCore })
		for want, r := range map[bool]Record{false: record, true: a} {
			if want {
				r = record
				changePart(t, &r, l.Path, change)
			}
			results, err := Judge([]Line{l}, []Record{r}, []Record{a})
			if err != nil {
				t.Fatal(err)
			}
			if (results[0].Problem != "") != want {
				t.Errorf("%s, %s, example %d: the judge finds %q", l.Name, name, i, results[0].Problem)
			}
		}
		return
	}
	t.Errorf("no example has a value for %s", l.Name)
}

func TestJudgeCatchesUnmarkedGreen(t *testing.T) {
	for _, red := range Lines() {
		if red.Green {
			continue
		}
		records := fromCore(t, func(l Line) bool { return l.Green || l.Path == red.Path })
		if names, texts := problems(t, records); len(names) != 1 || names[0] != red.Name || !strings.Contains(texts[0], "turn this line green") {
			t.Errorf("%s has the expected answer, and the judge finds %v %v", red.Name, names, texts)
		}
		// With the value of one update missing, the line can stay red.
		changePart(t, &records[2], red.Path, func(p map[string]any) { p["Source"] = "" })
		if names, texts := problems(t, records); names != nil {
			t.Errorf("%s has only a part of its value, and the judge finds %v %v", red.Name, names, texts)
		}
	}
}

func TestJudgeComparesFactsOnly(t *testing.T) {
	all := func(Line) bool { return true }
	lines := Lines()
	for i := range lines {
		lines[i].Green = true
	}
	judge := func(change func(*Decision)) int {
		records := fromCore(t, all)
		change(&(*records[3].Stages["diff"].Rules["l"].Value)[1])
		results, err := Judge(lines, records, readAnswers(t))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, r := range results {
			if r.Problem != "" {
				n++
			}
		}
		return n
	}
	if n := judge(func(d *Decision) { d.Because, d.Code.URL = "other words", "" }); n != 0 {
		t.Errorf("a reason and a URL make %d lines wrong", n)
	}
	for name, change := range map[string]func(*Decision){
		"rule": func(d *Decision) { d.Rule = "l9" }, "at": func(d *Decision) { d.At = "x" },
		"applied": func(d *Decision) { d.Applied = !d.Applied }, "func": func(d *Decision) { d.Code.Func = "x" },
		"no reason": func(d *Decision) { d.Because = "" },
	} {
		if n := judge(change); n != 1 {
			t.Errorf("another %s makes %d lines wrong, want 1", name, n)
		}
	}
	if _, err := Judge(lines, nil, readAnswers(t)); err == nil {
		t.Error("no records and five answers give no error")
	}
}

// TestJudgeComparesEachValue changes each value of each line, one at a time.
func TestJudgeComparesEachValue(t *testing.T) {
	changed := 0
	for _, r := range append(readAnswers(t), load[Saved](t, "bug-622.json").Records...) {
		want, err := decode(r)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decode(r)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range Lines() {
			g, w := partAt(got, l.Path), partAt(want, l.Path)
			g["Source"] = SourceCore
			if d := differs(g, w, l.Path); d != "" {
				t.Fatalf("%s: the answer differs from itself: %s", l.Name, d)
			}
			none, _ := g["None"].(bool)
			g["None"] = !none
			if differs(g, w, l.Path) == "" {
				t.Errorf("%s: None is not compared", l.Name)
			}
			g["None"] = none
			walk(g["Value"], "Value", func(v any) { g["Value"] = v }, func(at string) {
				changed++
				words := !strings.HasSuffix(l.Path, ".Data") && (strings.HasSuffix(at, ".Because") || strings.HasSuffix(at, ".URL") || strings.HasSuffix(at, ".Line") ||
					strings.HasSuffix(at, ".Sent") || strings.HasSuffix(at, ".NotSent"))
				if same := differs(g, w, l.Path) == ""; same != words {
					t.Errorf("%s of %s: another value at %s is seen: %v", l.Name, r.Title, at, !same)
				}
			})
		}
	}
	if changed < 3000 {
		t.Errorf("only %d values changed", changed)
	}
}

// walk puts another value at each leaf of v, calls check, and puts the leaf
// back.
func walk(v any, at string, set func(any), check func(at string)) {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			walk(e, at+"."+k, func(x any) { v[k] = x }, check)
		}
	case []any:
		for i, e := range v {
			walk(e, at+"[]", func(x any) { v[i] = x }, check)
		}
	default:
		if v != "another value" {
			set("another value")
			check(at)
			set(v)
		}
	}
}
