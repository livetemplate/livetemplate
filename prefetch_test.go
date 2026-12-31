package livetemplate

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPrefetch: the browser fetches the page of a link before the click. It gets the page, but
// not one with a flash, because the user must see the flash one time.
func TestPrefetch(t *testing.T) {
	mounts := 0
	c := &reportController{work: quick, mount: func(s reportState, _ *Context) (reportState, error) {
		mounts++
		s.Report = "here"
		return s, nil
	}}
	srv, _ := newSlowServer(t, c)
	flash := &http.Cookie{Name: flashCookieName, Value: "done=Saved"}
	for _, tc := range []struct {
		name, purpose string
		cookie        *http.Cookie
		status        int
	}{
		{"prefetch", "prefetch", nil, http.StatusOK},
		{"prefetch with a flash", "prefetch", flash, http.StatusServiceUnavailable},
		{"prerender with a flash", "prefetch;prerender", flash, http.StatusServiceUnavailable},
		{"prefetch after the flash", "prefetch", &http.Cookie{Name: flashCookieName}, http.StatusOK},
		{"click with a flash", "", flash, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mounts = 0
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Sec-Fetch-Dest", "document")
			if tc.purpose != "" {
				req.Header.Set("Sec-Purpose", tc.purpose)
			}
			if tc.cookie != nil {
				req.AddCookie(tc.cookie)
			}
			res := httptest.NewRecorder()
			srv.Config.Handler.ServeHTTP(res, req)
			usesFlash := strings.Contains(strings.Join(res.Header().Values("Set-Cookie"), "\n"), flashCookieName+"=;")
			if res.Code != tc.status || (mounts == 1) != (tc.status == http.StatusOK) || usesFlash && tc.purpose != "" {
				t.Errorf("status %d, want %d; %d Mounts; Set-Cookie %q", res.Code, tc.status, mounts, res.Header().Values("Set-Cookie"))
			}
		})
	}
}
