package upload

import (
	"errors"
	"fmt"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// FileMetadata represents metadata for a file to be uploaded.
// Sent by client in UploadStartMessage before chunks are transmitted.
type FileMetadata struct {
	Name string `json:"name"` // Client-side filename
	Type string `json:"type"` // MIME type (e.g., "image/jpeg")
	Size int64  `json:"size"` // Total file size in bytes
}

// UploadStartMessage is sent by client to initiate upload(s).
// Server responds with entry IDs for tracking chunks.
type UploadStartMessage struct {
	Action     string         `json:"action"`      // Always "upload_start"
	UploadName string         `json:"upload_name"` // Field name (e.g., "avatar", "documents")
	Files      []FileMetadata `json:"files"`       // Metadata for each file to upload
}

// UploadStartResponse is sent by server after upload_start.
// Maps client file indices to server-generated entry IDs.
type UploadStartResponse struct {
	UploadName string            `json:"upload_name"`          // Field name
	ChunkSize  int               `json:"chunk_size,omitempty"` // UploadConfig.ChunkSize in bytes; omitted when unset, and the client then uses its own default
	Entries    []UploadEntryInfo `json:"entries"`              // Entry info for each file, or one entry that refuses all files, see RefuseUploadStart
}

// UploadEntryInfo contains entry ID and validation status.
type UploadEntryInfo struct {
	EntryID    string              `json:"entry_id"`           // Server-generated ID for tracking chunks
	ClientName string              `json:"client_name"`        // Original filename
	Valid      bool                `json:"valid"`              // Whether entry passed initial validation
	Error      string              `json:"error"`              // Error message if validation failed
	AutoUpload bool                `json:"auto_upload"`        // Whether to auto-upload on file selection
	Mode       string              `json:"mode"`               // Upload mode: "volume" | "direct" | "proxied" | "preview"
	External   *ExternalUploadMeta `json:"external,omitempty"` // Presigned upload metadata (Direct mode only)
	Sealed     string              `json:"sealed,omitempty"`   // The file, for the end of the upload without a WebSocket (Direct mode only)
	ClientType string              `json:"-"`                  // MIME type after Presign, for Sealed
	ClientSize int64               `json:"-"`                  // Size after Presign, for Sealed
}

// ExternalUploadMeta contains presigned upload configuration for external storage.
type ExternalUploadMeta struct {
	Uploader string            `json:"uploader"` // Uploader type (e.g., "s3")
	URL      string            `json:"url"`      // Presigned URL for upload
	Fields   map[string]string `json:"fields"`   // Form fields for multipart POST
	Headers  map[string]string `json:"headers"`  // HTTP headers for request
}

// UploadChunkMessage is sent by client to transmit file data.
// Chunks are sent sequentially until file is complete.
type UploadChunkMessage struct {
	Action      string `json:"action"`       // Always "upload_chunk"
	EntryID     string `json:"entry_id"`     // Server-provided entry ID
	ChunkBase64 string `json:"chunk_base64"` // Base64-encoded chunk data
	Offset      int64  `json:"offset"`       // Byte offset in file (for verification)
	Total       int64  `json:"total"`        // Total file size (for progress calculation)
}

// UploadProgressMessage is broadcast by server to client(s).
// Allows displaying upload progress in UI.
type UploadProgressMessage struct {
	Type       string `json:"type"`        // Always "upload_progress"
	UploadName string `json:"upload_name"` // Field name
	EntryID    string `json:"entry_id"`    // Entry being uploaded
	ClientName string `json:"client_name"` // Filename for display
	Progress   int    `json:"progress"`    // Percentage complete (0-100)
	BytesRecv  int64  `json:"bytes_recv"`  // Bytes received so far
	BytesTotal int64  `json:"bytes_total"` // Total file size
}

// UploadCompleteMessage is sent by client after all chunks transmitted.
// Server marks entries as done and calls ConsumeUpload.
type UploadCompleteMessage struct {
	Action     string   `json:"action"`      // Always "upload_complete"
	UploadName string   `json:"upload_name"` // Field name
	EntryIDs   []string `json:"entry_ids"`   // Entry IDs to mark complete
	N          uint64   `json:"n"`           // Number of the action, see send.ActionMessage
}

// UploadCompleteHTTPMessage is the end of a direct upload without a WebSocket
// (issue #448). A connection keeps the entry between upload_start and
// upload_complete, but each HTTP request has a fresh registry. So the client sends
// back the file that the answer to upload_start had.
type UploadCompleteHTTPMessage struct {
	Action     string               `json:"action"`      // "upload_complete"
	UploadName string               `json:"upload_name"` // Field name
	Entries    []CompletedEntryMeta `json:"entries"`     // The files, as the browser says
}

// CompletedEntryMeta is one file of an UploadCompleteHTTPMessage. An older client
// sends the address and no Sealed. Core refuses this file, so the user uploads it again.
type CompletedEntryMeta struct {
	ClientName string `json:"client_name"` // Original filename, for an error
	Sealed     string `json:"sealed"`      // UploadEntryInfo.Sealed
}

// CancelUploadMessage is sent by client to cancel an in-progress upload.
// Server cleans up temp files and removes entry from registry.
type CancelUploadMessage struct {
	Action  string `json:"action"`   // Always "cancel_upload"
	EntryID string `json:"entry_id"` // Entry to cancel
}

// CancelUploadResponse is sent by server after cancellation.
type CancelUploadResponse struct {
	Type    string `json:"type"`     // Always "upload_cancelled"
	EntryID string `json:"entry_id"` // Entry that was cancelled
	Success bool   `json:"success"`  // Whether cancellation succeeded
}

// ParseUploadStartMessage parses an upload_start action from JSON.
func ParseUploadStartMessage(data []byte) (*UploadStartMessage, error) {
	var msg UploadStartMessage
	if err := jsonutil.API.Unmarshal(data, &msg); err != nil {
		return nil, fmt.Errorf("failed to parse upload_start message: %w", err)
	}

	if msg.Action != "upload_start" {
		return nil, fmt.Errorf("expected action 'upload_start', got %q", msg.Action)
	}

	if msg.UploadName == "" {
		return nil, fmt.Errorf("upload_name is required")
	}

	if len(msg.Files) == 0 {
		return nil, fmt.Errorf("files array is empty")
	}

	// Validate file metadata
	for i, file := range msg.Files {
		if file.Name == "" {
			return nil, fmt.Errorf("file[%d]: name is required", i)
		}
		if file.Size < 0 {
			return nil, fmt.Errorf("file[%d]: size must not be negative", i)
		}
	}

	return &msg, nil
}

// RefuseUploadStart returns the answer that refuses all files of an upload_start: one
// entry with the reason and the name of the first file. The message can have a fault, so
// this reads only what the answer needs. It returns nil if that is not an upload_start
// with the name of a field.
func RefuseUploadStart(data []byte, reason string) *UploadStartResponse {
	var msg struct {
		Action     string `json:"action"`
		UploadName string `json:"upload_name"`
		Files      []struct {
			Name string `json:"name"`
		} `json:"files"`
	}
	_ = jsonutil.API.Unmarshal(data, &msg) // it keeps what comes before a fault
	if msg.Action != "upload_start" || msg.UploadName == "" {
		return nil
	}
	id, err := GenerateEntryID()
	if err != nil {
		return nil
	}
	entry := UploadEntryInfo{EntryID: id, Error: reason}
	if len(msg.Files) > 0 {
		entry.ClientName = msg.Files[0].Name
	}
	return &UploadStartResponse{UploadName: msg.UploadName, Entries: []UploadEntryInfo{entry}}
}

// ParseUploadChunkMessage parses an upload_chunk action from JSON.
func ParseUploadChunkMessage(data []byte) (*UploadChunkMessage, error) {
	var msg UploadChunkMessage
	if err := jsonutil.API.Unmarshal(data, &msg); err != nil {
		return nil, fmt.Errorf("failed to parse upload_chunk message: %w", err)
	}

	if msg.Action != "upload_chunk" {
		return nil, fmt.Errorf("expected action 'upload_chunk', got %q", msg.Action)
	}

	if msg.EntryID == "" {
		return nil, fmt.Errorf("entry_id is required")
	}

	if msg.ChunkBase64 == "" {
		return nil, fmt.Errorf("chunk_base64 is required")
	}

	if msg.Offset < 0 {
		return nil, fmt.Errorf("offset must be non-negative")
	}

	if msg.Total <= 0 {
		return nil, fmt.Errorf("total must be positive")
	}

	return &msg, nil
}

// ParseUploadCompleteMessage parses an upload_complete action from JSON.
func ParseUploadCompleteMessage(data []byte) (*UploadCompleteMessage, error) {
	var msg UploadCompleteMessage
	if err := jsonutil.API.Unmarshal(data, &msg); err != nil {
		return nil, fmt.Errorf("failed to parse upload_complete message: %w", err)
	}

	if msg.Action != "upload_complete" {
		return nil, fmt.Errorf("expected action 'upload_complete', got %q", msg.Action)
	}

	if msg.UploadName == "" {
		return nil, fmt.Errorf("upload_name is required")
	}

	if len(msg.EntryIDs) == 0 {
		return nil, fmt.Errorf("entry_ids array is empty")
	}

	return &msg, nil
}

// ParseUploadCompleteHTTPMessage parses the end of a direct upload without a
// WebSocket.
func ParseUploadCompleteHTTPMessage(data []byte) (*UploadCompleteHTTPMessage, error) {
	var msg UploadCompleteHTTPMessage
	if err := jsonutil.API.Unmarshal(data, &msg); err != nil {
		// The text of err has a part of the message, and a sealed file must not go into an error.
		return nil, errors.New("failed to parse upload_complete message")
	}
	if msg.UploadName == "" {
		return nil, fmt.Errorf("upload_name is required")
	}
	if len(msg.Entries) == 0 {
		return nil, fmt.Errorf("entries array is empty")
	}
	for i, e := range msg.Entries {
		if e.ClientName == "" {
			return nil, fmt.Errorf("entries[%d] missing client_name", i)
		}
	}
	return &msg, nil
}

// ParseCancelUploadMessage parses a cancel_upload action from JSON.
func ParseCancelUploadMessage(data []byte) (*CancelUploadMessage, error) {
	var msg CancelUploadMessage
	if err := jsonutil.API.Unmarshal(data, &msg); err != nil {
		return nil, fmt.Errorf("failed to parse cancel_upload message: %w", err)
	}

	if msg.Action != "cancel_upload" {
		return nil, fmt.Errorf("expected action 'cancel_upload', got %q", msg.Action)
	}

	if msg.EntryID == "" {
		return nil, fmt.Errorf("entry_id is required")
	}

	return &msg, nil
}

// SerializeUploadProgressMessage serializes UploadProgressMessage to JSON.
func SerializeUploadProgressMessage(msg *UploadProgressMessage) ([]byte, error) {
	return jsonutil.API.Marshal(msg)
}

// SerializeCancelUploadResponse serializes CancelUploadResponse to JSON.
func SerializeCancelUploadResponse(resp *CancelUploadResponse) ([]byte, error) {
	return jsonutil.API.Marshal(resp)
}
