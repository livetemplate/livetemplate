package livetemplate_test

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
)

// logApp is what the child process of TestInspectEnvLog runs: two templates of
// apps that send their updates themselves. The rows, the texts and the error
// have the word "private".
func logApp(t *testing.T) {
	run := func(name, src string, opts []livetemplate.Option, states ...any) {
		tmpl, err := livetemplate.New(name, append([]livetemplate.Option{livetemplate.WithFuncs(map[string]any{"check": func(s string) (string, error) {
			if s == "fail" {
				return "", os.NewSyscallError("private error", os.ErrInvalid)
			}
			return s, nil
		}}), livetemplate.WithParseText(src)}, opts...)...)
		if err != nil {
			t.Fatal(err)
		}
		page := tmpl.NewPage()
		for _, s := range states {
			_ = page.Update(io.Discard, s)
		}
	}
	type row struct{ Key, Text string }
	run("list", `<ul>{{range .}}<li data-key="{{.Key}}">{{check .Text}}</li>{{end}}</ul>`, nil,
		[]row{{"a\nb", "private 1"}, {"c", "private 2"}}, []row{{"c", "private 3"}, {"a\nb", "private 1"}}, []row{{"c", "fail"}})

	var own []string
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	rec.OnRecord(func(r inspect.Record) { own = append(own, r.Template) })
	run("text", `<p>{{.}}</p>`, []livetemplate.Option{livetemplate.WithInspect(rec)}, "private 4", "private 5")
	if !slices.Equal(own, []string{"text", "text"}) || len(rec.Records()) != 2 {
		t.Errorf("the recorder of the app got the records %v", own)
	}
}

func TestInspectEnvLog(t *testing.T) {
	if os.Getenv("INSPECT_LOG_APP") != "" {
		logApp(t)
		return
	}
	run := func(value string) (stderr string, err error) {
		cmd := exec.Command(os.Args[0], "-test.run=^TestInspectEnvLog$")
		cmd.Env = append(slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, "LVT_") }), "INSPECT_LOG_APP=1", "LVT_INSPECT="+value)
		var out bytes.Buffer
		cmd.Stderr = &out
		stdout, err := cmd.Output()
		return out.String() + string(stdout), err
	}

	text, err := run("log")
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	if n := strings.Count(text, "LVT_INSPECT is on"); n != 1 {
		t.Errorf("%d warnings, want 1", n)
	}
	for _, want := range []string{" of list: Update, ", " of text: Update, ", "l4 sent: the new order", `"a\nb"`, "p0: "} {
		if !strings.Contains(text, want) {
			t.Errorf("the log does not have %q:\n%s", want, text)
		}
	}

	lines, err := run("json")
	if err != nil {
		t.Fatalf("%v\n%s", err, lines)
	}
	var got []string
	for _, l := range strings.Split(lines, "\n") {
		if !strings.HasPrefix(l, "{") {
			continue
		}
		var r struct {
			Number           uint64
			Template, Action string
			Bytes            int
			Note             string
			Slots            []struct{ At string }
			Rules            []struct{ ID, At, Because string }
		}
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatalf("%v: %s", err, l)
		}
		if r.Number == 0 || r.Note == "" || r.Action != "Update" || r.Bytes == 0 && r.Note != "Core sent no message." || len(r.Rules) == 0 {
			t.Errorf("the line is %s", l)
		}
		got = append(got, r.Template)
	}
	if !slices.Equal(got, []string{"list", "list", "list", "text", "text"}) {
		t.Errorf("the lines are of %v", got)
	}

	for name, log := range map[string]string{"log": text, "json": lines} {
		if strings.Contains(log, "private") {
			t.Errorf("the %s has a value of the app:\n%s", name, log)
		}
	}
	if off, err := run(""); err != nil || strings.Contains(off, "update") || strings.Contains(off, "LVT_INSPECT") {
		t.Errorf("without the variable: %v\n%s", err, off)
	}
	if bad, err := run("yes"); err == nil || !strings.Contains(bad, `invalid LVT_INSPECT "yes"`) {
		t.Errorf("a wrong value: %v\n%s", err, bad)
	}
}

// TestInspectOwnSocket: an app that sends its updates itself has each record
// before Update returns.
func TestInspectOwnSocket(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	var last inspect.Record
	rec.OnRecord(func(r inspect.Record) { last = r })
	page := livetemplate.Must(livetemplate.New("own", livetemplate.WithInspect(rec), livetemplate.WithParseText(`<p>{{.}}</p>`))).NewPage()
	for i := range 3 {
		if err := page.Update(io.Discard, i); err != nil {
			t.Fatal(err)
		}
		if n := len(rec.Records()); n != i+1 || last.Template != "own" || !last.Verdict.None || last.Note == "" {
			t.Fatalf("after update %d: %d records, the last one %+v", i+1, n, last)
		}
	}
}
