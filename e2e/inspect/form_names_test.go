package inspect

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type namesState struct {
	Names   []string `lvt:"persist"`
	Saved   int
	Version int
	Rows    []string
}

type namesCtrl struct{}

func (namesCtrl) Mount(s namesState, ctx *lt.Context) (namesState, error) {
	if names := ctx.GetString("names"); names != "" {
		s.Names = strings.Split(names, " ")
	}
	if s.Rows == nil {
		s.Rows = []string{"a", "b"}
	}
	return s, nil
}

func (namesCtrl) Save(s namesState, ctx *lt.Context) (namesState, error) {
	if ctx.GetString("task") == "t" {
		s.Saved++
	}
	return s, nil
}

func (namesCtrl) Next(s namesState, _ *lt.Context) (namesState, error) {
	s.Version++
	s.Rows = append(slices.Clone(s.Rows), "c")
	return s, nil
}

const namesPage = `<!DOCTYPE html><html><head><title>N</title></head><body>
<script>
window.errors = [];
addEventListener("error", (e) => errors.push(e.message));
addEventListener("unhandledrejection", (e) => errors.push(String(e.reason)));
console.error = (...all) => errors.push(all.map(String).join(" "));
</script>
<p id="saved">{{.Saved}}</p><p id="version">{{.Version}}</p>
<form id="main" lvt-fx:highlight="flash" lvt-el:addClass:on:success="ok"><fieldset><input name="task" value="t"><button id="save" name="save" lvt-form:disable-with="Wait">Save</button></fieldset>
{{range .Names}}<input type="hidden" name="{{.}}" value="x">{{end}}</form>
<button id="next" name="next">Next</button>
{{range .Rows}}<form id="edit-{{.}}" class="row" data-key="{{.}}-{{$.Version}}"><input class="text" name="text" value="{{.}}">
{{range $.Names}}<input type="hidden" name="{{.}}" value="x">{{end}}</form>{{end}}
<script src="/client.js"></script></body></html>`

const namesSteps = `(async () => {
  const until = async (what, test) => {
    for (let i = 0; i < 200; i++) { if (test()) return; await new Promise((go) => setTimeout(go, 25)); }
    throw new Error(what);
  };
  const find = (s) => document.querySelector(s), text = (s) => find(s).textContent;
  const isOpen = () => !find("fieldset").disabled && !Element.prototype.hasAttribute.call(find("#main"), "aria-busy") && text("#save") === "Save";
  try {
    for (const n of ["1", "2"]) {
      find("#save").click();
      await until("save " + n + " shows", () => text("#saved") === n);
      await until("the form opens after save " + n, isOpen);
    }
    await until("the class of lvt-el:addClass", () => Element.prototype.getAttribute.call(find("#main"), "class") === "ok");
    const field = document.querySelectorAll(".text")[1];
    field.focus();
    field.value = "typed";
    field.dispatchEvent(new Event("input", { bubbles: true }));
    find("#next").click();
    field.focus();
    await until("the next version shows", () => text("#version") === "1" && document.querySelectorAll(".row").length === 3);
    if (field.isConnected) throw new Error("fault of the test: the row did not get a new form");
    await until("the focus is in the new form of row b", () => document.activeElement === document.querySelectorAll(".text")[1]);
  } catch (e) { errors.push(e.message); }
  return errors.join("\n");
})()`

// TestFormWithEachName has forms with a field for each name of a property that a form element
// has. In a browser, such a field takes the place of the property, for example <input name="id">
// that of form.id. So each place in the client that reads a form directly breaks here.
func TestFormWithEachName(t *testing.T) {
	bundle := clientBundle(t)
	ctx, _ := startTab(t, func() string { return "the server runs in the test" })
	address := serveApp(t, bundle, namesPage, namesCtrl{}, &namesState{})
	var names []string
	var problems string
	if err := chromedp.Run(ctx, chromedp.Navigate(address), chromedp.WaitVisible("#save"), chromedp.Evaluate(`(() => {
  const all = new Set();
  for (let o = HTMLFormElement.prototype; o; o = Object.getPrototypeOf(o)) Object.getOwnPropertyNames(o).forEach((name) => all.add(name));
  return [...all];
})()`, &names)); err != nil {
		t.Fatal(err)
	}
	if len(names) < 300 || !slices.Contains(names, "id") {
		t.Fatalf("%d names: %q", len(names), names)
	}
	if err := chromedp.Run(ctx, chromedp.Navigate(address+"?names="+url.QueryEscape(strings.Join(names, " "))), chromedp.WaitVisible("#save"),
		chromedp.Poll(`document.querySelectorAll("#main > input").length > 300 && !document.querySelector("[data-lvt-loading]")`, nil),
		chromedp.Evaluate(namesSteps, &problems, awaitPromise)); err != nil {
		t.Fatal(err)
	}
	if problems != "" {
		t.Errorf("a form with %d names:\n%s", len(names), problems)
	}
}
