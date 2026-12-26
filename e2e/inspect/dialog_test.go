package inspect

import (
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type dialogState struct{ Kept string }

type dialogCtrl struct{}

func (dialogCtrl) Save(s dialogState, _ *lt.Context) (dialogState, error) {
	return s, lt.FieldError{Field: "note", Message: "too short"}
}

func (dialogCtrl) Keep(s dialogState, ctx *lt.Context) (dialogState, error) {
	s.Kept = ctx.GetString("text")
	return s, nil
}

const dialogPage = `<!DOCTYPE html><html><head><title>D</title></head><body>
<p>{{.Kept}}</p><i>{{.lvt.Error "note"}}</i><b>{{.lvt.Error "_general"}}</b>
<form method="post"><button name="save">Save</button><button name="nosuch">Wrong</button></form>
<dialog><form method="dialog"><input name="text"><input type="file" name="doc"><button name="cancel">Cancel</button><button name="keep">Keep</button></form>
<form method="post"><button name="back" formmethod="dialog">Back</button><button name="wrong">Wrong</button></form></dialog>
<script>window.ended=0;document.addEventListener("lvt:done",()=>ended++,true)</script>
<script src="/client.js"></script></body></html>`

// TestDialogButtonsInChrome: a button of <form method="dialog"> needs no method. It closes
// the dialog, the errors of the page stay, and only the console has its name.
func TestDialogButtonsInChrome(t *testing.T) {
	bundle := clientBundle(t)
	for name, opts := range map[string][]lt.Option{"WebSocket": nil, "HTTP": {lt.WithWebSocketDisabled()}} {
		t.Run(name, func(t *testing.T) {
			ctx, s := startTab(t, func() string { return "the server runs in the test" })
			run := func(actions ...chromedp.Action) {
				t.Helper()
				if err := chromedp.Run(ctx, actions...); err != nil {
					t.Fatal(err)
				}
			}
			ended := func(n string) {
				t.Helper()
				waitFor(t, ctx, "the end of action "+n, `ended===`+n+`&&!document.querySelector("[aria-busy]")`)
			}
			page := func(step, want string) {
				t.Helper()
				if got := eval[string](t, ctx, `["p","i","b"].map(s=>document.querySelector(s).textContent).join("|")+"|"+document.querySelector("dialog").open`); got != want {
					t.Errorf("%s: the page has %q, want %q", step, got, want)
				}
			}
			named := func(button string) (n int) {
				s.mu.Lock()
				defer s.mu.Unlock()
				for _, line := range s.console {
					if strings.HasPrefix(line, "warning:") && strings.Contains(line, `\"`+button+`\"`) {
						n++
					}
				}
				return n
			}
			click := func(button string) chromedp.Action { return chromedp.Click("button[name=" + button + "]") }
			show := chromedp.Evaluate(`document.querySelector("dialog").showModal()`, nil)

			run(chromedp.Navigate(serveApp(t, bundle, dialogPage, dialogCtrl{}, &dialogState{}, opts...)), chromedp.WaitVisible("button[name=save]"))
			waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
			run(click("save"))
			ended("1")
			page("an error of a different form", "|too short||false")

			run(show, click("cancel"))
			ended("2")
			page("a button without a method", "|too short||false")
			run(show, chromedp.Evaluate(`{const d=new DataTransfer();d.items.add(new File(["x"],"a.txt"));document.querySelector("input[type=file]").files=d.files}`, nil), click("cancel"))
			ended("3")
			page("the same with a file", "|too short||false")
			run(show, click("back"))
			ended("4")
			page("a button with formmethod", "|too short||false")
			if named("cancel") != 2 || named("back") != 1 {
				t.Error("the console does not name each button one time")
			}

			run(show, chromedp.SendKeys("input[name=text]", "mine"), click("keep"))
			ended("5")
			page("a button with a method", "mine|||false")
			run(show, click("wrong"))
			ended("6")
			page("an ordinary form in the dialog", kept(name)+"||This action does not exist.|true")
			run(chromedp.Evaluate(`document.querySelector("dialog").close()`, nil), click("nosuch"))
			ended("7")
			page("an ordinary form", kept(name)+"||This action does not exist.|false")
		})
	}
}

// kept is the text on the page after the next action. Over HTTP, a field without
// lvt:"persist" starts again.
func kept(transport string) string {
	if transport == "HTTP" {
		return ""
	}
	return "mine"
}
