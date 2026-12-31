package livetemplate

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	mathrand "math/rand/v2"
	"net/http"
	"runtime/pprof"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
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

// socket is one WebSocket of one page: open sets it up, read takes messages from the
// browser, loop runs them, and close ends it. The handler of net/http does open and read.
// Workers do the rest, so a page that waits needs no other goroutine.
type socket struct {
	h               *liveHandler
	r               *http.Request // the upgrade request
	token           pageToken     // what r said about the page
	userID, groupID string

	conn           WSConn
	connection     *session.Connection // nil until the registry has it
	connSt         *connState
	page           *Page
	uploadRegistry uploadRegistry
	folders        []*uploadFolder // of the actions that came over HTTP, see keepFiles
	live           livePage
	postedCtx      context.Context    // ends with the connection, nil before the first of these actions
	limit          *messageLimit      // nil without a limit
	messages       chan wsReadMessage // from read to loop
	isLeaving      atomic.Bool        // the browser closed the WebSocket, see tabLeft
	over           chan struct{}      // closed when loop takes no more messages
	ended          sync.WaitGroup     // done after close
	started        bool               // only for turn
	opened         time.Time          // before open read the store
	life           *sessionLife       // of the time opened
	subscribed     chan struct{}      // closed after subscribe
	subscribedAt   time.Time          // zero without a broadcaster
	isOld          bool               // the session ended after the page began
	looked         time.Time          // for a sign-out, before the answer of the store

	// Only the reader uses these.
	pinged bool
	ponged time.Time // the last pong
	// The last ping said that the user does not see the page.
	hidden atomic.Bool

	undo []func() // what close must do, in the sequence of open
}

// handleWebSocket returns after the end of the connection. So the values of the request and
// what middleware and a router do around the handler are right for each action.
func (h *liveHandler) handleWebSocket(w http.ResponseWriter, r *http.Request, token pageToken) {
	if !h.enter() {
		http.Error(w, "Service is shutting down", http.StatusServiceUnavailable)
		return
	}

	s := &socket{h: h, r: r, token: token}
	reads := false
	defer func() {
		if !reads {
			s.end()
		}
	}()
	_ = calledInRequest("connection", func() error {
		reads = s.open(w)
		return nil
	})
	if reads {
		s.ended.Add(1)
		defer s.ended.Wait()
		s.connection.FirstTurn()
		s.read()
	}
}

// turn does the work of an open connection until it has no more messages. Only one worker
// at a time calls it.
func (s *socket) turn() {
	// Middleware can give the goroutine of a request labels for the profiler. The next turn
	// of this worker is maybe for a different user.
	pprof.SetGoroutineLabels(s.r.Context())
	defer pprof.SetGoroutineLabels(context.Background())
	over := true
	defer func() { // also if a method ends its goroutine
		if over {
			defer s.ended.Done()
			_ = called("connection", func() error { s.end(); return nil }) // net/http does not catch a panic here
		}
	}()
	_ = called("connection", func() error {
		if !s.started {
			s.started = true
			if !s.start() {
				return nil
			}
		}
		over = !s.loop()
		return nil
	})
	if !over {
		s.connection.WriteOwed()
	}
}

func (s *socket) end() {
	defer s.h.shutdownWg.Done()
	s.close()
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

// open makes the connection. If it returns false, the socket cannot be used, and close
// still has to run.
func (s *socket) open(w http.ResponseWriter) bool {
	if !s.accept(w) {
		return false
	}
	s.opened, s.life = time.Now(), s.h.life(s.groupID)
	if !s.upgrade(w) || !s.acquireSlot() {
		return false
	}
	s.subscribe()
	pageName := s.h.pageName(s.r, s.token)
	typedState, known, restored, ok := s.loadState(s.r.Context(), pageName)
	if !ok {
		return false
	}
	s.token = s.token.opened()
	pageName = cmp.Or(known.id, pageName) // without a token, the address can be a different one
	uploadDir := s.register(typedState, pageName)
	// Shutdown closes the connections in the registry. It did not see this one if it
	// looked before register, for example while the upgrade was slow.
	if s.h.isShutdown.Load() {
		sayShutdown(s.connection)
		return false
	}
	s.limit = s.h.newMessageLimit()
	s.messages = make(chan wsReadMessage, 1)
	s.ponged = time.Now()
	s.over = make(chan struct{})
	s.atClose(func() { close(s.over) })

	// Create connection state (messages are per-connection, not shared)
	s.connSt = &connState{
		state:       typedState,
		messages:    make(map[string]string),
		groupID:     s.groupID,
		uploadDir:   uploadDir,
		connectKind: kindOfConnect(restored),
		pageName:    pageName,
		known:       known,
		values:      s.connection.Values,
		reads:       pageReads{conn: s.connection},
		topics:      pageTopics{conn: s.connection},
		opened:      &openRequest{r: s.r},
		ended:       s.token.hasEnded,
		token:       s.token,
	}
	s.looked = s.opened
	if !s.connSt.isProven(s.h) {
		s.looked = time.Now()
		s.isOld, _ = s.h.isOld(s.r.Context(), s.token.began)
	}
	s.connSt.life.Store(s.life)
	s.atClose(s.connSt.reads.close)
	// The copy for ConnectRequest must exist before the handler returns.
	s.atClose(func() { s.connSt.opened.get() })
	s.h.takePendingMessages(browserKey{s.groupID, s.userID}, s.connSt)
	s.connSt.loop = s
	s.live = s.h.livePage(s.connSt, s.uploadRegistry, s.connection, s.r)
	return true
}

// start runs Mount and sends the first tree. The reader runs beside it, so the browser
// gets a pong while Mount runs. If it returns false, the connection must end.
func (s *socket) start() bool {
	<-s.subscribed
	// From here on, a sign-out finds this connection. open looked if there was one before. In the
	// meantime, only the message of a different server can get lost, see endMessageDelay.
	if s.subscribedAt.Sub(s.looked) >= endMessageDelay {
		s.isOld, _ = s.h.isOld(s.r.Context(), s.token.began)
	}
	if s.isOld || isOver(&s.connSt.life) {
		closeEnded(s.connection)
		for range s.messages { //nolint:revive // the network can drop the close code if nobody reads
		}
		return false
	}
	s.connSt.begin(s.h, s.opened)
	var end *sessionEnd
	defer s.h.closeTabs(&end, s.groupID, s.connection)
	lifecycleCtx, ok := s.mount(&end)
	if !ok {
		return false
	}
	s.takeLeft()
	ofConnect := lifecycleCtx.pendingAsyncOps()
	s.page.working = len(ofConnect)
	s.page.pending = s.page.isLoading()
	if !s.sendFirstTree() {
		return false
	}

	// Streams and work of Mount begin once the first render reaches the client,
	// and all of this connection's streams end with its event loop.
	lifecycleCtx.shared.ended.Store(true)
	s.live.startMountWork()
	s.page.mount.first = true // see settle
	for _, work := range ofConnect {
		spawnAsyncWork(s.connSt.asyncContext(), s.connection, work, 0)
	}
	s.atClose(func() { stopStreams(s.connSt) })
	startStreams(s.connSt, s.connection, lifecycleCtx.pendingStreamOps(), 0, false)
	s.live.loadAgain()
	s.h.tabOpened(s.connection)
	return true
}

// atClose makes close call f. The last f runs first.
func (s *socket) atClose(f func()) { s.undo = append(s.undo, f) }

// close undoes the steps of open and start that ran. Each step is a defer, so a panic in
// one of them does not stop the others.
func (s *socket) close() {
	if s.connection != nil {
		// First, because OnDisconnect can be slow, and an action over HTTP can wait for the loop.
		s.connection.Leave()
	}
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
	if _, err := s.r.Cookie(flashCookieName); err == nil && s.token.isWaiting {
		clearFlashCookie(w) // the page load left it for a browser without JavaScript
	}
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

// kindOfConnect is the kind of the Mount of a WebSocket.
func kindOfConnect(restored bool) ConnectKind {
	if restored {
		return ConnectKindReconnect
	}
	return ConnectKindNewConnect
}

// loadState gives the data that the page starts from. restored is true if the page has
// stored fields in this session group.
func (s *socket) loadState(ctx context.Context, pageName string) (typedState interface{}, known knownFields, restored, ok bool) {
	// Get or create state for this session group.
	// If persist fields exist, try to restore them from SessionStore.
	// Otherwise, always start with a fresh clone (ephemeral).
	reader := readByLive
	if s.token.name != "" {
		reader = readByPage
	}
	typedState, known, ok, err := s.h.loadPage(ctx, s.groupID, pageName, "", reader)
	if err != nil {
		return nil, known, false, false
	}
	if ok {
		return typedState, known, true, true
	}
	typedState, err = s.h.freshState(s.groupID, &known)
	if err != nil {
		return nil, known, false, false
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
	return typedState, known, false, true
}

// register makes the connection known to the handler, with a page and a folder
// for its uploads.
func (s *socket) register(typedState interface{}, pageName string) (uploadDir string) {
	// Initialize upload registry for this connection
	s.uploadRegistry = s.h.newUploadRegistry()
	s.page = s.h.config.Template.NewPage()
	s.page.uploads = s.uploadRegistry
	s.h.limitMessages(s.conn, s.uploadRegistry)

	// Create Connection and register in registry
	connection := &session.Connection{
		Conn:    s.conn,
		GroupID: s.groupID,
		UserID:  s.userID,
		Page:    s.page,
		State:   typedState, // typed state for peer-fan-out
		Uploads: s.uploadRegistry,
		Path:    s.r.URL.Path,
		Cookies: slices.Clone(s.r.Header["Cookie"]),
		Values:  context.WithoutCancel(s.r.Context()),

		PageName: pageName,
		PageID:   s.token.id,
		Serial:   lastConnection.Add(1),
		Turn:     s.turn,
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
	s.atClose(func() { s.h.tabLeft(s.connection, !s.isLeaving.Load()) })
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
		removeKeptUploads(s.uploadRegistry, true)
		removeUploadFolder(s.h.tempFileManager, uploadDir)
		for _, f := range s.folders {
			removeUploadFolder(f.files, f.name)
		}
	})
	slog.Debug("Registered connection",
		slog.String("component", "live_handler"),
		slog.Int("total_connections", s.h.registry.Count()),
		slog.Int("total_groups", s.h.registry.GroupCount()))
	return uploadDir
}

// subscribe takes the actions that other instances send to this session group
// and this user.
//
// It does not wait, because open reads the store in the meantime. A message that comes before
// register ends the life of the session, and start looks at it.
func (s *socket) subscribe() {
	s.subscribed = make(chan struct{})
	if s.h.config.PubSubBroadcaster == nil {
		close(s.subscribed)
		return
	}
	var undo []func()
	s.atClose(func() {
		<-s.subscribed
		for _, f := range undo {
			defer f()
		}
	})
	go func() {
		defer close(s.subscribed)
		undo = s.subscribeAll()
		s.subscribedAt = time.Now()
	}()
}

func (s *socket) subscribeAll() (undo []func()) {
	// Subscribe to scoped pub/sub channels for cross-instance broadcasting.
	// Subscribers retry internally; errors here mean retries were exhausted.
	//
	// The broadcaster counts the connections of each channel, so each successful
	// subscribe has one unsubscribe.
	if gas, ok := s.h.config.PubSubBroadcaster.(pubsub.GroupActionSubscriber); ok {
		undo = subscribeTo(undo, "group action channel", slog.String("group_id", s.groupID), gas.SubscribeToGroupAction, gas.UnsubscribeFromGroupAction)
	}
	if ds, ok := s.h.config.PubSubBroadcaster.(pubsub.DynamicSubscriber); ok && s.userID != "" {
		undo = subscribeTo(undo, "server action channel", slog.String("user_id", s.userID), ds.SubscribeToServerAction, ds.UnsubscribeFromServerAction)
	}
	return undo
}

// subscribeTo subscribes, and adds to undo what ends it.
func subscribeTo(undo []func(), channel string, id slog.Attr, start, end func(id string) error) []func() {
	if err := called(pubSubCall, func() error { return start(id.Value.String()) }); err != nil {
		logFailed(slog.LevelError, "Failed to subscribe to "+channel, err, id)
		return undo
	}
	return append(undo, func() {
		logFailed(slog.LevelWarn, "Failed to unsubscribe from "+channel, called(pubSubCall, func() error { return end(id.Value.String()) }), id)
	})
}

// mount runs Mount and OnConnect. It returns their context, which has the
// streams to start and the work of OnConnect. ends gets what EndSession did in them.
func (s *socket) mount(ends **sessionEnd) (*Context, bool) {
	ctx := s.r.Context()
	// This context ends when the handler returns, after close (#303). So work that
	// Mount starts in a goroutine ends with the connection. Mount itself does not see
	// that the browser is gone, because net/http no longer reads the connection.
	wsQueryData := send.QueryParamsToData(s.r)
	s.connSt.mountData = wsQueryData
	lifecycleCtx := NewContext(ctx, "", wsQueryData).withConnectRequest(s.connSt.opened)
	lifecycleCtx = lifecycleCtx.WithUserID(s.userID)
	lifecycleCtx = lifecycleCtx.WithGroupID(s.groupID)
	lifecycleCtx = lifecycleCtx.WithTopicSubscriber(s.h.topicSubscriberFor(&s.connSt.topics, s.r, true))
	lifecycleCtx = lifecycleCtx.WithFlashSetter(s.connSt)
	lifecycleCtx = lifecycleCtx.WithSession(newLocalSession(s.h, s.groupID).of(s.connSt))
	lifecycleCtx = lifecycleCtx.WithConnectKind(s.connSt.connectKind)
	lifecycleCtx.shared.hasHandler = true
	where := s.connSt.mountEnds()
	if s.token.name == "" {
		where = endsFields
	}
	end := lifecycleCtx.shared.canEnd(s.h, where)
	*ends = end
	defer end.take(true)

	// Call Mount on every WebSocket connect (new session AND reconnect).
	// Mount() refreshes state from the database, ensuring actions always
	// work with fresh data. Keep Mount cheap — it runs on every connect.
	before := s.connSt.state
	newState, err := s.connSt.reads.mount(s.h, before, lifecycleCtx, false)
	if err == nil && s.token.isFull {
		newState, err = lifecycleCtx.finishWork(s.connSt.reads.workContext(ctx, 0), newState)
	}
	s.h.endMount(&s.connSt.topics, true) // also after a refused topic, because the page stays open
	s.h.startOver(s.connSt, before, end, false)
	s.connSt.dropLate(lifecycleCtx)
	if lifecycleCtx.shared.to != nil { // no page shows, so OnConnect does not run
		logFailed(slog.LevelError, "Mount failed", err)
		if err == nil {
			s.connSt.state = newState
			s.h.saveFields(ctx, s.connSt, nil)
			s.h.processTopicPublishes(s.connection, lifecycleCtx.pendingTopicPublishes())
		}
		s.redirect(lifecycleCtx.shared.to, err == nil)
		return nil, false
	}
	if err != nil {
		// Non-TopicForbidden Mount error: genuine server fault → log and close
		// (close unregisters the connection, which closes the WS).
		var tfe *TopicForbiddenError
		if !errors.As(err, &tfe) {
			s.h.metrics.ErrorEncountered()
			logFailed(slog.LevelError, "Mount failed", err)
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
		logFailed(slog.LevelWarn, "Mount Subscribe denied by topic ACL; surfaced to client, connection kept open", err,
			slog.String("event", "topic_acl_denied_keep_open"),
			slog.String("topic", tfe.Topic))
	}
	if err == nil {
		s.page.mount.mounted(lifecycleCtx.pendingAsync, 0, 0, true)
	}
	lifecycleCtx.pendingAsync = nil
	s.connSt.state = newState
	s.h.saveFields(ctx, s.connSt, nil)

	// Call OnConnect lifecycle method
	pubs, streams := len(lifecycleCtx.topicPubs), len(lifecycleCtx.pendingStreams)
	before = s.connSt.state
	lifecycleCtx.shared.page.mounts.Store(false) // a refresh runs only Mount
	newState, err = callOnConnect(s.h.config.Controller, before, lifecycleCtx)
	s.live.startOver(before, end, false)
	// The first message brings these to the page.
	s.token.hasEnded, s.token.began, s.connSt.renewed = s.token.hasEnded || s.connSt.ended, s.connSt.token.began, false
	s.connSt.dropLate(lifecycleCtx)
	if err != nil {
		logFailed(slog.LevelWarn, "OnConnect failed", err)
		// The page goes on without OnConnect, and with nothing that it asked for.
		lifecycleCtx.topicPubs = lifecycleCtx.topicPubs[:pubs]
		lifecycleCtx.pendingAsync = nil
		lifecycleCtx.pendingStreams = lifecycleCtx.pendingStreams[:streams]
	} else {
		s.connSt.state = newState
	}

	// Drain ctx.Publish issued from Mount/OnConnect (post-saveFields, so a
	// reconciler re-reading shared state sees committed data). Per the spec
	// (§"Publish on the GET-phase Mount is not a no-op"), Publish in Mount IS
	// processed and fans out on every connect/load — the documented footgun
	// callers guard with ctx.IsInitialMount() / ctx.IsReconnect().
	s.h.processTopicPublishes(s.connection, lifecycleCtx.pendingTopicPublishes())

	// Schedule OnDisconnect call when WebSocket closes
	s.atClose(func() { callOnDisconnect(s.h.config.Controller) })
	if lifecycleCtx.shared.to != nil {
		s.redirect(lifecycleCtx.shared.to, err == nil)
		return nil, false
	}
	return lifecycleCtx, true
}

// sendFirstTree sends the full page.
func (s *socket) sendFirstTree() bool {
	// Send initial tree
	tr := newTrace(s.h.config.Template, "websocket", "First tree").on(s.connection.Serial)
	var place uint64
	if s.token.id != "" {
		place = 1 + uint64(mathrand.Uint32())
		s.connection.Place = place - 1
	}
	responseBytes, err := s.page.update(s.connSt.state, s.connSt.getMessages(), send.Cause{Reply: &ResponseMetadata{
		Success:      !s.connSt.hasErrors(),
		Errors:       s.connSt.getErrorsOnly(),
		Capabilities: s.h.config.Capabilities,
		Attributes:   s.h.config.Template.attributeCensus,
	}, Page: s.token.String(), Place: place}, tr)
	if err != nil {
		tr.finish()
		slog.Error("Failed to generate initial tree",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return false
	}

	s.page.shown = s.connSt.state
	tabsOfProcess.dropPage(s.h.tabOf(s.token, s.groupID, s.userID)) // from an earlier time without a WebSocket
	err = tr.send(responseBytes, func(msg []byte) (string, error) { return s.connection.Deliver(WSTextMessage, msg, true) })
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
	defer s.connection.Wake()
	defer close(s.messages)
	var held time.Duration
	for {
		_, data, err := s.conn.ReadMessage()
		if err == nil && s.ping(data) {
			continue
		}
		if err != nil {
			s.isLeaving.Store(isLeaving(err))
			s.connection.Leave() // the loop can be busy, and only this goroutine knows it
		}
		m := wsReadMessage{data: data, err: err, at: time.Now(), held: held}
		if !s.pass(m) || err != nil {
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
	hidden, _ := msg.Data["hidden"].(bool)
	if s.hidden.Swap(hidden) != hidden { // the pause changes, so due decides again
		s.connection.EnqueueDispatchMerged(&session.DispatchRequest{Action: actionChanged})
	}
	if msg.N != 0 { // a request of this action ended without an answer of core
		has := s.connection.HasPosted(msg.N)
		if data, err := jsonutil.API.Marshal(send.Pong{Pong: true, N: msg.N, Has: &has}); err == nil {
			s.connection.SendIfRoom(WSTextMessage, data)
		}
		return true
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
// not from the start of the wait, because many short waits can follow each other. It
// returns false if the loop takes no more messages.
func (s *socket) pass(m wsReadMessage) bool {
	select {
	case s.messages <- m:
		s.connection.Wake()
		return true
	default:
	}
	for {
		var next <-chan time.Time
		if m.err == nil {
			next = time.After(time.Until(s.ponged.Add(time.Second)))
		}
		select {
		case s.messages <- m:
			s.connection.Wake()
			return true
		case <-s.over:
			return false
		case <-next:
			s.pong()
		}
	}
}

// loop runs the messages of the browser and the actions of the server, one at a
// time, until there are no more. It returns false if the connection must end. Only the
// worker in it changes the state, so it needs no lock.
//
// While it runs one, one message of the browser waits in s.messages and one in the
// reader, and the network holds the rest. A longer queue makes nothing faster, and
// it lets a browser fill the memory of the server.
func (s *socket) loop() bool {
	for {
		select {
		case m, ok := <-s.messages:
			if !ok {
				return false
			}
			s.connection.WriteNow()
			if m.err != nil {
				if WSIsUnexpectedCloseError(m.err, WSCloseGoingAway, WSCloseAbnormalClosure, WSCloseSessionEnded, WSCloseServiceRestart) {
					slog.Warn("WebSocket error",
						slog.String("component", "live_handler"),
						slog.Any("error", m.err))
				}
				return false
			}
			if s.connection.ClosedByApp.Load() {
				return false
			}
			if s.limit != nil {
				s.limit.came(m)
			}
			goOn := true
			if s.survives(func() { goOn = s.message(m.data) }) {
				s.refuse(m.data, errPanicked.Error())
			}
			if !goOn {
				return false
			}

		case req := <-s.connection.DispatchChan:
			s.connection.WriteNow()
			if p, ok := req.Posted.(*postedAction); ok {
				if !s.posted(p) {
					return false
				}
				continue
			}
			s.survives(func() { s.fromServer(req) })

		default:
			if s.connection.EndTurn() {
				return true
			}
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

// message runs one message of the browser. It returns false when the connection must
// end.
func (s *socket) message(data []byte) bool {
	if s.h.config.Template.config.Inspect != nil && s.h.answers(socketName(s.connection.Serial), data) {
		return true
	}

	// Rate limiting check. The messages of an upload that the server
	// accepted do not count: a dropped one would cut the file short.
	if s.limit != nil && !takeUploadMessage(data, s.uploadRegistry) && !s.limit.allow() {
		if s.h.refuseUploadStart("m2", data, tooManyRequests, s.connSt, s.uploadRegistry, s.connection) {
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
		s.h.refuseUploadStart("m3", data, cannotTakeUpload, s.connSt, s.uploadRegistry, s.connection)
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
	tr := newTrace(s.h.config.Template, "websocket", "Full page")
	tr.kind("m4")
	s.live.turn(&turn{cause: causeFull, ctx: s.r.Context(), msg: message{Action: actionFull}, noMethod: true, tr: tr})
}

// act runs an action or a link to the same page. It returns false when the connection
// must end.
func (s *socket) act(msg message, data []byte) bool {
	tr := newTrace(s.h.config.Template, "websocket", "").asks(msg, data, len(data))
	// msg has no query parameters of the address: Mount already got them.
	t := turn{cause: causeAction, ctx: s.r.Context(), msg: msg, tr: tr}
	if msg.Action == actionNavigate {
		t.cause = causeLink
		tr.kind("m6")
	} else {
		tr.kind("m7")
	}
	return s.live.turn(&t)
}

// fromServer runs an action of the server, the result of an Async or an event of a
// Stream. The rate limit does not count it.
func (s *socket) fromServer(req *session.DispatchRequest) {
	if req.Topic != "" && !s.connSt.topics.has(req.Topic) {
		return // the page left the topic while the request waited
	}
	if req.Async != nil && req.Async.Stopped != nil {
		select {
		case <-req.Async.Stopped:
			return
		default:
		}
	}
	t := turn{cause: causePush, ctx: context.Background(), msg: message{Action: req.Action, Data: req.Data, N: req.Answers}, done: req.Async}
	switch {
	case req.Async != nil && req.Async.Stream:
		t.cause = causeStream
	case req.Async != nil:
		t.cause = causeAsync
	case req.Action == actionRemount:
		t.cause, t.msg.Data = causeRemount, s.connSt.mountData
	case req.Action == actionChanged:
		if !s.connSt.reads.due(s.hidden.Load()) { // too early, or a Mount took the change already
			return
		}
		t.cause, t.msg.Action, t.msg.Data, t.signal = causeRemount, actionRemount, s.connSt.mountData, true
	case req.Action == actionLeft:
		s.takeEnded()
		return
	case req.Action == actionSync:
		t.cause, t.msg.Data, t.fields = causeSync, s.connSt.mountData, syncedFields(req.Data)
	}
	if t.rules().mounts {
		if s.connection.ClosedByApp.Load() {
			return
		}
		t.ctx = s.r.Context() // Mount needs what a middleware put into the request
	}
	s.live.turn(&t)
}
