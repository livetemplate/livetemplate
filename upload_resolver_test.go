package livetemplate

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
)

func TestUploadResolver_KeepsDeclaredStorage(t *testing.T) {
	dir := t.TempDir()
	tmpl, err := New("test",
		WithUpload("cover", UploadConfig{Mode: UploadModeVolume, Dir: dir, MaxFileSize: 10}),
		WithUploadResolver(func(_ string, c UploadConfig) UploadConfig {
			c.MaxFileSize = 99
			c.Accept = []string{"image/png"}
			c.Mode = UploadModeProxied // not allowed to change
			c.Dir = "/elsewhere"       // not allowed to change
			return c
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if tmpl, err = tmpl.Parse(`<div></div>`); err != nil {
		t.Fatal(err)
	}
	h := tmpl.Handle(&volumeController{}, AsState(&volumeState{})).(*liveHandler)

	c, ok := h.uploadConfig("cover")
	if !ok {
		t.Fatal("declared upload not found")
	}
	if c.MaxFileSize != 99 || len(c.Accept) != 1 {
		t.Errorf("limits = %d %v, want the resolver's 99 [image/png]", c.MaxFileSize, c.Accept)
	}
	if c.Mode != UploadModeVolume || c.Dir != dir {
		t.Errorf("storage = %v %q, want the declared Volume %q", c.Mode, c.Dir, dir)
	}
	if _, ok := h.uploadConfig("undeclared"); ok {
		t.Error("an undeclared upload resolved")
	}
}

// A limit the resolver returns applies to the next request with no restart.
func TestUploadResolver_ReadsConfigPerUpload(t *testing.T) {
	dir := t.TempDir()
	var maxSize atomic.Int64
	maxSize.Store(4)
	ctrl := &volumeController{}
	tmpl, err := New("test",
		WithWebSocketDisabled(),
		WithUpload("volume", UploadConfig{Mode: UploadModeVolume, Dir: dir, AutoUpload: true}),
		WithUploadResolver(func(_ string, c UploadConfig) UploadConfig {
			c.MaxFileSize = maxSize.Load()
			return c
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if tmpl, err = tmpl.Parse(`<div>{{.Path}}</div>`); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(tmpl.Handle(ctrl, AsState(&volumeState{})))
	t.Cleanup(server.Close)
	t.Cleanup(func() { _ = os.RemoveAll(".uploads") })

	upload := func() string {
		t.Helper()
		ctrl.savedPath = ""
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		_ = w.WriteField("lvt-action", "upload_volume_complete")
		part, err := w.CreateFormFile("volume", "x-ray.png")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}) // 8 bytes
		_ = w.Close()
		req, _ := http.NewRequest(http.MethodPost, server.URL+"/", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("Accept", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return ctrl.savedPath
	}

	if p := upload(); p != "" {
		t.Errorf("an 8-byte file was saved under a 4-byte limit: %s", p)
	}
	maxSize.Store(1 << 20)
	if p := upload(); p == "" {
		t.Error("the raised limit did not apply to the next upload")
	}
}

// A negative limit from the resolver would mean no limit, so core keeps the
// declared config instead.
func TestUploadResolver_NegativeLimitKeepsDeclared(t *testing.T) {
	for name, bad := range map[string]func(*UploadConfig){
		"MaxFileSize": func(c *UploadConfig) { c.MaxFileSize = -1 },
		"MaxEntries":  func(c *UploadConfig) { c.MaxEntries = -1 },
		"ChunkSize":   func(c *UploadConfig) { c.ChunkSize = -1 },
		"panic":       func(*UploadConfig) { panic("boom") },
	} {
		tmpl, err := New("test",
			WithUpload("cover", UploadConfig{MaxFileSize: 10, MaxEntries: 1}),
			WithUploadResolver(func(_ string, c UploadConfig) UploadConfig { bad(&c); return c }),
		)
		if err != nil {
			t.Fatal(err)
		}
		if tmpl, err = tmpl.Parse(`<div></div>`); err != nil {
			t.Fatal(err)
		}
		h := tmpl.Handle(&volumeController{}, AsState(&volumeState{})).(*liveHandler)
		if c, _ := h.uploadConfig("cover"); c.MaxFileSize != 10 || c.MaxEntries != 1 || c.ChunkSize != 0 {
			t.Errorf("%s: config = %+v, want the declared MaxFileSize 10, MaxEntries 1", name, c)
		}
	}
}
