package livetemplate

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/internal/upload"
)

const volumeStartMsg = `{"action":"upload_start","upload_name":"scan","files":[{"name":"x.png","type":"image/png","size":10}]}`

// TestVolumeUpload_RetainsFileAtDir verifies that a Volume field with Dir set
// stages the file under that directory (not the session temp tree) so it
// survives session cleanup — the app owns its lifecycle.
func TestVolumeUpload_RetainsFileAtDir(t *testing.T) {
	dir := t.TempDir()
	reg := upload.NewRegistry()
	if err := reg.CreateUpload("scan", UploadConfig{Mode: UploadModeVolume, Dir: dir}); err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}

	// No temp file manager needed: Dir-retained Volume never uses it.
	h := &liveHandler{}
	resp, err := h.buildUploadStartResponse([]byte(volumeStartMsg), "sess-1", reg, false)
	if err != nil {
		t.Fatalf("buildUploadStartResponse: %v", err)
	}
	if len(resp.Entries) != 1 || !resp.Entries[0].Valid {
		t.Fatalf("expected 1 valid entry, got %+v", resp.Entries)
	}
	if resp.Entries[0].Mode != "volume" {
		t.Errorf("expected mode=volume, got %q", resp.Entries[0].Mode)
	}

	u := reg.GetUpload("scan").(*upload.Upload)
	entry := u.GetEntry(resp.Entries[0].EntryID)
	if entry == nil {
		t.Fatal("entry not found in registry")
	}
	if !strings.HasPrefix(entry.TempPath, dir) {
		t.Errorf("expected TempPath under Dir %q, got %q", dir, entry.TempPath)
	}
	if _, err := os.Stat(entry.TempPath); err != nil {
		t.Errorf("retained file should exist: %v", err)
	}
}

// TestDirectUpload_NilExternal_NoPanic verifies the handshake returns an error
// entry (not a panic) when a field is explicitly Mode:Direct without a presigner.
func TestDirectUpload_NilExternal_NoPanic(t *testing.T) {
	reg := upload.NewRegistry()
	if err := reg.CreateUpload("x", UploadConfig{Mode: UploadModeDirect}); err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}
	h := &liveHandler{}
	raw := []byte(`{"action":"upload_start","upload_name":"x","files":[{"name":"a.png","type":"image/png","size":10}]}`)
	resp, err := h.buildUploadStartResponse(raw, "sess", reg, false)
	if err != nil {
		t.Fatalf("buildUploadStartResponse: %v", err)
	}
	if len(resp.Entries) != 1 || resp.Entries[0].Valid {
		t.Fatalf("expected 1 invalid entry, got %+v", resp.Entries)
	}
	if resp.Entries[0].Error == "" {
		t.Error("expected an error message for Direct mode without External")
	}
}

// TestVolumeUpload_EphemeralWithoutDir verifies that a Volume field with no Dir
// stages under the session temp tree (.uploads), preserving the legacy
// stage-then-app-moves pattern.
func TestVolumeUpload_EphemeralWithoutDir(t *testing.T) {
	tfm, err := upload.NewTempFileManager("")
	if err != nil {
		t.Fatalf("NewTempFileManager: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(".uploads"); err != nil {
			t.Logf("cleanup .uploads failed: %v", err)
		}
	})

	reg := upload.NewRegistry()
	if err := reg.CreateUpload("scan", UploadConfig{Mode: UploadModeVolume}); err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}

	h := &liveHandler{tempFileManager: tfm}
	resp, err := h.buildUploadStartResponse([]byte(volumeStartMsg), "sess-1", reg, false)
	if err != nil {
		t.Fatalf("buildUploadStartResponse: %v", err)
	}
	if len(resp.Entries) != 1 || !resp.Entries[0].Valid {
		t.Fatalf("expected 1 valid entry, got %+v", resp.Entries)
	}

	u := reg.GetUpload("scan").(*upload.Upload)
	entry := u.GetEntry(resp.Entries[0].EntryID)
	if entry == nil || !strings.Contains(entry.TempPath, ".uploads") {
		t.Errorf("expected ephemeral TempPath under .uploads, got %q", entry.TempPath)
	}
}

type chunkSizeState struct{ Count int }

type chunkSizeController struct{}

// TestUploadStartResponse_CarriesChunkSize covers #572: the reply to the
// client's upload_start message carries UploadConfig.ChunkSize as a top-level
// "chunk_size" number in bytes, and omits the key when the field is unset.
func TestUploadStartResponse_CarriesChunkSize(t *testing.T) {
	cases := []struct {
		name      string
		chunkSize int
		want      float64
		present   bool
	}{
		{name: "configured", chunkSize: 512 * 1024, want: 512 * 1024, present: true},
		{name: "unset", chunkSize: 0, present: false},
		{name: "negative", chunkSize: -1, present: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpl, err := New("chunk-size",
				WithAuthenticator(&fixedGroupAuth{groupID: t.Name()}),
				WithUpload("scan", UploadConfig{Mode: UploadModeVolume, Dir: t.TempDir(), ChunkSize: tc.chunkSize}),
			)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if tmpl, err = tmpl.Parse(`<div>{{.Count}}</div>`); err != nil {
				t.Fatalf("Parse: %v", err)
			}
			server := httptest.NewServer(tmpl.Handle(&chunkSizeController{}, AsState(&chunkSizeState{})))
			defer server.Close()

			ws := connectWS(t, "ws"+strings.TrimPrefix(server.URL, "http")+"/")
			defer func() { _ = ws.Close() }()
			if err := ws.WriteMessage(websocket.TextMessage, []byte(volumeStartMsg)); err != nil {
				t.Fatalf("ws write: %v", err)
			}
			resp := readWSUpdate(t, ws, 2*time.Second)

			if resp["upload_name"] != "scan" {
				t.Fatalf("not an upload_start response: %#v", resp)
			}
			if entries, _ := resp["entries"].([]interface{}); len(entries) != 1 {
				t.Fatalf("expected 1 entry, got %#v", resp["entries"])
			}
			got, present := resp["chunk_size"]
			if present != tc.present {
				t.Fatalf("chunk_size present = %v, want %v (response %#v)", present, tc.present, resp)
			}
			if tc.present && got != tc.want {
				t.Errorf("chunk_size = %v, want %v", got, tc.want)
			}
		})
	}
}
