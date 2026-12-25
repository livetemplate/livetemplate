package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type folderState struct{ Saved string }

// folderApp saves the files of a form.
type folderApp struct {
	missing []string // the files that were gone while the method ran
	seen    []string
	save    func() error // the rest of the method
}

func (a *folderApp) Save(s folderState, ctx *Context) (folderState, error) {
	var err error
	if a.save != nil {
		err = a.save()
	}
	for _, field := range []string{"doc", "pic", "kept"} {
		for _, f := range ctx.GetCompletedUploads(field) {
			a.seen = append(a.seen, f.TempPath)
			if _, err := os.Stat(f.TempPath); err != nil {
				a.missing = append(a.missing, f.TempPath)
			}
		}
	}
	return s, err
}

func (a *folderApp) OnUpload(part *UploadPart, _ *Context) error {
	_, err := io.Copy(io.Discard, part)
	return err
}

// formPost is a form with one file in each of the fields.
func formPost(accept string, size int, fields ...string) *http.Request {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("lvt-action", "save")
	for _, field := range fields {
		file, _ := form.CreateFormFile(field, "a.txt")
		_, _ = file.Write(bytes.Repeat([]byte("a"), size))
	}
	_ = form.Close()
	r := httptest.NewRequest(http.MethodPost, "/", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	r.Header.Set("Accept", accept)
	return r
}

func formHandler(app *folderApp, opts ...Option) LiveHandler {
	return Must(New("folder", append(opts, WithParseText(`<p>{{.Saved}}</p>`))...)).
		Handle(app, AsState(&folderState{}), WithActionGuard(func(ctx *Context) error {
			if ctx.Action() == "save" && ctx.ConnectRequest().Header.Get("X-Refuse") != "" {
				return errors.New("no")
			}
			return nil
		}))
}

// serveForm returns the status, or 0 after a panic, where net/http gives no answer.
func serveForm(h http.Handler, r *http.Request) int {
	w := httptest.NewRecorder()
	func() {
		defer func() {
			if recover() != nil {
				w.Code = 0
			}
		}()
		h.ServeHTTP(w, r)
	}()
	return w.Code
}

func wantNoFolder(t *testing.T) {
	t.Helper()
	if left, _ := filepath.Glob(".uploads/.tmp/*"); len(left) > 0 {
		t.Errorf("these folders stay: %q", left)
	}
}

const jsonAnswer, htmlAnswer = "application/json", "text/html"

func TestFormFolder(t *testing.T) {
	volume := WithUpload("doc", UploadConfig{})
	proxied := WithUpload("stream", UploadConfig{Mode: UploadModeProxied})
	fails := func() error { return errors.New("the disk is full") }

	for _, tc := range []struct {
		name   string
		opts   []Option
		field  string
		accept string
		save   func() error
		change func(*http.Request) *http.Request
		status int
		seen   int
	}{
		{name: "a file", opts: []Option{volume}, status: 200, seen: 1},
		{name: "a file beside a proxied field", opts: []Option{volume, proxied}, status: 200, seen: 1},
		{name: "a field for the preview", opts: []Option{WithUpload("pic", UploadConfig{Mode: UploadModePreview})}, field: "pic", status: 200, seen: 1},
		{name: "a direct field", opts: []Option{WithUpload("pic", UploadConfig{Mode: UploadModeDirect, External: &mockPresigner{}})}, field: "pic", status: 200, seen: 1},
		{name: "without JavaScript", opts: []Option{volume}, accept: htmlAnswer, status: 303, seen: 1},
		{name: "without JavaScript, with an error", opts: []Option{volume}, accept: htmlAnswer, save: fails, status: 200, seen: 1},
		{name: "an error", opts: []Option{volume, proxied}, save: fails, status: 200, seen: 1},
		{name: "a panic", opts: []Option{volume}, save: func() error { panic("boom") }, status: 0},
		{name: "a panic beside a proxied field", opts: []Option{volume, proxied}, save: func() error { panic("boom") }, status: 0},
		{name: "the guard refuses the action", opts: []Option{volume, proxied}, change: func(r *http.Request) *http.Request {
			r.Header.Set("X-Refuse", "yes")
			return r
		}, status: 200},
		{name: "the browser goes away in the file", opts: []Option{volume}, change: cutShort, status: 200},
		{name: "the browser goes away in the second file", opts: []Option{volume, proxied}, change: cutShort, status: 200, seen: 1},
		{name: "the browser goes away before the method", opts: []Option{volume}, change: func(r *http.Request) *http.Request {
			gone, cancel := context.WithCancel(r.Context())
			cancel()
			return r.WithContext(gone)
		}, status: 200, seen: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := &folderApp{save: tc.save}
			field, accept := tc.field, tc.accept
			if field == "" {
				field = "doc"
			}
			if accept == "" {
				accept = jsonAnswer
			}
			r := formPost(accept, 10, field)
			if tc.seen == 1 && strings.Contains(tc.name, "second file") {
				r = formPost(accept, 10, field, field)
			}
			if tc.change != nil {
				r = tc.change(r)
			}
			if got := serveForm(formHandler(app, tc.opts...), r); got != tc.status {
				t.Errorf("status %d, want %d", got, tc.status)
			}
			if len(app.seen) != tc.seen || len(app.missing) > 0 {
				t.Errorf("the method got the files %q, and %q were gone. Want %d", app.seen, app.missing, tc.seen)
			}
			wantNoFolder(t)
		})
	}

	t.Run("a tab closes while the method runs", func(t *testing.T) {
		t.Chdir(t.TempDir())
		running, goOn := make(chan struct{}), make(chan struct{})
		app := &folderApp{save: func() error { running <- struct{}{}; <-goOn; return nil }}
		h := formHandler(app, volume)
		server := httptest.NewServer(h)
		defer server.Close()
		const cookie = sessionCookieName + "=anon-one"
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), http.Header{"Cookie": {cookie}})
		if err != nil {
			t.Fatal(err)
		}
		r := formPost(jsonAnswer, 10, "doc")
		r.Header.Set("Cookie", cookie)
		status := make(chan int, 1)
		go func() { status <- serveForm(h, r) }()
		<-running
		_ = ws.Close()
		if err := h.Shutdown(t.Context()); err != nil { // it waits for the end of the connection
			t.Fatal(err)
		}
		close(goOn)
		if got := <-status; got != 200 || len(app.seen) != 1 || len(app.missing) > 0 {
			t.Errorf("status %d, the method got the files %q, and %q were gone", got, app.seen, app.missing)
		}
		wantNoFolder(t)
	})

	t.Run("two forms at the same moment", func(t *testing.T) {
		t.Chdir(t.TempDir())
		first := true
		app := &folderApp{}
		h := formHandler(app, volume)
		app.save = func() error {
			if first {
				first = false
				serveForm(h, formPost(jsonAnswer, 10, "doc"))
			}
			return nil
		}
		serveForm(h, formPost(jsonAnswer, 10, "doc"))
		if len(app.seen) != 2 || len(app.missing) > 0 {
			t.Errorf("the method got the files %q, and %q were gone", app.seen, app.missing)
		}
		wantNoFolder(t)
	})

	t.Run("the app has its own folder", func(t *testing.T) {
		t.Chdir(t.TempDir())
		app := &folderApp{}
		h := formHandler(app, volume, WithUpload("kept", UploadConfig{Dir: "mine"}))
		serveForm(h, formPost(jsonAnswer, 10, "kept", "doc"))
		if kept, _ := filepath.Glob("mine/kept/*"); len(kept) != 1 || !slices.Contains(app.seen, kept[0]) {
			t.Errorf("the folder of the app has %q, and the method got %q", kept, app.seen)
		}
		wantNoFolder(t)
	})

	t.Run("no place for the folder", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if err := os.WriteFile(".uploads", nil, 0o600); err != nil { // so core cannot make it
			t.Fatal(err)
		}
		app := &folderApp{}
		closed := &causeSocket{closed: make(chan struct{})}
		_ = closed.Close()
		h := formHandler(app, WithUpload("kept", UploadConfig{Dir: "mine"}), WithUpgrader(oneSocket{closed}))
		if got := serveForm(h, formPost(jsonAnswer, 10, "kept")); got != 200 || len(app.seen) != 1 || len(app.missing) > 0 {
			t.Errorf("status %d, the method got the files %q, and %q were gone", got, app.seen, app.missing)
		}
		open := httptest.NewRequest(http.MethodGet, "/", nil)
		open.Header = http.Header{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}, "Sec-Websocket-Version": {"13"}, "Sec-Websocket-Key": {"dGhlIHNhbXBsZSBub25jZQ=="}}
		if serveForm(h, open) == 0 {
			t.Error("a panic at the end of a WebSocket")
		}
	})
}

// cutShort ends the body in the middle of the last file.
func cutShort(r *http.Request) *http.Request {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body[:bytes.LastIndex(body, []byte("aaaaa"))]))
	return r
}

// net/http writes a large file into the folder for temporary files, and removes it
// only if the handler gets the request itself. http.StripPrefix gives it a copy.
func TestLargeFormLeavesNoFile(t *testing.T) {
	const large = 33 << 20
	left := func() []string { files, _ := filepath.Glob(filepath.Join(os.TempDir(), "multipart-*")); return files }
	start := func(t *testing.T) {
		t.Chdir(t.TempDir())
		t.Setenv("TMPDIR", t.TempDir())
	}

	for name, opts := range map[string][]Option{
		"a declared field": {WithUpload("doc", UploadConfig{})}, "no declared field": nil,
	} {
		t.Run(name, func(t *testing.T) {
			start(t)
			written := 0
			app := &folderApp{save: func() error { written = len(left()); return nil }}
			serveForm(http.StripPrefix("/app", formHandler(app, opts...)), withPath(formPost(jsonAnswer, large, "doc"), "/app/"))
			if written != 1 {
				t.Fatalf("net/http wrote %d files, so this test proves nothing", written)
			}
			if files := left(); len(files) > 0 {
				t.Errorf("these files stay: %q", files)
			}
			wantNoFolder(t)
		})
	}

	t.Run("the app read the form before", func(t *testing.T) {
		start(t)
		h := formHandler(&folderApp{})
		serveForm(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseMultipartForm(1); err != nil {
				t.Fatal(err)
			}
			h.ServeHTTP(w, r)
			file, err := r.MultipartForm.File["doc"][0].Open()
			if err != nil {
				t.Fatalf("core removed a file of the app: %v", err)
			}
			_ = file.Close()
			_ = r.MultipartForm.RemoveAll()
		}), formPost(jsonAnswer, 1<<20, "doc"))
	})
}

func withPath(r *http.Request, path string) *http.Request { r.URL.Path = path; return r }

// The browser chooses the text of its session cookie, so the text must not name a
// folder on the server.
func TestCookieNamesNoFolder(t *testing.T) {
	for _, group := range []string{"anon-one", "anon-x/../../../data"} {
		t.Run(group, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.MkdirAll("data/customers", 0o755); err != nil {
				t.Fatal(err)
			}
			h := formHandler(&folderApp{}, WithUpload("doc", UploadConfig{}))
			server := httptest.NewServer(h)
			defer server.Close()
			cookie := http.Header{"Cookie": {sessionCookieName + "=" + group}}

			ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), cookie)
			if err != nil {
				t.Fatal(err)
			}
			_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
			if _, _, err := ws.ReadMessage(); err != nil {
				t.Fatal(err)
			}
			var in []string
			r := formPost(jsonAnswer, 10, "doc")
			r.Header.Set("Cookie", cookie.Get("Cookie"))
			app := &folderApp{save: func() error { in, _ = filepath.Glob("data/*"); return nil }}
			serveForm(formHandler(app, WithUpload("doc", UploadConfig{})), r)
			_ = ws.Close()
			if err := h.Shutdown(t.Context()); err != nil { // it waits for the end of the connection
				t.Fatal(err)
			}
			if !slices.Equal(in, []string{"data/customers"}) {
				t.Errorf("a form wrote into a folder of the app: %q", in)
			}
			if _, err := os.Stat("data/customers"); err != nil {
				t.Errorf("a tab that closed removed a folder of the app: %v", err)
			}
		})
	}
}
