package livetemplate

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/livetemplate/livetemplate/internal/observe"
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
		if err := ctx.SetCookie(&http.Cookie{Name: "visited", Value: "yes", Path: "/"}); err != nil {
			return s, err
		}
		if err := ctx.Redirect("/elsewhere", http.StatusSeeOther); err != nil {
			return s, err
		}
	case "missing":
		return s, fmt.Errorf("thing %q: %w", "abc", ErrNotFound)
	case "broken":
		return s, errors.New("database down")
	case "redirect-then-fail":
		_ = ctx.Redirect("/elsewhere", http.StatusSeeOther)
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

// TestPageLoadMount_Redirect: a Mount that sets a cookie and redirects, as a
// sign-in does, answers 303 with the cookie and no page.
func TestPageLoadMount_Redirect(t *testing.T) {
	rec := pageLoad(pageLoadHandler(t, &pageLoadController{mount: "redirect"}))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/elsewhere" {
		t.Fatalf("status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if strings.Contains(rec.Body.String(), "<div") {
		t.Fatalf("the page rendered after the redirect: %s", rec.Body.String())
	}
	if !strings.Contains(strings.Join(rec.Header().Values("Set-Cookie"), "\n"), "visited=yes") {
		t.Fatalf("the cookie set before the redirect is missing: %q", rec.Header().Values("Set-Cookie"))
	}
}

// TestPageLoadMount_NotFound: ErrNotFound answers 404 and is not counted
// as an error; any other error answers 500 and is; a Mount that redirected
// before it failed keeps its redirect.
func TestPageLoadMount_NotFound(t *testing.T) {
	for _, tc := range []struct {
		mount  string
		status int
		errors int64
	}{
		{"missing", http.StatusNotFound, 0},
		{"broken", http.StatusInternalServerError, 1},
		{"redirect-then-fail", http.StatusSeeOther, 1},
	} {
		t.Run(tc.mount, func(t *testing.T) {
			h := pageLoadHandler(t, &pageLoadController{mount: tc.mount})
			rec := pageLoad(h)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d", rec.Code, tc.status)
			}
			if tc.status == http.StatusSeeOther && strings.Contains(rec.Body.String(), "Failed") {
				t.Fatalf("an error was written after the redirect: %s", rec.Body.String())
			}
			got := observe.NewPrometheusExporter(h.(*liveHandler).metrics, nil).Snapshot().ErrorsEncountered
			if got != tc.errors {
				t.Errorf("errors counted %d, want %d", got, tc.errors)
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

// TestPageLoadMount_NotFoundHandler: WithNotFoundHandler's page answers a
// Mount's ErrNotFound, as a 404 even when the page writes no status; a
// request that asks for JSON keeps the plain 404.
func TestPageLoadMount_NotFoundHandler(t *testing.T) {
	tmpl, err := Must(New("page-load")).Parse(`<div>{{.Shown}}</div>`)
	if err != nil {
		t.Fatal(err)
	}
	h := tmpl.Handle(&pageLoadController{mount: "missing"}, AsState(&pageLoadState{}),
		WithNotFoundHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("<h1>No such page</h1>"))
		})))

	rec := pageLoad(h)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "No such page") {
		t.Fatalf("page load: %d %q, want 404 with the app's page", rec.Code, rec.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "application/json")
	json := httptest.NewRecorder()
	h.ServeHTTP(json, req)
	if json.Code != http.StatusNotFound || strings.Contains(json.Body.String(), "No such page") {
		t.Fatalf("JSON request: %d %q, want the plain 404", json.Code, json.Body.String())
	}
}

// TestStaticPage_NoLiveWrapper: a WithStaticPage template renders with the
// lvt funcs and the .lvt context, but with no live wrapper for the client
// to connect to.
func TestStaticPage_NoLiveWrapper(t *testing.T) {
	tmpl, err := New("gone", WithStaticPage(), WithParseFS(fstest.MapFS{
		"layout.tmpl": {Data: []byte(`<!DOCTYPE html><html><head><script defer src="{{lvtClientScriptURL}}"></script></head><body>{{.lvt.FlashTag "error"}}{{template "page" .}}</body></html>`)},
		"gone.tmpl":   {Data: []byte(`{{define "page"}}<h1>{{.Title}}</h1>{{end}}`)},
	}, "layout.tmpl", "gone.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := tmpl.Execute(&b, map[string]string{"Title": "No such page"}); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	if !strings.Contains(got, "<h1>No such page</h1>") || !strings.Contains(got, "livetemplate-client") {
		t.Fatalf("static page lost its content or the client script: %s", got)
	}
	if strings.Contains(got, "data-lvt-id") || strings.Contains(got, "data-lvt-loading") {
		t.Fatalf("static page carries the live wrapper: %s", got)
	}
}

// TestNotFoundHandler_EmptyAndHeaders: a not-found handler that writes
// nothing still answers 404, and a header it sets stays.
func TestNotFoundHandler_EmptyAndHeaders(t *testing.T) {
	tmpl, err := Must(New("page-load")).Parse(`<div>{{.Shown}}</div>`)
	if err != nil {
		t.Fatal(err)
	}
	h := tmpl.Handle(&pageLoadController{mount: "missing"}, AsState(&pageLoadState{}),
		WithNotFoundHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Page", "gone")
		})))
	rec := pageLoad(h)
	if rec.Code != http.StatusNotFound || rec.Header().Get("X-Page") != "gone" {
		t.Fatalf("empty handler: %d, X-Page %q; want 404 with the header", rec.Code, rec.Header().Get("X-Page"))
	}
}

// TestStaticPage_HandlePanics: Handle refuses a static template, which has
// no wrapper for the client to connect to.
func TestStaticPage_HandlePanics(t *testing.T) {
	tmpl, err := New("gone", WithStaticPage(), WithParseFS(fstest.MapFS{"gone.tmpl": {Data: []byte(`<p>gone</p>`)}}, "gone.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() == nil {
			t.Error("Handle accepted a static template")
		}
	}()
	tmpl.Handle(&pageLoadController{}, AsState(&pageLoadState{}))
}
