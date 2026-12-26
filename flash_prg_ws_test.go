package livetemplate

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestFlash_SurvivesWebSocketConnectAfterPRG follows a no-JS form POST the
// way a browser with the client does: POST, 303, GET, then the page's
// WebSocket connect. The GET consumes the lvt-flash cookie, so the connect's
// first render must still carry the message, or the client replaces it with
// an empty slot moments after it appeared.
func TestFlash_SurvivesWebSocketConnectAfterPRG(t *testing.T) {
	tmpl, err := New("test", WithDevMode(true), WithParseText(`<div>{{if .lvt.HasFlash "success"}}<p class="flash">{{.lvt.Flash "success"}}</p>{{end}}</div>`))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	srv := httptest.NewServer(tmpl.Handle(&peTestController{}, AsState(&peTestState{})))
	t.Cleanup(srv.Close)
	server := srv.URL
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	post, err := http.NewRequest(http.MethodPost, server+"/", strings.NewReader(url.Values{"lvt-action": {"Add"}, "title": {"PRG"}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Accept", "text/html")
	resp, err := client.Do(post)
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close POST body: %v", err)
	}
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST: status %d, want 303", resp.StatusCode)
	}
	cookies := resp.Cookies()

	get, _ := http.NewRequest(http.MethodGet, server+"/", nil)
	get.Header.Set("Accept", "text/html")
	for _, c := range cookies {
		get.AddCookie(c)
	}
	resp, err = client.Do(get)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET body: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close GET body: %v", err)
	}
	if !strings.Contains(string(body), "Added: PRG") {
		t.Fatalf("GET after the redirect has no flash: %s", body)
	}

	header := http.Header{}
	for _, c := range cookies {
		if c.Name == "livetemplate-id" {
			header.Add("Cookie", c.Name+"="+c.Value)
		}
	}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server, "http")+"/", header)
	if err != nil {
		t.Fatalf("WebSocket dial: %v", err)
	}
	defer func() {
		if err := ws.Close(); err != nil {
			t.Logf("WebSocket close: %v", err)
		}
	}()
	if err := ws.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, msg, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("read initial render: %v", err)
	}
	if !strings.Contains(string(msg), "Added: PRG") {
		t.Errorf("WebSocket connect after the redirect dropped the flash: %s", msg)
	}
}

// TestFieldErrors_SurviveWebSocketConnect follows a no-JS form post that
// fails validation: the POST re-renders the page with the error inline, then
// the page's WebSocket connects. The connect's first render must still carry
// the error, or the client wipes it moments after it appeared.
func TestFieldErrors_SurviveWebSocketConnect(t *testing.T) {
	tmpl, err := New("test", WithDevMode(true), WithParseText(`<div>{{if .lvt.HasError "title"}}<span class="error">{{.lvt.Error "title"}}</span>{{end}}</div>`))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	srv := httptest.NewServer(tmpl.Handle(&peTestController{}, AsState(&peTestState{})))
	t.Cleanup(srv.Close)

	post, err := http.NewRequest(http.MethodPost, srv.URL+"/", strings.NewReader(url.Values{"lvt-action": {"Add"}, "title": {""}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Accept", "text/html")
	resp, err := http.DefaultClient.Do(post)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read POST body: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close POST body: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "Title is required") {
		t.Fatalf("POST: status %d, want 200 with the error inline: %s", resp.StatusCode, body)
	}

	header := http.Header{}
	for _, c := range resp.Cookies() {
		if c.Name == "livetemplate-id" {
			header.Add("Cookie", c.Name+"="+c.Value)
		}
	}
	if header.Get("Cookie") == "" {
		t.Fatal("the POST set no livetemplate-id cookie")
	}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/", header)
	if err != nil {
		t.Fatalf("WebSocket dial: %v", err)
	}
	defer func() { _ = ws.Close() }()
	if err := ws.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, msg, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("read initial render: %v", err)
	}
	if !strings.Contains(string(msg), "Title is required") {
		t.Errorf("WebSocket connect after the failed post dropped the field error: %s", msg)
	}
}

type flashErrController struct{}

func (c *flashErrController) Mount(s peTestState, _ *Context) (peTestState, error) { return s, nil }
func (c *flashErrController) Add(s peTestState, ctx *Context) (peTestState, error) {
	ctx.SetFlash("error", "Not saved.")
	return s, NewFieldError("title", errors.New("Title is required"))
}

// TestPendingMessages_ErrorsAndFlashOnceAndNotAfterReload: a failed post's
// error and flash both reach the next WebSocket connect, only that one, and
// none after a reload.
func TestPendingMessages_ErrorsAndFlashOnceAndNotAfterReload(t *testing.T) {
	tmpl, err := New("test", WithDevMode(true), WithParseText(`<div>{{.lvt.Error "title"}}|{{.lvt.Flash "error"}}</div>`))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(tmpl.Handle(&flashErrController{}, AsState(&peTestState{})))
	t.Cleanup(srv.Close)

	failPost := func() http.Header {
		t.Helper()
		post, _ := http.NewRequest(http.MethodPost, srv.URL+"/", strings.NewReader(url.Values{"lvt-action": {"Add"}}.Encode()))
		post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		post.Header.Set("Accept", "text/html")
		resp, err := http.DefaultClient.Do(post)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		header := http.Header{}
		for _, c := range resp.Cookies() {
			if c.Name == "livetemplate-id" {
				header.Add("Cookie", c.Name+"="+c.Value)
			}
		}
		return header
	}
	firstRender := func(header http.Header) string {
		t.Helper()
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/", header)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ws.Close() }()
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, msg, err := ws.ReadMessage()
		if err != nil {
			t.Fatal(err)
		}
		return string(msg)
	}

	header := failPost()
	if got := firstRender(header); !strings.Contains(got, "Title is required") || !strings.Contains(got, "Not saved.") {
		t.Errorf("first connect lacks the error or the flash: %s", got)
	}
	if got := firstRender(header); strings.Contains(got, "Title is required") {
		t.Errorf("a second connect got the error again: %s", got)
	}

	header = failPost()
	get, _ := http.NewRequest(http.MethodGet, srv.URL+"/", nil)
	get.Header = header.Clone()
	get.Header.Set("Accept", "text/html")
	resp, err := http.DefaultClient.Do(get)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got := firstRender(header); strings.Contains(got, "Title is required") {
		t.Errorf("the connect after a reload got the old error: %s", got)
	}
}

// teamAuth puts all users into one session group.
type teamAuth struct{}

func (teamAuth) Identify(r *http.Request) (string, error)                  { return r.Header.Get("X-User"), nil }
func (teamAuth) GetSessionGroup(_ *http.Request, _ string) (string, error) { return "team", nil }

// The errors of a form belong to the user who sent it, also if users share a session group.
func TestPendingMessages_NotForADifferentUser(t *testing.T) {
	tmpl := Must(New("test", WithAuthenticator(teamAuth{}), WithParseText(`<div>{{.lvt.Error "title"}}</div>`)))
	srv := httptest.NewServer(tmpl.Handle(&flashErrController{}, AsState(&peTestState{})))
	t.Cleanup(srv.Close)

	post, _ := http.NewRequest(http.MethodPost, srv.URL+"/", strings.NewReader("lvt-action=Add"))
	post.Header = http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}, "X-User": {"alice"}}
	resp, err := http.DefaultClient.Do(post)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	for _, user := range []string{"bob", "alice"} {
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/", http.Header{"X-User": {user}})
		if err != nil {
			t.Fatal(err)
		}
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, msg, err := ws.ReadMessage()
		_ = ws.Close()
		if got := strings.Contains(string(msg), "Title is required"); err != nil || got != (user == "alice") {
			t.Errorf("the page of %s has the error of alice: %t (%v)", user, got, err)
		}
	}
}
