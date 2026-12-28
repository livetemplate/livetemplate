package inspect

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/gorilla/websocket"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
)

// wireDir has the saved updates of core. wire_fixtures_test.go in the root
// package writes them.
const wireDir = "../../testdata/wire"

type savedUpdates struct {
	Name  string
	Steps []struct {
		Message, HTML, Title string
		InPlace              bool
	}
}

// listsWithOps counts the lists that a message changes with operations.
// tests/wire-fixtures.test.ts in the client repo has the same rule.
func listsWithOps(node any) int {
	n := 0
	switch v := node.(type) {
	case []any:
		if len(v) > 0 {
			if _, op := v[0].([]any); op {
				return 1
			}
		}
	case map[string]any:
		for slot, child := range v {
			if _, err := strconv.Atoi(slot); err == nil { // not s, d, m or the table S
				n += listsWithOps(child)
			}
		}
	}
	return n
}

// replay is a server for one saved case: the first page, the client, and a
// WebSocket that sends a message for each value in next. Each message has a
// number, and rec gets the answers of the client.
func replay(t *testing.T, c savedUpdates, bundle []byte) (url string, next chan<- struct{}, rec *inspect.Recorder) {
	t.Helper()
	rec = inspect.NewRecorder(inspect.Info{}, nil)
	_ = lt.WithInspect(rec) // it sets the comparison
	send := make(chan struct{})
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	serveClient(mux, bundle)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !websocket.IsWebSocketUpgrade(r) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-LiveTemplate-WebSocket", "enabled")
			_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html><head><title></title><script>window.__updates=0;document.addEventListener("lvt:updated",e=>{window.__rules=e.detail.rules;window.__updates++},true)</script></head><body><div data-lvt-id="w">%s</div><script src="/client.js"></script></body></html>`, c.Steps[0].HTML)
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.Close() }()
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			for {
				_, message, err := ws.ReadMessage()
				if err != nil {
					return
				}
				rec.Answer("the tab", message)
			}
		}()
		for _, s := range c.Steps {
			select {
			case <-send:
			case <-closed:
				return
			}
			id := rec.NextID()
			rec.Start(inspect.Record{ID: id, Correct: inspect.Part[string]{Source: inspect.SourceExample, Value: &s.HTML}}, "the tab")
			message := strings.TrimSuffix(s.Message, "}") + fmt.Sprintf(`,"number":%d}`, id)
			if ws.WriteMessage(websocket.TextMessage, []byte(message)) != nil {
				return
			}
			rec.Sent(id)
		}
		<-closed
	})
	return serve(t, mux), send, rec
}

// choices is what the user sees in the ticks and the choices. If the server marks
// no option, the choice is not its own. The client test has the same rule.
const choices = `(root=>JSON.stringify([[...root.querySelectorAll("input")].map(i=>i.checked),[...root.querySelectorAll("select")].map(s=>s.querySelector("option[selected]")?[...s.selectedOptions].map(o=>o.index):s.selectedIndex>=0)]))`

// TestWireFixturesInChrome applies each saved update of core in real Chrome,
// and compares the page with html/template's page. The client comes from
// LVT_CLIENT_BUNDLE, or else it is the pinned one.
func TestWireFixturesInChrome(t *testing.T) {
	bundle := clientBundle(t)
	files, err := filepath.Glob(filepath.Join(wireDir, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no saved updates in %s: %v", wireDir, err)
	}
	serverLog := func() string { return "the server only sends the saved messages" }
	ctx, s := startTab(t, serverLog)
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var c savedUpdates
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		t.Run(c.Name, func(t *testing.T) {
			s.dumpOnFailure(t, ctx, serverLog)
			url, next, rec := replay(t, c, bundle)
			if err := chromedp.Run(ctx, chromedp.Navigate(url)); err != nil {
				t.Fatal(err)
			}
			for i, step := range c.Steps {
				select {
				case next <- struct{}{}:
				case <-time.After(10 * time.Second):
					t.Fatalf("step %d: the client did not connect", i+1)
				}
				waitFor(t, ctx, fmt.Sprintf("update %d", i+1), fmt.Sprintf(`window.__updates===%d`, i+1))
				got := eval[[]string](t, ctx, fmt.Sprintf(`(()=>{const p=h=>{const d=document.createElement("div");d.innerHTML=h;return d};const w=document.querySelector("[data-lvt-id]");return [w.innerHTML,p(%[1]s).innerHTML,document.title,p(%[2]s).textContent,%[3]s(w),%[3]s(p(%[1]s))]})()`, quote(step.HTML), quote(step.Title), choices))
				if got[0] != got[1] {
					t.Errorf("step %d: the page is\n  %s\nhtml/template gives\n  %s", i+1, got[0], got[1])
				}
				if got[4] != got[5] {
					t.Errorf("step %d: the ticks and choices are %s, want %s", i+1, got[4], got[5])
				}
				if step.Title != "" && got[2] != got[3] {
					t.Errorf("step %d: the title is %q, want %q", i+1, got[2], got[3])
				}
				if step.InPlace {
					var message struct{ Tree any }
					if err := json.Unmarshal([]byte(step.Message), &message); err != nil {
						t.Fatal(err)
					}
					lists := listsWithOps(message.Tree)
					rules := eval[[]string](t, ctx, `[...__rules.y,...__rules.z].map(d=>d.rule)`)
					if want := append(slices.Repeat([]string{"y3"}, lists), "z7"); lists == 0 || !slices.Equal(rules, want) {
						t.Errorf("step %d: the client used the rules %v, want %v: Render writes only the rows that changed", i+1, rules, want)
					}
				}
			}
			for i, r := range recordsOf(t, rec, len(c.Steps)) {
				if v := verdict(r); v != inspect.VerdictCorrect {
					t.Errorf("step %d is %q: %+v", i+1, v, r.Differences)
				}
			}
		})
	}
	checkConsole(t, s)
}
