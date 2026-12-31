// Package session provides connection and session management for LiveTemplate.
// It handles WebSocket connection tracking, registration, and lookup operations.
package session

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// WSConn is the interface for a WebSocket connection used by the session package.
// This mirrors the WSConn interface in the root livetemplate package, defined here
// to avoid circular imports.
type WSConn interface {
	ReadMessage() (messageType int, p []byte, err error)
	WriteMessage(messageType int, data []byte) error
	Close() error
}

// Connection represents a WebSocket connection with associated metadata.
//
// Each connection belongs to a session group (via groupID) and has a user identity (userID).
// Multiple connections can share the same groupID (multi-tab) or userID (multi-device).
//
// Type Safety Note: Page, State, and Uploads are interface{} to avoid circular imports with the parent
// livetemplate package. Consumers should use type assertions with the safe pattern:
//
//	page, ok := conn.Page.(*livetemplate.Page)
//	if !ok {
//	    return fmt.Errorf("the connection has no page")
//	}
//
// Expected types:
//   - Page: *livetemplate.Page
//   - State: the per-connection typed State value, updated per-action (for peer fan-out)
//   - Uploads: *upload.Registry
type Connection struct {
	Conn    WSConn      // WebSocket connection
	GroupID string      // Session group ID (shared state boundary)
	UserID  string      // User identity ("" for anonymous)
	Session string      // The session of the browser, by the hash of the name in its cookie
	Shared  string      // Of all browsers of the user that send no cookie, or "" if this one sent it
	Page    interface{} // What the browser shows (*livetemplate.Page)
	State   interface{} // Per-connection typed State snapshot, updated per-action (for peer fan-out).
	Uploads interface{} // Per-connection upload registry (*upload.Registry)
	// Path and Query are of the address of the page, and Cookies are the Cookie headers of the upgrade
	// request. The server keeps no other part of this request for the life of the page.
	Path    string
	Query   string
	Cookies []string
	// PageName is equal for all tabs with the same page, and PageID is random for each
	// page. PageID is "" for a browser that gave no name. Nobody changes them after
	// Register.
	PageName, PageID string
	// Serial is the number of the connection in this process. A record of an
	// update has it.
	Serial uint64
	// ClosedByApp is true after LiveHandler.Close. Then no waiting message runs,
	// because the user can be signed out.
	ClosedByApp atomic.Bool
	// IsClosing is true when Shutdown told the browser to close.
	IsClosing atomic.Bool

	// Replaced is true after the same tab opened a new WebSocket. The server can see the
	// break of this one much later.
	Replaced atomic.Bool
	// Behind is true after a request showed a page that this connection does not know. Then the
	// next update is a full page.
	Behind atomic.Bool
	// Asked is for a form that ran beside the event loop, see StateAsk.
	Asked atomic.Pointer[StateAsk]
	// Values is for the values of the upgrade request. It never ends.
	Values context.Context
	// Place is the number of the last message for the page, see send.UpdateResponse. Only
	// the event loop changes it.
	Place uint64
	// posted has the numbers of the last actions that came over HTTP for this page.
	postedMu sync.Mutex
	posted   []uint64
	// The messages for the browser. The writer is a worker and runs only while there are
	// some, so an idle connection needs no goroutine for it.
	sendMu    sync.Mutex  // guards the fields down to done
	waiting   []wsMessage // from head on
	head      int
	sendLimit int           // how many messages can wait
	pong      bool          // the writer sends a pong next
	owed      bool          // writing is true, but the worker of Turn did not start yet
	writing   bool          // the writer runs
	room      chan struct{} // closed when a message leaves waiting; nil if nobody waits for it
	written   chan struct{} // closed when the writer ends; nil if nobody waits for it
	done      chan struct{} // closed when waiting takes no more messages

	left      chan struct{}   // see Left
	leftOnce  sync.Once       // Closes left
	pump      func()          // writePump. A stored func needs no allocation for each message
	workers   *Workers        // of the registry
	closeOnce sync.Once       // Prevents double-close race conditions
	metrics   MetricsRecorder // Optional: metrics recorder for observability

	// Dispatch channel for broadcast actions from other connections.
	// Turn processes the actions enqueued here.
	DispatchChan chan *DispatchRequest
	// Turn runs the messages of the page until there are no more, and ends when EndTurn
	// returns true. After FirstTurn, a worker calls it when something came. nil without a page.
	Turn    func()
	turning atomic.Int32 // turnIdle, turnRuns or turnAgain

	// held are the requests that wait for room in DispatchChan, see hold. holding is true
	// while the goroutine of queueHeld runs.
	heldMu  sync.Mutex
	held    []*DispatchRequest
	holding atomic.Bool

	// subscribedTopics is the GC root Unregister() walks to evict this conn from
	// byTopic/byTopicPattern (no reverse index — topics are many-to-many).
	// Accessed only under ConnectionRegistry.mu, so it needs no separate lock.
	subscribedTopics map[string]struct{}
}

// wsMessage represents a WebSocket message to be sent asynchronously.
type wsMessage struct {
	messageType int
	data        []byte
}

// DispatchKind classifies a DispatchRequest. It is a forward-compatible
// placeholder: v1 has exactly one kind, KindAction, which is the zero value so
// every existing DispatchRequest literal (which never sets Kind) keeps its
// current named-action semantics with no change. Future dispatch shapes add
// non-zero kinds here without breaking the wire or callers.
type DispatchKind int

const (
	// KindAction is a named-action dispatch resolved to a controller method by
	// name (the only kind in v1; the zero value, so it is backward-compatible).
	KindAction DispatchKind = iota

	// KindAsyncCompletion carries the result of an Async work function.
	// The event loop runs AsyncApply against the current state instead of
	// routing through DispatchWithState.
	KindAsyncCompletion
)

// DispatchRequest represents an action to dispatch on a connection's event loop.
// Used by topic Publish and Session.TriggerAction to fan out actions to other
// connections (any topic subscriber, or every connection in a session group).
type DispatchRequest struct {
	Action string
	Data   map[string]interface{}
	Kind   DispatchKind

	// Topic is why the connection gets the request, or "". The connection can leave
	// the topic before the request runs.
	Topic string

	// Answers is the number of the action of this connection that caused the
	// request, and 0 for a push. See send.UpdateResponse.
	Answers uint64

	// Non-nil for KindAsyncCompletion; nil for KindAction.
	Async *AsyncCompletion

	// Posted is an action that came over HTTP for the page of this connection, or nil.
	// Only the root package knows its type.
	Posted any
}

// AsyncCompletion carries the result of an Async work function.
// Apply runs on the event loop against the current state.
type AsyncCompletion struct {
	Result any
	Err    error
	Apply  func(state any, result any, err error) (any, error)

	// From is what the root package keeps of the Context of the method.
	From any

	// Stopped is closed when the page no longer wants the result of an Async, or nil.
	Stopped <-chan struct{}

	// Stream marks an event from livetemplate.Stream rather than an Async
	// result, so it leaves .lvt.Pending to the Async work still running.
	Stream bool
}

// EnqueueDispatchWait is EnqueueDispatch without the drop: it blocks until
// the event loop has room, the connection closes, or ctx ends, and reports
// whether the request was queued. Streams use it so an event is never
// silently lost, and a replaced stream stops waiting. An Async result waits
// too, because .lvt.Pending stays true without it. Unlike EnqueueDispatch it
// does not count a publish, because neither of them is one.
func (c *Connection) EnqueueDispatchWait(ctx context.Context, req *DispatchRequest) bool {
	return c.EnqueueDispatchUntil(ctx.Done(), req)
}

// EnqueueDispatchUntil is EnqueueDispatchWait with a channel that ends the wait.
func (c *Connection) EnqueueDispatchUntil(end <-chan struct{}, req *DispatchRequest) bool {
	if c.DispatchChan == nil {
		return false
	}
	select {
	case c.DispatchChan <- req:
		c.Wake()
		return true
	case <-c.done:
		return false
	case <-end:
		return false
	}
}

const (
	turnIdle  = iota // no worker has the page
	turnRuns         // a worker has it, or FirstTurn did not run yet
	turnAgain        // the same, and something came after its last look
)

// FirstTurn starts the page. What came before it waits.
func (c *Connection) FirstTurn() { c.workers.Go(c.Turn) }

// Wake makes sure that Turn looks for messages after this call.
func (c *Connection) Wake() {
	for c.Turn != nil {
		switch c.turning.Load() {
		case turnIdle:
			if c.turning.CompareAndSwap(turnIdle, turnRuns) {
				c.workers.Go(c.Turn)
				return
			}
		case turnRuns:
			if c.turning.CompareAndSwap(turnRuns, turnAgain) {
				return
			}
		default:
			return
		}
	}
}

// EndTurn is for Turn, when it found no message. If it returns false, one can be there now.
func (c *Connection) EndTurn() bool {
	if c.turning.CompareAndSwap(turnRuns, turnIdle) {
		return true
	}
	c.turning.Store(turnRuns)
	return false
}

func (c *Connection) dispatchSent() {
	if c.metrics != nil {
		c.metrics.PublishSent()
	}
}

// Done returns a channel that is closed when the connection is shutting down.
func (c *Connection) Done() <-chan struct{} {
	return c.done
}

// EnqueueDispatch queues an action for the event loop of this connection. It never waits.
// If the queue is full, the connection holds the action until there is room. It holds one
// request for each action: a newer one replaces it, so the last call always arrives and a
// stuck page cannot pile up requests.
func (c *Connection) EnqueueDispatch(req *DispatchRequest) {
	if c.holding.Load() || !c.TryEnqueueDispatch(req) {
		if lost := c.hold(req, heldActions); lost != nil {
			c.dispatchDropped(lost)
		}
	}
}

// EnqueueDispatchMerged is EnqueueDispatch for a request where one run covers every call made
// before it runs, such as a remount. It counts no replaced request as dropped, and it has no
// limit, because only core gives these names.
func (c *Connection) EnqueueDispatchMerged(req *DispatchRequest) {
	if c.holding.Load() || !c.TryEnqueueDispatch(req) {
		c.hold(req, math.MaxInt)
	}
}

// heldActions is how many actions with different names a connection holds.
const heldActions = 64

// hold keeps req until the queue has room, and gives back the request that never runs. While
// a connection holds a request, each new one goes here too, so the order stays.
func (c *Connection) hold(req *DispatchRequest, limit int) (lost *DispatchRequest) {
	if c.DispatchChan == nil || c.isDone() {
		return nil
	}
	c.heldMu.Lock()
	defer c.heldMu.Unlock()
	if i := slices.IndexFunc(c.held, func(r *DispatchRequest) bool { return r.Action == req.Action }); i >= 0 {
		lost = c.held[i]
		if lost.Topic != req.Topic {
			req.Topic = "" // it now runs for both
		}
		c.held = slices.Delete(c.held, i, i+1)
	} else if len(c.held) >= limit {
		return req
	}
	c.held = append(c.held, req)
	if !c.holding.Swap(true) {
		go c.queueHeld()
	}
	return lost
}

// queueHeld gives the held requests to the event loop, one after the other. It waits in line
// with the streams, so none of them can keep a held request out.
func (c *Connection) queueHeld() {
	for {
		c.heldMu.Lock()
		if len(c.held) == 0 {
			c.holding.Store(false)
			c.heldMu.Unlock()
			return
		}
		req := c.held[0]
		c.held = slices.Delete(c.held, 0, 1)
		c.heldMu.Unlock()
		if !c.EnqueueDispatchWait(context.Background(), req) {
			return // the connection is closed, and takes no request any more
		}
		c.dispatchSent()
		if hook := afterHeldSend.Load(); hook != nil {
			(*hook)()
		}
	}
}

// afterHeldSend, when set by a test, runs after a held request is in the queue and before the
// check for more. A call that comes in this time must not get lost.
var afterHeldSend atomic.Pointer[func()]

func (c *Connection) dispatchDropped(req *DispatchRequest) {
	if c.metrics != nil {
		c.metrics.WSDispatchDropped()
	}
	slog.Warn("dispatch channel full, dropping broadcast action",
		slog.String("action", req.Action),
		slog.String("group_id", c.GroupID))
}

// TryEnqueueDispatch is EnqueueDispatch without the drop bookkeeping: it
// reports whether the request was queued and leaves a full queue to the
// caller.
func (c *Connection) TryEnqueueDispatch(req *DispatchRequest) bool {
	if c.DispatchChan == nil || c.isDone() {
		return false
	}
	select {
	case c.DispatchChan <- req:
		c.Wake()
		c.dispatchSent()
		return true
	case <-c.done:
		return false
	default:
		return false
	}
}

func (c *Connection) isDone() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// Send queues a message for async delivery to this connection.
// Thread-safe: multiple goroutines can call Send concurrently.
// Returns nil if message queued successfully.
// Returns error if connection closed or buffer full (client too slow).
//
// Note: Send returns immediately without waiting for actual delivery.
// A worker does the transmission, see writePump.
func (c *Connection) Send(messageType int, data []byte) error {
	_, err := c.queue(messageType, data, 0, false)
	return err
}

// SendIfRoom is for a message that the browser can miss, such as the progress of an upload.
// It never closes the connection. It leaves one half of the queue free, so that these
// messages do not stop the ones that the browser needs.
func (c *Connection) SendIfRoom(messageType int, data []byte) bool {
	if c.done != nil {
		c.sendMu.Lock()
		room := !c.isDone() && 2*(len(c.waiting)-c.head) < c.sendLimit
		c.sendMu.Unlock()
		if !room {
			return false
		}
	}
	return c.Send(messageType, data) == nil
}

// replyWait is how long Reply waits for a socket that takes no message.
const replyWait = 5 * time.Second

// pushWait is how long an update without an action waits for a socket that takes no message.
// A browser that reads at once needs less, also if a stream sends without a pause.
const pushWait = 10 * time.Millisecond

// Reply queues the answer to a message of this browser. If the queue is full, it
// waits for room, so many messages at once get all their answers. Only the event
// loop of the connection can call it, because a stuck browser must stop no other
// goroutine. A socket that takes no message for replyWait is closed as in Send.
func (c *Connection) Reply(messageType int, data []byte) error {
	_, err := c.queue(messageType, data, replyWait, false)
	return err
}

// Deliver is Reply for a reply, and Send for each other message. It also gives the rule
// of list t (see inspect/stages.json) that decided how the message goes out.
func (c *Connection) Deliver(messageType int, data []byte, isReply bool) (rule string, err error) {
	c.Place++
	if isReply {
		return c.queue(messageType, data, replyWait, false)
	}
	return c.queue(messageType, data, 0, false)
}

// DeliverAfterTurn is Deliver for the update of a turn. The worker of the turn writes it
// after the turn, or a second one after WriteNow. If the queue is full, an update that is no
// reply waits too, but only for pushWait. It holds up only its own page.
func (c *Connection) DeliverAfterTurn(messageType int, data []byte, isReply bool) (rule string, err error) {
	c.Place++
	if isReply {
		return c.queue(messageType, data, replyWait, c.Turn != nil)
	}
	return c.queue(messageType, data, 0, c.Turn != nil)
}

// PongMessage is the reply to a ping of the browser. The key `pong` at the top level
// tells the client that it is no update.
var PongMessage = []byte(`{"pong":true}`)

const maxPosted = 32

// AddPosted keeps the number of an action that came over HTTP, for HasPosted. It returns false
// if the connection has it already, so this is the same request again.
func (c *Connection) AddPosted(n uint64) bool {
	c.postedMu.Lock()
	defer c.postedMu.Unlock()
	if slices.Contains(c.posted, n) {
		return false
	}
	c.posted = append(c.posted[max(0, len(c.posted)+1-maxPosted):], n)
	return true
}

// A StateAsk asks the event loop for the state that the page has now. The loop answers at the
// moment when it changes the state. Without an answer, the page still has this state.
type StateAsk struct {
	State      any
	IsAnswered bool
	next       *StateAsk
}

// AskState comes from a request, while the event loop can be busy.
func (c *Connection) AskState() *StateAsk {
	ask := &StateAsk{}
	for {
		ask.next = c.Asked.Load()
		if c.Asked.CompareAndSwap(ask.next, ask) {
			return ask
		}
	}
}

// SetState is for the event loop. old is the state until now.
func (c *Connection) SetState(old, state any) {
	if c.Asked.Load() != nil {
		for ask := c.Asked.Swap(nil); ask != nil; ask = ask.next {
			ask.State, ask.IsAnswered = old, true
		}
	}
	c.postedMu.Lock()
	defer c.postedMu.Unlock()
	c.State = state
}

// CurrentState is for a request beside the event loop.
func (c *Connection) CurrentState() any {
	c.postedMu.Lock()
	defer c.postedMu.Unlock()
	return c.State
}

// RemovePosted is for an action that gets no message on this connection.
func (c *Connection) RemovePosted(n uint64) {
	c.postedMu.Lock()
	defer c.postedMu.Unlock()
	c.posted = slices.DeleteFunc(c.posted, func(have uint64) bool { return have == n })
}

// HasPosted reports whether the browser gets a message for this action, or got it.
func (c *Connection) HasPosted(n uint64) bool {
	c.postedMu.Lock()
	defer c.postedMu.Unlock()
	return slices.Contains(c.posted, n)
}

var pongFrame = wsMessage{messageType: 1, data: PongMessage} // 1 is a text message

// Pong tells the browser that the connection works. It never waits and never
// closes the connection, so the goroutine that reads can call it. If the write
// fails, the next message or the reader finds that the browser is gone, and an
// action that runs can still end. A pong takes no place in the send queue. Pongs
// that are not written yet become one.
func (c *Connection) Pong() {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.done == nil || c.isDone() {
		return
	}
	c.pong = true
	c.write()
}

// queue is list t: how does the message go to the browser? It returns the id of the rule
// that applies.
func (c *Connection) queue(messageType int, data []byte, wait time.Duration, inTurn bool) (rule string, err error) {
	c.sendMu.Lock()
	// If not registered, fall back to sync send (for tests)
	if c.done == nil {
		defer c.sendMu.Unlock()
		if c.Conn == nil {
			return "t3", nil
		}
		return "t3", c.Conn.WriteMessage(messageType, data)
	}

	if c.isDone() {
		c.sendMu.Unlock()
		return "t2", ErrConnectionClosed
	}
	rule = "t3"
	if c.full() {
		if c.owed {
			c.write()
		}
		rule = "t5"
		if wait > 0 {
			rule = "t4"
		} else if inTurn {
			wait = pushWait
		}
		if wait > 0 {
			c.waitForRoom(wait)
			if c.isDone() {
				c.sendMu.Unlock()
				return rule, ErrConnectionClosed
			}
		}
	}
	if c.full() {
		// The browser misses this message, so the queue takes no later one. The rest of
		// Close waits for the writer.
		c.Leave()
		close(c.done)
		c.sendMu.Unlock()
		if c.metrics != nil {
			c.metrics.WSBufferFull()
			c.metrics.WSSlowClientClose()
		}
		go func() {
			if err := c.Close(); err != nil {
				slog.Warn("failed to close slow client connection",
					slog.Any("error", err),
					slog.String("group_id", c.GroupID),
					slog.String("user_id", c.UserID))
			}
		}()
		return rule, ErrClientTooSlow
	}
	if c.head > len(c.waiting)/2 { // under a constant load, waiting is never empty
		c.waiting, c.head = slices.Delete(c.waiting, 0, c.head), 0
	}
	c.waiting = append(c.waiting, wsMessage{messageType, data})
	if c.metrics != nil {
		c.metrics.WSAddBufferSize(1)
	}
	if inTurn {
		c.writeAfterTurn()
	} else {
		c.write()
	}
	c.sendMu.Unlock()
	return rule, nil
}

func (c *Connection) full() bool { return len(c.waiting)-c.head >= c.sendLimit }

// waitForRoom gives up sendMu while it waits for room in the queue, for the end of the
// connection or for the end of the time.
func (c *Connection) waitForRoom(wait time.Duration) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for c.full() && !c.isDone() {
		if c.room == nil {
			c.room = make(chan struct{})
		}
		room, late := c.room, false
		c.sendMu.Unlock()
		select {
		case <-room:
		case <-c.done:
		case <-timer.C:
			late = true
		}
		c.sendMu.Lock()
		if late {
			return
		}
	}
}

// write starts the writer if it does not run. The caller has sendMu.
func (c *Connection) write() {
	if !c.writing || c.owed {
		c.writing, c.owed = true, false
		c.workers.Go(c.pump)
	}
}

// writeAfterTurn leaves the writing to the worker that runs Turn, which is faster than a
// second worker. The caller has sendMu.
func (c *Connection) writeAfterTurn() {
	if !c.writing {
		c.writing, c.owed = true, true
	}
}

// WriteNow starts the writer that writeAfterTurn did not start. Turn calls it before it
// runs more code of the app, so that no message waits for this code.
func (c *Connection) WriteNow() {
	c.sendMu.Lock()
	if c.owed {
		c.write()
	}
	c.sendMu.Unlock()
}

// WriteOwed writes what writeAfterTurn left. The worker of Turn calls it after the turn,
// so a browser that takes no bytes does not hold up the page.
func (c *Connection) WriteOwed() {
	c.sendMu.Lock()
	owed := c.owed
	c.owed = false
	c.sendMu.Unlock()
	if owed {
		c.pump()
	}
}

var (
	// ErrConnectionClosed is returned when attempting to send on a closed connection
	ErrConnectionClosed = &ConnectionError{"connection closed"}
	// ErrClientTooSlow is returned when send buffer is full (client not consuming fast enough)
	ErrClientTooSlow = &ConnectionError{"client too slow, closing connection"}
)

// ConnectionError represents a connection-level error
type ConnectionError struct {
	msg string
}

func (e *ConnectionError) Error() string {
	return e.msg
}

// Close closes the WebSocket connection safely.
// Thread-safe: safe to call concurrently with Send and multiple times.
// Uses sync.Once to prevent double-close race conditions.
//
// Close sequence:
// 1. Take no more messages (the done channel)
// 2. Wait until the writer wrote the waiting ones (with 5-second timeout)
// 3. Close the WebSocket connection
func (c *Connection) Close() error {
	// For uninitialized async infrastructure (no Register() called)
	if c.done == nil {
		if c.Conn != nil {
			return c.Conn.Close()
		}
		return nil
	}

	c.closeOnce.Do(func() {
		select {
		case <-c.stop():
		case <-time.After(5 * time.Second):
			slog.Warn("writePump drain timeout, forcing close",
				slog.String("group_id", c.GroupID),
				slog.String("user_id", c.UserID))
		}

		// A writer that still writes ends only with this close.
		if c.Conn != nil {
			if err := c.Conn.Close(); err != nil {
				slog.Debug("WebSocket close returned error (may be expected if already closed)",
					slog.Any("error", err),
					slog.String("group_id", c.GroupID))
			}
		}
	})
	return nil
}

// Leave says that the browser is gone. The event loop can still run what it has, and its
// work goes on until Done.
func (c *Connection) Leave() { c.leftOnce.Do(func() { close(c.left) }) }

// Left is closed when the browser is gone, or when core closed the connection.
func (c *Connection) Left() <-chan struct{} { return c.left }

// HasLeft reports whether Left is closed. Such a connection can still be in the registry.
func (c *Connection) HasLeft() bool {
	select {
	case <-c.left:
		return true
	default:
		return false
	}
}

var nothingToWrite = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// stop makes the queue refuse all later messages. The channel that it returns closes when
// the browser has the waiting ones.
func (c *Connection) stop() <-chan struct{} {
	c.Leave()
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if !c.isDone() {
		close(c.done)
	}
	if c.owed {
		c.write()
	}
	if !c.writing {
		return nothingToWrite
	}
	if c.written == nil {
		c.written = make(chan struct{})
	}
	return c.written
}

// writePump writes the waiting messages. It is the only writer of the connection, because
// a WebSocket permits one, and it ends when there is nothing to write.
func (c *Connection) writePump() {
	over, gone := false, false
	defer func() {
		if !over { // WriteMessage of a different library ended the goroutine
			c.stop()
			c.dropWaiting()
			c.sendMu.Lock()
			c.endWriting()
			c.sendMu.Unlock()
			gone = true
		}
		if gone {
			_ = c.Close()
		}
	}()
	for {
		msg, isPong, ok := c.next()
		if !ok {
			over = true
			return
		}
		var err error
		if c.Conn != nil { // nil in tests
			err = c.Conn.WriteMessage(msg.messageType, msg.data)
		}
		if isPong {
			continue
		}
		if c.metrics != nil {
			c.metrics.WSAddBufferSize(-1)
		}
		if err == nil || c.isDone() {
			continue
		}
		if c.metrics != nil {
			c.metrics.WSWriteError()
		}
		slog.Warn("WebSocket write failed, closing connection",
			slog.Any("error", err),
			slog.Int("message_type", msg.messageType),
			slog.String("group_id", c.GroupID),
			slog.String("user_id", c.UserID))
		c.stop()
		c.dropWaiting()
		gone = true
	}
}

// endWriting is for the end of the writer. The caller has sendMu.
func (c *Connection) endWriting() {
	c.writing = false
	if c.written != nil {
		close(c.written)
		c.written = nil
	}
}

// next takes the next message out of the queue. If there is none, the writer has to end.
func (c *Connection) next() (msg wsMessage, isPong, ok bool) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.pong {
		c.pong = false
		if !c.isDone() {
			return pongFrame, true, true
		}
	}
	if c.head == len(c.waiting) {
		if cap(c.waiting) > keptQueue {
			c.waiting = nil
		}
		c.endWriting()
		return msg, false, false
	}
	msg = c.waiting[c.head]
	c.waiting[c.head] = wsMessage{}
	if c.head++; c.head == len(c.waiting) {
		c.waiting, c.head = c.waiting[:0], 0
	}
	c.hasRoom()
	return msg, false, true
}

// keptQueue is for how many messages an empty queue keeps its memory.
const keptQueue = 4

func (c *Connection) hasRoom() {
	if c.room != nil {
		close(c.room)
		c.room = nil
	}
}

// dropWaiting forgets the waiting messages of a browser that is gone.
func (c *Connection) dropWaiting() {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if left := len(c.waiting) - c.head; c.metrics != nil && left > 0 {
		c.metrics.WSAddBufferSize(-int64(left))
	}
	c.waiting, c.head = nil, 0
	c.hasRoom()
}

// MetricsRecorder is an interface for recording WebSocket metrics.
// Implemented by *observe.Metrics in the main package.
type MetricsRecorder interface {
	ConnectionAdded()
	ConnectionRemoved()
	GroupCreated()
	GroupRemoved()
	WSBufferFull()
	WSSlowClientClose()
	WSWriteError()
	WSAddBufferSize(delta int64)
	WSDispatchDropped()
	PublishSent()
}

// ConnectionRegistry tracks all active WebSocket connections with dual indexing.
//
// Dual indexing enables efficient broadcasting:
// - By groupID: Broadcast to all connections in a session group (multi-tab updates)
// - By userID: Broadcast to all connections for a user (multi-device updates)
//
// Thread-safe: safe for concurrent access from multiple goroutines.
//
// Example use cases:
// - GetByGroup("group-123"): Get all tabs for an anonymous user
// - GetByUser("alice"): Get all devices for authenticated user "alice"
// - GetByUser(""): Get all connections for anonymous users
type ConnectionRegistry struct {
	byGroup            map[string][]*Connection // groupID → connections
	byUser             map[string][]*Connection // userID → connections  (empty string for anonymous)
	bySession          map[string][]*Connection // Connection.Session and Connection.Shared → the tabs of one browser
	byTopic            map[string][]*Connection // exact pub/sub topic → connections
	byTopicPattern     map[string][]*Connection // wildcard topic pattern (contains "*") → connections
	mu                 sync.RWMutex             // Protects all four maps
	metrics            MetricsRecorder          // Optional: metrics recorder for observability
	dispatchBufferSize int                      // Dispatch channel buffer size (0 = use default)
	workers            *Workers                 // They write, and only while there are messages
}

const defaultDispatchBufferSize = 16

// NewConnectionRegistry creates a new empty connection registry.
func NewConnectionRegistry() *ConnectionRegistry {
	return &ConnectionRegistry{
		byGroup:        make(map[string][]*Connection),
		byUser:         make(map[string][]*Connection),
		bySession:      make(map[string][]*Connection),
		byTopic:        make(map[string][]*Connection),
		byTopicPattern: make(map[string][]*Connection),
		workers:        newWorkers(),
	}
}

// SetDispatchBufferSize sets the buffer size for the dispatch channel.
// Must be called before any connections are registered.
// Default: 16.
func (r *ConnectionRegistry) SetDispatchBufferSize(size int) {
	r.dispatchBufferSize = size
}

// SetMetrics sets the metrics recorder for observability.
// Optional: if not set, metrics are not recorded.
func (r *ConnectionRegistry) SetMetrics(m MetricsRecorder) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.metrics = m
}

// Register adds a connection to the registry.
//
// The connection is indexed by both groupID and userID for efficient lookups.
// Initializes async sending infrastructure.
//
// bufferSize: Number of messages to buffer per connection (typically 10-200).
//
// If the connection is already registered, this is a no-op (idempotent).
func (r *ConnectionRegistry) Register(conn *Connection, bufferSize int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Initialize async sending infrastructure
	conn.sendLimit = max(bufferSize, 1)
	conn.done = make(chan struct{})
	conn.left = make(chan struct{})
	conn.pump = conn.writePump
	conn.turning.Store(turnRuns) // until the end of FirstTurn
	conn.workers = r.workers
	r.workers.join()
	conn.metrics = r.metrics // Set metrics from registry
	dispatchBuf := r.dispatchBufferSize
	if dispatchBuf <= 0 {
		dispatchBuf = defaultDispatchBufferSize
	}
	conn.DispatchChan = make(chan *DispatchRequest, dispatchBuf)

	// Add to byGroup index
	r.byGroup[conn.GroupID] = append(r.byGroup[conn.GroupID], conn)
	if r.metrics != nil {
		r.metrics.ConnectionAdded()
		if len(r.byGroup[conn.GroupID]) == 1 {
			r.metrics.GroupCreated()
		}
	}

	// Add to byUser index
	r.byUser[conn.UserID] = append(r.byUser[conn.UserID], conn)
	for _, session := range conn.sessions() {
		r.bySession[session] = append(r.bySession[session], conn)
	}
}

// Unregister removes a connection from the registry and closes it.
//
// Removes the connection from both indexes (byGroup and byUser).
// Closes the connection (idempotent due to sync.Once).
// If the connection is not found, this is a no-op (idempotent).
//
// Should be called when a WebSocket connection closes to prevent memory leaks.
func (r *ConnectionRegistry) Unregister(conn *Connection) {
	r.remove(conn)

	// Close AFTER removing from the indexes, and without the lock: to close a
	// browser that takes no bytes takes seconds.
	if err := conn.Close(); err != nil {
		slog.Debug("connection close during unregister returned error",
			slog.Any("error", err),
			slog.String("group_id", conn.GroupID))
	}
}

// remove takes conn out of the indexes and stops its queue. Both happen under
// r.mu, so SubscribeConnectionToTopic cannot add a removed connection again.
func (r *ConnectionRegistry) remove(conn *Connection) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Remove from indexes FIRST so no new dispatches target this connection.
	// Then stop its queue.
	// DispatchChan is NOT closed — senders use the done channel to detect shutdown.
	// This avoids send-on-closed-channel panics in concurrent EnqueueDispatch calls.

	// Remove from byGroup index
	groupConns := r.byGroup[conn.GroupID]
	r.byGroup[conn.GroupID] = removeConnection(groupConns, conn)
	registered := len(r.byGroup[conn.GroupID]) < len(groupConns)
	if registered {
		r.workers.leave()
	}
	if registered && r.metrics != nil {
		r.metrics.ConnectionRemoved()
	}

	// Clean up empty slices to prevent memory leaks
	if len(r.byGroup[conn.GroupID]) == 0 {
		delete(r.byGroup, conn.GroupID)
		if registered && r.metrics != nil {
			r.metrics.GroupRemoved()
		}
	}

	// Remove from byUser index
	userConns := r.byUser[conn.UserID]
	r.byUser[conn.UserID] = removeConnection(userConns, conn)

	// Clean up empty slices
	if len(r.byUser[conn.UserID]) == 0 {
		delete(r.byUser, conn.UserID)
	}
	for _, session := range conn.sessions() {
		if r.bySession[session] = removeConnection(r.bySession[session], conn); len(r.bySession[session]) == 0 {
			delete(r.bySession, session)
		}
	}

	// Topics are many-to-many, so unlike byGroup/byUser there is no O(1)
	// reverse lookup — walk the connection's own subscription set instead.
	for topic := range conn.subscribedTopics {
		index := r.byTopic
		if isPatternTopic(topic) {
			index = r.byTopicPattern
		}
		index[topic] = removeConnection(index[topic], conn)
		if len(index[topic]) == 0 {
			delete(index, topic)
		}
	}
	conn.subscribedTopics = nil
	if conn.done != nil {
		conn.stop()
	}
}

// GetByGroup returns all connections for a session group.
//
// Returns a copy of the slice to prevent external modification.
// Returns empty slice if the group has no connections.
//
// Example: Get all tabs for an anonymous user:
//
//	connections := registry.GetByGroup("anon-abc123")
//	for _, conn := range connections {
//	    conn.Send(websocket.TextMessage, update)
//	}
func (r *ConnectionRegistry) GetByGroup(groupID string) []*Connection {
	r.mu.RLock()
	defer r.mu.RUnlock()

	conns := r.byGroup[groupID]
	if conns == nil {
		return []*Connection{}
	}

	// Return copy to prevent external modification
	result := make([]*Connection, len(conns))
	copy(result, conns)
	return result
}

// GetByGroupExcept returns all connections for a session group except the specified one.
//
// Used for automatic broadcasting to avoid sending duplicate updates to the connection
// that triggered the action (it receives update through normal response flow).
//
// Returns a copy of the slice to prevent external modification.
// Returns empty slice if the group has no other connections.
//
// Example: Broadcast to other tabs after state change:
//
//	otherConns := registry.GetByGroupExcept("anon-abc123", currentConn)
//	for _, conn := range otherConns {
//	    conn.Send(websocket.TextMessage, update)
//	}
func (r *ConnectionRegistry) GetByGroupExcept(groupID string, excludeConn *Connection) []*Connection {
	r.mu.RLock()
	defer r.mu.RUnlock()

	conns := r.byGroup[groupID]
	if conns == nil {
		return []*Connection{}
	}

	// Filter out the excluded connection. When excludeConn is nil (e.g., HTTP path),
	// all connections are returned since no registered connection is nil.
	result := make([]*Connection, 0, len(conns)-1)
	for _, conn := range conns {
		if conn != excludeConn {
			result = append(result, conn)
		}
	}
	return result
}

// isPatternTopic reports whether topic is a wildcard pattern (contains "*")
// rather than an exact topic, selecting which index it belongs in.
func isPatternTopic(topic string) bool {
	return strings.Contains(topic, "*")
}

// SubscribeConnectionToTopic adds conn to the registry index for topic.
//
// Exact topics (no "*") go in byTopic; wildcard patterns in byTopicPattern.
// Idempotent set semantics: a repeat subscribe is a no-op (the index slice
// holds conn at most once per topic) — membership, deliberately not a
// ref-count. conn.subscribedTopics is lazily allocated here.
//
// Liveness short-circuit: if conn is already shutting down, drop the subscribe
// silently (mirrors EnqueueDispatch). Unregister() closes conn.done
// *while holding r.mu*, so a closed done observed under this same
// lock means Unregister has run (or is committed) for conn — re-inserting here
// would resurrect a dead connection into byTopic/byTopicPattern that
// Unregister's topic-GC can never reclaim (the conn never Unregisters again).
// The subscription is re-established on WS reconnect via Mount, so silent-drop
// is the correct, lower-surprise policy (proposal Phase 1 decision).
//
// Returns true exactly on the per-connection 0→1 transition (this conn was not
// already subscribed and is now). Callers relaying to a cross-instance
// transport (Phase 2 Redis) act only on a true return so the instance-wide
// channel refcount is incremented exactly once per connection-topic — a
// liveness short-circuit or an idempotent repeat returns false.
func (r *ConnectionRegistry) SubscribeConnectionToTopic(conn *Connection, topic string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	select {
	case <-conn.done:
		return false // connection shutting down — see Liveness short-circuit above
	default:
	}

	if conn.subscribedTopics == nil {
		conn.subscribedTopics = make(map[string]struct{})
	}
	if _, already := conn.subscribedTopics[topic]; already {
		return false // idempotent: already subscribed
	}
	conn.subscribedTopics[topic] = struct{}{}

	index := r.byTopic
	if isPatternTopic(topic) {
		index = r.byTopicPattern
	}
	index[topic] = append(index[topic], conn)
	return true
}

// UnsubscribeConnectionFromTopic removes conn from the registry index for topic.
//
// No-op if conn was not subscribed to topic. Emptied index entries are deleted
// to prevent map-key leaks (same discipline as byGroup/byUser in Unregister).
//
// Returns true exactly on the per-connection 1→0 transition (this conn was
// subscribed and is now removed). Callers relaying to a cross-instance
// transport act only on a true return, pairing it one-to-one with the true
// returned by SubscribeConnectionToTopic so the instance-wide channel refcount
// stays balanced. A not-subscribed no-op returns false.
func (r *ConnectionRegistry) UnsubscribeConnectionFromTopic(conn *Connection, topic string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, subscribed := conn.subscribedTopics[topic]; !subscribed {
		return false
	}
	delete(conn.subscribedTopics, topic)

	index := r.byTopic
	if isPatternTopic(topic) {
		index = r.byTopicPattern
	}
	index[topic] = removeConnection(index[topic], conn)
	if len(index[topic]) == 0 {
		delete(index, topic)
	}
	return true
}

// SubscribedTopics returns a snapshot of the topics conn is currently
// subscribed to. Used by the cross-instance relay teardown on disconnect to
// release exactly the channels still held (any explicitly Unsubscribed earlier
// were already removed from the set and relay-released then). Safe to call
// before Unregister (which nils the set); the returned slice is a copy.
func (r *ConnectionRegistry) SubscribedTopics(conn *Connection) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if len(conn.subscribedTopics) == 0 {
		return nil
	}
	topics := make([]string, 0, len(conn.subscribedTopics))
	for topic := range conn.subscribedTopics {
		topics = append(topics, topic)
	}
	return topics
}

// GetByTopicExcept returns the deduped union of connections subscribed to a
// concrete (publishable, no-"*") topic, excluding excludeConn (the publisher).
//
// Union = byTopic[concrete] ∪ { conns in byTopicPattern[p] : match(p, concrete) },
// deduplicated by *Connection identity, returned as a defensive copy. The
// pattern scan is a linear O(P) pass over distinct patterns — there is no
// trie/radix index, by design (proposal §2 "Matcher").
//
// match is dependency-injected: the segment matcher lives in the root package,
// which internal/session cannot import without an import cycle, so it is passed
// in. nil is safe ONLY when no pattern subscribers are registered — a
// time-of-call property (a nil-passing caller is safe until the first pattern
// subscriber, then panics). Callers that may face pattern subscribers must
// always pass a non-nil matcher; passing nil with patterns present panics by
// design (a loud programmer error, never a silent exact-only degradation).
func (r *ConnectionRegistry) GetByTopicExcept(concrete string, excludeConn *Connection, match func(pattern, concrete string) bool) []*Connection {
	if isPatternTopic(concrete) {
		// concrete must be a publishable topic; a "*" here would silently
		// mis-resolve (pattern-keyed exact lookup + self-match against every
		// indexed pattern). Loud over silent-wrong, symmetric with the
		// nil-match guard below.
		panic("session: GetByTopicExcept concrete topic must not contain \"*\" (publish to exact topics only)")
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	if match == nil && len(r.byTopicPattern) > 0 {
		// Loud, diagnosable programmer error (vs. an opaque nil-func panic
		// inside the loop). Nil match is safe only with zero pattern
		// subscribers — see TestGetByTopicExcept_NilMatchSafeWhenNoPatterns.
		panic("session: GetByTopicExcept requires a non-nil match when pattern subscribers are indexed (callers must pass the segment matcher)")
	}

	seen := make(map[*Connection]struct{})
	result := make([]*Connection, 0, len(r.byTopic[concrete]))

	add := func(conns []*Connection) {
		for _, conn := range conns {
			if conn == excludeConn {
				continue
			}
			if _, dup := seen[conn]; dup {
				continue
			}
			seen[conn] = struct{}{}
			result = append(result, conn)
		}
	}

	add(r.byTopic[concrete])
	for pattern, conns := range r.byTopicPattern {
		if match(pattern, concrete) {
			add(conns)
		}
	}
	return result
}

// GetByUser returns all connections for a user.
//
// Returns a copy of the slice to prevent external modification.
// Returns empty slice if the user has no connections.
//
// For anonymous users (userID = ""), returns all anonymous connections.
//
// Example: Get all devices for authenticated user:
//
//	connections := registry.GetByUser("alice")
//	for _, conn := range connections {
//	    conn.Send(websocket.TextMessage, notification)
//	}
func (r *ConnectionRegistry) GetByUser(userID string) []*Connection {
	r.mu.RLock()
	defer r.mu.RUnlock()

	conns := r.byUser[userID]
	if conns == nil {
		return []*Connection{}
	}

	// Return copy to prevent external modification
	result := make([]*Connection, len(conns))
	copy(result, conns)
	return result
}

func (c *Connection) sessions() []string {
	if c.Shared == "" {
		return []string{c.Session}
	}
	return []string{c.Session, c.Shared}
}

// GetBySession returns the tabs of one browser.
func (r *ConnectionRegistry) GetBySession(session string) []*Connection {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.bySession[session])
}

// GetAll returns all active connections.
//
// Returns a copy of all connections from all groups.
// Useful for broadcasting to everyone.
//
// Example: Broadcast system announcement to all users:
//
//	connections := registry.GetAll()
//	for _, conn := range connections {
//	    conn.Send(websocket.TextMessage, announcement)
//	}
func (r *ConnectionRegistry) GetAll() []*Connection {
	r.mu.RLock()
	defer r.mu.RUnlock()

	// Pre-calculate total size to avoid multiple allocations
	total := 0
	for _, conns := range r.byGroup {
		total += len(conns)
	}

	result := make([]*Connection, 0, total)
	for _, conns := range r.byGroup {
		result = append(result, conns...)
	}
	return result
}

// Count returns the total number of active connections.
func (r *ConnectionRegistry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()

	count := 0
	for _, conns := range r.byGroup {
		count += len(conns)
	}
	return count
}

// GroupCount returns the number of session groups.
func (r *ConnectionRegistry) GroupCount() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byGroup)
}

// UserCount returns the number of unique users (including anonymous as one "user").
func (r *ConnectionRegistry) UserCount() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byUser)
}

// removeConnection removes a specific connection from a slice.
// Returns a new slice without the connection.
func removeConnection(conns []*Connection, target *Connection) []*Connection {
	result := make([]*Connection, 0, len(conns))
	for _, conn := range conns {
		if conn != target {
			result = append(result, conn)
		}
	}
	return result
}
