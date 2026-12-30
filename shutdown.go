package livetemplate

import (
	"context"
	"log/slog"
	"time"
)

func shutdownMessage() []byte { return WSFormatCloseMessage(WSCloseGoingAway, "Server shutting down") }

// closeAnswerWait is how long a browser can take to answer the close message of
// Shutdown. A laptop that sleeps never answers.
const closeAnswerWait = 5 * time.Second

// Shutdown gracefully shuts down the LiveHandler.
//
// It stops accepting new WebSocket connections, sends a close message to all
// active connections, and waits until they end and no action runs. If ctx ends
// before that, it closes the connections and returns the error of ctx.
//
// Each call waits until the shutdown is complete or its own ctx ends.
func (h *liveHandler) Shutdown(ctx context.Context) error {
	if h.shutdownTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.shutdownTimeout)
		defer cancel()
	}

	h.shutdownOnce.Do(h.startShutdown)

	select {
	case <-h.shutdownDone:
		slog.Info("Shutdown complete",
			slog.String("component", "live_handler"))
		return nil
	case <-ctx.Done():
		slog.Warn("Shutdown timeout reached, forcing close of remaining connections",
			slog.String("component", "live_handler"))
		h.closeSockets()
		return ctx.Err()
	}
}

// startShutdown refuses new connections and tells the open ones to close. It
// closes shutdownDone when all have ended.
func (h *liveHandler) startShutdown() {
	h.shutdownMu.Lock()
	h.isShutdown.Store(true)
	h.shutdownMu.Unlock()
	close(h.shutdownChan)

	connections := h.registry.GetAll()
	slog.Info("Starting graceful shutdown",
		slog.String("component", "live_handler"),
		slog.Int("count", len(connections)))
	closeMessage := shutdownMessage()
	for _, conn := range connections {
		if conn.Conn != nil {
			_ = conn.Send(WSCloseMessage, closeMessage)
		}
	}

	go func() {
		noAnswer := time.AfterFunc(closeAnswerWait, h.closeSockets)
		defer noAnswer.Stop()
		h.shutdownWg.Wait()
		h.outbox.wait()
		close(h.shutdownDone)
	}()
}

// closeSockets closes the WebSocket of each connection. An action that runs goes on,
// and its connection ends after it.
func (h *liveHandler) closeSockets() {
	for _, conn := range h.registry.GetAll() {
		if conn.Conn == nil {
			continue
		}
		if err := conn.Conn.Close(); err != nil {
			slog.Debug("Failed to force close connection",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
		}
	}
}
