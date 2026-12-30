package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

const (
	// uploadPhaseHeader names the upload handshake phase ("start" or "complete")
	// on an HTTP request (the WS-disabled fallback), so normal JSON action POSTs
	// are never probed.
	uploadPhaseHeader = "X-Lvt-Upload"
	// maxUploadHandshakeBytes bounds the handshake body read — it carries only
	// small file metadata, never file bytes.
	maxUploadHandshakeBytes = 1 << 20

	cannotTakeUpload = "the server cannot take this upload now"
)

// startUpload answers an upload_start over HTTP, as handleUploadStart does over a WebSocket.
func (q *pageRequest) startUpload(uploadRegistry uploadRegistry) {
	h, w, r, connectReq := q.h, q.w, q.r, q.connectReq
	userID, groupID, queryData, ctx := q.userID, q.groupID, q.query, q.r.Context()
	refusal, redirected := h.guardUpload(w, r, connectReq, userID, groupID, "upload_start", queryData)
	if redirected {
		return
	}
	body, readErr := io.ReadAll(io.LimitReader(r.Body, maxUploadHandshakeBytes))
	if readErr != nil {
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}
	var response *upload.UploadStartResponse
	if refusal == nil {
		response, refusal = h.buildUploadStartResponse(body, "", uploadRegistry, true)
	}
	if refusal != nil {
		if response = upload.RefuseUploadStart(body, refusal.Error()); response == nil {
			status := http.StatusBadRequest
			if guard := (*actionRefusedError)(nil); errors.As(refusal, &guard) {
				status = http.StatusForbidden
			}
			http.Error(w, http.StatusText(status), status)
			return
		}
	} else if err := h.keepDirect(ctx, groupID, h.directPage(r), response); err != nil {
		if !isPanic(err) {
			slog.Error(directStoreFailed,
				slog.String("component", "upload_handler"),
				slog.String("upload_name", response.UploadName),
				slog.Any("error", err))
		}
		for i := range response.Entries {
			if e := &response.Entries[i]; e.External != nil {
				e.Valid, e.External, e.Error = false, nil, cannotTakeUpload
			}
		}
	}
	startJSON(w)
	if err := jsonutil.API.NewEncoder(w).Encode(response); err != nil {
		slog.Warn("Failed to write upload_start HTTP response",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
	}
}

// endUpload reads the end of a Direct upload over HTTP. It returns the message, and the
// action to run with the errors of its files. ok is false if it wrote the answer.
func (q *pageRequest) endUpload(uploadRegistry uploadRegistry) (body []byte, httpUploadCompleteAction string, httpUploadCompleteErrs []FieldError, ok bool) {
	h, w, r, groupID, ctx := q.h, q.w, q.r, q.groupID, q.r.Context()
	var readErr error
	body, readErr = io.ReadAll(io.LimitReader(r.Body, maxUploadHandshakeBytes))
	if readErr != nil {
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}
	name, fieldErrs, buildErr := h.reconstructHTTPUploadComplete(ctx, body, groupID, h.directPage(r), uploadRegistry)
	if buildErr != nil {
		http.Error(w, buildErr.Error(), http.StatusBadRequest)
		return
	}
	// Dispatch the completion action even if every entry failed validation:
	// GetCompletedUploads then returns nothing, and the field errors are
	// surfaced below — same contract as the streaming-upload path, where the
	// follow-on action always runs and reads whatever uploads did succeed.
	httpUploadCompleteAction = fmt.Sprintf("upload_%s_complete", name)
	httpUploadCompleteErrs = fieldErrs
	return body, httpUploadCompleteAction, httpUploadCompleteErrs, true
}

// fileErrors gives the errors of the files of a request, by field. The action runs also with
// a refused file, and reads the files that are correct. refused is the error of a form, and
// ended are the errors at the end of a direct upload.
func fileErrors(refused error, ended []FieldError) map[string]string {
	errs := map[string]string{}
	if e, ok := refused.(*upload.ValidationError); ok {
		errs[e.Field] = e.Message
	} else if refused != nil {
		errs = actionErrors(refused)
	}
	for _, e := range ended {
		errs[e.Field] = e.Message
	}
	return errs
}

// newUploadRegistry returns a registry for one connection or HTTP request,
// with each declared upload set up after the app's UploadResolver.
func (h *liveHandler) newUploadRegistry() uploadRegistry {
	registry := newUploadRegistry()
	for name := range h.config.UploadConfigs {
		config, _ := h.uploadConfig(name)
		if err := registry.CreateUpload(name, config); err != nil {
			slog.Warn("Failed to create upload",
				slog.String("component", "live_handler"),
				slog.String("upload_name", name),
				slog.Any("error", err))
		}
	}
	return registry
}

// requestUploadConfig returns the configuration the request's upload
// registry resolved when it was created, so every part of one request is
// checked against the same limits even if the resolver's answer changes.
func (h *liveHandler) requestUploadConfig(reg uploadRegistry, name string) (uploadtypes.UploadConfig, bool) {
	if u, ok := reg.GetUpload(name).(*upload.Upload); ok {
		return u.Config, true
	}
	return h.uploadConfig(name)
}

// uploadConfig returns the configuration for a declared upload, after the
// app's UploadResolver, if any. The declared Mode, External and Dir always
// win, because startup decisions depend on them.
func (h *liveHandler) uploadConfig(name string) (uploadtypes.UploadConfig, bool) {
	declared, ok := h.config.UploadConfigs[name]
	if !ok || h.config.uploadResolver == nil {
		return declared, ok
	}
	var c uploadtypes.UploadConfig
	err := called("UploadResolver", func() error { c = h.config.uploadResolver(name, declared); return nil })
	if isPanic(err) {
		return declared, true
	}
	if err == nil && (c.MaxFileSize < 0 || c.MaxEntries < 0 || c.ChunkSize < 0) {
		// A negative MaxFileSize would mean no limit: fail closed instead.
		err = fmt.Errorf("negative limit (MaxFileSize %d, MaxEntries %d, ChunkSize %d)", c.MaxFileSize, c.MaxEntries, c.ChunkSize)
	}
	if err != nil {
		slog.Warn("UploadResolver failed; using the declared config",
			slog.String("component", "live_handler"),
			slog.String("upload_name", name),
			slog.Any("error", err))
		return declared, true
	}
	c.Mode, c.External, c.Dir = declared.Mode, declared.External, declared.Dir
	return c, true
}

// guardUpload runs the action guard for an upload over HTTP. If the guard sends the
// browser to a different page, this is the answer to the request.
func (h *liveHandler) guardUpload(w http.ResponseWriter, r *http.Request, connectReq *openRequest, userID, groupID, action string, data map[string]interface{}) (refusal error, redirected bool) {
	if h.actionGuard == nil {
		return nil, false
	}
	ctx := NewContext(r.Context(), action, data).withConnectRequest(connectReq)
	ctx.shared.canEnd(h, endsNowhere)
	ctx = h.withHTTP(ctx.WithUserID(userID).WithGroupID(groupID), w, r)
	return h.guardAction(ctx), ctx.didRedirect()
}

// streamProxiedPart streams one Proxied file part straight to Controller.OnUpload
// with zero local-disk staging, then records the result as a completed upload
// entry (ExternalRef set by the handler via SetResult) so the follow-on action
// reads it via ctx.GetCompletedUploads. Accept is validated from the header
// before any bytes are read; MaxFileSize is enforced mid-stream by LimitGuard.
func (h *liveHandler) streamProxiedPart(part *multipart.Part, uploadRegistry uploadRegistry, ctx *Context) error {
	field := part.FormName()
	cfg, _ := h.requestUploadConfig(uploadRegistry, field)

	if err := upload.ValidateFileHeader(part, cfg); err != nil {
		return err
	}

	streamer, ok := h.config.Controller.(UploadStreamer)
	if !ok {
		return &upload.ValidationError{Field: field, Message: "controller does not implement OnUpload for streaming uploads"}
	}

	entryID, err := upload.GenerateEntryID()
	if err != nil {
		return fmt.Errorf("failed to generate entry ID: %w", err)
	}

	entry := &uploadtypes.UploadEntry{
		ID:         entryID,
		ClientName: part.FileName(),
		ClientType: part.Header.Get("Content-Type"),
		ClientSize: -1,
	}

	guard := upload.NewLimitGuard(part, cfg.MaxFileSize)
	up := &UploadPart{
		Reader:     guard,
		Field:      field,
		Filename:   entry.ClientName,
		ClientType: entry.ClientType,
		ClientSize: -1,
		entry:      entry,
	}

	err = ctx.called("OnUpload", func() error { return streamer.OnUpload(up, ctx) })
	if err == nil {
		dropWorkOfOnUpload(ctx)
	} else {
		// Preserve an app-targeted error (it may name a different field); surface
		// everything else — including ErrUploadTooLarge and opaque backend errors
		// — on this upload's field rather than as a general banner.
		switch err.(type) {
		case FieldError, MultiError, *upload.ValidationError:
			return err
		}
		if errors.Is(err, uploadtypes.ErrUploadTooLarge) {
			return &upload.ValidationError{Field: field, Message: fmt.Sprintf("file exceeds maximum size of %d bytes", cfg.MaxFileSize)}
		}
		return &upload.ValidationError{Field: field, Message: err.Error()}
	}

	entry.ClientSize = guard.Count()
	entry.Valid = true
	entry.Done = true
	entry.Progress = 100

	// The bytes have already been streamed to OnUpload, so a registry-lookup
	// miss here is a real failure (an orphaned upload), surfaced as a field error.
	return recordUploadEntry(uploadRegistry, field, entry)
}

// dropWorkOfOnUpload writes to the log that core does not do what OnUpload asked for.
// OnUpload has no state, and the action comes after it.
func dropWorkOfOnUpload(ctx *Context) {
	drop := func(name string, n int) {
		if n > 0 {
			slog.Warn(name+" calls inside OnUpload are ignored",
				slog.String("component", "upload_handler"), slog.Int("dropped", n))
		}
	}
	drop("Publish", len(ctx.pendingTopicPublishes()))
	drop("Async()", len(ctx.pendingAsyncOps()))
	drop("Stream()", len(ctx.pendingStreamOps()))
}

// findUpload returns the upload of a field, or a field error.
func findUpload(uploadRegistry uploadRegistry, field string) (*upload.Upload, error) {
	reg, ok := uploadRegistry.(*upload.Registry)
	if !ok {
		return nil, &upload.ValidationError{Field: field, Message: "invalid upload registry type"}
	}
	upl, ok := reg.GetUpload(field).(*upload.Upload)
	if !ok {
		return nil, &upload.ValidationError{Field: field, Message: fmt.Sprintf("upload %q not configured", field)}
	}
	return upl, nil
}

// recordUploadEntry adds a completed entry to its upload in the registry,
// mapping any lookup/validation failure to a field error.
func recordUploadEntry(uploadRegistry uploadRegistry, field string, entry *uploadtypes.UploadEntry) error {
	upl, err := findUpload(uploadRegistry, field)
	if err != nil {
		return err
	}
	if addErr := upl.AddEntry(entry); addErr != nil {
		return &upload.ValidationError{Field: field, Message: addErr.Error()}
	}
	return nil
}

// reconstructHTTPUploadComplete handles the end of a Direct upload without a
// WebSocket (issue #448). Each HTTP request has a fresh registry, so the entry of
// upload_start is gone. The browser sends the address that it uploaded to, and the
// SessionStore has the file for which the server gave this address. An address that
// this session did not get on this page for this field is an error, and no action sees
// it: an app can open the address on the server. It returns the name of the field and
// the errors to show before the completion action runs.
func (h *liveHandler) reconstructHTTPUploadComplete(ctx context.Context, body []byte, groupID, page string, uploadRegistry uploadRegistry) (string, []FieldError, error) {
	msg, err := upload.ParseUploadCompleteHTTPMessage(body)
	if err != nil {
		return "", nil, err
	}
	var fieldErrs []FieldError
	failed := func(err error) {
		fieldErrs = append(fieldErrs, FieldError{Field: msg.UploadName, Message: err.Error()})
	}
	u, err := findUpload(uploadRegistry, msg.UploadName)
	if err == nil {
		err = validateDirectCount(len(msg.Entries), u.Config)
	}
	if err != nil {
		failed(err)
		return msg.UploadName, fieldErrs, nil
	}
	var unknown []upload.CompletedEntryMeta
	store := coreStore{h.config.SessionStore}
	ended, storeErr := store.mark(ctx, store.session(groupID))
	for _, meta := range msg.Entries {
		file, err := h.directUpload(ctx, directFileKey(groupID, page, msg.UploadName, meta.Ref, meta.ClientName))
		if err != nil {
			storeErr = err
		}
		if file.ID == "" || storeErr != nil || !versionTime(file.version).After(versionTime(ended)) { // an address from before a sign-out
			unknown = append(unknown, meta)
			continue
		}
		if u.GetEntry(file.ID) != nil { // the same file two times
			if file.ID, err = upload.GenerateEntryID(); err != nil {
				return msg.UploadName, fieldErrs, err
			}
		}
		if err := recordUploadEntry(uploadRegistry, msg.UploadName, &uploadtypes.UploadEntry{
			ID:          file.ID,
			ClientName:  meta.ClientName,
			ClientType:  file.Type,
			ClientSize:  meta.Size,
			ExternalRef: meta.Ref,
			Done:        true,
			Progress:    100,
		}); err != nil {
			failed(err)
		}
	}
	if len(unknown) > 0 {
		if !isPanic(storeErr) {
			slog.Warn("Refused the address of a direct upload: this session did not get it on this page for this field and file name, or it is too old. Several servers must share one SessionStore",
				slog.String("component", "upload_handler"),
				slog.String("upload_name", msg.UploadName),
				slog.Int("files", len(unknown)),
				slog.Any("store_error", storeErr))
		}
		id, err := upload.GenerateEntryID()
		if err != nil {
			return msg.UploadName, fieldErrs, err
		}
		u.AddRefused(&uploadtypes.UploadEntry{ID: id, ClientName: unknown[0].ClientName, Error: errUnknownUpload.Error()})
		failed(errUnknownUpload)
	}
	return msg.UploadName, fieldErrs, nil
}

// stageVolumePart writes a Volume file part that shares a streaming (Proxied)
// request to disk — retained under Dir, or in the folder of the request —
// instead of dropping it. Non-Volume parts (Direct/Preview carry no bytes here)
// are skipped. MaxFileSize/Accept are enforced as on the WS-chunk path.
func (h *liveHandler) stageVolumePart(part *multipart.Part, uploadRegistry uploadRegistry, uploadDir string) error {
	field := part.FormName()
	cfg, ok := h.requestUploadConfig(uploadRegistry, field)
	if !ok || cfg.Mode != uploadtypes.UploadModeVolume {
		return nil
	}
	if err := upload.ValidateFileHeader(part, cfg); err != nil {
		return err
	}

	entryID, err := upload.GenerateEntryID()
	if err != nil {
		return fmt.Errorf("failed to generate entry ID: %w", err)
	}

	dstPath, err := h.newUploadFile(cfg.Dir, uploadDir, field, entryID)
	if err != nil {
		return &upload.ValidationError{Field: field, Message: err.Error()}
	}

	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return &upload.ValidationError{Field: field, Message: noUploadFile(field, err).Error()}
	}
	guard := upload.NewLimitGuard(part, cfg.MaxFileSize)
	_, copyErr := io.Copy(dst, guard)
	closeErr := dst.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		removeUploadFile(dstPath)
		if errors.Is(err, uploadtypes.ErrUploadTooLarge) {
			return &upload.ValidationError{Field: field, Message: fmt.Sprintf("file exceeds maximum size of %d bytes", cfg.MaxFileSize)}
		}
		if isOfServer(err) {
			return &upload.ValidationError{Field: field, Message: noUploadFile(field, err).Error()}
		}
		return err // the request ended too early, or is too large
	}

	entry := &uploadtypes.UploadEntry{
		ID:         entryID,
		ClientName: part.FileName(),
		ClientType: part.Header.Get("Content-Type"),
		ClientSize: guard.Count(),
		TempPath:   dstPath,
		Valid:      true,
		Done:       true,
		Progress:   100,
	}
	if err := recordUploadEntry(uploadRegistry, field, entry); err != nil {
		// The bytes are already written; if the entry can't be recorded, remove
		// the file so a retained Dir upload doesn't leak (the WS-chunk handshake
		// does the same on AddEntry failure).
		removeUploadFile(dstPath)
		return err
	}
	return nil
}
