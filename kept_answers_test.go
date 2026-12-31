package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// againApp counts how often its methods run.
type againApp struct {
	runs   atomic.Int32
	inside chan struct{}
	free   chan struct{}
}

type againState struct {
	Text string
	Kept int `lvt:"persist"`
}

const againPage = `<p>{{.Text}}</p><p>kept-{{.Kept}}</p><p>{{.lvt.Error "name"}}{{.lvt.Error "_general"}}</p><p>{{.lvt.Flash "ok"}}</p>{{range .lvt.Uploads "doc"}}<i>{{.ClientName}}</i>{{end}}`

func newAgainApp() *againApp {
	return &againApp{inside: make(chan struct{}, 9), free: make(chan struct{})}
}

func (a *againApp) Works(s againState, ctx *Context) (againState, error) {
	s.Kept++
	s.Text = fmt.Sprint("run ", a.runs.Add(1))
	ctx.SetFlash("ok", "saved")
	return s, nil
}

func (a *againApp) Cookie(s againState, ctx *Context) (againState, error) {
	a.runs.Add(1)
	return s, ctx.SetCookie(&http.Cookie{Name: "theme", Value: "dark"})
}

func (a *againApp) Refuses(s againState, _ *Context) (againState, error) {
	return s, NewFieldError("name", fmt.Errorf("error %d", a.runs.Add(1)))
}

func (a *againApp) Panics(againState, *Context) (againState, error) {
	a.runs.Add(1)
	panic("boom")
}

func (a *againApp) Leaves(s againState, ctx *Context) (againState, error) {
	return s, ctx.Redirect(fmt.Sprint("/next/", a.runs.Add(1)), http.StatusSeeOther)
}

func (a *againApp) Aborts(againState, *Context) (againState, error) {
	a.runs.Add(1)
	panic(http.ErrAbortHandler)
}

// Slow has an error if its Context ends.
func (a *againApp) Slow(s againState, ctx *Context) (againState, error) {
	n := a.runs.Add(1)
	a.inside <- struct{}{}
	<-a.free
	s.Text = fmt.Sprint("run ", n)
	return s, ctx.Err()
}

func againServer(t *testing.T) (*againApp, *httptest.Server, *liveHandler) {
	t.Helper()
	t.Chdir(t.TempDir()) // for .uploads
	app := newAgainApp()
	srv, _, h := setupTopicServerH(t, app, AsState(&againState{}), againPage, WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 1000}))
	return app, srv, h.(*liveHandler)
}

// sendAgain sends a form with a file, and the same bytes one more time.
func (p *browserPage) sendAgain(t *testing.T, action string, n int, shows string) (first, second answered) {
	t.Helper()
	body, contentType := fileForm(action, "a.txt", 5)
	send := func() answered { return p.sendWith(t.Context(), bytes.NewReader(body), contentType, n, shows) }
	return send(), send()
}

// sendWith is sendFile with the header X-Lvt-Shows, if shows is not empty.
func (p *browserPage) sendWith(ctx context.Context, body io.Reader, contentType string, n int, shows string) answered {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.srv.URL+"/", body)
	req.Header = http.Header{"X-Group": {p.group}, "Accept": {"application/json"}, "Content-Type": {contentType}, pageHeader: {p.token}, numberHeader: {fmt.Sprint(n)}}
	if shows != "" {
		req.Header.Set(showsHeader, shows)
	}
	if p.cookie != "" {
		req.Header.Set("Cookie", p.cookie)
	}
	if p.browser != nil {
		p.browser.send(req.Header)
	}
	res, err := p.srv.Client().Transport.RoundTrip(req)
	if err != nil {
		return answered{body: "no answer"}
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return answered{body: "no answer"}
	}
	res.Header.Del("Date")
	return answered{res.StatusCode, string(data), res.Header}
}

// pageWithID gives a page that has its id, with an open WebSocket or without one.
func pageWithID(t *testing.T, srv *httptest.Server, hasSocket bool) (p *browserPage, ws *tab, shows string) {
	t.Helper()
	p = loadPageOf(t, srv, "/", "g1")
	if hasSocket {
		return p, p.connect(t, "/"), ""
	}
	_, body := p.do(t, http.MethodGet, "/?"+pageParam+"="+p.token, nil, http.Header{"Accept": {"application/json"}})
	p.renamed(body)
	return p, nil, "0"
}

// The browser sends the same request again. The method runs one time, and both requests get the
// same status, the same headers and the same bytes. This is so on both transports.
func TestRepeatedAction(t *testing.T) {
	for _, hasSocket := range []bool{false, true} {
		app, srv, _ := againServer(t)
		p, _, shows := pageWithID(t, srv, hasSocket)
		for i, test := range []struct{ action, want string }{
			{"works", "run 1"}, {"cookie", "theme=dark"}, {"refuses", "error 3"}, {"panics", panicText}, {"leaves", "/next/5"}, {"aborts", "no answer"},
		} {
			t.Run(fmt.Sprint(test.action, " with a WebSocket: ", hasSocket), func(t *testing.T) {
				first, second := p.sendAgain(t, test.action, i+1, shows)
				if !reflect.DeepEqual(first, second) || !strings.Contains(fmt.Sprint(first), test.want) {
					t.Errorf("the first answer is %v\nthe second one is %v\nwant %q", first, second, test.want)
				}
				if n := app.runs.Load(); n != int32(i+1) {
					t.Errorf("%d methods ran, want %d", n, i+1)
				}
			})
		}
	}
}

// The browser loses the connection while a slow method runs, and sends the request again. The
// second request waits, and gets the answer. The method does not see that the first one is gone.
func TestRepeatedActionWaits(t *testing.T) {
	for _, hasSocket := range []bool{false, true} {
		t.Run(fmt.Sprint("with a WebSocket: ", hasSocket), func(t *testing.T) {
			app, srv, _ := againServer(t)
			p, _, shows := pageWithID(t, srv, hasSocket)
			body, contentType := fileForm("slow", "a.txt", 5)
			gone, leave := context.WithCancel(t.Context())
			first, second := make(chan answered, 1), make(chan answered, 1)
			go func() { first <- p.sendWith(gone, bytes.NewReader(body), contentType, 1, shows) }()
			receive(t, "the method", app.inside)
			leave()
			receive(t, "the end of the first request", first)
			go func() { second <- p.sendWith(t.Context(), bytes.NewReader(body), contentType, 1, shows) }()
			select {
			case got := <-second:
				t.Fatalf("the second request did not wait: %v", got)
			case <-time.After(50 * time.Millisecond):
			}
			app.free <- struct{}{}
			got := receive(t, "the second answer", second)
			if !hasSocket || got.status != http.StatusNoContent { // else the WebSocket got the update itself, because the first request was gone

				wantIn(t, "the second answer", got.body, "run 1", `"success":true`)
			}
			if n := app.runs.Load(); n != 1 {
				t.Errorf("the method ran %d times", n)
			}
		})
	}
}

// The limits of the server are for the browser and not for the method. So the first request gets an
// answer after a slow method, and a second one can wait for it.
func TestSlowActionAfterTheWriteLimit(t *testing.T) {
	for _, http2 := range []bool{false, true} {
		t.Run(fmt.Sprint("HTTP/2: ", http2), func(t *testing.T) {
			app, first, h := againServer(t)
			defer close(app.free)
			srv := httptest.NewUnstartedServer(h)
			srv.EnableHTTP2 = http2
			srv.Config.WriteTimeout, srv.Config.ReadTimeout = 100*time.Millisecond, 100*time.Millisecond
			srv.StartTLS()
			t.Cleanup(srv.Close)
			first.Close()
			p, _, shows := pageWithID(t, srv, false)
			body, contentType := fileForm("slow", "a.txt", 5)
			answers := make(chan answered, 2)
			send := func() { answers <- p.sendWith(t.Context(), bytes.NewReader(body), contentType, 1, shows) }
			go send()
			receive(t, "the method", app.inside)
			go send()
			time.Sleep(400 * time.Millisecond)
			app.free <- struct{}{}
			for range 2 {
				wantIn(t, "the answer", receive(t, "the answer", answers).body, "run 1", `"success":true`)
			}
		})
	}
}

// The page connects again between the two requests. The numbers belong to the page and not to a
// connection, so the action does not run again.
func TestRepeatedActionAfterAReconnect(t *testing.T) {
	app, srv, h := againServer(t)
	p, ws, _ := pageWithID(t, srv, true)
	body, contentType := fileForm("works", "a.txt", 5)
	send := func() answered { return p.sendWith(t.Context(), bytes.NewReader(body), contentType, 1, "") }
	first := send()
	conn := h.registry.GetByGroup("g1")[0]
	_ = ws.ws.Close()
	<-conn.Left()
	p.connect(t, "/")
	if second := send(); !reflect.DeepEqual(first, second) || app.runs.Load() != 1 {
		t.Errorf("the method ran %d times, and the answers are %v and %v", app.runs.Load(), first, second)
	}
}

func (s *httpTabs) aMinuteLater() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for e := s.ended.Front(); e != nil; e = e.Next() {
		a := e.Value.(*keptAnswer)
		a.at = a.at.Add(-keptAnswerTime)
	}
}

// brokenBody ends in the middle.
type brokenBody struct{ io.Reader }

func (b brokenBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if err == io.EOF {
		err = errors.New("the network is gone")
	}
	return n, err
}

// In these cases the action must run again.
func TestRepeatedActionRunsAgain(t *testing.T) {
	app, srv, _ := againServer(t)
	p, _, shows := pageWithID(t, srv, false)
	body, contentType := fileForm("works", "a.txt", 500)
	ctx, end := context.WithTimeout(t.Context(), 10*time.Second)
	defer end()
	send := func(n int) answered { return p.sendWith(ctx, bytes.NewReader(body), contentType, n, shows) }
	wantRuns := func(what string, want int32) {
		t.Helper()
		if n := app.runs.Swap(0); n != want {
			t.Errorf("%s: the method ran %d times, want %d", what, n, want)
		}
	}

	p.sendWith(t.Context(), brokenBody{bytes.NewReader(body[:300])}, contentType, 1, shows)
	wantRuns("half of a body", 0)
	wantStatus(t, "after half of a body", send(1), http.StatusOK)
	wantRuns("after half of a body", 1)

	send(1)
	wantRuns("again at once", 0)
	tabsOfProcess.aMinuteLater()
	send(1)
	wantRuns("after a minute", 1)

	for n := range maxKeptAnswers {
		send(n + 2)
	}
	wantRuns("other actions", maxKeptAnswers)
	send(1)
	wantRuns("after 32 other actions", 1)

	p.cookie = "login=ann"
	send(1)
	wantRuns("with a login", 1)
	other := *p
	other.group = "g2"
	other.sendWith(t.Context(), bytes.NewReader(body), contentType, 1, shows)
	wantRuns("of a different user", 1)
	other = *p
	other.token = loadPageOf(t, srv, "/", "g1").token
	other.sendAgain(t, "works", 1, shows)
	wantRuns("of a page without an id", 2)
}

// The answer to a sign-out has the cookie that ends the login, so also its repeat needs it.
func TestRepeatedSignOut(t *testing.T) {
	app := &signOutApp{}
	srv, _, h := setupTopicServerH(t, app, AsState(&againState{}), againPage, WithAuthenticator(headerGroupAuth{}))
	(&process{}).add(h.(*liveHandler))
	p, _, shows := pageWithID(t, srv, false)
	p.cookie = sessionCookieName + "=g1"
	send := func() answered {
		return p.sendWith(t.Context(), strings.NewReader("lvt-action=signOut"), "application/x-www-form-urlencoded", 1, shows)
	}
	first, second := send(), send()
	if !reflect.DeepEqual(first, second) || !strings.Contains(fmt.Sprint(first.header["Set-Cookie"]), "login=;") || app.runs.Load() != 1 {
		t.Errorf("after %d runs, the answers are %v and %v", app.runs.Load(), first, second)
	}
}

type signOutApp struct{ runs atomic.Int32 }

func (a *signOutApp) SignOut(_ againState, ctx *Context) (againState, error) {
	a.runs.Add(1)
	if err := ctx.DeleteCookie("login"); err != nil {
		return againState{}, err
	}
	return againState{}, ctx.EndSession()
}

// The answers count for the limit of all tabs, and they go when the page shows them, or after a
// minute. A running action keeps its place also when there is no room.
func TestKeptAnswersHaveALimit(t *testing.T) {
	h := newPlainApp(t, stepController{}, AsState(&stepState{}), stepPage)
	s := newHTTPTabs(maxTabBytes, maxBrowserBytes)
	key := func(group string) tabKey { return h.tabOf(pageToken{name: "page", id: "id"}, visitor{groupID: group}) }
	fill := func(newKey func(i int) tabKey) {
		t.Helper()
		for i := range 100_000 {
			a, isFirst := s.beginAnswer(newKey(i), 1, "/", 0)
			if !isFirst {
				t.Fatal("a new number is a repeated one")
			}
			a.final, a.status, a.body = true, http.StatusOK, make([]byte, 1000)
			s.endAnswer(a)
			if s.bytes > s.limit {
				t.Fatalf("%d bytes after %d answers", s.bytes, i)
			}
		}
	}
	heap := func() int {
		var m runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&m)
		return int(m.HeapAlloc)
	}
	before := heap()
	running, _ := s.beginAnswer(key("slow"), 1, "/", 0)
	fill(func(i int) tabKey { return key(fmt.Sprint("browser ", i)) })
	real := heap() - before
	t.Logf("%d of 100,000 answers stay. They need %d bytes, and core counts %d", s.ended.Len(), real, s.bytes)
	if real > s.limit*5/4 {
		t.Errorf("the answers need %d bytes", real)
	}
	others := s.ended.Len()
	fill(func(i int) tabKey {
		return h.tabOf(pageToken{name: fmt.Sprint(i), id: "id"}, visitor{groupID: "one browser"})
	})
	if mine := s.browsers["one browser"]; mine.bytes > maxBrowserBytes || s.ended.Len()-mine.byAge.Len() < others*9/10 {
		t.Errorf("one browser with %d bytes pushed out others: %d of %d stay", mine.bytes, s.ended.Len()-mine.byAge.Len(), others)
	}
	if again, isFirst := s.beginAnswer(key("slow"), 1, "/", 0); isFirst || again != running {
		t.Error("a repeated request does not find the action that runs")
	}
	running.final = true
	s.endAnswer(running)
	if len(s.tabs) != s.byAge.Len() || len(s.tabs) != s.ended.Len() {
		t.Errorf("%d tabs, %d in the list, %d answers", len(s.tabs), s.byAge.Len(), s.ended.Len())
	}
	s.aMinuteLater()
	last, _ := s.beginAnswer(key("last"), 1, "/", 0)
	if len(s.tabs) != 1 {
		t.Errorf("%d tabs stay after a minute", len(s.tabs))
	}
	s.endAnswer(last)
	if s.bytes != 0 || len(s.browsers) != 0 || s.ended.Len() != 0 {
		t.Errorf("%d bytes, %d browsers and %d answers stay", s.bytes, len(s.browsers), s.ended.Len())
	}
}

// After the next click, core has only the answer of this click.
func TestShownAnswerGoes(t *testing.T) {
	h := newPlainApp(t, stepController{}, AsState(&stepState{}), stepPage)
	p := openPlainTab(t, h, "g1")
	for i := range 5 {
		p.act("show", map[string]any{"step": i % 2})
	}
	if tabs := keptTabs(h)["g1"]; len(tabs) != 1 || len(tabs[0].answers) != 1 {
		t.Errorf("core keeps %d answers, want 1", len(tabs[0].answers))
	}
}
