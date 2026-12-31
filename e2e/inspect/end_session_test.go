package inspect

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type endState struct {
	User string
	Note string `lvt:"persist"`
}

type endCtrl struct{}

func (endCtrl) Mount(s endState, ctx *lt.Context) (endState, error) {
	s.User = "nobody"
	r := ctx.Request()
	if r == nil {
		r = ctx.ConnectRequest()
	}
	if c, err := r.Cookie("login"); err == nil {
		s.User = c.Value
	}
	if ends := ctx.ConnectRequest().URL.Path; ends == "/out" || ends == "/out-first" && ctx.IsInitialMount() {
		if ctx.IsHTTP() {
			if err := ctx.SetCookie(&http.Cookie{Name: "login", Path: "/", MaxAge: -1}); err != nil {
				return endState{}, err
			}
		}
		return endState{User: "nobody"}, ctx.EndSession()
	}
	return s, nil
}

func (endCtrl) Save(s endState, ctx *lt.Context) (endState, error) {
	s.Note = ctx.GetString("note")
	return s, nil
}

func (endCtrl) Fail(s endState, _ *lt.Context) (endState, error) {
	return s, errors.New("not possible")
}

func (endCtrl) SignOut(_ endState, ctx *lt.Context) (endState, error) {
	if err := ctx.SetCookie(&http.Cookie{Name: "login", Path: "/", MaxAge: -1}); err != nil {
		return endState{}, err
	}
	if err := ctx.EndSession(); err != nil {
		return endState{}, err
	}
	return endState{}, ctx.Redirect("/bye", http.StatusSeeOther)
}

// Leave signs out in a form with a file. Its answer is the page of a redirect, or its own page.
func (endCtrl) Leave(_ endState, ctx *lt.Context) (endState, error) {
	if ctx.GetString("login") != "stays" {
		if err := ctx.SetCookie(&http.Cookie{Name: "login", Path: "/", MaxAge: -1}); err != nil {
			return endState{}, err
		}
	}
	if err := ctx.EndSession(); err != nil {
		return endState{}, err
	}
	if ctx.GetString("login") == "goes, no redirect" {
		return endState{User: "bye"}, nil
	}
	return endState{}, ctx.Redirect("/", http.StatusSeeOther)
}

const (
	endPage = `<!DOCTYPE html><html><head><title>P</title></head><body>
<b>{{.User}}</b> <p>{{.Note}}</p> <i>{{.lvt.Error "_general"}}</i>
<form method="post" name="save"><input name="note" value="{{.Note}}"></form>
<form method="post" name="signOut" lvt-form:no-intercept><button id="out" name="signOut">Sign out</button></form>
<form method="post" enctype="multipart/form-data"><input type="file" name="doc"><input name="login"><button name="leave">Leave</button></form>
<script src="/client.js"></script></body></html>`

	// A page that has nothing of the app but a form that posts to it.
	startPage = `<!DOCTYPE html><form method="post" action="/posted"><button name="fail">Post</button></form>`

	// A page that puts the app into itself, as a docs page does with a widget.
	hostPage = `<!DOCTYPE html><title>Host</title><h1>Host</h1><div id="here"></div><script src="/client.js"></script><script>
window.marker = "first load";
fetch("/embedded").then(r => r.text()).then(html => {
  const app = new DOMParser().parseFromString(html, "text/html").querySelector("[data-lvt-id]");
  app.querySelectorAll("script").forEach(s => s.remove());
  document.getElementById("here").append(document.adoptNode(app));
  window.widget = new LiveTemplateClient.LiveTemplateClient({liveUrl: "/embedded", embedded: true});
  return widget.connect();
});</script>`
)

// client0398 is the last client that does not know the close code of a sign-out.
const client0398 = "https://cdn.jsdelivr.net/npm/@livetemplate/client@0.39.8/dist/livetemplate-client.browser.js"

// endBrowser is one browser with many tabs, and the requests that it made.
type endBrowser struct {
	t        *testing.T
	base     string
	first    context.Context
	mu       sync.Mutex
	requests []string
}

func newEndBrowser(t *testing.T, client func(mux *http.ServeMux)) *endBrowser {
	t.Helper()
	b := &endBrowser{t: t}
	tmpl, err := lt.New("page", lt.WithParseText(endPage), lt.WithPermissiveOriginCheck(), lt.WithUpload("doc", lt.UploadConfig{MaxFileSize: 1000}))
	if err != nil {
		t.Fatal(err)
	}
	app := tmpl.Handle(endCtrl{}, lt.AsState(&endState{}))
	mux := http.NewServeMux()
	client(mux)
	html := func(text string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(text))
		}
	}
	mux.HandleFunc("/start", html(startPage))
	mux.HandleFunc("/host", html(hostPage))
	mux.HandleFunc("/bye", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Second) // longer than the second that the client waits
		html("<!DOCTYPE html><h1>Bye</h1>")(w, r)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "" && r.Header.Get("Accept") != "" && r.URL.Path != "/favicon.ico" {
			b.mu.Lock()
			b.requests = append(b.requests, r.Method+" "+r.URL.Path)
			b.mu.Unlock()
		}
		app.ServeHTTP(w, r)
	})
	b.base = strings.TrimSuffix(serve(t, mux), "/")
	b.first, _ = startTab(t, func() string { return fmt.Sprint(b.taken()) })
	return b
}

func (b *endBrowser) taken() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	all := strings.Join(b.requests, ", ")
	b.requests = nil
	return all
}

func (b *endBrowser) run(ctx context.Context, actions ...chromedp.Action) {
	b.t.Helper()
	if err := chromedp.Run(ctx, actions...); err != nil {
		b.t.Fatal(err)
	}
}

const (
	clientReady  = `!!window.liveTemplateClient&&liveTemplateClient.isReady()&&liveTemplateClient.webSocketManager?.getReadyState()===1`
	widgetReady  = `!!window.widget&&widget.isReady()&&widget.webSocketManager?.getReadyState()===1`
	noOldText    = `!document.documentElement.outerHTML.includes("PRIVATE")&&![...document.querySelectorAll("input")].some(i=>i.value.includes("PRIVATE"))`
	showsNobody  = `document.querySelector("b")?.textContent==="nobody"`
	pageOfNobody = noOldText + `&&` + showsNobody
)

// open gives a new tab of the same browser. Its page shows alice, and is ready.
func (b *endBrowser) open(path, ready string) context.Context {
	b.t.Helper()
	ctx, cancel := chromedp.NewContext(b.first)
	b.t.Cleanup(cancel)
	b.run(ctx, chromedp.Navigate(b.base+path))
	waitFor(b.t, ctx, "the client on "+path, ready)
	if user := eval[string](b.t, ctx, `document.querySelector("b").textContent`); user != "alice" {
		b.t.Fatalf("%s shows %q", path, user)
	}
	return ctx
}

func (b *endBrowser) signIn() {
	b.t.Helper()
	b.run(b.first, chromedp.Navigate(b.base+"/start"), chromedp.Evaluate(`void(document.cookie="login=alice;path=/")`, nil))
}

// save stores a note, and then types a second text and leaves the cursor in the field.
func (b *endBrowser) save(ctx context.Context) {
	b.t.Helper()
	b.run(ctx, chromedp.SendKeys("[name=note]", "PRIVATE\r"))
	waitFor(b.t, ctx, "the note", `document.querySelector("p").textContent==="PRIVATE"`)
	b.run(ctx, chromedp.SendKeys("[name=note]", " and PRIVATE too"))
	if !eval[bool](b.t, ctx, `document.activeElement.value.endsWith("PRIVATE too")`) {
		b.t.Fatal("the cursor is not in the field")
	}
}

// signOut clicks the button. The browser sends this form itself and waits 3 seconds for /bye.
func (b *endBrowser) signOut(ctx context.Context) {
	b.t.Helper()
	b.taken()
	b.run(ctx, chromedp.Evaluate(`document.querySelector("#out").click()`, nil))
}

// TestEndSession_Browser signs out in one tab, and looks at each other tab of the browser.
func TestEndSession_Browser(t *testing.T) {
	bundle := clientBundle(t)
	b := newEndBrowser(t, func(mux *http.ServeMux) { serveClient(mux, bundle) })
	b.signIn()

	other := b.open("/other#part", clientReady)
	b.save(other)
	embed := b.open("/host", widgetReady)
	b.save(embed)
	posted, cancel := chromedp.NewContext(b.first)
	defer cancel()
	b.run(posted, chromedp.Navigate(b.base+"/start"), chromedp.Click("button"))
	waitFor(t, posted, "the answer to the form", clientReady+`&&document.querySelector("i").textContent==="not possible"`)
	own := b.open("/", clientReady)
	b.save(own)

	b.signOut(own)
	for name, tab := range map[string]context.Context{"the other tab": other, "the page from a form": posted} {
		waitFor(t, tab, name+" without the old user", pageOfNobody+`&&`+clientReady)
	}
	if address := eval[string](t, other, "location.pathname+location.hash"); address != "/other" {
		t.Errorf("the other tab is at %s", address)
	}
	if how := eval[string](t, posted, `document.querySelector("i").textContent`); how != "" {
		t.Errorf("the page from a form shows %q", how)
	}
	waitFor(t, embed, "the embed without the old user", noOldText+`&&document.querySelector("p").textContent===""&&`+showsNobody+`&&`+widgetReady)
	if got := eval[string](t, embed, "window.marker+document.title"); got != "first loadHost" {
		t.Errorf("the page around the embed has %q", got)
	}
	waitFor(t, own, "the page after the sign-out", `document.querySelector("h1")?.textContent==="Bye"`)

	requests := b.taken()
	for want, times := range map[string]int{"GET /other": 1, "GET /posted": 1, "POST /posted": 0, "GET /embedded": 0, "POST /,": 1, "GET /,": 0} {
		if got := strings.Count(requests+",", want); got != times {
			t.Errorf("%s came %d times, want %d: %s", want, got, times, requests)
		}
	}
}

// TestEndSession_FileFormInChrome signs out in a form with a file, which goes over HTTP beside
// the WebSocket of its page. It redirects to its own page. The browser loads this page one time,
// so nothing of the old page stays, also no text in a different form.
func TestEndSession_FileFormInChrome(t *testing.T) {
	bundle := clientBundle(t)
	for _, login := range []string{"stays", "goes"} {
		t.Run("the login "+login, func(t *testing.T) {
			b := newEndBrowser(t, func(mux *http.ServeMux) { serveClient(mux, bundle) })
			b.signIn()
			other := b.open("/other", clientReady)
			b.save(other)
			own := b.open("/", clientReady)
			b.save(own)
			b.taken()
			b.run(own, chromedp.Evaluate(`(()=>{
				window.marker = "first load";
				const files = new DataTransfer(); files.items.add(new File(["x"], "a.txt"));
				document.querySelector("[name=doc]").files = files.files;
				document.querySelector("input[name=login]").value = "`+login+`";
				document.querySelector("[name=leave]").click();
			})()`, nil))
			fresh := `document.querySelector("p").textContent===""&&` + clientReady
			if login == "goes" {
				fresh += `&&` + showsNobody
			}
			waitFor(t, own, "the page of the form", fresh)
			waitFor(t, other, "the other tab", noOldText+`&&`+fresh)
			b.run(own, chromedp.Evaluate(`document.querySelector("[name=note]").value=""`, nil), chromedp.SendKeys("[name=note]", "next\r"))
			waitFor(t, own, "the next click", `document.querySelector("p").textContent==="next"`)
			if got, want := eval[string](t, own, `document.querySelector("b").textContent`), map[string]string{"stays": "alice", "goes": "nobody"}[login]; got != want {
				t.Errorf("after the next click, the page shows %q, want %q", got, want)
			}
			time.Sleep(1500 * time.Millisecond) // the client loads a closed page again after one second
			if got := eval[string](t, own, `window.marker??""`); got != "" {
				t.Error("the old page is still there")
			}
			if requests := b.taken() + ","; strings.Count(requests, "GET /,") != 1 || strings.Count(requests, "GET /other,") != 1 {
				t.Errorf("the requests are %s", requests)
			}
		})
	}
}

// Without a redirect, the page of the form loads one time for the new session. Core closes its old
// WebSocket five seconds after the sign-out, and the page does not load again then.
func TestEndSession_FileFormStaysInChrome(t *testing.T) {
	bundle := clientBundle(t)
	b := newEndBrowser(t, func(mux *http.ServeMux) { serveClient(mux, bundle) })
	b.signIn()
	own := b.open("/", clientReady)
	b.save(own)
	b.taken()
	b.run(own, chromedp.Evaluate(`(()=>{
		const files = new DataTransfer(); files.items.add(new File(["x"], "a.txt"));
		document.querySelector("[name=doc]").files = files.files;
		document.querySelector("input[name=login]").value = "goes, no redirect";
		document.querySelector("[name=leave]").click();
	})()`, nil))
	waitFor(t, own, "the page of the new session", pageOfNobody+`&&`+clientReady)
	b.run(own, chromedp.Evaluate(`document.querySelector("[name=note]").value=""`, nil), chromedp.SendKeys("[name=note]", "next\r"))
	waitFor(t, own, "the next click", `document.querySelector("p").textContent==="next"`)
	time.Sleep(7 * time.Second)
	waitFor(t, own, "the same page", `document.querySelector("p").textContent==="next"&&`+clientReady)
	if requests := b.taken() + ","; strings.Count(requests, "GET /,") != 1 {
		t.Errorf("the requests are %s", requests)
	}
}

// TestEndSession_MountInChrome opens a page that signs out in Mount, and then a second one. The
// tab of the user loads again. The sign-out pages stay, and nothing loads without end.
func TestEndSession_MountInChrome(t *testing.T) {
	bundle := clientBundle(t)
	for _, path := range []string{"/out", "/out-first"} {
		t.Run(path, func(t *testing.T) {
			b := newEndBrowser(t, func(mux *http.ServeMux) { serveClient(mux, bundle) })
			b.signIn()
			other := b.open("/other", clientReady)
			b.save(other)
			b.taken()
			var outs []context.Context
			for range 2 {
				out, cancel := chromedp.NewContext(b.first)
				t.Cleanup(cancel)
				b.run(out, chromedp.Navigate(b.base+path))
				waitFor(t, out, "the sign-out page", pageOfNobody+`&&`+clientReady)
				b.run(out, chromedp.Evaluate(`void(window.marker="first load")`, nil))
				outs = append(outs, out)
				time.Sleep(1500 * time.Millisecond) // the client loads a closed page again after one second
				waitFor(t, other, "the other tab without the old user", pageOfNobody+`&&`+clientReady)
			}
			time.Sleep(3 * time.Second)
			requests := b.taken() + ","
			for want, times := range map[string]int{"GET " + path + ",": 2, "GET /other,": 2} {
				if got := strings.Count(requests, want); got != times {
					t.Errorf("%s came %d times, want %d: %s", want, got, times, requests)
				}
			}
			for i, out := range outs {
				if got := eval[string](t, out, `window.marker??""`); got != "first load" {
					t.Errorf("sign-out page %d loaded again", i+1)
				}
			}
			// The first one connects again at its next look at the connection.
			start := time.Now()
			for !eval[bool](t, outs[0], clientReady) {
				if time.Since(start) > 25*time.Second {
					t.Fatal("the first sign-out page has no connection")
				}
				time.Sleep(200 * time.Millisecond)
			}
			t.Logf("the first sign-out page connected after %.1f s", time.Since(start).Seconds())
			b.run(other, chromedp.Evaluate(`document.querySelector("[name=note]").value=""`, nil), chromedp.SendKeys("[name=note]", "next\r"))
			waitFor(t, other, "the note of the next person", `document.querySelector("p").textContent==="next"`)
		})
	}
}

// TestEndSession_OldClient does the same with client 0.39.8. It connects again at its next
// look at the connection, after up to 20 seconds.
func TestEndSession_OldClient(t *testing.T) {
	b := newEndBrowser(t, func(mux *http.ServeMux) {
		mux.HandleFunc("/client.js", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, client0398, http.StatusFound)
		})
	})
	b.signIn()
	other := b.open("/other", clientReady)
	b.save(other)
	b.run(other, chromedp.Evaluate(`document.activeElement.blur()`, nil))
	clicked := b.open("/clicked", clientReady)
	b.save(clicked)
	own := b.open("/", clientReady)

	start := time.Now()
	b.signOut(own)
	waitFor(t, own, "the page after the sign-out", `document.querySelector("h1")?.textContent==="Bye"`)
	b.run(clicked, chromedp.Evaluate(`document.querySelector("[name=note]").value="new"`, nil), chromedp.SendKeys("[name=note]", "\r"))
	waitFor(t, clicked, "the next click", `document.querySelector("p").textContent==="new"&&`+showsNobody)
	fresh := `!document.querySelector("p").textContent.includes("PRIVATE")&&` + showsNobody
	for !eval[bool](t, other, fresh) {
		if time.Since(start) > 25*time.Second {
			t.Fatalf("after 25 s, the other tab shows %s", eval[string](t, other, `document.querySelector("b").textContent+document.querySelector("p").textContent`))
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Logf("the other tab was fresh after %.1f s", time.Since(start).Seconds())
	if requests := b.taken(); strings.Contains(requests, "GET /other") {
		t.Errorf("the requests are %s", requests)
	}
}
