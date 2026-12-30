package inspect

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/inspect/exampleapp"
)

// startCommand builds cmd/inspect-example and runs it on a free port of all
// interfaces, because Chrome in Docker does not reach 127.0.0.1. It returns
// the port, the commit that go build put into the binary, and the stdout and
// stderr of the command. In a git worktree, that commit is the one of the
// main checkout.
func startCommand(t *testing.T, args ...string) (port, commit string, log *syncBuffer) {
	t.Helper()
	client := clientFile(t)
	bin := filepath.Join(t.TempDir(), "inspect-example")
	build := exec.Command("go", "build", "-o", bin, "./cmd/inspect-example")
	build.Dir, build.Env = "../..", append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	info, err := buildinfo.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			commit = s.Value
		}
	}
	if commit == "" {
		t.Fatal("the binary has no vcs.revision")
	}
	log = &syncBuffer{}
	args = append([]string{"--addr", ":0", "--host", "host.docker.internal", "--client-bundle", client}, args...)
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	addr := regexp.MustCompile(`inspect: http://\S*:(\d+)/`)
	for range 200 {
		if m := addr.FindStringSubmatch(log.String()); m != nil {
			return m[1], commit, log
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the command did not start:\n%s", log)
	return "", "", nil
}

// openPage opens url at a window size, waits for selector, and returns the
// rendered HTML, without its styles and scripts. The page must have no console error, and must not be wider
// than the window.
func openPage(t *testing.T, ctx context.Context, s *streams, url, selector string, w, h int64) string {
	t.Helper()
	var html string
	var wide int64
	if err := chromedp.Run(ctx, chromedp.EmulateViewport(w, h), chromedp.Navigate(url), chromedp.WaitVisible(selector, chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.scrollWidth`, &wide), chromedp.Evaluate(bareHTML, &html)); err != nil {
		t.Fatalf("%s at %dx%d: %v", url, w, h, err)
	}
	if wide > w {
		t.Errorf("%s is %d wide in a window of %d", url, wide, w)
	}
	checkConsole(t, s)
	if dir := os.Getenv("INSPECT_SCREENSHOTS"); dir != "" {
		var png []byte
		if err := chromedp.Run(ctx, chromedp.FullScreenshot(&png, 100)); err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("%s-%d.png", strings.NewReplacer("/", "-", "#", "-").Replace(url[strings.Index(url, "/inspect/")+1:]), w)
		if err := os.WriteFile(filepath.Join(dir, name), png, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return html
}

func checkConsole(t *testing.T, s *streams) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, line := range s.console {
		if strings.HasPrefix(line, "error:") || strings.HasPrefix(line, "exception:") {
			t.Errorf("console: %s", line)
		}
	}
}

func contains(t *testing.T, html string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(html, w) {
			t.Errorf("the page does not have %q", w)
		}
	}
}

func startTab(t *testing.T, serverLog func() string) (context.Context, *streams) {
	t.Helper()
	return startTabFor(t, 3*time.Minute, serverLog)
}

func startTabFor(t *testing.T, limit time.Duration, serverLog func() string) (context.Context, *streams) {
	t.Helper()
	ctx, cancel := context.WithTimeout(startChrome(t), limit)
	t.Cleanup(cancel)
	s := &streams{}
	s.listen(ctx)
	s.dumpOnFailure(t, ctx, serverLog)
	if err := chromedp.Run(ctx, network.Enable(), runtime.Enable()); err != nil {
		t.Fatal(err)
	}
	return ctx, s
}

var sizes = [][2]int64{{1280, 800}, {390, 844}}

func TestSavedBug622(t *testing.T) {
	status := filepath.Join(t.TempDir(), "status")
	if err := os.WriteFile(status, []byte("behind: 0123abc\nsecond line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	port, commit, log := startCommand(t, "--client-commit", "c11e47", "--status-file", status)
	ctx, s := startTab(t, log.String)
	base := "http://host.docker.internal:" + port + "/inspect/"

	for _, size := range sizes {
		html := openPage(t, ctx, s, base+"saved/bug-622", "#why", size[0], size[1])
		contains(t, html, "The fault starts at Diff",
			"The page shows 1, 3. The correct sequence is 3, 1.",
			"The two lists have the same rows, in a different order", // the text of rule l4 on v0.39.6
			commit, "c11e47", "behind: 0123abc", linesSay())
		if strings.Contains(html, "second line") {
			t.Error("the page shows more than the first line of the status file")
		}
	}

	t.Run("each stage of each update opens", func(t *testing.T) {
		saved, err := exampleapp.Saved()
		if err != nil {
			t.Fatal(err)
		}
		for name, set := range saved {
			for _, r := range set.Records {
				for _, stage := range set.Catalogue.Stages {
					url := fmt.Sprintf("%ssaved/%s#u%d-%s", base, name, r.ID, stage.ID)
					if err := chromedp.Run(ctx, chromedp.Navigate(url), chromedp.WaitVisible(`#sheet h2`, chromedp.ByQuery),
						chromedp.Poll(`document.querySelector('#sheet h2').textContent.trim()===`+quote(stage.Name)+`&&document.querySelector('#updates [aria-current] .t').textContent.startsWith(`+quote(fmt.Sprint(r.ID))+`)`, nil)); err != nil {
						t.Fatalf("%s: %v", url, err)
					}
				}
			}
		}
		checkConsole(t, s)
	})

	t.Run("the example", func(t *testing.T) {
		html := openPage(t, ctx, s, base+"saved/example#u4-diff", "#sheet h2", 1280, 800)
		contains(t, html, "Correct.", "The rows that stay changed order", "new order 3, 1", "example</span>")
		html = openPage(t, ctx, s, base+"saved/example#u3-diff", "#sheet h2", 390, 844)
		contains(t, html, "127 bytes", "Correct.")
		if strings.Contains(html, "did not change") {
			t.Error("update 3 has bytes that did not change")
		}
	})

	// v0.39.6 sent all values of a row when one of them changed.
	t.Run("extra data", func(t *testing.T) {
		html := openPage(t, ctx, s, base+"saved/bug-622#u3-diff", "#why", 390, 844)
		contains(t, html, "24 of 128 bytes did not change", "Correct.", "The extra data starts at Diff", "the ID and text of row 2")
	})

	t.Run("the app of the command", func(t *testing.T) {
		mark := s.mark()
		if err := chromedp.Run(ctx, chromedp.Navigate("http://host.docker.internal:"+port+"/"), chromedp.WaitVisible("ul", chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
		s.waitToBrowser(t, mark)
		if err := chromedp.Run(ctx, chromedp.SendKeys(`input[name=text]`, "Ship it", chromedp.ByQuery), chromedp.Click(`form button`, chromedp.ByQuery),
			chromedp.WaitVisible(`li[data-key="3"]`, chromedp.ByQuery)); err != nil {
			t.Fatal(err)
		}
	})

	if os.Getenv("INSPECT_FORCE_FAIL") != "" {
		t.Error("INSPECT_FORCE_FAIL is set")
	}
}

func TestClientBundle(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "client.js")
	if err := os.WriteFile(bundle, []byte("// my client"), 0o644); err != nil {
		t.Fatal(err)
	}
	port, _, _ := startCommand(t, "--client-bundle", bundle)
	resp, err := http.Get("http://127.0.0.1:" + port + "/client.js")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if b, err := io.ReadAll(resp.Body); err != nil || string(b) != "// my client" {
		t.Errorf("/client.js gives %q, %v", b, err)
	}
}

// liveServer serves a Recorder that restart can replace, as a restart of the
// app does.
type liveServer struct {
	base string
	mu   sync.Mutex
	rec  *inspect.Recorder
	hits []string // the requests to /app/, which the page of the tool must never make
}

// notLoaded asserts that nothing in the HTML of an app made a request.
func (l *liveServer) notLoaded(t *testing.T) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hits) > 0 {
		t.Errorf("the HTML of the app loaded %q", l.hits)
	}
}

func (l *liveServer) restart(info inspect.Info, status func() string) *inspect.Recorder {
	l.mu.Lock()
	defer l.mu.Unlock()
	info.Hosts = []string{"host.docker.internal"}
	l.rec = inspect.NewRecorder(info, status)
	return l.rec
}

func (l *liveServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	rec := l.rec
	l.mu.Unlock()
	rec.ServeHTTP(w, r)
}

func startLive(t *testing.T) *liveServer {
	t.Helper()
	l := &liveServer{}
	mux := http.NewServeMux()
	mux.Handle("/inspect/", http.StripPrefix("/inspect", l))
	mux.HandleFunc("/app/", func(_ http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.hits = append(l.hits, r.URL.Path)
	})
	l.base = serve(t, mux) + "inspect/"
	return l
}

func eval[T any](t *testing.T, ctx context.Context, js string) T {
	t.Helper()
	var v T
	if err := chromedp.Run(ctx, chromedp.Evaluate(js, &v)); err != nil {
		t.Fatalf("%s: %v", js, err)
	}
	return v
}

func waitFor(t *testing.T, ctx context.Context, what, js string) {
	t.Helper()
	var ok bool
	var err error
	for range 150 { // chromedp.Poll fails when the page reloads
		if err = chromedp.Run(ctx, chromedp.Evaluate(js, &ok)); err == nil && ok {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s did not come in 15 s: %v", what, err)
}

// openStages opens each stage of the update id with the arrow key.
func openStages(t *testing.T, ctx context.Context, s *streams, base string, id uint64, stages []inspect.StageInfo) {
	t.Helper()
	if err := chromedp.Run(ctx, chromedp.Navigate("about:blank"), chromedp.Navigate(fmt.Sprintf("%s#u%d-none", base, id)), chromedp.WaitVisible(`#s-click`, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	for _, stage := range stages {
		if err := chromedp.Run(ctx, chromedp.KeyEvent(kb.ArrowRight)); err != nil {
			t.Fatal(err)
		}
		waitFor(t, ctx, "stage "+stage.ID, `(document.querySelector('#sheet h2')||{textContent:''}).textContent.trim()===`+quote(stage.Name))
	}
	checkConsole(t, s)
}

const numbers = `[...document.querySelectorAll('#updates button')].map(b=>b.dataset.f.slice(2)).join(' ')`

// TestLivePage opens the page of an app before its first update, and then
// records updates that have only the four parts of M0b.
func TestLivePage(t *testing.T) {
	saved, err := exampleapp.Saved()
	if err != nil {
		t.Fatal(err)
	}
	example := saved["example"]
	stages := example.Catalogue.Stages
	info := inspect.Info{Catalogue: example.Catalogue, CoreCommit: "0ld"}
	status := &syncBuffer{}
	live := startLive(t)
	rec := live.restart(info, status.String)
	ctx, s := startTab(t, func() string { return "the server runs in the test" })
	contains(t, openPage(t, ctx, s, live.base, ".empty", 1280, 800), "No update yet.")

	// Update 1 and a push have no click: the first page, Add and Clear done.
	var id uint64
	for _, i := range []int{0, 1, 3} {
		id = rec.Add(onlyM0b(example.Records[i]))
		waitFor(t, ctx, "a new update", fmt.Sprintf(`!!document.querySelector('#updates [data-f="u-%d"]')`, id))
		for _, size := range sizes {
			html := openPage(t, ctx, s, fmt.Sprintf("%s#u%d-encode", live.base, id), "#sheet h2", size[0], size[1])
			contains(t, html, "Not known.", "The tool cannot compare the pages yet.", "core</span>", "not recorded")
			if strings.Contains(html, `class="src example"`) {
				t.Error("the page of an app shows example data")
			}
		}
		openStages(t, ctx, s, live.base, id, stages)
	}

	t.Run("a new update does not move the reader", func(t *testing.T) {
		if err := chromedp.Run(ctx, chromedp.EmulateViewport(1280, 600), chromedp.Click(`#s-encode`, chromedp.ByQuery),
			chromedp.Evaluate(`scrollTo(0,document.body.scrollHeight)`, nil)); err != nil {
			t.Fatal(err)
		}
		before := eval[float64](t, ctx, `scrollY`)
		next := rec.Add(onlyM0b(example.Records[4]))
		waitFor(t, ctx, "the new update", fmt.Sprintf(`!!document.querySelector('#updates [data-f="u-%d"]')`, next))
		if after := eval[float64](t, ctx, `scrollY`); before == 0 || after != before {
			t.Errorf("the page scrolled from %v to %v", before, after)
		}
		if h := eval[string](t, ctx, `location.hash`); h != fmt.Sprintf("#u%d-encode", id) {
			t.Errorf("the page went to %s", h)
		}
	})

	t.Run("more updates than the page shows", func(t *testing.T) {
		var ids []string
		for range 15 {
			ids = append(ids, fmt.Sprint(rec.Add(onlyM0b(example.Records[1]))))
		}
		newest := strings.Join(ids[5:], " ")
		// The open update stays, beside the 10 newest.
		waitFor(t, ctx, "the newest updates", numbers+`===`+quote(fmt.Sprint(id)+" "+newest))
		openPage(t, ctx, s, live.base, "#updates button", 1280, 800)
		if err := chromedp.Run(ctx, chromedp.Navigate("about:blank"), chromedp.Navigate(live.base), chromedp.WaitVisible("#updates", chromedp.ByQuery), chromedp.Sleep(5*time.Second)); err != nil {
			t.Fatal(err)
		}
		if got := eval[string](t, ctx, numbers); got != newest {
			t.Errorf("after two looks, the page shows %s, want %s", got, newest)
		}
		// A link to an older update still works, and one that is gone says so.
		for _, c := range []struct{ hash, want string }{{ids[0], ids[0]}, {"99999", ids[14]}} {
			if err := chromedp.Run(ctx, chromedp.Navigate("about:blank"), chromedp.Navigate(live.base+"#u"+c.hash), chromedp.WaitVisible("#updates", chromedp.ByQuery)); err != nil {
				t.Fatal(err)
			}
			if got := eval[string](t, ctx, `document.querySelector('#updates [aria-current]').dataset.f+' '+location.hash`); got != "u-"+c.want+" #u"+c.want+map[bool]string{true: "", false: "-none"}[c.hash == c.want] {
				t.Errorf("#u%s opens %s", c.hash, got)
			}
			if said := eval[bool](t, ctx, `document.querySelector('#head').textContent.includes('does not keep update 99999')`); said != (c.hash != c.want) {
				t.Errorf("#u%s: the page says that the update is gone: %v", c.hash, said)
			}
		}
	})

	t.Run("status and restart", func(t *testing.T) {
		if _, err := status.Write([]byte("behind: 0123abc")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, ctx, "the status", `document.querySelector('#about').textContent.includes('behind: 0123abc')`)
		info.CoreCommit = "n3w"
		rec = live.restart(info, nil)
		id := rec.Add(onlyM0b(example.Records[1]))
		waitFor(t, ctx, "the page of the new process", `document.querySelector('#about').textContent.includes('n3w')&&`+numbers+`===`+quote(fmt.Sprint(id)))
	})

	t.Run("the parts of M0b and M2", func(t *testing.T) {
		rec := live.restart(info, nil)
		for _, r := range example.Records {
			id := rec.Add(upToM2(r))
			openStages(t, ctx, s, live.base, id, stages)
			html := openPage(t, ctx, s, fmt.Sprintf("%s#u%d-diff", live.base, id), "#sheet h2", 1280, 800)
			for _, no := range []string{"null of", "does not know yet which stage is wrong", "cannot draw"} {
				if strings.Contains(html, no) {
					t.Errorf("update %s: the page says %q", r.Title, no)
				}
			}
			contains(t, html, "{{.Title}}", "{{range .Todos}}")
		}
	})

	t.Run("a wrong tree", func(t *testing.T) {
		rec := live.restart(info, nil)
		for at, want := range map[string]string{"2[].2": "The first difference is at {{.Text}}.", "Page": "The first difference is before the first slot."} {
			r := example.Records[1]
			r.Stages = maps.Clone(r.Stages)
			build := r.Stages["build"]
			build.Check = inspect.Part[inspect.Check]{Source: inspect.SourceCore, Value: &inspect.Check{At: at, Got: json.RawMessage(`"</li>"`), Want: json.RawMessage(`" </li>"`)}}
			r.Stages["build"] = build
			r.Fault = inspect.Part[inspect.Cause]{Source: inspect.SourceCore, Value: &inspect.Cause{Stage: "build", Because: "The trees differ."}}
			id := rec.Add(r)
			if err := chromedp.Run(ctx, chromedp.Navigate("about:blank")); err != nil {
				t.Fatal(err)
			}
			html := openPage(t, ctx, s, fmt.Sprintf("%s#u%d-build", live.base, id), "#sheet h2", 390, 844)
			contains(t, html, "Check failed", `has "&lt;/li&gt;"`, `has " &lt;/li&gt;"`, want)
			if strings.Contains(html, "Show the rule that explains the fault") {
				t.Error("a fault without a rule has a button for its rule")
			}
		}
	})

	// The check of Diff says in words what is different, and only rows have ribbons.
	t.Run("a failed check", func(t *testing.T) {
		rec := live.restart(info, nil)
		for _, c := range []struct{ kind, got, want, says string }{
			{"html", `["<i>","</i>"]`, `["<b>","</b>"]`, "has the HTML &lt;i&gt;…&lt;/i&gt;."},
			{"form", `"nothing"`, `"a text"`, "has nothing."},
			{"form", `["remove row 1"]`, `["remove row 1","update row 2"]`, "has the changes remove row 1, update row 2."},
			{"op", `"there is no row"`, `null`, "The browser cannot use the message: there is no row."},
			{"value", `"a"`, `"b"`, `has "b".`},
		} {
			r := example.Records[1]
			r.Stages = maps.Clone(r.Stages)
			diff := r.Stages["diff"]
			diff.Check = inspect.Part[inspect.Check]{Source: inspect.SourceCore, Value: &inspect.Check{At: "2", Kind: c.kind, Got: json.RawMessage(c.got), Want: json.RawMessage(c.want)}}
			r.Stages["diff"] = diff
			r.Fault = inspect.Part[inspect.Cause]{Source: inspect.SourceCore, Value: &inspect.Cause{Stage: "diff", Because: "A test."}}
			id := rec.Add(r)
			if err := chromedp.Run(ctx, chromedp.Navigate("about:blank")); err != nil {
				t.Fatal(err)
			}
			html := openPage(t, ctx, s, fmt.Sprintf("%s#u%d-diff", live.base, id), "#sheet h2", 1280, 800)
			contains(t, html, "Check failed", c.says)
			if strings.Contains(html, "has null") || strings.Contains(html, "has the rows") {
				t.Errorf("a difference of the kind %s shows as null or as rows", c.kind)
			}
		}
	})

	// An update after a wrong one does not blame the browser.
	t.Run("an earlier fault", func(t *testing.T) {
		rec := live.restart(info, nil)
		first := rec.Add(example.Records[1])
		r := example.Records[2]
		wrong, ok := inspect.VerdictWrong, inspect.Part[inspect.Check]{Source: inspect.SourceCore, Value: &inspect.Check{OK: true}}
		r.Stages = maps.Clone(r.Stages)
		for _, id := range []string{"diff", "encode"} {
			st := r.Stages[id]
			st.Check = ok
			r.Stages[id] = st
		}
		r.Verdict, r.Fault, r.Earlier = inspect.Part[string]{Source: inspect.SourceCore, Value: &wrong}, inspect.Part[inspect.Cause]{Source: inspect.SourceCore, None: true}, first
		id := rec.Add(r)
		html := openPage(t, ctx, s, fmt.Sprintf("%s#u%d", live.base, id), "#why h2", 1280, 800)
		contains(t, html, "The server sent a wrong update before this one.", fmt.Sprintf("Show update %d", first))
		if strings.Contains(html, "The fault is in the browser.") {
			t.Error("the page blames the browser")
		}
		if err := chromedp.Run(ctx, chromedp.Click(`[data-f="earlier"]`), chromedp.WaitVisible(fmt.Sprintf(`[data-f="u-%d"][aria-current="true"]`, first))); err != nil {
			t.Errorf("the button does not show the earlier update: %v", err)
		}
	})

	t.Run("another app", func(t *testing.T) {
		rec := live.restart(info, nil)
		str := func(v string) *json.RawMessage { r := json.RawMessage(v); return &r }
		core := func(v string) inspect.Stage {
			return inspect.Stage{Data: inspect.Part[json.RawMessage]{Source: inspect.SourceCore, Value: str(v)}}
		}
		tree := `{"s":["<h1>","</h1><form name=\"search\"><input name=\"q\"></form>"],"0":{"s":1,"0":"x"},"1":{"s":1,"0":"<b>"},"S":[["a"],["<i>","</i>"]]}`
		failed := inspect.Part[inspect.Check]{Source: inspect.SourceCore, Value: &inspect.Check{Got: *str(`{"1":"2"}`), Want: *str(`"3"`)}}
		none := inspect.Part[inspect.Check]{Source: inspect.SourceCore, None: true}
		diff, encode, merge := core(`{"Old":null,"Changes":`+tree+`}`), core(`{"Bytes":5,"Message":"hello"}`), core(`{"Before":null,"After":`+tree+`}`)
		encode.Check, merge.Check = failed, none
		for _, r := range []inspect.Record{
			{Stages: map[string]inspect.Stage{"click": core(`{"Action":"search","Data":null}`), "build": core(`{"Tree":` + tree + `}`), "diff": diff, "encode": encode, "merge": merge}},
			{Verdict: inspect.Part[string]{Source: inspect.SourceCore, None: true}},
		} {
			id := rec.Add(r)
			openStages(t, ctx, s, live.base, id, stages)
			html := openPage(t, ctx, s, fmt.Sprintf("%s#u%d", live.base, id), "#updates", 390, 844)
			if strings.Contains(html, "cannot draw") || !strings.Contains(html, "Not known.") {
				t.Error("the page of another app has a value that it cannot draw, or a verdict")
			}
		}

		// A push of an app with a large state: the record has the size, and no reply.
		push := rec.Add(inspect.Record{Stages: map[string]inspect.Stage{"action": core(`{"Before":"a value of 70000 bytes","After":"a value of 70001 bytes"}`)}})
		openStages(t, ctx, s, live.base, push, stages)
		html := openPage(t, ctx, s, fmt.Sprintf("%s#u%d-action", live.base, push), "#sheet h2", 390, 844)
		contains(t, html, "a value of 70000 bytes", "a value of 70001 bytes", "No action of the browser started this update.")

		// The page of an app with cards, a table of 30 rows, and one wrong text
		// and place. Its style, its image and its links load nothing.
		page := func(total, first string) string {
			var b strings.Builder
			b.WriteString(`<link rel="stylesheet" href="/app/style.css"><style>.card{border:1px solid #999;background:url(/app/back.png)}@import "/app/more.css";</style><section><div class="card" id="sum">Total: <b>` + total + `</b></div><img src="/app/logo.png" alt=""></section><table><tbody>` + first)
			for i := range 29 {
				fmt.Fprintf(&b, `<tr data-key="o%d"><td>Order %d</td><td><button name="ship">Ship</button></td></tr>`, i, i)
			}
			b.WriteString(`<tr data-key="last"><td>Last</td></tr></tbody></table><iframe src="/app/frame"></iframe><meta http-equiv="refresh" content="0;url=/app/refresh">`)
			return b.String()
		}
		text := func(s string) inspect.Part[string] {
			return inspect.Part[string]{Source: inspect.SourceCore, Value: &s}
		}
		id := rec.Add(inspect.Record{Title: "ship", Before: text(page("70 EUR", "")), After: text(page("70 EUR", "")), Correct: text(page("60 EUR", `<tr data-key="new"><td>New</td></tr>`)), Verdict: text(inspect.VerdictWrong)})
		for _, size := range sizes {
			if err := chromedp.Run(ctx, chromedp.Navigate("about:blank")); err != nil {
				t.Fatal(err)
			}
			html := openPage(t, ctx, s, fmt.Sprintf("%s#u%d-none", live.base, id), "#pAfter .dl", size[0], size[1])
			contains(t, html, `section &gt; div#sum &gt; b</code> is "70 EUR". Correct: "60 EUR"`, `tr[data-key="new"]</code> is missing.`)
			marks := eval[string](t, ctx, `[...document.querySelector('#pAfter iframe').contentDocument.querySelectorAll('[data-ins]')].map(e=>e.localName+' '+e.textContent).join(',')`)
			if marks != "b 70 EUR" {
				t.Errorf("at %d the page after has the marks %q, want one on the total", size[0], marks)
			}
		}
		live.notLoaded(t)

		// An app that gives nothing has the stages of core.
		rec = live.restart(inspect.Info{}, nil)
		openStages(t, ctx, s, live.base, rec.Add(onlyM0b(example.Records[1])), stages)
		rec.Save("bare", inspect.Saved{Records: []inspect.Record{{ID: 1}}})
		contains(t, openPage(t, ctx, s, live.base+"saved/bare", ".empty", 1280, 800), "This set has no list of stages.")
	})
	checkConsole(t, s)
}

// TestPageOfARealApp records updates of an app that is not the example: 40
// slots, a list with lists in its rows, long texts, and many rows. Each stage
// opens at both widths.
func TestPageOfARealApp(t *testing.T) {
	type tag struct{ Name string }
	type row struct {
		ID   string
		Tags []tag
	}
	var src strings.Builder
	for i := range 40 {
		fmt.Fprintf(&src, `<p class="c%d">{{index .Texts %d}}</p>`, i, i)
	}
	src.WriteString(`<table><tbody>{{range .Rows}}<tr data-key="{{.ID}}"><td>{{.ID}}</td><td><ul>{{range .Tags}}<li data-key="{{.Name}}">{{.Name}}</li>{{end}}</ul></td></tr>{{end}}</tbody></table>`)
	texts := make([]string, 40)
	rows := make([]row, 30)
	for i := range rows {
		rows[i] = row{fmt.Sprintf("8c2f0a52-9b1e-4d35-a0c7-%012d", i), []tag{{"a"}, {"b"}, {"c"}}}
	}
	live := startLive(t)
	rec := live.restart(inspect.Info{}, nil)
	tmpl := lt.Must(lt.New("orders", lt.WithParseFS(fstest.MapFS{"page.tmpl": {Data: []byte(src.String())}}, "page.tmpl"), lt.WithInspect(rec)))
	page := tmpl.NewPage()
	for i := range 3 {
		if err := page.Update(io.Discard, map[string]any{"Texts": texts, "Rows": rows}); err != nil {
			t.Fatal(err)
		}
		texts[i], texts[39] = strings.Repeat("long ", 80), fmt.Sprint(i)
		rows[2].Tags = []tag{{"c"}, {"b"}}[:2-i%2]
	}
	ctx, s := startTab(t, func() string { return "the server runs in the test" })
	records := rec.Records()
	for _, size := range sizes {
		for _, stage := range []string{"build", "diff", "encode", "retain"} {
			if err := chromedp.Run(ctx, chromedp.Navigate("about:blank")); err != nil {
				t.Fatal(err)
			}
			html := openPage(t, ctx, s, fmt.Sprintf("%s#u%d-%s", live.base, records[1].ID, stage), "#sheet h2", size[0], size[1])
			if strings.Contains(html, "cannot draw") {
				t.Errorf("%s at %d has a value that the page cannot draw", stage, size[0])
			}
		}
	}
	// The list of slots has one choice for each. The inner list has its own column.
	openPage(t, ctx, s, fmt.Sprintf("%s#u%d-diff", live.base, records[1].ID), "#sheet h2", 1280, 800)
	if err := chromedp.Run(ctx, chromedp.Evaluate(`document.querySelectorAll('#rules details').forEach(d=>d.open=true)`, nil), chromedp.WaitVisible(`#rules select`, chromedp.ByQuery)); err != nil {
		t.Fatal(err)
	}
	if n := eval[int](t, ctx, `document.querySelector('#rules select').options.length`); n < 41 {
		t.Errorf("list c has %d slots, want 41 or more", n)
	}
	heads := eval[string](t, ctx, `[...document.querySelector('[data-group="l"]').closest('details').querySelectorAll('.th[data-c]')].map(e=>e.textContent).join(' | ')`)
	if !strings.Contains(heads, "{{range .Tags}}, row ") || !strings.Contains(heads, " | {{range .Rows}}") {
		t.Errorf("list l has the columns %q, want the outer and the inner list", heads)
	}
	openStages(t, ctx, s, live.base, records[2].ID, inspect.Stages())
}

// TestPageRunsNoAppScript puts HTML that a bad user can type into each page of
// a record. Nothing in it runs, loads or leaves its frame.
func TestPageRunsNoAppScript(t *testing.T) {
	saved, err := exampleapp.Saved()
	if err != nil {
		t.Fatal(err)
	}
	const evil = `<img src=x onerror="top.document.title='HACKED'"><script>top.document.title='HACKED'</script><svg onload="top.document.title='HACKED'"></svg>` +
		`<a id="go" href="/app/link" target="_top">go</a><a href="javascript:top.document.title='HACKED'">run</a><form action="/app/form"><button id="send">send</button></form><iframe srcdoc="<script>top.document.title='HACKED'</script>"></iframe>`
	r := saved["example"].Records[3]
	for _, p := range []*inspect.Part[string]{&r.Before, &r.After, &r.Correct} {
		v := *p.Value + evil
		p.Value = &v
	}
	live := startLive(t)
	id := live.restart(inspect.Info{Catalogue: saved["example"].Catalogue}, nil).Add(r)
	ctx, s := startTab(t, func() string { return "the server runs in the test" })
	for _, stage := range []string{"none", "patch", "render"} {
		if err := chromedp.Run(ctx, chromedp.Navigate("about:blank"), chromedp.Navigate(fmt.Sprintf("%s#u%d-%s", live.base, id, stage)), chromedp.WaitVisible("#pAfter iframe", chromedp.ByQuery), chromedp.Sleep(500*time.Millisecond),
			chromedp.Evaluate(`document.querySelectorAll('iframe').forEach(f=>f.contentDocument.querySelectorAll('#go,#send').forEach(e=>e.click()))`, nil), chromedp.Sleep(500*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if got := eval[string](t, ctx, `document.title+' '+document.querySelector('#pAfter iframe').contentDocument.querySelectorAll('li').length`); got != "Inspect: what one update did 2" {
			t.Errorf("after the HTML of the app, the page has the title and rows %q", got)
		}
	}
	live.notLoaded(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, line := range s.console {
		if strings.Contains(line, "HACKED") {
			t.Errorf("console: %s", line)
		}
	}
}

// TestStagesShowTheirOwnValue gives Send, Decode and Retain a value that
// differs from the value of the stage before them.
func TestStagesShowTheirOwnValue(t *testing.T) {
	saved, err := exampleapp.Saved()
	if err != nil {
		t.Fatal(err)
	}
	r := saved["example"].Records[3]
	set := func(stage, data string) {
		s, raw := r.Stages[stage], json.RawMessage(data)
		s.Data.Value = &raw
		r.Stages[stage] = s
	}
	set("down", `{"Transport":"websocket","Bytes":999,"Message":"{\"tree\":{}}"}`)
	set("decode", `{"Changes":{"1":"777"}}`)
	set("retain", `{"Tree":{"0":"Kept","1":"888","2":{"s":[""]}},"Forms":{}}`)
	live := startLive(t)
	id := live.restart(inspect.Info{Catalogue: saved["example"].Catalogue}, nil).Add(r)
	ctx, s := startTab(t, func() string { return "the server runs in the test" })
	for stage, want := range map[string]string{"encode": "125", "down": "999", "diff": "new order 3, 1", "decode": "777", "retain": "888"} {
		if err := chromedp.Run(ctx, chromedp.Navigate("about:blank")); err != nil {
			t.Fatal(err)
		}
		openPage(t, ctx, s, fmt.Sprintf("%s#u%d-%s", live.base, id, stage), "#sheet h2", 1280, 800)
		for _, place := range []string{"#s-" + stage + " .v", "#sheet .o"} {
			if place == "#s-retain .v" || place == "#s-encode .v" {
				continue // these boxes show the keys of the rows, and the sizes of the parts
			}
			if got := eval[string](t, ctx, `document.querySelector(`+quote(place)+`).textContent`); !strings.Contains(got, want) {
				t.Errorf("%s at %s says %q, want %q in it", stage, place, got, want)
			}
		}
	}
}

// upToM2 keeps the parts that the lines of M0b and M2 name.
func upToM2(r inspect.Record) inspect.Record {
	out := onlyM0b(r)
	for _, id := range []string{"build", "diff", "retain", "patch"} {
		s := r.Stages[id]
		s.Check = inspect.Part[inspect.Check]{}
		if id == "build" {
			s.Rules = nil
		}
		out.Stages[id] = s
	}
	out.Before, out.After, out.Correct, out.Verdict, out.Sizes, out.Number, out.Unchanged = r.Before, r.After, r.Correct, r.Verdict, r.Sizes, r.Number, r.Unchanged
	out.Slots = r.Slots
	return out
}

// onlyM0b keeps the four parts that core records from Phase D on.
func onlyM0b(r inspect.Record) inspect.Record {
	out := inspect.Record{Title: r.Title, Stages: map[string]inspect.Stage{}}
	for _, id := range []string{"click", "up", "encode", "down"} {
		p := r.Stages[id].Data
		p.Source = inspect.SourceCore
		out.Stages[id] = inspect.Stage{Data: p}
	}
	return out
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(bytes.TrimSpace(b))
}
