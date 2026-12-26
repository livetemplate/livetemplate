package livetemplate

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/pubsub"
)

// wsReadMessage carries data from the read goroutine to the event loop.
type wsReadMessage struct {
	data []byte
	err  error
	at   time.Time     // when the reader got it
	held time.Duration // how long the message before it waited for the loop
}

// hijackerHint names the one way stdlib middleware breaks a LiveTemplate
// handler: an upgrade takes over the raw connection, so it needs the writer to
// implement http.Hijacker, and middleware that wraps the writer (logging, gzip,
// status capture) hides Hijack unless it forwards the method. GET and POST keep
// rendering, so the symptom is "the page renders but never goes live" — and the
// upgrader's own error names Hijacker but not the middleware that caused it.
//
// It is attached whenever the writer is not hijackable, which need not be what
// the accompanying error reports: an upgrader may reject the handshake earlier
// (a disallowed Origin, say) and never reach the hijack. So the wording states
// the writer defect and its consequence rather than claiming to be the reported
// cause — it is a second failure the upgrade would have hit regardless.
const hijackerHint = "the http.ResponseWriter does not implement http.Hijacker, so this upgrade could not have " +
	"succeeded regardless of the error above: middleware in front of this handler is wrapping the writer without " +
	"forwarding Hijack — either forward it, or leave the writer unwrapped when livetemplate.WSIsUpgrade(r) is true"

// socket is one WebSocket of one page: open sets it up, read takes messages
// from the browser, loop runs them, and close ends it.
type socket struct {
	h               *liveHandler
	r               *http.Request // the upgrade request
	userID, groupID string

	conn           WSConn
	connection     *session.Connection // nil until the registry has it
	connSt         *connState
	page           *Page
	uploadRegistry uploadRegistry
	limit          *messageLimit      // nil without a limit
	messages       chan wsReadMessage // from read to loop

	// Only the reader uses these.
	pinged bool
	ponged time.Time // the last pong

	undo []func() // what close must do, in the sequence of open
}

func (h *liveHandler) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	if !h.enter() {
		http.Error(w, "Service is shutting down", http.StatusServiceUnavailable)
		return
	}
	defer h.shutdownWg.Done()

	s := &socket{h: h, r: r}
	defer s.close()
	_ = calledInRequest("connection", func() error {
		if s.open(w) {
			s.loop()
		}
		return nil
	})
}

// enter counts one more WebSocket for Shutdown to wait for. It returns false after
// Shutdown started.
func (h *liveHandler) enter() bool {
	h.shutdownMu.Lock()
	defer h.shutdownMu.Unlock()
	if h.isShutdown.Load() {
		return false
	}
	h.shutdownWg.Add(1)
	return true
}

// open makes the connection and sends the first tree. If it returns false, the
// socket cannot be used, and close still has to run.
func (s *socket) open(w http.ResponseWriter) bool {
	if !s.accept(w) || !s.upgrade(w) || !s.acquireSlot() {
		return false
	}
	typedState, isReconnect, ok := s.loadState()
	if !ok {
		return false
	}
	uploadDir := s.register(typedState)
	// Shutdown closes the connections in the registry. It did not see this one if it
	// looked before register, for example while the upgrade was slow.
	if s.h.isShutdown.Load() {
		_ = s.connection.Send(WSCloseMessage, shutdownMessage())
		return false
	}
	// The reader starts here, so that the browser also gets a pong while Mount runs.
	s.limit = s.h.newMessageLimit()
	s.messages = make(chan wsReadMessage, 1)
	s.ponged = time.Now()
	go s.read()
	s.atClose(func() { go s.drain() })
	s.subscribe()

	// Create connection state (messages are per-connection, not shared)
	s.connSt = &connState{
		state:       typedState,
		messages:    make(map[string]string),
		groupID:     s.groupID,
		uploadDir:   uploadDir,
		connectKind: ConnectKindNewConnect,
	}
	if isReconnect {
		s.connSt.connectKind = ConnectKindReconnect
	}
	s.h.takePendingMessages(s.groupID, s.connSt)

	lifecycleCtx, ok := s.mount()
	if !ok || !s.sendFirstTree() {
		return false
	}

	// Streams started in Mount begin once the first render reaches the client,
	// and all of this connection's streams end with its event loop.
	s.atClose(func() { stopStreams(s.connSt) })
	startStreams(s.connSt, s.connection, lifecycleCtx.pendingStreamOps())
	return true
}

// atClose makes close call f. The last f runs first.
func (s *socket) atClose(f func()) { s.undo = append(s.undo, f) }

// close undoes the steps of open that ran. Each step is a defer, so a panic in
// one of them does not stop the others.
func (s *socket) close() {
	for _, f := range s.undo {
		defer f()
	}
}

// accept finds the user and the session group of the request, and refuses the
// request if there is no space for one more connection.
func (s *socket) accept(w http.ResponseWriter) bool {
	var ok bool
	if s.userID, s.groupID, ok = s.h.identify(w, s.r); !ok {
		return false
	}

	// Check connection limits before upgrading
	if !s.h.limits.CanAccept(s.groupID) {
		stats := s.h.limits.Stats()
		slog.Warn("Connection rejected (at capacity)",
			slog.String("component", "live_handler"),
			slog.Int64("active", stats.ActiveConnections),
			slog.Int64("max", stats.MaxConnections),
			slog.String("group_id", s.groupID),
			slog.Int64("group_count", s.h.limits.GroupConnectionCount(s.groupID)),
			slog.Int64("max_per_group", stats.MaxPerGroup))
		http.Error(w, "Service at capacity, please try again later", http.StatusServiceUnavailable)
		return false
	}

	setCookieIfNew(w, s.r, s.userID, s.groupID, s.h.config.CookieMaxAge)
	return true
}

// upgrade answers the request with the handshake of the WebSocket.
func (s *socket) upgrade(w http.ResponseWriter) bool {
	// Upgrade to WebSocket after authentication and limit check succeeds.
	// An upgrader writes the handshake itself and leaves out w's headers, so
	// the cookies set on w go in by hand.
	var handshake http.Header
	if cookies := w.Header().Values("Set-Cookie"); len(cookies) > 0 {
		handshake = http.Header{"Set-Cookie": cookies}
	}
	var conn WSConn
	err := calledInRequest("WSUpgrader", func() (err error) {
		conn, err = s.h.config.Upgrader.Upgrade(w, s.r, handshake)
		return err
	})
	if isPanic(err) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return false
	}
	if err != nil {
		attrs := []any{
			slog.String("component", "live_handler"),
			slog.Any("error", err),
		}
		if _, ok := w.(http.Hijacker); !ok {
			attrs = append(attrs, slog.String("hint", hijackerHint))
		}
		slog.Error("WebSocket upgrade failed", attrs...)
		return false
	}
	s.conn = conn
	// Once the connection is registered, Unregister closes the socket, so
	// this closes it only on the paths that return before that (#586).
	s.atClose(func() {
		if s.connection != nil {
			return
		}
		if err := s.conn.Close(); err != nil {
			slog.Warn("WebSocket close error",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
		}
	})
	return true
}

// acquireSlot counts this connection. Another request can take the last slot
// after accept.
func (s *socket) acquireSlot() bool {
	// Acquire connection slot (increment counters)
	if err := s.h.limits.Acquire(s.groupID); err != nil {
		slog.Error("Failed to acquire connection slot",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		if writeErr := s.conn.WriteMessage(WSCloseMessage, WSFormatCloseMessage(WSCloseServiceRestart, "Service at capacity")); writeErr != nil {
			slog.Warn("Failed to send close message",
				slog.String("component", "live_handler"),
				slog.Any("error", writeErr))
		}
		return false
	}
	s.atClose(func() { s.h.limits.Release(s.groupID) })

	slog.Info("Client connected",
		slog.String("component", "live_handler"),
		slog.String("user_id", s.userID),
		slog.String("group_id", s.groupID),
		slog.String("remote_addr", s.r.RemoteAddr),
		slog.Int64("active_connections", s.h.limits.ActiveConnections()))
	return true
}

// loadState gives the data that the page starts from. isReconnect is true if
// the session group has stored fields.
func (s *socket) loadState() (typedState interface{}, isReconnect, ok bool) {
	// Get or create state for this session group.
	// If persist fields exist, try to restore them from SessionStore.
	// Otherwise, always start with a fresh clone (ephemeral).
	restored, ok, err := s.h.restorePersistedState(s.r.Context(), s.groupID)
	if err != nil { // a fresh page would write its empty fields over the stored ones
		return nil, false, false
	}
	if ok {
		return restored, true, true
	}
	typedState, err = s.h.cloneStateTyped()
	if err != nil {
		if !isPanic(err) {
			slog.Error("Failed to clone state",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
		}
		return nil, false, false
	}
	if s.h.persistable == nil {
		slog.Debug("Using fresh state (no persist fields)",
			slog.String("component", "live_handler"),
			slog.String("group_id", s.groupID))
	} else {
		slog.Info("Created new session group",
			slog.String("component", "live_handler"),
			slog.String("group_id", s.groupID))
	}
	return typedState, false, true
}

// register makes the connection known to the handler, with a page and a folder
// for its uploads.
func (s *socket) register(typedState interface{}) (uploadDir string) {
	// Initialize upload registry for this connection
	s.uploadRegistry = s.h.newUploadRegistry()
	s.page = s.h.config.Template.NewPage()
	s.page.uploads = s.uploadRegistry
	s.h.limitMessages(s.conn, s.uploadRegistry)

	// Create Connection and register in registry
	// A deep copy, so a ConnectRequest that an app keeps after the
	// connection closes shares nothing with the server's request.
	upgrade := s.r.Clone(context.Background())
	upgrade.Body = http.NoBody
	connection := &session.Connection{
		Conn:    s.conn,
		GroupID: s.groupID,
		UserID:  s.userID,
		Page:    s.page,
		State:   typedState, // typed state for peer-fan-out
		Uploads: s.uploadRegistry,
		Request: upgrade,
		Serial:  lastConnection.Add(1),
	}

	s.h.registry.Register(connection, s.h.config.wsBufferSize)
	s.connection = connection
	s.atClose(func() {
		s.h.registry.Unregister(s.connection)
		if s.h.config.Template.config.Inspect != nil {
			s.h.config.Template.config.Inspect.Gone(socketName(s.connection.Serial))
		}
		// Logged after Unregister, so the count leaves this connection out (#585).
		slog.Info("Client disconnected",
			slog.String("component", "live_handler"),
			slog.String("user_id", s.userID),
			slog.String("group_id", s.groupID),
			slog.Int("remaining_connections", s.h.registry.Count()))
	})
	// Added after the Unregister step so that close runs this first, while
	// conn.subscribedTopics is still live (Unregister nils it). Balances the
	// cross-instance topic SUBSCRIBEs relayed during this connection's life.
	s.atClose(func() { s.h.releaseRelayedTopics(s.connection) })
	// A signed-in connection listens on its user topic's channel for Close
	// from other instances, without a topic subscription: Publish to that
	// topic still reaches only pages that subscribed (#588).
	if s.userID != "" {
		s.atClose(s.h.holdTopicChannel(UserTopic(s.userID)))
	}
	// The uploads of a connection have their own folder, so that no other tab
	// or page removes them.
	uploadDir = rand.Text()
	s.atClose(func() {
		removeKeptUploads(s.uploadRegistry, false)
		removeUploadFolder(s.h.tempFileManager, uploadDir)
	})
	slog.Debug("Registered connection",
		slog.String("component", "live_handler"),
		slog.Int("total_connections", s.h.registry.Count()),
		slog.Int("total_groups", s.h.registry.GroupCount()))
	return uploadDir
}

// subscribe takes the actions that other instances send to this session group
// and this user.
func (s *socket) subscribe() {
	// Subscribe to scoped pub/sub channels for cross-instance broadcasting.
	// Subscribers retry internally; errors here mean retries were exhausted.
	//
	// The broadcaster counts the connections of each channel, so each successful
	// subscribe has one unsubscribe.
	if gas, ok := s.h.config.PubSubBroadcaster.(pubsub.GroupActionSubscriber); ok {
		if err := called(pubSubCall, func() error { return gas.SubscribeToGroupAction(s.groupID) }); isPanic(err) {
			// It is in the log.
		} else if err != nil {
			slog.Error("Failed to subscribe to group action channel",
				slog.String("component", "live_handler"),
				slog.String("group_id", s.groupID),
				slog.Any("error", err))
		} else {
			s.atClose(func() {
				if err := called(pubSubCall, func() error { return gas.UnsubscribeFromGroupAction(s.groupID) }); err != nil && !isPanic(err) {
					slog.Warn("Failed to unsubscribe from group action channel",
						slog.String("component", "live_handler"),
						slog.String("group_id", s.groupID),
						slog.Any("error", err))
				}
			})
		}
	}
	if ds, ok := s.h.config.PubSubBroadcaster.(pubsub.DynamicSubscriber); ok && s.userID != "" {
		if err := called(pubSubCall, func() error { return ds.SubscribeToServerAction(s.userID) }); isPanic(err) {
			// It is in the log.
		} else if err != nil {
			slog.Error("Failed to subscribe to server action channel",
				slog.String("component", "live_handler"),
				slog.String("user_id", s.userID),
				slog.Any("error", err))
		} else {
			s.atClose(func() {
				if err := called(pubSubCall, func() error { return ds.UnsubscribeFromServerAction(s.userID) }); err != nil && !isPanic(err) {
					slog.Warn("Failed to unsubscribe from server action channel",
						slog.String("component", "live_handler"),
						slog.String("user_id", s.userID),
						slog.Any("error", err))
				}
			})
		}
	}
}

// mount runs Mount and OnConnect. It returns their context, which has the
// streams to start.
func (s *socket) mount() (*Context, bool) {
	ctx := s.r.Context()
	// This context ends when the handler returns, after the loop (#303). So work that
	// Mount starts in a goroutine ends with the connection. Mount itself does not see
	// that the browser is gone, because net/http no longer reads the connection.
	wsQueryData := send.QueryParamsToData(s.r)
	s.connSt.mountData = wsQueryData
	lifecycleCtx := NewContext(ctx, "", wsQueryData).withConnectRequest(s.connection.Request)
	lifecycleCtx = lifecycleCtx.WithUserID(s.userID)
	lifecycleCtx = lifecycleCtx.WithGroupID(s.groupID)
	lifecycleCtx = lifecycleCtx.WithTopicSubscriber(s.h.topicSubscriberFor(s.connection, s.r))
	lifecycleCtx = lifecycleCtx.WithFlashSetter(s.connSt)
	lifecycleCtx = lifecycleCtx.WithSession(newLocalSession(s.h, s.groupID))
	lifecycleCtx = lifecycleCtx.WithConnectKind(s.connSt.connectKind)

	// Call Mount on every WebSocket connect (new session AND reconnect).
	// Mount() refreshes state from the database, ensuring actions always
	// work with fresh data. Keep Mount cheap — it runs on every connect.
	newState, err := callMount(s.h.config.Controller, s.connSt.state, lifecycleCtx)
	if err != nil {
		// Non-TopicForbidden Mount error: genuine server fault → log and close
		// (close unregisters the connection, which closes the WS).
		var tfe *TopicForbiddenError
		if !errors.As(err, &tfe) {
			s.h.metrics.ErrorEncountered()
			if !isPanic(err) {
				slog.Error("Mount failed",
					slog.String("component", "live_handler"),
					slog.Any("error", err))
			}
			return nil, false
		}
		// ACL-denied ctx.Subscribe in WS-connect Mount: expected access-control
		// outcome, not a server fault. Emit the envelope so the TS client
		// surfaces it as lvt:error, then keep the connection open — closing
		// trips the client's auto-reconnect into a re-Mount → re-deny → storm
		// (V14 / phase-4.md). Fall through with the controller's returned
		// newState: for the canonical `return s, err`, that is the pre-Subscribe
		// state and is correct; if the controller mutates `s` before the denied
		// Subscribe, that partially-modified state is silently adopted (no
		// rollback, consistent with Go error-handling conventions — callers
		// who need a clean rollback must not mutate before a may-deny Subscribe).
		s.h.sendTopicForbiddenEnvelope(s.connection, tfe.Topic)
		if !isPanic(err) {
			slog.Warn("Mount Subscribe denied by topic ACL; surfaced to client, connection kept open",
				slog.String("component", "live_handler"),
				slog.String("event", "topic_acl_denied_keep_open"),
				slog.String("topic", tfe.Topic),
				slog.Any("error", err))
		}
	}
	s.connSt.state = newState
	s.h.persistState(ctx, s.groupID, s.connSt.state)

	// Call OnConnect lifecycle method
	newState, err = callOnConnect(s.h.config.Controller, s.connSt.state, lifecycleCtx)
	if err != nil {
		if !isPanic(err) {
			slog.Warn("OnConnect failed",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
		}
		// Continue anyway - OnConnect errors are non-fatal
	} else {
		s.connSt.state = newState
	}

	// Drain ctx.Publish issued from Mount/OnConnect (post-persistState, so a
	// reconciler re-reading shared state sees committed data). Per the spec
	// (§"Publish on the GET-phase Mount is not a no-op"), Publish in Mount IS
	// processed and fans out on every connect/load — the documented footgun
	// callers guard with ctx.IsInitialMount() / ctx.IsReconnect().
	s.h.processTopicPublishes(s.connection, lifecycleCtx.pendingTopicPublishes())

	if dropped := lifecycleCtx.pendingAsyncOps(); len(dropped) > 0 {
		slog.Warn("Async() calls in Mount/OnConnect are ignored (Async is only supported inside action handlers)",
			slog.String("component", "live_handler"),
			slog.Int("dropped", len(dropped)))
	}

	// Schedule OnDisconnect call when WebSocket closes
	s.atClose(func() { callOnDisconnect(s.h.config.Controller) })
	return lifecycleCtx, true
}

// sendFirstTree sends the full page.
func (s *socket) sendFirstTree() bool {
	// Send initial tree
	tr := newTrace(s.h.config.Template, "websocket", "First tree").on(s.connection.Serial)
	responseBytes, err := s.page.update(s.connSt.state, s.connSt.getMessages(), send.Cause{Reply: &ResponseMetadata{
		Success:      !s.connSt.hasErrors(),
		Errors:       s.connSt.getErrorsOnly(),
		Capabilities: s.h.config.Capabilities,
		Attributes:   s.h.config.Template.attributeCensus,
	}}, tr)
	if err != nil {
		tr.finish()
		slog.Error("Failed to generate initial tree",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return false
	}

	s.h.dropHTTPPage(s.groupID) // from an earlier time without a socket
	err = tr.send(responseBytes, func(msg []byte) error { return writeUpdateWebSocket(s.connection, msg) })
	tr.finish()
	if err != nil {
		slog.Error("Failed to send initial tree",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return false
	}
	return true
}

// messageLimit is a token bucket for the messages of one browser (prevents DoS
// attacks). While the reader waits for the loop, the network holds the messages,
// and nobody knows when the browser sent them. In this time the bucket fills above
// burst, so a slow action causes no refusal at a permitted speed. Since the last
// pause of one second, at most burst plus the messages of the permitted rate pass.
type messageLimit struct {
	perSecond, burst, tokens float64
	last                     time.Time // when the message before came
}

// newMessageLimit returns nil if the app set no limit.
func (h *liveHandler) newMessageLimit() *messageLimit {
	config := h.config.Template.config
	if config.MessageRateLimit <= 0 {
		return nil
	}
	burst := float64(max(config.MessageRateBurst, 1))
	return &messageLimit{perSecond: config.MessageRateLimit, burst: burst, tokens: burst, last: time.Now()}
}

// came fills the bucket for the time since the message before. After one second in
// which the reader got nothing, the network holds no message, and what is above
// burst goes away.
func (l *messageLimit) came(m wsReadMessage) {
	reading := m.at.Sub(l.last) - m.held
	l.last = m.at
	l.tokens += m.held.Seconds() * l.perSecond
	full := l.burst
	if reading < time.Second {
		full = max(full, l.tokens)
	}
	l.tokens = min(full, l.tokens+reading.Seconds()*l.perSecond)
}

func (l *messageLimit) allow() bool {
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

// read answers the pings of the browser and gives each other message to the loop,
// until the connection ends. It never waits for the browser to take a message.
func (s *socket) read() {
	defer close(s.messages)
	var held time.Duration
	for {
		_, data, err := s.conn.ReadMessage()
		if err == nil && s.ping(data) {
			continue
		}
		m := wsReadMessage{data: data, err: err, at: time.Now(), held: held}
		s.pass(m)
		if err != nil {
			return
		}
		held = time.Since(m.at)
	}
}

// maxPing is the size of the largest ping that does not count for the rate limit.
// The one of the client has 40 bytes.
const maxPing = 256

var pingName = []byte(actionPing)

// ping answers a ping, and reports whether data is one.
func (s *socket) ping(data []byte) bool {
	if len(data) > maxPing || !bytes.Contains(data, pingName) {
		return false
	}
	msg, err := parseActionFromWebSocket(data)
	if err != nil || msg.Action != actionPing {
		return false
	}
	if !s.pinged {
		s.pinged = true
		warnOfWire(msg.Data["wire"])
	}
	s.pong()
	return true
}

func (s *socket) pong() {
	s.connection.Pong()
	s.ponged = time.Now()
}

// pass gives a message to the loop. While it waits for room, it cannot read a ping,
// so it sends a pong one second after the last one. It counts from the last pong and
// not from the start of the wait, because many short waits can follow each other.
func (s *socket) pass(m wsReadMessage) {
	select {
	case s.messages <- m:
		return
	default:
	}
	for {
		var next <-chan time.Time
		if m.err == nil {
			next = time.After(time.Until(s.ponged.Add(time.Second)))
		}
		select {
		case s.messages <- m:
			return
		case <-next:
			s.pong()
		}
	}
}

// drain lets the reader end if the loop takes no more messages.
func (s *socket) drain() {
	for range s.messages {
	}
}

// loop runs the messages of the browser and the actions of the server, one at a
// time, until the connection ends. Only this goroutine changes the state, so it
// needs no lock.
//
// While it runs one, one message of the browser waits in s.messages and one in the
// reader, and the network holds the rest. A longer queue makes nothing faster, and
// it lets a browser fill the memory of the server.
func (s *socket) loop() {
	var reserve stackReserve
	reserve.touch()

	for {
		select {
		case m, ok := <-s.messages:
			if !ok {
				return
			}
			if m.err != nil {
				if WSIsUnexpectedCloseError(m.err, WSCloseGoingAway, WSCloseAbnormalClosure) {
					slog.Warn("WebSocket error",
						slog.String("component", "live_handler"),
						slog.Any("error", m.err))
				}
				return
			}
			if s.connection.ClosedByApp.Load() {
				return
			}
			if s.limit != nil {
				s.limit.came(m)
			}
			goOn := true
			if s.survives(func() { goOn = s.message(m.data) }) {
				s.refuse(m.data, errPanicked.Error())
			}
			if !goOn {
				return
			}

		case req := <-s.connection.DispatchChan:
			s.survives(func() {
				if req.Kind == session.KindAsyncCompletion {
					s.h.handleAsyncCompletion(s.connSt, s.connection, req)
					return
				}
				s.h.handleDispatchedAction(s.connSt, s.connection, req, s.userID, s.r)
			})
		}
	}
}

// survives runs one message, and keeps the connection after a fault of core. Core then
// does not know what the browser shows, so the next update has the full page. It reports
// whether there was a fault.
func (s *socket) survives(run func()) bool {
	err := called("message", func() error { run(); return nil })
	if err != nil {
		s.page.forget()
	}
	return err != nil
}

// refuse answers a message that core does not run, and leaves the page as it is.
func (s *socket) refuse(data []byte, reason string) {
	if response := upload.RefuseUploadStart(data, reason); response != nil {
		_ = replyUploadStart(s.connection, response)
		return
	}
	action, n := send.ReadActionHead(data)
	_ = writeRefusal(s.connection, action, "_general", reason, n, nil)
}

// stackReserve keeps the stack of a waiting loop at 8 KB. The garbage collector
// halves a stack that uses less than a quarter of its space, and the next update
// then has to grow it again. With 1,000 viewers, updates took 25% more time.
type stackReserve [3 << 10]byte

//go:noinline
func (r *stackReserve) touch() { r[0] = 1 }

// message runs one message of the browser. It returns false when the connection must
// end.
func (s *socket) message(data []byte) bool {
	if s.h.config.Template.config.Inspect != nil && s.h.answers(socketName(s.connection.Serial), data) {
		return true
	}

	// Rate limiting check. The messages of an upload that the server
	// accepted do not count: a dropped one would cut the file short.
	if s.limit != nil && !takeUploadMessage(data, s.uploadRegistry) && !s.limit.allow() {
		if s.h.refuseUploadStart(data, tooManyRequests, s.connSt, s.uploadRegistry, s.connection) {
			return true
		}
		action, n := send.ReadActionHead(data)
		if action != actionFull { // for this one the client asks again, and no form waits
			action = ""
		}
		_ = writeRefusal(s.connection, action, "_rate_limit", tooManyRequests, n, nil)
		return true
	}

	// Parse message
	msg, err := parseActionFromWebSocket(data)
	if err != nil {
		slog.Warn("Failed to parse message",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		s.h.refuseUploadStart(data, cannotTakeUpload, s.connSt, s.uploadRegistry, s.connection)
		return true
	}

	if msg.Action == actionPing { // a large one, see maxPing
		s.connection.Pong()
		return true
	}

	if msg.Action == actionFull {
		s.sendFullPage()
		return true
	}

	// Check if this is an upload-related action
	uploadHandled, err := s.h.handleUploadAction(s.r.Context(), data, msg, s.connSt, s.uploadRegistry, s.connection)
	if isPanic(err) {
		return true
	}
	if err != nil {
		slog.Warn("Upload action error",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return true
	}
	if uploadHandled {
		return true
	}

	return s.act(msg, data)
}

// sendFullPage answers a browser that asks for the full page.
func (s *socket) sendFullPage() {
	s.page.forget()
	s.h.dropHTTPPage(s.groupID)
	tr := newTrace(s.h.config.Template, "websocket", "Full page").on(s.connection.Serial)
	if err := s.h.sendTraced(s.connection, s.connection.Reply, s.connSt.state, s.connSt.getMessages(), send.Cause{Reply: s.connSt.reply(actionFull)}, tr); err != nil {
		slog.Error("Failed to send the full page",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
	}
}

// act runs an action or a link to the same page, and replies with the changes.
// It returns false when the reply cannot go out. If the browser is gone, it returns
// true: the clicks that core already has still run, and the reader then ends the loop.
func (s *socket) act(msg message, data []byte) bool {
	// Route forms without explicit action to the conventional Submit() method.
	applyDefaultAction(&msg)
	tr := newTrace(s.h.config.Template, "websocket", "").on(s.connection.Serial).asks(msg, data, len(data))

	// Clear previous errors
	s.connSt.clearErrors()

	actionCtx, own := s.actionContext(msg)

	// actionNavigate re-runs Mount with msg.Data as query params. Rebind
	// actionCtx itself (not a discarded copy) so ctx.Publish calls in
	// Mount land on the context that processTopicPublishes reads.
	var newState interface{}
	var actionErr error
	ts := s.h.beginTabSync(s.connSt, connectPath(s.connection), s.connection)
	if msg.Action == actionNavigate {
		actionCtx, newState, actionErr = s.h.remount(s.connSt, actionCtx, msg.Data, "navigate")
	} else {
		newState, actionErr = s.h.dispatchFromClient(s.connSt.state, actionCtx)
	}
	own.ended()
	if actionErr != nil {
		s.connSt.setErrors(actionErrors(actionErr))
	} else {
		s.connSt.state = newState
	}

	if actionErr == nil {
		ts.persist(s.r.Context())
		s.connection.State = s.connSt.state
		s.h.processTopicPublishes(s.connection, actionCtx.pendingTopicPublishes())
	}

	// Set .lvt.Pending for this render: true when the action registered Async work.
	s.page.pending = len(actionCtx.pendingAsync) > 0

	// Generate tree update
	if err := s.h.sendTraced(s.connection, s.connection.Reply, s.connSt.state, s.connSt.getMessages(), send.Cause{Reply: s.connSt.reply(msg.Action), Answers: msg.N, Reset: actionCtx.fieldResets().take()}, tr); err != nil && !errors.Is(err, session.ErrConnectionClosed) {
		slog.Error("WebSocket write failed",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return false
	}

	// Spawn async continuations after render #1 reaches the client.
	for _, cont := range actionCtx.pendingAsyncOps() {
		spawnAsyncWork(s.connection, cont, msg.N)
	}
	startStreams(s.connSt, s.connection, actionCtx.pendingStreamOps())
	return true
}

// actionContext creates the Context for action dispatch.
func (s *socket) actionContext(msg message) (*Context, *localSession) {
	// Note: Query params from initial WS connection are NOT included here.
	// They're already available in Mount/OnConnect via wsQueryData.
	// WebSocket actions use only msg.Data from the client message.
	actionCtx := NewContext(s.r.Context(), msg.Action, msg.Data).withConnectRequest(s.connection.Request)
	actionCtx = actionCtx.withSubmitter(msg.Submitter)
	actionCtx = actionCtx.WithUserID(s.userID)
	actionCtx = actionCtx.WithGroupID(s.groupID)
	actionCtx = actionCtx.WithTopicSubscriber(s.h.topicSubscriberFor(s.connection, s.r))
	actionCtx = actionCtx.WithUploads(s.uploadRegistry)
	actionCtx = actionCtx.WithFlashSetter(s.connSt)
	own := newCallerSession(s.h, s.connection, msg.N)
	actionCtx = actionCtx.WithSession(own)
	if schema := s.h.config.Template.formSchema; schema != nil {
		actionCtx = actionCtx.WithFormSchema(schema)
	}
	return actionCtx, own
}
