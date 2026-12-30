package inspect

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/inspect/exampleapp"
	"github.com/livetemplate/livetemplate/internal/testutil/partner"
)

// change is one text of a file of core, and the text that takes its place.
type change struct{ file, from, to string }

// plant writes the files with a bug to a new folder. It gives the file that tells
// the go command to build them in place of the real ones.
func plant(t *testing.T, changes ...change) (overlay string) {
	t.Helper()
	dir, replace := t.TempDir(), map[string]string{}
	for i, c := range changes {
		path, err := filepath.Abs(filepath.Join("../..", c.file))
		if err != nil {
			t.Fatal(err)
		}
		code, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(code), c.from); n != 1 {
			t.Fatalf("%s has %q %d times, so this test plants no bug", c.file, c.from, n)
		}
		replace[path] = filepath.Join(dir, fmt.Sprintf("%d.go", i))
		if err := os.WriteFile(replace[path], []byte(strings.Replace(string(code), c.from, c.to, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		t.Fatal(err)
	}
	overlay = filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(overlay, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return overlay
}

// updatesOf waits until the app at api has n records, and gives them.
func updatesOf(t *testing.T, api string, n int) []inspect.Record {
	t.Helper()
	var list inspect.Updates
	for range 200 { // an update is in the list when the browser answered
		if getJSON(t, api+"updates", &list); len(list.List) >= n {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(list.List) != n {
		t.Fatalf("%d records, want %d", len(list.List), n)
	}
	records := make([]inspect.Record, n)
	for i, u := range list.List {
		getJSON(t, fmt.Sprintf("%supdates/%d", api, u.ID), &records[i])
	}
	return records
}

func verdict(r inspect.Record) string {
	if r.Verdict.Value == nil {
		return "none: " + r.Note
	}
	return *r.Verdict.Value
}

// TestPlantedBug622 builds the example with the bug of issue 622: the new order
// of the rows goes out only when no row goes and no row is new. The tool must
// find the wrong page, and must name the rule that did not apply.
func TestPlantedBug622(t *testing.T) {
	t.Setenv("GOFLAGS", "-overlay="+plant(t, change{"internal/diff/list.go", "if stays && at < last {", "if stays && at < last && len(l.newKeys) == len(l.oldKeys) {"}))

	port, _, log := startCommand(t)
	ctx, s := startTab(t, log.String)
	for _, u := range fiveUpdates("http://host.docker.internal:" + port + "/") {
		mark := s.mark()
		if err := chromedp.Run(ctx, u.acts...); err != nil {
			t.Fatalf("%s: %v", u.name, err)
		}
		s.waitToBrowser(t, mark)
	}
	records := updatesOf(t, "http://127.0.0.1:"+port+"/inspect/", 5)
	for i, r := range records {
		want := inspect.VerdictCorrect
		if i == 3 {
			want = inspect.VerdictWrong
		}
		if v := verdict(r); v != want {
			t.Errorf("update %d is %q, want %q: %+v", i+1, v, want, r.Differences)
		}
	}
	if d := records[3].Differences; len(d) != 1 || d[0].Kind != "place" || !strings.HasPrefix(d[0].Path, "ul > li[") {
		t.Errorf("the differences are %+v, want one row in the wrong place", d)
	}
	rules := *records[3].Stages["diff"].Rules["l"].Value
	i := slices.IndexFunc(rules, func(d inspect.Decision) bool { return d.Rule == "l4" })
	if i < 0 || rules[i].Applied || !rules[i].Stopped || !strings.Contains(rules[i].Because, `Row "2" is only in the old list`) {
		t.Errorf("the rules of the list are %+v, want l4 stopped, with row 2 in its reason", rules)
	}

	// The check of Diff and the reason are those that a person wrote for this bug.
	saved, err := exampleapp.Saved()
	if err != nil {
		t.Fatal(err)
	}
	got, want := records[3], saved["bug-622"].Records[3]
	if got.Fault.Value == nil {
		t.Fatalf("the fault is %+v", got.Fault)
	}
	if g, w := *got.Fault.Value, *want.Fault.Value; g.Stage != w.Stage || g.Rule != w.Rule || g.Sent != w.Sent || g.NotSent != w.NotSent {
		t.Errorf("the fault is %+v\nwant %+v", g, w)
	}
	if g, w := got.Stages["diff"].Check.Value, want.Stages["diff"].Check.Value; g == nil || g.OK || !sameJSON(t, g.Got, w.Got) || !sameJSON(t, g.Want, w.Want) {
		t.Errorf("the check of Diff is %+v, want %+v", g, w)
	}
	if c := got.Stages["encode"].Check.Value; c == nil || !c.OK {
		t.Errorf("the check of Encode is %+v. Encode wrote what Diff gave", c)
	}

	// The page of the tool shows the same.
	html := openPage(t, ctx, s, fmt.Sprintf("http://host.docker.internal:%s/inspect/#u%d-diff", port, records[3].ID), "#sheet h2", 1280, 800)
	contains(t, html, "The correct sequence is 3, 1", "is in the wrong place", "The fault starts at Diff.", "the new order 3, 1", "The condition that said no:", "This rule explains the fault.")
}

type wordState struct{ Word string }

type wordCtrl struct{}

func (wordCtrl) Next(s wordState, _ *lt.Context) (wordState, error) {
	s.Word = "second"
	return s, nil
}

// TestFaultInTheBrowser: the browser writes another text than Render gave. The page
// is wrong, and only the check of Patch fails.
func TestFaultInTheBrowser(t *testing.T) {
	saved, err := exampleapp.Saved()
	if err != nil {
		t.Fatal(err)
	}
	info, log := inspect.Info{Catalogue: saved["example"].Catalogue}, &syncBuffer{}
	rec := inspect.NewRecorder(info, nil)
	rec.Log(log, false)
	const page = `<!DOCTYPE html><html><head><title>W</title></head><body><p>{{.Word}}</p><button name="next">Next</button>
<script>{const p=Node.prototype,d=Object.getOwnPropertyDescriptor(p,"nodeValue");Object.defineProperty(p,"nodeValue",{get:d.get,set(v){d.set.call(this,v==="second"?"secnod":v)}})}</script>
<script src="/client.js"></script></body></html>`
	ctx, s := startTab(t, log.String)
	if err := chromedp.Run(ctx, chromedp.Navigate(serveApp(t, clientBundle(t), page, wordCtrl{}, &wordState{Word: "first"}, lt.WithInspect(rec))), chromedp.WaitVisible("button")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
	if err := chromedp.Run(ctx, chromedp.Click("button")); err != nil {
		t.Fatal(err)
	}
	r := recordsOf(t, rec, 2)[1]
	if v := verdict(r); v != inspect.VerdictWrong {
		t.Fatalf("the verdict is %q, want wrong", v)
	}
	onlyFails(t, r, "patch")
	live := startLive(t)
	id := live.restart(info, nil).Add(r)
	contains(t, openPage(t, ctx, s, fmt.Sprintf("%s#u%d-patch", live.base, id), "#sheet h2", 1280, 800), "The fault starts at Change the page.")
}

// onlyFails checks that the fault is at this stage, and that each check before it passed.
func onlyFails(t *testing.T, r inspect.Record, stage string) {
	t.Helper()
	if f := r.Fault.Value; f == nil || f.Stage != stage {
		t.Errorf("the fault is %+v, want the stage %s", r.Fault.Value, stage)
	}
	for _, id := range []string{"diff", "encode", "merge", "render", "patch"} {
		c := r.Stages[id].Check.Value
		if c == nil || c.OK == (id == stage) {
			t.Errorf("the check of %s is %+v", id, c)
		}
		if id == stage {
			break
		}
	}
}

// plantedClient builds the client with a bug in one of its files.
func plantedClient(t *testing.T, c change) []byte {
	t.Helper()
	dir := os.Getenv("LIVETEMPLATE_CLIENT_DIR")
	if dir == "" {
		partner.Missing(t, "LIVETEMPLATE_CLIENT_DIR, the folder of a client that fits this core")
	}
	tmp := t.TempDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch name := e.Name(); {
		case name == "node_modules":
			err = os.Symlink(filepath.Join(dir, name), filepath.Join(tmp, name))
		case name == "dist" || name == "tests" || strings.HasPrefix(name, "."):
		case e.IsDir():
			err = os.CopyFS(filepath.Join(tmp, name), os.DirFS(filepath.Join(dir, name)))
		default:
			var b []byte
			if b, err = os.ReadFile(filepath.Join(dir, name)); err == nil {
				err = os.WriteFile(filepath.Join(tmp, name), b, 0o644)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	code, err := os.ReadFile(filepath.Join(tmp, c.file))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(code), c.from); n != 1 {
		t.Fatalf("%s has %q %d times, so this test plants no bug", c.file, c.from, n)
	}
	if err := os.WriteFile(filepath.Join(tmp, c.file), []byte(strings.Replace(string(code), c.from, c.to, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(tmp, "node_modules/.bin/esbuild"), "livetemplate-client.ts", "--bundle", "--format=iife", "--global-name=LiveTemplateClient", "--outfile=bundle.js")
	cmd.Dir = tmp
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("esbuild: %v\n%s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(tmp, "bundle.js"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestRenderFaultInTheBrowser: Render writes another text than the browser copy has. Only
// the check of Render fails: the page is what Render gave.
func TestRenderFaultInTheBrowser(t *testing.T) {
	saved, err := exampleapp.Saved()
	if err != nil {
		t.Fatal(err)
	}
	bundle := plantedClient(t, change{"state/render.ts", `if (typeof node === "string") return node;`, `if (typeof node === "string") return node === "second" ? "secnod" : node;`})
	info, log := inspect.Info{Catalogue: saved["example"].Catalogue}, &syncBuffer{}
	rec := inspect.NewRecorder(info, nil)
	rec.Log(log, false)
	const page = `<!DOCTYPE html><html><head><title>W</title></head><body>{{if eq .Word "first"}}<p>{{.Word}}</p>{{else}}<div><b>{{.Word}}</b></div>{{end}}<button name="next">Next</button><script src="/client.js"></script></body></html>`
	ctx, s := startTab(t, log.String)
	if err := chromedp.Run(ctx, chromedp.Navigate(serveApp(t, bundle, page, wordCtrl{}, &wordState{Word: "first"}, lt.WithInspect(rec))), chromedp.WaitVisible("button")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()&&liveTemplateClient.messageCount>0`)
	if err := chromedp.Run(ctx, chromedp.Click("button")); err != nil {
		t.Fatal(err)
	}
	r := recordsOf(t, rec, 2)[1]
	if v := verdict(r); v != inspect.VerdictWrong {
		t.Fatalf("the verdict is %q, want wrong", v)
	}
	onlyFails(t, r, "render")
	if c := r.Stages["patch"].Check.Value; c == nil || !c.OK {
		t.Errorf("the check of patch is %+v, and the page is what Render gave", c)
	}
	live := startLive(t)
	id := live.restart(info, nil).Add(r)
	contains(t, openPage(t, ctx, s, fmt.Sprintf("%s#u%d-render", live.base, id), "#sheet h2", 1280, 800), "The fault starts at Render.")
}

// TestMergeFaultInTheBrowser: a slot of the browser copy is wrong. The check of Merge
// finds it, and no check before it.
func TestMergeFaultInTheBrowser(t *testing.T) {
	saved, err := exampleapp.Saved()
	if err != nil {
		t.Fatal(err)
	}
	info, log := inspect.Info{Catalogue: saved["example"].Catalogue}, &syncBuffer{}
	rec := inspect.NewRecorder(info, nil)
	rec.Log(log, false)
	const page = `<!DOCTYPE html><html><head><title>W</title></head><body><p>{{.Word}}</p><i>{{len .Word}}</i><button name="next">Next</button><script src="/client.js"></script></body></html>`
	ctx, s := startTab(t, log.String)
	if err := chromedp.Run(ctx, chromedp.Navigate(serveApp(t, clientBundle(t), page, wordCtrl{}, &wordState{Word: "worded"}, lt.WithInspect(rec))), chromedp.WaitVisible("button")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()&&liveTemplateClient.messageCount>0`)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`{const r=liveTemplateClient.treeRenderer;r.keep({...r.tree,1:"7"})}`, nil), chromedp.Click("button")); err != nil {
		t.Fatal(err)
	}
	r := recordsOf(t, rec, 2)[1]
	if f := r.Fault.Value; verdict(r) != inspect.VerdictWrong || f == nil || f.Stage != "merge" {
		t.Errorf("the update is %q with the fault %+v, want wrong at merge", verdict(r), f)
	}
	for id, ok := range map[string]bool{"diff": true, "encode": true, "merge": false} {
		if c := r.Stages[id].Check.Value; c == nil || c.OK != ok || !ok && c.At != "1" {
			t.Errorf("the check of %s is %+v", id, c)
		}
	}
	live := startLive(t)
	id := live.restart(info, nil).Add(r)
	contains(t, openPage(t, ctx, s, fmt.Sprintf("%s#u%d-merge", live.base, id), "#sheet h2", 1280, 800), "The fault starts at Merge.")
}

func sameJSON(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	var x, y any
	if err := errors.Join(json.Unmarshal(a, &x), json.Unmarshal(b, &y)); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(x, y)
}
