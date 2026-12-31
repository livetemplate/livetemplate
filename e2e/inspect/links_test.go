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
	"github.com/chromedp/cdproto/security"
	"github.com/chromedp/chromedp"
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
	if s.Path == "/late" {
		time.Sleep(1500 * time.Millisecond)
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
<div><a id="stopped" href="/d">c</a> <a id="late" href="/late">l</a></div><div><a id="slow" lvt-on:click="slowAdd" data-ms="400" href="/b">slow</a></div>
<button name="add">Add</button><button id="slowAdd" name="slowAdd" data-ms="400">Slow</button><button id="longAdd" name="slowAdd" data-ms="1500">Long</button><button id="leave" name="leave">Leave</button>
<form id="out" method="post" lvt-form:no-intercept><button name="leave">Leave</button></form>
<form><input id="typed"></form><form><input id="note" name="note" value="{{.Note}}"></form>
<form id="login" method="post" action="/login" lvt-form:no-intercept><button>Log in</button></form>
<div style="height:3000px"></div><script>window.first=who.textContent+" "+items.textContent</script><script src="/client.js"></script></body></html>`

// linkApp is the app of a test, and a tab that shows it.
type linkApp struct {
	*testing.T
	ctx   context.Context
	base  string
	log   *requestLog
	items *atomic.Int64
}

// startLinks has a server with TLS, because the browser says only to such an address that the user
// clicked, and it loads a page early only from there.
func startLinks(t *testing.T, opts ...lt.Option) *linkApp {
	t.Helper()
	a := &linkApp{T: t, log: &requestLog{}, items: new(atomic.Int64)}
	tmpl := lt.Must(lt.New("links", append(opts, lt.WithParseText(linkPage))...))
	app := linkCtrl{a.log, a.items, new(atomic.Value), new(atomic.Value)}
	app.who.Store("ann")
	app.note.Store("")
	page := tmpl.Handle(app, lt.AsState(&linkState{}))
	mux := http.NewServeMux()
	serveClient(mux, clientBundle(t))
	mux.HandleFunc("/favicon.ico", http.NotFound)
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) { // of the app
		app.who.Store("bob")
		http.Redirect(w, r, "/b", http.StatusSeeOther)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			a.log.add(strings.TrimSpace("load " + r.Method + " " + r.URL.RequestURI() + " " + r.Header.Get("Sec-Purpose")))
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

// TestLinkLoadsAtClick: the browser asks for the page of a link at the click, and not before. So
// the page is of the person who clicks, and has the newest data.
func TestLinkLoadsAtClick(t *testing.T) {
	eachWay(t, func(t *testing.T, a *linkApp, _ bool) {
		a.open("/a")
		for name, press := range map[string]func(string){"beside the link": a.pressAway, "a scroll": a.scrollFrom, "a long touch": a.holdTouch} {
			press("#b")
			a.shows("/a")
			time.Sleep(200 * time.Millisecond)
			if got := a.log.take(); len(got) > 0 {
				t.Errorf("%s: the server got %q", name, got)
			}
		}
		a.press("#b")
		a.wantLog()
		a.items.Store(7)
		a.mouse(input.MouseReleased, "#b")
		a.shows("/b")
		if got := a.first(); got != "ann 7" {
			t.Errorf("the page shows %q", got)
		}
		a.wantLog("load GET /b", "mount /b q=", "mount /b q=") // the client connects, or asks for the data

		a.js(`history.back()`)
		a.shows("/a")
		a.press("#b")
		a.items.Store(8)
		a.js(`document.querySelector("#login").requestSubmit()`) // before the click ends
		a.shows("/b")
		if got := a.first(); got != "bob 8" {
			t.Errorf("after a sign-in, the page shows %q: %q", got, a.log.take())
		}
	})
	t.Run("slow", func(t *testing.T) {
		a := startLinks(t)
		a.open("/a")
		a.click("#late")
		a.shows("/late")
		a.wantLog("load GET /late", "mount /late q=", "mount /late q=")
	})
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

// TestPrefetchOfApp: an app can tell the browser to load pages early, with a rule of its own. A page
// that waits for a flash loads at the click, so the flash shows one time and on the opened page.
func TestPrefetchOfApp(t *testing.T) {
	for _, kind := range []string{"prefetch", "prerender"} {
		t.Run(kind, func(t *testing.T) {
			a := startLinks(t, lt.WithWebSocketDisabled())
			early := map[string]string{"prefetch": "prefetch", "prerender": "prefetch;prerender"}[kind]
			load := func(path string) {
				t.Helper()
				a.js(`{const s=document.createElement("script");s.type="speculationrules";s.textContent=JSON.stringify({` + kind + `:[{urls:["` + path + `"],eagerness:"immediate"}]});document.head.append(s)}`)
				time.Sleep(700 * time.Millisecond)
				if got := a.log.take(); !slices.Contains(got, "load GET "+path+" "+early) {
					t.Fatalf("the browser did not load %s early: %q", path, got)
				}
			}
			a.open("/a")
			a.js(`document.cookie="lvt-flash=done=Deleted;path=/"`)
			load("/b")
			a.click("#b")
			a.shows("/b")
			if got := a.text("output"); got != "Deleted" {
				t.Errorf("the flash is %q: %q", got, a.log.take())
			}
			a.open("/a")
			if got := a.text("output"); got != "" {
				t.Errorf("the flash shows again: %q", got)
			}
			load("/b")
			a.click("#b")
			a.shows("/b")
			for _, line := range a.log.take() {
				if strings.HasPrefix(line, "load ") {
					t.Errorf("the browser does not use the page that it has: %q", line)
				}
			}
		})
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
		a.wantLog()
		if got := eval[string](t, a.ctx, `location.pathname+location.search`); got != "/a" {
			t.Errorf("the address is %s", got)
		}
	})
}
