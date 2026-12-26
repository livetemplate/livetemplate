package inspect

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

var measure = flag.String("measure", "", "client bundles to compare in TestLargeList, with commas between them")

// largePage gives updateDOM of the client the trees that core sends for a list of n
// rows with a text beside it. run gives the time of one update in milliseconds, how much
// of it is Merge, and if the page is then right.
const largePage = `<!DOCTYPE html><html><head><title>L</title></head><body><script src="%s"></script><script>
const row = (i, text) => ({ 0: String(i), 1: text });
const statics = {
  plain: ['<li data-key="', '">', "</li>"],
  forms: ['<li data-key="', '"><form name="edit"><input name="id" type="hidden"><button name="open">', "</button></form></li>"],
};
const ops = {
  one: (n) => ({ 1: [["u", String(n >> 1), { 1: "new" }]] }),
  add: (n) => ({ 1: [["a", [row(n, "new")]]] }),
  remove: (n) => ({ 1: [["r", String(n >> 1)]] }),
  all: (n) => ({ 1: Array.from({ length: n }, (_, i) => ["u", String(i), { 1: "new " + i }]) }),
  beside: () => ({ 0: "new" }),
};
const parse = (html) => { const d = document.implementation.createHTMLDocument("").createElement("div"); d.innerHTML = html; return d; };
window.run = async (kind, op, n) => {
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
  let merge = 0;
  const timed = (of, name, sign) => {
    const run = of[name];
    of[name] = function (...args) {
      const t = performance.now();
      try { return run.apply(this, args); } finally { merge += sign * (performance.now() - t); }
    };
  };
  timed(client.treeRenderer, "applyUpdate", 1);
  timed(client.rangeDomApplier, "canApplyTargeted", -1); // it runs inside, and reads the page
  const t = performance.now();
  client.updateDOM(host, tree);
  const ms = performance.now() - t;
  const got = [host.querySelector("p").textContent, ...[...host.querySelectorAll("li")].map((li) => li.dataset.key + li.textContent)];
  const want = { one: ["old", n], add: ["old", n + 1], remove: ["old", n - 1], all: ["old", n], beside: ["new", n] }[op];
  const changed = got.filter((t) => t.includes("new")).length;
  return { ms, merge, ok: got[0] === want[0] && got.length - 1 === want[1] && changed === { one: 1, add: 1, remove: 0, all: n, beside: 1 }[op] };
};
</script></body></html>`

func awaitPromise(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }

// TestLargeList: a change beside 10,000 rows with a form in each does not block the
// page for more than a second. In the shown document, Chrome needs 25 s to parse them.
//
// With -measure it prints the times of the bundles, whole and of Merge, one after the other in turns:
//
//	go test -run TestLargeList -v -args -measure old.js,new.js
func TestLargeList(t *testing.T) {
	type update struct {
		kind, op string
		n, times int
	}
	updates := []update{{"forms", "beside", 10_000, 3}}
	bundles := map[string][]byte{"the client": clientBundle(t)}
	names := []string{"the client"}
	if *measure != "" {
		updates = []update{{"plain", "one", 10_000, 15}, {"plain", "add", 10_000, 15}, {"plain", "remove", 10_000, 15}, {"plain", "all", 10_000, 5}}
		names = strings.Split(*measure, ",")
		for _, name := range names {
			code, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			bundles[name] = code
		}
	}
	ctx, _ := startTab(t, func() string { return "this test has no server for the client" })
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
		times, merges := map[string][]float64{}, map[string][]float64{}
		for range u.times {
			for i, name := range names {
				var got struct {
					MS, Merge float64
					OK        bool
				}
				if err := chromedp.Run(ctx, chromedp.Navigate(fmt.Sprintf("%s/page/%d", url, i)),
					chromedp.Evaluate(fmt.Sprintf(`run(%q,%q,%d)`, u.kind, u.op, u.n), &got, awaitPromise)); err != nil {
					t.Fatal(err)
				}
				if !got.OK {
					t.Errorf("%s: the page is wrong after %s", name, u.op)
				}
				times[name] = append(times[name], got.MS)
				merges[name] = append(merges[name], got.Merge)
			}
		}
		for _, name := range names {
			slices.Sort(times[name])
			slices.Sort(merges[name])
			median := times[name][u.times/2]
			t.Logf("%-8s %-8s %6d rows %8.1f ms, Merge %7.1f ms  %s", u.kind, u.op, u.n, median, merges[name][u.times/2], name)
			if *measure == "" && median > 1000 {
				t.Errorf("a change beside %d rows takes %.0f ms", u.n, median)
			}
		}
	}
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
