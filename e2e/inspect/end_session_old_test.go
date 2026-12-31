package inspect

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	cdppage "github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type oldState struct {
	User  string
	Draft string `lvt:"persist"`
	Pass  string
}

// oldCtrl saves the draft while the user types, because it has the method Change.
type oldCtrl struct{ app *oldApp }

func (c oldCtrl) Mount(s oldState, ctx *lt.Context) (oldState, error) {
	s.User = "nobody"
	if login, err := ctx.ConnectRequest().Cookie("login"); err == nil {
		s.User = login.Value
	}
	return s, nil
}

func (c oldCtrl) Change(s oldState, ctx *lt.Context) (oldState, error) {
	if ctx.Has("draft") {
		s.Draft = ctx.GetString("draft")
		c.app.note("%s has %q", s.User, s.Draft)
	}
	return s, nil
}

func (c oldCtrl) Save(s oldState, ctx *lt.Context) (oldState, error) { return c.Change(s, ctx) }

func (c oldCtrl) Out(_ oldState, ctx *lt.Context) (oldState, error) {
	if err := ctx.SetCookie(&http.Cookie{Name: "login", Path: "/", MaxAge: -1}); err != nil {
		return oldState{}, err
	}
	if err := ctx.EndSession(); err != nil {
		return oldState{}, err
	}
	return oldState{}, ctx.Redirect("/bye", http.StatusSeeOther)
}

const oldPage = `<!DOCTYPE html><html><head><title>P</title></head><body>
<b>{{.User}}</b> <p>{{.Draft}}</p>
<form method="post" name="save"><input name="draft" value="{{.Draft}}"><input name="memo"><input name="pass" data-lvt-redact="pass"><input type="file" name="doc"><button id="save">Save</button></form>
<div contenteditable="true" lvt-ignore></div><input name="q" lvt-on:input="save" lvt-mod:debounce="4000">
<form method="post" name="out" lvt-form:no-intercept><button id="out" name="out">Sign out</button></form>
<script src="/client.js"></script></body></html>`

// oldApp is a server whose network a test can cut for one path.
type oldApp struct {
	mu    sync.Mutex
	cut   string
	conns map[string][]net.Conn
	saved []string
}

func (a *oldApp) note(format string, args ...any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.saved = append(a.saved, fmt.Sprintf(format, args...))
}

func (a *oldApp) taken() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	all := strings.Join(a.saved, ", ")
	a.saved = nil
	return all
}

func (a *oldApp) setCut(path string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cut = path
	for _, c := range a.conns[path] {
		_ = c.Close()
	}
	delete(a.conns, path)
}

type cutWriter struct {
	http.ResponseWriter
	app  *oldApp
	path string
}

func (w cutWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w cutWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("no WebSocket")
	}
	c, rw, err := h.Hijack()
	if err == nil {
		w.app.mu.Lock()
		w.app.conns[w.path] = append(w.app.conns[w.path], c)
		w.app.mu.Unlock()
	}
	return c, rw, err
}

func newOldApp(t *testing.T, opts ...lt.Option) (*endBrowser, *oldApp) {
	t.Helper()
	bundle := clientBundle(t)
	if bundle == nil {
		t.Skip("needs the client of this change in LVT_CLIENT_BUNDLE")
	}
	a := &oldApp{conns: map[string][]net.Conn{}}
	tmpl, err := lt.New("old", append([]lt.Option{lt.WithParseText(oldPage), lt.WithPermissiveOriginCheck(), lt.WithUpload("doc", lt.UploadConfig{MaxFileSize: 1000})}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	app := tmpl.Handle(oldCtrl{a}, lt.AsState(&oldState{}))
	mux := http.NewServeMux()
	serveClient(mux, bundle)
	html := func(text string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(text))
		}
	}
	mux.HandleFunc("/bye", html("<!DOCTYPE html><h1>Bye</h1>"))
	mux.HandleFunc("/start", html("<!DOCTYPE html><h1>Start</h1>"))
	mux.HandleFunc("/host", html(hostPage))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		isCut := a.cut == r.URL.Path
		a.mu.Unlock()
		if isCut {
			panic(http.ErrAbortHandler)
		}
		app.ServeHTTP(cutWriter{w, a, r.URL.Path}, r)
	})
	b := &endBrowser{t: t, base: strings.TrimSuffix(serve(t, mux), "/")}
	b.first, _ = startTab(t, a.taken)
	return b, a
}

func (b *endBrowser) signInAs(name string) {
	b.t.Helper()
	b.run(b.first, chromedp.Navigate(b.base+"/start"), chromedp.Evaluate(`void(document.cookie="login=`+name+`;path=/")`, nil))
}

func (b *endBrowser) tab(path, ready string) context.Context {
	b.t.Helper()
	ctx, cancel := chromedp.NewContext(b.first)
	b.t.Cleanup(cancel)
	b.run(ctx, network.Enable(), chromedp.Navigate(b.base+path))
	waitFor(b.t, ctx, "the client on "+path, ready)
	return ctx
}

const (
	allTexts   = `JSON.stringify([document.documentElement.outerHTML,...[...document.querySelectorAll("input")].map(i=>i.value+[...i.files??[]].map(f=>f.name)),Object.values(sessionStorage),Object.values(localStorage)])`
	hasPrivate = allTexts + `.includes("PRIVATE")`
	// A test cannot make Chrome show a tab again that it froze, so it says it to the client.
	showTab = `void(["visibilityState","hidden"].forEach((k,i)=>Object.defineProperty(document,k,{get:()=>["visible",false][i],configurable:true})),document.dispatchEvent(new Event("visibilitychange")))`
	typeAll = `(()=>{
		const files = new DataTransfer(); files.items.add(new File(["x"], "PRIVATE.txt"));
		document.querySelector("[name=doc]").files = files.files;
		document.querySelector("[contenteditable]").textContent = "PRIVATE text";
		for (const name of ["memo", "pass", "q", "draft"]) {
			const el = document.querySelector("[name=" + name + "]");
			el.focus(); el.value = "PRIVATE " + name;
			el.dispatchEvent(new Event("input", {bubbles: true}));
		}
	})()`
)

// TestEndSession_TabThatSlept signs out while a different tab has no network, or is frozen.
// The tab has text in each kind of field. The next user signs in, and then the tab wakes. It must
// show and send nothing of before, also as an app inside a page that it cannot load again. The
// control has no sign-out: then the text is still there and arrives, so the test can see a leak.
func TestEndSession_TabThatSlept(t *testing.T) {
	for _, how := range []string{"offline", "frozen"} {
		for _, path := range []string{"/draft", "/host"} {
			for _, ends := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s%s/sign-out %v", how, path, ends), func(t *testing.T) {
					b, a := newOldApp(t)
					ready, at := clientReady, path
					if path == "/host" {
						ready, at = widgetReady, "/embedded"
					}
					b.signInAs("alice")
					old := b.tab(path, ready)
					if user := eval[string](t, old, `document.querySelector("b").textContent`); user != "alice" {
						t.Fatalf("the page shows %q", user)
					}
					var sent sentTexts
					if how == "offline" {
						a.setCut(at)
						b.run(old, chromedp.Evaluate(typeAll, nil))
					} else {
						b.run(old, chromedp.Evaluate(typeAll, nil), cdppage.SetWebLifecycleState(cdppage.SetWebLifecycleStateStateFrozen))
					}
					if ends {
						own := b.tab("/other", clientReady)
						b.run(own, chromedp.Evaluate(`document.querySelector("#out").click()`, nil))
						waitFor(t, own, "the page after the sign-out", `document.querySelector("h1")?.textContent==="Bye"`)
						b.signInAs("bob")
					}
					time.Sleep(3500 * time.Millisecond) // the client connects again at once only after 3 seconds
					before := a.taken()
					sent.listen(old)
					if how == "offline" {
						a.setCut("")
						b.run(old, chromedp.Evaluate(`void(dispatchEvent(new Event("online")))`, nil))
					} else {
						b.run(old, cdppage.SetWebLifecycleState(cdppage.SetWebLifecycleStateStateActive))
					}
					b.run(old, chromedp.Evaluate(showTab, nil))
					time.Sleep(6 * time.Second) // longer than each timer of the page
					waitFor(t, old, "the tab after the break", ready)
					saved := a.taken()
					for end := time.Now().Add(5 * time.Second); !ends && !strings.Contains(before+saved, "PRIVATE") && time.Now().Before(end); saved += a.taken() {
						time.Sleep(100 * time.Millisecond) // the tab connected a moment ago
					}
					t.Logf("saved before: %s; after: %s; the tab sent the text over %q", before, saved, sent.list())
					if !ends {
						if !eval[bool](t, old, hasPrivate) || !strings.Contains(before+saved, `alice has "PRIVATE`) {
							t.Errorf("the control lost the text: %s %s", saved, eval[string](t, old, allTexts))
						}
						return
					}
					if user := eval[string](t, old, `document.querySelector("b").textContent`); user != "bob" {
						t.Errorf("the tab shows %q", user)
					}
					if eval[bool](t, old, hasPrivate) {
						t.Errorf("the tab still has the text: %s", eval[string](t, old, allTexts))
					}
					if strings.Contains(saved, "PRIVATE") {
						t.Errorf("the server took %s", saved)
					}
					if slices.ContainsFunc(sent.list(), func(way string) bool { return strings.HasPrefix(way, "WebSocket") }) {
						t.Errorf("the tab sent the text to the next session over %q", sent.list())
					}
					if path == "/host" && eval[string](t, old, "window.marker+document.title") != "first loadHost" {
						t.Error("the page around the app loaded again")
					}
					b.run(old, chromedp.SendKeys("[name=draft]", "next"))
					waitFor(t, old, "the next user types", `document.querySelector("p").textContent==="next"`)
				})
			}
		}
	}
}

// sentTexts has the ways on which a tab sends the text of the first user.
type sentTexts struct {
	mu   sync.Mutex
	ways []string
}

func (s *sentTexts) listen(ctx context.Context) {
	chromedp.ListenTarget(ctx, func(ev any) {
		text, way := "", ""
		switch ev := ev.(type) {
		case *network.EventWebSocketCreated:
			s.mu.Lock()
			s.ways = append(s.ways, "(new WebSocket)")
			s.mu.Unlock()
		case *network.EventWebSocketFrameSent:
			way = "WebSocket " + ev.RequestID.String()
			text = ev.Response.PayloadData
		case *network.EventRequestWillBeSent:
			way = ev.Request.Method
			for _, part := range ev.Request.PostDataEntries {
				body, _ := base64.StdEncoding.DecodeString(part.Bytes)
				text += string(body)
			}
		}
		if strings.Contains(text, "PRIVATE") {
			s.mu.Lock()
			s.ways = append(s.ways, way)
			s.mu.Unlock()
		}
	})
}

func (s *sentTexts) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.ways)
}

// TestEndSession_RedactedValue: a value of data-lvt-redact stays in the tab of the user. It is
// there after a reload, and after a sign-in without ctx.EndSession. A different tab never has it,
// and the next user does not have it in the same tab.
func TestEndSession_RedactedValue(t *testing.T) {
	b, _ := newOldApp(t)
	b.signInAs("alice")
	b.run(b.first, chromedp.Evaluate(`localStorage.setItem("lvt-redact:x:pass", "PRIVATE of an older client")`, nil))
	tab := b.tab("/draft", clientReady)
	pass := func(ctx context.Context) string {
		return eval[string](t, ctx, `document.querySelector("[name=pass]").value`)
	}
	b.run(tab, chromedp.SendKeys("[name=pass]", "PRIVATE"), chromedp.SendKeys("[name=memo]", "x\r"))
	waitFor(t, tab, "the answer", `Object.values(sessionStorage).includes("PRIVATE")`)

	b.run(tab, chromedp.Evaluate(`document.cookie="login=alice2;path=/"`, nil), chromedp.Reload())
	waitFor(t, tab, "the page after a reload", clientReady+`&&document.querySelector("b").textContent==="alice2"`)
	if got := pass(tab); got != "PRIVATE" { // the control
		t.Errorf("after a reload and a sign-in, the field has %q", got)
	}
	if other := b.tab("/draft", clientReady); eval[bool](t, other, hasPrivate) {
		t.Error("a different tab has the value")
	}

	b.run(tab, chromedp.Evaluate(`document.querySelector("#out").click()`, nil))
	waitFor(t, tab, "the page after the sign-out", `document.querySelector("h1")?.textContent==="Bye"`)
	b.signInAs("bob")
	b.run(tab, chromedp.Navigate(b.base+"/draft"))
	waitFor(t, tab, "the page of the next user", clientReady+`&&document.querySelector("b").textContent==="bob"`)
	time.Sleep(300 * time.Millisecond)
	if eval[bool](t, tab, hasPrivate) {
		t.Errorf("the next user has the value: %s", eval[string](t, tab, allTexts))
	}
}
