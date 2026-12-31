package livetemplate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type leaveState struct {
	Text string
	N    int
}

type leaveController struct {
	gone chan string // OnDisconnect ran
}

func (c *leaveController) Mount(s leaveState, ctx *Context) (leaveState, error) {
	if to := ctx.GetString("mount"); to != "" && ctx.Action() == "" {
		ctx.SetFlash("why", "You must sign in")
		return s, ctx.Redirect(to, http.StatusSeeOther)
	}
	return s, nil
}

func (c *leaveController) OnConnect(s leaveState, ctx *Context) (leaveState, error) {
	if to := ctx.GetString("connect"); to != "" {
		return s, ctx.Redirect(to, http.StatusSeeOther)
	}
	return s, nil
}

func (c *leaveController) OnDisconnect() { c.gone <- "gone" }

// Leave does all that a method can do after it redirects.
func (c *leaveController) Leave(s leaveState, ctx *Context) (leaveState, error) {
	err := ctx.Redirect(ctx.GetString("to"), http.StatusSeeOther)
	ctx.SetFlash("ok", "Saved", FlashExpiry(5*time.Second))
	if ctx.IsHTTP() {
		err = errors.Join(err, ctx.SetCookie(&http.Cookie{Name: "theme", Value: "dark", Path: "/"}))
	}
	return s, err
}

func (c *leaveController) Note(s leaveState, ctx *Context) (leaveState, error) {
	ctx.SetFlash("old", "Read this")
	ctx.SetFlash("short", "Read this too", FlashExpiry(10*time.Millisecond))
	s.N++
	return s, nil
}

func (c *leaveController) Work(s leaveState, ctx *Context) (leaveState, error) {
	Async(ctx, func(context.Context) (int, error) { c.gone <- "work"; return 0, nil }, func(s leaveState, _ int, _ error) (leaveState, error) { return s, nil })
	return s, ctx.Redirect("/next", http.StatusSeeOther)
}

func newLeaveWorld(t *testing.T) (*leaveController, *browserPage) {
	t.Helper()
	c := &leaveController{gone: make(chan string, 9)}
	srv, _, _ := setupTopicServerH(t, c, AsState(&leaveState{}), `<p>{{.N}} {{.Text}}</p><b>{{.lvt.Flash "old"}} {{.lvt.Flash "short"}} {{.lvt.Flash "ok"}}</b>`, WithAuthenticator(headerGroupAuth{}), WithMessageRateLimit(0, 0))
	return c, loadPageOf(t, srv, "/", "g1")
}

// The method can set a cookie and a flash after the call, because core writes the answer after
// the method.
func TestRedirectAfterTheMethod(t *testing.T) {
	_, p := newLeaveWorld(t)
	form := url.Values{"lvt-action": {"leave"}, "to": {"/next"}}.Encode()
	for name, header := range map[string]http.Header{
		"the client":              {"Accept": {"application/json"}, pageHeader: {p.token}},
		"a form without a script": {"Accept": {"text/html"}},
	} {
		header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, _ := p.do(t, http.MethodPost, "/", strings.NewReader(form), header)
		wantIn(t, name, fmt.Sprint(res.Header), "theme=dark", "lvt-flash=ok=Saved&ok=5", "/next")
	}
	ws := p.connect(t, "/")
	ws.send(t, "leave", map[string]any{"to": "/next"})
	if got, want := asText(ws.next(t, "the redirect")), `{"done":true,"flash":"ok=Saved\u0026ok=5","location":"/next"}`; got != want {
		t.Errorf("over the WebSocket: got %s, want %s", got, want)
	}
	ws.send(t, "note", nil) // the page works until the new one opens
	wantIn(t, "a click after it", asText(ws.update(t)), `"1"`)
}

// The page of a WebSocket keeps a flash until an action clears it. The next page shows only
// what this method says.
func TestRedirectFlashOnlyNew(t *testing.T) {
	_, p := newLeaveWorld(t)
	ws := p.connect(t, "/")
	ws.send(t, "note", nil)
	wantIn(t, "the older flash", asText(ws.update(t)), "Read this", "Read this too")
	ws.send(t, "leave", map[string]any{"to": "/next"})
	if got := ws.next(t, "the redirect")["flash"]; got != "ok=Saved&ok=5" {
		t.Errorf("the next page gets %q", got)
	}
}

// follow loads the page /next with the flash of a redirect, and then the first tree over HTTP.
func (p *browserPage) follow(t *testing.T, flash string) (page, tree string) {
	t.Helper()
	header := http.Header{"Accept": {"text/html"}}
	if flash != "" {
		header.Set("Cookie", flashCookieName+"="+flash)
	}
	_, page = p.do(t, http.MethodGet, "/next", nil, header)
	p.token = nameInHTML(page)
	_, tree = p.do(t, http.MethodGet, "/next?"+pageParam+"="+p.token, nil, http.Header{"Accept": {"application/json"}})
	return page, tree
}

// flashOfAnswer gives the flash that a browser then has. The last of two cookies wins.
func flashOfAnswer(res *http.Response) (flash string) {
	for _, c := range res.Cookies() {
		if c.Name == flashCookieName {
			flash = c.Value
		}
	}
	return flash
}

// A browser without JavaScript gets the flash with the redirect, and shows it one time.
func TestM5RedirectFlash(t *testing.T) {
	_, p := newLeaveWorld(t)
	res, _ := p.do(t, http.MethodPost, "/", strings.NewReader("lvt-action=leave&to=/next"), http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/next" {
		t.Fatalf("the form gets %d %v", res.StatusCode, res.Header)
	}
	page, _ := p.follow(t, flashOfAnswer(res))
	wantIn(t, "the next page", page, "Saved")
	if page, _ = p.follow(t, ""); strings.Contains(page, "Saved") {
		t.Errorf("a reload shows the flash again: %s", page)
	}
}

// The page and its first tree over HTTP have the flash. A reload does not.
func TestRedirectFlashFirstTree(t *testing.T) {
	_, p := newLeaveWorld(t)
	page, tree := p.follow(t, "ok=Saved&ok=5")
	wantIn(t, "the page", page, "Saved")
	wantIn(t, "the first tree", tree, "Saved")
	page, tree = p.follow(t, "")
	if strings.Contains(page+tree, "Saved") {
		t.Errorf("a reload shows the flash again: %s %s", page, tree)
	}
}

// An action redirects to a page whose Mount redirects again. The last page shows both messages,
// and the time of the first one goes on.
func TestRedirectFlashTwoPages(t *testing.T) {
	_, p := newLeaveWorld(t)
	res, _ := p.do(t, http.MethodGet, "/next?mount=/login", nil, http.Header{"Accept": {"text/html"}, "Cookie": {flashCookieName + "=ok=Saved&ok=1"}})
	flash := flashOfAnswer(res)
	wantIn(t, "the cookie", flash, "ok=Saved", "ok=1", "why=You+must+sign+in")

	_, page := p.do(t, http.MethodGet, "/login", nil, http.Header{"Accept": {"text/html"}, "Cookie": {flashCookieName + "=" + flash}})
	wantIn(t, "the last page", page, "Saved")
	p.token = nameInHTML(page)
	ws := p.connect(t, "/login")
	wantIn(t, "the first tree of the WebSocket", asText(ws.first), "Saved")
	time.Sleep(1100 * time.Millisecond)
	ws.send(t, "note", nil)
	if text := asText(ws.next(t, "the first update after the time")); strings.Contains(text, "Saved") {
		t.Errorf("the flash is still there: %s", text)
	}
}

// A page that Mount or OnConnect redirects never shows. The client opens the address, and the
// code 1000 tells it not to connect again.
func TestRedirectOfNewConnection(t *testing.T) {
	for _, from := range []string{"mount", "connect"} {
		t.Run(from, func(t *testing.T) {
			c, p := newLeaveWorld(t)
			ws := p.connect(t, "/?"+from+"=/login")
			want := `{"done":true,"flash":"why=You+must+sign+in","location":"/login","replace":true}`
			if from == "connect" {
				want = `{"done":true,"location":"/login","replace":true}`
			}
			if got := asText(ws.first); got != want {
				t.Errorf("the first message is %s, want %s", got, want)
			}
			select {
			case code := <-ws.closed:
				if code != WSCloseNormalClosure {
					t.Errorf("the close code is %d, want %d", code, WSCloseNormalClosure)
				}
			case <-time.After(3 * time.Second):
				t.Error("the connection is still open")
			}
			for m := range ws.updates {
				t.Errorf("one more message: %s", asText(m))
			}
			if from == "connect" { // OnConnect ran, so OnDisconnect runs too
				receive(t, "OnDisconnect", c.gone)
			}
		})
	}
}

// No page shows the result of an Async whose method redirects. So the work does not start.
func TestRedirectDropsWork(t *testing.T) {
	c, p := newLeaveWorld(t)
	ws := p.connect(t, "/")
	ws.send(t, "work", nil)
	if ws.next(t, "the redirect")["location"] != "/next" {
		t.Error("no redirect")
	}
	p.sendForm(t, 1, "work")
	select {
	case what := <-c.gone:
		t.Errorf("%s ran", what)
	case <-time.After(100 * time.Millisecond):
	}
}

// leavingAddresses are texts that a form can have as an address, for example in a hidden field
// "next". sends is what core sends. Node 22 gave opens: new URL(sends, "https://app.example/a/b").
// Each opens is a page of this app, else core refuses the address.
var leavingAddresses = []struct{ address, sends, opens string }{
	{"//evil.example", "", ""},
	{"///evil.example", "", ""},
	{"////evil.example", "", ""},
	{"//evil.example/a", "", ""},
	{"//user@evil.example", "", ""},
	{"//evil.example\\@app.example", "", ""},
	{" //evil.example", "", ""},
	{"   //evil.example", "", ""},
	{" /\\evil.example", "", ""},
	{"//evil.example ", "", ""},
	{"\t//evil.example", "", ""},
	{"/\t/evil.example", "", ""},
	{"/\n/evil.example", "", ""},
	{"/\r/evil.example", "", ""},
	{"\n//evil.example", "", ""},
	{"\x00//evil.example", "", ""},
	{"\x01//evil.example", "", ""},
	{"\x1f//evil.example", "", ""},
	{"/next\r\nLocation: https://evil.example", "", ""},
	{"\\\\evil.example", "", ""},
	{"\\/evil.example", "", ""},
	{"/\\evil.example", "", ""},
	{"/\\/evil.example", "", ""},
	{"/\\\\evil.example", "", ""},
	{"/./\\evil.example", "", ""},
	{"/../\\evil.example", "", ""},
	{"/a/../\\evil.example", "", ""},
	{"https://evil.example", "", ""},
	{"HTTPS://evil.example", "", ""},
	{"https:evil.example", "", ""},
	{"https:/evil.example", "", ""},
	{"https:\\\\evil.example", "", ""},
	{" https://evil.example", "", ""},
	{"h\ttps://evil.example", "", ""},
	{"javascript:alert(1)", "", ""},
	{" javascript:alert(1)", "", ""},
	{"java\nscript:alert(1)", "", ""},
	{"data:text/html,x", "", ""},
	{"blob:https://evil.example/1", "", ""},
	{"evil.example:443", "", ""},
	{"/%", "", ""},
	{"/%2f/evil.example", "/%2f/evil.example", "https://app.example/%2f/evil.example"},
	{"/%2Fevil.example", "/%2Fevil.example", "https://app.example/%2Fevil.example"},
	{"%2f%2fevil.example", "%2f%2fevil.example", "https://app.example/a/%2f%2fevil.example"},
	{"/%5cevil.example", "/%5cevil.example", "https://app.example/%5cevil.example"},
	{"/%09/evil.example", "/%09/evil.example", "https://app.example/%09/evil.example"},
	{"\u2028//evil.example", "%E2%80%A8//evil.example", "https://app.example/a/%E2%80%A8//evil.example"},
	{"/\uff0fevil.example", "/%EF%BC%8Fevil.example", "https://app.example/%EF%BC%8Fevil.example"},
	{"\\evil.example", "\\evil.example", "https://app.example/evil.example"},
	{"?next=//evil.example", "?next=//evil.example", "https://app.example/a/b?next=//evil.example"},
	{"#//evil.example", "#//evil.example", "https://app.example/a/b#//evil.example"},
	{"/a//evil.example", "/a//evil.example", "https://app.example/a//evil.example"},
	{"..//evil.example", "..//evil.example", "https://app.example//evil.example"},
	{" /next", "/next", "https://app.example/next"},
}

// An address from a form cannot leave the site, on each transport.
func TestRedirectStaysOnTheSite(t *testing.T) {
	if len(leavingAddresses) < 50 {
		t.Errorf("the list has %d addresses", len(leavingAddresses))
	}
	_, p := newLeaveWorld(t)
	ws := p.connect(t, "/a/b")
	for _, a := range leavingAddresses {
		header := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}}
		body := url.Values{"lvt-action": {"leave"}, "to": {a.address}}.Encode()
		form, _ := p.do(t, http.MethodPost, "/a/b", strings.NewReader(body), header)
		header.Set("Accept", "application/json")
		header.Set(pageHeader, p.token)
		client, answer := p.do(t, http.MethodPost, "/a/b", strings.NewReader(body), header)
		ws.send(t, "leave", map[string]any{"to": a.address})
		message := ws.next(t, "the answer")
		location, _ := message["location"].(string)
		// The client gets a real redirect to its own page. net/http writes an escape in small letters,
		// and it removes the empty part of a path.
		toClient := cmp.Or(client.Header.Get(locationHeader), client.Header.Get("Location"))
		byForm := strings.Replace(form.Header.Get("Location"), "/a/evil", "/a//evil", 1)
		for how, got := range map[string]string{"a form": byForm, "the client": toClient, "a WebSocket": location} {
			if !strings.EqualFold(got, a.sends) {
				t.Errorf("%q over %s: the browser gets %q, want %q", a.address, how, got, a.sends)
			}
		}
		if a.sends == "" {
			wantIn(t, "the answer to the client", answer, ErrInvalidRedirectURL.Error())
			wantIn(t, "the answer over the WebSocket", asText(message), ErrInvalidRedirectURL.Error())
		}
		if opens, err := url.Parse(a.opens); err != nil || a.sends != "" && opens.Host != "app.example" {
			t.Errorf("%q opens %q", a.address, a.opens)
		}
	}
}
