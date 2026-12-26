package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	if part.Field == "scan" {
		panic("boom")
	}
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
		fields []string // "doc" if empty
		accept string
		save   func() error
		change func(*http.Request) *http.Request
		status int
		seen   int
	}{
		{name: "a file", opts: []Option{volume}, status: 200, seen: 1},
		{name: "a file beside a proxied field", opts: []Option{volume, proxied}, status: 200, seen: 1},
		{name: "a field for the preview", opts: []Option{WithUpload("pic", UploadConfig{Mode: UploadModePreview})}, fields: []string{"pic"}, status: 200, seen: 1},
		{name: "a direct field", opts: []Option{WithUpload("pic", UploadConfig{Mode: UploadModeDirect, External: &mockPresigner{}})}, fields: []string{"pic"}, status: 200, seen: 1},
		{name: "without JavaScript", opts: []Option{volume}, accept: htmlAnswer, status: 303, seen: 1},
		{name: "without JavaScript, with an error", opts: []Option{volume}, accept: htmlAnswer, save: fails, status: 200, seen: 1},
		{name: "an error", opts: []Option{volume, proxied}, save: fails, status: 200, seen: 1},
		{name: "a panic", opts: []Option{volume}, save: func() error { panic("boom") }, status: 200},
		{name: "a panic beside a proxied field", opts: []Option{volume, proxied}, save: func() error { panic("boom") }, status: 200},
		{name: "a panic without JavaScript", opts: []Option{volume}, accept: htmlAnswer, save: func() error { panic("boom") }, status: 500},
		{name: "a request that the app aborts", opts: []Option{volume}, save: func() error { panic(http.ErrAbortHandler) }, status: 0},
		{name: "the guard refuses the action", opts: []Option{volume, proxied}, change: func(r *http.Request) *http.Request {
			r.Header.Set("X-Refuse", "yes")
			return r
		}, status: 200},
		{name: "the browser goes away in the file", opts: []Option{volume}, change: cutShort, status: 400},
		{name: "the browser goes away in the second file", opts: []Option{volume, proxied}, fields: []string{"doc", "doc"}, change: cutShort, status: 400},
		{name: "a panic in OnUpload", opts: []Option{volume, WithUpload("scan", UploadConfig{Mode: UploadModeProxied})}, fields: []string{"doc", "scan"}, status: 200, seen: 1},
		{name: "the browser goes away before the method", opts: []Option{volume}, change: func(r *http.Request) *http.Request {
			gone, cancel := context.WithCancel(r.Context())
			cancel()
			return r.WithContext(gone)
		}, status: 200, seen: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			app := &folderApp{save: tc.save}
			fields, accept := tc.fields, tc.accept
			if fields == nil {
				fields = []string{"doc"}
			}
			if accept == "" {
				accept = jsonAnswer
			}
			r := formPost(accept, 10, fields...)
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

	t.Run("two forms of one browser at the same moment", func(t *testing.T) {
		t.Chdir(t.TempDir())
		first := true
		app := &folderApp{}
		h := formHandler(app, volume)
		post := func() {
			r := formPost(jsonAnswer, 10, "doc")
			r.Header.Set("Cookie", sessionCookieName+"=anon-one")
			serveForm(h, r)
		}
		app.save = func() error {
			if first {
				first = false
				post()
			}
			return nil
		}
		post()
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

	t.Run("no action gets the file in the folder of the app", func(t *testing.T) {
		t.Chdir(t.TempDir())
		h := formHandler(&folderApp{}, WithUpload("kept", UploadConfig{Dir: "mine"}))
		if got := serveForm(h, cutShort(formPost(jsonAnswer, 10, "kept", "kept"))); got != http.StatusBadRequest {
			t.Errorf("status %d", got)
		}
		if kept, _ := filepath.Glob("mine/kept/*"); len(kept) > 0 {
			t.Errorf("these files stay: %q", kept)
		}
	})

	t.Run("only this program can open the folder", func(t *testing.T) {
		t.Chdir(t.TempDir())
		app := &folderApp{}
		app.save = func() error {
			for _, folder := range []string{".uploads/.tmp/*", ".uploads/.tmp/*/doc"} {
				found, _ := filepath.Glob(folder)
				if info, err := os.Stat(strings.Join(found, "")); err != nil || info.Mode().Perm() != 0o700 {
					t.Errorf("the folder %q is %v (%v)", found, info, err)
				}
			}
			return nil
		}
		serveForm(formHandler(app, volume), formPost(jsonAnswer, 10, "doc"))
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

	t.Run("the Authenticator reads the form", func(t *testing.T) {
		start(t)
		r := withPath(formPost(jsonAnswer, large, "doc"), "/app/")
		app := &folderApp{}
		if status := serveForm(http.StripPrefix("/app", formHandler(app, WithUpload("doc", UploadConfig{}), WithAuthenticator(tokenInForm{&AnonymousAuthenticator{}}))), r); status != 200 || len(app.seen) != 1 {
			t.Fatalf("status %d, the method got the files %q", status, app.seen)
		}
		if files := left(); len(files) > 0 {
			t.Errorf("these files stay: %q", files)
		}
	})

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

// tokenInForm finds the user in a field of the form.
type tokenInForm struct{ *AnonymousAuthenticator }

func (tokenInForm) Identify(r *http.Request) (string, error) { return r.FormValue("token"), nil }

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

// recordApp saves the title of a record, which has a photo.
type recordApp struct{ ran []string }

func (a *recordApp) Save(s folderState, ctx *Context) (folderState, error) {
	a.ran = append(a.ran, fmt.Sprintf("Save %q %d files", ctx.GetString("title"), len(ctx.GetCompletedUploads("photo"))))
	return s, nil
}

func (a *recordApp) Submit(s folderState, _ *Context) (folderState, error) {
	a.ran = append(a.ran, "Submit")
	return s, nil
}

func (a *recordApp) OnUpload(part *UploadPart, _ *Context) error {
	a.ran = append(a.ran, "OnUpload")
	if part.Filename == "refused.png" {
		return errors.New("not this file")
	}
	_, err := io.Copy(io.Discard, part)
	return err
}

// TestFormWithRefusedFile: core refuses the first file of a form. The action still
// gets the whole form, also the fields after the file. If the form did not arrive
// whole, no action runs.
func TestFormWithRefusedFile(t *testing.T) {
	small := strings.Repeat("x", 10)
	for mode, config := range map[string]UploadConfig{
		"Volume":          {},
		"Volume with Dir": {Dir: "mine"},
		"Proxied":         {Mode: UploadModeProxied},
	} {
		for _, tc := range []struct {
			name, file, text string
			cut              bool
			onlyProxied      bool
		}{
			{name: "too large", file: "a.png", text: small + "x"},
			{name: "wrong type", file: "a.pdf", text: small},
			{name: "OnUpload refuses it", file: "refused.png", text: small, onlyProxied: true},
			{name: "cut in the file", file: "a.png", text: "aaaaaaaaaa", cut: true},
		} {
			for _, last := range []bool{false, true} { // where the name of the action is
				t.Run(fmt.Sprintf("%s, %s, action last: %t", mode, tc.name, last), func(t *testing.T) {
					if tc.onlyProxied && mode != "Proxied" {
						t.Skip("this mode has no OnUpload")
					}
					t.Chdir(t.TempDir())
					var body bytes.Buffer
					form := multipart.NewWriter(&body)
					if !last {
						_ = form.WriteField("lvt-action", "save")
					}
					for _, file := range [][2]string{{tc.file, tc.text}, {"second.png", small}} {
						if w, err := form.CreateFormFile("photo", file[0]); err == nil {
							_, _ = io.WriteString(w, file[1])
						}
						if tc.cut {
							break
						}
					}
					_ = form.WriteField("title", "new")
					if last {
						_ = form.WriteField("lvt-action", "save")
					}
					_ = form.Close()
					r := httptest.NewRequest(http.MethodPost, "/", &body)
					r.Header = http.Header{"Content-Type": {form.FormDataContentType()}, "Accept": {jsonAnswer}}
					if tc.cut {
						r = cutShort(r)
					}

					config.MaxFileSize, config.MaxEntries, config.Accept = 10, 5, []string{".png"}
					app := &recordApp{}
					w := httptest.NewRecorder()
					Must(New("record", WithParseText(`<p>{{.Saved}}</p>`), WithUpload("photo", config))).Handle(app, AsState(&folderState{})).ServeHTTP(w, r)

					ran := strings.Join(app.ran, ", ")
					if tc.cut {
						if w.Code != http.StatusBadRequest || strings.Contains(ran, "S") {
							t.Errorf("status %d, and these ran: %s", w.Code, ran)
						}
						return
					}
					want := `Save "new" 0 files`
					if mode == "Volume" {
						want = `Save "new" 1 files` // the second one
					}
					if ran = strings.TrimPrefix(ran, "OnUpload, "); w.Code != http.StatusOK || ran != want {
						t.Errorf("status %d, and these ran: %s, want %s", w.Code, ran, want)
					}
					if mode != "Volume" && !strings.Contains(w.Body.String(), `"errors":{"photo":`) {
						t.Errorf("the page has no error: %s", w.Body)
					}
				})
			}
		}
	}
}

// TestFormWithTooMuchText: core permits 42 MB of text in a form with files, in each
// mode. It refuses a larger form, and does not cut the text.
func TestFormWithTooMuchText(t *testing.T) {
	for mode, config := range map[string]UploadConfig{"Volume": {}, "Proxied": {Mode: UploadModeProxied}} {
		for _, size := range []int{2 << 20, 43 << 20} {
			t.Run(fmt.Sprintf("%s, %d MB", mode, size>>20), func(t *testing.T) {
				t.Chdir(t.TempDir())
				var body bytes.Buffer
				form := multipart.NewWriter(&body)
				_ = form.WriteField("lvt-action", "save")
				_ = form.WriteField("title", strings.Repeat("x", size))
				_ = form.Close()
				r := httptest.NewRequest(http.MethodPost, "/", &body)
				r.Header = http.Header{"Content-Type": {form.FormDataContentType()}, "Accept": {jsonAnswer}}
				app := &recordApp{}
				status := serveForm(Must(New("record", WithParseText(`<p>{{.Saved}}</p>`), WithUpload("photo", config))).Handle(app, AsState(&folderState{})), r)
				if size > 42<<20 {
					if status != http.StatusRequestEntityTooLarge || len(app.ran) > 0 {
						t.Errorf("status %d, and %d actions ran", status, len(app.ran))
					}
				} else if status != http.StatusOK || len(app.ran) != 1 || len(app.ran[0]) < size {
					t.Errorf("status %d, and the action did not get the whole text", status)
				}
			})
		}
	}
}
