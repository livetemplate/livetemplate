package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// defaultEphemeralSweepTTL is how long the server keeps the page of an idle HTTP
// session in ephemeral mode, unless overridden via WithEphemeralSweepTTL. 30 minutes balances memory reclamation for abandoned
// sessions vs keeping diff baselines alive for active users between interactions
// (e.g., reading a page before submitting a form).
const defaultEphemeralSweepTTL = 30 * time.Minute

// defaultSweepInterval is how often the sweep loop runs. In ephemeral mode the
// interval is reduced to the configured TTL (floored) so a short TTL is actually
// honored rather than rounded up to the next sweep.
const defaultSweepInterval = 10 * time.Minute

// minSweepInterval bounds how fast the ephemeral sweep goroutine can spin when a
// very short TTL is configured.
const minSweepInterval = time.Minute

// httpPage is the page of a session group that sends its actions over HTTP. The
// tabs of one browser share it, so mu lets one request at a time use it.
type httpPage struct {
	mu           sync.Mutex
	page         *Page
	order        uint64       // of the last answer
	stale        atomic.Bool  // the browser has a newer page than this one
	lastAccessed atomic.Int64 // unix timestamp, for time-based eviction in ephemeral mode
}

// startJSON begins an answer with JSON. No cache can keep it, because it has the
// address of the page, and Back would show it in place of the page. An app sets
// Cache-Control for its page, so this replaces it.
func startJSON(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
}

// answerAction runs the action of an HTTP request, and answers with the changes. A
// browser without JavaScript gets a page.
func (h *liveHandler) answerAction(p *livePage, t *turn, token pageToken) {
	defer h.closeTabs(&t.end, p.groupID, p.conn)
	before := p.state
	if p.ownTab != "" { // the browser shows the page of a WebSocket, so it needs the full one
		h.dropHTTPPage(p.groupID)
		defer h.dropHTTPPage(p.groupID)
	}
	res := p.run(t)
	if p.ownTab != "" && res.redirected == 0 { // the page can have a new WebSocket now
		h.leaveForm(token, &leftForm{
			owner: browserKey{p.groupID, p.userID}, login: loginOf(p.request), page: p.pageName, connSt: p.connState, uploads: p.uploads, request: p.browser,
		}, fieldsOf(before))
	}
	if p.waited != nil {
		p.waited.waits(false)
	}
	var refused *actionRefusedError
	isRefused := errors.As(res.err, &refused)
	if isRefused {
		removeKeptUploads(p.uploads, false)
	}
	switch {
	case isRefused && errors.Is(res.err, ErrNotFound):
		h.notFound(p.w, p.request)
	case res.redirected != 0:
		// The redirect is the answer. A browser throws its body away, so it must not get an
		// update.
	case h.config.ProgressiveEnhancement && !wantsJSON(p.request):
		h.answerForm(p, isPanic(res.err) && !isRefused)
	default:
		h.answerUpdate(p, t, &res)
	}
}

// answerForm answers a form of a browser without JavaScript.
func (h *liveHandler) answerForm(p *livePage, panicked bool) {
	if p.hasErrors() {
		// Validation errors: re-render page with errors inline (no redirect)
		messages := p.getMessages()
		status := http.StatusOK
		if panicked {
			status = http.StatusInternalServerError
		}
		// A form can have a different address than the page whose fields it used.
		if !writePage(p.w, status, h.config.Template, p.state, messages, p.uploads, p.nameInPage(), nil) {
			return
		}
		// The browser now shows this page, and not the last update.
		h.dropHTTPPage(p.groupID)
		// Flash messages are preserved so they show in the re-rendered page,
		// and every message is kept for the page's WebSocket connect.
		if !isOver(&p.life) {
			h.parkPendingMessages(browserKey{p.groupID, p.userID}, messages)
		}
		return
	}

	// Success: redirect to prevent duplicate submissions on refresh (PRG pattern).
	// Emit a relative self-reference rather than r.URL.Path — under
	// http.StripPrefix the latter is the stripped path ("/" or ""), which would
	// redirect the non-JS client to the wrong location. The browser resolves the
	// relative reference against its own un-stripped URL. This assumes a
	// trailing-slash mount; see relativeSelfReference for the exact-match caveat.
	redirectURL := relativeSelfReference(p.request)
	if encoded := p.request.URL.Query().Encode(); encoded != "" {
		redirectURL += "?" + encoded
	}

	setFlashCookie(p.w, p.getFlashValues())
	writeRelativeRedirect(p.w, p.request, redirectURL, http.StatusSeeOther)
}

// answerUpdate answers the client with the changes.
func (h *liveHandler) answerUpdate(p *livePage, t *turn, res *outcome) {
	defer t.tr.finishLater()

	// The page of this session group. Its mutex puts the requests of one group
	// in order.
	cached, _ := h.httpPages.LoadOrStore(p.groupID, &httpPage{page: h.config.Template.NewPage()})
	entry := cached.(*httpPage)
	entry.lastAccessed.Store(time.Now().Unix())
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.stale.Swap(false) {
		entry.page = h.config.Template.NewPage()
	}
	entry.page.uploads = p.uploads
	p.page = entry.page
	// The time, so that the number also goes up after a restart of the server.
	entry.order = max(entry.order+1, uint64(time.Now().UnixMicro()))
	res.order = entry.order

	// The browser does not show what this page keeps, also after a panic. net/http takes a
	// small answer without an error also when the browser is gone, so ask the context.
	arrived := false
	defer func() {
		if !arrived || p.browser.Err() != nil {
			entry.stale.Store(true)
		}
	}()
	msg, _, err := p.message(t, res)
	arrived = writeUpdate(p.w, msg, err, t.tr)
}

// dropHTTPPage makes the next answer to a post of this group have the full page.
// It does not wait for the lock of the page, because a post can hold it while it
// writes to a slow browser.
func (h *liveHandler) dropHTTPPage(groupID string) {
	if entry, ok := h.httpPages.Load(groupID); ok {
		entry := entry.(*httpPage)
		entry.stale.Store(true)
		if entry.mu.TryLock() { // nobody needs the old copy, so free its memory
			entry.page = h.config.Template.NewPage()
			entry.mu.Unlock()
		}
	}
}

// writePage answers a request with the full page, or with an error if the page has
// one. A browser that is gone is no error of the page. loading is the request if the work of
// Mount did not start yet, or nil.
func writePage(w http.ResponseWriter, status int, tmpl *Template, state any, messages map[string]string, uploads uploadRegistry, pageName string, loading *http.Request) bool {
	if loading != nil {
		pageName += waitMark
	}
	var buf bytes.Buffer
	if err := tmpl.execute(&buf, state, messages, uploads, pageName, loading != nil); err != nil {
		renderFailed(w, err)
		return false
	}
	page := buf.Bytes()
	if loading != nil {
		w.Header().Add("Vary", "Sec-Fetch-Dest, Referer, "+pageHeader)
		if !isFetchedPage(loading) {
			page = withReload(page, loading)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := w.Write(page); err != nil {
		slog.Warn("Failed to write the page",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
	}
	return true
}

// renderFailed answers a request whose page has an error. The error has names and
// values of the app, so only the server log gets it.
func renderFailed(w http.ResponseWriter, err error) {
	slog.Error("Template execution failed",
		slog.String("component", "live_handler"),
		slog.Any("error", err))
	http.Error(w, pageErrorText, http.StatusInternalServerError)
}

const pageErrorText = "An error occurred rendering the page. Please try again."

// writeUpdate answers an HTTP request of the client with the update msg, or with the
// error of the page. It returns false when the browser misses an update that the server
// already keeps.
func writeUpdate(w http.ResponseWriter, msg []byte, err error, tr *updateTrace) bool {
	if err != nil {
		renderFailed(w, err)
		return true
	}
	startJSON(w)
	if err := tr.send(msg, func(msg []byte) (string, error) { _, err := w.Write(append(msg, '\n')); return "t1", err }); err != nil {
		slog.Warn("Failed to write update",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return false
	}
	return true
}

// sweepInterval picks how often the sweep loop runs. In ephemeral mode it shrinks
// the interval toward the TTL (floored at minSweepInterval) so a short TTL is
// honored instead of rounded up to the default interval. Persistent mode keeps the
// default interval (its eviction is SessionStore-driven, not TTL-driven, so a
// tighter interval would only add SessionStore.List load).
func sweepInterval(ephemeral bool, ttl time.Duration) time.Duration {
	if !ephemeral || ttl >= defaultSweepInterval {
		return defaultSweepInterval
	}
	return max(ttl, minSweepInterval)
}

// httpPageSweepLoop periodically removes the pages of HTTP browsers, to prevent
// unbounded memory growth. In persistent mode, evicts entries whose session no
// longer exists in the SessionStore. In ephemeral mode (no SessionStore), evicts
// entries idle for longer than the configured ephemeralSweepTTL.
func (h *liveHandler) httpPageSweepLoop() {
	ticker := time.NewTicker(sweepInterval(h.persistable == nil, h.ephemeralSweepTTL))
	defer ticker.Stop()

	for {
		select {
		case <-h.shutdownChan:
			return
		case <-ticker.C:
			h.sweepStaleHTTPPages()
			h.refreshTabs()
		}
	}
}

func (h *liveHandler) sweepStaleHTTPPages() {
	sweptSessions := make(map[string]struct{})

	if h.persistable == nil {
		// No persist fields: no SessionStore to check. Evict entries idle longer than the TTL.
		cutoff := time.Now().Add(-h.ephemeralSweepTTL).Unix()
		h.httpPages.Range(func(key, value any) bool {
			groupID := key.(string)
			entry := value.(*httpPage)
			if entry.lastAccessed.Load() < cutoff {
				h.httpPages.Delete(groupID)
				sweptSessions[groupID] = struct{}{}
			}
			return true
		})
	} else {
		started := time.Now()
		store := coreStore{h.config.SessionStore}
		var stored []string
		err := called("SessionStore.List", func() (err error) {
			stored, err = store.store.List(context.Background())
			return err
		})
		if err != nil {
			logFailed(slog.LevelWarn, "Failed to list the sessions", err)
			return // each session can still be there
		}
		active := make(map[string]struct{}, len(stored))
		for _, name := range stored {
			active[name] = struct{}{}
		}
		isActive := func(groupID string) bool {
			name := store.session(groupID)
			_, ok := active[name]
			return ok || strings.HasPrefix(name, "lvt-name:") // a List can leave it out
		}
		h.httpPages.Range(func(key, _ any) bool {
			if groupID := key.(string); !isActive(groupID) {
				h.httpPages.Delete(groupID)
				sweptSessions[groupID] = struct{}{}
			}
			return true
		})
		h.openedPages.Range(func(key, page any) bool {
			if groupID := key.(string); page.(openedPage).at.Before(started.Add(-time.Minute)) && !isActive(groupID) {
				h.openedPages.CompareAndDelete(groupID, page)
			}
			return true
		})
		h.shared.clean(isActive)
	}

	if len(sweptSessions) > 0 {
		slog.Debug("Swept the pages of stale HTTP sessions",
			slog.Int("sessions", len(sweptSessions)))
	}
}
