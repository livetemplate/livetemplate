package inspect

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// Result says what Judge found for one line.
type Result struct {
	Line
	// Problem is empty when the line is as the table says. A green line has a
	// problem when a value is missing or wrong, and a red line when all its
	// values are correct.
	Problem string
	// Missing says what a red line still needs.
	Missing string
}

// Judge compares the records of an app with the expected answers, one line at
// a time. A line is as expected when, in each update, its value comes from
// core or the client and is equal to the answer. The words for a reader (a
// reason, a URL, a line of code) are not compared, but a rule that did not apply must have a
// reason.
func Judge(lines []Line, records, answers []Record) ([]Result, error) {
	if len(records) != len(answers) {
		return nil, fmt.Errorf("%d records and %d answers", len(records), len(answers))
	}
	var got, want []any
	for i := range records {
		g, err := decode(records[i])
		if err != nil {
			return nil, err
		}
		w, err := decode(answers[i])
		if err != nil {
			return nil, err
		}
		got, want = append(got, g), append(want, w)
	}
	var results []Result
	for _, l := range lines {
		r := Result{Line: l}
		var diffs []string
		lost := 0
		for i := range got {
			d := differs(partAt(got[i], l.Path), partAt(want[i], l.Path), l.Path)
			if d == notRecorded {
				lost++
			}
			if d != "" {
				diffs = append(diffs, fmt.Sprintf("update %d: %s", i+1, d))
			}
		}
		diff := strings.Join(diffs, "; ")
		if lost > 0 && lost == len(got) {
			diff = "each update: " + notRecorded
		}
		switch {
		case !l.Green:
			r.Missing = diff
			if diff == "" {
				r.Problem = "turn this line green: each update has the expected value"
			}
		case diff != "":
			r.Problem = diff
		}
		results = append(results, r)
	}
	return results, nil
}

func decode(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(b, &out)
	return out, err
}

// partAt returns the Part at the path of a line. It is empty when the record
// has no such stage or list.
func partAt(record any, path string) map[string]any {
	at := record
	for seg := range strings.SplitSeq(path, ".") {
		m, _ := at.(map[string]any)
		at = m[seg]
	}
	p, _ := at.(map[string]any)
	return p
}

const notRecorded = "not recorded"

// differs says how a recorded part is not the expected one.
func differs(got, want map[string]any, path string) string {
	source, _ := got["Source"].(string)
	switch source {
	case "":
		return notRecorded
	case SourceCore, SourceClient:
	default:
		return "the source is " + source
	}
	if got["None"] != want["None"] {
		return fmt.Sprintf("does not apply is %v, want %v", got["None"], want["None"])
	}
	g, w := got["Value"], want["Value"]
	if !strings.HasSuffix(path, ".Data") {
		g, w = facts(g), facts(w)
	}
	if !reflect.DeepEqual(g, w) {
		return fmt.Sprintf("the value is %s, want %s", short(g), short(w))
	}
	return ""
}

// facts removes the texts for a reader. The data of a stage has the names of
// the app in it, so it is compared whole.
func facts(v any) any {
	switch v := v.(type) {
	case map[string]any:
		m := map[string]any{}
		for k, e := range v {
			switch k {
			case "Because", "URL", "Line", "Sent", "NotSent":
			default:
				m[k] = facts(e)
			}
		}
		if m["Applied"] == false {
			m["has a reason"] = v["Because"] != ""
		}
		return m
	case []any:
		l := make([]any, len(v))
		for i, e := range v {
			l[i] = facts(e)
		}
		return l
	}
	return v
}

func short(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	if len(b) > 200 {
		return string(b[:200]) + "..."
	}
	return string(b)
}
