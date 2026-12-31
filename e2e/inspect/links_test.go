package inspect

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/security"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	lt "github.com/livetemplate/livetemplate"
)

type linkState struct {
	Path, Q, Who string
	Items        int64
	Note         string
}

// linkCtrl is one app with many paths. Each page shows the same items and who is signed in.
type linkCtrl struct {
	log       *requestLog
	items     *atomic.Int64
	who, note *atomic.Value
}

func (c linkCtrl) Mount(s linkState, ctx *lt.Context) (linkState, error) {
	r := ctx.ConnectRequest()
	s.Path, s.Q, s.Items = r.URL.Path, ctx.GetString("q"), c.items.Load()
	s.Who, s.Note = c.who.Load().(string), c.note.Load().(string)
	c.log.add("mount " + s.Path + " q=" + s.Q)
	switch s.Path {
	case "/late":
		time.Sleep(1500 * time.Millisecond)
	case "/private":
		ctx.SetFlash("done", "Please sign in")
		return s, ctx.Redirect("/b", http.StatusSeeOther)
	}
	return s, nil
}

func (c linkCtrl) Add(s linkState, _ *lt.Context) (linkState, error) {
	s.Items = c.items.Add(1)
	return s, nil
}

func (c linkCtrl) SlowAdd(s linkState, ctx *lt.Context) (linkState, error) {
	select {
	case <-time.After(time.Duration(ctx.GetInt("ms")) * time.Millisecond):
	case <-ctx.Done():
		c.log.add("stopped")
		return s, ctx.Err()
	}
	s.Items = c.items.Add(1)
	return s, nil
}

func (c linkCtrl) Change(s linkState, ctx *lt.Context) (linkState, error) {
	s.Note = ctx.GetString("note")
	c.note.Store(s.Note)
	return s, nil
}

func (c linkCtrl) Leave(s linkState, ctx *lt.Context) (linkState, error) {
	s.Who = "nobody"
	c.who.Store(s.Who)
	return s, ctx.EndSession()
}

const linkPage = `<!DOCTYPE html><html><head><title>L</title></head><body style="margin:0">
<h1>{{.Path}}</h1><p id="q">{{.Q}}</p><p id="who">{{.Who}}</p><p id="items">{{.Items}}</p><output>{{.lvt.Flash "done"}}</output>
<div id="away" style="width:300px;height:40px">away</div>
<div><a id="b" href="/b">b</a></div><div><a id="q2" href="?q=2">2</a></div><div><a id="q3" href="?q=3">3</a></div><div><a id="own" href="">again</a></div>
<div><a id="part" href="#items">part</a></div><div><a id="button" href="#">button</a></div>
<div><a id="logout" href="/auth/logout">out</a></div><div><a id="SignOut" href="/SignOut">out</a></div><div><a id="nofollow" rel="nofollow" href="/c">c</a></div>
<div><a id="download" download href="/c">c</a></div><div><a id="asks" data-confirm="Sure?" href="/c">c</a></div><div><a id="script" onclick="return confirm('Sure?')" href="/c">c</a></div>
<div><a id="late" href="/late">l</a></div><div><a id="private" href="/private">p</a></div>
<div><a id="stopped" href="/d">c</a></div><div><a id="stops" href="/b">b</a></div><div><a id="slow" lvt-on:click="slowAdd" data-ms="400" href="/b">slow</a></div>
<button name="add">Add</button><button id="slowAdd" name="slowAdd" data-ms="400">Slow</button><button id="longAdd" name="slowAdd" data-ms="1500">Long</button><button id="leave" name="leave">Leave</button>
<form id="out" method="post" lvt-form:no-intercept><button name="leave">Leave</button></form><form id="own-out" method="post" action="/auth/logout" lvt-form:no-intercept><button>Leave</button></form>
<form id="login" method="post" action="/login" lvt-form:no-intercept><button>Log in</button></form>
<form><input id="typed"></form><form><input id="note" name="note" value="{{.Note}}"></form>
<div style="height:3000px"></div><script nonce="n1">window.first=who.textContent+" "+items.textContent</script><script nonce="n1" src="/client.js"></script></body></html>`

// linkApp is the app of a test, and a tab that shows it.
type linkApp struct {
	*testing.T
	ctx    context.Context
	base   string
	log    *requestLog
	items  *atomic.Int64
	policy atomic.Value
}

// startLinks has a server with TLS, because the browser fetches a page early only from such an address.
func startLinks(t *testing.T, opts ...lt.Option) *linkApp {
	t.Helper()
	a := &linkApp{T: t, log: &requestLog{}, items: new(atomic.Int64)}
	a.policy.Store("")
	tmpl := lt.Must(lt.New("links", append(opts, lt.WithParseText(linkPage))...))
	app := linkCtrl{a.log, a.items, new(atomic.Value), new(atomic.Value)}
	app.who.Store("ann")
	app.note.Store("")
	page := tmpl.Handle(app, lt.AsState(&linkState{}))
	mux := http.NewServeMux()
	serveClient(mux, clientBundle(t))
	mux.HandleFunc("/favicon.ico", http.NotFound)
	mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) { // of the app, without EndSession
		app.who.Store("nobody")
		w.Header().Set("Clear-Site-Data", `"prefetchCache"`)
		http.Redirect(w, r, "/a", http.StatusSeeOther)
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) { // of the app, without Clear-Site-Data
		app.who.Store("bob")
		http.Redirect(w, r, "/b", http.StatusSeeOther)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if policy := a.policy.Load().(string); policy != "" {
			w.Header().Set("Content-Security-Policy", policy)
		}
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			how := ""
			if r.Header.Get("Sec-Purpose") == "prefetch" && r.Header.Get("Sec-Speculation-Tags") == `"lvt"` { // analytics of lvtpb count these
				how = " early"
			}
			a.log.add("load " + r.Method + " " + r.URL.RequestURI() + how)
		}
		page.ServeHTTP(w, r)
	})
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(mux)
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.StartTLS()
	t.Cleanup(srv.Close)
	a.ctx, _ = startTab(t, a.log.String)
	a.run(security.SetIgnoreCertificateErrors(true))
	a.base = fmt.Sprintf("https://host.docker.internal:%d", ln.Addr().(*net.TCPAddr).Port)
	return a
}

func (a *linkApp) run(actions ...chromedp.Action) {
	a.Helper()
	if err := chromedp.Run(a.ctx, actions...); err != nil {
		a.Fatal(err)
	}
}

const linkReady = `!!window.liveTemplateClient&&liveTemplateClient.isReady()`

func (a *linkApp) open(path string) {
	a.Helper()
	a.run(chromedp.Navigate(a.base + path))
	waitFor(a.T, a.ctx, "the client on "+path, linkReady)
	time.Sleep(200 * time.Millisecond)
	a.log.take()
}

func (a *linkApp) shows(path string) {
	a.Helper()
	waitFor(a.T, a.ctx, path, `document.querySelector("h1")?.textContent===`+quote(path)+`&&`+linkReady)
}

func (a *linkApp) text(selector string) string {
	a.Helper()
	return eval[string](a.T, a.ctx, `document.querySelector(`+quote(selector)+`).textContent`)
}

func (a *linkApp) mouse(kind input.MouseType, selector string) {
	a.Helper()
	at := eval[[]float64](a.T, a.ctx, `(r=>[r.x+r.width/2,r.y+r.height/2])(document.querySelector(`+quote(selector)+`).getBoundingClientRect())`)
	a.run(chromedp.ActionFunc(func(ctx context.Context) error {
		if kind != input.MouseReleased {
			if err := input.DispatchMouseEvent(input.MouseMoved, at[0], at[1]).Do(ctx); err != nil {
				return err
			}
		}
		return input.DispatchMouseEvent(kind, at[0], at[1]).WithButton(input.Left).WithClickCount(1).Do(ctx)
	}))
}

func (a *linkApp) press(selector string) {
	a.Helper()
	a.mouse(input.MousePressed, selector)
	time.Sleep(200 * time.Millisecond)
}

// pressAway presses a link, and releases the button beside it.
func (a *linkApp) pressAway(selector string) {
	a.Helper()
	a.press(selector)
	a.run(chromedp.ActionFunc(func(ctx context.Context) error {
		if err := input.DispatchMouseEvent(input.MouseMoved, 280, 200).WithButton(input.Left).Do(ctx); err != nil {
			return err
		}
		return input.DispatchMouseEvent(input.MouseReleased, 280, 200).WithButton(input.Left).WithClickCount(1).Do(ctx)
	}))
	time.Sleep(100 * time.Millisecond)
}

func (a *linkApp) inSecondTab(do func(b *linkApp)) {
	a.Helper()
	b := *a
	var stop context.CancelFunc
	b.ctx, stop = chromedp.NewContext(a.ctx)
	defer stop()
	b.run(security.SetIgnoreCertificateErrors(true))
	b.open("/a")
	do(&b)
}

// enter opens a link with the keyboard. The browser fetches nothing before.
func (a *linkApp) enter(link string) {
	a.Helper()
	a.js(`document.querySelector(` + quote(link) + `).focus()`)
	a.run(chromedp.KeyEvent(kb.Enter))
}

func (a *linkApp) click(selector string) {
	a.Helper()
	a.press(selector)
	a.mouse(input.MouseReleased, selector)
}

// wantLog compares the requests and the Mounts since the last look.
func (a *linkApp) wantLog(want ...string) {
	a.Helper()
	time.Sleep(300 * time.Millisecond)
	if got := a.log.take(); !slices.Equal(got, want) {
		a.Errorf("the server got\n%q, want\n%q", got, want)
	}
}

func (l *requestLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	lines := l.lines
	l.lines = nil
	return lines
}

// eachWay runs a test with a WebSocket and without one.
func eachWay(t *testing.T, test func(t *testing.T, a *linkApp, hasSocket bool)) {
	t.Run("socket", func(t *testing.T) { test(t, startLinks(t), true) })
	t.Run("http", func(t *testing.T) { test(t, startLinks(t, lt.WithWebSocketDisabled()), false) })
}

func (a *linkApp) js(code string) {
	a.Helper()
	a.run(chromedp.Evaluate(code, nil))
}

// TestLinkToOtherPath: the browser opens a different path, so Back shows the old scroll position,
// and the typed text if the browser still has the page. headless-shell never keeps one.
func TestLinkToOtherPath(t *testing.T) {
	eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
		a.open("/a")
		a.run(chromedp.SendKeys("#typed", "typed text"))
		a.js(`window.same=true;window.scrollTo(0,40)`)
		a.click("#b")
		a.shows("/b")
		a.js(`history.back()`)
		a.shows("/a")
		time.Sleep(1500 * time.Millisecond) // the page connects again
		if got := eval[int](t, a.ctx, `scrollY`); got != 40 {
			t.Errorf("Back shows the page at %d", got)
		}
		if !eval[bool](t, a.ctx, `window.same===true`) {
			t.Log("the browser loaded the page again")
		} else if got := eval[string](t, a.ctx, `document.querySelector("#typed").value`); got != "typed text" {
			t.Errorf("Back shows the text %q", got)
		}
		a.waitForText("#items", "0")
		a.js(`document.querySelector("button[name=add]").click()`)
		a.waitForText("#items", "1")
	})
}

// TestLinkToOtherQuery: with a WebSocket, a link that changes only the query keeps the page, and
// so do Back and Forward.
func TestLinkToOtherQuery(t *testing.T) {
	eachWay(t, func(t *testing.T, a *linkApp, hasSocket bool) {
		a.open("/a")
		a.run(chromedp.SendKeys("#typed", "typed text"))
		a.js(`window.same=true`)
		showsQuery := func(q string) {
			t.Helper()
			waitFor(t, a.ctx, "the query "+q, `document.querySelector("#q")?.textContent===`+quote(q)+`&&location.search===`+quote(map[string]string{"": "", "2": "?q=2", "3": "?q=3"}[q])+`&&`+linkReady)
		}
		var want []string
		note := func(q string) {
			t.Helper()
			showsQuery(q)
			if hasSocket {
				want = append(want, "mount /a q="+q)
				if got := eval[string](t, a.ctx, `window.same+document.querySelector("#typed").value`); got != "truetyped text" {
					t.Errorf("the page has %q", got)
				}
			}
		}
		a.click("#q2")
		note("2")
		a.click("#q3")
		note("3")
		a.js(`history.back()`)
		note("2")
		a.js(`history.back()`)
		note("")
		a.js(`history.forward()`)
		note("2")
		if hasSocket {
			a.wantLog(want...)
		}
	})
}

// TestLinkPrefetch: the browser fetches the page of a link when the button goes down.
func TestLinkPrefetch(t *testing.T) {
	t.Run("a click loads the page one time", func(t *testing.T) {
		eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
			a.open("/a")
			a.click("#b")
			a.shows("/b")
			a.wantLog("load GET /b early", "mount /b q=", "mount /b q=") // the client connects, or asks for the data
		})
	})
	t.Run("a press that ends beside the link", func(t *testing.T) {
		eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
			a.open("/a")
			a.pressAway("#b")
			a.wantLog("load GET /b early", "mount /b q=")
			a.shows("/a")
		})
	})

	for _, tc := range []struct {
		name, want string
		change     func(a *linkApp)
	}{
		{"after a sign-out in this tab", "nobody 0", func(a *linkApp) { a.click("#leave"); a.waitForText("#who", "nobody"); a.click("#b") }},
		{"after a sign-out in this tab, and the client opens the page", "nobody 0", func(a *linkApp) {
			a.click("#leave")
			a.waitForText("#who", "nobody")
			a.js(`liveTemplateClient.loadPage(new URL("/b",location).href)`)
		}},
		{"after a sign-out in a second tab", "nobody 0", func(a *linkApp) {
			a.inSecondTab(func(b *linkApp) { b.click("#out button"); b.waitForText("#who", "nobody") })
			time.Sleep(1500 * time.Millisecond) // with a WebSocket, the first tab loads again
			a.shows("/a")
			a.enter("#b")
		}},
		{"after a sign-out in a second tab, with a handler of the app", "nobody 0", func(a *linkApp) {
			a.inSecondTab(func(b *linkApp) { b.click("#own-out button"); b.waitForText("#who", "nobody") })
			a.enter("#b")
		}},
		{"after an action", "ann 1", func(a *linkApp) { a.click(`button[name=add]`); a.waitForText("#items", "1"); a.click("#b") }},
		{"after an action, with the keyboard", "ann 1", func(a *linkApp) { a.click(`button[name=add]`); a.waitForText("#items", "1"); a.enter("#b") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
				a.open("/a")
				a.pressAway("#b")
				tc.change(a)
				a.shows("/b")
				if got := a.first(); got != tc.want {
					t.Errorf("the page shows %q, want %q: %q", got, tc.want, a.log.take())
				}
			})
		})
	}
}

// TestFetchedPageServesOnePress: the browser keeps a fetched page for some minutes, for each way to
// its address. So after a press that opened nothing, and after Back, the page must be new.
func TestFetchedPageServesOnePress(t *testing.T) {
	type step struct {
		name string
		do   func(a *linkApp)
	}
	presses := []step{
		{"a press that ends beside the link", func(a *linkApp) { a.pressAway("#b") }},
		{"a finger that scrolls", func(a *linkApp) { a.scrollFrom("#b") }},
		{"a long touch", func(a *linkApp) { a.holdTouch("#b") }},
		{"a click that the app stops", func(a *linkApp) { a.click("#stops") }},
		{"Ctrl and a click", func(a *linkApp) { a.newTab("#b", input.ModifierCtrl) }},
		{"a click, and Back", func(a *linkApp) {
			a.click("#b")
			a.shows("/b")
			a.js(`history.back()`)
			a.shows("/a")
			time.Sleep(300 * time.Millisecond)
		}},
	}
	ways := []step{
		{"a form with a redirect", func(a *linkApp) { a.click("#login button") }},
		{"a script", func(a *linkApp) { a.js(`setTimeout(()=>{location.href="/b"})`) }},
		{"the keyboard", func(a *linkApp) { a.enter("#b") }},
		{"a script while the button is down", func(a *linkApp) {
			a.items.Store(3)
			a.press("#b")
			a.items.Store(7)
			a.js(`setTimeout(()=>{location.href="/b"})`)
		}},
	}
	try := func(press, way step) {
		t.Run(press.name+", then "+way.name, func(t *testing.T) {
			a := startLinks(t)
			a.open("/a")
			a.js(`document.addEventListener("click",e=>{if(e.target.id==="stops")e.preventDefault()})`)
			press.do(a)
			a.shows("/a")
			if got := a.log.take(); !slices.Contains(got, "load GET /b early") {
				t.Fatalf("the browser fetched nothing early: %q", got)
			}
			a.items.Store(7)
			way.do(a)
			a.shows("/b")
			if got := a.first(); !strings.HasSuffix(got, " 7") || way.name == ways[0].name && got != "bob 7" {
				t.Errorf("the page shows %q: %q", got, a.log.take())
			}
		})
	}
	for _, press := range presses {
		try(press, ways[0])
	}
	for _, way := range ways[1:] {
		try(presses[0], way)
	}
}

// newTab clicks a link that opens a new tab, and gives what the tab showed first.
func (a *linkApp) newTab(selector string, keys input.Modifier) (first string) {
	a.Helper()
	at := a.finger(selector)
	a.run(chromedp.MouseClickXY(at.X, at.Y, chromedp.ButtonModifiers(keys)))
	return a.inNewTab()
}

func (a *linkApp) inNewTab() (first string) {
	a.Helper()
	for range 100 {
		time.Sleep(100 * time.Millisecond)
		tabs, err := chromedp.Targets(a.ctx)
		if err != nil {
			a.Fatal(err)
		}
		i := slices.IndexFunc(tabs, func(tab *target.Info) bool { return tab.Type == "page" && strings.HasPrefix(tab.URL, a.base+"/b") })
		if i < 0 {
			continue
		}
		b := *a
		var stop context.CancelFunc
		b.ctx, stop = chromedp.NewContext(a.ctx, chromedp.WithTargetID(tabs[i].TargetID))
		defer stop()
		b.shows("/b")
		return b.first()
	}
	a.Fatal("no new tab")
	return ""
}

// TestNewTabAfterPress: a new tab shows no page from before an action.
func TestNewTabAfterPress(t *testing.T) {
	t.Run("after an action", func(t *testing.T) {
		a := startLinks(t)
		a.open("/a")
		a.pressAway("#b")
		a.click(`button[name=add]`)
		a.waitForText("#items", "1")
		if got := a.newTab("#b", input.ModifierCtrl); got != "ann 1" {
			t.Errorf("the new tab shows %q: %q", got, a.log.take())
		}
	})
	t.Run("after Back, from a script", func(t *testing.T) {
		a := startLinks(t)
		a.open("/a")
		a.click("#b")
		a.shows("/b")
		a.js(`history.back()`)
		a.shows("/a")
		a.items.Store(7)
		a.run(chromedp.Evaluate(`void window.open("/b")`, nil, func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithUserGesture(true) }))
		if got := a.inNewTab(); got != "ann 7" {
			t.Errorf("the new tab shows %q: %q", got, a.log.take())
		}
	})
}

// TestSlowPageLoadsOnce: the click waits for the page that the browser fetches already.
func TestSlowPageLoadsOnce(t *testing.T) {
	a := startLinks(t)
	a.open("/a")
	a.click("#late")
	a.shows("/late")
	a.wantLog("load GET /late early", "mount /late q=", "mount /late q=")
}

// first gives the person and the items of the HTML that came from the server, before the client
// connected.
func (a *linkApp) first() string {
	a.Helper()
	return eval[string](a.T, a.ctx, `window.first`)
}

func (a *linkApp) waitForText(selector, text string) {
	a.Helper()
	waitFor(a.T, a.ctx, text, `document.querySelector(`+quote(selector)+`)?.textContent===`+quote(text))
}

// TestLinkAfterAction: an action that runs at the click on a link still ends, and the next page
// has the text of a save.
func TestLinkAfterAction(t *testing.T) {
	t.Run("the action ends while the button is down", func(t *testing.T) {
		eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
			a.open("/a")
			a.js(`document.querySelector("#slowAdd").click()`)
			a.press("#b")
			a.waitForText("#items", "1")
			a.mouse(input.MouseReleased, "#b")
			a.shows("/b")
			if got := a.first(); got != "ann 1" {
				t.Errorf("the page shows %q: %q", got, a.log.take())
			}
		})
	})
	t.Run("a long text", func(t *testing.T) { // the browser does not go on with such a request after the page
		eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
			a.open("/a")
			a.js(`liveTemplateClient.send({action:"slowAdd",data:{ms:400,text:"x".repeat(100000)}})`)
			a.click("#b")
			a.shows("/b")
			a.waitForItems(1)
		})
	})
	for _, button := range []string{"#slowAdd", "#longAdd"} {
		t.Run(button, func(t *testing.T) {
			eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
				a.open("/a")
				a.js(`document.querySelector(` + quote(button) + `).click()`)
				a.click("#b")
				a.shows("/b")
				a.waitForItems(1)
			})
		})
	}
	t.Run("the action of the link", func(t *testing.T) {
		eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
			a.open("/a")
			a.click("#slow")
			a.shows("/b")
			a.waitForItems(1)
		})
	})
	t.Run("a save", func(t *testing.T) {
		eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
			a.open("/a")
			a.run(chromedp.SendKeys("#note", "new text"))
			a.click("#b")
			a.shows("/b")
			if got := eval[string](t, a.ctx, `document.querySelector("#note").defaultValue`); got != "new text" {
				t.Errorf("the next page has %q: %q", got, a.log.take())
			}
		})
	})
}

func (a *linkApp) waitForItems(want int64) {
	a.Helper()
	for range 60 {
		if a.items.Load() == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	a.Errorf("the app has %d items, want %d: %q", a.items.Load(), want, a.log.take())
}

// TestPrefetchLeavesOut: the browser sends no request at the press for a link that perhaps changes
// data, that asks first, or that the client follows itself.
func TestPrefetchLeavesOut(t *testing.T) {
	a := startLinks(t)
	a.open("/a")
	for _, link := range []string{"#logout", "#SignOut", "#nofollow", "#download", "#asks", "#script", "#own", "#q2", "#part", "#button"} {
		a.pressAway(link)
		a.scrollFrom(link)
		a.holdTouch(link)
		a.shows("/a")
		time.Sleep(100 * time.Millisecond)
		if got := a.log.take(); len(got) > 0 {
			t.Errorf("%s: the server got %q", link, got)
		}
	}
	a.pressAway("#b") // the rule is there
	a.wantLog("load GET /b early", "mount /b q=")
}

func (a *linkApp) touch(kind input.TouchType, points ...*input.TouchPoint) {
	a.Helper()
	a.run(chromedp.ActionFunc(func(ctx context.Context) error { return input.DispatchTouchEvent(kind, points).Do(ctx) }))
}

func (a *linkApp) finger(selector string) *input.TouchPoint {
	a.Helper()
	at := eval[[]float64](a.T, a.ctx, `(r=>[r.x+r.width/2,r.y+r.height/2])(document.querySelector(`+quote(selector)+`).getBoundingClientRect())`)
	return &input.TouchPoint{X: at[0], Y: at[1]}
}

func (a *linkApp) scrollFrom(selector string) {
	a.Helper()
	at := a.finger(selector)
	a.touch(input.TouchStart, at)
	for range 6 {
		at.Y -= 15
		time.Sleep(20 * time.Millisecond)
		a.touch(input.TouchMove, at)
	}
	a.touch(input.TouchEnd)
	time.Sleep(200 * time.Millisecond) // the page can still move
	a.js(`window.scrollTo(0,0)`)
	time.Sleep(100 * time.Millisecond)
}

func (a *linkApp) holdTouch(selector string) {
	a.Helper()
	a.touch(input.TouchStart, a.finger(selector))
	time.Sleep(700 * time.Millisecond)
	a.touch(input.TouchCancel)
}

// TestPrefetchKeepsFlash: a page that nobody opens does not use up the flash of an action.
func TestPrefetchKeepsFlash(t *testing.T) {
	a := startLinks(t, lt.WithWebSocketDisabled())
	a.open("/a")
	a.js(`document.cookie="lvt-flash=done=Deleted;path=/"`)
	a.pressAway("#b")
	a.run(chromedp.Navigate(a.base + "/c"))
	a.shows("/c")
	if got := a.text("output"); got != "Deleted" {
		t.Errorf("the flash is %q, the server got %q", got, a.log.take())
	}
	a.js(`document.cookie="lvt-flash=done=Again;path=/"`)
	a.click("#b")
	a.shows("/b")
	if got := a.text("output"); got != "Again" {
		t.Errorf("after a click, the flash is %q, the server got %q", got, a.log.take())
	}
	a.click("#b")
	a.shows("/b")
}

// TestPrefetchSetsNoFlash: the message of a redirect that nobody asked for does not show.
func TestPrefetchSetsNoFlash(t *testing.T) {
	a := startLinks(t, lt.WithWebSocketDisabled())
	a.open("/a")
	a.pressAway("#private")
	a.wantLog("load GET /private early", "mount /private q=")
	a.enter("#b")
	a.shows("/b")
	if got := a.text("output"); got != "" {
		t.Errorf("nobody opened the page, but its flash is %q: %q", got, a.log.take())
	}
	a.click("#private")
	a.shows("/b")
	if got := a.text("output"); got != "Please sign in" {
		t.Errorf("after a click, the flash is %q: %q", got, a.log.take())
	}
}

// TestBackAfterSignOut: a page that the browser kept shows nothing of the person who signed out.
func TestBackAfterSignOut(t *testing.T) {
	for name, leave := range map[string]func(a *linkApp){
		"in this tab": func(a *linkApp) { a.click("#leave"); a.waitForText("#who", "nobody") },
		"with a form": func(a *linkApp) { a.click("#out button"); a.waitForText("#who", "nobody") },
		"in a second tab": func(a *linkApp) {
			a.inSecondTab(func(b *linkApp) { b.click("#leave"); b.waitForText("#who", "nobody") })
		},
	} {
		t.Run(name, func(t *testing.T) {
			eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
				a.open("/a")
				a.js(`localStorage.kept="yes";sessionStorage.start=history.length`)
				a.run(chromedp.SendKeys("#typed", "of ann"))
				a.click("#b")
				a.shows("/b")
				leave(a)
				a.js(`history.go(` + strconv.Itoa(eval[int](t, a.ctx, `sessionStorage.start-history.length`)) + `)`) // a form adds an entry
				a.shows("/a")
				a.waitForText("#who", "nobody")
				if got := eval[string](t, a.ctx, `document.querySelector("#typed").value+localStorage.kept`); got != "yes" {
					t.Errorf("Back shows %q", got)
				}
			})
		})
	}
}

// TestPrefetchWithPolicy: a Content Security Policy can stop the rule. The link still works.
func TestPrefetchWithPolicy(t *testing.T) {
	a := startLinks(t)
	for policy, how := range map[string]string{"script-src 'nonce-n1'": " early", "default-src 'self'; style-src 'unsafe-inline'": ""} {
		a.policy.Store(policy)
		a.open("/a")
		a.click("#b")
		a.shows("/b")
		a.wantLog("load GET /b"+how, "mount /b q=", "mount /b q=")
	}
}

// TestLinkToOwnAddress: a link to the address of the page runs Mount again, and the history gets no
// new entry. A link to a part of the page does not run it.
func TestLinkToOwnAddress(t *testing.T) {
	eachWay(t, func(t *testing.T, a *linkApp, hasSocket bool) {
		a.open("/b")
		a.open("/a?q=2")
		a.items.Store(7)
		a.click("#own")
		a.waitForText("#items", "7")
		waitFor(t, a.ctx, "the client", linkReady)
		if hasSocket {
			a.wantLog("mount /a q=2")
		} else {
			a.wantLog("load GET /a?q=2", "mount /a q=2", "mount /a q=2")
		}
		a.click("#button")
		a.wantLog()
		a.click("#part")
		a.wantLog()
		if got := eval[string](t, a.ctx, `location.hash`); got != "#items" {
			t.Errorf("the address ends with %q", got)
		}
		a.js(`history.back()`)
		time.Sleep(300 * time.Millisecond)
		a.wantLog()
		a.js(`history.back()`)
		a.shows("/b")
	})
}

// TestAppStopsLink: a script of the page can stop a link, also with a listener that it adds later.
func TestAppStopsLink(t *testing.T) {
	eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
		a.open("/a")
		a.js(`document.addEventListener("click",e=>{if(e.target.matches("#stopped,#q2"))e.preventDefault()})`)
		a.click("#stopped")
		a.click("#q2")
		a.wantLog("load GET /d early", "mount /d q=")
		if got := eval[string](t, a.ctx, `location.pathname+location.search`); got != "/a" {
			t.Errorf("the address is %s", got)
		}
	})
}
