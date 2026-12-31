package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"
)

// defaultEphemeralSweepTTL is longer than the time that a user reads a page before the next
// click, see WithEphemeralSweepTTL.
const defaultEphemeralSweepTTL = 30 * time.Minute

// defaultSweepInterval is how often the sweep loop runs. In ephemeral mode the
// interval is reduced to the configured TTL (floored) so a short TTL is actually
// honored rather than rounded up to the next sweep.
const defaultSweepInterval = 10 * time.Minute

// minSweepInterval bounds how fast the ephemeral sweep goroutine can spin when a
// very short TTL is configured.
const minSweepInterval = time.Minute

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
	res := p.run(t)
	p.workInRequest(t, &res)
	if p.ownTab != "" && res.redirected == 0 { // the page can have a new WebSocket now
		h.leaveForm(token, &leftForm{
			owner: browserKey{p.groupID, p.userID}, login: loginOf(p.request), page: p.pageName, connSt: p.connState, uploads: p.uploads, request: p.browser,
		}, fieldsOf(before))
	}
	limitTime(p.w, p.request, true)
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

// maxCatchUps limits how often Mount runs again for one answer. Else many clicks in one tab could
// hold a slow one for a long time.
const maxCatchUps = 3

// answerUpdate answers the client with the changes, or with the full page if core does not know
// what the browser shows.
func (h *liveHandler) answerUpdate(p *livePage, t *turn, res *outcome) {
	defer t.tr.finishLater()
	for try := 1; ; try++ {
		since := p.since
		if try > maxCatchUps {
			since = math.MaxUint64
		}
		var took bool
		if p.page, res.order, took = tabsOfProcess.take(p.tab, p.shows, since); took {
			break
		}
		limitTime(p.w, p.request, false)
		isGone := p.catchUp(t)
		limitTime(p.w, p.request, true)
		if isGone {
			sendAddress(p.w, hexEscapeNonASCII(p.ownAddress()), true)
			return
		}
	}
	if p.page == nil {
		p.page = h.config.Template.NewPage()
	}
	if p.kept != nil {
		p.kept.order = res.order
	}
	p.page.uploads = p.uploads
	msg, _, err := p.message(t, res)
	shows := res.order
	if err != nil {
		shows = p.shows // the browser gets no update, so it still shows the old page
	}
	tabsOfProcess.put(p.tab, p.page, shows) // before the write, because the next click can come at once
	writeUpdate(p.w, msg, err, t.tr)
}

// catchUp runs Mount again, because a different answer of the tab went out after this request
// loaded its data. Without it, a slow action shows an old value over the one of a fast action.
// It returns true if the user must not see the page any more.
func (p *livePage) catchUp(t *turn) bool {
	p.since = tabsOfProcess.now()
	ts := p.h.beginTabSync(p)
	if _, err := p.h.takeFromStore(p.connState, func(i int, _ persistFieldInfo, stored uint64) bool {
		return stored != 0 && (p.known.prints == nil || p.known.prints[i] != stored)
	}); err != nil {
		p.over = p.over || err == errSessionOver
	}
	if err := p.refresh(t); isGone(err) {
		return true
	}
	ts.persist(t.ctx)
	return false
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
		w.Header().Add("Vary", "Sec-Fetch-User, Sec-Fetch-Dest, Referer, "+pageHeader)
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
// error of the page.
func writeUpdate(w http.ResponseWriter, msg []byte, err error, tr *updateTrace) {
	if err != nil {
		renderFailed(w, err)
		return
	}
	startJSON(w)
	if err := tr.send(msg, func(msg []byte) (string, error) { _, err := w.Write(append(msg, '\n')); return "t1", err }); err != nil {
		slog.Warn("Failed to write update",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
	}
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

// httpPageSweepLoop removes what the tabs without a WebSocket left. With persist fields, a tab
// goes when the SessionStore does not have its session any more. Else it goes when it is idle for
// longer than ephemeralSweepTTL.
func (h *liveHandler) httpPageSweepLoop() {
	ticker := time.NewTicker(sweepInterval(h.persistable == nil, h.ephemeralSweepTTL))
	defer ticker.Stop()

	for {
		select {
		case <-h.shutdownChan:
			tabsOfProcess.dropOld(h, func(*httpTab) bool { return true })
			return
		case <-ticker.C:
			h.sweepStaleHTTPPages()
			h.refreshTabs()
		}
	}
}

func (h *liveHandler) sweepStaleHTTPPages() {
	if h.persistable == nil {
		cutoff := time.Now().Add(-h.ephemeralSweepTTL)
		tabsOfProcess.dropOld(h, func(tab *httpTab) bool { return tab.used.Before(cutoff) })
		return
	}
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
	for _, groupID := range tabsOfProcess.groupsOf(h) {
		if !isActive(groupID) {
			tabsOfProcess.dropSession(h, groupID)
		}
	}
	h.openedPages.Range(func(key, page any) bool {
		if groupID := key.(string); page.(openedPage).at.Before(started.Add(-time.Minute)) && !isActive(groupID) {
			h.openedPages.CompareAndDelete(groupID, page)
		}
		return true
	})
	h.shared.clean(isActive)
}
