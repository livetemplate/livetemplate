package livetemplate

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type requestState struct{ Seen string }

type requestController struct{ seen chan *http.Request }

func (c *requestController) Look(s requestState, ctx *Context) (requestState, error) {
	c.seen <- ctx.Request()
	return s, nil
}

func (c *requestController) Leave(s requestState, ctx *Context) (requestState, error) {
	ctx.SetFlash("success", "Saved.")
	return s, ctx.Redirect("/next", http.StatusSeeOther)
}

func requestHandler(t *testing.T, c *requestController) LiveHandler {
	t.Helper()
	tmpl := Must(New("request"))
	tmpl, err := tmpl.Parse(`<div>{{.lvt.FlashTag "success"}}</div>`)
	if err != nil {
		t.Fatal(err)
	}
	return tmpl.Handle(c, AsState(&requestState{}))
}

func postFrom203(h http.Handler, action string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(url.Values{"lvt-action": {action}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	req.Header.Set("User-Agent", "request-test")
	req.RemoteAddr = "203.0.113.7:4000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestContext_RequestOnHTTPAction(t *testing.T) {
	c := &requestController{seen: make(chan *http.Request, 1)}
	postFrom203(requestHandler(t, c), "look")
	r := <-c.seen
	if r == nil || r.RemoteAddr != "203.0.113.7:4000" || r.UserAgent() != "request-test" {
		t.Fatalf("request = %+v", r)
	}
}

func TestContext_NoRequestOnWebSocketAction(t *testing.T) {
	c := &requestController{seen: make(chan *http.Request, 1)}
	srv := httptest.NewServer(requestHandler(t, c))
	defer srv.Close()
	conn := connectWS(t, wsDialURL(srv, ""))
	defer func() { _ = conn.Close() }()
	sendWSAction(t, conn, "look", nil)
	select {
	case r := <-c.seen:
		if r != nil {
			t.Fatalf("a WebSocket action got a request: %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the action did not run")
	}
}

// TestFlash_SurvivesRedirect: a flash set before ctx.Redirect shows on the
// page that the redirect lands on (#589).
func TestFlash_SurvivesRedirect(t *testing.T) {
	h := requestHandler(t, &requestController{})
	rec := postFrom203(h, "leave")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/next" {
		t.Fatalf("status %d, location %q", rec.Code, rec.Header().Get("Location"))
	}
	next := httptest.NewRequest(http.MethodGet, "/next", nil)
	for _, ck := range rec.Result().Cookies() {
		next.AddCookie(ck)
	}
	page := httptest.NewRecorder()
	h.ServeHTTP(page, next)
	if !strings.Contains(page.Body.String(), "Saved.") {
		t.Fatalf("the next page has no flash:\n%s", page.Body.String())
	}
}

// TestSetFlashCookie_PlainHandler: a plain handler that redirects to a page
// can give that page a flash message.
func TestSetFlashCookie_PlainHandler(t *testing.T) {
	h := requestHandler(t, &requestController{})
	rec := httptest.NewRecorder()
	SetFlashCookie(rec, map[string]string{"success": "Signed in elsewhere."})
	http.Redirect(rec, httptest.NewRequest(http.MethodGet, "/return", nil), "/next", http.StatusSeeOther)

	next := httptest.NewRequest(http.MethodGet, "/next", nil)
	for _, ck := range rec.Result().Cookies() {
		next.AddCookie(ck)
	}
	page := httptest.NewRecorder()
	h.ServeHTTP(page, next)
	if !strings.Contains(page.Body.String(), "Signed in elsewhere.") {
		t.Fatalf("the next page has no flash:\n%s", page.Body.String())
	}

	none := httptest.NewRecorder()
	SetFlashCookie(none, nil)
	if len(none.Result().Cookies()) != 0 {
		t.Errorf("no messages set a cookie: %v", none.Result().Cookies())
	}
}
