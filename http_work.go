package livetemplate

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/livetemplate/livetemplate/internal/session"
)

// leftAfter is how long work goes on without a browser that waits. If a connection breaks, Chrome
// sends the request again at once, and then waits for the same work.
var leftAfter = 5 * time.Second // a test changes it

const waitStep = 100 * time.Millisecond

var errNobodyWaits = errors.New("nobody waits for the result")

// workInRequest does the work of each Async that an action over HTTP asked for. Without a
// WebSocket, no later message can bring a result, so the answer brings it. A result has the same
// effect as over a WebSocket. The request still waits, so apply can also redirect and set a cookie.
func (p *livePage) workInRequest(t *turn, res *outcome) {
	ops := res.async
	if len(ops) == 0 {
		return
	}
	res.async = nil
	if res.redirected != 0 {
		slog.Warn("Async() calls before a redirect are ignored over HTTP, because no page shows the result",
			t.attrs(slog.Int("dropped", len(ops)))...)
		return
	}
	p.h.warnOfWriteLimit(p.w, p.request)
	page := &ops[0].from.page
	page.wrote.Store(false)
	ctx, stop := p.untilLeft(context.WithValue(context.WithoutCancel(t.ctx), readerKey{}, page))
	defer stop(nil)
	for _, done := range runWork(ctx, ops) {
		if context.Cause(ctx) == errNobodyWaits { // as on a WebSocket that closed
			return
		}
		from := done.From.(*contextShared)
		from.applies.Store(true)
		result := p.run(&turn{cause: causeAsync, ctx: t.ctx, msg: message{Action: t.msg.Action}, done: done})
		from.applies.Store(false)
		res.resets = append(res.resets, result.resets...)
		if from.redirected != 0 {
			res.redirected = from.redirected
			return
		}
	}
	if page.wrote.Load() {
		if err := p.refresh(t); isGone(err) {
			res.redirected = http.StatusOK
			sendAddress(p.w, hexEscapeNonASCII(p.ownAddress()), true)
		}
	}
}

// untilLeft gives the Context of work in a request. It ends when Shutdown closes the last page, at
// the end of the session, and when no browser waits any more.
func (p *livePage) untilLeft(parent context.Context) (context.Context, context.CancelCauseFunc) {
	ctx, stop := context.WithCancelCause(parent)
	limit := leftAfter
	go func() {
		tick := time.NewTicker(waitStep)
		defer tick.Stop()
		for last := time.Now(); ; {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			switch {
			case p.h.closesNow():
				stop(context.Canceled) // the page must not keep "Loading", so apply gets this error
			case p.by.session.isOver() || time.Since(last) > limit:
				stop(errNobodyWaits)
			case p.browser.Err() == nil || p.kept != nil && p.kept.waiting.Load() > 0:
				last = time.Now()
			}
		}
	}()
	return ctx, stop
}

// closesNow reports whether Shutdown gave the last page its close message.
func (h *liveHandler) closesNow() bool {
	if !h.isShutdown.Load() {
		return false
	}
	h.shutdownMu.Lock()
	defer h.shutdownMu.Unlock()
	return !time.Now().Before(h.closeBy)
}

// runWork runs all work at the same time and waits for its end.
func runWork(ctx context.Context, ops []asyncContinuation) []*session.AsyncCompletion {
	ended := make([]*session.AsyncCompletion, len(ops))
	var all sync.WaitGroup
	for i, work := range ops {
		all.Go(func() {
			runAsyncWork(ctx, work, func(done *session.AsyncCompletion) { ended[i] = done })
		})
	}
	all.Wait()
	return ended
}

// warnOfWriteLimit says that a result can come too late, because something hides the connection.
func (h *liveHandler) warnOfWriteLimit(w http.ResponseWriter, r *http.Request) {
	server, _ := r.Context().Value(http.ServerContextKey).(*http.Server)
	if server == nil || server.WriteTimeout <= 0 || !errors.Is(http.NewResponseController(w).SetWriteDeadline(time.Time{}), http.ErrNotSupported) {
		return
	}
	h.warnWriteLimit.Do(func() {
		slog.Warn("Without a WebSocket, the page loses the result of an Async that needs longer than the WriteTimeout of the server. Give the http.ResponseWriter of your middleware the method Unwrap() http.ResponseWriter",
			slog.String("component", "live_handler"), slog.Duration("write_timeout", server.WriteTimeout))
	})
}
