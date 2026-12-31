package livetemplate

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

// handleUploadAction routes upload-related WebSocket actions to appropriate handlers.
// Returns (handled=true, err) if this was an upload action, (handled=false, nil) otherwise.
func (h *liveHandler) handleUploadAction(ctx context.Context, rawData []byte, msg message, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) (bool, error) {
	switch msg.Action {
	case "upload_start", "upload_chunk", "upload_complete", "cancel_upload":
		// handled below
	default:
		return false, nil // Not an upload action
	}

	// No blanket temp-manager requirement: only Volume mode stages to disk, and
	// its handshake branch guards a nil manager. Direct/Proxied/Preview need no
	// local filesystem, so their handshake/complete actions work without one.

	switch msg.Action {
	case "upload_start":
		return true, h.handleUploadStart(rawData, state, uploadRegistry, connection)
	case "upload_chunk":
		return true, h.handleUploadChunk(rawData, state, uploadRegistry, connection)
	case "upload_complete":
		return true, h.handleUploadComplete(ctx, rawData, state, uploadRegistry, connection)
	default: // cancel_upload — gate switch above guarantees only upload actions reach here
		return true, h.handleCancelUpload(rawData, uploadRegistry, connection)
	}
}

// handleUploadStart processes upload_start action from WebSocket client.
// Client sends file metadata, server creates upload entries and responds with entry IDs.
func (h *liveHandler) handleUploadStart(rawData []byte, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) error {
	started := time.Now()
	// An upload starts staging files, so it passes the action guard first.
	if h.actionGuard != nil {
		guardCtx := NewContext(context.Background(), "upload_start", nil).withConnectRequest(state.opened)
		guardCtx.shared.canEnd(h, endsNowhere)
		guardCtx = guardCtx.WithUserID(connection.UserID).WithGroupID(connection.GroupID)
		err := h.guardAction(guardCtx)
		guardCtx.dropEvents("WithActionGuard for an upload")
		if err != nil {
			h.refuseUploadStart("m5", rawData, err.Error(), state, uploadRegistry, connection)
			return err
		}
	}
	// A new choice of files replaces the ones that failed.
	changed := false
	if startMsg, err := upload.ParseUploadStartMessage(rawData); err == nil {
		if u, err := findUpload(uploadRegistry, startMsg.UploadName); err == nil {
			changed = u.RemoveFailed()
		}
	}

	response, err := h.buildUploadStartResponse(rawData, state.uploadDir, uploadRegistry, false)
	if err != nil {
		h.refuseUploadStart("m5", rawData, err.Error(), state, uploadRegistry, connection)
		return err
	}
	// This connection knows the address. But the client uses HTTP for the end of the
	// upload if the connection is gone then.
	h.sealDirect(state.opened.r, connection.GroupID, connection.UserID, started, response)

	if err := replyUploadStart(connection, response); err != nil {
		return err
	}

	// The client creates the new entries from this response, so the page needs
	// an update only to take an old error away or to show a new one.
	changed = changed || slices.ContainsFunc(response.Entries, func(e upload.UploadEntryInfo) bool { return !e.Valid })
	if changed {
		return h.sendPage(connection, "m5", state.state, state.getMessages())
	}
	return nil
}

// refuseUploadStart answers an upload_start that core cannot take, and shows the reason at
// the field. Without an answer, the client waits, and takes the answer to its next choice
// for this one. rule is the one of list m that applies to the message. It reports whether the
// message is an upload_start with the name of a field.
func (h *liveHandler) refuseUploadStart(rule string, rawData []byte, reason string, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) bool {
	response := upload.RefuseUploadStart(rawData, reason)
	if response == nil {
		return false
	}
	changed := keepRefusal(uploadRegistry, response)
	err := replyUploadStart(connection, response)
	if err == nil && changed {
		err = h.sendPage(connection, rule, state.state, state.getMessages())
	}
	if err != nil {
		slog.Warn("Cannot answer the start of an upload",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
	}
	return true
}

// keepRefusal puts the entry of a refused choice in place of the ones that failed before,
// and reports whether the page needs an update. A browser above the rate limit gets no
// update for each message.
func keepRefusal(uploadRegistry uploadRegistry, response *upload.UploadStartResponse) bool {
	u, err := findUpload(uploadRegistry, response.UploadName)
	if err != nil {
		return false // the app did not declare the field
	}
	refused := response.Entries[0]
	if refused.Error == tooManyRequests && u.GetError() == tooManyRequests {
		return false
	}
	u.RemoveFailed()
	u.AddRefused(&uploadtypes.UploadEntry{ID: refused.EntryID, ClientName: refused.ClientName, Error: refused.Error})
	return true
}

func replyUploadStart(connection *session.Connection, response *upload.UploadStartResponse) error {
	data, err := jsonutil.API.Marshal(response)
	if err != nil {
		return fmt.Errorf("failed to marshal upload_start response: %w", err)
	}
	if err := connection.Reply(WSTextMessage, data); err != nil {
		return fmt.Errorf("failed to send upload_start response: %w", err)
	}
	return nil
}

// buildUploadStartResponse checks the files of an upload_start and makes the answer,
// which the caller sends. A refused file has an entry in the registry with the reason, so
// that the page can show it. overHTTP is true without a WebSocket.
func (h *liveHandler) buildUploadStartResponse(rawData []byte, uploadDir string, uploadRegistry uploadRegistry, overHTTP bool) (*upload.UploadStartResponse, error) {
	// Parse upload_start message from raw transport data
	startMsg, err := upload.ParseUploadStartMessage(rawData)
	if err != nil {
		slog.Warn("Cannot read the start of an upload",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
		return nil, errors.New(cannotTakeUpload)
	}

	uploadInstance, err := findUpload(uploadRegistry, startMsg.UploadName)
	if err != nil {
		return nil, err
	}

	mode := uploadInstance.Config.Mode

	// Validate file count
	files := startMsg.Files
	countErr := upload.ValidateCount(len(files), uploadInstance.Config)
	if overHTTP && mode == uploadtypes.UploadModeDirect {
		countErr = validateDirectCount(len(files), uploadInstance.Config)
	}
	if countErr != nil {
		files = files[:1] // one entry has the reason for all, because the message can name very many
	}

	// Create upload entries for each file
	response := &upload.UploadStartResponse{
		UploadName: startMsg.UploadName,
		ChunkSize:  max(uploadInstance.Config.ChunkSize, 0),
		Entries:    make([]upload.UploadEntryInfo, 0, len(files)),
	}

	add := uploadInstance.Adder()
	for _, fileMeta := range files {
		entryID, err := upload.GenerateEntryID()
		if err != nil {
			return nil, fmt.Errorf("failed to generate entry ID: %w", err)
		}
		entry := &uploadtypes.UploadEntry{
			ID:         entryID,
			ClientName: fileMeta.Name,
			ClientType: fileMeta.Type,
			ClientSize: fileMeta.Size,
		}
		info := upload.UploadEntryInfo{
			EntryID:    entryID,
			ClientName: fileMeta.Name,
			AutoUpload: uploadInstance.Config.AutoUpload,
			Mode:       mode.String(),
		}
		refusal := countErr
		if refusal == nil {
			info.External, refusal = h.takeFile(uploadInstance, entry, add, uploadDir, overHTTP)
			info.ClientType, info.ClientSize = entry.ClientType, entry.ClientSize
		}
		if refusal != nil {
			info.Error = refusal.Error()
			entry.Valid, entry.Error = false, info.Error
			uploadInstance.AddRefused(entry)
		}
		info.Valid = refusal == nil
		response.Entries = append(response.Entries, info)
	}

	return response, nil
}

// takeFile checks one file of an upload_start, and prepares what its mode needs before
// the bytes come. add is the Adder of the message. The user sees the text of the error.
func (h *liveHandler) takeFile(u *upload.Upload, entry *uploadtypes.UploadEntry, add func(*uploadtypes.UploadEntry) error, uploadDir string, overHTTP bool) (*upload.ExternalUploadMeta, error) {
	if entry.ClientSize == 0 {
		return nil, &upload.ValidationError{Field: "size", Message: "the file is empty"}
	}
	switch u.Config.Mode {
	case uploadtypes.UploadModeDirect:
		return presign(u, entry, add)

	case uploadtypes.UploadModeProxied:
		// The bytes come in a request of their own, and streamProxiedPart makes the entry
		// that counts.
		return nil, upload.ValidateEntry(entry, u.Config)

	case uploadtypes.UploadModePreview:
		// The file stays on the device. The app gets only its name, type and size.
		if err := upload.ValidateEntry(entry, u.Config); err != nil {
			return nil, err
		}
		entry.Preview, entry.Done, entry.Progress = true, true, 100
		return nil, add(entry)

	default: // UploadModeVolume
		if overHTTP {
			// stageVolumePart makes the file when the bytes come. Nothing would remove a file
			// from here, because each request has its own registry.
			return nil, upload.ValidateEntry(entry, u.Config)
		}
		return nil, h.stageUpload(u, entry, add, uploadDir)
	}
}

// presign gets the address in the storage to which the browser sends the file.
func presign(u *upload.Upload, entry *uploadtypes.UploadEntry, add func(*uploadtypes.UploadEntry) error) (*upload.ExternalUploadMeta, error) {
	if u.Config.External == nil {
		return nil, errors.New("direct upload mode requires an External presigner")
	}
	var meta uploadtypes.UploadMeta
	err := called("Presigner", func() (err error) {
		meta, err = u.Config.External.Presign(entry)
		return err
	})
	if isPanic(err) {
		return nil, err
	}
	if err != nil {
		if text := fieldErrorText(err); text != "" {
			return nil, errors.New(text)
		}
		slog.Error("Failed to get the address of an upload",
			slog.String("component", "upload_handler"),
			slog.String("upload_name", u.Name),
			slog.Any("error", err))
		return nil, errors.New(cannotTakeUpload)
	}
	entry.ExternalRef = meta.URL
	if err := add(entry); err != nil {
		return nil, err
	}
	return &upload.ExternalUploadMeta{
		Uploader: meta.Uploader,
		URL:      meta.URL,
		Fields:   meta.Fields,
		Headers:  meta.Headers,
	}, nil
}

// fieldErrorText returns the text that an app wrote for its user, or "" if err is no
// field error.
func fieldErrorText(err error) string {
	var one FieldError
	if errors.As(err, &one) {
		return one.Message
	}
	var many MultiError
	errors.As(err, &many)
	texts := make([]string, len(many))
	for i, e := range many {
		texts[i] = e.Message
	}
	return strings.Join(texts, "; ")
}

// stageUpload makes the file to which handleUploadChunk adds the bytes. With Dir it stays
// there, and the app owns it. If not, it goes with the folder of the connection.
func (h *liveHandler) stageUpload(u *upload.Upload, entry *uploadtypes.UploadEntry, add func(*uploadtypes.UploadEntry) error, uploadDir string) error {
	var err error
	if entry.TempPath, err = h.newUploadFile(u.Config.Dir, uploadDir, u.Name, entry.ID); err != nil {
		return err
	}
	if err := add(entry); err != nil {
		removeUploadFile(entry.TempPath)
		return err
	}
	return nil
}

// newUploadFile makes an empty file in dir, or in the folder temp of the server if dir is
// empty. The user can see the text of the error.
func (h *liveHandler) newUploadFile(dir, temp, field, entryID string) (path string, err error) {
	if dir != "" {
		path, err = upload.CreateRetainedFile(dir, field, entryID)
	} else if tfm, ok := h.tempFileManager.(*upload.TempFileManager); ok && tfm != nil {
		path, err = tfm.CreateTempFile(temp, entryID)
	} else {
		return "", errors.New("uploads unavailable: temp file manager not initialized")
	}
	if err != nil {
		return "", noUploadFile(field, err)
	}
	return path, nil
}

// noUploadFile puts err into the log, because it has a path of the server, and returns
// the error for the user.
func noUploadFile(field string, err error) error {
	slog.Error("Failed to write the file of an upload",
		slog.String("component", "upload_handler"),
		slog.String("upload_name", field),
		slog.Any("error", err))
	return errors.New(cannotTakeUpload)
}

// findUploadEntry returns an entry and the upload it belongs to, or nil.
func findUploadEntry(registry *upload.Registry, entryID string) (*upload.Upload, *uploadtypes.UploadEntry) {
	for _, u := range registry.GetAllUploads() {
		if entry := u.GetEntry(entryID); entry != nil {
			return u, entry
		}
	}
	return nil, nil
}

// takeUploadMessage reports whether a message belongs to an upload that the
// server accepted, and takes it from the budget of this upload. It reads the
// message only while an upload has a budget. Without one, a message that the
// rate limit refuses costs no JSON parsing.
func takeUploadMessage(data []byte, uploads uploadRegistry) bool {
	registry, ok := uploads.(*upload.Registry)
	if !ok {
		return false
	}
	all := registry.GetAllUploads()
	open := false
	for _, u := range all {
		open = open || u.HasBudget()
	}
	if !open {
		return false
	}
	var msg struct {
		Action     string   `json:"action"`
		UploadName string   `json:"upload_name"`
		EntryID    string   `json:"entry_id"`
		EntryIDs   []string `json:"entry_ids"`
	}
	if err := jsonutil.API.Unmarshal(data, &msg); err != nil {
		return false
	}
	switch msg.Action {
	case "upload_chunk", "cancel_upload":
		for _, u := range all {
			if u.TakeMessage(msg.EntryID, msg.Action == "cancel_upload") {
				return true
			}
		}
	case "upload_complete":
		u := all[msg.UploadName]
		if u == nil || len(msg.EntryIDs) == 0 {
			return false
		}
		free := true
		for _, id := range msg.EntryIDs {
			free = u.TakeMessage(id, true) && free
		}
		return free
	}
	return false
}

// failUpload ends an upload that cannot become whole. Its file goes, and its
// entry stays with the error until the next upload to the same field.
func failUpload(u *upload.Upload, entry *uploadtypes.UploadEntry) {
	removeUploadFile(u.File(entry))
	_ = u.UpdateEntry(entry.ID, func(e *uploadtypes.UploadEntry) {
		e.Valid = false
		e.Error = e.ClientName + " did not arrive complete, upload it again"
		e.TempPath = ""
	})
}

// removeUploadFile removes the file at a path, if there is one.
func removeUploadFile(path string) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		slog.Warn("Failed to remove upload file",
			slog.String("component", "upload_handler"),
			slog.String("path", path),
			slog.Any("error", err))
	}
}

// removeUploadFolder removes the files of one connection or one request. files is nil
// for an app whose uploads need no such folder.
func removeUploadFolder(files uploadTempFileManager, name string) {
	if files == nil {
		return
	}
	if err := files.RemoveSession(name); err != nil {
		slog.Warn("Failed to remove an upload folder",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
	}
}

// removeKeptUploads removes files from the folders of the app (UploadConfig.Dir) that no
// action got: all files of a refused request, or the parts of files that a closed
// connection leaves.
func removeKeptUploads(uploads uploadRegistry, onlyParts bool) {
	registry, ok := uploads.(*upload.Registry)
	if !ok {
		return
	}
	for _, u := range registry.GetAllUploads() {
		for _, entry := range u.GetEntries() {
			if onlyParts && entry.Done {
				continue
			}
			if u.Config.Dir != "" {
				removeUploadFile(u.File(entry))
			}
		}
	}
}

// appendChunk adds a chunk to the file of an entry. MaxFileSize was checked
// against the announced size, so the file never gets more bytes than that.
// Only in Volume mode is this file from core: a presigner can set TempPath to a file of the app.
func appendChunk(u *upload.Upload, entry *uploadtypes.UploadEntry, chunkBase64 string) (written int, err error) {
	if u.Config.Mode != uploadtypes.UploadModeVolume {
		return 0, fmt.Errorf("a field in %s mode takes no chunks", u.Config.Mode)
	}
	chunk, err := base64.StdEncoding.DecodeString(chunkBase64)
	if err != nil {
		return 0, fmt.Errorf("failed to decode chunk: %w", err)
	}
	if len(chunk) == 0 {
		return 0, errors.New("the chunk is empty")
	}
	if entry.BytesRecv+int64(len(chunk)) > entry.ClientSize {
		return 0, fmt.Errorf("more bytes than the announced %d", entry.ClientSize)
	}
	file, err := os.OpenFile(entry.TempPath, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return 0, fmt.Errorf("failed to open upload file: %w", err)
	}
	written, err = file.Write(chunk)
	// A buffered write can fail here.
	if err := errors.Join(err, file.Close()); err != nil {
		return 0, fmt.Errorf("failed to write chunk: %w", err)
	}
	return written, nil
}

// handleUploadChunk processes upload_chunk action from WebSocket client.
// Client sends base64-encoded chunk data, server decodes and appends to temp file.
func (h *liveHandler) handleUploadChunk(rawData []byte, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) error {
	// Parse upload_chunk message from raw WebSocket data
	chunkMsg, err := upload.ParseUploadChunkMessage(rawData)
	if err != nil {
		return fmt.Errorf("invalid upload_chunk message: %w", err)
	}

	// Type assert to get concrete Registry type
	registry, ok := uploadRegistry.(*upload.Registry)
	if !ok {
		return fmt.Errorf("invalid upload registry type")
	}

	targetUpload, entry := findUploadEntry(registry, chunkMsg.EntryID)
	if entry == nil {
		return fmt.Errorf("entry %q not found in any upload", chunkMsg.EntryID)
	}

	if entry.Error != "" {
		return nil // The client sent this chunk before it saw the error.
	}
	if !entry.Valid || entry.Done {
		return fmt.Errorf("entry %q takes no chunks (done: %t)", chunkMsg.EntryID, entry.Done)
	}

	written, err := appendChunk(targetUpload, entry, chunkMsg.ChunkBase64)
	if err != nil {
		failUpload(targetUpload, entry)
		sendErr := h.sendPage(connection, "m5", state.state, state.getMessages())
		return errors.Join(fmt.Errorf("upload %q ended by a chunk: %w", entry.ID, err), sendErr)
	}

	// Update entry progress
	err = targetUpload.UpdateEntry(chunkMsg.EntryID, func(e *uploadtypes.UploadEntry) {
		e.BytesRecv += int64(written)
		if e.ClientSize > 0 {
			e.Progress = int((e.BytesRecv * 100) / e.ClientSize)
		}
	})
	if err != nil {
		return fmt.Errorf("failed to update entry: %w", err)
	}

	// Broadcast progress update to this connection only
	progressMsg := &upload.UploadProgressMessage{
		Type:       "upload_progress",
		UploadName: targetUpload.Name,
		EntryID:    entry.ID,
		ClientName: entry.ClientName,
		Progress:   entry.Progress,
		BytesRecv:  entry.BytesRecv,
		BytesTotal: entry.ClientSize,
	}

	progressBytes, err := upload.SerializeUploadProgressMessage(progressMsg)
	if err != nil {
		slog.Warn("Failed to serialize progress message",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
		return nil // Don't fail chunk processing due to progress message error
	}

	if err := writeUpdateWebSocket(connection, progressBytes); err != nil {
		slog.Warn("Failed to send progress update",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
		// Don't fail - progress updates are best-effort
	}

	return nil
}

// handleUploadComplete processes upload_complete action from WebSocket client.
// Client indicates all chunks sent, server marks entries as done and calls ConsumeUpload.
func (h *liveHandler) handleUploadComplete(ctx context.Context, rawData []byte, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) error {
	// Parse upload_complete message from raw WebSocket data
	completeMsg, err := upload.ParseUploadCompleteMessage(rawData)
	if err != nil {
		return fmt.Errorf("invalid upload_complete message: %w", err)
	}

	uploadInstance, err := findUpload(uploadRegistry, completeMsg.UploadName)
	if err != nil {
		return err
	}

	tr := newTrace(h.config.Template, "websocket", "Upload")
	if tr != nil {
		if msg, err := parseActionFromWebSocket(rawData); err == nil {
			tr.asks(msg, rawData, len(rawData))
			tr.kind("m5")
		}
	}

	// Mark all entries as done. A file that came in chunks must have the size
	// that the client announced.
	inChunks := uploadInstance.Config.Mode == uploadtypes.UploadModeVolume
	arrived := false
	failed := map[string]string{} // the errors of this upload, by field
	for _, entryID := range completeMsg.EntryIDs {
		entry := uploadInstance.GetEntry(entryID)
		if entry == nil { // the user removed or replaced the file
			failed[completeMsg.UploadName] = "the file did not arrive complete, upload it again"
			continue
		}
		if entry.Error != "" {
			failed[completeMsg.UploadName] = entry.Error
			continue
		}
		if inChunks && !entry.Done && entry.TempPath != "" && entry.BytesRecv != entry.ClientSize {
			slog.Warn("Upload is not complete",
				slog.String("component", "upload_handler"),
				slog.String("entry_id", entryID),
				slog.Int64("bytes_received", entry.BytesRecv),
				slog.Int64("bytes_announced", entry.ClientSize))
			failUpload(uploadInstance, entry)
			failed[completeMsg.UploadName] = entry.Error
			continue
		}
		err := uploadInstance.UpdateEntry(entryID, func(e *uploadtypes.UploadEntry) {
			e.Done = true
			e.Progress = 100
		})
		if err != nil {
			slog.Warn("Failed to mark entry as done",
				slog.String("component", "upload_handler"),
				slog.String("entry_id", entryID),
				slog.Any("error", err))
			continue
		}
		arrived = true
	}

	// A controller can handle the action "upload_<field>_complete".
	p := h.livePage(state, uploadRegistry, connection, nil)
	p.turn(&turn{
		cause:    causeUpload,
		ctx:      ctx,
		msg:      message{Action: fmt.Sprintf("upload_%s_complete", completeMsg.UploadName), Data: map[string]interface{}{}, N: completeMsg.N},
		noMethod: !arrived || len(uploadInstance.GetCompletedEntries()) == 0,
		errs:     failed,
		tr:       tr,
	})
	return nil // an update that cannot go out is no fault of the upload
}

// handleCancelUpload processes cancel_upload action from WebSocket client.
// Client cancels an upload, server cleans up temp file and removes entry.
func (h *liveHandler) handleCancelUpload(rawData []byte, uploadRegistry uploadRegistry, connection *session.Connection) error {
	// Parse cancel_upload message from raw WebSocket data
	cancelMsg, err := upload.ParseCancelUploadMessage(rawData)
	if err != nil {
		return fmt.Errorf("invalid cancel_upload message: %w", err)
	}

	// Type assert to get concrete Registry type
	registry, ok := uploadRegistry.(*upload.Registry)
	if !ok {
		return fmt.Errorf("invalid upload registry type")
	}

	targetUpload, entry := findUploadEntry(registry, cancelMsg.EntryID)
	response := &upload.CancelUploadResponse{
		Type:    "upload_cancelled",
		EntryID: cancelMsg.EntryID,
		Success: true,
	}

	if targetUpload == nil {
		// Entry not found - might have already been removed
		slog.Warn("Entry not found for cancellation",
			slog.String("component", "upload_handler"),
			slog.String("entry_id", cancelMsg.EntryID))
	} else {
		removeUploadFile(targetUpload.File(entry))

		// Remove entry from registry
		targetUpload.RemoveEntry(cancelMsg.EntryID)
	}

	// Serialize and send response
	respBytes, err := upload.SerializeCancelUploadResponse(response)
	if err != nil {
		return fmt.Errorf("failed to serialize response: %w", err)
	}

	if err := writeUpdateWebSocket(connection, respBytes); err != nil {
		return fmt.Errorf("failed to send cancel_upload response: %w", err)
	}

	return nil
}
