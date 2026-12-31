package livetemplate

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/livetemplate/livetemplate/internal/session"
)

func shutdownMessage() []byte { return WSFormatCloseMessage(WSCloseGoingAway, "Server shutting down") }

const (
	// closeAnswerWait is how long a browser can take to answer the close message of
	// Shutdown. A laptop that sleeps never answers.
	closeAnswerWait = 5 * time.Second

	// If the app has other servers, Shutdown closes the pages in groups, because each one
	// connects again and runs Mount there. All at once, they would do this in the same second.
	// With one server, the new process starts after this one ended, so a group only waits longer.
	maxClosing   = 5 * time.Second        // from the first group to the last one
	closingPause = 100 * time.Millisecond // between two groups
	minForGroups = 100                    // with fewer pages, one group
)

// Shutdown closes the pages of all handlers of the program at the same time, and waits until
// no action runs on them. It finds each handler that Handle made, also behind middleware, in a
// type of the app or in a library. Call it directly before Shutdown of the http.Server, which
// waits for the actions over HTTP but not for WebSockets. An action over HTTP can start until all
// pages are closed, so the server has 5 seconds more:
//
//	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
//	defer cancel()
//	pagesCtx, pagesCancel := context.WithTimeout(ctx, 30*time.Second)
//	defer pagesCancel()
//	err := errors.Join(livetemplate.Shutdown(pagesCtx), server.Shutdown(ctx))
//
// It closes the pages of all apps in the process. Parallel tests, or two apps in one process, use
// the method Shutdown of each handler. If a type of the app around a handler has its own method
// Shutdown, this method is not called.
//
// Each handler closes as with [LiveHandler], and has its own WithShutdownTimeout. For the
// groups, the pages of all handlers with a PubSub broadcaster count together. If a time limit
// ends before the actions, errors.Is finds context.DeadlineExceeded in the error.
//
// While it runs, a new handler refuses WebSockets too. A handler that the app makes after it
// works as usual, for example in the next test.
//
// An action on a WebSocket must not wait for Shutdown, because Shutdown waits for the action.
func Shutdown(ctx context.Context) error { return thisProcess.shutdown(ctx) }

func (p *process) shutdown(ctx context.Context) error {
	p.closing.Add(1) // before all, so that no new handler is missing in both
	defer p.closing.Add(-1)
	handlers := p.all()
	total, before := 0, make([]int, len(handlers)) // pages
	for i, h := range handlers {
		before[i] = total
		if h.config.PubSubBroadcaster != nil {
			total += h.registry.Count()
		}
	}
	var all sync.WaitGroup
	var mu sync.Mutex
	var failed error
	for i, h := range handlers {
		all.Go(func() {
			err := h.shutdown(ctx, total, before[i])
			mu.Lock()
			defer mu.Unlock()
			if err != nil && !errors.Is(failed, err) { // else one line for each handler
				failed = errors.Join(failed, err)
			}
		})
	}
	all.Wait()
	return failed
}

// Shutdown gracefully shuts down the LiveHandler.
//
// It refuses new WebSocket connections and sends a close message to the open ones. With a
// PubSub broadcaster and 100 pages or more, it does this in groups, over 5 seconds or half
// of its time limit. A page works until its turn. Shutdown waits until all have ended and no
// action runs. If ctx ends before that, it closes the connections and returns the error of ctx.
//
// Each call waits until the shutdown is complete or its own ctx ends.
func (h *liveHandler) Shutdown(ctx context.Context) error {
	err := h.shutdown(ctx, h.registry.Count(), 0)
	if err == nil {
		slog.Info("Shutdown complete",
			slog.String("component", "live_handler"))
	}
	return err
}

// shutdown closes the pages of h. total is how many pages close in this call, and before is
// how many of them are in the handlers before h.
func (h *liveHandler) shutdown(ctx context.Context, total, before int) error {
	if h.shutdownTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.shutdownTimeout)
		defer cancel()
	}

	h.startShutdown(ctx, total, before)

	select {
	case <-h.shutdownDone:
		return nil
	case <-ctx.Done():
		slog.Warn("Shutdown timeout reached, forcing close of remaining connections",
			slog.String("component", "live_handler"))
		closeSockets(h.registry.GetAll())
		return ctx.Err()
	}
}

// startShutdown refuses new connections and closes the open ones. A later call can only make
// this faster.
func (h *liveHandler) startShutdown(ctx context.Context, total, before int) {
	limit := maxClosing
	if end, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(end)/2)
	}
	if ctx.Err() != nil {
		limit = 0
	}
	h.shutdownMu.Lock()
	defer h.shutdownMu.Unlock()
	if by := time.Now().Add(limit); h.closeBy.IsZero() || by.Before(h.closeBy) {
		h.closeBy = by
	}
	if h.isShutdown.Swap(true) {
		return
	}
	go h.closePages(time.Now(), total, before)
	go func() {
		h.shutdownWg.Wait()
		close(h.shutdownChan)
		h.outbox.wait()
		h.isDown.Store(true)
		close(h.shutdownDone)
	}()
}

// closePages tells the open connections to close, all at once or group after group.
func (h *liveHandler) closePages(start time.Time, total, before int) {
	pages := h.registry.GetAll()
	inGroups := h.config.PubSubBroadcaster != nil && total >= minForGroups
	if len(pages) > 0 { // a program can have thousands of handlers
		slog.Info("Starting graceful shutdown",
			slog.String("component", "live_handler"),
			slog.Int("count", len(pages)))
	}
	for told := 0; told < len(pages); {
		h.shutdownMu.Lock()
		limit := h.closeBy.Sub(start)
		h.shutdownMu.Unlock()

		due := len(pages)
		if past := time.Since(start) + closingPause; inGroups && past < limit {
			// Many handlers with one page each must not close it at the same moment.
			ahead := float64(before) / float64(total)
			due = max(told, int(float64(due)*past.Seconds()/limit.Seconds()+ahead))
		}
		group := pages[told:due]
		told = due
		for _, conn := range group {
			sayShutdown(conn)
		}
		time.AfterFunc(min(closeAnswerWait, limit), func() { closeSockets(group) })

		select {
		case <-time.After(closingPause):
		case <-h.shutdownDone:
			return
		}
	}
}

// sayShutdown sends the close message, one time.
func sayShutdown(conn *session.Connection) {
	if conn.Conn != nil && !conn.IsClosing.Swap(true) {
		_ = conn.Send(WSCloseMessage, shutdownMessage())
	}
}

// closeSockets closes the WebSocket of each connection. An action that runs goes on,
// and its connection ends after it.
func closeSockets(conns []*session.Connection) {
	for _, conn := range conns { // first all, so that the messages have time to go out
		sayShutdown(conn)
	}
	for _, conn := range conns {
		if conn.Conn == nil {
			continue
		}
		select {
		case <-conn.Done(): // it closes itself
			continue
		default:
		}
		if err := conn.Conn.Close(); err != nil {
			slog.Debug("Failed to force close connection",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
		}
	}
}
