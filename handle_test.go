package livetemplate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/testutil"
	"github.com/livetemplate/livetemplate/pubsub"
)

// ============================================================================
// Task 7: New Handle() Signature Tests
// ============================================================================

type testHandleState struct {
	Count   int `lvt:"persist"`
	Message string
}

// testEphemeralState is like testHandleState but without persist tags.
// Used by ephemeral tests that verify state does NOT survive reconnection.
type testEphemeralState struct {
	Count   int
	Message string
}

type testEphemeralController struct{}

func (c *testEphemeralController) Mount(state testEphemeralState, ctx *Context) (testEphemeralState, error) {
	state.Message = "mounted"
	return state, nil
}

func (c *testEphemeralController) Increment(state testEphemeralState, ctx *Context) (testEphemeralState, error) {
	state.Count++
	return state, nil
}

type testHandleController struct {
	MountCalled bool
}

func (c *testHandleController) Mount(state testHandleState, ctx *Context) (testHandleState, error) {
	c.MountCalled = true
	state.Message = "mounted"
	return state, nil
}

func (c *testHandleController) Increment(state testHandleState, ctx *Context) (testHandleState, error) {
	state.Count++
	return state, nil
}

func TestHandle_ReturnsLiveHandler(t *testing.T) {
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testHandleController{}
	state := AsState(&testHandleState{})

	handler := tmpl.Handle(ctrl, state)

	if handler == nil {
		t.Fatal("Handle returned nil")
	}

	// Should implement http.Handler
	var _ http.Handler = handler
}

func TestHandle_PanicsOnNilController(t *testing.T) {
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>test</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	defer func() {
		if r := recover(); r == nil {
			t.Error("Expected panic for nil controller")
		}
	}()

	tmpl.Handle(nil, AsState(&testHandleState{}))
}

func TestHandle_PanicsOnNilState(t *testing.T) {
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>test</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	defer func() {
		if r := recover(); r == nil {
			t.Error("Expected panic for nil state")
		}
	}()

	tmpl.Handle(&testHandleController{}, nil)
}

func TestHandle_ServesHTTP(t *testing.T) {
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testHandleController{}
	state := AsState(&testHandleState{Count: 42})

	handler := tmpl.Handle(ctrl, state)

	// Make HTTP request
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	if body == "" {
		t.Error("Response body should not be empty")
	}
}

// Test that state is properly cloned per session (via serialization)
func TestHandle_StateCloning(t *testing.T) {
	// This test verifies that the State interface's serialization
	// is used for cloning, not struct copying
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	originalState := &testHandleState{Count: 100}
	state := AsState(originalState)

	handler := tmpl.Handle(&testHandleController{}, state)

	// Handler should exist
	if handler == nil {
		t.Fatal("Handler is nil")
	}

	// Original state should not be modified by creating handler
	if originalState.Count != 100 {
		t.Errorf("Original state was modified: Count = %d", originalState.Count)
	}
}

// ============================================================================
// wantsJSON Tests
// ============================================================================

func TestWantsJSON(t *testing.T) {
	tests := []struct {
		name   string
		accept string
		want   bool
	}{
		{"explicit json", "application/json", true},
		{"json with charset", "application/json; charset=utf-8", true},
		{"json subtype", "application/vnd.api+json", true},
		{"text/html only", "text/html", false},
		{"empty accept", "", false},
		{"xml", "application/xml", false},
		{"wildcard only", "*/*", false},
		// Browser-like headers where HTML is preferred
		{"browser html first", "text/html, application/json", false},
		{"browser html with quality", "text/html;q=0.9, application/json;q=0.8", false},
		{"browser complex", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", false},
		// JS client headers where JSON is preferred
		{"js client json first", "application/json, text/html", true},
		{"js client json only", "application/json", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/", nil)
			if tt.accept != "" {
				req.Header.Set("Accept", tt.accept)
			}
			if got := wantsJSON(req); got != tt.want {
				t.Errorf("wantsJSON() = %v, want %v for Accept=%q", got, tt.want, tt.accept)
			}
		})
	}
}

// ============================================================================
// Progressive Enhancement Tests
// ============================================================================

type peTestState struct {
	Title string
	Items []string
}

type peTestController struct{}

func (c *peTestController) Mount(state peTestState, ctx *Context) (peTestState, error) {
	return state, nil
}

func (c *peTestController) Add(state peTestState, ctx *Context) (peTestState, error) {
	title := ctx.GetString("title")
	if title == "" {
		// Return a FieldError to trigger validation error handling
		return state, NewFieldError("title", errors.New("Title is required"))
	}
	state.Items = append(state.Items, title)
	ctx.SetFlash("success", "Added: "+title)
	return state, nil
}

func TestProgressiveEnhancement_NonJSFormWithErrors(t *testing.T) {
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>
		{{if .lvt.HasError "title"}}<span class="error">{{.lvt.Error "title"}}</span>{{end}}
		<form method="POST"><input name="title"></form>
	</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&peTestController{}, AsState(&peTestState{}))

	// POST without Accept: application/json (browser behavior)
	form := url.Values{}
	form.Set("lvt-action", "Add")
	form.Set("title", "") // Empty title should cause validation error

	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// Should return 200 with HTML (not redirect)
	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	contentType := rec.Header().Get("Content-Type")
	if !strings.Contains(contentType, "text/html") {
		t.Errorf("Expected Content-Type text/html, got %s", contentType)
	}

	// Should contain error message inline
	body := rec.Body.String()
	if !strings.Contains(body, "Title is required") {
		t.Errorf("Expected error message in body, got: %s", body)
	}
}

// TestProgressiveEnhancement_NonJSButtonBesideEmptyInput: a plain form post
// sends <button name="add"> as "add=". When an input is also empty, the
// button is the empty field that names an action, so Add runs and its field
// error renders inline, for urlencoded and multipart posts.
func TestProgressiveEnhancement_NonJSButtonBesideEmptyInput(t *testing.T) {
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>
		{{if .lvt.HasError "title"}}<span class="error">{{.lvt.Error "title"}}</span>{{end}}
		<form method="POST"><input name="title"><input name="note"><button name="add">Add</button></form>
	</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	handler := tmpl.Handle(&peTestController{}, AsState(&peTestState{}))

	urlencoded := func() *http.Request {
		form := url.Values{"title": {""}, "note": {""}, "add": {""}}
		req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req
	}
	multipartReq := func() *http.Request {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		for _, k := range []string{"title", "note", "add"} {
			_ = w.WriteField(k, "")
		}
		_ = w.Close()
		req := httptest.NewRequest("POST", "/", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		return req
	}
	for name, newReq := range map[string]func() *http.Request{"urlencoded": urlencoded, "multipart": multipartReq} {
		t.Run(name, func(t *testing.T) {
			req := newReq()
			req.Header.Set("Accept", "text/html")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Title is required") {
				t.Errorf("status %d, want 200 with the title error inline:\n%s", rec.Code, rec.Body.String())
			}
		})
	}
}

type twoActionController struct{}

func (c *twoActionController) Add(s peTestState, _ *Context) (peTestState, error)    { return s, nil }
func (c *twoActionController) Remove(s peTestState, _ *Context) (peTestState, error) { return s, nil }
func (c *twoActionController) Change(s peTestState, _ *Context) (peTestState, error) { return s, nil }

func TestResolveSubmitButton(t *testing.T) {
	h := &liveHandler{config: mountConfig{Controller: &twoActionController{}}}
	for _, tc := range []struct {
		name   string
		data   map[string]interface{}
		action string
	}{
		{"button beside empty input", map[string]interface{}{"title": "", "add": ""}, "add"},
		{"two empty fields name actions", map[string]interface{}{"add": "", "remove": ""}, ""},
		{"no empty field names an action", map[string]interface{}{"title": "", "note": ""}, ""},
		{"a valued field is not a button", map[string]interface{}{"title": "", "add": "x"}, ""},
		{"action is never a button", map[string]interface{}{"title": "", "action": ""}, ""},
		{"a lone empty input named like an action", map[string]interface{}{"add": ""}, "add"},
		{"a capability action is never a button", map[string]interface{}{"title": "", "change": ""}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := message{Data: tc.data}
			h.resolveSubmitButton(&msg, peTestState{})
			if msg.Action != tc.action || msg.Submitter != tc.action {
				t.Fatalf("action %q, submitter %q, want %q", msg.Action, msg.Submitter, tc.action)
			}
			if _, kept := msg.Data[tc.action]; tc.action != "" && kept {
				t.Errorf("the button %q is still in the data", tc.action)
			}
		})
	}
	msg := message{Action: "remove", Data: map[string]interface{}{"title": "", "add": ""}}
	h.resolveSubmitButton(&msg, peTestState{})
	if msg.Action != "remove" {
		t.Errorf("a routed action changed to %q", msg.Action)
	}
}

func TestProgressiveEnhancement_NonJSFormSuccess(t *testing.T) {
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>{{range .Items}}<p>{{.}}</p>{{end}}</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&peTestController{}, AsState(&peTestState{}))

	// POST without Accept: application/json
	form := url.Values{}
	form.Set("lvt-action", "Add")
	form.Set("title", "Test item")

	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// Should return 303 redirect (PRG pattern)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("Expected status 303, got %d", rec.Code)
	}

	// Location should be clean (no flash params in URL)
	location := rec.Header().Get("Location")
	if strings.Contains(location, "success=") {
		t.Errorf("Flash message should NOT be in redirect URL, got: %s", location)
	}

	// Flash should be in Set-Cookie header
	flashCookie := extractFlashCookie(rec)
	if flashCookie == nil {
		t.Fatal("Expected lvt-flash cookie to be set")
	}
	if !strings.Contains(flashCookie.Value, "success=") {
		t.Errorf("Expected 'success=' in flash cookie value, got: %s", flashCookie.Value)
	}
}

func TestProgressiveEnhancement_JSClientStillGetsJSON(t *testing.T) {
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>{{range .Items}}<p>{{.}}</p>{{end}}</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&peTestController{}, AsState(&peTestState{}))

	// POST with Accept: application/json (JS client behavior)
	form := url.Values{}
	form.Set("lvt-action", "Add")
	form.Set("title", "Test item")

	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json") // JS client
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// Should return 200 with JSON (not redirect)
	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	contentType := rec.Header().Get("Content-Type")
	if !strings.Contains(contentType, "application/json") {
		t.Errorf("Expected Content-Type application/json, got %s", contentType)
	}
}

func TestProgressiveEnhancement_Disabled(t *testing.T) {
	tmpl, err := New("test", WithProgressiveEnhancement(false))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>{{range .Items}}<p>{{.}}</p>{{end}}</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&peTestController{}, AsState(&peTestState{}))

	// POST without Accept: application/json
	form := url.Values{}
	form.Set("lvt-action", "Add")
	form.Set("title", "Test item")

	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html") // Non-JS client
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	// Should return 200 with JSON (progressive enhancement disabled)
	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	// Should return JSON even for non-JS client when disabled
	contentType := rec.Header().Get("Content-Type")
	if !strings.Contains(contentType, "application/json") {
		t.Errorf("Expected Content-Type application/json when PE disabled, got %s", contentType)
	}
}

func TestProgressiveEnhancement_FlashCookieConsumed(t *testing.T) {
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>{{if .lvt.HasFlash "success"}}<p class="flash">{{.lvt.Flash "success"}}</p>{{end}}{{range .Items}}<p>{{.}}</p>{{end}}</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&peTestController{}, AsState(&peTestState{}))

	// Step 1: POST to trigger action and get flash cookie
	form := url.Values{}
	form.Set("lvt-action", "Add")
	form.Set("title", "Cookie test")

	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("Expected 303 redirect, got %d", rec.Code)
	}

	sessionCookie := extractSessionCookie(rec)
	flashCookie := extractFlashCookie(rec)
	if flashCookie == nil {
		t.Fatal("Expected lvt-flash cookie in POST response")
	}

	// Step 2: Follow redirect GET with flash cookie. The PRG Location is a
	// relative reference ("./"), so resolve it against the original request URL
	// the way a browser would before issuing the follow-up request.
	loc, err := req.URL.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect Location: %v", err)
	}
	req = httptest.NewRequest("GET", loc.String(), nil)
	if sessionCookie != nil {
		req.AddCookie(sessionCookie)
	}
	req.AddCookie(flashCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "Added: Cookie test") {
		t.Errorf("Expected flash message in rendered HTML, got: %s", body)
	}

	// Step 3: Verify cookie was cleared (MaxAge=-1)
	clearCookie := extractFlashCookie(rec)
	if clearCookie == nil {
		t.Fatal("Expected lvt-flash cookie to be cleared in GET response")
	}
	if clearCookie.MaxAge != -1 {
		t.Errorf("Expected MaxAge=-1 to clear cookie, got %d", clearCookie.MaxAge)
	}
}

// ============================================================================
// WebSocket Disabled Mode Tests
// ============================================================================

type wsDisabledState struct {
	Count   int `lvt:"persist"`
	Items   []string
	Message string
}

type wsDisabledController struct{}

func (c *wsDisabledController) Mount(state wsDisabledState, ctx *Context) (wsDisabledState, error) {
	state.Message = "mounted"
	return state, nil
}

func (c *wsDisabledController) Add(state wsDisabledState, ctx *Context) (wsDisabledState, error) {
	title := ctx.GetString("title")
	if title == "" {
		return state, NewFieldError("title", errors.New("Title is required"))
	}
	state.Items = append(state.Items, title)
	state.Count++
	ctx.SetFlash("success", "Added: "+title)
	return state, nil
}

func (c *wsDisabledController) Increment(state wsDisabledState, ctx *Context) (wsDisabledState, error) {
	state.Count++
	return state, nil
}

func extractSessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "livetemplate-id" {
			return c
		}
	}
	return nil
}

func extractFlashCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "lvt-flash" {
			return c
		}
	}
	return nil
}

func newWSDisabledHandler(t *testing.T, opts ...Option) LiveHandler {
	t.Helper()
	baseOpts := []Option{WithWebSocketDisabled()}
	baseOpts = append(baseOpts, opts...)
	tmpl, err := New("test", baseOpts...)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>Count: {{.Count}}{{if .Message}} Message: {{.Message}}{{end}}{{range .Items}} Item: {{.}}{{end}}{{if .lvt.HasError "title"}} Error: {{.lvt.Error "title"}}{{end}}</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	return tmpl.Handle(&wsDisabledController{}, AsState(&wsDisabledState{}))
}

func TestWebSocketDisabled_ResponseHeader(t *testing.T) {
	tests := []struct {
		name           string
		wsDisabled     bool
		method         string
		expectedHeader string
	}{
		{"enabled", false, "GET", "enabled"},
		{"disabled GET", true, "GET", "disabled"},
		{"disabled POST", true, "POST", "disabled"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var opts []Option
			if tt.wsDisabled {
				opts = append(opts, WithWebSocketDisabled())
			}
			tmpl, err := New("test", opts...)
			if err != nil {
				t.Fatalf("New failed: %v", err)
			}
			tmpl, err = tmpl.Parse("<div>{{.Count}}</div>")
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}

			handler := tmpl.Handle(&wsDisabledController{}, AsState(&wsDisabledState{}))

			var req *http.Request
			if tt.method == "POST" {
				form := url.Values{}
				form.Set("lvt-action", "Increment")
				req = httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("Accept", "application/json")
			} else {
				req = httptest.NewRequest("GET", "/", nil)
			}
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			got := rec.Header().Get("X-LiveTemplate-WebSocket")
			if got != tt.expectedHeader {
				t.Errorf("X-LiveTemplate-WebSocket = %q, want %q", got, tt.expectedHeader)
			}
		})
	}
}

func TestWebSocketDisabled_UpgradeRejected(t *testing.T) {
	handler := newWSDisabledHandler(t)

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("Expected status 400, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "WebSocket is disabled") {
		t.Errorf("Expected 'WebSocket is disabled' in body, got: %s", body)
	}
}

func TestWebSocketDisabled_GETRendersHTML(t *testing.T) {
	tmpl, err := New("test", WithWebSocketDisabled())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&wsDisabledController{}, AsState(&wsDisabledState{Count: 42}))

	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "Count: 42") {
		t.Errorf("Expected 'Count: 42' in body, got: %s", body)
	}
	if !strings.Contains(body, "<div") {
		t.Errorf("Expected HTML content, got: %s", body)
	}
}

func TestWebSocketDisabled_GETCallsMount(t *testing.T) {
	handler := newWSDisabledHandler(t)

	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "Message: mounted") {
		t.Errorf("Expected 'Message: mounted' in body (Mount should be called), got: %s", body)
	}
}

func TestWebSocketDisabled_POSTActionSuccess(t *testing.T) {
	handler := newWSDisabledHandler(t)

	form := url.Values{}
	form.Set("lvt-action", "Add")
	form.Set("title", "Test item")

	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Errorf("Expected status 303, got %d", rec.Code)
	}

	// Location should be clean (no flash params)
	location := rec.Header().Get("Location")
	if strings.Contains(location, "success=") {
		t.Errorf("Flash message should NOT be in redirect URL, got: %s", location)
	}

	// Flash should be in cookie
	flashCookie := extractFlashCookie(rec)
	if flashCookie == nil {
		t.Fatal("Expected lvt-flash cookie to be set")
	}
	if !strings.Contains(flashCookie.Value, "success=") {
		t.Errorf("Expected 'success=' in flash cookie value, got: %s", flashCookie.Value)
	}
}

func TestWebSocketDisabled_POSTValidationError(t *testing.T) {
	handler := newWSDisabledHandler(t)

	form := url.Values{}
	form.Set("lvt-action", "Add")
	form.Set("title", "")

	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "Title is required") {
		t.Errorf("Expected 'Title is required' in body, got: %s", body)
	}
}

func TestWebSocketDisabled_POSTReturnsJSONForJSClient(t *testing.T) {
	handler := newWSDisabledHandler(t)

	form := url.Values{}
	form.Set("lvt-action", "Increment")

	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	contentType := rec.Header().Get("Content-Type")
	if !strings.Contains(contentType, "application/json") {
		t.Errorf("Expected Content-Type application/json, got %s", contentType)
	}

	var response map[string]interface{}
	if err := json.NewDecoder(rec.Body).Decode(&response); err != nil {
		t.Fatalf("Failed to decode JSON response: %v", err)
	}

	if _, ok := response["tree"]; !ok {
		t.Error("Expected 'tree' key in JSON response")
	}
}

func TestWebSocketDisabled_StatePersistsAcrossRequests(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// Step 1: GET to create session
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie to be set")
	}

	// Step 2: POST with cookie (Increment)
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req = httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Step 3: GET with same cookie to verify state persists
	req = httptest.NewRequest("GET", "/", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, "Count: 1") {
		t.Errorf("Expected 'Count: 1' after increment, got: %s", body)
	}
}

// mountObsState/mountObsController record the Count that Mount observes on each
// request, to verify the persistent-mode HTTP ordering: load from SessionStore →
// Mount → action.
type mountObsState struct {
	Count int `lvt:"persist"`
}

type mountObsController struct {
	mountCounts []int // Count seen at the start of each Mount (calls are sequential in tests)
}

func (c *mountObsController) Mount(s mountObsState, _ *Context) (mountObsState, error) {
	c.mountCounts = append(c.mountCounts, s.Count)
	return s, nil
}

func (c *mountObsController) Increment(s mountObsState, _ *Context) (mountObsState, error) {
	s.Count++
	return s, nil
}

func TestPersistentMode_MountOnPostReceivesPersistedState(t *testing.T) {
	ctrl := &mountObsController{}
	tmpl, err := New("test", WithWebSocketDisabled())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	handler := tmpl.Handle(ctrl, AsState(&mountObsState{}))

	// GET creates the session (Mount sees the initial Count=0).
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("expected session cookie to be set")
	}

	// postIncrement issues an Increment action. In progressive-enhancement mode this
	// is a POST-Redirect-GET, so the POST response is a 303 with no rendered body —
	// state is observed via a follow-up GET (and via the recording Mount).
	postIncrement := func() {
		form := url.Values{}
		form.Set("lvt-action", "Increment")
		r := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "text/html")
		r.AddCookie(cookie)
		handler.ServeHTTP(httptest.NewRecorder(), r)
	}

	getCount := func() string {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Body.String()
	}

	// First POST increments to 1 and persists it.
	postIncrement()
	idxBeforeSecondPost := len(ctrl.mountCounts)

	// Second POST: Mount must receive the persisted Count=1 (load → Mount → action),
	// not a fresh clone with Count=0. This is the core ordering assertion.
	postIncrement()
	if idxBeforeSecondPost >= len(ctrl.mountCounts) {
		t.Fatalf("expected Mount to run during the second POST; mountCounts=%v", ctrl.mountCounts)
	}
	if got := ctrl.mountCounts[idxBeforeSecondPost]; got != 1 {
		t.Errorf("Mount on second POST should receive persisted Count=1, got %d (all observed: %v)", got, ctrl.mountCounts)
	}

	// Both increments persisted end-to-end.
	if body := getCount(); !strings.Contains(body, "Count: 2") {
		t.Errorf("after two increments, expected 'Count: 2', got: %s", body)
	}
}

func TestWithEphemeralSweepTTL(t *testing.T) {
	build := func(opts ...HandleOption) *liveHandler {
		tmpl, err := New("test")
		if err != nil {
			t.Fatalf("New failed: %v", err)
		}
		tmpl, err = tmpl.Parse("<div>{{.Count}}</div>")
		if err != nil {
			t.Fatalf("Parse failed: %v", err)
		}
		return tmpl.Handle(&wsDisabledController{}, AsState(&wsDisabledState{}), opts...).(*liveHandler)
	}

	if got := build().ephemeralSweepTTL; got != defaultEphemeralSweepTTL {
		t.Errorf("unset: ephemeralSweepTTL = %v, want default %v", got, defaultEphemeralSweepTTL)
	}
	if got := build(WithEphemeralSweepTTL(5 * time.Minute)).ephemeralSweepTTL; got != 5*time.Minute {
		t.Errorf("custom: ephemeralSweepTTL = %v, want 5m", got)
	}
	if got := build(WithEphemeralSweepTTL(0)).ephemeralSweepTTL; got != defaultEphemeralSweepTTL {
		t.Errorf("zero: ephemeralSweepTTL = %v, want default %v", got, defaultEphemeralSweepTTL)
	}
	if got := build(WithEphemeralSweepTTL(-time.Second)).ephemeralSweepTTL; got != defaultEphemeralSweepTTL {
		t.Errorf("negative: ephemeralSweepTTL = %v, want default %v", got, defaultEphemeralSweepTTL)
	}
}

func TestSweepInterval(t *testing.T) {
	tests := []struct {
		name      string
		ephemeral bool
		ttl       time.Duration
		want      time.Duration
	}{
		{"persistent keeps default", false, 2 * time.Minute, defaultSweepInterval},
		{"ephemeral long TTL keeps default", true, 30 * time.Minute, defaultSweepInterval},
		{"ephemeral short TTL shrinks to TTL", true, 3 * time.Minute, 3 * time.Minute},
		{"ephemeral tiny TTL floored", true, 5 * time.Second, minSweepInterval},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sweepInterval(tt.ephemeral, tt.ttl); got != tt.want {
				t.Errorf("sweepInterval(%v, %v) = %v, want %v", tt.ephemeral, tt.ttl, got, tt.want)
			}
		})
	}
}

func TestWebSocketDisabled_SessionIsolation(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// Session A: GET to create session
	reqA := httptest.NewRequest("GET", "/", nil)
	recA := httptest.NewRecorder()
	handler.ServeHTTP(recA, reqA)
	cookieA := extractSessionCookie(recA)
	if cookieA == nil {
		t.Fatal("Expected session cookie for session A")
	}

	// Session A: POST Increment
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	reqA = httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	reqA.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqA.Header.Set("Accept", "text/html")
	reqA.AddCookie(cookieA)
	recA = httptest.NewRecorder()
	handler.ServeHTTP(recA, reqA)

	// Session B: GET (no cookie → new session)
	reqB := httptest.NewRequest("GET", "/", nil)
	recB := httptest.NewRecorder()
	handler.ServeHTTP(recB, reqB)

	bodyB := recB.Body.String()
	if !strings.Contains(bodyB, "Count: 0") {
		t.Errorf("Session B should have Count: 0, got: %s", bodyB)
	}

	// Session A: GET to verify count is still 1
	reqA = httptest.NewRequest("GET", "/", nil)
	reqA.AddCookie(cookieA)
	recA = httptest.NewRecorder()
	handler.ServeHTTP(recA, reqA)

	bodyA := recA.Body.String()
	if !strings.Contains(bodyA, "Count: 1") {
		t.Errorf("Session A should have Count: 1, got: %s", bodyA)
	}
}

func TestWebSocketDisabled_WithPEDisabled(t *testing.T) {
	handler := newWSDisabledHandler(t, WithProgressiveEnhancement(false))

	form := url.Values{}
	form.Set("lvt-action", "Increment")

	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", rec.Code)
	}

	contentType := rec.Header().Get("Content-Type")
	if !strings.Contains(contentType, "application/json") {
		t.Errorf("Expected Content-Type application/json when PE disabled, got %s", contentType)
	}
}

func TestWebSocketDisabled_DiffOptimization(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// Step 1: GET to create session
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie to be set")
	}

	// Step 2: First POST — should include statics ("s" key) since it's the
	// first time the cached HTTP template renders via ExecuteUpdates
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req = httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("First POST: expected status 200, got %d", rec.Code)
	}

	var firstResp map[string]interface{}
	if err := json.NewDecoder(rec.Body).Decode(&firstResp); err != nil {
		t.Fatalf("First POST: failed to decode JSON: %v", err)
	}

	firstTree, ok := firstResp["tree"].(map[string]interface{})
	if !ok {
		t.Fatal("First POST: expected 'tree' to be an object")
	}

	if !send.InternStatics(firstTree) {
		t.Error("First POST: expected statics ('s' key) in tree for initial render")
	}

	// Step 3: Second POST — should NOT include statics (diff only)
	form = url.Values{}
	form.Set("lvt-action", "Increment")
	req = httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("Second POST: expected status 200, got %d", rec.Code)
	}

	var secondResp map[string]interface{}
	if err := json.NewDecoder(rec.Body).Decode(&secondResp); err != nil {
		t.Fatalf("Second POST: failed to decode JSON: %v", err)
	}

	secondTree, ok := secondResp["tree"].(map[string]interface{})
	if !ok {
		t.Fatal("Second POST: expected 'tree' to be an object")
	}

	if send.InternStatics(secondTree) {
		t.Error("Second POST: expected NO statics in tree (diff optimization); got statics — this means the HTTP template cache is not working")
	}
}

func TestWebSocketDisabled_GETReturnsJSONForJSClient(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// GET HTML first to create session
	getReq := httptest.NewRequest("GET", "/", nil)
	getReq.Header.Set("Accept", "text/html")
	getW := httptest.NewRecorder()
	handler.ServeHTTP(getW, getReq)
	cookie := extractSessionCookie(getW)

	// GET with Accept: application/json (like the JS client in HTTP mode)
	jsonReq := httptest.NewRequest("GET", "/", nil)
	jsonReq.Header.Set("Accept", "application/json")
	if cookie != nil {
		jsonReq.AddCookie(cookie)
	}
	jsonW := httptest.NewRecorder()
	handler.ServeHTTP(jsonW, jsonReq)

	if jsonW.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", jsonW.Code)
	}

	ct := jsonW.Header().Get("Content-Type")
	if !strings.Contains(ct, "application/json") {
		t.Fatalf("Expected Content-Type application/json, got %q", ct)
	}

	var resp struct {
		Tree map[string]any `json:"tree"`
		Meta *struct {
			Success bool `json:"success"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(jsonW.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to unmarshal JSON response: %v", err)
	}

	if resp.Tree == nil {
		t.Fatal("Expected tree in JSON response")
	}
	if resp.Meta == nil || !resp.Meta.Success {
		t.Fatal("Expected meta.success=true in JSON response")
	}
}

func TestWebSocketDisabled_MultiTabDiffCorrectness(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// Create a session via GET
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}

	// Tab A: POST Increment (first action — response includes statics)
	postWithCookie := func(action string) *httptest.ResponseRecorder {
		form := url.Values{}
		form.Set("lvt-action", action)
		r := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "application/json")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	recA1 := postWithCookie("Increment")
	if recA1.Code != http.StatusOK {
		t.Fatalf("Tab A first POST: expected 200, got %d", recA1.Code)
	}

	// Tab B: POST Increment (same session, simulating second tab)
	// Should still return a valid tree (diff against Tab A's last state)
	recB1 := postWithCookie("Increment")
	if recB1.Code != http.StatusOK {
		t.Fatalf("Tab B POST: expected 200, got %d", recB1.Code)
	}

	var respB map[string]interface{}
	if err := json.NewDecoder(recB1.Body).Decode(&respB); err != nil {
		t.Fatalf("Tab B: failed to decode JSON: %v", err)
	}

	tree, ok := respB["tree"].(map[string]interface{})
	if !ok {
		t.Fatal("Tab B: expected 'tree' object in response")
	}

	// The response must be valid JSON with a tree — regardless of whether
	// it contains statics or not. In HTTP mode, tabs share diff state via
	// a per-groupID cache. The serialized mutex ensures no data races.
	// The client handles both full trees and diffs correctly.
	if len(tree) == 0 {
		t.Error("Tab B: expected non-empty tree")
	}

	meta, ok := respB["meta"].(map[string]interface{})
	if !ok {
		t.Fatal("Tab B: expected 'meta' object in response")
	}
	if success, _ := meta["success"].(bool); !success {
		t.Error("Tab B: expected meta.success=true")
	}

	// Tab A: POST again — should still produce a valid diff
	recA2 := postWithCookie("Increment")
	if recA2.Code != http.StatusOK {
		t.Fatalf("Tab A second POST: expected 200, got %d", recA2.Code)
	}

	var respA2 map[string]interface{}
	if err := json.NewDecoder(recA2.Body).Decode(&respA2); err != nil {
		t.Fatalf("Tab A second POST: failed to decode JSON: %v", err)
	}
	if _, ok := respA2["tree"].(map[string]interface{}); !ok {
		t.Fatal("Tab A second POST: expected 'tree' object")
	}
}

// ============================================================================
// HTTP Template Cache Sweep Tests
// ============================================================================

func TestHTTPTemplateSweep_CleansStaleEntries(t *testing.T) {
	store := NewMemorySessionStore()
	tmpl, err := New("test", WithWebSocketDisabled(), WithSessionStore(store))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&wsDisabledController{}, AsState(&wsDisabledState{}))

	lh := handler.(*liveHandler)

	// Step 1: GET to create session
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}

	// Step 2: POST to populate httpTemplates cache
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req = httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Verify cache entry exists
	if _, ok := lh.httpTemplates.Load(cookie.Value); !ok {
		t.Fatal("Expected httpTemplates cache entry after POST")
	}

	// Step 3: Delete session from store (simulates expiry)
	store.Delete(t.Context(), cookie.Value)

	// Step 4: Run sweep
	lh.sweepStaleHTTPTemplates()

	// Step 5: Verify cache entry was cleaned up
	if _, ok := lh.httpTemplates.Load(cookie.Value); ok {
		t.Error("Expected httpTemplates cache entry to be swept after session deletion")
	}
}

func TestHTTPTemplateSweep_PreservesActiveSessions(t *testing.T) {
	store := NewMemorySessionStore()
	tmpl, err := New("test", WithWebSocketDisabled(), WithSessionStore(store))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&wsDisabledController{}, AsState(&wsDisabledState{}))

	lh := handler.(*liveHandler)

	// Create two sessions
	req1 := httptest.NewRequest("GET", "/", nil)
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	cookie1 := extractSessionCookie(rec1)

	req2 := httptest.NewRequest("GET", "/", nil)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	cookie2 := extractSessionCookie(rec2)

	// POST on both to populate cache
	for _, cookie := range []*http.Cookie{cookie1, cookie2} {
		form := url.Values{}
		form.Set("lvt-action", "Increment")
		req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}

	// Delete only session 1
	store.Delete(t.Context(), cookie1.Value)

	// Run sweep
	lh.sweepStaleHTTPTemplates()

	// Session 1 should be swept
	if _, ok := lh.httpTemplates.Load(cookie1.Value); ok {
		t.Error("Expected session 1 cache entry to be swept")
	}

	// Session 2 should be preserved
	if _, ok := lh.httpTemplates.Load(cookie2.Value); !ok {
		t.Error("Expected session 2 cache entry to be preserved")
	}
}

func TestHTTPTemplateSweep_CleansOrphanedLastPaths(t *testing.T) {
	store := NewMemorySessionStore()
	tmpl, err := New("test", WithWebSocketDisabled(), WithSessionStore(store))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&wsDisabledController{}, AsState(&wsDisabledState{}))

	lh := handler.(*liveHandler)

	// Step 1: GET to create session (populates httpLastPaths but NOT httpTemplates)
	req := httptest.NewRequest("GET", "/page-a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}

	// Verify httpLastPaths was populated
	if _, ok := lh.httpLastPaths.Load(cookie.Value); !ok {
		t.Fatal("Expected httpLastPaths entry after GET")
	}

	// Verify httpTemplates was NOT populated (GET-only session)
	if _, ok := lh.httpTemplates.Load(cookie.Value); ok {
		t.Fatal("Did not expect httpTemplates entry for GET-only session")
	}

	// Step 2: Delete session from store (simulates expiry)
	store.Delete(t.Context(), cookie.Value)

	// Step 3: Run sweep
	lh.sweepStaleHTTPTemplates()

	// Step 4: Verify orphaned httpLastPaths entry was cleaned up
	if _, ok := lh.httpLastPaths.Load(cookie.Value); ok {
		t.Error("Expected orphaned httpLastPaths entry to be swept after session deletion")
	}
}

func TestWebSocketDisabled_ConcurrentPOSTsSameSession(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// Create session
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}

	// Send concurrent POSTs (simulates multiple tabs)
	const concurrency = 10
	errs := make(chan error, concurrency)

	for i := 0; i < concurrency; i++ {
		go func() {
			form := url.Values{}
			form.Set("lvt-action", "Increment")
			r := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Accept", "application/json")
			r.AddCookie(cookie)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				errs <- errors.New("expected status 200, got " + http.StatusText(w.Code))
				return
			}

			var resp map[string]interface{}
			if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
				errs <- err
				return
			}
			if _, ok := resp["tree"]; !ok {
				errs <- errors.New("expected 'tree' in response")
				return
			}
			errs <- nil
		}()
	}

	for i := 0; i < concurrency; i++ {
		if err := <-errs; err != nil {
			t.Errorf("Concurrent POST failed: %v", err)
		}
	}

	// Verify state advanced (exact count depends on scheduling — concurrent
	// POSTs load the same state, so last-writer-wins is expected for HTTP).
	// The key assertion is: no races, all responses valid, count > 0.
	req = httptest.NewRequest("GET", "/", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	if strings.Contains(body, "Count: 0") {
		t.Error("Expected count > 0 after concurrent increments, still at 0")
	}
}

func TestWebSocketDisabled_POSTToDifferentPathDoesNotResetState(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// Step 1: GET /page-a — creates session
	req := httptest.NewRequest("GET", "/page-a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}

	// Step 2: POST /page-a — increment count
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req = httptest.NewRequest("POST", "/page-a", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Step 3: POST to /page-a/action (different path) — should NOT reset state
	form = url.Values{}
	form.Set("lvt-action", "Increment")
	req = httptest.NewRequest("POST", "/page-a/action", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Step 4: GET /page-a — state should still reflect both increments (count=2)
	req = httptest.NewRequest("GET", "/page-a", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	if !strings.Contains(body, "Count: 2") {
		t.Errorf("POST to different path should not reset state: expected 'Count: 2', got: %s", body)
	}
}

func TestWebSocketDisabled_ConcurrentPathChanges(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// Create session via GET /page-a
	req := httptest.NewRequest("GET", "/page-a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}

	// Increment count on /page-a
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req = httptest.NewRequest("POST", "/page-a", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Concurrent GETs to different paths — should not race
	const concurrency = 10
	errs := make(chan error, concurrency)

	for i := 0; i < concurrency; i++ {
		path := "/page-a"
		if i%2 == 1 {
			path = "/page-b"
		}
		go func(p string) {
			r := httptest.NewRequest("GET", p, nil)
			r.AddCookie(cookie)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				errs <- errors.New("expected status 200 for " + p)
				return
			}
			errs <- nil
		}(path)
	}

	for i := 0; i < concurrency; i++ {
		if err := <-errs; err != nil {
			t.Errorf("Concurrent path change failed: %v", err)
		}
	}
}

func TestWebSocketDisabled_PathChangeResetsState(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// Step 1: GET /page-a — creates session
	req := httptest.NewRequest("GET", "/page-a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}
	if !strings.Contains(rec.Body.String(), "Count: 0") {
		t.Errorf("Expected 'Count: 0' on initial load, got: %s", rec.Body.String())
	}

	// Step 2: POST /page-a — increment count
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req = httptest.NewRequest("POST", "/page-a", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Step 3: GET /page-a — same path, state should persist
	req = httptest.NewRequest("GET", "/page-a", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	if !strings.Contains(body, "Count: 1") {
		t.Errorf("Same path: expected 'Count: 1', got: %s", body)
	}

	// Step 4: GET /page-b — different path, state should reset (fresh Mount)
	req = httptest.NewRequest("GET", "/page-b", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body = rec.Body.String()
	if !strings.Contains(body, "Count: 0") {
		t.Errorf("Different path: expected 'Count: 0' (fresh state), got: %s", body)
	}
	if !strings.Contains(body, "Message: mounted") {
		t.Errorf("Different path: expected 'Message: mounted' (Mount called), got: %s", body)
	}
}

func TestWebSocketDisabled_TrailingSlashDoesNotResetState(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// Step 1: GET /page-a — creates session
	req := httptest.NewRequest("GET", "/page-a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}

	// Step 2: POST /page-a — increment count
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req = httptest.NewRequest("POST", "/page-a", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Step 3: GET /page-a/ (trailing slash) — same path after normalization,
	// state should persist and NOT reset.
	req = httptest.NewRequest("GET", "/page-a/", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	if !strings.Contains(body, "Count: 1") {
		t.Errorf("Trailing slash: expected 'Count: 1' (same path), got: %s", body)
	}
}

func TestWebSocketDisabled_ErrorsDoNotLeakAcrossRoutes(t *testing.T) {
	handler := newWSDisabledHandler(t)

	// Step 1: GET /page-a — creates session, no errors
	req := httptest.NewRequest("GET", "/page-a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "Error:") {
		t.Errorf("Initial GET should have no errors, got: %s", body)
	}

	// Step 2: POST /page-a with empty title — triggers validation error
	form := url.Values{}
	form.Set("lvt-action", "Add")
	form.Set("title", "")
	req = httptest.NewRequest("POST", "/page-a", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", rec.Code)
	}
	body = rec.Body.String()
	if !strings.Contains(body, "Error: Title is required") {
		t.Errorf("POST with empty title should show error, got: %s", body)
	}

	// Step 3: GET /page-a — same route, errors should be gone (fresh request)
	req = httptest.NewRequest("GET", "/page-a", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", rec.Code)
	}
	body = rec.Body.String()
	if strings.Contains(body, "Error:") {
		t.Errorf("GET after POST error should have no errors, got: %s", body)
	}
	if !strings.Contains(body, "Count: 0") {
		t.Errorf("State should be intact after failed POST, got: %s", body)
	}

	// Step 4: GET /page-b — different route, no errors should leak
	req = httptest.NewRequest("GET", "/page-b", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", rec.Code)
	}
	body = rec.Body.String()
	if strings.Contains(body, "Error:") {
		t.Errorf("GET on different route should have no errors, got: %s", body)
	}
	if !strings.Contains(body, "Count: 0") {
		t.Errorf("Different route should have fresh state, got: %s", body)
	}
	if !strings.Contains(body, "Message: mounted") {
		t.Errorf("Different route should call Mount, got: %s", body)
	}
}

func TestWebSocketDisabled_ErrorsDoNotLeakAcrossRoutes_JSONClient(t *testing.T) {
	type jsonResponse struct {
		Tree map[string]any `json:"tree"`
		Meta *struct {
			Success bool              `json:"success"`
			Errors  map[string]string `json:"errors"`
		} `json:"meta"`
	}

	handler := newWSDisabledHandler(t)

	// Step 1: GET /page-a (HTML first to create session before JSON requests)
	req := httptest.NewRequest("GET", "/page-a", nil)
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", rec.Code)
	}
	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}

	// Step 2: POST /page-a with empty title (JSON) — should return errors in meta
	form := url.Values{}
	form.Set("lvt-action", "Add")
	form.Set("title", "")
	req = httptest.NewRequest("POST", "/page-a", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", rec.Code)
	}
	var resp jsonResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("Failed to unmarshal JSON response: %v", err)
	}
	if resp.Meta == nil {
		t.Fatal("Expected meta in response")
	}
	if resp.Meta.Success {
		t.Error("Expected meta.success=false for validation error")
	}
	if resp.Meta.Errors["title"] != "Title is required" {
		t.Errorf("Expected title error, got errors: %v", resp.Meta.Errors)
	}

	// Step 3: POST /page-a with valid title (JSON) — errors should clear
	form = url.Values{}
	form.Set("lvt-action", "Add")
	form.Set("title", "hello")
	req = httptest.NewRequest("POST", "/page-a", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", rec.Code)
	}
	var resp2 jsonResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("Failed to unmarshal JSON response: %v", err)
	}
	if resp2.Meta == nil {
		t.Fatal("Expected meta in response")
	}
	if !resp2.Meta.Success {
		t.Error("Expected meta.success=true after valid submission")
	}
	if len(resp2.Meta.Errors) > 0 {
		t.Errorf("Expected no errors after valid submission, got: %v", resp2.Meta.Errors)
	}

	// Step 4: GET /page-b (JSON) — no errors should leak to different route
	req = httptest.NewRequest("GET", "/page-b", nil)
	req.Header.Set("Accept", "application/json")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200, got %d", rec.Code)
	}
	var resp3 jsonResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp3); err != nil {
		t.Fatalf("Failed to unmarshal JSON response: %v", err)
	}
	if resp3.Meta == nil {
		t.Fatal("Expected meta in response")
	}
	if !resp3.Meta.Success {
		t.Error("Expected meta.success=true on different route GET")
	}
	if len(resp3.Meta.Errors) > 0 {
		t.Errorf("Expected no errors on different route, got: %v", resp3.Meta.Errors)
	}
}

// failingMountController fails Mount on demand via a channel signal.
type failingMountController struct {
	failNext chan struct{}
}

func (c *failingMountController) Mount(state wsDisabledState, ctx *Context) (wsDisabledState, error) {
	select {
	case <-c.failNext:
		return state, errors.New("mount failed")
	default:
		state.Message = "mounted"
		return state, nil
	}
}

func (c *failingMountController) Increment(state wsDisabledState, ctx *Context) (wsDisabledState, error) {
	state.Count++
	return state, nil
}

func TestWebSocketDisabled_PathChangeMountFailureRetry(t *testing.T) {
	ctrl := &failingMountController{failNext: make(chan struct{}, 1)}

	tmpl, err := New("test", WithWebSocketDisabled())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>Count: {{.Count}}{{if .Message}} Message: {{.Message}}{{end}}</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	handler := tmpl.Handle(ctrl, AsState(&wsDisabledState{}))

	// Step 1: GET /page-a — creates session
	req := httptest.NewRequest("GET", "/page-a", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	cookie := extractSessionCookie(rec)
	if cookie == nil {
		t.Fatal("Expected session cookie")
	}

	// Step 2: POST /page-a to increment count to 1
	// This ensures stale state differs from fresh state, so the retry
	// assertion can distinguish "Mount was called" from "used stale state".
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req = httptest.NewRequest("POST", "/page-a", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// Verify count is 1
	req = httptest.NewRequest("GET", "/page-a", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "Count: 1") {
		t.Fatalf("Expected Count: 1 after increment, got: %s", rec.Body.String())
	}

	// Step 3: Make next Mount fail, then GET /page-b (triggers path change)
	ctrl.failNext <- struct{}{}
	req = httptest.NewRequest("GET", "/page-b", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("Expected 500 on Mount failure, got %d", rec.Code)
	}

	// Step 4: Retry GET /page-b — Mount should succeed this time because
	// httpLastPaths still holds "/page-a", allowing path-change re-detection.
	// If the rollback is broken, the retry would use stale state (Count: 1).
	req = httptest.NewRequest("GET", "/page-b", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Expected 200 on retry, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Count: 0") {
		t.Errorf("Retry should have fresh state with Count: 0 (Mount called), got: %s", body)
	}
	if !strings.Contains(body, "Message: mounted") {
		t.Errorf("Retry should call Mount, got: %s", body)
	}
}

// ============================================================================
// Capabilities Detection Tests
// ============================================================================

type capState struct {
	Name string
}

type capControllerWithChange struct{}

func (c *capControllerWithChange) Change(state capState, ctx *Context) (capState, error) {
	return state, nil
}

type capControllerWithoutChange struct{}

func (c *capControllerWithoutChange) Submit(state capState, ctx *Context) (capState, error) {
	return state, nil
}

type capControllerWithValidate struct{}

func (c *capControllerWithValidate) Validate(state capState, ctx *Context) (capState, error) {
	return state, nil
}

type capControllerWithChangeAndValidate struct{}

func (c *capControllerWithChangeAndValidate) Change(state capState, ctx *Context) (capState, error) {
	return state, nil
}

func (c *capControllerWithChangeAndValidate) Validate(state capState, ctx *Context) (capState, error) {
	return state, nil
}

// readCapabilities returns the capabilities slice from the initial render meta
// (see readInitialMeta in attribute_census_test.go for the probe itself). Any
// nil return signals that capabilities was omitted.
func readCapabilities(t *testing.T, handler http.Handler) []interface{} {
	t.Helper()
	caps, _ := readInitialMeta(t, handler)["capabilities"].([]interface{})
	return caps
}

func capsContain(caps []interface{}, name string) bool {
	for _, c := range caps {
		if c == name {
			return true
		}
	}
	return false
}

func TestHandle_CapabilitiesInInitialRender(t *testing.T) {
	tmpl, err := New("test", WithProgressiveEnhancement(false))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&capControllerWithChange{}, AsState(&capState{Name: "test"}))

	caps := readCapabilities(t, handler)
	if len(caps) != 1 || caps[0] != "change" {
		t.Errorf("Expected capabilities=[\"change\"], got %v", caps)
	}
}

func TestHandle_NoCapabilitiesWithoutChangeMethod(t *testing.T) {
	// Disable progressive enhancement so the only candidate capability is
	// "change". With it disabled and no Change() method, no capabilities
	// should be advertised.
	tmpl, err := New("test", WithProgressiveEnhancement(false))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&capControllerWithoutChange{}, AsState(&capState{Name: "test"}))

	caps := readCapabilities(t, handler)
	if caps != nil {
		t.Errorf("Expected capabilities to be omitted, got %v", caps)
	}
}

func TestHandle_CapabilitiesInWebSocketInitialRender(t *testing.T) {
	tmpl, err := New("test", WithProgressiveEnhancement(false))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &capControllerWithChange{}
	state := AsState(&capState{Name: "test"})

	handler := tmpl.Handle(ctrl, state)

	server := httptest.NewServer(handler)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer func() {
		if err := ws.Close(); err != nil {
			t.Logf("WebSocket close error: %v", err)
		}
	}()

	_, msg, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("WebSocket read failed: %v", err)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(msg, &resp); err != nil {
		t.Fatalf("Failed to parse WebSocket response: %v", err)
	}

	meta, ok := resp["meta"].(map[string]interface{})
	if !ok {
		t.Fatal("Expected meta field in WebSocket initial render")
	}

	caps, ok := meta["capabilities"].([]interface{})
	if !ok {
		t.Fatal("Expected capabilities array in WebSocket initial render meta")
	}

	if len(caps) != 1 || caps[0] != "change" {
		t.Errorf("Expected capabilities=[\"change\"], got %v", caps)
	}
}

func TestHandle_CapabilitiesValidateDetected(t *testing.T) {
	tmpl, err := New("test", WithProgressiveEnhancement(false))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&capControllerWithValidate{}, AsState(&capState{Name: "test"}))

	caps := readCapabilities(t, handler)
	if !capsContain(caps, "validate") {
		t.Errorf("Expected capabilities to include \"validate\", got %v", caps)
	}
	if capsContain(caps, "change") {
		t.Errorf("Did not expect \"change\" without Change() method, got %v", caps)
	}
}

func TestHandle_CapabilitiesValidateAndChange(t *testing.T) {
	tmpl, err := New("test", WithProgressiveEnhancement(false))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&capControllerWithChangeAndValidate{}, AsState(&capState{Name: "test"}))

	caps := readCapabilities(t, handler)
	if !capsContain(caps, "change") || !capsContain(caps, "validate") {
		t.Errorf("Expected both \"change\" and \"validate\", got %v", caps)
	}
}

func TestHandle_CapabilitiesValidateOmittedWithoutMethod(t *testing.T) {
	tmpl, err := New("test", WithProgressiveEnhancement(false))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&capControllerWithChange{}, AsState(&capState{Name: "test"}))

	caps := readCapabilities(t, handler)
	if capsContain(caps, "validate") {
		t.Errorf("Did not expect \"validate\" without Validate() method, got %v", caps)
	}
}

func TestHandle_CapabilitiesUploadDetected(t *testing.T) {
	tmpl, err := New("test",
		WithProgressiveEnhancement(false),
		WithUpload("attachment", UploadConfig{}),
	)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&capControllerWithoutChange{}, AsState(&capState{Name: "test"}))

	caps := readCapabilities(t, handler)
	if !capsContain(caps, "upload") {
		t.Errorf("Expected capabilities to include \"upload\", got %v", caps)
	}
}

func TestHandle_CapabilitiesUploadOmittedWithoutConfig(t *testing.T) {
	tmpl, err := New("test", WithProgressiveEnhancement(false))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&capControllerWithChange{}, AsState(&capState{Name: "test"}))

	caps := readCapabilities(t, handler)
	if capsContain(caps, "upload") {
		t.Errorf("Did not expect \"upload\" without UploadConfigs, got %v", caps)
	}
}

func TestHandle_CapabilitiesProgressiveEnhancementDefault(t *testing.T) {
	// ProgressiveEnhancement defaults to true and is advertised whenever the
	// option is enabled.
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&capControllerWithoutChange{}, AsState(&capState{Name: "test"}))

	caps := readCapabilities(t, handler)
	if !capsContain(caps, "progressive_enhancement") {
		t.Errorf("Expected capabilities to include \"progressive_enhancement\" by default, got %v", caps)
	}
}

func TestHandle_CapabilitiesProgressiveEnhancementDisabled(t *testing.T) {
	tmpl, err := New("test", WithProgressiveEnhancement(false))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&capControllerWithoutChange{}, AsState(&capState{Name: "test"}))

	caps := readCapabilities(t, handler)
	if capsContain(caps, "progressive_enhancement") {
		t.Errorf("Did not expect \"progressive_enhancement\" when disabled, got %v", caps)
	}
}

// fixedGroupAuthHandle always returns the same groupID.
type fixedGroupAuthHandle struct {
	groupID string
}

func (a *fixedGroupAuthHandle) Identify(_ *http.Request) (string, error) { return "", nil }
func (a *fixedGroupAuthHandle) GetSessionGroup(_ *http.Request, _ string) (string, error) {
	return a.groupID, nil
}

// TestFaviconDoesNotResetState verifies that browser requests for /favicon.ico
// do not trigger pathChanged logic and wipe session state (#276).
func TestFaviconDoesNotResetState(t *testing.T) {
	auth := &fixedGroupAuthHandle{groupID: "favicon-test"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testHandleController{}
	handler := tmpl.Handle(ctrl, AsState(&testHandleState{}))

	server := httptest.NewServer(handler)
	defer server.Close()

	// 1. GET / — establishes session
	resp, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Logf("body close: %v", err)
	}

	// 2. POST increment — updates state (Count becomes 1)
	form := url.Values{}
	form.Set("lvt-action", "increment")
	resp, err = http.Post(server.URL+"/", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("POST failed: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Logf("body close: %v", err)
	}

	// 3. GET /favicon.ico — must NOT reset state
	resp, err = http.Get(server.URL + "/favicon.ico")
	if err != nil {
		t.Fatalf("GET /favicon.ico failed: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Logf("body close: %v", err)
	}

	// 4. GET / — should see incremented state, not fresh state
	resp, err = http.Get(server.URL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Logf("body close: %v", err)
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("Read body failed: %v", err)
	}

	if !strings.Contains(string(body), ">1<") {
		t.Errorf("Expected state to be preserved (Count=1) after /favicon.ico, got body: %s", string(body))
	}
}

func TestHandle_NoCapabilitiesInWebSocketWithoutChangeMethod(t *testing.T) {
	// Disable progressive enhancement so the only candidate capability is
	// "change". With it disabled and no Change() method, no capabilities
	// should be advertised.
	tmpl, err := New("test", WithProgressiveEnhancement(false))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Name}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &capControllerWithoutChange{}
	state := AsState(&capState{Name: "test"})

	handler := tmpl.Handle(ctrl, state)

	server := httptest.NewServer(handler)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer func() {
		if err := ws.Close(); err != nil {
			t.Logf("WebSocket close error: %v", err)
		}
	}()

	_, msg, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("WebSocket read failed: %v", err)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(msg, &resp); err != nil {
		t.Fatalf("Failed to parse WebSocket response: %v", err)
	}

	meta, ok := resp["meta"].(map[string]interface{})
	if !ok {
		t.Fatal("Expected meta field in WebSocket initial render")
	}

	if _, exists := meta["capabilities"]; exists {
		t.Error("Expected capabilities to be omitted when controller has no Change() method")
	}
}

// ============================================================================
// Per-Connection State Persistence Tests (#289)
// ============================================================================

// reconnectWSRaw closes an existing connection, waits briefly for server-side
// cleanup, then connects a new one. Returns the new connection and its initial
// render message.
func reconnectWSRaw(t *testing.T, wsURL string, old *websocket.Conn) (*websocket.Conn, []byte) {
	t.Helper()
	if err := old.Close(); err != nil {
		t.Logf("old connection close: %v", err)
	}
	// Brief pause for server-side unregister to complete before reconnecting.
	time.Sleep(50 * time.Millisecond)
	return connectWSRaw(t, wsURL)
}

// connectWSRaw connects and returns the raw initial render message.
func connectWSRaw(t *testing.T, wsURL string) (*websocket.Conn, []byte) {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	if err := ws.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline failed: %v", err)
	}
	_, msg, err := ws.ReadMessage()
	if err != nil {
		if closeErr := ws.Close(); closeErr != nil {
			t.Logf("WebSocket close error: %v", closeErr)
		}
		t.Fatalf("Failed to read initial render: %v", err)
	}
	return ws, msg
}

// treeDynamic extracts a dynamic value by key from a WS response tree.
func treeDynamic(t *testing.T, raw []byte, key string) string {
	t.Helper()
	var resp map[string]interface{}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("Failed to parse WS response: %v", err)
	}
	tree, ok := resp["tree"].(map[string]interface{})
	if !ok {
		t.Fatalf("Expected tree field in response, got: %s", string(raw))
	}
	val, ok := tree[key]
	if !ok {
		t.Fatalf("Expected key %q in tree, got: %v", key, tree)
	}
	return fmt.Sprintf("%v", val)
}

// TestPerConnectionState_WSActionPersistsToStore verifies that WebSocket action
// state changes in per-connection mode are persisted to SessionStore, so a page
// refresh (new WS connection) gets the updated state, not fresh initial state.
func TestPerConnectionState_WSActionPersistsToStore(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "persist-test"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testHandleController{}
	handler := tmpl.Handle(ctrl, AsState(&testHandleState{}))

	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"

	// 1. Connect WS1 and verify initial render has Count: 0
	ws1, initialMsg := connectWSRaw(t, wsURL)
	if v := treeDynamic(t, initialMsg, "0"); v != "0" {
		t.Fatalf("Expected initial Count=0, got dynamic 0=%q", v)
	}

	// 2. Send increment action
	actionMsg, _ := json.Marshal(map[string]interface{}{
		"action": "increment",
		"data":   map[string]interface{}{},
	})
	if err := ws1.WriteMessage(websocket.TextMessage, actionMsg); err != nil {
		t.Fatalf("WS1 write failed: %v", err)
	}

	// 3. Read action response — should reflect Count: 1
	if err := ws1.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline failed: %v", err)
	}
	_, actionResp, err := ws1.ReadMessage()
	if err != nil {
		t.Fatalf("WS1 read action response failed: %v", err)
	}
	if v := treeDynamic(t, actionResp, "0"); v != "1" {
		t.Fatalf("Expected action response Count=1, got dynamic 0=%q", v)
	}

	// 4. Close WS1 and reconnect (simulates page refresh)
	ws2, reconnectMsg := reconnectWSRaw(t, wsURL, ws1)
	defer func() {
		if err := ws2.Close(); err != nil {
			t.Logf("ws2 close error: %v", err)
		}
	}()

	// 5. Verify the reconnected WS sees Count: 1, not Count: 0
	if v := treeDynamic(t, reconnectMsg, "0"); v != "1" {
		t.Errorf("State NOT persisted: expected Count=1 on reconnect, got dynamic 0=%q. Full response: %s", v, string(reconnectMsg))
	}
}

// TestPerConnectionState_ActionPersistsAcrossReconnect verifies that state changes
// from WS actions are persisted, so reconnection sees updated state.
// Uses Count (not Message) because Mount() overwrites Message on every connect.
func TestPerConnectionState_ActionPersistsAcrossReconnect(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "dispatch-persist-test"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}} - {{.Message}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testHandleController{}
	handler := tmpl.Handle(ctrl, AsState(&testHandleState{}))

	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"

	// 1. Connect and increment
	ws1, _ := connectWSRaw(t, wsURL)
	actionMsg, _ := json.Marshal(map[string]interface{}{
		"action": "increment",
		"data":   map[string]interface{}{},
	})
	if err := ws1.WriteMessage(websocket.TextMessage, actionMsg); err != nil {
		t.Fatalf("WS1 write failed: %v", err)
	}
	if err := ws1.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline failed: %v", err)
	}
	_, actionResp, err := ws1.ReadMessage()
	if err != nil {
		t.Fatalf("WS1 read failed: %v", err)
	}
	if v := treeDynamic(t, actionResp, "0"); v != "1" {
		t.Fatalf("Expected Count=1 in action response, got %q", v)
	}

	// 2. Reconnect — persisted state should survive (Count=1)
	ws2, reconnectMsg := reconnectWSRaw(t, wsURL, ws1)
	defer func() {
		if err := ws2.Close(); err != nil {
			t.Logf("ws2 close: %v", err)
		}
	}()

	if v := treeDynamic(t, reconnectMsg, "0"); v != "1" {
		t.Errorf("Action state NOT persisted: expected Count=1, got %q. Full: %s", v, string(reconnectMsg))
	}
}

// TestPerConnectionState_NoAutoFanOut verifies that a controller with no
// Subscribe in Mount and no lvt:"persist,sync" field produces no automatic peer
// dispatch: WS2 does NOT receive an update when WS1 performs an action. Only an
// lvt:"persist,sync" field follows the session's other tabs (tab_sync_test.go);
// anything else needs the Subscribe(SelfTopic())+Publish pattern.
func TestPerConnectionState_NoAutoFanOut(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "no-auto-fanout-test"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testEphemeralController{}
	handler := tmpl.Handle(ctrl, AsState(&testEphemeralState{}))

	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"

	// Connect two WS clients
	ws1 := connectWS(t, wsURL)
	defer func() {
		if err := ws1.Close(); err != nil {
			t.Logf("ws1 close: %v", err)
		}
	}()
	ws2 := connectWS(t, wsURL)
	defer func() {
		if err := ws2.Close(); err != nil {
			t.Logf("ws2 close: %v", err)
		}
	}()

	// WS1 sends increment action
	actionMsg, _ := json.Marshal(map[string]interface{}{
		"action": "increment",
		"data":   map[string]interface{}{},
	})
	if err := ws1.WriteMessage(websocket.TextMessage, actionMsg); err != nil {
		t.Fatalf("WS1 write failed: %v", err)
	}

	// WS1 should receive its own action response
	if err := ws1.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline failed: %v", err)
	}
	_, _, err = ws1.ReadMessage()
	if err != nil {
		t.Fatalf("WS1 should have received action response: %v", err)
	}

	// WS2 should NOT receive any auto-broadcast update
	if err := ws2.SetReadDeadline(time.Now().Add(300 * time.Millisecond)); err != nil {
		t.Fatalf("SetReadDeadline failed: %v", err)
	}
	_, _, err = ws2.ReadMessage()
	if err == nil {
		t.Error("WS2 should NOT receive auto-broadcast in per-connection mode")
	}
}

// fixedUserAuth returns a fixed groupID and userID for server action tests.
type fixedUserAuth struct {
	groupID string
	userID  string
}

func (a *fixedUserAuth) Identify(_ *http.Request) (string, error) { return a.userID, nil }
func (a *fixedUserAuth) GetSessionGroup(_ *http.Request, _ string) (string, error) {
	return a.groupID, nil
}

// TestPerConnectionState_ServerActionPersists verifies that server-initiated
// actions (via PubSub/TriggerAction) persist state in per-connection mode.
func TestPerConnectionState_ServerActionPersists(t *testing.T) {
	testutil.SkipIfNoDocker(t)

	client := testutil.GetTestRedisClient(t)

	// Two separate broadcasters: one subscribes (handler), one publishes.
	// Same Redis, different instance IDs (RedisBroadcaster skips own-instance messages).
	subscriber := pubsub.NewRedisBroadcaster(client)
	defer func() {
		if err := subscriber.Close(); err != nil {
			t.Logf("subscriber close: %v", err)
		}
	}()
	publisher := pubsub.NewRedisBroadcaster(client)
	defer func() {
		if err := publisher.Close(); err != nil {
			t.Logf("publisher close: %v", err)
		}
	}()

	auth := &fixedUserAuth{groupID: "server-action-test", userID: "test-user"}

	tmpl, err := New("test",
		WithAuthenticator(auth),
		WithPubSubBroadcaster(subscriber),
	)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testHandleController{}
	handler := tmpl.Handle(ctrl, AsState(&testHandleState{}))

	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"

	// 1. Connect WS and read initial render
	ws1, initialMsg := connectWSRaw(t, wsURL)
	defer func() {
		if err := ws1.Close(); err != nil {
			t.Logf("ws1 close: %v", err)
		}
	}()

	if v := treeDynamic(t, initialMsg, "0"); v != "0" {
		t.Fatalf("Expected initial Count=0, got dynamic 0=%q", v)
	}

	// 2. Publish a server action that increments the counter
	if err := publisher.PublishServerAction("test-user", "increment", nil); err != nil {
		t.Fatalf("PublishServerAction failed: %v", err)
	}

	// 3. WS1 should receive the server action update
	update := readWSUpdate(t, ws1, 5*time.Second)
	tree, ok := update["tree"].(map[string]interface{})
	if !ok {
		t.Fatalf("Expected tree in server action update, got: %v", update)
	}
	if v := fmt.Sprintf("%v", tree["0"]); v != "1" {
		t.Fatalf("Expected Count=1 after server action, got dynamic 0=%q", v)
	}

	// 4. Close WS1 and reconnect to verify persisted state
	ws2, reconnectMsg := reconnectWSRaw(t, wsURL, ws1)
	defer func() {
		if err := ws2.Close(); err != nil {
			t.Logf("ws2 close: %v", err)
		}
	}()

	if v := treeDynamic(t, reconnectMsg, "0"); v != "1" {
		t.Errorf("Server action state NOT persisted: expected Count=1, got dynamic 0=%q. Full: %s", v, string(reconnectMsg))
	}
}

// TestStatePersistence_WSActionPersisted verifies that state is always persisted
// to SessionStore after actions, so reconnection gets the updated state.
func TestStatePersistence_WSActionPersisted(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "persist-default-test"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testHandleController{}
	handler := tmpl.Handle(ctrl, AsState(&testHandleState{}))

	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"

	// 1. Connect and increment
	ws1, _ := connectWSRaw(t, wsURL)
	actionMsg, _ := json.Marshal(map[string]interface{}{
		"action": "increment",
		"data":   map[string]interface{}{},
	})
	if err := ws1.WriteMessage(websocket.TextMessage, actionMsg); err != nil {
		t.Fatalf("WS1 write failed: %v", err)
	}
	if err := ws1.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline failed: %v", err)
	}
	_, actionResp, err := ws1.ReadMessage()
	if err != nil {
		t.Fatalf("WS1 read failed: %v", err)
	}
	if v := treeDynamic(t, actionResp, "0"); v != "1" {
		t.Fatalf("Expected Count=1 in action response, got %q", v)
	}

	// 2. Reconnect — should get persisted state (Count=1) since persistence is default
	ws2, reconnectMsg := reconnectWSRaw(t, wsURL, ws1)
	defer func() {
		if err := ws2.Close(); err != nil {
			t.Logf("ws2 close: %v", err)
		}
	}()

	if v := treeDynamic(t, reconnectMsg, "0"); v != "1" {
		t.Errorf("State should be persisted on reconnect: expected Count=1, got %q. Full: %s", v, string(reconnectMsg))
	}
}

// =============================================================================
// Ephemeral State Tests (no lvt:"persist" tags = ephemeral by default)
// =============================================================================

// TestEphemeral_WSReconnectFresh verifies that state without persist tags causes
// WebSocket reconnect to start with fresh state (action changes not persisted).
func TestEphemeral_WSReconnectFresh(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "ephemeral-ws-test"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testEphemeralController{}
	handler := tmpl.Handle(ctrl, AsState(&testEphemeralState{}))

	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"

	// 1. Connect and increment
	ws1, _ := connectWSRaw(t, wsURL)
	actionMsg, _ := json.Marshal(map[string]interface{}{
		"action": "increment",
		"data":   map[string]interface{}{},
	})
	if err := ws1.WriteMessage(websocket.TextMessage, actionMsg); err != nil {
		t.Fatalf("WS1 write failed: %v", err)
	}
	if err := ws1.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline failed: %v", err)
	}
	_, actionResp, err := ws1.ReadMessage()
	if err != nil {
		t.Fatalf("WS1 read failed: %v", err)
	}
	if v := treeDynamic(t, actionResp, "0"); v != "1" {
		t.Fatalf("Expected Count=1 in action response, got %q", v)
	}

	// 2. Reconnect — ephemeral: should get fresh state (Count=0)
	ws2, reconnectMsg := reconnectWSRaw(t, wsURL, ws1)
	defer func() {
		if err := ws2.Close(); err != nil {
			t.Logf("ws2 close: %v", err)
		}
	}()

	if v := treeDynamic(t, reconnectMsg, "0"); v != "0" {
		t.Errorf("Ephemeral: expected Count=0 on reconnect (fresh state), got %q. Full: %s", v, string(reconnectMsg))
	}
}

// TestEphemeral_WSActionInMemory verifies that actions within a single
// WebSocket connection still modify in-memory state normally.
func TestEphemeral_WSActionInMemory(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "ephemeral-ws-inmem-test"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testEphemeralController{}
	handler := tmpl.Handle(ctrl, AsState(&testEphemeralState{}))

	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"

	ws, _ := connectWSRaw(t, wsURL)
	defer func() {
		if err := ws.Close(); err != nil {
			t.Logf("ws close: %v", err)
		}
	}()

	// Increment twice within the same connection
	actionMsg, _ := json.Marshal(map[string]interface{}{
		"action": "increment",
		"data":   map[string]interface{}{},
	})
	for i := 0; i < 2; i++ {
		if err := ws.WriteMessage(websocket.TextMessage, actionMsg); err != nil {
			t.Fatalf("Write failed: %v", err)
		}
		if err := ws.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatalf("SetReadDeadline failed: %v", err)
		}
		_, _, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("Read failed: %v", err)
		}
	}

	// Third action should return Count=3
	if err := ws.WriteMessage(websocket.TextMessage, actionMsg); err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	if err := ws.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline failed: %v", err)
	}
	_, resp, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if v := treeDynamic(t, resp, "0"); v != "3" {
		t.Errorf("Expected Count=3 in action response, got %q", v)
	}
}

// TestEphemeral_HTTPGetAlwaysFresh verifies that every HTTP GET with
// ephemeral state starts with fresh state (Mount called each time).
func TestEphemeral_HTTPGetAlwaysFresh(t *testing.T) {
	tmpl, err := New("test", WithWebSocketDisabled())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testEphemeralController{}
	handler := tmpl.Handle(ctrl, AsState(&testEphemeralState{}))

	server := httptest.NewServer(handler)
	defer server.Close()

	// First GET
	resp1, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatalf("GET 1 failed: %v", err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	if err := resp1.Body.Close(); err != nil {
		t.Logf("resp1 body close: %v", err)
	}

	if !strings.Contains(string(body1), "Count: 0") {
		t.Fatalf("GET 1: expected Count: 0, got: %s", string(body1))
	}

	// Extract session cookie
	cookies := resp1.Cookies()

	// POST to increment
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req, _ := http.NewRequest("POST", server.URL+"/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp2, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST failed: %v", err)
	}
	if err := resp2.Body.Close(); err != nil {
		t.Logf("resp2 body close: %v", err)
	}

	// Second GET (with same session cookie) — should still be fresh (Count: 0)
	req2, _ := http.NewRequest("GET", server.URL+"/", nil)
	for _, c := range cookies {
		req2.AddCookie(c)
	}
	resp3, err := client.Do(req2)
	if err != nil {
		t.Fatalf("GET 2 failed: %v", err)
	}
	body3, _ := io.ReadAll(resp3.Body)
	if err := resp3.Body.Close(); err != nil {
		t.Logf("resp3 body close: %v", err)
	}

	if !strings.Contains(string(body3), "Count: 0") {
		t.Errorf("Ephemeral: GET 2 should have fresh state (Count: 0), got: %s", string(body3))
	}
}

// TestEphemeral_HTTPPostWorks verifies that HTTP POST actions still
// work in ephemeral mode (Mount runs before action).
func TestEphemeral_HTTPPostWorks(t *testing.T) {
	tmpl, err := New("test", WithWebSocketDisabled())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testEphemeralController{}
	handler := tmpl.Handle(ctrl, AsState(&testEphemeralState{}))

	// POST with JSON (JS client mode) to get the response body directly
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	if !strings.Contains(body, `"0":"1"`) {
		t.Errorf("Expected Count=1 in POST response, got: %s", body)
	}
}

// TestMount_RunsOnHTTPPost verifies Mount() runs on POST requests (not just GET).
func TestMount_RunsOnHTTPPost(t *testing.T) {
	tmpl, err := New("test", WithWebSocketDisabled())
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>Count: {{.Count}}{{if .Message}} Message: {{.Message}}{{end}}</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testEphemeralController{}
	handler := tmpl.Handle(ctrl, AsState(&testEphemeralState{}))

	// POST with JSON accept to get structured response
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	// Mount sets Message = "mounted", Increment sets Count++
	// Both should be reflected in the response
	if !strings.Contains(body, "mounted") {
		t.Errorf("Expected Mount() to have run (Message='mounted'), got: %s", body)
	}
}

// TestMount_RunsOnWSReconnect verifies Mount() runs on WebSocket reconnect.
func TestMount_RunsOnWSReconnect(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "mount-ws-reconnect-test"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}} - {{.Message}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &testEphemeralController{}
	handler := tmpl.Handle(ctrl, AsState(&testEphemeralState{}))

	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"

	// Connect, increment, then reconnect
	ws1, _ := connectWSRaw(t, wsURL)
	actionMsg, _ := json.Marshal(map[string]interface{}{
		"action": "increment",
		"data":   map[string]interface{}{},
	})
	if err := ws1.WriteMessage(websocket.TextMessage, actionMsg); err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	if err := ws1.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline failed: %v", err)
	}
	if _, _, err := ws1.ReadMessage(); err != nil {
		t.Fatalf("ReadMessage failed: %v", err)
	}

	// Reconnect
	ws2, reconnectMsg := reconnectWSRaw(t, wsURL, ws1)
	defer func() {
		if err := ws2.Close(); err != nil {
			t.Logf("ws2 close: %v", err)
		}
	}()

	// Mount() should have run on reconnect (Message = "mounted")
	if v := treeDynamic(t, reconnectMsg, "1"); v != "mounted" {
		t.Errorf("Expected Mount() to run on reconnect (Message='mounted'), got %q. Full: %s", v, string(reconnectMsg))
	}
}

// TestEphemeral_DispatchedActionNotPersisted verifies that dispatched
// actions in ephemeral mode modify in-memory state but don't persist to the store.
func TestEphemeral_DispatchedActionNotPersisted(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "ephemeral-dispatch-test"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}} - {{.Message}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	ctrl := &broadcastTestController{}
	handler := tmpl.Handle(ctrl, AsState(&broadcastTestState{}))

	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"

	ws1 := connectWS(t, wsURL)
	defer func() {
		if err := ws1.Close(); err != nil {
			t.Logf("ws1 close: %v", err)
		}
	}()

	// HTTP POST triggers Increment, which broadcasts RefreshCount to WS1
	form := url.Values{}
	form.Set("lvt-action", "Increment")
	req, _ := http.NewRequest("POST", server.URL+"/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST failed: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Logf("resp body close: %v", err)
	}

	// WS1 receives the dispatched RefreshCount
	readWSUpdate(t, ws1, 3*time.Second)

	// Reconnect — ephemeral: Count should be 0 (not persisted)
	ws2, reconnectMsg := reconnectWSRaw(t, wsURL, ws1)
	defer func() {
		if err := ws2.Close(); err != nil {
			t.Logf("ws2 close: %v", err)
		}
	}()

	if v := treeDynamic(t, reconnectMsg, "0"); v != "0" {
		t.Errorf("Ephemeral: expected Count=0 on reconnect (dispatch not persisted), got %q. Full: %s", v, string(reconnectMsg))
	}
}

type fakeBroadcaster struct {
	subscribeErr      error
	subscribeCalls    int
	serverActionCalls int
	groupActionCalls  int
}

func (f *fakeBroadcaster) PublishGlobal(_ []byte) error            { return nil }
func (f *fakeBroadcaster) PublishToGroup(_ string, _ []byte) error { return nil }
func (f *fakeBroadcaster) PublishToUser(_ string, _ []byte) error  { return nil }
func (f *fakeBroadcaster) PublishServerAction(_ string, _ string, _ map[string]interface{}) error {
	return nil
}
func (f *fakeBroadcaster) PublishGroupAction(_ string, _ string, _ map[string]interface{}) error {
	return nil
}
func (f *fakeBroadcaster) Close() error { return nil }

func (f *fakeBroadcaster) Subscribe(_ pubsub.MessageHandler) error {
	f.subscribeCalls++
	return f.subscribeErr
}

func (f *fakeBroadcaster) RegisterServerActionHandler(_ pubsub.ServerActionHandler) error {
	f.serverActionCalls++
	return nil
}

func (f *fakeBroadcaster) RegisterGroupActionHandler(_ pubsub.GroupActionHandler) error {
	f.groupActionCalls++
	return nil
}

func TestHandle_PubSubSubscribeFailureSkipsRegistrations(t *testing.T) {
	fb := &fakeBroadcaster{subscribeErr: errors.New("redis unreachable")}

	tmpl, err := New("test", WithPubSubBroadcaster(fb))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	_ = tmpl.Handle(&testHandleController{}, AsState(&testHandleState{}))

	if fb.subscribeCalls != 1 {
		t.Errorf("Subscribe should be called once, got %d", fb.subscribeCalls)
	}
	if fb.serverActionCalls != 0 {
		t.Errorf("RegisterServerActionHandler must NOT be called when Subscribe fails, got %d", fb.serverActionCalls)
	}
	if fb.groupActionCalls != 0 {
		t.Errorf("RegisterGroupActionHandler must NOT be called when Subscribe fails, got %d", fb.groupActionCalls)
	}
}

func TestHandle_PubSubSubscribeSuccessRegistersAll(t *testing.T) {
	fb := &fakeBroadcaster{}

	tmpl, err := New("test", WithPubSubBroadcaster(fb))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>{{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	_ = tmpl.Handle(&testHandleController{}, AsState(&testHandleState{}))

	if fb.subscribeCalls != 1 {
		t.Errorf("Subscribe should be called once, got %d", fb.subscribeCalls)
	}
	if fb.serverActionCalls != 1 {
		t.Errorf("RegisterServerActionHandler should be called once, got %d", fb.serverActionCalls)
	}
	if fb.groupActionCalls != 1 {
		t.Errorf("RegisterGroupActionHandler should be called once, got %d", fb.groupActionCalls)
	}
}

// ============================================================================
// Issue #340: IsInitialMount / IsReconnect integration tests
// ============================================================================
//
// connectKindState/controller capture the connect-kind flags observed by
// Mount/OnConnect into persisted state. The persist tag on Count makes the
// reconnect path restore prior state (which the framework uses to flag
// IsReconnect=true). InitialMount/Reconnect are non-persist so they reflect
// only the most recent Mount invocation.
type connectKindState struct {
	Count          int  `lvt:"persist"`
	InitialMountWS bool // set by Mount — recorded as observed
	ReconnectWS    bool // set by OnConnect — recorded as observed
}

type connectKindController struct{}

func (c *connectKindController) Mount(state connectKindState, ctx *Context) (connectKindState, error) {
	state.InitialMountWS = ctx.IsInitialMount()
	state.ReconnectWS = ctx.IsReconnect()
	return state, nil
}

func (c *connectKindController) OnConnect(state connectKindState, ctx *Context) (connectKindState, error) {
	// OnConnect overwrites — both flags reflect the OnConnect call, which on
	// the WS path always shares the lifecycle Context with Mount.
	state.InitialMountWS = ctx.IsInitialMount()
	state.ReconnectWS = ctx.IsReconnect()
	state.Count++
	return state, nil
}

// TestIsInitialMount_OnHTTPGet verifies that the HTTP GET path sets
// ConnectKindInitialMount on the lifecycle Context. The test reads the
// rendered HTML, which embeds the bool fields directly.
func TestIsInitialMount_OnHTTPGet(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "connect-kind-http"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>im={{.InitialMountWS}} rc={{.ReconnectWS}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&connectKindController{}, AsState(&connectKindState{}))
	server := httptest.NewServer(handler)
	defer server.Close()

	resp, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	bodyStr := string(body)

	if !strings.Contains(bodyStr, "im=true") {
		t.Errorf("HTTP GET: expected im=true in body, got: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, "rc=false") {
		t.Errorf("HTTP GET: expected rc=false in body, got: %s", bodyStr)
	}
}

// TestIsReconnect_OnHTTPGetThenWSConnect pins the behavior that the very
// first WS connect following an HTTP GET reports IsReconnect()=true. This
// is because the HTTP-path Mount persists state, which the WS then
// restores — restorePersistedState succeeds, the WS path sets
// ConnectKindReconnect, and IsReconnect() returns true even though no prior
// WebSocket connection ever existed.
//
// The behavior is intentional per the IsReconnect godoc, but it is easy to
// overlook. Controllers that want "second-or-later WS connect" semantics
// should pair IsReconnect with IsNewConnect or gate on per-session state.
// See also the navigate.md doc note about connectKind preservation across
// __navigate__ re-mounts.
func TestIsReconnect_OnHTTPGetThenWSConnect(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "connect-kind-http-then-ws"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>im={{.InitialMountWS}} rc={{.ReconnectWS}} c={{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&connectKindController{}, AsState(&connectKindState{}))
	server := httptest.NewServer(handler)
	defer server.Close()

	// Step 1: HTTP GET. The HTTP-path Mount persists state, so a subsequent
	// WS connect on the same session group will observe restored state.
	resp, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatalf("HTTP GET failed: %v", err)
	}
	_ = resp.Body.Close()

	// Step 2: WS connect from the same group. restorePersistedState
	// succeeds → ConnectKindReconnect → IsReconnect()=true even though
	// this is the very first WebSocket for the group.
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"
	ws, msg := connectWSRaw(t, wsURL)
	defer func() {
		if err := ws.Close(); err != nil {
			t.Logf("ws close: %v", err)
		}
	}()

	if v := treeDynamic(t, msg, "0"); v != "false" {
		t.Errorf("first WS after HTTP GET: im want false, got %q", v)
	}
	if v := treeDynamic(t, msg, "1"); v != "true" {
		t.Errorf("first WS after HTTP GET: rc want true (state was restored from HTTP-path Mount), got %q. Full msg: %s", v, string(msg))
	}
}

// TestIsReconnect_OnWSReconnect verifies that the WS reconnect path sets
// ConnectKindReconnect on the lifecycle Context after persisted state was
// restored. Uses reconnectWSRaw to close and reopen the WS — the second
// connect restores Count via the persist tag, which is the signal the
// framework uses to flag IsReconnect.
func TestIsReconnect_OnWSReconnect(t *testing.T) {
	auth := &fixedGroupAuth{groupID: "connect-kind-ws"}

	tmpl, err := New("test", WithAuthenticator(auth))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse("<div>im={{.InitialMountWS}} rc={{.ReconnectWS}} c={{.Count}}</div>")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	handler := tmpl.Handle(&connectKindController{}, AsState(&connectKindState{}))
	server := httptest.NewServer(handler)
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"

	// First connect: persist fields are empty, so this is ConnectKindNewConnect.
	ws1, initialMsg := connectWSRaw(t, wsURL)
	if v := treeDynamic(t, initialMsg, "0"); v != "false" {
		t.Errorf("WS new-connect: im want false, got %q", v)
	}
	if v := treeDynamic(t, initialMsg, "1"); v != "false" {
		t.Errorf("WS new-connect: rc want false, got %q", v)
	}

	// Reconnect: state persisted, so the WS path should flag ConnectKindReconnect.
	ws2, reconnectMsg := reconnectWSRaw(t, wsURL, ws1)
	defer func() {
		if err := ws2.Close(); err != nil {
			t.Logf("ws2 close: %v", err)
		}
	}()
	if v := treeDynamic(t, reconnectMsg, "0"); v != "false" {
		t.Errorf("WS reconnect: im want false (only HTTP GET sets it), got %q", v)
	}
	if v := treeDynamic(t, reconnectMsg, "1"); v != "true" {
		t.Errorf("WS reconnect: rc want true after state restored, got %q. Full msg: %s", v, string(reconnectMsg))
	}
}

// ============================================================================
// Relative redirect support (issue #434)
// ============================================================================

type reloadSelfController struct{}
type reloadSelfState struct{ Hits int }

func (reloadSelfController) Mount(s reloadSelfState, ctx *Context) (reloadSelfState, error) {
	return s, nil
}

func (reloadSelfController) ReloadSelf(s reloadSelfState, ctx *Context) (reloadSelfState, error) {
	s.Hits++
	return s, ctx.Redirect("", http.StatusSeeOther)
}

// TestRedirect_RelativeSelf_UnderStripPrefix is the regression guard for
// issue #434: a recipe mounted behind http.StripPrefix must be able to
// redirect back to its own mount without being told the prefix. The recipe
// calls ctx.Redirect("", 303); the framework emits a relative Location the
// client resolves against the full (un-stripped) request URL, landing back at
// the mount. Before the fix, "" failed validation, the action errored, and the
// POST re-rendered in place with no redirect at all.
func TestRedirect_RelativeSelf_UnderStripPrefix(t *testing.T) {
	tmpl, err := New("test")
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	tmpl, err = tmpl.Parse(`<div>hits {{.Hits}}</div>`)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	handler := tmpl.Handle(&reloadSelfController{}, AsState(&reloadSelfState{}))

	const prefix = "/apps/login/"
	mux := http.NewServeMux()
	mux.Handle(prefix, http.StripPrefix(prefix, handler))
	ts := httptest.NewServer(mux)
	defer ts.Close()

	var followed []*http.Request
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		followed = append(followed, req) // req.URL is the client-resolved Location
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}}

	form := url.Values{}
	form.Set("lvt-action", "ReloadSelf")
	req, err := http.NewRequest("POST", ts.URL+prefix, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("NewRequest failed: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("client.Do failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if len(followed) == 0 {
		t.Fatal("expected a self-redirect, got none (relative Location not emitted)")
	}
	if got := followed[0].URL.Path; got != prefix {
		t.Errorf("redirect resolved to %q, want %q", got, prefix)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("final status = %d, want 200", resp.StatusCode)
	}
}

type prgFallbackController struct{}
type prgFallbackState struct{ Hits int }

func (prgFallbackController) Mount(s prgFallbackState, ctx *Context) (prgFallbackState, error) {
	return s, nil
}

// Save succeeds WITHOUT calling ctx.Redirect, so the progressive-enhancement
// POST-Redirect-GET fallback in mount.go is the code path that produces the
// redirect — the subject under test.
func (prgFallbackController) Save(s prgFallbackState, ctx *Context) (prgFallbackState, error) {
	s.Hits++
	return s, nil
}

// Regression guard for #444 (cf. #434/#443 for ctx.Redirect): the non-JS
// POST-Redirect-GET fallback (mount.go) must redirect a form POST back to its
// own mount when mounted behind http.StripPrefix. Before the fix it redirected
// to the stripped r.URL.Path (here ""), emitting an empty Location. The
// framework now emits a relative Location the client resolves against the full
// (un-stripped) request URL. ProgressiveEnhancement defaults to true, and
// Accept: text/html makes this a non-JSON client, so the fallback runs. The
// query sub-case guards the separate branch that re-appends r.URL.Query() to the
// relative reference, so dropping it can't pass silently.
func TestPRGFallback_RelativeSelf_UnderStripPrefix(t *testing.T) {
	const prefix = "/apps/login/"
	cases := []struct {
		name         string
		query        string // appended to the POST URL, including leading "?"
		wantRawQuery string
	}{
		{name: "no query", query: "", wantRawQuery: ""},
		{name: "preserves query", query: "?plan=pro&ref=x", wantRawQuery: "plan=pro&ref=x"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpl, err := New("test")
			if err != nil {
				t.Fatalf("New failed: %v", err)
			}
			tmpl, err = tmpl.Parse(`<div>hits {{.Hits}}</div>`)
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			handler := tmpl.Handle(&prgFallbackController{}, AsState(&prgFallbackState{}))

			mux := http.NewServeMux()
			mux.Handle(prefix, http.StripPrefix(prefix, handler))
			ts := httptest.NewServer(mux)
			defer ts.Close()

			var followed []*http.Request
			client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
				followed = append(followed, req) // req.URL is the client-resolved Location
				if len(via) >= 10 {
					return errors.New("too many redirects")
				}
				return nil
			}}

			form := url.Values{}
			form.Set("lvt-action", "Save")
			req, err := http.NewRequest("POST", ts.URL+prefix+tc.query, strings.NewReader(form.Encode()))
			if err != nil {
				t.Fatalf("NewRequest failed: %v", err)
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Accept", "text/html")

			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("client.Do failed: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()

			if len(followed) == 0 {
				t.Fatal("expected a PRG self-redirect, got none (relative Location not emitted)")
			}
			if got := followed[0].URL.Path; got != prefix {
				t.Errorf("redirect resolved to %q, want %q", got, prefix)
			}
			if got := followed[0].URL.RawQuery; got != tc.wantRawQuery {
				t.Errorf("redirect query = %q, want %q", got, tc.wantRawQuery)
			}
			if resp.StatusCode != http.StatusOK {
				t.Errorf("final status = %d, want 200", resp.StatusCode)
			}
		})
	}
}

func TestIsValidRedirectURL(t *testing.T) {
	tests := []struct {
		url  string
		want bool
	}{
		// Accept: absolute-path and relative references (origin-confined).
		{"/dashboard", true},
		{"/", true},
		{"", true},
		{".", true},
		{"./settings", true},
		{"../list", true},
		{"dashboard", true},
		{"./foo:bar", true}, // colon in a path segment; leading ./ prevents scheme parsing
		// Reject: protocol-relative and the backslash bypass variants.
		{"//evil.com", false},
		{"/\\evil.com", false},
		{"\\\\evil.com", false},
		{"\\/evil.com", false},
		// Reject: anything carrying a scheme or host.
		{"https://evil.com", false},
		{"http://evil.com/path", false},
		{"javascript:alert(1)", false},
		{"mailto:x@example.com", false},
		{"data:text/html,x", false},
		{"foo:bar", false},
	}
	for _, tt := range tests {
		if got := isValidRedirectURL(tt.url); got != tt.want {
			t.Errorf("isValidRedirectURL(%q) = %v, want %v", tt.url, got, tt.want)
		}
	}
}

func TestRedirect_RelativeBranch(t *testing.T) {
	newCtx := func(method, reqPath string) (*Context, *httptest.ResponseRecorder) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, reqPath, nil)
		return NewContext(req.Context(), "Act", nil).WithHTTP(rec, req), rec
	}

	t.Run("trailing-slash self reload yields ./", func(t *testing.T) {
		ctx, rec := newCtx(http.MethodPost, "/apps/login/")
		if err := ctx.Redirect("", http.StatusSeeOther); err != nil {
			t.Fatalf("Redirect returned error: %v", err)
		}
		if got := rec.Header().Get("Location"); got != "./" {
			t.Errorf("Location = %q, want %q", got, "./")
		}
		if rec.Code != http.StatusSeeOther {
			t.Errorf("code = %d, want %d", rec.Code, http.StatusSeeOther)
		}
		// The redirected flag must be set so mount.go skips the PRG re-render.
		if ctx.redirected == nil || !*ctx.redirected {
			t.Error("redirected flag not set after relative redirect")
		}
		// POST mirrors http.Redirect: no courtesy body, no Content-Type.
		if rec.Body.Len() != 0 {
			t.Errorf("POST redirect body = %q, want empty", rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "" {
			t.Errorf("POST redirect Content-Type = %q, want empty", ct)
		}
	})

	t.Run("self on a sub-path keeps the segment", func(t *testing.T) {
		ctx, rec := newCtx(http.MethodPost, "/foo")
		if err := ctx.Redirect("", http.StatusSeeOther); err != nil {
			t.Fatalf("Redirect returned error: %v", err)
		}
		if got := rec.Header().Get("Location"); got != "./foo" {
			t.Errorf("Location = %q, want %q", got, "./foo")
		}
	})

	t.Run("relative target emitted raw", func(t *testing.T) {
		ctx, rec := newCtx(http.MethodPost, "/apps/login/")
		if err := ctx.Redirect("dashboard", http.StatusSeeOther); err != nil {
			t.Fatalf("Redirect returned error: %v", err)
		}
		if got := rec.Header().Get("Location"); got != "dashboard" {
			t.Errorf("Location = %q, want %q", got, "dashboard")
		}
	})

	t.Run("dot target emitted raw", func(t *testing.T) {
		ctx, rec := newCtx(http.MethodPost, "/apps/login/")
		if err := ctx.Redirect(".", http.StatusSeeOther); err != nil {
			t.Fatalf("Redirect returned error: %v", err)
		}
		if got := rec.Header().Get("Location"); got != "." {
			t.Errorf("Location = %q, want %q", got, ".")
		}
	})

	t.Run("non-ASCII target percent-encoded in Location", func(t *testing.T) {
		ctx, rec := newCtx(http.MethodPost, "/apps/login/")
		if err := ctx.Redirect("./résumé", http.StatusSeeOther); err != nil {
			t.Fatalf("Redirect returned error: %v", err)
		}
		// é is U+00E9 → UTF-8 0xC3 0xA9; the header must stay ASCII.
		if got := rec.Header().Get("Location"); got != "./r%C3%A9sum%C3%A9" {
			t.Errorf("Location = %q, want %q", got, "./r%C3%A9sum%C3%A9")
		}
	})

	t.Run("GET mirrors http.Redirect body and Content-Type", func(t *testing.T) {
		ctx, rec := newCtx(http.MethodGet, "/apps/login/")
		if err := ctx.Redirect("dashboard", http.StatusSeeOther); err != nil {
			t.Fatalf("Redirect returned error: %v", err)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Errorf("GET redirect Content-Type = %q, want text/html; charset=utf-8", ct)
		}
		if body := rec.Body.String(); !strings.Contains(body, `<a href="dashboard">`) {
			t.Errorf("GET redirect body = %q, want an <a href> courtesy link", body)
		}
	})

	t.Run("HEAD sets Content-Type but writes no body", func(t *testing.T) {
		ctx, rec := newCtx(http.MethodHead, "/apps/login/")
		if err := ctx.Redirect("dashboard", http.StatusSeeOther); err != nil {
			t.Fatalf("Redirect returned error: %v", err)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Errorf("HEAD redirect Content-Type = %q, want text/html; charset=utf-8", ct)
		}
		if rec.Body.Len() != 0 {
			t.Errorf("HEAD redirect body = %q, want empty", rec.Body.String())
		}
	})

	t.Run("cross-origin target rejected", func(t *testing.T) {
		ctx, _ := newCtx(http.MethodPost, "/apps/login/")
		if err := ctx.Redirect("https://evil.com", http.StatusSeeOther); !errors.Is(err, ErrInvalidRedirectURL) {
			t.Errorf("Redirect error = %v, want ErrInvalidRedirectURL", err)
		}
	})
}

// ============================================================================
// Persist-path edge cases (restorePersistedState / persistState)
// ============================================================================

// mockSessionStore is a configurable SessionStore for persist-path tests.
// getReturn is what Get yields; setCalls records Set invocations.
type mockSessionStore struct {
	getReturn interface{}
	setCalls  int
}

func (m *mockSessionStore) Get(ctx context.Context, groupID string) interface{} {
	return m.getReturn
}

func (m *mockSessionStore) Set(ctx context.Context, groupID string, state interface{}) error {
	m.setCalls++
	return nil
}

func (m *mockSessionStore) Delete(ctx context.Context, groupID string) {}

func (m *mockSessionStore) List(ctx context.Context) []string { return nil }

// TestRestorePersistedState_TypeMismatch verifies that when a custom SessionStore
// returns a non-[]byte value (violating the persistence contract), the handler
// falls back to fresh state gracefully — no panic, ok=false, nil state.
func TestRestorePersistedState_TypeMismatch(t *testing.T) {
	store := &mockSessionStore{getReturn: testHandleState{Count: 5}}
	h := &liveHandler{
		config:      mountConfig{SessionStore: store},
		persistable: AsState(&testHandleState{}).(persistableState),
	}

	state, ok := h.restorePersistedState(context.Background(), "g1")
	if ok {
		t.Error("Expected ok=false when stored value is not []byte")
	}
	if state != nil {
		t.Errorf("Expected nil state on type mismatch, got %v", state)
	}
}

// TestPersistState_SerializationFailureIsGraceful verifies that when
// ExtractPersistFields fails to serialize, persistState logs and returns without
// calling SessionStore.Set — no panic, no partial write.
func TestPersistState_SerializationFailureIsGraceful(t *testing.T) {
	store := &mockSessionStore{}
	h := &liveHandler{
		config:      mountConfig{SessionStore: store},
		persistable: AsState(&unserializableState{}).(persistableState),
	}

	h.persistState(context.Background(), "g1", unserializableState{Bad: func() {}})

	if store.setCalls != 0 {
		t.Errorf("Expected Set to not be called on serialization failure, got %d calls", store.setCalls)
	}
}
