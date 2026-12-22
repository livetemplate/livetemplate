package inspect

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect/exampleapp"
)

var record = flag.Bool("record", false, "write "+exampleapp.RecordingFile)

// observer records each DOM change once. It is added before the page loads,
// one time, and each step takes the changes with splice.
const observer = `window.__m=[];document.addEventListener('DOMContentLoaded',()=>{const tag=n=>{const e=n.nodeType===1?n:n.parentElement;if(!e)return'#detached';const k=e.closest('[data-key]');return e.tagName.toLowerCase()+(k?'[data-key='+k.dataset.key+']':'')};const d=n=>n.nodeType===1?n.outerHTML:n.textContent;new MutationObserver(l=>{for(const m of l){__m.push({type:m.type,target:tag(m.target),attr:m.attributeName||undefined,added:[...m.addedNodes].map(d),removed:[...m.removedNodes].map(d)})}}).observe(document.body,{childList:true,subtree:true,characterData:true,attributes:true})});`

// The frame sizes and ops of the five updates on core v0.39.10, from the
// scouts' recording. "in" is to the server, "out" is to the browser.
var wantFrames = []struct {
	in, out []int
	ops     []string
}{
	{out: []int{711}},
	{in: []int{42}, out: []int{122}},
	{in: []int{35}, out: []int{128}},
	{in: []int{27}, out: []int{102}, ops: []string{`["r","2"]`, `["o",["3","1"]]`}},
	{in: []int{28}, out: []int{144}},
}

type userStep struct {
	name string
	acts []chromedp.Action
}

// fiveUpdates is what the user does in the recording: each step makes one
// update.
func fiveUpdates(url string) []userStep {
	return []userStep{
		{"open the page", []chromedp.Action{chromedp.Navigate(url), chromedp.WaitVisible("ul")}},
		{"add", []chromedp.Action{chromedp.SendKeys(`input[name=text]`, "Ship it"), chromedp.Click(`form button`)}},
		{"toggle 2", []chromedp.Action{chromedp.Click(`li[data-key="2"]`)}},
		{"tidy", []chromedp.Action{chromedp.Click(`button[name=tidy]`)}},
		{"clear", []chromedp.Action{chromedp.Click(`button[name=clear]`)}},
	}
}

func TestRecordExample(t *testing.T) {
	var serverLog syncBuffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&serverLog, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	var bundle []byte
	if p := os.Getenv("LVT_CLIENT_BUNDLE"); p != "" {
		var err error
		if bundle, err = os.ReadFile(p); err != nil {
			t.Fatal(err)
		}
	}

	var stMu sync.Mutex
	state := exampleapp.Initial()
	ctrl := &exampleapp.Controller{OnState: func(s exampleapp.State) { stMu.Lock(); state = s; stMu.Unlock() }}
	handler, err := exampleapp.Handler(ctrl, bundle)
	if err != nil {
		t.Fatal(err)
	}
	// Chrome in Docker reaches the host at its gateway address, not at
	// 127.0.0.1, so the server listens on all interfaces.
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: handler}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	url := fmt.Sprintf("http://host.docker.internal:%d/", ln.Addr().(*net.TCPAddr).Port)

	ctx := startChrome(t)
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var s streams
	s.listen(ctx)
	s.dumpOnFailure(t, ctx, serverLog.String)

	expect := template.Must(template.New("page").Parse(exampleapp.Template))
	live, err := exampleapp.New()
	if err != nil {
		t.Fatal(err)
	}
	var steps []exampleapp.Step
	run := func(name string, acts ...chromedp.Action) {
		t.Helper()
		mark := s.mark()
		if err := chromedp.Run(ctx, acts...); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s.waitToBrowser(t, mark, 10*time.Second)
		var pageList, muts string
		settle := chromedp.Evaluate(`new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))`, nil,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) })
		if err := chromedp.Run(ctx, settle,
			chromedp.Evaluate(`document.querySelector('h1').outerHTML+document.querySelector('p').outerHTML+document.querySelector('ul').outerHTML`, &pageList),
			chromedp.Evaluate(`JSON.stringify(window.__m.splice(0))`, &muts)); err != nil {
			t.Fatalf("%s: read the page: %v", name, err)
		}
		var ms []json.RawMessage
		if err := json.Unmarshal([]byte(muts), &ms); err != nil {
			t.Fatal(err)
		}
		stMu.Lock()
		st := state
		stMu.Unlock()
		steps = append(steps, exampleapp.Step{
			Name: name, State: st, Frames: s.since(mark),
			FullTree: fullTree(t, live, st), Expected: expectedList(t, expect, st),
			Page: pageList, Mutations: ms,
		})
	}

	if err := chromedp.Run(ctx, network.Enable(), runtime.Enable(), chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(observer).Do(ctx)
		return err
	})); err != nil {
		t.Fatal(err)
	}
	for _, u := range fiveUpdates(url) {
		run(u.name, u.acts...)
	}

	checkSteps(t, steps)

	got, err := json.MarshalIndent(steps, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := "../../" + exampleapp.RecordingFile
	if *record {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v: run with -record first", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the recording differs from %s. Run with -record if the change is expected.", path)
	}
}

// checkSteps asserts that each page equals html/template's page of the same
// state, the frame sizes and ops, and that update 2 adds one row.
func checkSteps(t *testing.T, steps []exampleapp.Step) {
	t.Helper()
	if len(steps) != len(wantFrames) {
		t.Fatalf("%d steps, want %d", len(steps), len(wantFrames))
	}
	for i, st := range steps {
		if st.Page != st.Expected {
			t.Errorf("update %d (%s): the page is\n  %s\nhtml/template gives\n  %s", i+1, st.Name, st.Page, st.Expected)
		}
		var in, out []int
		var outData bytes.Buffer
		for _, f := range st.Frames {
			if f.Dir == "to server" {
				in = append(in, f.Size)
				continue
			}
			out = append(out, f.Size)
			if err := json.Compact(&outData, f.Data); err != nil {
				t.Errorf("update %d: frame is not JSON: %v", i+1, err)
			}
		}
		w := wantFrames[i]
		if !slices.Equal(in, w.in) || !slices.Equal(out, w.out) {
			t.Errorf("update %d (%s): frame sizes in %v out %v, want in %v out %v", i+1, st.Name, in, out, w.in, w.out)
		}
		for _, op := range w.ops {
			if !strings.Contains(outData.String(), op) {
				t.Errorf("update %d (%s): no op %s in %s", i+1, st.Name, op, outData.String())
			}
		}
	}
	added := 0
	for _, m := range steps[1].Mutations {
		var mut struct{ Added []string }
		if err := json.Unmarshal(m, &mut); err != nil {
			t.Fatal(err)
		}
		for _, a := range mut.Added {
			added += strings.Count(a, `<li data-key="3"`)
		}
	}
	if added != 1 {
		t.Errorf("update 2 adds %d <li data-key=\"3\">, want 1", added)
	}
}

// expectedList is html/template's h1, p and ul for st.
func expectedList(t *testing.T, tmpl *template.Template, st exampleapp.State) string {
	t.Helper()
	var b strings.Builder
	if err := tmpl.Execute(&b, st); err != nil {
		t.Fatal(err)
	}
	h := b.String()
	return h[strings.Index(h, "<h1>") : strings.Index(h, "</ul>")+len("</ul>")]
}

// fullTree is the first-render tree of st, from a clone that has sent nothing.
func fullTree(t *testing.T, live *lt.Template, st exampleapp.State) json.RawMessage {
	t.Helper()
	c, err := live.Clone()
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := c.ExecuteUpdates(&b, &st); err != nil {
		t.Fatal(err)
	}
	return json.RawMessage(bytes.TrimSpace(b.Bytes()))
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *syncBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *syncBuffer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}
