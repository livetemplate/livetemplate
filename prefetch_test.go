package livetemplate

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type unopenedState struct{ N int }

type unopenedCtrl struct{ mounts *int }

func (c unopenedCtrl) Mount(s unopenedState, _ *Context) (unopenedState, error) {
	*c.mounts++
	return s, nil
}

// TestEarlyLoad: a browser or a rule of the app can load a page that nobody opens. Such a request
// runs no Mount and uses up no flash. With the status 503, the browser loads the page when the user
// opens it. The requests of a page that the browser prerenders get their answer.
func TestEarlyLoad(t *testing.T) {
	t.Chdir(t.TempDir())
	mounts := 0
	h := Must(New("prefetch", WithParseText(`<p>{{.N}}</p>`))).Handle(unopenedCtrl{&mounts}, AsState(&unopenedState{}))
	const html, json = "text/html", "application/json"
	for _, tc := range []struct {
		name, method, purpose, dest, accept string
		isLoaded, usesFlash                 bool
	}{
		{"a rule with prefetch", "GET", "prefetch", "document", html, false, false},
		{"a link element with prefetch", "GET", "prefetch", "empty", "*/*", false, false},
		{"a rule with prerender", "GET", "prefetch;prerender", "document", html, false, false},
		{"the user opens it", "GET", "", "document", html, true, true},
		{"a frame in a prerendered page", "GET", "prefetch;prerender", "iframe", html, true, true},
		{"a request of a script in a prerendered page", "GET", "prefetch;prerender", "empty", "*/*", true, true},
		{"the client in a prerendered page", "GET", "prefetch;prerender", "empty", json, true, true},
		{"its check for a WebSocket", "HEAD", "prefetch;prerender", "empty", "*/*", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mounts = 0
			req := httptest.NewRequest(tc.method, "/", nil)
			req.Header = http.Header{"Sec-Purpose": {tc.purpose}, "Sec-Fetch-Dest": {tc.dest}, "Accept": {tc.accept}}
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "anon-1"})
			req.AddCookie(&http.Cookie{Name: flashCookieName, Value: "done=Saved"})
			res := httptest.NewRecorder()
			res.Header().Set("Vary", "Accept-Language") // of a middleware
			h.ServeHTTP(res, req)
			if tc.isLoaded != (res.Code == http.StatusOK) || !tc.isLoaded && (res.Code != http.StatusServiceUnavailable || mounts != 0 || res.Header().Get("Cache-Control") != "no-store" || !slices.Equal(res.Header().Values("Vary"), []string{"Accept-Language", "Sec-Purpose"})) {
				t.Errorf("status %d after %d Mounts: %v", res.Code, mounts, res.Header())
			}
			if used := strings.Contains(strings.Join(res.Header().Values("Set-Cookie"), " "), flashCookieName); used != tc.usesFlash {
				t.Errorf("the flash is used up: %v, want %v", used, tc.usesFlash)
			}
		})
	}
}
