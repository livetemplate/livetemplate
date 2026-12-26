package livetemplate

import (
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

// postedAction is an action that comes over HTTP while its page has a WebSocket, as a form
// with a file does. The body can take minutes, and other actions run in this time. After
// it, the action runs in the loop of the WebSocket, on the data that the page has then. The
// update goes over the WebSocket, and the request gets an empty answer.
type postedAction struct {
	turn    *turn
	request *http.Request
	opened  *http.Request // for Context.ConnectRequest
	w       http.ResponseWriter
	uploads uploadRegistry
	folder  *uploadFolder

	taken   atomic.Bool   // by the loop to run it, or by the request to leave
	ended   chan struct{} // the loop is ready with it
	notRun  bool          // the loop took it too late
	outcome outcome
	fault   error // of core, or http.ErrAbortHandler
}

// connectionOf finds the WebSocket of the page that sent a request, or nil. The token is no
// secret, so the page must also be of the same user. The older one of two connections can
// be dead already, and nobody saw it yet.
func (h *liveHandler) connectionOf(token pageToken, userID, groupID string) (newest *session.Connection) {
	if token.id == "" || h.isShutdown.Load() {
		return nil
	}
	for _, c := range h.registry.GetByGroup(groupID) {
		if c.PageID == token.id && c.PageName == token.name && c.UserID == userID && !c.IsClosed() &&
			(newest == nil || c.Serial > newest.Serial) {
			newest = c
		}
	}
	return newest
}

// run gives the action to the loop of conn and waits for its end. It returns false if the
// loop did not run it, and will not. While the action waits, the connection can close and
// the browser can go away. From the moment that the loop takes the action, only its end
// counts, because it writes to the request.
func (p *postedAction) run(conn *session.Connection) bool {
	ctx := p.request.Context()
	if conn.EnqueueDispatchWait(ctx, &session.DispatchRequest{Posted: p}) {
		select {
		case <-p.ended:
		case <-conn.Done():
		case <-ctx.Done():
		}
	}
	if p.taken.CompareAndSwap(false, true) {
		return false
	}
	<-p.ended
	return !p.notRun
}

// answer ends the request. The WebSocket already has the update.
func (p *postedAction) answer() {
	switch {
	case p.fault == http.ErrAbortHandler:
		panic(p.fault)
	case p.fault != nil:
		http.Error(p.w, p.fault.Error(), http.StatusInternalServerError)
	case !p.outcome.redirected:
		p.w.WriteHeader(http.StatusNoContent)
	}
}

// posted runs an action that came over HTTP. It returns false when the connection must end.
func (s *socket) posted(p *postedAction) (goOn bool) {
	if !p.taken.CompareAndSwap(false, true) {
		return true
	}
	defer close(p.ended) // also after a panic, because the request waits
	if s.connection.ClosedByApp.Load() || s.h.isShutdown.Load() {
		p.notRun = true
		return true
	}
	defer func() {
		if p.fault != nil {
			s.page.forget()
		}
	}()
	defer func() {
		if r := recover(); r != nil { // http.ErrAbortHandler, which is for net/http
			p.fault, goOn = http.ErrAbortHandler, true
		}
	}()

	page := s.live
	page.request, page.opened, page.w, page.uploads = p.request, p.opened, p.w, p.uploads
	s.page.uploads = showPosted(s.page.uploads, s.uploadRegistry, p.uploads)
	goOn = true
	p.fault = calledInRequest("message", func() error {
		p.outcome = page.run(p.turn)
		s.keepFiles(p)
		if !p.outcome.redirected { // else the redirect is the answer
			goOn = page.show(p.turn, &p.outcome)
			return nil
		}
		// The old page stays open if the address is a download. The flash is in the cookie.
		s.connSt.clearAllFlash()
		page.start(p.turn, &p.outcome)
		return nil
	})
	return goOn
}

// keepFiles keeps the files that core made for the action until the connection closes,
// because the page can still need them. A refused action got none.
func (s *socket) keepFiles(p *postedAction) {
	if refused := (*actionRefusedError)(nil); errors.As(p.outcome.err, &refused) {
		removeKeptUploads(p.uploads, false)
	} else if p.outcome.err != errNoAction && hasOwnFiles(p.uploads) {
		p.folder.kept = true
		s.folders = append(s.folders, p.folder)
	}
}

// uploadFolder has the files of one request whose field has no UploadConfig.Dir.
type uploadFolder struct {
	files uploadTempFileManager
	name  string
	kept  bool // a connection removes it
}

func (f *uploadFolder) endOfRequest() {
	if f.name != "" && !f.kept {
		removeUploadFolder(f.files, f.name)
	}
}

func hasOwnFiles(uploads uploadRegistry) bool {
	registry, ok := uploads.(*upload.Registry)
	if !ok {
		return false
	}
	for _, u := range registry.GetAllUploads() {
		if u.Config.Mode == uploadtypes.UploadModeVolume && u.Config.Dir == "" && len(u.GetEntries()) > 0 {
			return true
		}
	}
	return false
}

// shownUploads is what the template sees after an action that came over HTTP: the files of
// this request, until the browser chooses new ones over the WebSocket. The methods of the
// app see only the files of their own message.
type shownUploads struct {
	uploadRegistry // of the WebSocket
	posted         map[string]*upload.Upload
	at             time.Time
}

func showPosted(shown, own, request uploadRegistry) uploadRegistry {
	registry, ok := request.(*upload.Registry)
	if !ok {
		return shown
	}
	posted := map[string]*upload.Upload{}
	for name, u := range registry.GetAllUploads() {
		if len(u.GetEntries()) > 0 {
			posted[name] = u
		}
	}
	if len(posted) == 0 {
		return own
	}
	return &shownUploads{uploadRegistry: own, posted: posted, at: time.Now()}
}

func (s *shownUploads) GetUpload(name string) any {
	own := s.uploadRegistry.GetUpload(name)
	posted := s.posted[name]
	if posted == nil {
		return own
	}
	if u, ok := own.(*upload.Upload); ok && u.ChangedAfter(s.at) {
		return own
	}
	return posted
}

// takeChanges takes the fields that a different request or tab stored after connSt read
// them. Those that Mount changed stay.
func (h *liveHandler) takeChanges(connSt *connState) {
	_, err := h.takeFromStore(connSt, func(i int, _ persistFieldInfo, stored uint64) bool {
		return stored != 0 && (connSt.known.prints == nil || connSt.known.prints[i] != stored)
	})
	if err != nil {
		slog.Warn("The action runs with the stored fields from before its files arrived",
			slog.String("component", "live_handler"),
			slog.String("group_id", connSt.groupID),
			slog.Any("error", err))
	}
}

// reportProgress tells the page how much of a request arrived. A page that gave its id gets
// only its own progress. For an older client, each tab of the session gets it.
func (h *liveHandler) reportProgress(token pageToken, userID, groupID string, bytesRead, total int64) {
	var conns []*session.Connection
	if token.id == "" {
		conns = h.registry.GetByGroup(groupID)
	} else if own := h.connectionOf(token, userID, groupID); own != nil {
		conns = append(conns, own)
	}
	if len(conns) == 0 {
		return
	}
	data, err := upload.SerializeUploadProgressMessage(&upload.UploadProgressMessage{
		Type: "upload_progress", UploadName: "multipart",
		Progress: int(bytesRead * 100 / total), BytesRecv: bytesRead, BytesTotal: total,
	})
	if err != nil {
		slog.Warn("Cannot write the progress of an upload", slog.String("component", "upload_handler"), slog.Any("error", err))
		return
	}
	for _, conn := range conns {
		conn.SendIfRoom(WSTextMessage, data)
	}
}
