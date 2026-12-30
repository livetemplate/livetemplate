package livetemplate_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/inspect/exampleapp"
)

// browserLines are the green lines that need a browser. TestContract in
// e2e/inspect judges them too.
var browserLines = map[string]bool{"decode": true, "merge": true, "render": true, "patch": true, "Before": true, "After": true, "Verdict": true}

// TestInspectServerLines sends the messages of the recording to the example app
// and judges what core records. The numbers of the updates count for the whole
// process, so the app runs in a process of its own, where they are 1 to 5.
func TestInspectServerLines(t *testing.T) {
	if os.Getenv("INSPECT_SERVER_LINES") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestInspectServerLines$", "-test.v")
		cmd.Env = append(os.Environ(), "INSPECT_SERVER_LINES=1")
		out, err := cmd.CombinedOutput()
		if err != nil || !bytes.Contains(out, []byte("32 server lines are green")) {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}

	var steps []exampleapp.Step
	b, err := os.ReadFile(exampleapp.RecordingFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &steps); err != nil {
		t.Fatal(err)
	}
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	app, err := exampleapp.Handler(&exampleapp.Controller{}, nil, livetemplate.WithInspect(rec))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	defer srv.Close()
	ws, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), http.Header{"Origin": {srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	defer func() { _ = ws.Close() }()
	if err := ws.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		for _, f := range s.Frames {
			if f.Dir == "to server" {
				var msg bytes.Buffer // as the client sent it, without the spaces of the file
				if err := json.Compact(&msg, f.Data); err != nil {
					t.Fatal(err)
				}
				if err := ws.WriteMessage(websocket.TextMessage, msg.Bytes()); err != nil {
					t.Fatal(err)
				}
			} else if _, _, err := ws.ReadMessage(); err != nil {
				t.Fatal(err)
			}
		}
	}
	saved, err := exampleapp.Saved()
	if err != nil {
		t.Fatal(err)
	}
	var lines []inspect.Line
	for _, l := range inspect.Lines() {
		stage, _, _ := strings.Cut(strings.TrimPrefix(l.Path, "Stages."), ".")
		if l.Green && !browserLines[stage] {
			lines = append(lines, l)
		}
	}
	records := rec.Records()
	_ = ws.Close() // it does not answer, as a browser does
	for deadline := time.Now().Add(5 * time.Second); len(records) < 5 && time.Now().Before(deadline); records = rec.Records() {
		time.Sleep(5 * time.Millisecond)
	}
	results, err := inspect.Judge(lines, records, saved["example"].Records)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.Problem != "" {
			t.Errorf("%s: %s", r.Name, r.Problem)
		}
	}
	logFaults(t, records)
	if !t.Failed() {
		t.Logf("%d server lines are green", len(lines))
	}
}

// logFaults writes the faults that core found. TestPlantedFaults reads them.
func logFaults(t *testing.T, records []inspect.Record) {
	for _, r := range records {
		if r.Fault.Value != nil {
			t.Logf("update %d: the fault is %+v", r.ID, r.Fault.Value)
		}
	}
}

// TestInspectMoreExamples judges the lines of M3b on updates for which the five
// updates of the example app have no value, such as extra data.
func TestInspectMoreExamples(t *testing.T) {
	b, err := os.ReadFile("inspect/exampleapp/data/more.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples []struct {
		Name, Template string
		States         []map[string]any
		Record         inspect.Record
	}
	if err := json.Unmarshal(b, &examples); err != nil {
		t.Fatal(err)
	}
	for _, e := range examples {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		page := livetemplate.Must(livetemplate.New("page", livetemplate.WithInspect(rec), livetemplate.WithParseText(e.Template))).NewPage()
		for _, s := range e.States {
			if err := page.Update(io.Discard, s); err != nil {
				t.Fatal(err)
			}
		}
		lines := slices.DeleteFunc(inspect.Lines(), func(l inspect.Line) bool { return l.Milestone != "M3b" && l.Path != "Unchanged" })
		records := rec.Records()
		logFaults(t, records)
		results, err := inspect.Judge(lines, records[len(records)-1:], []inspect.Record{e.Record})
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 8 {
			t.Errorf("%d lines, want 8", len(results))
		}
		for _, r := range results {
			if r.Problem != "" {
				t.Errorf("%s, %s: %s", e.Name, r.Name, r.Problem)
			}
		}
	}
}

// TestCompiledExample: the template of the saved sets, which exampleapp writes by
// hand, is what Compile gives today.
func TestCompiledExample(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	if _, err := exampleapp.New(livetemplate.WithInspect(rec)); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	rec.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost/templates/page", nil))
	var got inspect.Template
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, list := range got.Rules {
		for i := range list {
			list[i].Code.Line = 0
		}
	}
	if want := exampleapp.Compiled(); !reflect.DeepEqual(got, want) {
		t.Errorf("Compile gives\n%+v\nand the example has\n%+v", got, want)
	}
}
