package livetemplate

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// GorillaUpgrader wraps gorilla/websocket.Upgrader as a WSUpgrader.
type GorillaUpgrader struct {
	inner *websocket.Upgrader
	// managed: inner.CheckOrigin is livetemplate's resolved origin policy, not one
	// the app installed (WithGorillaCheckOrigin / SetCheckOrigin).
	managed bool
}

// GorillaOption configures the gorilla WebSocket upgrader.
type GorillaOption func(*websocket.Upgrader)

// NewGorillaUpgrader creates a WSUpgrader backed by gorilla/websocket.
// Default buffer sizes are 1024 bytes (optimized for LiveTemplate's small payloads).
// Write buffers are pooled via sync.Pool to avoid per-connection allocation.
func NewGorillaUpgrader(opts ...GorillaOption) *GorillaUpgrader {
	u := &websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 1024,
		// Per-upgrader pool so upgraders with different WriteBufferSize never share buffers.
		// No New func — gorilla allocates on a nil Get() and returns the buffer after each write.
		WriteBufferPool: &sync.Pool{},
	}
	for _, opt := range opts {
		opt(u)
	}
	return &GorillaUpgrader{inner: u}
}

// WithGorillaReadBufferSize sets the read buffer size for the gorilla upgrader.
func WithGorillaReadBufferSize(size int) GorillaOption {
	return func(u *websocket.Upgrader) { u.ReadBufferSize = size }
}

// WithGorillaWriteBufferSize sets the write buffer size for the gorilla upgrader.
func WithGorillaWriteBufferSize(size int) GorillaOption {
	return func(u *websocket.Upgrader) { u.WriteBufferSize = size }
}

// WithGorillaCheckOrigin sets the origin check function for the gorilla upgrader.
func WithGorillaCheckOrigin(fn func(*http.Request) bool) GorillaOption {
	return func(u *websocket.Upgrader) { u.CheckOrigin = fn }
}

// WithGorillaWriteBufferPool sets a custom write buffer pool.
// Pass nil to disable pooling (each connection allocates its own buffer).
func WithGorillaWriteBufferPool(pool websocket.BufferPool) GorillaOption {
	return func(u *websocket.Upgrader) { u.WriteBufferPool = pool }
}

// WithGorillaCompression enables permessage-deflate compression.
// Reduces bandwidth for larger payloads at the cost of CPU.
func WithGorillaCompression() GorillaOption {
	return func(u *websocket.Upgrader) { u.EnableCompression = true }
}

// Copy creates a shallow copy of the upgrader to avoid mutating shared state.
// The copy intentionally shares the parent's WriteBufferPool pointer — safe
// because the copy keeps the same WriteBufferSize (only SetCompression /
// SetCheckOrigin mutate copies, never the buffer size).
func (g *GorillaUpgrader) Copy() *GorillaUpgrader {
	innerCopy := *g.inner
	return &GorillaUpgrader{inner: &innerCopy, managed: g.managed}
}

// SetCompression enables or disables permessage-deflate compression.
func (g *GorillaUpgrader) SetCompression(enabled bool) {
	g.inner.EnableCompression = enabled
}

// Upgrade upgrades an HTTP connection to a WebSocket connection.
func (g *GorillaUpgrader) Upgrade(w http.ResponseWriter, r *http.Request, responseHeader http.Header) (WSConn, error) {
	conn, err := g.inner.Upgrade(w, r, responseHeader)
	if err != nil {
		return nil, err
	}
	return &gorillaConn{conn: conn}, nil
}

// SetCheckOrigin sets the origin check function on the underlying gorilla
// upgrader. livetemplate then applies it to HTTP actions as well.
func (g *GorillaUpgrader) SetCheckOrigin(fn func(*http.Request) bool) {
	g.inner.CheckOrigin, g.managed = fn, false
}

// appCheckOrigin is the origin check the app installed on this upgrader, or nil
// when it has none (or only livetemplate's own).
func (g *GorillaUpgrader) appCheckOrigin() func(*http.Request) bool {
	if g.managed {
		return nil
	}
	return g.inner.CheckOrigin
}

// setManagedCheckOrigin installs livetemplate's resolved origin policy.
func (g *GorillaUpgrader) setManagedCheckOrigin(fn func(*http.Request) bool) {
	g.inner.CheckOrigin, g.managed = fn, true
}

// gorillaConn wraps gorilla's *websocket.Conn to implement WSConn.
type gorillaConn struct {
	conn      *websocket.Conn
	readLimit int64
}

// SetReadLimit sets the largest message that ReadMessage accepts. 0 = no limit.
// gorilla's own limit counts compressed bytes, so a small message could still
// fill the memory.
func (c *gorillaConn) SetReadLimit(limit int64) { c.readLimit = limit }

func (c *gorillaConn) ReadMessage() (int, []byte, error) {
	messageType, r, err := c.conn.NextReader()
	if err != nil {
		return messageType, nil, convertGorillaError(err)
	}
	if c.readLimit > 0 {
		r = io.LimitReader(r, c.readLimit+1)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return messageType, data, convertGorillaError(err)
	}
	if c.readLimit > 0 && int64(len(data)) > c.readLimit {
		tooBig := &WSCloseError{Code: WSCloseMessageTooBig, Text: fmt.Sprintf("message over %d bytes", c.readLimit)}
		_ = c.conn.WriteControl(websocket.CloseMessage, WSFormatCloseMessage(tooBig.Code, tooBig.Text), time.Now().Add(time.Second))
		return messageType, nil, tooBig
	}
	return messageType, data, nil
}

func (c *gorillaConn) WriteMessage(messageType int, data []byte) error {
	return convertGorillaError(c.conn.WriteMessage(messageType, data))
}

func (c *gorillaConn) Close() error {
	return convertGorillaError(c.conn.Close())
}

// convertGorillaError converts gorilla-specific error types to LiveTemplate's WSCloseError.
func convertGorillaError(err error) error {
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		return &WSCloseError{Code: closeErr.Code, Text: closeErr.Text}
	}
	return err
}
