package livetemplate

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type earlyState struct{ N int }

type earlyCtrl struct {
	mounts *int
	mount  func(*Context) error
}

func (c earlyCtrl) Mount(s earlyState, ctx *Context) (earlyState, error) {
	*c.mounts++
	return s, c.mount(ctx)
}

// TestEarlyFetch: the browser fetches the page of a link before the click, and perhaps nobody
// opens it. Such a fetch leaves nothing in the browser. The page comes at the click then.
func TestEarlyFetch(t *testing.T) {
	const early = "prefetch"
	session := &http.Cookie{Name: sessionCookieName, Value: "anon-1"}
	flash := &http.Cookie{Name: flashCookieName, Value: "done=Saved"}
	nothing := func(*Context) error { return nil }
	signIn := func(ctx *Context) error {
		ctx.SetFlash("done", "Please sign in")
		return ctx.Redirect("/login", http.StatusSeeOther)
	}
	setCookie := func(ctx *Context) error {
		ctx.forgetFetchedPages()
		return ctx.SetCookie(&http.Cookie{Name: "seen", Value: "1"})
	}
	for _, tc := range []struct {
		name, purpose string
		mount         func(*Context) error
		cookies       []*http.Cookie
		status        int
		mounts        int
		sets          []string // the cookies of the answer, beside the one of the middleware
	}{
		{"a page", early, nothing, []*http.Cookie{session}, http.StatusOK, 1, nil},
		{"a page with a flash", early, nothing, []*http.Cookie{session, flash}, http.StatusServiceUnavailable, 0, nil},
		{"prerender with a flash", "prefetch;prerender", nothing, []*http.Cookie{session, flash}, http.StatusServiceUnavailable, 0, nil},
		{"after the flash", early, nothing, []*http.Cookie{session, {Name: flashCookieName}}, http.StatusOK, 1, nil},
		{"the click with a flash", "", nothing, []*http.Cookie{session, flash}, http.StatusOK, 1, []string{flashCookieName}},
		{"a redirect", early, func(ctx *Context) error { return ctx.Redirect("/b", http.StatusSeeOther) }, []*http.Cookie{session}, http.StatusSeeOther, 1, nil},
		{"a redirect with a new flash", early, signIn, []*http.Cookie{session}, http.StatusServiceUnavailable, 1, nil},
		{"the click of a redirect with a new flash", "", signIn, []*http.Cookie{session}, http.StatusSeeOther, 1, []string{flashCookieName}},
		{"a cookie of the app", early, setCookie, []*http.Cookie{session}, http.StatusServiceUnavailable, 1, nil},
		{"the click with a cookie of the app", "", setCookie, []*http.Cookie{session}, http.StatusOK, 1, []string{"seen"}},
		{"a new session", early, nothing, nil, http.StatusServiceUnavailable, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			mounts := 0
			h := Must(New("early", WithParseText(`<p>{{.N}}</p>`))).Handle(earlyCtrl{&mounts, tc.mount}, AsState(&earlyState{}))
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Sec-Purpose", tc.purpose)
			for _, c := range tc.cookies {
				req.AddCookie(c)
			}
			res := httptest.NewRecorder()
			http.SetCookie(res, &http.Cookie{Name: "middleware", Value: "1"})
			h.ServeHTTP(res, req)
			var sets []string
			for _, c := range res.Result().Cookies() {
				sets = append(sets, c.Name)
			}
			if want := append([]string{"middleware"}, tc.sets...); res.Code != tc.status || mounts != tc.mounts || !slices.Equal(sets, want) {
				t.Errorf("status %d, want %d; %d Mounts, want %d; cookies %q, want %q", res.Code, tc.status, mounts, tc.mounts, sets, want)
			}
			if header := res.Header(); tc.status == http.StatusServiceUnavailable &&
				(res.Body.Len() != 0 || header.Get("Location")+header.Get("Clear-Site-Data") != "" || header.Get("Cache-Control") != "no-store") {
				t.Errorf("the refusal has %q and the text %q", header, res.Body)
			}
		})
	}
}

// TestEarlyFetchKeepsStoredFields: a visit to a different page removes the stored fields of a page
// that no tab shows. An early fetch is no visit.
func TestEarlyFetchKeepsStoredFields(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		srv := storedServer(t, store)
		fetchEarly := func(address string) int {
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
		if status := fetchEarly(srv.URL + "/b"); status != http.StatusServiceUnavailable {
			t.Errorf("the early fetch got the status %d", status)
		}
		other, _ := setupTopicServer(t, earlyCtrl{new(int), func(*Context) error { return nil }}, AsState(&earlyState{}), `<p>b</p>`,
			WithAuthenticator(headerGroupAuth{}), WithSessionStore(store)) // no stored fields, so its page takes none away
		t.Cleanup(other.Close)
		if status := fetchEarly(other.URL + "/b"); status != http.StatusOK {
			t.Errorf("the early fetch of a page without stored fields got the status %d", status)
		}
		if got := openPage(t, srv.URL+"/a"); !strings.Contains(got, "note-draft") {
			t.Errorf("after an early fetch of a different page, the page has %q", got)
		}
	})
}
