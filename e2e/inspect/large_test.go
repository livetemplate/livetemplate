package inspect

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/heapprofiler"
	"github.com/chromedp/cdproto/memory"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
	"github.com/livetemplate/livetemplate/inspect"
)

var measure = flag.String("measure", "", "client bundles to compare in TestLargeList, with commas between them")

// largePage gives updateDOM of the client the trees that core sends for a list of n
// rows with a text beside it. run gives the time of one update in milliseconds, and if the
// page is then right. Before the update, a row can have the focus, or a script can move one.
const largePage = `<!DOCTYPE html><html><head><title>L</title></head><body><script src="%s"></script><script>
const row = (i, text) => ({ 0: String(i), 1: text });
const statics = {
  plain: ['<li data-key="', '">', "</li>"],
  forms: ['<li data-key="', '"><form name="edit"><input name="id" type="hidden"><button name="open">', "</button></form></li>"],
  fields: ['<li data-key="', '"><input name="q"><b>', "</b></li>"],
};
const before = {
  "": () => {},
  focus: (rows) => rows[rows.length >> 1].querySelector("input").focus(),
  drag: (rows) => rows[1].after(rows[rows.length - 1]),
};
const ops = {
  one: (n) => ({ 1: [["u", String(n >> 1), { 1: "new" }]] }),
  add: (n) => ({ 1: [["a", [row(n, "new")]]] }),
  remove: (n) => ({ 1: [["r", String(n >> 1)]] }),
  sort: (n) => ({ 1: [["o", Array.from({ length: n }, (_, i) => String((i * 7919) %% n))]] }),
  all: (n) => ({ 1: Array.from({ length: n }, (_, i) => ["u", String(i), { 1: "new " + i }]) }),
  beside: () => ({ 0: "new" }),
};
const parse = (html) => { const d = document.implementation.createHTMLDocument("").createElement("div"); d.innerHTML = html; return d; };
window.run = async (kind, first, op, n) => {
  document.querySelector("[data-lvt-id]")?.remove();
  const rows = Array.from({ length: n }, (_, i) => row(i, "row " + i));
  const s = statics[kind];
  const host = document.createElement("div");
  host.setAttribute("data-lvt-id", "x");
  host.innerHTML = "<p>old</p><ul>" + rows.map((r) => s[0] + r[0] + s[1] + r[1] + s[2]).join("") + "</ul>";
  document.body.append(host);
  const client = new LiveTemplateClient.LiveTemplateClient({ logLevel: "silent" });
  client.wrapperElement = host;
  (client.focusManager ?? client.user).attach(host); // focusManager is in older bundles
  client.updateDOM(host, { s: ["<p>", "</p><ul>", "</ul>"], 0: "old", 1: { s, d: rows, m: { idKey: "0" } } });
  for (const form of host.querySelectorAll("form")) form.elements.length; // as a script of an app does
  await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  const tree = ops[op](n);
  before[first](host.querySelectorAll("li"));
  const t = performance.now();
  client.updateDOM(host, tree);
  const ms = performance.now() - t;
  const got = [host.querySelector("p").textContent, ...[...host.querySelectorAll("li")].map((li) => li.dataset.key + li.textContent)];
  const want = { one: ["old", n], add: ["old", n + 1], remove: ["old", n - 1], sort: ["old", n], all: ["old", n], beside: ["new", n] }[op];
  const changed = got.filter((t) => t.includes("new")).length;
  const second = got[2].startsWith(op === "sort" ? String(7919 %% n) : "1");
  return { ms, ok: second && got[0] === want[0] && got.length - 1 === want[1] && changed === { one: 1, add: 1, remove: 0, sort: 0, all: n, beside: 1 }[op] };
};
</script></body></html>`

func awaitPromise(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }

// TestLargeList: a change beside 10,000 rows with a form in each, and a sort of 10,000
// rows, do not block the page for more than a second. The same is true for a sort in a
// scrolled page with the focus in a row, because the client does not read the layout after
// it. In the shown document, Chrome needs 25 s to parse them.
//
// With -measure it prints the times of the bundles, one after the other in turns:
//
//	go test -run TestLargeList -v -args -measure old.js,new.js
func TestLargeList(t *testing.T) {
	type update struct {
		kind, before, op string
		n, times         int
	}
	updates := []update{{"forms", "", "beside", 10_000, 3}, {"plain", "", "sort", 10_000, 3}, {"fields", "focus", "sort", 10_000, 3}}
	bundles := map[string][]byte{"the client": clientBundle(t)}
	names := []string{"the client"}
	limit := 5 * time.Minute
	if *measure != "" {
		updates, limit = nil, 20*time.Minute
		for _, n := range []int{1000, 10_000} {
			for _, op := range []string{"one", "add", "remove", "sort", "all", "beside"} {
				updates = append(updates, update{"plain", "", op, n, 10})
			}
			for _, op := range []string{"one", "sort", "beside"} {
				updates = append(updates, update{"fields", "focus", op, n, 10}, update{"plain", "drag", op, n, 10})
			}
		}
		names = strings.Split(*measure, ",")
		for _, name := range names {
			code, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			bundles[name] = code
		}
	}
	ctx, _ := startTabFor(t, limit, func() string { return "this test has no server for the client" })
	mux := http.NewServeMux()
	for i, name := range names {
		script := fmt.Sprintf("/%d.js", i)
		mux.HandleFunc(script, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write(bundles[name])
		})
		mux.HandleFunc(fmt.Sprintf("/page/%d", i), func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, largePage, script)
		})
	}
	url := serve(t, mux)
	for _, u := range updates {
		times := map[string][]float64{}
		for range u.times {
			for i, name := range names {
				var got struct {
					MS float64
					OK bool
				}
				// Without it, Chrome keeps the rows of the pages before until its memory is full.
				if err := chromedp.Run(ctx, heapprofiler.CollectGarbage(), chromedp.Navigate(fmt.Sprintf("%s/page/%d", url, i)),
					chromedp.Evaluate(fmt.Sprintf(`run(%q,%q,%q,%d)`, u.kind, u.before, u.op, u.n), &got, awaitPromise)); err != nil {
					t.Fatal(err)
				}
				if !got.OK {
					t.Errorf("%s: the page is wrong after %s %s", name, u.before, u.op)
				}
				times[name] = append(times[name], got.MS)
			}
		}
		for _, name := range names {
			slices.Sort(times[name])
			median := times[name][u.times/2]
			t.Logf("%-8s %-6s %-8s %6d rows %8.1f ms  %s", u.kind, u.before, u.op, u.n, median, name)
			if *measure == "" && median > 1000 {
				t.Errorf("%s with %d rows takes %.0f ms", u.op, u.n, median)
			}
		}
	}
}

// TestNodesOfALargePage: after an update, Chrome has as many nodes as for a new page with the same
// HTML. A second copy of the page counts, and an attribute too if something made an object for it.
func TestNodesOfALargePage(t *testing.T) {
	bundle := clientBundle(t)
	ctx, _ := startTab(t, func() string { return "this test has no server for the client" })
	mux := http.NewServeMux()
	mux.HandleFunc("/client.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(bundle)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, largePage, "/client.js")
	})
	url := serve(t, mux)
	nodes := func(script string, result any) (n int64) {
		t.Helper()
		if err := chromedp.Run(ctx, chromedp.Navigate(url), chromedp.Evaluate(script, result, awaitPromise),
			heapprofiler.CollectGarbage(), heapprofiler.CollectGarbage(),
			chromedp.ActionFunc(func(ctx context.Context) (err error) {
				_, n, _, err = memory.GetDOMCounters().Do(ctx)
				return err
			})); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, kind := range []string{"plain", "forms", "fields"} {
		var html string
		got := nodes(fmt.Sprintf(`run(%q,"","sort",1000).then(() => document.querySelector("[data-lvt-id]").outerHTML)`, kind), &html)
		want := nodes(fmt.Sprintf(`document.body.insertAdjacentHTML("beforeend", %q); new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(() => r(""))))`, html), &html)
		if t.Logf("%s: %d nodes, and %d in a new page", kind, got, want); got > want+100 {
			t.Errorf("%s: Chrome keeps %d nodes that a new page does not have", kind, got-want)
		}
	}
}

// TestScrollAfterMovedRows: after a sort, the page and a box with a scrollbar stay at their
// position. Without a sort, the browser keeps the row at the top where the user sees it.
func TestScrollAfterMovedRows(t *testing.T) {
	const page = `<!DOCTYPE html><html><head><title>S</title><style>li, p { height: 20px; margin: 0 } .box { height: 200px; overflow: auto }</style></head><body><script src="/client.js"></script><script>
const row = (k) => ({ 0: k, 1: k }), keys = Array.from({ length: 200 }, (_, i) => "k" + i);
const shown = () => new Promise((r) => requestAnimationFrame(() => setTimeout(r, 60)));
const mixed = { 1: [["o", keys.map((_, i) => "k" + (i * 79) % 200)]] }, back = { 1: [["o", keys]] }, above = { 1: [["p", [row("new")]]] };
const cases = [
  ["a sort", [mixed], 405, "k22", "k180"],
  ["two sorts at once", [mixed, back], 405, "k18", "k20"],
  ["a new row above", [above], 425, null, "k20"], // Chrome does not do it for this page as a whole
  ["a sort, and a new row above at once", [mixed, above], 425, "k22", "k180"],
];
window.run = async () => {
  const wrong = [];
  for (const inBox of [false, true]) for (const [name, updates, at, first, firstInBox] of cases) {
    if (!inBox && !first) continue;
    const host = document.createElement("div");
    document.body.append(host);
    const client = new LiveTemplateClient.LiveTemplateClient({ logLevel: "silent" });
    client.wrapperElement = host;
    const s = inBox ? ["<p>", '</p><div class="box"><ul style="margin: 0">', "</ul></div>"] : ["<p>", '</p><ul style="margin: 0">', "</ul>"];
    client.updateDOM(host, { s, 0: "a", 1: { s: ['<li data-key="', '">', "</li>"], d: keys.map(row), m: { idKey: "0" } } });
    const box = inBox ? host.querySelector(".box") : document.scrollingElement;
    await shown();
    box.scrollTop = 405;
    await shown();
    for (const update of updates) client.updateDOM(host, update);
    await shown();
    const top = inBox ? box.getBoundingClientRect().top : 0;
    const key = [...host.querySelectorAll("li")].find((li) => li.getBoundingClientRect().bottom > top).dataset.key;
    const got = [box.scrollTop, key].join(), want = [at, inBox ? firstInBox : first].join();
    if (got !== want) wrong.push(name + (inBox ? " in a box" : "") + ": got " + got + ", want " + want);
    if (document.getAnimations().length) wrong.push(name + ": an animation stays");
    host.remove();
  }
  return wrong.join("\n");
};
</script></body></html>`
	runScrollPage(t, page)
}

// TestScrollWhenScriptsReadTheLayout: a script of the page can read the layout in the middle of
// a sort. The box then stays at its position too, also a form and one with column-reverse.
func TestScrollWhenScriptsReadTheLayout(t *testing.T) {
	const page = `<!DOCTYPE html><html><head><title>S</title><style>li { height: 20px; margin: 0; flex: none } ul { margin: 0; padding: 0 } .box { height: 200px; overflow: auto } .up { display: flex; flex-direction: column-reverse }</style></head><body><script src="/client.js"></script><script>
let reads = 0;
const read = () => { reads++; document.body.offsetHeight; };
customElements.define("x-attribute", class extends HTMLElement { static observedAttributes = ["v"]; attributeChangedCallback() { if (this.isConnected) read(); } });
customElements.define("x-connected", class extends HTMLElement { connectedCallback() { read(); } });
const row = (k, inside = "") => ({ 0: k, 1: k, 2: inside }), keys = Array.from({ length: 200 }, (_, i) => "k" + i);
const shown = () => new Promise((r) => requestAnimationFrame(() => setTimeout(r, 60)));
// The row that the user sees stays, and the rows above it move below it. If the client moves the row itself, Chrome does not follow it.
const sorted = [...keys.slice(19), ...keys.slice(0, 19)], toTheTop = ["k150", ...keys.filter((k) => k !== "k150")];
const BOX = ['<div class="box"><ul>', "</ul></div>"], attribute = { 2: { 0: "b" } };
// The name, the box, the start, the order, more of the update, the place after it, and whether a script reads the layout.
// For connectedCallback, a new row at the end has the element. For blur, the field with the focus goes.
const cases = [
  ["attributeChangedCallback", BOX, 405, sorted, attribute, 405, true],
  ["connectedCallback", BOX, 405, sorted, {}, 405, true],
  ["blur", BOX, 405, sorted, {}, 405, true],
  ["one row to the top, and attributeChangedCallback", BOX, 405, toTheTop, attribute, 425, true],
  ["one row to the top, and connectedCallback", BOX, 405, toTheTop, {}, 425, true],
  ["a form with a field animate", ['<form class="box"><input name="animate"><ul>', "</ul></form>"], 405, sorted, {}, 405, false],
  ["a box with column-reverse", ['<ul class="box up">', "</ul>"], -405, sorted, {}, -405, false],
  ["one row to the start of a box with column-reverse", ['<ul class="box up">', "</ul>"], -405, toTheTop, {}, -425, false],
  ["a list in a box with column-reverse", ['<div class="box up"><ul style="flex: none">', "</ul></div>"], -405, sorted, {}, -405, false],
  ["a list with column-reverse in a box", ['<div class="box"><ul class="up">', "</ul></div>"], 405, sorted, {}, 405, false],
];
window.run = async () => {
  const wrong = [];
  for (const [name, [open, close], at, order, more, want, reading] of cases) {
    const host = document.createElement("div");
    document.body.append(host);
    const client = new LiveTemplateClient.LiveTemplateClient({ logLevel: "silent" });
    client.wrapperElement = host;
    client.updateDOM(host, { s: ["<p>", "</p>" + open, close, ""], 0: "a", 1: { s: ['<li data-key="', '"><input value="', '">', "</li>"], d: keys.map((k) => row(k)), m: { idKey: "0" } }, 2: { s: ['<x-attribute v="', '"></x-attribute>'], 0: "a" } });
    const box = host.querySelector(".box");
    await shown();
    box.scrollTop = at;
    await shown();
    const operations = [["o", order]];
    if (name.endsWith("connectedCallback")) operations.push(["a", [row("new", { s: ["<x-connected></x-connected>"] })]]);
    if (name === "blur") {
      const field = host.querySelector('[data-key="k22"] input');
      field.focus({ preventScroll: true });
      field.addEventListener("blur", read);
      operations.unshift(["r", "k22"]);
      operations[1][1] = order.filter((k) => k !== "k22");
    }
    reads = 0;
    client.updateDOM(host, { 1: operations, ...more });
    if (reading !== reads > 0) wrong.push(name + ": the layout was read " + reads + " times");
    await shown();
    if (box.scrollTop !== want) wrong.push(name + ": got " + box.scrollTop + ", want " + want);
    if (document.getAnimations().length) wrong.push(name + ": an animation stays");
    host.remove();
  }
  return wrong.join("\n");
};
</script></body></html>`
	runScrollPage(t, page)
}

// runScrollPage opens a page that has the client, and shows what its function run finds wrong.
func runScrollPage(t *testing.T, page string) {
	t.Helper()
	bundle := clientBundle(t)
	ctx, _ := startTab(t, func() string { return "this test has no server for the client" })
	mux := http.NewServeMux()
	mux.HandleFunc("/client.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(bundle)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(page))
	})
	var wrong string
	if err := chromedp.Run(ctx, chromedp.Navigate(serve(t, mux)), chromedp.Evaluate(`run()`, &wrong, awaitPromise)); err != nil {
		t.Fatal(err)
	}
	if wrong != "" {
		t.Error("\n" + wrong)
	}
}

type rowsState struct {
	Rows []int
	Word string
}

type rowsCtrl struct{}

func (rowsCtrl) Next(s rowsState, _ *lt.Context) (rowsState, error) {
	s.Word = "second"
	return s, nil
}

// TestLargeRecord: with 10,000 rows, the answer of the browser stays under the limit
// of one answer, so the record has the HTML from Render and the checks of the browser.
func TestLargeRecord(t *testing.T) {
	const page = `<!DOCTYPE html><html><head><title>R</title></head><body><p>{{.Word}}</p><ul>{{range .Rows}}<li data-key="{{.}}">row {{.}}</li>{{end}}</ul><button name="next">Next</button><script src="/client.js"></script></body></html>`
	rows := make([]int, 10_000)
	for i := range rows {
		rows[i] = i
	}
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	ctx, _ := startTab(t, func() string { return "the server has no log" })
	if err := chromedp.Run(ctx, chromedp.Navigate(serveApp(t, clientBundle(t), page, rowsCtrl{}, &rowsState{Rows: rows, Word: "first"}, lt.WithInspect(rec))), chromedp.WaitVisible("button")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()&&liveTemplateClient.messageCount>0`)
	if err := chromedp.Run(ctx, chromedp.Click("button")); err != nil {
		t.Fatal(err)
	}
	r := recordsOf(t, rec, 2)[1]
	size := 0
	for id, stage := range r.Stages {
		if d := stage.Data.Value; d != nil && (id == "merge" || id == "render") {
			size += len(*d)
		}
	}
	if size == 0 || size > inspect.MaxAnswer {
		t.Errorf("merge and render have %d bytes, and one answer has at most %d", size, inspect.MaxAnswer)
	}
	for _, id := range []string{"merge", "render", "patch"} {
		if c := r.Stages[id].Check.Value; c == nil || !c.OK {
			t.Errorf("the check of %s is %+v", id, c)
		}
	}
	t.Logf("10,000 rows: verdict %s, %d bytes in merge and render", verdict(r), size)
}

// TestNewElementsInChrome: the client parses new HTML in a document that is not shown.
// A <noscript> still has only text, and a custom element starts one time, in the page.
func TestNewElementsInChrome(t *testing.T) {
	const page = `<!DOCTYPE html><html><head><title>E</title>
<script>window.log=[];customElements.define("my-box",class extends HTMLElement{constructor(){super();log.push("made")}connectedCallback(){log.push("in the page "+(this.ownerDocument===document))}})</script></head><body>
<p>{{.Word}}</p>{{if eq .Word "second"}}<my-box>{{.Word}}</my-box>{{if .More}}<noscript><b>no scripts</b></noscript>{{end}}{{end}}<button name="next">Next</button>
<script src="/client.js"></script></body></html>`
	bundle := clientBundle(t)
	ctx, _ := startTab(t, func() string { return "the server runs in the test" })
	for _, more := range []bool{false, true} {
		if err := chromedp.Run(ctx, chromedp.Navigate(serveApp(t, bundle, page, elementCtrl{}, &elementState{Word: "first", More: more})), chromedp.WaitVisible("button")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
		if err := chromedp.Run(ctx, chromedp.Click("button")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, ctx, "the new element", `document.querySelector("my-box")?.textContent==="second"`)
		if got := eval[string](t, ctx, `log.join()`); got != "made,in the page true" {
			t.Errorf("the custom element did %q", got)
		}
		if got := eval[int](t, ctx, `document.querySelector("noscript")?.childNodes[0].nodeType??0`); more && got != 3 || !more && got != 0 {
			t.Errorf("the first node in <noscript> has the type %d, want a text", got)
		}
	}
}

type elementState struct {
	Word string
	More bool
}

type elementCtrl struct{}

func (elementCtrl) Next(s elementState, _ *lt.Context) (elementState, error) {
	s.Word = "second"
	return s, nil
}
