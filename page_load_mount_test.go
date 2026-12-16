package livetemplate

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type pageLoadState struct{ Shown string }

// pageLoadController's Mount does what its mount field says and reports
// whether ctx could write the response, and what SetCookie returned.
type pageLoadController struct {
	mount string
	seen  chan pageLoadSeen
}

type pageLoadSeen struct {
	isHTTP    bool
	cookieErr error
}

func (c *pageLoadController) Mount(s pageLoadState, ctx *Context) (pageLoadState, error) {
	seen := pageLoadSeen{isHTTP: ctx.IsHTTP()}
	switch c.mount {
	case "cookie":
		seen.cookieErr = ctx.SetCookie(&http.Cookie{Name: "visited", Value: "yes", Path: "/"})
	case "redirect":
		if err := ctx.Redirect("/elsewhere", http.StatusSeeOther); err != nil {
			return s, err
		}
	case "missing":
		return s, fmt.Errorf("thing %q: %w", "abc", ErrNotFound)
	case "broken":
		return s, errors.New("database down")
	}
	if c.seen != nil {
		c.seen <- seen
	}
	s.Shown = "page body"
	return s, nil
}

func (c *pageLoadController) Look(s pageLoadState, _ *Context) (pageLoadState, error) {
	return s, nil
}

func pageLoadHandler(t *testing.T, c *pageLoadController) LiveHandler {
	t.Helper()
	tmpl, err := Must(New("page-load")).Parse(`<div>{{.Shown}}</div>`)
	if err != nil {
		t.Fatal(err)
	}
	return tmpl.Handle(c, AsState(&pageLoadState{}))
}

func pageLoad(h http.Handler) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPageLoadMount_SetsCookie(t *testing.T) {
	c := &pageLoadController{mount: "cookie", seen: make(chan pageLoadSeen, 1)}
	rec := pageLoad(pageLoadHandler(t, c))
	seen := <-c.seen
	if !seen.isHTTP || seen.cookieErr != nil {
		t.Fatalf("Mount on a page load: IsHTTP %v, SetCookie %v", seen.isHTTP, seen.cookieErr)
	}
	if rec.Code != http.StatusOK || !strings.Contains(strings.Join(rec.Header().Values("Set-Cookie"), "\n"), "visited=yes") {
		t.Fatalf("status %d, Set-Cookie %q", rec.Code, rec.Header().Values("Set-Cookie"))
	}
	if !strings.Contains(rec.Body.String(), "page body") {
		t.Fatalf("the page did not render: %s", rec.Body.String())
	}
}

func TestPageLoadMount_Redirect(t *testing.T) {
	rec := pageLoad(pageLoadHandler(t, &pageLoadController{mount: "redirect"}))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/elsewhere" {
		t.Fatalf("status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if strings.Contains(rec.Body.String(), "<div") {
		t.Fatalf("the page rendered after the redirect: %s", rec.Body.String())
	}
}

func TestPageLoadMount_NotFound(t *testing.T) {
	for mount, want := range map[string]int{"missing": http.StatusNotFound, "broken": http.StatusInternalServerError} {
		t.Run(mount, func(t *testing.T) {
			rec := pageLoad(pageLoadHandler(t, &pageLoadController{mount: mount}))
			if rec.Code != want {
				t.Fatalf("status %d, want %d", rec.Code, want)
			}
		})
	}
}

func TestPageLoadMount_WebSocketHasNoHTTP(t *testing.T) {
	c := &pageLoadController{mount: "cookie", seen: make(chan pageLoadSeen, 2)}
	srv := httptest.NewServer(pageLoadHandler(t, c))
	defer srv.Close()
	conn := connectWS(t, wsDialURL(srv, ""))
	defer func() { _ = conn.Close() }()
	select {
	case seen := <-c.seen:
		if seen.isHTTP || !errors.Is(seen.cookieErr, ErrNoHTTPContext) {
			t.Fatalf("Mount on WebSocket connect: IsHTTP %v, SetCookie %v", seen.isHTTP, seen.cookieErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Mount did not run on connect")
	}
}

func TestPageLoadMount_PostUnchanged(t *testing.T) {
	c := &pageLoadController{mount: "cookie", seen: make(chan pageLoadSeen, 1)}
	postFrom203(pageLoadHandler(t, c), "look")
	seen := <-c.seen
	if seen.isHTTP || !errors.Is(seen.cookieErr, ErrNoHTTPContext) {
		t.Fatalf("Mount before a POST action: IsHTTP %v, SetCookie %v", seen.isHTTP, seen.cookieErr)
	}
}
