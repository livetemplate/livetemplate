package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"html"
	"log/slog"
	"maps"
	"net/http"
	"time"

	"github.com/livetemplate/livetemplate/internal/session"
)

// mountWork is the work that the last Mount of a page asked for with Async. Mount runs again
// for a link, a Remount and a tab sync, and the page then shows what this last Mount says. So
// core ends the work of the Mount before it, and drops its result.
//
// If Remounts come faster than the work ends, no result would ever arrive. So work that takes
// the place of other work gets time: two times as long as the work before it had. A Remount or
// a tab sync in this time waits for the end of the work. Each of these times is at least two
// times as long as the last one, so after a few of them the work has enough.
type mountWork struct {
	left  int // how many results are missing
	ends  <-chan struct{}
	stop  context.CancelFunc
	began time.Time
	until time.Time              // so long, a Remount waits
	held  map[string]*time.Timer // the Remount and the tab sync that wait
}

// maxHeld is the longest time that a Remount waits. It can take a right away from the user.
const maxHeld = time.Minute

// endMountWork ends the work of the Mount before. It comes after a Mount that worked.
func (p *livePage) endMountWork(isLink bool) {
	old := p.mountWork
	p.mountWork = mountWork{held: old.held}
	if old.left == 0 {
		return
	}
	old.stop()
	p.page.working -= old.left
	if !isLink { // the user waits for the new page
		p.mountWork.until = time.Now().Add(min(2*time.Since(old.began), maxHeld))
	}
}

// startMountWork starts the work of a Mount, after the browser got its page.
func (p *livePage) startMountWork(ops []asyncContinuation, answers uint64) {
	if len(ops) == 0 {
		return
	}
	ctx, stop := context.WithCancel(p.asyncContext())
	m := &p.mountWork
	m.left, m.ends, m.stop, m.began = len(ops), ctx.Done(), stop, time.Now()
	p.startWork(ctx, ops, answers)
}

func (p *livePage) startWork(ctx context.Context, ops []asyncContinuation, answers uint64) {
	for _, work := range ops {
		p.page.working++
		spawnAsyncWork(ctx, p.conn, work, answers)
	}
}

// tookMountWork counts a result of the last Mount. It returns false for the result of an
// action or of OnConnect. After the last one, a Remount that waits can run.
func (p *livePage) tookMountWork(done *session.AsyncCompletion) bool {
	m := &p.mountWork
	if m.left == 0 || done.Stopped != m.ends {
		return false
	}
	if m.left--; m.left == 0 {
		m.stop()
		for action, timer := range m.held {
			if timer.Stop() {
				p.conn.EnqueueDispatchMerged(&session.DispatchRequest{Action: action})
			}
		}
		clear(m.held)
	}
	return true
}

// holds reports whether a Remount or a tab sync has to wait, and then sends it again later.
func (p *livePage) holds(req *session.DispatchRequest) bool {
	m, conn := &p.mountWork, p.conn
	if timer := m.held[req.Action]; timer != nil {
		timer.Stop()
		delete(m.held, req.Action)
	}
	wait := time.Until(m.until)
	if m.left == 0 || wait <= 0 {
		return false
	}
	if m.held == nil {
		m.held = map[string]*time.Timer{}
	}
	m.held[req.Action] = time.AfterFunc(wait, func() { conn.EnqueueDispatchMerged(req) })
	return true
}

// waitForWork runs the work that Mount asked for, because the browser gets only one answer to
// this request, and no WebSocket brings a result later. It returns false if nobody waits for the
// answer any more.
func (q *pageRequest) waitForWork() bool {
	if len(q.work) == 0 {
		return true
	}
	q.work[0].from.ended.Store(true)                      // before the work runs, as on a WebSocket
	ctx, stop := context.WithCancel(context.Background()) // as on a WebSocket, it has no values of the request
	defer stop()
	waitsLong(q.w, q.r, true)
	defer waitsLong(q.w, q.r, false)
	results := make(chan *session.AsyncCompletion, len(q.work))
	for _, work := range q.work {
		go runAsyncWork(ctx, work, func(done *session.AsyncCompletion) { results <- done })
	}
	errs, changed := map[string]string{}, false
	for range q.work {
		var done *session.AsyncCompletion
		select {
		case done = <-results:
		case <-q.asked.Done():
			return false
		}
		var next any
		err := calledInRequest("Async", func() (err error) {
			next, err = done.Apply(q.connSt.state, done.Result, done.Err)
			return err
		})
		q.work[0].from.takeLate(err == nil)
		if err == nil {
			q.connSt.state, changed = next, true
		} else {
			if !isPanic(err) {
				slog.Warn(causes[causeAsync].failed,
					slog.String("component", "live_handler"),
					slog.String("group_id", q.groupID),
					slog.Any("error", err))
			}
			q.failed = errors.Join(q.failed, err)
			maps.Copy(errs, errorsOnPage(err))
		}
	}
	q.connSt.setErrors(errs)
	if changed && q.keeps {
		q.h.saveFields(q.r.Context(), q.connSt, nil)
	}
	return true
}

// waitParam is in the address that a browser without JavaScript loads if the page has work of
// Mount. No code of the app sees it.
const waitParam = "lvt-wait"

type (
	waitKey    struct{}
	fetchedKey struct{}
)

// wantsResult reports whether the browser asks for the page with the results of the work.
func wantsResult(r *http.Request) bool { return r.Context().Value(waitKey{}) != nil }

// isFetchedPage reports whether the client asks for the HTML of a page, and then connects to it.
func isFetchedPage(r *http.Request) bool { return r.Context().Value(fetchedKey{}) != nil }

// connectsLater reports whether a page load gets the result of the work of Mount later. A
// browser says that it shows the answer as a page. Its client then connects, or it asks for
// JSON. Each other program gets the page with the results: a robot, curl, or a browser with an
// address that is not secure, which sends no Sec-Fetch-Dest.
func connectsLater(r *http.Request) bool {
	if wantsJSON(r) || wantsResult(r) {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "document", "iframe", "frame", "embed", "object":
		return true
	}
	return isFetchedPage(r)
}

// withReload puts a tag into page that only a browser without JavaScript obeys: it loads the
// page again, and the server then waits for the work. No Content-Security-Policy stops it.
func withReload(page []byte, r *http.Request) []byte {
	query := waitParam + "=1"
	if sent := addressOf(r).RawQuery; sent != "" {
		query = sent + "&" + query
	}
	at := startOfHead(page)
	return bytes.Join([][]byte{
		page[:at],
		[]byte(`<noscript><meta http-equiv="refresh" content="0;url=?` + html.EscapeString(query) + `"></noscript>`),
		page[at:],
	}, nil)
}

// startOfHead gives the place after the tag <head>, or where the browser starts a head itself.
// It is before each <base>, and never before the doctype.
func startOfHead(page []byte) int {
	at := 0
	for {
		rest := bytes.TrimLeft(page[at:], " \t\r\n\f\ufeff")
		start := len(page) - len(rest)
		end, isHead := 0, false
		switch {
		case bytes.HasPrefix(rest, []byte("<!--")):
			if end = bytes.Index(rest, []byte("-->")); end >= 0 {
				end += len("-->")
			}
		case bytes.HasPrefix(rest, []byte("<!")), isTag(rest, "html"):
			end = endOfTag(rest)
		case isTag(rest, "head"):
			end, isHead = endOfTag(rest), true
		}
		if end <= 0 {
			return at
		}
		if at = start + end; isHead {
			return at
		}
	}
}

func isTag(page []byte, name string) bool {
	n := len(name) + 1
	return len(page) > n && page[0] == '<' && bytes.EqualFold(page[1:n], []byte(name)) && bytes.IndexByte([]byte(" \t\r\n\f/>"), page[n]) >= 0
}

// endOfTag gives the place after the ">" that ends the tag at the start of page, or 0.
func endOfTag(page []byte) int {
	quote := byte(0)
	for i, c := range page {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i + 1
		}
	}
	return 0
}
