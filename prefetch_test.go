package livetemplate

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type unopenedState struct{ N int }

type unopenedCtrl struct{ mounts *int }

func (c unopenedCtrl) Mount(s unopenedState, _ *Context) (unopenedState, error) {
	*c.mounts++
	return s, nil
}

// TestPrefetchKeepsFlash: a browser or a script of the app can load a page that nobody opens. Such
// a request uses up no flash. With the status 503, the browser loads the page when the user opens it.
func TestPrefetchKeepsFlash(t *testing.T) {
	t.Chdir(t.TempDir())
	mounts := 0
	h := Must(New("prefetch", WithParseText(`<p>{{.N}}</p>`))).Handle(unopenedCtrl{&mounts}, AsState(&unopenedState{}))
	for _, tc := range []struct {
		name, purpose, flash, accept string
		method                       string
		isLoaded, usesFlash          bool
	}{
		{"prefetch", "prefetch", "done=Saved", "text/html", "GET", false, false},
		{"prerender", "prefetch;prerender", "done=Saved", "text/html", "GET", false, false},
		{"no flash", "prefetch", "", "text/html", "GET", true, false},
		{"the user opens it", "", "done=Saved", "text/html", "GET", true, true},
		{"a request of a page that is there", "prefetch;prerender", "done=Saved", "application/json", "GET", true, true},
		{"the check for a WebSocket", "prefetch;prerender", "done=Saved", "*/*", "HEAD", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mounts = 0
			req := httptest.NewRequest(tc.method, "/", nil)
			req.Header = http.Header{"Sec-Purpose": {tc.purpose}, "Accept": {tc.accept}}
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "anon-1"})
			req.AddCookie(&http.Cookie{Name: flashCookieName, Value: tc.flash})
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if tc.isLoaded != (res.Code == http.StatusOK) || !tc.isLoaded && (res.Code != http.StatusServiceUnavailable || mounts != 0 || res.Header().Get("Cache-Control") != "no-store") {
				t.Errorf("status %d after %d Mounts: %v", res.Code, mounts, res.Header())
			}
			if used := strings.Contains(strings.Join(res.Header().Values("Set-Cookie"), " "), flashCookieName); used != tc.usesFlash {
				t.Errorf("the flash is used up: %v, want %v", used, tc.usesFlash)
			}
		})
	}
}

// TestPrefetchIsNoVisit: a visit to a different page removes the stored fields of a page that no tab
// shows. A page that nobody opened is no visit.
func TestPrefetchIsNoVisit(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		prefetch := func(address string) int {
			req, _ := http.NewRequest(http.MethodGet, address, nil)
			req.Header = http.Header{"X-Group": {"g1"}, "Accept": {"text/html"}, "Sec-Purpose": {"prefetch"}}
			req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "g1"})
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			return res.StatusCode
		}
		openPage(t, srv.URL+"/a")
		sendForm(t, srv.URL+"/a", "setNote", "note", "draft")
		if status := prefetch(srv.URL + "/b"); status != http.StatusServiceUnavailable {
			t.Errorf("the prefetch got the status %d", status)
		}
		other, _ := setupTopicServer(t, unopenedCtrl{new(int)}, AsState(&unopenedState{}), `<p>b</p>`,
			WithAuthenticator(headerGroupAuth{}), WithSessionStore(store)) // no stored fields, so its page takes none away
		t.Cleanup(other.Close)
		if status := prefetch(other.URL + "/b"); status != http.StatusOK {
			t.Errorf("the prefetch of a page without stored fields got the status %d", status)
		}
		if got := openPage(t, srv.URL+"/a"); !strings.Contains(got, "note-draft") {
			t.Errorf("after the prefetch of a different page, the page has %q", got)
		}
	})
}
