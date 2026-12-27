package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"html"
	"log/slog"
	"maps"
	"net/http"
	"regexp"

	"github.com/livetemplate/livetemplate/internal/session"
)

// workGroup is the work that one method asked for. After end, its results do not count.
type workGroup struct {
	left int // how many results are missing
	ends <-chan struct{}
	stop context.CancelFunc
}

func (g *workGroup) end() {
	if g.left > 0 {
		g.stop()
	}
	*g = workGroup{}
}

// took counts a result. It returns false if a different method asked for it.
func (g *workGroup) took(done *session.AsyncCompletion) bool {
	if g.left == 0 || done.Stopped != g.ends {
		return false
	}
	if g.left--; g.left == 0 {
		g.stop()
	}
	return true
}

// mountWork is the work that Mount asked for with Async. Mount runs again for a link, a Remount
// and a tab sync, and the last Mount decides: the work of the one before ends.
//
// With only this rule, a page would get no result if Remounts come faster than the work ends.
// So work that took the place of other work runs to its end, and shows its result. The newest
// Mount waits for it.
type mountWork struct {
	workGroup
	isSecond bool // it took the place of other work
	pending  bool // the page has no result yet
	next     []asyncContinuation
	answers  uint64 // of next
}

func (m *mountWork) end() {
	m.workGroup.end()
	*m = mountWork{}
}

// mounted takes the work of a Mount that worked. The page is new after a connection and a link.
func (m *mountWork) mounted(ops []asyncContinuation, answers uint64, isNew bool) {
	if isNew || len(ops) == 0 || !m.isSecond {
		isSecond, pending := m.left > 0 && !isNew, m.pending || isNew
		m.end()
		m.isSecond, m.pending = isSecond, pending && len(ops) > 0
	}
	m.next, m.answers = ops, answers
}

// startMountWork starts the work of the last Mount, if the page is free. It comes after the
// update, so that the browser shows its page first.
func (p *livePage) startMountWork() {
	if m := &p.mountWork; m.left == 0 && len(m.next) > 0 {
		m.workGroup = p.startWork(m.next, m.answers)
		m.next = nil
	}
}

func (p *livePage) startWork(ops []asyncContinuation, answers uint64) workGroup {
	ctx, stop := context.WithCancel(p.asyncContext())
	for _, work := range ops {
		spawnAsyncWork(ctx, p.conn, work, answers)
	}
	return workGroup{len(ops), ctx.Done(), stop}
}

// tookWork counts a result. It returns true if Mount asked for it.
func (p *livePage) tookWork(done *session.AsyncCompletion) (ofMount bool) {
	m := &p.mountWork
	switch {
	case m.took(done):
		if m.left == 0 {
			m.isSecond, m.pending = false, false
		}
		return true
	case !p.connectWork.took(done):
		p.page.working--
	}
	return false
}

// isLoading is .lvt.Pending.
func (p *livePage) isLoading() bool {
	return p.page.working > 0 || p.connectWork.left > 0 || p.mountWork.pending
}

// endWork is for a Mount with an error: no Mount permits this data any more. It reports
// whether the page showed "Loading" for it.
func (p *livePage) endWork() bool {
	waited := p.connectWork.left > 0 || p.mountWork.pending
	p.connectWork.end()
	p.mountWork.end()
	return waited
}

// waitForWork runs the work that Mount asked for, because the browser gets only one answer to
// this request, and no WebSocket brings a result later. It returns false if it did not wait to
// the end: nobody waits for the answer any more (asked), or the server stops.
func (q *pageRequest) waitForWork(asked context.Context) bool {
	if len(q.work) == 0 {
		return true
	}
	h, connSt := q.h, q.connSt
	store := coreStore{h.config.SessionStore}
	storeCtx := q.r.Context() // of an action, it does not end if the browser leaves
	before, _ := store.mark(storeCtx, store.session(q.groupID))
	shared := q.work[0].from
	shared.ended.Store(true)                              // before the work runs, as on a WebSocket
	ctx, stop := context.WithCancel(context.Background()) // as on a WebSocket, it has no values of the request
	defer stop()
	waitsLong(q.w, q.r, true)
	defer waitsLong(q.w, q.r, false)
	results := make(chan *session.AsyncCompletion, len(q.work))
	for _, work := range q.work {
		go runAsyncWork(ctx, work, func(done *session.AsyncCompletion) { results <- done })
	}
	ended := make([]*session.AsyncCompletion, 0, len(q.work))
	for range q.work {
		select {
		case done := <-results:
			ended = append(ended, done)
		case <-asked.Done():
			return false
		case <-h.shutdownChan:
			return false
		}
	}
	h.takeChanges(connSt) // of other clicks in the meantime
	for _, done := range ended {
		var next any
		err := calledInRequest("Async", func() (err error) {
			next, err = done.Apply(connSt.state, done.Result, done.Err)
			return err
		})
		shared.takeLate(err == nil)
		if err == nil {
			connSt.state = next
			continue
		}
		if !isPanic(err) {
			slog.Warn(causes[causeAsync].failed,
				slog.String("component", "live_handler"),
				slog.String("group_id", q.groupID),
				slog.Any("error", err))
		}
		q.failed = errors.Join(q.failed, err)
		errs := errorsOnPage(err)
		maps.Copy(errs, connSt.getMessages()) // the error of the action counts
		connSt.setErrors(errs)
	}
	h.saveFields(storeCtx, connSt, nil)
	after, err := store.mark(storeCtx, store.session(q.groupID))
	q.isOver = err == nil && after != before
	return true
}

// answerOver answers a request whose session ended while it waited, for example with a sign-out
// in a different tab. The data are of the last person.
func (q *pageRequest) answerOver() {
	if wantsJSON(q.r) {
		http.Error(q.w, "The session is over", http.StatusServiceUnavailable) // the client asks again
		return
	}
	writeRelativeRedirect(q.w, q.r, sameAddress(q.r), http.StatusSeeOther)
}

// sameAddress is relativeSelfReference with the query.
func sameAddress(r *http.Request) string {
	address := relativeSelfReference(r)
	if query := r.URL.Query().Encode(); query != "" {
		address += "?" + query
	}
	return address
}

// waitParam is in the address that a browser without JavaScript loads if the page has work of
// Mount. No code of the app sees it. Something between the browser and core can remove it, so
// the browser gets a cookie with this name too. The client removes the cookie.
const waitParam = "lvt-wait"

type (
	waitKey    struct{}
	fetchedKey struct{}
)

// wantsResult reports whether the browser asks for the page with the results of the work. It
// has no JavaScript then.
func wantsResult(r *http.Request) bool {
	_, err := r.Cookie(waitParam)
	return err == nil || r.Context().Value(waitKey{}) != nil
}

// isFetchedPage reports whether the client asks for the HTML of a page, and then connects to it.
func isFetchedPage(r *http.Request) bool { return r.Context().Value(fetchedKey{}) != nil }

// connectsLater reports whether a page load gets the result of the work of Mount later. A
// browser says that it shows the answer as a page. Its client then connects, or it asks for
// JSON. Each other program gets the page with the results: a robot, curl, or a browser with an
// address that is not secure, which sends no Sec-Fetch-Dest.
func connectsLater(r *http.Request) bool {
	switch {
	case wantsJSON(r):
		return false
	case isFetchedPage(r):
		return true
	}
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "document", "iframe", "frame", "embed", "object":
		return !wantsResult(r)
	}
	return false
}

// beforePage finds the place after the tag <head>, or where the browser starts a head itself.
var beforePage = regexp.MustCompile(`(?is)^(?:\s|\x{feff}|<!--.*?-->|<(?:!doctype|html|head)\b(?:[^>"']|"[^"]*"|'[^']*')*>)*`)

// withReload is for a browser without JavaScript: it loads the page again, and the server then
// waits for the work. No Content-Security-Policy stops the tag. A frame can forbid it, so the
// page has a link too. The tag comes before each <base>.
func withReload(w http.ResponseWriter, page []byte, r *http.Request) []byte {
	address := addressOf(r)
	http.SetCookie(w, &http.Cookie{Name: waitParam, Value: "1", Path: address.EscapedPath(), MaxAge: 30, SameSite: http.SameSiteLaxMode})
	query := waitParam + "=1"
	if address.RawQuery != "" {
		query = address.RawQuery + "&" + query
	}
	query = html.EscapeString(query)
	at := beforePage.FindIndex(page)[1]
	return bytes.Join([][]byte{
		page[:at],
		[]byte(`<noscript><meta http-equiv="refresh" content="0;url=?` + query + `"></noscript>`),
		page[at:],
		[]byte(`<noscript><a href="?` + query + `">Load the full page</a></noscript>`),
	}, nil)
}
