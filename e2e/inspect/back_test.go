package inspect

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type backState struct{ Q, Who, Opened string }

// backCtrl reads the query as many apps do: a field changes only if the address has its parameter.
type backCtrl struct {
	log   *requestLog
	buys  *atomic.Int64
	pause time.Duration // of Mount
}

func (c backCtrl) Mount(s backState, ctx *lt.Context) (backState, error) {
	if strings.HasSuffix(ctx.ConnectRequest().URL.Path, "/private") {
		ctx.SetFlash("done", "Please sign in")
		return s, ctx.Redirect("/other", http.StatusSeeOther)
	}
	if ctx.IsInitialMount() {
		time.Sleep(c.pause)
	}
	if ctx.Has("q") {
		s.Q = ctx.GetString("q")
	}
	s.Who = ctx.UserID()
	return s, nil
}

// Filter goes to a new query of the page. Without a WebSocket, the client then adds the address to
// the history, as a link does with one.
func (backCtrl) Filter(s backState, ctx *lt.Context) (backState, error) {
	return s, ctx.Redirect("/page?q="+ctx.GetString("q"), http.StatusSeeOther)
}

func (backCtrl) Open(s backState, _ *lt.Context) (backState, error) {
	s.Opened = "opened"
	return s, nil
}

func (c backCtrl) Change(s backState, _ *lt.Context) (backState, error) {
	time.Sleep(300 * time.Millisecond)
	c.log.add("saved")
	return s, nil
}

// Buy answers a form that the browser sends itself with a page, and not with a redirect.
func (c backCtrl) Buy(s backState, _ *lt.Context) (backState, error) {
	c.buys.Add(1)
	return s, lt.NewFieldError("card", errors.New("no card"))
}

const backPage = `<!DOCTYPE html><html><head><title>B</title></head><body style="margin:0">
<h1>{{.lvt.Flash "done"}}</h1><p id="shown">[{{.Q}}] {{.Who}} {{.Opened}}</p>
<div><a id="q1" href="?q=1">1</a></div><div><a id="q2" href="?q=2">2</a></div><div><a id="q3" href="?q=3">3</a></div><div><a id="part" href="#sec">part</a></div>
<div><a id="all" href="?">all</a></div><div><a id="nothing" href="/nothing">n</a></div>
<div><a id="private" href="/private">p</a></div><div><a id="other" href="/other">o</a></div>
<button name="open">Open</button><form><input id="note" name="note"></form>
<form id="buy" method="post" lvt-form:no-intercept><button name="buy">Buy</button></form>
<div style="height:3000px"></div><p id="sec">sec</p><div style="height:3000px"></div><script>const before=new URLSearchParams(location.search).get("before");if(before)history[before]({n:1},"","/page?q=1#sec")</script>
<script src="/client.js"></script></body></html>`

func startBack(t *testing.T, c backCtrl, opts ...lt.Option) *linkApp {
	t.Helper()
	a := &linkApp{T: t, log: c.log}
	auth := lt.NewCookieAuthenticator("tok", func(_ context.Context, token string) (string, error) { return token, nil })
	page := lt.Must(lt.New("back", append(opts, lt.WithParseText(backPage), lt.WithAuthenticator(auth))...)).Handle(c, lt.AsState(&backState{}))
	mux := http.NewServeMux()
	serveClient(mux, clientBundle(t))
	mux.HandleFunc("/favicon.ico", http.NotFound)
	mux.HandleFunc("/nothing", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			c.log.add(strings.TrimSpace("load " + r.Method + " " + r.URL.RequestURI() + " " + r.Header.Get("Sec-Purpose")))
		}
		page.ServeHTTP(w, r)
	})
	a.start(mux)
	a.signIn("ann")
	return a
}

func (a *linkApp) signIn(who string) {
	a.Helper()
	a.run(chromedp.ActionFunc(func(ctx context.Context) error {
		return network.SetCookie("tok", who).WithURL(a.base).WithHTTPOnly(true).Do(ctx)
	}))
}

// eachBack runs a test with a WebSocket and without one. toQuery goes to a query of the open page.
func eachBack(t *testing.T, c backCtrl, test func(t *testing.T, a *linkApp, toQuery func(q string))) {
	t.Helper()
	for name, opts := range map[string][]lt.Option{"socket": nil, "http": {lt.WithWebSocketDisabled()}} {
		t.Run(name, func(t *testing.T) {
			c := c
			c.log, c.buys = &requestLog{}, new(atomic.Int64)
			a := startBack(t, c, opts...)
			test(t, a, func(q string) {
				t.Helper()
				if name == "socket" {
					a.js(`document.querySelector("#q` + q + `").click()`)
				} else {
					a.js(`liveTemplateClient.send({action:"filter",data:{q:"` + q + `"}})`)
				}
				waitFor(t, a.ctx, "the query "+q, `location.search==="?q=`+q+`"&&document.querySelector("#shown").textContent.startsWith("[`+q+`]")`)
				if !eval[bool](t, a.ctx, `window.same===undefined||window.same`) {
					t.Error("the page is a new one")
				}
			})
		})
	}
}

// wantPage waits for the address and the text of the page, and looks again if both stay.
func (a *linkApp) wantPage(address, shown string) {
	a.Helper()
	js := `location.pathname+location.search+location.hash+" "+document.querySelector("#shown").textContent.trim()`
	want := address + " " + shown
	for range 40 {
		var got string
		if chromedp.Run(a.ctx, chromedp.Evaluate(js, &got)) == nil && got == want {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(700 * time.Millisecond)
	if got := eval[string](a.T, a.ctx, js); got != want {
		a.Errorf("the page is %q, want %q: %q", got, want, a.log.take())
	}
}

// TestBackToOtherQuery: Back and Forward to an address with a different query load the page. So it
// is the same as after a reload: a filter that the address does not have is gone.
func TestBackToOtherQuery(t *testing.T) {
	t.Run("the query", func(t *testing.T) {
		eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, toQuery func(string)) {
			a.open("/page")
			toQuery("1")
			toQuery("2")
			a.js(`history.back()`)
			a.wantPage("/page?q=1", "[1] ann")
			a.js(`history.back()`)
			a.wantPage("/page", "[] ann")
			a.js(`history.go(2)`)
			a.wantPage("/page?q=2", "[2] ann")
		})
	})
	t.Run("a different user", func(t *testing.T) {
		eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, toQuery func(string)) {
			a.open("/page")
			toQuery("1")
			a.signIn("bob")
			a.js(`history.back()`)
			a.wantPage("/page", "[] bob")
		})
	})
	t.Run("a lost connection keeps the hash", func(t *testing.T) {
		eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, toQuery func(string)) {
			a.open("/page?q=1#sec")
			toQuery("2")
			a.js(`scrollTo(0,0);liveTemplateClient.ws?.close();history.back()`)
			a.wantPage("/page?q=1#sec", "[1] ann")
			if !eval[bool](t, a.ctx, `scrollY>1000`) {
				t.Error("Back does not show the part")
			}
		})
	})
	t.Run("the place", func(t *testing.T) {
		eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, toQuery func(string)) {
			a.open("/page")
			a.js(`scrollTo(0,900)`)
			toQuery("1")
			a.js(`scrollTo(0,40)`)
			time.Sleep(200 * time.Millisecond)
			a.js(`history.back()`)
			a.wantPage("/page", "[] ann")
			if got := eval[int](t, a.ctx, `Math.round(scrollY)`); got != 900 {
				t.Errorf("Back shows the page at %d", got)
			}
		})
	})
	t.Run("two times fast", func(t *testing.T) {
		eachBack(t, backCtrl{pause: 400 * time.Millisecond}, func(t *testing.T, a *linkApp, toQuery func(string)) {
			for _, wait := range []string{"20", "60", "250"} {
				a.open("/page")
				a.js(`window.same=true`)
				toQuery("1")
				toQuery("2")
				a.js(`history.back();setTimeout(()=>history.back(),` + wait + `)`)
				a.wantPage("/page", "[] ann")
				a.js(`history.go(2);setTimeout(()=>history.back(),` + wait + `)`)
				a.wantPage("/page?q=1", "[1] ann")
				a.open("/page?q=3")
				a.js(`document.querySelector("#part").click()`)
				toQuery("2")
				a.js(`history.back();setTimeout(()=>history.back(),` + wait + `)`) // the second step changes only the hash
				a.wantPage("/page?q=3", "[3] ann")
				toQuery("1")
				a.js(`history.back();setTimeout(()=>history.forward(),` + wait + `)`)
				a.wantPage("/page?q=1", "[1] ann")
			}
		})
	})
}

// TestBackSendsNoForm: the page is the answer to a form that the browser sent. Back to it must not
// send the form again.
func TestBackSendsNoForm(t *testing.T) {
	c := backCtrl{}
	eachBack(t, c, func(t *testing.T, a *linkApp, toQuery func(string)) {
		a.open("/page")
		a.js(`document.querySelector("#buy button").click()`)
		time.Sleep(700 * time.Millisecond)
		waitFor(t, a.ctx, "the client", linkReady)
		toQuery("1")
		a.log.take()
		a.js(`history.back()`)
		a.wantPage("/page", "[] ann")
		for _, line := range a.log.take() {
			if strings.HasPrefix(line, "load POST") {
				t.Errorf("Back sent the form again: %s", line)
			}
		}
	})
}

// buy sends the form at an address, as the browser does it, and waits for the page with the answer.
func (a *linkApp) buy(address string) {
	a.Helper()
	a.open("/page")
	a.js(`window.old=true;document.querySelector("#buy").action="` + address + `";document.querySelector("#buy button").click()`)
	waitFor(a.T, a.ctx, "the answer to the form", `!window.old&&`+linkReady)
	time.Sleep(200 * time.Millisecond)
}

// wantOneForm looks if the browser sent the form more than one time since buy.
func (a *linkApp) wantOneForm() {
	a.Helper()
	posts := 0
	lines := a.log.take()
	for _, line := range lines {
		if strings.HasPrefix(line, "load POST") {
			posts++
		}
	}
	if posts != 1 {
		a.Errorf("the server got the form %d times: %q", posts, lines)
	}
}

// TestBackToFormAnswer: the page is the answer to a form that the browser sent. Back from a different
// page shows it, without a question of the browser, and the server gets the form one time.
func TestBackToFormAnswer(t *testing.T) {
	eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, _ func(string)) {
		for _, tc := range []struct{ name, address, want, state string }{
			{"as it is", "/page", "/page", "null"},
			{"a script replaced the address", "/page?before=replaceState", "/page?q=1#sec", `{"n":1}`},
			{"a script added an address", "/page?before=pushState", "/page?q=1#sec", `{"n":1}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				a := *a
				a.T = t
				a.buy(tc.address)
				const at = `location.pathname+location.search+location.hash+" "+JSON.stringify(history.state)`
				want := tc.want + " " + tc.state
				if got := eval[string](t, a.ctx, at); got != want {
					t.Errorf("the entry is %q, want %q", got, want)
				}
				a.js(`document.querySelector("#other").click()`)
				waitFor(t, a.ctx, "the other page", `location.pathname==="/other"&&`+linkReady)
				a.js(`history.back()`)
				waitFor(t, a.ctx, "the page before", `location.pathname==="/page"&&`+linkReady)
				if got := eval[string](t, a.ctx, at); got != want {
					t.Errorf("Back shows the entry %q, want %q", got, want)
				}
				if tc.address == "/page?before=pushState" { // the answer is one step more back
					a.js(`history.back()`)
					time.Sleep(time.Second)
				}
				a.wantOneForm()
			})
		}
	})
}

// TestEntryKeepsItsState: the client changes the entry of a page when it starts. The state that a
// script put there with the Navigation API stays, also after a second reload. If a script replaced
// History.prototype.replaceState and fails in it, Back still loads the page of a different query.
func TestEntryKeepsItsState(t *testing.T) {
	eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, toQuery func(string)) {
		a.open("/page?q=1")
		a.js(`navigation.updateCurrentEntry({state:{draft:"text"}})`)
		for range 2 {
			a.js(`window.old=true;location.reload()`)
			waitFor(t, a.ctx, "the page after the reload", `!window.old&&`+linkReady)
			if got := eval[string](t, a.ctx, `JSON.stringify(navigation.currentEntry.getState())`); got != `{"draft":"text"}` {
				t.Errorf("the state after a reload is %s", got)
			}
		}

		var id page.ScriptIdentifier
		a.run(chromedp.ActionFunc(func(ctx context.Context) (err error) {
			id, err = page.AddScriptToEvaluateOnNewDocument(`History.prototype.replaceState=()=>{throw new Error("script")}`).Do(ctx)
			return err
		}))
		a.open("/page?q=1")
		toQuery("2")
		a.js(`history.back()`)
		a.wantPage("/page?q=1", "[1] ann")
		a.run(page.RemoveScriptToEvaluateOnNewDocument(id))
	})
}

// TestPartAfterLinkToAll: a link to "?" can leave the address as it is. A link to a part of the page
// then loads nothing, so the typed text stays, and the browser sends no form again.
func TestPartAfterLinkToAll(t *testing.T) {
	c := backCtrl{log: &requestLog{}, buys: new(atomic.Int64)}
	a := startBack(t, c)
	for name, open := range map[string]func(){
		"a page":               func() { a.open("/page") },
		"the answer to a form": func() { a.buy("/page") },
	} {
		open()
		a.log.take()
		a.js(`window.same=true;document.querySelector("#all").click()`)
		time.Sleep(200 * time.Millisecond)
		a.js(`document.querySelector("#note").value="text";document.querySelector("#part").click()`)
		time.Sleep(time.Second)
		if got := eval[string](t, a.ctx, `[window.same,location.hash,document.querySelector("#note").value].join()`); got != "true,#sec,text" {
			t.Errorf("%s: %s", name, got)
		}
		if got := a.log.take(); len(got) > 0 && got[0] != "saved" {
			t.Errorf("%s: the server got %q", name, got)
		}
	}
}

// TestBackBehindStoppedLoad: Back waits for a save, and a link stops its load. So the page has the
// address of a different state. If the browser shows this page again later, it loads. headless-shell
// keeps no page, so the test sends the event.
func TestBackBehindStoppedLoad(t *testing.T) {
	const shown = `window.dispatchEvent(new PageTransitionEvent("pageshow",{persisted:true}))`
	eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, toQuery func(string)) {
		a.open("/page?q=1")
		toQuery("2")
		a.run(chromedp.SendKeys("#note", "text"))
		a.js(`history.back();setTimeout(()=>document.querySelector("#nothing").click(),50)`)
		a.wantPage("/page?q=1", "[2] ann")
		a.js(shown)
		a.wantPage("/page?q=1", "[1] ann")

		// A script of the app can write its own address. This page is no old one.
		a.js(`window.same=true;history.pushState(null,"","?q=1&box=1");` + shown)
		a.wantPage("/page?q=1&box=1", "[1] ann")
		if !eval[bool](t, a.ctx, `window.same===true`) {
			t.Error("the page loaded again")
		}
	})
}

// TestBackInOpenPage: a step in the history that keeps the query keeps the page, also if the app or
// the client changed the address.
func TestBackInOpenPage(t *testing.T) {
	eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, toQuery func(string)) {
		for name, change := range map[string]string{
			"a hash":                    `document.querySelector("#part").click()`,
			"an entry of the app":       `history.pushState({n:1},"","?q=1&box=1")`,
			"an entry with the address": `history.pushState({n:1},"")`,
		} {
			for _, address := range []string{"/page?q=1", "/page?q=1&success=Saved"} {
				a.open(address)
				address = eval[string](t, a.ctx, `location.pathname+location.search`) // the client can take the flash out
				a.js(`document.querySelector("[name=open]").click();window.same=true`)
				a.wantPage(address, "[1] ann opened")
				a.js(change)
				time.Sleep(200 * time.Millisecond)
				a.js(`history.back()`)
				a.wantPage(address, "[1] ann opened")
				if !eval[bool](t, a.ctx, `window.same===true`) {
					t.Errorf("%s, %s: Back loaded the page", name, address)
				}
			}
		}
	})
}

// TestBackAfterSave: Back waits for the answer to a save, but at most 1 second.
func TestBackAfterSave(t *testing.T) {
	eachBack(t, backCtrl{}, func(t *testing.T, a *linkApp, toQuery func(string)) {
		a.open("/page")
		toQuery("1")
		a.log.take()
		a.run(chromedp.SendKeys("#note", "text"))
		a.js(`history.back()`)
		a.wantPage("/page", "[] ann")
		if got := a.log.take(); !slices.Equal(got, []string{"saved", "load GET /page"}) {
			t.Errorf("the server got %q", got)
		}
	})
}
