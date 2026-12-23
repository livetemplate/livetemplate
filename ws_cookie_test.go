package livetemplate

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/websocket"
)

// A page that another server rendered opens a WebSocket as its first request
// to the app. The handshake must carry the session cookie, or the browser
// starts a new session on every connect.
func TestWebSocketHandshakeSetsSessionCookie(t *testing.T) {
	tmpl, err := New("ws-cookie", WithDevMode(true), WithParseText(`<div>hello</div>`))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(tmpl.Handle(&struct{}{}, AsState(&struct{}{})))
	defer srv.Close()

	dial := func(header http.Header) *http.Cookie {
		t.Helper()
		ws, resp, err := websocket.DefaultDialer.Dial(wsDialURL(srv, "/"), header)
		if err != nil {
			t.Fatalf("WebSocket dial: %v", err)
		}
		defer func() { _ = ws.Close() }()
		for _, c := range resp.Cookies() {
			if c.Name == sessionCookieName {
				return c
			}
		}
		return nil
	}

	first := dial(nil)
	if first == nil || first.Value == "" {
		t.Fatalf("handshake with no cookie set no %s cookie", sessionCookieName)
	}
	if !first.HttpOnly {
		t.Errorf("session cookie from the handshake is not HttpOnly")
	}

	header := http.Header{"Cookie": {sessionCookieName + "=" + first.Value}}
	if again := dial(header); again != nil {
		t.Errorf("handshake that came with the session cookie set it again: %v", again)
	}
}
