package livetemplate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// resultApp starts slow work in its action. kind says what the work and its result do.
type resultApp struct {
	started chan context.Context
	free    chan struct{}
	mu      sync.Mutex
	rows    []string
	applied int
}

type resultState struct {
	Busy bool
	Name string // without a tag, so it is only in this request
	Text string
	Kept string `lvt:"persist"`
	Rows []string
}

const resultPage = `<p>{{if .Busy}}busy{{end}}{{if .lvt.Pending}}Loading{{end}}</p><p>{{.Name}}</p><p>{{.Text}}</p><p>kept-{{.Kept}}</p><p>{{.lvt.Error "text"}}{{.lvt.Error "_general"}}</p><p>{{.lvt.Flash "ok"}}</p><p>{{.Rows}}</p>`

func (a *resultApp) Mount(s resultState, ctx *Context) (resultState, error) {
	Reads(ctx, "rows")
	a.mu.Lock()
	defer a.mu.Unlock()
	s.Rows = append([]string(nil), a.rows...)
	return s, nil
}

func (a *resultApp) Start(s resultState, ctx *Context) (resultState, error) {
	s.Busy, s.Name = true, ctx.GetString("name")
	kind := ctx.GetString("kind")
	Async(ctx, func(workCtx context.Context) (string, error) {
		switch kind {
		case "slow":
			a.started <- workCtx
			select {
			case <-a.free:
			case <-workCtx.Done():
				return "", workCtx.Err()
			}
		case "work fails":
			return "", errors.New("no connection to the bank")
		case "work panics":
			panic("boom")
		case "work changes":
			a.add(workCtx, "row of the work")
		}
		return "ready", nil
	}, func(s resultState, text string, err error) (resultState, error) {
		a.mu.Lock()
		a.applied++
		a.mu.Unlock()
		s.Busy = false
		if err != nil {
			return s, NewFieldError("text", err)
		}
		s.Text, s.Kept = fmt.Sprint(text, " for ", s.Name), text
		switch kind {
		case "redirects":
			ctx.SetFlash("ok", "paid")
			return s, ctx.Redirect("/next", http.StatusSeeOther)
		case "sets":
			ctx.SetFlash("ok", "paid")
			return s, ctx.SetCookie(&http.Cookie{Name: "theme", Value: "dark"})
		case "changes":
			a.add(ctx, "row of the result")
		}
		return s, nil
	})
	if kind == "method redirects" {
		return s, ctx.Redirect("/next", http.StatusSeeOther)
	}
	return s, nil
}

func (a *resultApp) add(ctx context.Context, row string) {
	a.mu.Lock()
	a.rows = append(a.rows, row)
	a.mu.Unlock()
	Changed(ctx, "rows")
}

func newResultApp(t *testing.T) (*resultApp, *liveHandler) {
	t.Helper()
	a := &resultApp{started: make(chan context.Context, 9), free: make(chan struct{})}
	return a, newPlainApp(t, a, AsState(&resultState{}), resultPage)
}

func (a *resultApp) Quick(s resultState, ctx *Context) (resultState, error) {
	a.add(ctx, "row of the click")
	return s, nil
}

func (a *resultApp) results() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.applied
}

// The answer to the form has the result. It has no "Loading", and the result finds the field that
// the action set.
func TestM5AsyncOverHTTP(t *testing.T) {
	a, h := newResultApp(t)
	p := openPlainTab(t, h, "g1")
	message := p.act("start", map[string]any{"name": "Ann"})
	p.wants("the answer", "ready for Ann", "kept-ready")
	if html := p.html(); strings.Contains(html, "Loading") || strings.Contains(html, "busy") || !strings.Contains(asText(message), `"success":true`) {
		t.Errorf("the page is %s after %s", html, asText(message))
	}
	if next := p.act("quick", nil); isFullPage(next) {
		t.Errorf("the answer after a result has the full page: %s", asText(next))
	}

	// A browser without JavaScript gets the page with the result too.
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("lvt-action=start&name=Ann"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if w := p.do(r, "text/html"); w.Code != http.StatusSeeOther || a.results() != 2 {
		t.Errorf("a form has the status %d after %d results", w.Code, a.results())
	}
	// An older client sends no number.
	r = p.request("start", map[string]any{"name": "Ben"})
	r.Header.Del(numberHeader)
	r.Header.Del(showsHeader)
	wantIn(t, "an older client", p.do(r, "application/json").Body.String(), "ready for Ben")
}

// A result can do what it can do over a WebSocket. It can also write to the answer.
func TestResultOverHTTP(t *testing.T) {
	logs := quietLogs(t)
	for kind, want := range map[string]struct {
		page    []string
		headers string
		results int
	}{
		"work fails":       {page: []string{"no connection to the bank"}, results: 1},
		"work panics":      {page: []string{panicText}, results: 1},
		"work changes":     {page: []string{"ready for Ann", "row of the work"}, results: 1},
		"changes":          {page: []string{"ready for Ann", "row of the result"}, results: 1},
		"sets":             {page: []string{"ready for Ann", "paid"}, headers: "theme=dark", results: 1},
		"redirects":        {headers: "/next lvt-flash=ok=paid", results: 1},
		"method redirects": {headers: "/next", results: 0},
	} {
		t.Run(kind, func(t *testing.T) {
			a, h := newResultApp(t)
			p := openPlainTab(t, h, "g1")
			w := p.do(p.request("start", map[string]any{"name": "Ann", "kind": kind}), "application/json")
			headers := fmt.Sprint(w.Header().Get(locationHeader), " ", w.Header()["Set-Cookie"])
			for part := range strings.FieldsSeq(want.headers) {
				wantIn(t, "the headers", headers, part)
			}
			if want.page != nil {
				p.take(p.read(w), 0)
				p.wants("the answer", want.page...)
				if strings.Contains(p.html(), "Loading") {
					t.Errorf("the page still loads: %s", p.html())
				}
			}
			if n := a.results(); n != want.results {
				t.Errorf("%d results, want %d", n, want.results)
			}
			if kind == "redirects" {
				wantIn(t, "the store", openPlainTab(t, h, "g1").html(), "kept-ready")
			}
		})
	}
	wantIn(t, "the log", logs.String(), "Async() calls before a redirect are ignored")
}

// startSlow sends an action whose work waits. ctx is the Context of the work.
func (a *resultApp) startSlow(t *testing.T, p *plainTab, r *http.Request) (ctx context.Context, answer chan *httptest.ResponseRecorder) {
	t.Helper()
	answer = make(chan *httptest.ResponseRecorder, 1)
	go func() { answer <- p.do(r, "application/json") }()
	return receive(t, "the work", a.started), answer
}

// A click during the work gets its answer first. The answer with the result then has the change of
// this click too.
func TestClickDuringTheWork(t *testing.T) {
	a, h := newResultApp(t)
	p := openPlainTab(t, h, "g1")
	p.do(httptest.NewRequest(http.MethodGet, "/", nil), "text/html") // sets the cookies before two requests run
	shown := p.shows
	_, answer := a.startSlow(t, p, p.request("start", map[string]any{"name": "Ann", "kind": "slow"}))
	p.act("quick", nil)
	p.wants("the click", "row of the click")
	a.free <- struct{}{}
	p.take(p.read(receive(t, "the answer", answer)), shown)
	p.wants("at the end", "ready for Ann", "row of the click")
	if p.asked != 0 {
		t.Error("the tab needed the full page")
	}
}

// Shutdown ends the work. The page shows the error of the app and not "Loading".
func TestShutdownDuringAsyncOverHTTP(t *testing.T) {
	a, h := newResultApp(t)
	p := openPlainTab(t, h, "g1")
	ctx, answer := a.startSlow(t, p, p.request("start", map[string]any{"name": "Ann", "kind": "slow"}))
	limit, end := context.WithTimeout(t.Context(), 2*time.Second)
	defer end()
	if err := h.Shutdown(limit); err != nil {
		t.Error(err)
	}
	receive(t, "the end of the work", ctx.Done())
	p.take(p.read(receive(t, "the answer", answer)), 0)
	p.wants("the answer", context.Canceled.Error())
	if strings.Contains(p.html(), "Loading") {
		t.Errorf("the page still loads: %s", p.html())
	}
}

// If no browser waits, the work ends and its result goes away. A request that the browser repeats
// keeps the work.
func TestWorkWithoutABrowser(t *testing.T) {
	before := leftAfter
	leftAfter = 300 * time.Millisecond
	t.Cleanup(func() { leftAfter = before })
	for _, again := range []bool{false, true} {
		t.Run(fmt.Sprint("the browser sends it again: ", again), func(t *testing.T) {
			a, h := newResultApp(t)
			p := openPlainTab(t, h, "g1")
			first := p.request("start", map[string]any{"name": "Ann", "kind": "slow"})
			second := first.Clone(t.Context())
			body := `{"action":"start","data":{"name":"Ann","kind":"slow"}}`
			second.Body = http.NoBody
			if again {
				second = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader([]byte(body)))
				second.Header = first.Header.Clone()
			}
			gone, leave := context.WithCancel(t.Context())
			ctx, answer := a.startSlow(t, p, first.WithContext(gone))
			leave()
			if !again {
				receive(t, "the end of the work", ctx.Done())
				receive(t, "the end of the request", answer)
				if a.results() != 0 {
					t.Error("a result came without a browser")
				}
				return
			}
			repeated := make(chan *httptest.ResponseRecorder, 1)
			go func() { repeated <- p.do(second, "application/json") }()
			select {
			case <-ctx.Done():
				t.Fatal("the work ended while the browser waits")
			case <-time.After(3 * leftAfter):
			}
			a.free <- struct{}{}
			p.take(p.read(receive(t, "the second answer", repeated)), 0)
			p.wants("the second answer", "ready for Ann")
		})
	}
}

// The browser sends the request again and then leaves too. Core sees it only if it read the body of
// the second request.
func TestWorkWithoutABrowserAgain(t *testing.T) {
	before := leftAfter
	leftAfter = 300 * time.Millisecond
	t.Cleanup(func() { leftAfter = before })
	a, h := newResultApp(t)
	srv := httptest.NewServer(h)
	defer srv.Close()
	p, _, shows := pageWithID(t, srv, false)
	body := `{"action":"start","data":{"kind":"slow"}}`
	ends := make(chan answered, 2)
	send := func() (leave func()) {
		ctx, end := context.WithCancel(t.Context())
		go func() { ends <- p.sendWith(ctx, strings.NewReader(body), "application/json", 1, shows) }()
		return end
	}
	leave := send()
	work := receive(t, "the work", a.started)
	leaveAgain := send()
	time.Sleep(50 * time.Millisecond)
	leave()
	leaveAgain()
	receive(t, "the end of the work", work.Done())
}

// A sign-out in a different tab ends the work, because the next person can use the browser.
func TestSignOutDuringAsyncOverHTTP(t *testing.T) {
	a, h := newResultApp(t)
	p := openPlainTab(t, h, "g1")
	ctx, answer := a.startSlow(t, p, p.request("start", map[string]any{"name": "Ann", "kind": "slow"}))
	h.process.endSession(sessionKey(p.cookies[plainSessionCookie]), "", false, false, nil)
	receive(t, "the end of the work", ctx.Done())
	receive(t, "the end of the request", answer)
	if a.results() != 0 {
		t.Error("the result came after the sign-out")
	}
}

// The WriteTimeout of the server is shorter than the work. If middleware hides the connection, core
// can do nothing, and says it one time.
func TestAsyncAfterTheWriteLimit(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		t.Run(fmt.Sprint("middleware without Unwrap: ", hidden), func(t *testing.T) {
			var logs syncBuf
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
			defer slog.SetDefault(old)
			a, h := newResultApp(t)
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hidden {
					w = hiddenWriter{w}
				}
				h.ServeHTTP(w, r)
			}))
			srv.Config.WriteTimeout = 150 * time.Millisecond
			srv.Start()
			defer srv.Close()
			p, _, shows := pageWithID(t, srv, false)
			for n := range 2 {
				body, _ := json.Marshal(map[string]any{"action": "start", "data": map[string]any{"name": "Ann", "kind": "slow"}})
				answer := make(chan answered, 1)
				go func() { answer <- p.sendWith(t.Context(), bytes.NewReader(body), "application/json", n+1, shows) }()
				receive(t, "the work", a.started)
				time.Sleep(400 * time.Millisecond)
				a.free <- struct{}{}
				if got := receive(t, "the answer", answer); strings.Contains(got.body, "ready for Ann") == hidden {
					t.Errorf("the answer is %v", got)
				}
			}
			want := 0
			if hidden {
				want = 1
			}
			if n := strings.Count(logs.String(), "the method Unwrap"); n != want {
				t.Errorf("%d warnings, want %d: %s", n, want, logs.String())
			}
		})
	}
}
