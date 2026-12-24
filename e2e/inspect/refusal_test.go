package inspect

import (
	"context"
	"testing"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	lt "github.com/livetemplate/livetemplate"
)

type noteState struct {
	Note, News string
	Bad        bool
}

type noteCtrl struct{ news chan string }

func (noteCtrl) Break(s noteState, _ *lt.Context) (noteState, error) {
	s.Bad = true
	return s, nil
}

// Feed starts a stream. Each event of it is a push.
func (c noteCtrl) Feed(s noteState, ctx *lt.Context) (noteState, error) {
	lt.Stream(ctx, "news", func(context.Context) (<-chan string, error) { return c.news, nil },
		func(s noteState, news string) (noteState, error) {
			s.News = news
			return s, nil
		})
	s.News = "feed"
	return s, nil
}

func (noteCtrl) Save(s noteState, ctx *lt.Context) (noteState, error) {
	s.Note = ctx.GetString("note")
	return s, nil
}

const notePage = `<!DOCTYPE html><html><head><title>N</title></head><body>
<p>{{.Note}}</p><i>{{.News}}</i>{{if .Bad}}{{index "" 5}}{{end}}
<form method="post"><fieldset><input name="note"><button name="break">Break</button><button name="save">Save</button></fieldset></form>
<script>window.events=[];for(const t of ["done","success","error"])document.addEventListener("lvt:"+t,e=>events.push(t+" "+Object.keys(e.detail.errors)),true)</script>
<script src="/client.js"></script></body></html>`

const (
	formOpen  = `!document.querySelector("form").hasAttribute("aria-busy")&&!document.querySelector("fieldset").disabled`
	formWaits = `document.querySelector("form").getAttribute("aria-busy")==="true"&&document.querySelector("fieldset").disabled`
	noteText  = `document.querySelector("input").value`
	appEvents = `events.join(", ")`
)

// TestWaitingFormInChrome: a form that gets no good reply opens and keeps the typed
// text, and the app hears of it. A push does not open it.
func TestWaitingFormInChrome(t *testing.T) {
	bundle := clientBundle(t)
	ctx, _ := startTab(t, func() string { return "the server runs in the test" })
	run := func(t *testing.T, actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	open := func(t *testing.T, c noteCtrl, opts ...lt.Option) {
		t.Helper()
		run(t, chromedp.Navigate(serveApp(t, bundle, notePage, c, &noteState{}, opts...)), chromedp.WaitVisible("button[name=save]"))
		waitFor(t, ctx, "the client", `!!window.liveTemplateClient&&liveTemplateClient.isReady()`)
	}
	feed := func(t *testing.T) {
		t.Helper()
		run(t, chromedp.Evaluate(`liveTemplateClient.send({action:"feed"})`, nil))
		waitFor(t, ctx, "the stream", `document.querySelector("i").textContent==="feed"`)
	}
	submit := func(t *testing.T, button string) {
		t.Helper()
		run(t, chromedp.SendKeys("input", "typed"), chromedp.Click("button[name="+button+"]"))
	}
	wantRefused := func(t *testing.T, events string) {
		t.Helper()
		waitFor(t, ctx, "the open form", formOpen+`&&events.length>0`)
		if text, got := eval[string](t, ctx, noteText), eval[string](t, ctx, appEvents); text != "typed" || got != events {
			t.Errorf("the form has the text %q and the app got %q, want %q", text, got, events)
		}
	}

	t.Run("template error", func(t *testing.T) {
		open(t, noteCtrl{})
		submit(t, "break")
		wantRefused(t, "done _general, error _general")
	})
	t.Run("rate limit", func(t *testing.T) {
		open(t, noteCtrl{}, lt.WithMessageRateLimit(0.001, 1))
		feed(t)
		submit(t, "save")
		wantRefused(t, "done _rate_limit, error _rate_limit")
	})
	t.Run("status 500", func(t *testing.T) {
		open(t, noteCtrl{}, lt.WithWebSocketDisabled())
		submit(t, "break")
		wantRefused(t, "done _general, error _general")
	})
	t.Run("network failure", func(t *testing.T) {
		open(t, noteCtrl{}, lt.WithWebSocketDisabled())
		run(t, network.EmulateNetworkConditions(true, 0, -1, -1))
		defer func() { _ = chromedp.Run(ctx, network.EmulateNetworkConditions(false, 0, -1, -1)) }()
		submit(t, "save")
		wantRefused(t, "done _general, error _general")
	})
	t.Run("push first", func(t *testing.T) {
		c := noteCtrl{news: make(chan string, 1)}
		open(t, c)
		feed(t)
		run(t, chromedp.Evaluate(`window.send=WebSocket.prototype.send;WebSocket.prototype.send=function(m){window.held=()=>send.call(this,m)};0`, nil))
		submit(t, "save")
		waitFor(t, ctx, "the message of the form", `!!window.held`)
		c.news <- "news"
		waitFor(t, ctx, "the push", `document.querySelector("i").textContent==="news"`)
		if !eval[bool](t, ctx, formWaits) || eval[string](t, ctx, noteText) != "typed" || eval[string](t, ctx, appEvents) != "" {
			t.Error("the push opened the form")
		}

		run(t, chromedp.Evaluate(`WebSocket.prototype.send=send;held()`, nil))
		waitFor(t, ctx, "the reply", `document.querySelector("p").textContent==="typed"&&`+formOpen)
		if text, got := eval[string](t, ctx, noteText), eval[string](t, ctx, appEvents); text != "" || got != "done , success " {
			t.Errorf("after the reply, the form has the text %q and the app got %q", text, got)
		}
	})
}
