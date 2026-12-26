package livetemplate

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type uploadFolderState struct{ Saves int }

type uploadFolderApp struct {
	saves  int
	during func() // runs in the action
}

func (a *uploadFolderApp) Save(s uploadFolderState, _ *Context) (uploadFolderState, error) {
	a.saves++
	if a.during != nil {
		a.during()
	}
	return s, nil
}

func (a *uploadFolderApp) OnUpload(*UploadPart, *Context) error { return nil }

// uploadFolderHandler runs an app in a new folder, beside a folder of a different program.
func uploadFolderHandler(t *testing.T, config UploadConfig) (app *uploadFolderApp, h http.Handler, other string) {
	t.Helper()
	root := t.TempDir()
	other = filepath.Join(root, "other")
	for _, dir := range []string{other, filepath.Join(root, "app")} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	page := filepath.Join(root, "app", "page.tmpl")
	for _, file := range []string{page, filepath.Join(other, "data.db")} {
		if err := os.WriteFile(file, []byte("<p>{{.Saves}}</p>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(filepath.Join(root, "app"))
	app = &uploadFolderApp{}
	config.MaxEntries = 1
	if config.Mode == UploadModeDirect {
		config.External = &mockPresigner{}
	}
	tmpl := Must(New("page", WithParseFiles(page), WithUpload("doc", config)))
	return app, tmpl.Handle(app, AsState(&uploadFolderState{})), other
}

func TestSessionCookieCannotLeaveUploadFolder(t *testing.T) {
	const cookie = "livetemplate-id=anon-x/../../../../other"

	for _, dir := range []string{"", "mine"} {
		t.Run(fmt.Sprintf("the end of a WebSocket, Dir %q", dir), func(t *testing.T) {
			_, h, other := uploadFolderHandler(t, UploadConfig{Dir: dir})
			ended := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(ended)
				h.ServeHTTP(w, r)
			}))
			defer srv.Close()
			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), http.Header{"Cookie": {cookie}})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := conn.ReadMessage(); err != nil {
				t.Fatal(err)
			}
			_ = conn.Close()
			select {
			case <-ended:
			case <-time.After(10 * time.Second):
				t.Fatal("the connection did not end")
			}
			if _, err := os.Stat(filepath.Join(other, "data.db")); err != nil {
				t.Errorf("the folder of the other program is gone: %v", err)
			}
		})
	}

	for _, mode := range []UploadMode{UploadModeVolume, UploadModeDirect, UploadModePreview} {
		t.Run(fmt.Sprintf("a form post with a file, mode %v", mode), func(t *testing.T) {
			app, h, other := uploadFolderHandler(t, UploadConfig{Mode: mode})
			r := formWithFields(t, 1, 1)
			r.Header.Set("Cookie", cookie)
			h.ServeHTTP(httptest.NewRecorder(), r)
			if app.saves != 1 {
				t.Fatalf("the action ran %d times, want 1", app.saves)
			}
			if files, err := os.ReadDir(other); err != nil || len(files) != 1 {
				t.Errorf("the folder of the other program has %v (%v), want only its own file", files, err)
			}
		})
	}
}

func TestStreamedFormLimitsItsTextFields(t *testing.T) {
	for _, c := range []struct {
		name         string
		fields, size int
		status       int
		saves        int
	}{
		{"41 fields of 1 MB", 41, 1 << 20, http.StatusOK, 1},
		{"43 fields of 1 MB", 43, 1 << 20, http.StatusRequestEntityTooLarge, 0},
		{"230,000 empty fields", 230_000, 0, http.StatusRequestEntityTooLarge, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			app, h, _ := uploadFolderHandler(t, UploadConfig{Mode: UploadModeProxied})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, formWithFields(t, c.fields, c.size))
			if w.Code != c.status || app.saves != c.saves {
				t.Errorf("status %d and %d runs of the action, want %d and %d", w.Code, app.saves, c.status, c.saves)
			}
		})
	}
}

// formWithFields is a form with text fields and one file.
func formWithFields(t *testing.T, fields, size int) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("lvt-action", "save")
	for i := range fields {
		_ = form.WriteField(fmt.Sprintf("f%d", i), strings.Repeat("a", size))
	}
	file, err := form.CreateFormFile("doc", "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write([]byte("hello"))
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	r.Header.Set("Accept", "application/json")
	return r
}
