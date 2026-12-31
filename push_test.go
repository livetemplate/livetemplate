package livetemplate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type hubState struct{ N int }

type hubController struct{}

func (c *hubController) Point(s hubState, ctx *Context) (hubState, error) {
	s.N++
	ctx.WithUserID("ann").Push("sales", "points", map[string]int{"n": s.N}) // a copy of ctx
	ctx.Push("sales", "drawn", nil)
	return s, nil
}

func (c *hubController) Only(s hubState, ctx *Context) (hubState, error) {
	ctx.Push("sales", "ping", "</script>")
	return s, nil
}

func (c *hubController) Wrong(s hubState, ctx *Context) (hubState, error) {
	cycle := map[string]any{}
	cycle["self"] = cycle
	ctx.Push("sales", "a", func() {})
	ctx.Push("sales", "b", math.NaN())
	ctx.Push("sales", "c", cycle)
	ctx.Push("sales", "d", 5)
	return s, nil
}

func (c *hubController) Work(s hubState, ctx *Context) (hubState, error) {
	ctx.Push("sales", "start", 0)
	Async(ctx, func(context.Context) (int, error) {
		ctx.Push("sales", "work", 1) // in the goroutine of the work
		return 2, nil
	}, func(s hubState, n int, _ error) (hubState, error) {
		ctx.Push("sales", "result", n)
		return s, nil
	})
	return s, nil
}

func (c *hubController) WorkAway(s hubState, ctx *Context) (hubState, error) {
	Async(ctx, func(context.Context) (int, error) { return 2, nil }, func(s hubState, _ int, _ error) (hubState, error) {
		return s, ctx.Redirect("/report", http.StatusSeeOther)
	})
	return s, nil
}

func (c *hubController) Away(s hubState, ctx *Context) (hubState, error) {
	ctx.Push("sales", "points", 1)
	return s, ctx.Redirect("/next", http.StatusSeeOther)
}

func (c *hubController) Own(s hubState, ctx *Context) (hubState, error) {
	ctx.Push("sales", "points", 1)
	return s, ctx.Redirect("?a=1", http.StatusSeeOther)
}

func (c *hubController) Fail(s hubState, ctx *Context) (hubState, error) {
	ctx.Push("sales", "points", 1)
	return s, errors.New("no")
}

func (c *hubController) OnUpload(p *UploadPart, ctx *Context) error {
	ctx.Push("sales", "file", 1)
	return nil
}

func newHubWorld(t *testing.T) *browserPage {
	t.Helper()
	t.Chdir(t.TempDir())
	srv, _, _ := setupTopicServerH(t, &hubController{}, AsState(&hubState{}), `<p id="sales">{{.N}}</p>`, WithAuthenticator(headerGroupAuth{}),
		WithUpload("doc", UploadConfig{MaxFileSize: 1000, Mode: UploadModeProxied}))
	return loadPageOf(t, srv, "/", "g1")
}

func pushOf(message map[string]any) string {
	b, _ := json.Marshal(message["push"])
	return string(b)
}

// An event goes out one time, with the update of its method, and only to the tab of the method.
func TestPushOnce(t *testing.T) {
	p := newHubWorld(t)
	other := loadPageOf(t, p.srv, "/", "g1").connect(t, "/")
	ws := p.connect(t, "/")
	const points = `[{"data":{"n":%d},"event":"points","to":"sales"},{"event":"drawn","to":"sales"}]`
	for n := range 2 {
		ws.send(t, "point", nil)
		if got, want := pushOf(ws.update(t)), fmt.Sprintf(points, n+1); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	ws.send(t, "only", nil) // the page does not change
	if got := pushOf(ws.update(t)); got != `[{"data":"\u003c/script\u003e","event":"ping","to":"sales"}]` {
		t.Errorf("an event without a change: %s", got)
	}
	ws.send(t, actionFull, nil)
	if got := pushOf(ws.update(t)); got != "null" {
		t.Errorf("the full page repeats an event: %s", got)
	}
	ws.send(t, "work", nil)
	// The event of the goroutine comes with the reply or with the result.
	reply, result := pushOf(ws.update(t)), pushOf(ws.update(t))
	const all = `[{"data":0,"event":"start","to":"sales"},{"data":1,"event":"work","to":"sales"},{"data":2,"event":"result","to":"sales"}]`
	if got := strings.Replace(reply+result, "][", ",", 1); got != all {
		t.Errorf("the reply and the result: %s", got)
	}
	ws.send(t, "own", nil)
	if update := ws.update(t); pushOf(update) != `[{"data":1,"event":"points","to":"sales"}]` || update["address"] != "?a=1" {
		t.Errorf("a redirect to the own page: %s", asText(update))
	}
	other.expectNothing(t, "a different tab")

	for _, how := range []string{"without a WebSocket", "with a WebSocket"} {
		if how == "without a WebSocket" {
			p.token = ""
		} else {
			p = newHubWorld(t)
			ws = p.connect(t, "/")
		}
		got := p.sendForm(t, 1, "point")
		wantIn(t, how, got.body, `"push":[{"to":"sales","event":"points","data":{"n":1}},{"to":"sales","event":"drawn"}]`)
	}
	place := ws.next(t, "the result of the form")
	for place["type"] == "upload_progress" { // the page has an upload field
		place = ws.next(t, "the result of the form")
	}
	if place["answers"] != 1.0 || place["changes"] != nil {
		t.Errorf("a later message does not wait for the event: %s", asText(place))
	}
	own := p.sendForm(t, 2, "own").body
	wantIn(t, "a redirect to the own page over HTTP", own, `"push":[{"to":"sales","event":"points","data":1}]`, `"address":"/?a=1"`)
}

// Without a WebSocket, the answer has the events of an Async, or its redirect.
func TestAsyncRedirectOverHTTP(t *testing.T) {
	p := newHubWorld(t)
	wantIn(t, "the events", p.sendForm(t, 1, "work").body, `{"to":"sales","event":"result","data":2}]`)
	wantIn(t, "the redirect", p.sendForm(t, 2, "workAway").body, `{"location":"/report","done":true`)
}

// No update shows what the guard of an upload asks for.
func TestPushOfAnUploadGuard(t *testing.T) {
	t.Chdir(t.TempDir())
	guard := func(ctx *Context) error { ctx.Push("sales", "guard", 1); return nil }
	tmpl := Must(New("page", WithParseText(`<p>{{.N}}</p>`), WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}})))
	srv := httptest.NewServer(tmpl.Handle(&hubController{}, AsState(&hubState{}), WithActionGuard(guard)))
	t.Cleanup(srv.Close)
	p := loadPageOf(t, srv, "/", "g1")
	ws := p.connect(t, "/")
	const warning = "ctx.Push calls in WithActionGuard for an upload are ignored"
	for how, send := range map[string]func(){
		"over the WebSocket": func() {
			sendText(t, ws.ws, fmt.Sprintf(startUpload, "doc"))
			ws.next(t, "the start")
		},
		"over HTTP": func() {
			_, body := p.do(t, http.MethodPost, "/", strings.NewReader(fmt.Sprintf(startUpload, "doc")), http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}, uploadPhaseHeader: {"start"}})
			wantIn(t, "the start", body, "entry_id")
		},
	} {
		logs := quietLogs(t)
		send()
		wantIn(t, how, logs.String(), warning)
	}
}

// The answer to a form with files brings the redirect. The WebSocket sends nothing for it.
func TestRedirectWithFiles(t *testing.T) {
	p := newHubWorld(t)
	ws := p.connect(t, "/")
	wantIn(t, "the answer", p.saveFile("away", 1).body, `{"location":"/next","done":true`)
	ws.send(t, "point", nil)
	message := ws.next(t, "the next message")
	for message["type"] == "upload_progress" {
		message = ws.next(t, "the next message")
	}
	wantIn(t, "the next message", asText(message), `"action":"point"`)
}

// Data that cannot become JSON gives one line in the log and no event. The other events go out.
func TestPushBadData(t *testing.T) {
	p := newHubWorld(t)
	logs := quietLogs(t)
	ws := p.connect(t, "/")
	ws.send(t, "wrong", nil)
	if got := pushOf(ws.update(t)); got != `[{"data":5,"event":"d","to":"sales"}]` {
		t.Errorf("got %s", got)
	}
	if n := strings.Count(logs.String(), "cannot become JSON"); n != 3 {
		t.Errorf("%d lines in the log, want 3:\n%s", n, logs.String())
	}
}

// No page hears an event beside a redirect. An event of OnUpload has no update of its own.
func TestPushDropped(t *testing.T) {
	p := newHubWorld(t)
	logs := quietLogs(t)
	ws := p.connect(t, "/")
	ws.send(t, "away", nil)
	if update := ws.next(t, "the redirect"); update["push"] != nil || update["location"] != "/next" {
		t.Errorf("got %s", asText(update))
	}
	if got := p.sendForm(t, 1, "away"); strings.Contains(got.body, "push") {
		t.Errorf("over HTTP: %s", got.body)
	}
	if n := strings.Count(logs.String(), "ctx.Push calls beside a redirect are ignored"); n != 2 {
		t.Errorf("%d lines in the log, want 2:\n%s", n, logs.String())
	}
	if got := p.saveFile("only", 2); strings.Contains(got.body, `"event":"file"`) || !strings.Contains(got.body, `"event":"ping"`) {
		t.Errorf("a form with a file: %s", got.body)
	}
	wantIn(t, "the log", logs.String(), "ctx.Push calls in OnUpload are ignored")
}
