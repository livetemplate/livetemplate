package livetemplate

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type guardState struct {
	Count int
}

type guardController struct {
	increments atomic.Int32
	mounts     atomic.Int32
}

func (c *guardController) Mount(state guardState, ctx *Context) (guardState, error) {
	c.mounts.Add(1)
	return state, nil
}

func (c *guardController) Increment(state guardState, ctx *Context) (guardState, error) {
	c.increments.Add(1)
	state.Count++
	return state, nil
}

// guardFixture is a handler whose action guard answers with refuse's error,
// counting its calls.
type guardFixture struct {
	ctrl   *guardController
	calls  atomic.Int32
	refuse atomic.Pointer[error]
	srv    *httptest.Server
	h      LiveHandler
}

func newGuardFixture(t *testing.T) *guardFixture {
	t.Helper()
	f := &guardFixture{ctrl: &guardController{}}
	tmpl := Must(New("guard", WithParseText(`<div><span id="count">{{.Count}}</span><form method="POST"><button name="lvt-action" value="Increment">+</button></form></div>`)))
	f.h = tmpl.Handle(f.ctrl, AsState(&guardState{}), WithActionGuard(func(ctx *Context) error {
		f.calls.Add(1)
		if err := f.refuse.Load(); err != nil {
			return *err
		}
		return nil
	}))
	f.srv = httptest.NewServer(f.h)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *guardFixture) set(err error) {
	if err == nil {
		f.refuse.Store(nil)
		return
	}
	f.refuse.Store(&err)
}

func (f *guardFixture) post(t *testing.T, action string) *http.Response {
	t.Helper()
	form := url.Values{"lvt-action": {action}}
	resp, err := stdlibClient(t).Post(f.srv.URL, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// TestActionGuard_WebSocket: a refused WebSocket action does not run and
// shows as the general error; the socket stays open, and an allowed action
// after it runs.
func TestActionGuard_WebSocket(t *testing.T) {
	f := newGuardFixture(t)
	ws := connectWS(t, "ws"+strings.TrimPrefix(f.srv.URL, "http"))
	frames := wsFrameReader(t, ws)

	f.set(ErrNotFound)
	sendWSAction(t, ws, "increment", nil)
	if got := waitFrame(t, frames); !strings.Contains(got, `"_general"`) {
		t.Errorf("refused action's reply %s, want a _general error", got)
	}
	if n := f.ctrl.increments.Load(); n != 0 {
		t.Fatalf("a refused action ran %d times", n)
	}

	f.set(nil)
	sendWSAction(t, ws, "increment", nil)
	waitFrame(t, frames)
	if n := f.ctrl.increments.Load(); n != 1 {
		t.Errorf("an allowed action after a refusal ran %d times, want 1", n)
	}
}

// TestActionGuard_HTTPPost: ErrNotFound answers a posted action with 404;
// another refusal shows the page with the action not run.
func TestActionGuard_HTTPPost(t *testing.T) {
	f := newGuardFixture(t)
	f.set(ErrNotFound)
	if resp := f.post(t, "Increment"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("refused POST: status %d, want 404", resp.StatusCode)
	}
	f.set(errors.New("not now"))
	if resp := f.post(t, "Increment"); resp.StatusCode != http.StatusOK {
		t.Errorf("POST refused with another error: status %d, want 200", resp.StatusCode)
	}
	if n := f.ctrl.increments.Load(); n != 0 {
		t.Errorf("refused POSTs ran the action %d times", n)
	}
	f.set(nil)
	f.post(t, "Increment")
	if n := f.ctrl.increments.Load(); n != 1 {
		t.Errorf("an allowed POST ran the action %d times, want 1", n)
	}
}

// TestActionGuard_HTTPPostNotFoundHandler: a form POST refused with
// ErrNotFound shows WithNotFoundHandler's page, with status 404.
func TestActionGuard_HTTPPostNotFoundHandler(t *testing.T) {
	tmpl := Must(New("guard", WithParseText(`<div>{{.Count}}</div>`)))
	h := tmpl.Handle(&guardController{}, AsState(&guardState{}),
		WithActionGuard(func(*Context) error { return ErrNotFound }),
		WithNotFoundHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("gone"))
		})))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	resp, err := stdlibClient(t).Post(srv.URL, "application/x-www-form-urlencoded", strings.NewReader("lvt-action=Increment"))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusNotFound || string(body) != "gone" {
		t.Errorf("refused POST: %d %q, want 404 with the app's page", resp.StatusCode, body)
	}
}

// TestActionGuard_UnknownActionSkipsGuard: an action the controller lacks
// never runs the guard, so a made-up name costs nothing.
func TestActionGuard_UnknownActionSkipsGuard(t *testing.T) {
	f := newGuardFixture(t)
	before := f.calls.Load()
	f.post(t, "noSuchAction")
	if n := f.calls.Load() - before; n != 0 {
		t.Errorf("an unknown action ran the guard %d times", n)
	}
}

// TestActionGuard_UploadStart: an upload does not start while the guard
// refuses, and the browser gets the reason once for all files.
func TestActionGuard_UploadStart(t *testing.T) {
	f := newGuardFixture(t)
	ws := connectWS(t, "ws"+strings.TrimPrefix(f.srv.URL, "http"))
	frames := wsFrameReader(t, ws)
	f.set(errors.New("not now"))
	sendText(t, ws, `{"action":"upload_start","upload_name":"photo","files":[{"name":"a","type":"","size":5},{"name":"b","type":"","size":5}]}`)
	if got := waitFrame(t, frames); !strings.Contains(got, `"client_name":"a","valid":false,"error":"not now"`) || strings.Count(got, "entry_id") != 1 {
		t.Errorf("the answer is %s, want one entry with the reason", got)
	}
	if f.calls.Load() != 1 {
		t.Errorf("the guard ran %d times for an upload start, want 1", f.calls.Load())
	}
}

// Without a WebSocket, the guard sees the same upload, and the storage gives no address.
func TestActionGuard_UploadStartOverHTTP(t *testing.T) {
	for _, tc := range []struct {
		refusal error
		status  int
		answer  string
	}{
		{ErrNotFound, http.StatusOK, `"client_name":"a","valid":false,"error":"` + ErrNotFound.Error() + `"`},
		{errors.New("not now"), http.StatusOK, `"client_name":"a","valid":false,"error":"not now"`},
		{nil, http.StatusOK, `"client_name":"a","valid":true`},
	} {
		var actions []string
		given := 0
		srv := httptest.NewServer(Must(New("guard", WithParseText(`<p>{{.Got}}</p>`), WithWebSocketDisabled(),
			WithUpload("doc", UploadConfig{Mode: UploadModeDirect, External: presignFunc(func(*UploadEntry) (UploadMeta, error) {
				given++
				return UploadMeta{URL: "https://bucket.example/"}, nil
			})}),
		)).Handle(addressController{}, AsState(&addressState{}), WithActionGuard(func(ctx *Context) error {
			actions = append(actions, ctx.Action())
			return tc.refusal
		})))
		resp := postUpload(t, srv.URL, "start", `{"action":"upload_start","upload_name":"doc","files":[{"name":"a","type":"","size":5}]}`, nil)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		srv.Close()
		if !strings.Contains(string(body), tc.answer) {
			t.Errorf("%v: the answer is %s, want %s", tc.refusal, body, tc.answer)
		}
		if resp.StatusCode != tc.status || strings.Join(actions, " ") != "upload_start" || (given > 0) != (tc.refusal == nil) {
			t.Errorf("%v: status %d, want %d. The guard saw %q, and the storage gave %d addresses", tc.refusal, resp.StatusCode, tc.status, actions, given)
		}
	}
}

// A guard can read the query of the page, at the start of an upload as at its end.
func TestActionGuard_UploadReadsTheQuery(t *testing.T) {
	var refused []string
	srv := httptest.NewServer(Must(New("guard", WithParseText(`<p>{{.Got}}</p>`), WithWebSocketDisabled(),
		WithUpload("doc", UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}}),
	)).Handle(addressController{}, AsState(&addressState{}), WithActionGuard(func(ctx *Context) error {
		if !strings.HasPrefix(ctx.GetString("room"), "7") {
			refused = append(refused, ctx.Action())
			return errors.New("no room")
		}
		return nil
	})))
	t.Cleanup(srv.Close)
	p := newPerson(t, srv.URL+"/?room=7")
	page := srv.URL + "/?room=7"
	address := p.docAddress(page)
	wantAccepted(t, p.complete(page, "doc", address), address)
	if len(refused) > 0 {
		t.Errorf("the guard did not get the query at %v", refused)
	}
}

type presignFunc func(*UploadEntry) (UploadMeta, error)

func (f presignFunc) Presign(e *UploadEntry) (UploadMeta, error) { return f(e) }

// TestLifecycleMethodsAreNotActions: a client cannot run Mount, OnConnect
// or OnDisconnect by naming it as an action.
func TestLifecycleMethodsAreNotActions(t *testing.T) {
	ctrl := &lifecycleController{}
	for _, name := range []string{"mount", "Mount", "on-connect", "onConnect", "on_disconnect", "onDisconnect"} {
		if HasActionMethod(ctrl, guardState{}, name) {
			t.Errorf("%q dispatches to a lifecycle method", name)
		}
	}
	if !HasActionMethod(ctrl, guardState{}, "increment") {
		t.Error("an ordinary action is no longer an action")
	}

	f := newGuardFixture(t)
	ws := connectWS(t, "ws"+strings.TrimPrefix(f.srv.URL, "http"))
	frames := wsFrameReader(t, ws)
	mounts := f.ctrl.mounts.Load()
	sendWSAction(t, ws, "mount", nil)
	sendWSAction(t, ws, "increment", nil)
	waitFrame(t, frames)
	if n := f.ctrl.mounts.Load() - mounts; n != 0 {
		t.Errorf("the action \"mount\" ran Mount %d times", n)
	}
}

type lifecycleController struct{ guardController }

func (c *lifecycleController) OnConnect(state guardState, ctx *Context) (guardState, error) {
	return state, nil
}

func (c *lifecycleController) OnDisconnect(state guardState, ctx *Context) (guardState, error) {
	return state, nil
}

// TestActionGuard_HTTPMultipartStagesNothing: a multipart POST the guard
// refuses answers 404 before any file part is staged.
func TestActionGuard_HTTPMultipartStagesNothing(t *testing.T) {
	dir := t.TempDir()
	ctrl := &volumeController{}
	tmpl := Must(New("guard-upload",
		WithWebSocketDisabled(),
		WithUpload("volume", UploadConfig{Mode: UploadModeVolume, Dir: dir, AutoUpload: true}), WithParseText(`<div>{{.Path}}</div>`),
	))
	srv := httptest.NewServer(tmpl.Handle(ctrl, AsState(&volumeState{}),
		WithActionGuard(func(*Context) error { return ErrNotFound })))
	t.Cleanup(srv.Close)

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if err := w.WriteField("lvt-action", "upload_volume_complete"); err != nil {
		t.Fatal(err)
	}
	part, err := w.CreateFormFile("volume", "x.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("not staged")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("refused multipart POST: status %d, want 404", resp.StatusCode)
	}
	if staged, _ := filepath.Glob(filepath.Join(dir, "volume", "*")); len(staged) != 0 || ctrl.savedPath != "" {
		t.Errorf("a refused upload staged %v (action saw %q)", staged, ctrl.savedPath)
	}
}

// TestActionGuard_HTTPMultipartNames: a multipart POST passes the guard as
// "upload" before its parts are read, and its action passes it again by
// its own name; a refusal before the parts answers 403 without the
// guard's text.
func TestActionGuard_HTTPMultipartNames(t *testing.T) {
	ctrl := &volumeController{}
	tmpl := Must(New("guard-upload-once",
		WithWebSocketDisabled(),
		WithUpload("volume", UploadConfig{Mode: UploadModeVolume, Dir: t.TempDir(), AutoUpload: true}), WithParseText(`<div>{{.Path}}</div>`),
	))
	var mu sync.Mutex
	var seen []string
	var refuse atomic.Bool
	srv := httptest.NewServer(tmpl.Handle(ctrl, AsState(&volumeState{}),
		WithActionGuard(func(ctx *Context) error {
			mu.Lock()
			seen = append(seen, ctx.Action())
			mu.Unlock()
			if refuse.Load() {
				return errors.New("secret reason")
			}
			return nil
		})))
	t.Cleanup(srv.Close)
	post := func() *http.Response {
		t.Helper()
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		_ = w.WriteField("lvt-action", "upload_volume_complete")
		part, _ := w.CreateFormFile("volume", "x.png")
		_, _ = part.Write([]byte("png"))
		_ = w.Close()
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := post()
	_ = resp.Body.Close()
	mu.Lock()
	names := strings.Join(seen, ",")
	mu.Unlock()
	if resp.StatusCode != http.StatusOK || names != "upload,upload_volume_complete" {
		t.Errorf("allowed multipart POST: status %d, guard saw %q, want 200 and upload,upload_volume_complete", resp.StatusCode, names)
	}
	refuse.Store(true)
	resp = post()
	text, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || strings.Contains(string(text), "secret reason") {
		t.Errorf("refused multipart POST: status %d, body %q; want 403 without the guard's text", resp.StatusCode, text)
	}
}
