package livetemplate

import (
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
	tmpl, err := New("test", WithDevMode(true))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>{{if .lvt.HasFlash "success"}}<p class="flash">{{.lvt.Flash "success"}}</p>{{end}}</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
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
