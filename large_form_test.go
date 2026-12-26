package livetemplate

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// formAuthenticator finds the user in a field of the form.
type formAuthenticator struct {
	*AnonymousAuthenticator
	answer func() error
}

func (a formAuthenticator) Identify(r *http.Request) (string, error) {
	return r.FormValue("user"), a.answer()
}

// net/http writes the file of a large form into the folder for temporary files. It
// removes the file only through the request that it made, and a router gives core a copy.
func TestLargeFormLeavesNoFile(t *testing.T) {
	written := 0
	left := func() []string { files, _ := filepath.Glob(filepath.Join(os.TempDir(), "multipart-*")); return files }
	count := func() { written = len(left()) }
	declared := WithUpload("doc", UploadConfig{})
	authenticator := func(err error) Option {
		return WithAuthenticator(formAuthenticator{&AnonymousAuthenticator{}, func() error { count(); return err }})
	}
	start := func(t *testing.T, app *uploadFolderApp, opts ...Option) http.Handler {
		t.Chdir(t.TempDir())
		t.Setenv("TMPDIR", t.TempDir())
		written = 0
		return Must(New("page", append(opts, WithParseText(`<p>{{.Saves}}</p>`))...)).Handle(app, AsState(&uploadFolderState{}))
	}

	for router, copies := range map[string]func(http.Handler) http.Handler{
		"StripPrefix": func(h http.Handler) http.Handler { return http.StripPrefix("/app", h) },
		"WithContext": func(h http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r.WithContext(r.Context())) })
		},
	} {
		for _, c := range []struct {
			name   string
			opts   []Option
			during func()
			saves  int
		}{
			{"a declared field", []Option{declared}, count, 1},
			{"no declared field", nil, count, 1},
			{"the action panics", nil, func() { count(); panic("boom") }, 1},
			{"the Authenticator reads the form", []Option{declared, authenticator(nil)}, nil, 1},
			{"the Authenticator refuses the form", []Option{authenticator(errors.New("no"))}, nil, 0},
		} {
			t.Run(router+", "+c.name, func(t *testing.T) {
				app := &uploadFolderApp{during: c.during}
				h := copies(start(t, app, c.opts...))
				func() {
					defer func() { _ = recover() }()
					h.ServeHTTP(httptest.NewRecorder(), largeForm(t))
				}()
				if written != 1 || app.saves != c.saves {
					t.Fatalf("net/http wrote %d files, and the action ran %d times, want 1 and %d", written, app.saves, c.saves)
				}
				if files := left(); len(files) > 0 {
					t.Errorf("these files stay: %q", files)
				}
			})
		}
	}

	t.Run("middleware read the form before", func(t *testing.T) {
		h := start(t, &uploadFolderApp{})
		r := largeForm(t)
		if err := r.ParseMultipartForm(1); err != nil {
			t.Fatal(err)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
		if files := left(); len(files) != 1 {
			t.Errorf("the middleware has the files %q, want 1", files)
		}
	})
}

// largeForm has a file that net/http does not keep in the memory.
func largeForm(t *testing.T) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("lvt-action", "save")
	file, err := form.CreateFormFile("doc", "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write(make([]byte, 33<<20))
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/app/", &body)
	r.Header = http.Header{"Content-Type": {form.FormDataContentType()}, "Accept": {"application/json"}}
	return r
}
