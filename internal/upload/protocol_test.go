package upload

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseUploadStartMessage(t *testing.T) {
	tests := []struct {
		name     string
		json     string
		wantErr  bool
		errMsg   string
		validate func(*testing.T, *UploadStartMessage)
	}{
		{
			name: "valid single file",
			json: `{
				"action": "upload_start",
				"upload_name": "avatar",
				"files": [
					{"name": "photo.jpg", "type": "image/jpeg", "size": 1024}
				]
			}`,
			wantErr: false,
			validate: func(t *testing.T, msg *UploadStartMessage) {
				if msg.Action != "upload_start" {
					t.Errorf("Expected action 'upload_start', got %q", msg.Action)
				}
				if msg.UploadName != "avatar" {
					t.Errorf("Expected upload_name 'avatar', got %q", msg.UploadName)
				}
				if len(msg.Files) != 1 {
					t.Errorf("Expected 1 file, got %d", len(msg.Files))
				}
				if msg.Files[0].Name != "photo.jpg" {
					t.Errorf("Expected filename 'photo.jpg', got %q", msg.Files[0].Name)
				}
				if msg.Files[0].Size != 1024 {
					t.Errorf("Expected size 1024, got %d", msg.Files[0].Size)
				}
			},
		},
		{
			name: "valid multiple files",
			json: `{
				"action": "upload_start",
				"upload_name": "documents",
				"files": [
					{"name": "doc1.pdf", "type": "application/pdf", "size": 5000},
					{"name": "doc2.txt", "type": "text/plain", "size": 2000}
				]
			}`,
			wantErr: false,
			validate: func(t *testing.T, msg *UploadStartMessage) {
				if len(msg.Files) != 2 {
					t.Errorf("Expected 2 files, got %d", len(msg.Files))
				}
			},
		},
		{
			name: "missing action",
			json: `{
				"upload_name": "avatar",
				"files": [{"name": "photo.jpg", "type": "image/jpeg", "size": 1024}]
			}`,
			wantErr: true,
			errMsg:  "expected action 'upload_start'",
		},
		{
			name: "wrong action",
			json: `{
				"action": "upload_chunk",
				"upload_name": "avatar",
				"files": [{"name": "photo.jpg", "type": "image/jpeg", "size": 1024}]
			}`,
			wantErr: true,
			errMsg:  "expected action 'upload_start'",
		},
		{
			name: "missing upload_name",
			json: `{
				"action": "upload_start",
				"files": [{"name": "photo.jpg", "type": "image/jpeg", "size": 1024}]
			}`,
			wantErr: true,
			errMsg:  "upload_name is required",
		},
		{
			name: "empty files array",
			json: `{
				"action": "upload_start",
				"upload_name": "avatar",
				"files": []
			}`,
			wantErr: true,
			errMsg:  "files array is empty",
		},
		{
			name: "file missing name",
			json: `{
				"action": "upload_start",
				"upload_name": "avatar",
				"files": [{"type": "image/jpeg", "size": 1024}]
			}`,
			wantErr: true,
			errMsg:  "name is required",
		},
		{
			name: "file with zero size", // the server refuses this file alone
			json: `{
				"action": "upload_start",
				"upload_name": "avatar",
				"files": [{"name": "photo.jpg", "type": "image/jpeg", "size": 0}]
			}`,
			validate: func(t *testing.T, msg *UploadStartMessage) {
				if len(msg.Files) != 1 || msg.Files[0].Size != 0 {
					t.Errorf("Expected one file of size 0, got %+v", msg.Files)
				}
			},
		},
		{
			name: "file with negative size",
			json: `{
				"action": "upload_start",
				"upload_name": "avatar",
				"files": [{"name": "photo.jpg", "type": "image/jpeg", "size": -100}]
			}`,
			wantErr: true,
			errMsg:  "size must not be negative",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseUploadStartMessage([]byte(tt.json))

			if tt.wantErr {
				if err == nil {
					t.Errorf("Expected error, got nil")
					return
				}
				if tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("Expected error containing %q, got %q", tt.errMsg, err.Error())
				}
				return
			}

			if err != nil {
				t.Errorf("Unexpected error: %v", err)
				return
			}

			if tt.validate != nil {
				tt.validate(t, msg)
			}
		})
	}
}

func TestRefuseUploadStart(t *testing.T) {
	for name, tt := range map[string]struct {
		message string
		file    string
		none    bool
	}{
		"two files":         {`{"action":"upload_start","upload_name":"doc","files":[{"name":"a","size":1},{"name":"b","size":1}]}`, "a", false},
		"no files":          {`{"action":"upload_start","upload_name":"doc","files":[]}`, "", false},
		"files is no list":  {`{"action":"upload_start","upload_name":"doc","files":7}`, "", false},
		"size is a text":    {`{"files":[{"name":"a","size":"1"}],"upload_name":"doc","action":"upload_start"}`, "a", false},
		"cut off":           {`{"action":"upload_start","upload_name":"doc","files":[{"name":"a","si`, "a", false},
		"no field":          {`{"action":"upload_start","files":[{"name":"a","size":1}]}`, "", true},
		"cut off too early": {`{"action":"upload_start","upload_na`, "", true},
		"other action":      {`{"action":"upload_complete","upload_name":"doc"}`, "", true},
		"no JSON":           {`nonsense`, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			got := RefuseUploadStart([]byte(tt.message), "no right")
			if got == nil || tt.none {
				if (got == nil) != tt.none {
					t.Fatalf("got %+v, want none: %v", got, tt.none)
				}
				return
			}
			if got.UploadName != "doc" || len(got.Entries) != 1 {
				t.Fatalf("got %+v, want one entry for doc", got)
			}
			if e := got.Entries[0]; e.EntryID == "" || e.ClientName != tt.file || e.Valid || e.Error != "no right" {
				t.Errorf("got the entry %+v, want %q refused", e, tt.file)
			}
		})
	}
}

func TestParseUploadChunkMessage(t *testing.T) {
	tests := []struct {
		name     string
		json     string
		wantErr  bool
		errMsg   string
		validate func(*testing.T, *UploadChunkMessage)
	}{
		{
			name: "valid chunk",
			json: `{
				"action": "upload_chunk",
				"entry_id": "entry-123",
				"chunk_base64": "SGVsbG8gV29ybGQ=",
				"offset": 0,
				"total": 11
			}`,
			wantErr: false,
			validate: func(t *testing.T, msg *UploadChunkMessage) {
				if msg.Action != "upload_chunk" {
					t.Errorf("Expected action 'upload_chunk', got %q", msg.Action)
				}
				if msg.EntryID != "entry-123" {
					t.Errorf("Expected entry_id 'entry-123', got %q", msg.EntryID)
				}
				if msg.ChunkBase64 != "SGVsbG8gV29ybGQ=" {
					t.Errorf("Expected chunk_base64 'SGVsbG8gV29ybGQ=', got %q", msg.ChunkBase64)
				}
				if msg.Offset != 0 {
					t.Errorf("Expected offset 0, got %d", msg.Offset)
				}
				if msg.Total != 11 {
					t.Errorf("Expected total 11, got %d", msg.Total)
				}
			},
		},
		{
			name: "valid chunk with offset",
			json: `{
				"action": "upload_chunk",
				"entry_id": "entry-456",
				"chunk_base64": "Y2h1bmsy",
				"offset": 1024,
				"total": 2048
			}`,
			wantErr: false,
		},
		{
			name: "wrong action",
			json: `{
				"action": "upload_start",
				"entry_id": "entry-123",
				"chunk_base64": "data",
				"offset": 0,
				"total": 100
			}`,
			wantErr: true,
			errMsg:  "expected action 'upload_chunk'",
		},
		{
			name: "missing entry_id",
			json: `{
				"action": "upload_chunk",
				"chunk_base64": "data",
				"offset": 0,
				"total": 100
			}`,
			wantErr: true,
			errMsg:  "entry_id is required",
		},
		{
			name: "missing chunk_base64",
			json: `{
				"action": "upload_chunk",
				"entry_id": "entry-123",
				"offset": 0,
				"total": 100
			}`,
			wantErr: true,
			errMsg:  "chunk_base64 is required",
		},
		{
			name: "negative offset",
			json: `{
				"action": "upload_chunk",
				"entry_id": "entry-123",
				"chunk_base64": "data",
				"offset": -1,
				"total": 100
			}`,
			wantErr: true,
			errMsg:  "offset must be non-negative",
		},
		{
			name: "zero total",
			json: `{
				"action": "upload_chunk",
				"entry_id": "entry-123",
				"chunk_base64": "data",
				"offset": 0,
				"total": 0
			}`,
			wantErr: true,
			errMsg:  "total must be positive",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseUploadChunkMessage([]byte(tt.json))

			if tt.wantErr {
				if err == nil {
					t.Errorf("Expected error, got nil")
					return
				}
				if tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("Expected error containing %q, got %q", tt.errMsg, err.Error())
				}
				return
			}

			if err != nil {
				t.Errorf("Unexpected error: %v", err)
				return
			}

			if tt.validate != nil {
				tt.validate(t, msg)
			}
		})
	}
}

func TestParseUploadCompleteMessage(t *testing.T) {
	tests := []struct {
		name     string
		json     string
		wantErr  bool
		errMsg   string
		validate func(*testing.T, *UploadCompleteMessage)
	}{
		{
			name: "valid single entry",
			json: `{
				"action": "upload_complete",
				"upload_name": "avatar",
				"entry_ids": ["entry-123"]
			}`,
			wantErr: false,
			validate: func(t *testing.T, msg *UploadCompleteMessage) {
				if msg.Action != "upload_complete" {
					t.Errorf("Expected action 'upload_complete', got %q", msg.Action)
				}
				if msg.UploadName != "avatar" {
					t.Errorf("Expected upload_name 'avatar', got %q", msg.UploadName)
				}
				if len(msg.EntryIDs) != 1 {
					t.Errorf("Expected 1 entry, got %d", len(msg.EntryIDs))
				}
				if msg.EntryIDs[0] != "entry-123" {
					t.Errorf("Expected entry_id 'entry-123', got %q", msg.EntryIDs[0])
				}
			},
		},
		{
			name: "valid multiple entries",
			json: `{
				"action": "upload_complete",
				"upload_name": "documents",
				"entry_ids": ["entry-1", "entry-2", "entry-3"]
			}`,
			wantErr: false,
			validate: func(t *testing.T, msg *UploadCompleteMessage) {
				if len(msg.EntryIDs) != 3 {
					t.Errorf("Expected 3 entries, got %d", len(msg.EntryIDs))
				}
			},
		},
		{
			name: "wrong action",
			json: `{
				"action": "upload_chunk",
				"upload_name": "avatar",
				"entry_ids": ["entry-123"]
			}`,
			wantErr: true,
			errMsg:  "expected action 'upload_complete'",
		},
		{
			name: "missing upload_name",
			json: `{
				"action": "upload_complete",
				"entry_ids": ["entry-123"]
			}`,
			wantErr: true,
			errMsg:  "upload_name is required",
		},
		{
			name: "empty entry_ids",
			json: `{
				"action": "upload_complete",
				"upload_name": "avatar",
				"entry_ids": []
			}`,
			wantErr: true,
			errMsg:  "entry_ids array is empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseUploadCompleteMessage([]byte(tt.json))

			if tt.wantErr {
				if err == nil {
					t.Errorf("Expected error, got nil")
					return
				}
				if tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("Expected error containing %q, got %q", tt.errMsg, err.Error())
				}
				return
			}

			if err != nil {
				t.Errorf("Unexpected error: %v", err)
				return
			}

			if tt.validate != nil {
				tt.validate(t, msg)
			}
		})
	}
}

func TestParseUploadCompleteHTTPMessage(t *testing.T) {
	tests := []struct {
		name     string
		json     string
		wantErr  bool
		errMsg   string
		validate func(*testing.T, *UploadCompleteHTTPMessage)
	}{
		{
			name:    "valid single entry",
			json:    `{"action":"upload_complete","upload_name":"avatar","entries":[{"client_name":"a.png","sealed":"text"}]}`,
			wantErr: false,
			validate: func(t *testing.T, msg *UploadCompleteHTTPMessage) {
				if msg.UploadName != "avatar" {
					t.Errorf("Expected upload_name 'avatar', got %q", msg.UploadName)
				}
				if len(msg.Entries) != 1 || msg.Entries[0].Sealed != "text" {
					t.Errorf("Expected 1 entry with its text, got %+v", msg.Entries)
				}
			},
		},
		{
			name:    "missing upload_name",
			json:    `{"action":"upload_complete","entries":[{"client_name":"a.png","sealed":"text"}]}`,
			wantErr: true,
			errMsg:  "upload_name is required",
		},
		{
			name:    "empty entries",
			json:    `{"action":"upload_complete","upload_name":"avatar","entries":[]}`,
			wantErr: true,
			errMsg:  "entries array is empty",
		},
		{
			name: "entry of an older client", // core refuses the file, and not the message
			json: `{"action":"upload_complete","upload_name":"avatar","entries":[{"client_name":"a.png","type":"image/png","size":10,"ref":"https://cdn/a.png"}]}`,
			validate: func(t *testing.T, msg *UploadCompleteHTTPMessage) {
				if len(msg.Entries) != 1 || msg.Entries[0].Sealed != "" {
					t.Errorf("Expected 1 entry without sealed, got %+v", msg.Entries)
				}
			},
		},
		{
			name:    "entry missing client_name",
			json:    `{"action":"upload_complete","upload_name":"avatar","entries":[{"client_name":"","sealed":"text"}]}`,
			wantErr: true,
			errMsg:  "missing client_name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseUploadCompleteHTTPMessage([]byte(tt.json))
			if tt.wantErr {
				if err == nil {
					t.Errorf("Expected error, got nil")
					return
				}
				if tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("Expected error containing %q, got %q", tt.errMsg, err.Error())
				}
				return
			}
			if err != nil {
				t.Errorf("Unexpected error: %v", err)
				return
			}
			if tt.validate != nil {
				tt.validate(t, msg)
			}
		})
	}
}

func TestParseCancelUploadMessage(t *testing.T) {
	tests := []struct {
		name     string
		json     string
		wantErr  bool
		errMsg   string
		validate func(*testing.T, *CancelUploadMessage)
	}{
		{
			name: "valid cancel",
			json: `{
				"action": "cancel_upload",
				"entry_id": "entry-123"
			}`,
			wantErr: false,
			validate: func(t *testing.T, msg *CancelUploadMessage) {
				if msg.Action != "cancel_upload" {
					t.Errorf("Expected action 'cancel_upload', got %q", msg.Action)
				}
				if msg.EntryID != "entry-123" {
					t.Errorf("Expected entry_id 'entry-123', got %q", msg.EntryID)
				}
			},
		},
		{
			name: "wrong action",
			json: `{
				"action": "upload_start",
				"entry_id": "entry-123"
			}`,
			wantErr: true,
			errMsg:  "expected action 'cancel_upload'",
		},
		{
			name: "missing entry_id",
			json: `{
				"action": "cancel_upload"
			}`,
			wantErr: true,
			errMsg:  "entry_id is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := ParseCancelUploadMessage([]byte(tt.json))

			if tt.wantErr {
				if err == nil {
					t.Errorf("Expected error, got nil")
					return
				}
				if tt.errMsg != "" && !strings.Contains(err.Error(), tt.errMsg) {
					t.Errorf("Expected error containing %q, got %q", tt.errMsg, err.Error())
				}
				return
			}

			if err != nil {
				t.Errorf("Unexpected error: %v", err)
				return
			}

			if tt.validate != nil {
				tt.validate(t, msg)
			}
		})
	}
}

func TestSerializeUploadProgressMessage(t *testing.T) {
	msg := &UploadProgressMessage{
		Type:       "upload_progress",
		UploadName: "avatar",
		EntryID:    "entry-123",
		ClientName: "photo.jpg",
		Progress:   50,
		BytesRecv:  512,
		BytesTotal: 1024,
	}

	data, err := SerializeUploadProgressMessage(msg)
	if err != nil {
		t.Fatalf("Failed to serialize: %v", err)
	}

	// Verify it's valid JSON
	var parsed UploadProgressMessage
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Failed to parse serialized JSON: %v", err)
	}

	if parsed.Progress != 50 {
		t.Errorf("Expected progress 50, got %d", parsed.Progress)
	}
	if parsed.BytesRecv != 512 {
		t.Errorf("Expected bytes_recv 512, got %d", parsed.BytesRecv)
	}
}

func TestSerializeCancelUploadResponse(t *testing.T) {
	resp := &CancelUploadResponse{
		EntryID: "entry-123",
		Success: true,
	}

	data, err := SerializeCancelUploadResponse(resp)
	if err != nil {
		t.Fatalf("Failed to serialize: %v", err)
	}

	// Verify it's valid JSON
	var parsed CancelUploadResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Failed to parse serialized JSON: %v", err)
	}

	if parsed.EntryID != "entry-123" {
		t.Errorf("Expected entry_id 'entry-123', got %q", parsed.EntryID)
	}
	if !parsed.Success {
		t.Error("Expected success true")
	}
}
