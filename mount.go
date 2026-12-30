package livetemplate

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/livetemplate/livetemplate/inspect"
	lvtcontext "github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/observe"
	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
	"github.com/livetemplate/livetemplate/pubsub"
)

// Session allows controllers to trigger server-initiated actions for
// connected clients. Actions triggered via Session affect every connection
// in the same session group (all tabs sharing one browser session, plus
// any additional devices that the configured Authenticator places in the
// same group).
//
// This is the recommended way to implement:
//   - Timers and ticks
//   - Background job completion notifications
//   - Webhook-triggered updates
//   - Cross-tab synchronization
//
// Scope: Session is scoped to a session group (groupID), not to a user
// identity (userID). For the typical anonymous flow where each browser
// session maps to one group via cookie, this is equivalent to "all tabs
// of this browser". For authenticated flows the mapping depends on how
// the Authenticator assigns groupIDs — a user with multiple devices may
// share a group across devices (by returning a stable groupID keyed on
// userID) or may have per-device groups (by returning a per-session
// groupID). Session.TriggerAction always targets the group of the
// Context it was obtained from, never other groups.
type Session interface {
	// TriggerAction dispatches the action to the matching controller
	// method on every connection in the session group, then sends the
	// updated template to each of those connections.
	//
	// This behaves identically to client-initiated actions: the action
	// runs through the controller's action method, errors are captured,
	// and diffs are sent over WebSocket to each connection.
	//
	// Example:
	//   session.TriggerAction("tick", nil)
	//   session.TriggerAction("new_notification", map[string]interface{}{"id": 123})
	TriggerAction(action string, data map[string]interface{}) error
}

// LiveHandler is the interface returned by Template.Handle()
// It provides HTTP handling and lifecycle management for live template connections.
//
// For server-initiated actions, implement an OnConnect(state, ctx) lifecycle
// method on your controller and call ctx.Session() to obtain a Session handle
// that can be used to trigger actions from background goroutines. See the
// Session interface above and docs/references/server-actions.md for details.
type LiveHandler interface {
	http.Handler

	// Shutdown gracefully shuts down the handler, draining connections.
	//
	// It performs the following steps:
	//  1. Stops accepting new WebSocket connections
	//  2. Sends close frames to all active WebSocket connections
	//  3. Waits for in-flight requests to complete (respecting context timeout)
	//
	// The context timeout controls how long to wait for connections to close.
	// After the timeout, remaining connections are forcefully closed.
	//
	// Example usage with http.Server:
	//   ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	//   defer cancel()
	//   handler.Shutdown(ctx)
	//   server.Shutdown(ctx)
	Shutdown(ctx context.Context) error

	// MetricsHandler returns an http.Handler that exports Prometheus metrics.
	//
	// The handler responds to GET requests with metrics in Prometheus text format.
	// Typically mounted at /metrics for scraping by Prometheus.
	//
	// Example with standard library http mux:
	//   mux := http.NewServeMux()
	//   handler := template.Handle(store)
	//   mux.Handle("/live", handler)
	//   mux.Handle("/metrics", handler.MetricsHandler())
	//   http.ListenAndServe(":8080", mux)
	//
	// Example with gorilla/mux:
	//   r := mux.NewRouter()
	//   handler := template.Handle(store)
	//   r.Handle("/live", handler)
	//   r.Handle("/metrics", handler.MetricsHandler())
	MetricsHandler() http.Handler

	// Publish fans a topic action out to every subscribed connection (local +
	// cross-instance), the same primitive as ctx.Publish but with no Context —
	// for out-of-band callers (webhook, cron, admin path). Use case F/G/H.
	//
	//   handler.Publish(livetemplate.UserTopic("alice"), "DM", data)
	//   handler.Publish("announcements", "Maintenance", map[string]any{"at": t})
	//
	// Each receiver runs action against its OWN state via the shared dispatch
	// path (the reconciler model). There is no sender to exclude (no Context),
	// so every subscriber — including all of the addressed identity's
	// connections — receives it.
	//
	// Send is ungated (proposal §3): Publish runs NO ACL — the Subscribe-time
	// ACL gates who reads. Reserved lvt: topics are permitted on the send side
	// without a SelfTopic()-equality check (anti-spoof is a Subscribe-side
	// rule). Developer (non-lvt:) topics must satisfy the segment grammar.
	// Scope out-of-band Publish call sites the way you would scope a
	// "send to these users" capability — keep them in trusted code.
	//
	// Returns an error only for an invalid topic/action argument (empty, or a
	// malformed developer topic); a transport failure to a remote instance is
	// logged, not returned (local fan-out still succeeds).
	Publish(topic, action string, data map[string]interface{}) error

	// Close ends every connection subscribed to topic (locally and, with a
	// broadcaster, cross-instance). For a user topic it also ends every
	// connection signed in as that user, subscribed or not. Each gets a close
	// frame with code WSCloseByServer and reason, and the server closes the
	// socket shortly after even if the client ignores the frame. The client
	// reconnects, and the new connection runs the Authenticator again, so
	// after a password change or a revoked session it comes back signed out:
	//
	//   handler.Close(livetemplate.UserTopic(userID), "signed out")
	//
	// Other instances are reached only through a broadcaster that implements
	// pubsub.TopicActionBroadcaster (the Redis one does); without one, Close
	// is local. The same rules as Publish apply to topic.
	Close(topic, reason string) error

	// Remount re-runs Mount on every connection subscribed to topic (locally
	// and, with a broadcaster, cross-instance), then sends each its diff.
	// Use it when data Mount loads changed outside livetemplate, such as a
	// database hook, so the app keeps its loading code in Mount alone:
	//
	//   handler.Remount(livetemplate.UserTopic(ownerID))
	//
	// Mount sees ctx.Action()=="" and the connection's original connect kind,
	// as on a connect. If Mount returns an error, it is logged, the
	// connection keeps its current state, and its streams keep running. The
	// same rules as Publish apply to topic.
	Remount(topic string) error

	// Func returns ServeHTTP as an http.HandlerFunc, for the stdlib entry
	// points that take a function rather than an http.Handler.
	//
	//   handler := tmpl.Handle(&CounterController{}, livetemplate.AsState(&CounterState{}))
	//   http.HandleFunc("/counter", handler.Func())
	//   mux.HandleFunc("GET /counter", handler.Func())   // Go 1.22+ method patterns
	//
	// It is exactly h.ServeHTTP — same request handling, same GET/POST/upgrade
	// routing — so http.Handle(pattern, handler) stays equally valid and neither
	// form is preferred over the other. Func exists so the handler can be passed
	// where an http.HandlerFunc is wanted without an explicit method value.
	//
	// The returned func closes over the handler, so Shutdown, Publish and
	// MetricsHandler remain available on the LiveHandler it came from.
	Func() http.HandlerFunc
}

// defaultEphemeralSweepTTL is how long the server keeps the page of an idle HTTP
// session in ephemeral mode, unless overridden via WithEphemeralSweepTTL. 30 minutes balances memory reclamation for abandoned
// sessions vs keeping diff baselines alive for active users between interactions
// (e.g., reading a page before submitting a form).
const defaultEphemeralSweepTTL = 30 * time.Minute

// defaultSweepInterval is how often the sweep loop runs. In ephemeral mode the
// interval is reduced to the configured TTL (floored) so a short TTL is actually
// honored rather than rounded up to the next sweep.
const defaultSweepInterval = 10 * time.Minute

// minSweepInterval bounds how fast the ephemeral sweep goroutine can spin when a
// very short TTL is configured.
const minSweepInterval = time.Minute

// mountConfig configures the mount handler (internal only)
type mountConfig struct {
	Template               *Template
	Controller             interface{} // Singleton controller with dependencies
	State                  State       // Initial state template (cloned per session)
	Upgrader               WSUpgrader
	SessionStore           SessionStore
	ownStore               bool // the app gave no store
	Authenticator          Authenticator
	PubSubBroadcaster      pubsub.Broadcaster // Optional: for distributed broadcasting across instances
	WebSocketDisabled      bool
	MaxConnections         int64                               // Maximum total connections (0 = unlimited)
	MaxConnectionsPerGroup int64                               // Maximum connections per group (0 = unlimited)
	CookieMaxAge           time.Duration                       // Session cookie max age (default: 1 year)
	UploadConfigs          map[string]uploadtypes.UploadConfig // Upload field configurations
	uploadResolver         UploadResolver                      // WithUploadResolver; nil = declared configs as-is
	wsBufferSize           int                                 // WebSocket send buffer size per connection (default: 50)
	ProgressiveEnhancement bool                                // Enable non-JS form submission support with PRG pattern (default: true)
	Capabilities           []string                            // Controller capabilities detected at setup (e.g., ["change"])
	TopicACL               TopicACLFunc                        // Topic-subscription ACL hook (nil unless WithTopicACL); deny-all default when nil and !OpenTopics
	OpenTopics             bool                                // WithOpenTopics(): permit every topic Subscribe (mutually exclusive with TopicACL)
	// OriginCheck is the same origin check the WebSocket handshake applies, run on
	// every HTTP request that can dispatch an action (any method but GET/HEAD).
	OriginCheck func(*http.Request) bool
}

// lastConnection is the number of the newest WebSocket connection.
var lastConnection atomic.Uint64

// liveHandler handles both WebSocket and HTTP requests
type liveHandler struct {
	config          mountConfig
	persistable     persistableState // non-nil if state has lvt:"persist" fields
	registry        *session.ConnectionRegistry
	limits          *session.ConnectionLimits
	metrics         *observe.Metrics            // nil when metrics are disabled; its recording methods are nil-safe
	metricsExporter *observe.PrometheusExporter // nil when metrics are disabled
	tempFileManager uploadTempFileManager
	needsStreaming  bool     // true if any field needs the streaming multipart path: Proxied or Volume-with-Dir (static, computed at Handle)
	httpPages       sync.Map // groupID → *httpPage (what the browser shows, for the answer to a POST)
	leftForms       sync.Map // id of a page → *leftForm
	outbox          outbox   // the changes for the other servers
	lives           sync.Map // group → weak.Pointer[sessionLife]
	pendingMessages sync.Map // browserKey → *pendingMessages (messages an HTTP response showed, for the WebSocket connect that follows)

	// ephemeralSweepTTL is the idle TTL for the pages of HTTP sessions in
	// ephemeral mode (no persist fields). Always positive; defaults to
	// defaultEphemeralSweepTTL.
	ephemeralSweepTTL time.Duration

	// actionGuard runs before each action a client sends (WithActionGuard).
	actionGuard func(ctx *Context) error

	// notFoundHandler answers the handler's 404s (WithNotFoundHandler).
	notFoundHandler http.Handler

	// Graceful shutdown state
	shutdownTimeout time.Duration // WithShutdownTimeout; 0 = only Shutdown's context bounds the wait
	shutdownOnce    sync.Once
	shutdownChan    chan struct{}
	shutdownDone    chan struct{}  // closed after shutdownWg is empty
	shutdownWg      sync.WaitGroup // the WebSockets, from enter to the end
	shutdownMu      sync.Mutex     // so that no WebSocket enters after Shutdown started to wait
	isShutdown      atomic.Bool

	warnNoReadLimit sync.Once

	directWriters atomic.Int64 // see keepDirectLater

	openedPages sync.Map // groupID → openedPage, see pageRecord
	tabsName    string   // of the open tabs in the store, see openedRecord
	brokenTabs  sync.Map // *session.Connection → nil, for brokenTabTime, see isOpenTab

	shared sharedPages

	process *process // with the other handlers, see EndSession

	// see emptied
	emptyOnce   sync.Once
	emptyPrints [][]uint64
	startState  any
}

// httpPage is the page of a session group that sends its actions over HTTP. The
// tabs of one browser share it, so mu lets one request at a time use it.
type httpPage struct {
	mu           sync.Mutex
	page         *Page
	order        uint64       // of the last answer
	stale        atomic.Bool  // the browser has a newer page than this one
	lastAccessed atomic.Int64 // unix timestamp, for time-based eviction in ephemeral mode
}

// flashKey is a bare flash key (no "_flash:" prefix) — distinct from prefixed keys in connState.messages.
type flashKey string

type connState struct {
	state        interface{}            // Typed state (cloned per session)
	messages     map[string]string      // keys: field errors (plain) + flash (prefixed with "_flash:"); note: flashExpiry below uses bare keys (typed as flashKey)
	uploadErrors map[string]string      // the part of messages that the last upload action set
	flashExpiry  map[flashKey]time.Time // keys: bare flash key WITHOUT "_flash:" prefix (typed flashKey, see comment above)
	messagesMu   sync.RWMutex           // Mutex for thread-safe message access
	groupID      string                 // Session/group ID for this connection
	over         bool                   // The store refused a save, because the session ended.
	ended        bool                   // The last Mount of this page, or its load, ended the session.
	token        pageToken              // What the browser said about the page, and its stamp.
	renewed      bool                   // The browser does not have the new stamp yet.
	life         atomic.Pointer[sessionLife]
	carried      url.Values               // the flash that the request brought in its cookie
	uploadDir    string                   // Folder for the uploads of this connection, if UploadConfig.Dir is empty
	connectKind  ConnectKind              // How the WebSocket connected (new connect or reconnect); zero on HTTP requests. A navigate re-mount reports it.
	pageName     string                   // The pageID of the page. The tabs with the same one follow each other.
	isFull       bool                     // Only over HTTP, see fullMark.
	ownTab       string                   // The token of the page whose request this is, if its WebSocket is on a different server.
	userID       string                   // Only with ownTab.
	known        knownFields              // What this tab knows about its stored fields.
	saves        atomic.Uint64            // The number of the last save, see fieldSave.
	changed      []string                 // The stored fields that the last action over HTTP changed, see leftForm.
	left         *leftForm                // The last form with a file, while a new WebSocket can take it over.
	mountData    map[string]interface{}   // Query params of the latest connect or navigate Mount; a Remount reuses them.
	reads        pageReads                // what Mount read, see Reads
	topics       pageTopics               // what the page subscribed to
	opened       *openRequest             // Only for a WebSocket.
	streams      map[string]runningStream // Stream calls by key; touched only on the event loop.
	asyncs       context.Context          // Ends when EndSession stops the Async calls that run. nil before the first one.
	stopAsyncs   context.CancelFunc
	values       context.Context // of the upgrade request, for asyncs; nil without a WebSocket
}

func (c *connState) nameInPage() string {
	name := pageToken{name: c.pageName, hasEnded: c.ended, began: c.token.began}.String()
	if c.isFull {
		name += fullMark
	}
	return name
}

func (c *connState) setError(field, message string) {
	c.messagesMu.Lock()
	defer c.messagesMu.Unlock()
	c.messages[field] = message
}

func (c *connState) setErrors(errs map[string]string) {
	for field, message := range errs {
		c.setError(field, message)
	}
}

// setUploadErrors replaces the errors of the last upload. The errors of a form
// that the user submitted with the file stay on the page.
func (c *connState) setUploadErrors(errs map[string]string) {
	c.messagesMu.Lock()
	for field, message := range c.uploadErrors {
		if c.messages[field] == message {
			delete(c.messages, field)
		}
	}
	c.uploadErrors = errs
	c.messagesMu.Unlock()
	c.setErrors(errs)
}

// reply gives the result of an action, for the browser that sent it.
func (c *connState) reply(action string) *ResponseMetadata {
	return &ResponseMetadata{Success: !c.hasErrors(), Errors: c.getErrorsOnly(), Action: action}
}

// actionErrors gives the error of an action by field.
func actionErrors(err error) map[string]string {
	errs := map[string]string{}
	switch e := err.(type) {
	case FieldError:
		errs[e.Field] = e.Message
	case MultiError:
		for _, fieldErr := range e {
			errs[fieldErr.Field] = fieldErr.Message
		}
	default:
		errs["_general"] = err.Error()
	}
	return errs
}

func (c *connState) clearErrors() {
	c.messagesMu.Lock()
	defer c.messagesMu.Unlock()
	// Clear field errors but preserve flash messages for the upcoming render.
	// Flash messages are cleared separately after the response is sent.
	newMessages := make(map[string]string)
	for k, v := range c.messages {
		if strings.HasPrefix(k, lvtcontext.FlashPrefix) {
			newMessages[k] = v
		}
	}
	c.messages = newMessages
	c.uploadErrors = nil
}

func (c *connState) getMessages() map[string]string {
	// Prune before snapshot so renderers never observe expired entries.
	c.pruneExpiredFlash()

	c.messagesMu.RLock()
	defer c.messagesMu.RUnlock()

	// Return copy to avoid race conditions
	result := make(map[string]string, len(c.messages))
	for k, v := range c.messages {
		result[k] = v
	}
	return result
}

func (c *connState) setFlash(key, message string, expiry time.Duration) {
	// Validate key: reject keys with ":" or starting with "_"
	if strings.Contains(key, ":") || strings.HasPrefix(key, "_") {
		slog.Warn("Invalid flash key ignored",
			slog.String("component", "live_handler"),
			slog.String("key", key),
			slog.String("reason", "keys must not contain ':' or start with '_'"))
		return
	}

	c.messagesMu.Lock()
	defer c.messagesMu.Unlock()
	c.messages[lvtcontext.FlashPrefix+key] = message
	if expiry > 0 {
		if c.flashExpiry == nil {
			c.flashExpiry = make(map[flashKey]time.Time)
		}
		c.flashExpiry[flashKey(key)] = time.Now().Add(expiry)
	} else {
		// No expiry — persist until ClearFlash. Remove any prior expiry.
		// delete on a nil map is a safe no-op in Go, so no nil guard needed.
		delete(c.flashExpiry, flashKey(key))
	}
}

// clearFlashKey removes a single flash message by key. Called by
// Context.ClearFlash — the explicit clearing path for flash messages
// that persist until acknowledged.
func (c *connState) clearFlashKey(key string) {
	c.messagesMu.Lock()
	defer c.messagesMu.Unlock()
	delete(c.messages, lvtcontext.FlashPrefix+key)
	// delete on a nil map is a safe no-op in Go, so no nil guard needed here.
	delete(c.flashExpiry, flashKey(key))
}

// clearAllFlash removes every flash message on this connection while
// preserving field-validation errors. Called by Context.ClearAllFlash.
func (c *connState) clearAllFlash() {
	c.messagesMu.Lock()
	defer c.messagesMu.Unlock()
	for k := range c.messages {
		if strings.HasPrefix(k, lvtcontext.FlashPrefix) {
			delete(c.messages, k)
		}
	}
	// Drop the expiry map outright — matches the lazy-init pattern in setFlash.
	c.flashExpiry = nil
}

// pruneExpiredFlash removes only flash messages whose expiry has
// passed. Flash messages without an expiry (expiry == zero time) are
// NOT removed — they persist until explicitly cleared via ClearFlash.
//
// This replaces the old clearFlash() which removed ALL flash messages
// after each render. The new model matches Phoenix LiveView: flash
// is a separate namespace that survives renders and background updates
// until the developer (or an expiry timer) explicitly clears it.
func (c *connState) pruneExpiredFlash() {
	// Fast path: skip write lock when no expiry entries exist (common case
	// for controllers that don't use FlashExpiry). The read lock avoids
	// unnecessary write-lock contention on every render site.
	c.messagesMu.RLock()
	empty := len(c.flashExpiry) == 0
	c.messagesMu.RUnlock()
	if empty {
		return
	}
	c.messagesMu.Lock()
	defer c.messagesMu.Unlock()
	// Re-check under the write lock: another goroutine may have emptied
	// flashExpiry between the read-unlock and the write-lock above. A goroutine
	// that added entries is also fine to miss — newly-set flash can't be expired
	// yet, so skipping one prune cycle for new entries is safe.
	if len(c.flashExpiry) == 0 {
		return
	}
	now := time.Now()
	for key, exp := range c.flashExpiry {
		if now.After(exp) {
			delete(c.messages, lvtcontext.FlashPrefix+string(key))
			delete(c.flashExpiry, key)
		}
	}
}

// getFlashValues returns all flash messages as url.Values for cookie encoding.
func (c *connState) getFlashValues() url.Values {
	c.messagesMu.RLock()
	defer c.messagesMu.RUnlock()
	vals := url.Values{}
	if isOver(&c.life) { // the cookie would be for the next person
		return vals
	}
	for k, v := range c.messages {
		if strings.HasPrefix(k, lvtcontext.FlashPrefix) {
			vals.Set(strings.TrimPrefix(k, lvtcontext.FlashPrefix), v)
		}
	}
	return vals
}

// SetFlashCookie makes the next page that the browser loads show messages,
// by flash key, as Context.SetFlash before Context.Redirect does. It is for
// a plain http.Handler that redirects to a page, such as the return route
// of a sign-in with another site. Call it before the response header is
// written. One call sets all the messages: a second call replaces them.
func SetFlashCookie(w http.ResponseWriter, messages map[string]string) {
	vals := url.Values{}
	for key, message := range messages {
		vals.Set(key, message)
	}
	setFlashCookie(w, vals)
}

// setFlashCookie carries flash messages across a redirect. The next GET
// shows and clears them. It does nothing when there are none.
const flashCookieName = "lvt-flash"

func setFlashCookie(w http.ResponseWriter, vals url.Values) {
	if len(vals) == 0 {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     flashCookieName,
		Value:    vals.Encode(),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   10,
	})
}

func clearFlashCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:   flashCookieName,
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	})
}

// hasErrors returns true if there are any field errors (non-flash messages)
func (c *connState) hasErrors() bool {
	c.messagesMu.RLock()
	defer c.messagesMu.RUnlock()
	for k := range c.messages {
		if !strings.HasPrefix(k, lvtcontext.FlashPrefix) {
			return true
		}
	}
	return false
}

// getErrorsOnly returns only field errors (excludes flash messages)
func (c *connState) getErrorsOnly() map[string]string {
	c.messagesMu.RLock()
	defer c.messagesMu.RUnlock()

	result := make(map[string]string)
	for k, v := range c.messages {
		if !strings.HasPrefix(k, lvtcontext.FlashPrefix) {
			result[k] = v
		}
	}
	return result
}

func (h *liveHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Add header to indicate WebSocket availability
	if h.config.WebSocketDisabled {
		w.Header().Set("X-LiveTemplate-WebSocket", "disabled")
	} else {
		w.Header().Set("X-LiveTemplate-WebSocket", "enabled")
	}

	r, token, number := h.takePageToken(r)

	// net/http removes the files that it writes for a large form, but not if the
	// handler has a copy of the request, as behind http.StripPrefix. If middleware read
	// the form before, its files belong to the app.
	if r.MultipartForm == nil {
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
	}

	if WSIsUpgrade(r) {
		if h.config.WebSocketDisabled {
			http.Error(w, "WebSocket is disabled on this endpoint", http.StatusBadRequest)
			return
		}
		h.handleWebSocket(w, r, token)
		return
	}
	body := r.Body // handleHTTP changes it
	if err := calledInRequest("request", func() error { h.handleHTTP(w, r, token, number); return nil }); err != nil {
		// A fault of core. The body goes out in one piece at the end, so it is still missing.
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
	readRest(w, r, body, restTime)
}

const (
	restTime = 30 * time.Second // nginx reads the rest for this time too
	restStep = 64 << 10
)

// readRest reads what an early answer left of the body, for example a refusal, and throws it
// away. If a server closes the connection with bytes that nobody read, the network ends it with
// an error. Chrome then shows only an answer with 4xx or 5xx, and no redirect. A small answer
// goes out after this, a larger one before.
//
// After limit, net/http closes the connection. A shorter ReadTimeout of the server stays.
func readRest(w http.ResponseWriter, r *http.Request, body io.Reader, limit time.Duration) {
	// A client with Expect sends its body only after core starts to read it. No browser does.
	if body == nil || body == http.NoBody || r.Header.Get("Expect") != "" {
		return
	}
	server, _ := r.Context().Value(http.ServerContextKey).(*http.Server)
	if server == nil {
		return // nobody closes a connection
	}
	control, end := http.NewResponseController(w), time.Now().Add(limit)
	// Middleware can hide the connection. Then a client that sends nothing can wait, as it can
	// with net/http alone.
	isShorter := server.ReadTimeout > 0 && server.ReadTimeout < limit
	if !isShorter {
		_ = control.SetReadDeadline(end)
	}
	_, err := io.CopyN(io.Discard, body, 1)
	if err == nil && server.WriteTimeout > 0 {
		_ = control.SetWriteDeadline(end.Add(server.WriteTimeout)) // for the answer
	}
	for err == nil && time.Now().Before(end) {
		_, err = io.CopyN(io.Discard, body, restStep)
	}
	if err == io.EOF && !isShorter {
		_ = control.SetReadDeadline(time.Time{})
	}
}

func (h *liveHandler) Func() http.HandlerFunc { return h.ServeHTTP }

// limitMessages sets the largest message that conn accepts.
func (h *liveHandler) limitMessages(conn WSConn, uploads uploadRegistry) {
	limit := h.config.Template.config.MaxMessageSize
	if limit <= 0 {
		return
	}
	for name := range h.config.UploadConfigs {
		if c, ok := h.requestUploadConfig(uploads, name); ok {
			// The client sends a chunk as base64 in a JSON message.
			limit = max(limit, int64(base64.StdEncoding.EncodedLen(c.ChunkSize))+4<<10)
		}
	}
	if h.config.Template.config.Inspect != nil {
		limit = max(limit, inspect.MaxAnswer) // the browser answers with its trees and its page
	}
	limited, ok := conn.(interface{ SetReadLimit(limit int64) })
	if !ok {
		h.warnNoReadLimit.Do(func() {
			slog.Warn("The connections of the WSUpgrader have no SetReadLimit method, so WithMaxMessageSize has no effect",
				slog.String("component", "live_handler"))
		})
		return
	}
	limited.SetReadLimit(limit)
}

// wantsJSON returns true if the client expects a JSON response.
// JS clients (fetch/XHR) send Accept: application/json, while browsers send text/html.
// This is used for progressive enhancement to detect whether to return HTML or JSON.
//
// The function parses the Accept header and checks if the first meaningful media type
// is application/json (or a +json subtype). This avoids treating browsers that include
// application/json as a secondary option as JSON clients.
// knownAssetExts lists file extensions that browsers request automatically
// (favicon, manifest, etc.) and should not trigger pathChanged navigation logic.
var knownAssetExts = map[string]bool{
	".ico": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".webp": true,
	".css": true, ".js": true, ".mjs": true, ".map": true, ".woff": true, ".woff2": true, ".ttf": true,
	".json": true, ".xml": true, ".txt": true, ".webmanifest": true,
}

// isKnownAssetExt checks if the extension (from path.Ext, includes leading dot)
// matches a known static asset type. Uses ToLower for case-insensitive matching.
func isKnownAssetExt(ext string) bool {
	return knownAssetExts[strings.ToLower(ext)]
}

// notFound answers 404 with the WithNotFoundHandler page, or Go's plain one.
func (h *liveHandler) notFound(w http.ResponseWriter, r *http.Request) {
	if h.notFoundHandler == nil || wantsJSON(r) {
		http.NotFound(w, r)
		return
	}
	nw := &notFoundWriter{ResponseWriter: w}
	err := calledInRequest("WithNotFoundHandler", func() error { h.notFoundHandler.ServeHTTP(nw, r); return nil })
	if err != nil && !nw.wrote {
		http.NotFound(w, r)
		return
	}
	nw.WriteHeader(http.StatusNotFound) // a handler that wrote nothing
}

// notFoundWriter keeps a not-found page's status at 404: it replaces any
// status the page writes, 1xx included.
type notFoundWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *notFoundWriter) WriteHeader(int) {
	if !w.wrote {
		w.wrote = true
		w.ResponseWriter.WriteHeader(http.StatusNotFound)
	}
}

// Unwrap lets http.ResponseController reach the writer underneath.
func (w *notFoundWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *notFoundWriter) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusNotFound)
	return w.ResponseWriter.Write(b)
}

func wantsJSON(r *http.Request) bool {
	accept := r.Header.Get("Accept")
	if accept == "" {
		return false
	}

	// Parse the Accept header and consider only the first meaningful media range.
	// This avoids treating browsers that primarily prefer text/html as JSON clients
	// when they include application/json as a secondary option.
	for _, part := range strings.Split(accept, ",") {
		mt := strings.TrimSpace(part)
		if mt == "" {
			continue
		}

		// Strip any parameters (e.g. ";q=0.9").
		if semi := strings.Index(mt, ";"); semi != -1 {
			mt = strings.TrimSpace(mt[:semi])
		}

		// Ignore wildcard entries like "*/*".
		if mt == "*/*" {
			continue
		}

		// Treat explicit JSON types (including +json subtypes) as JSON.
		return mt == "application/json" || strings.HasSuffix(mt, "+json")
	}

	return false
}

// pendingMessagesTTL bounds how long the messages of an HTTP response wait
// for the page's WebSocket to connect.
const pendingMessagesTTL = 10 * time.Second

// pendingMessages are the messages an HTTP response rendered: the flash of a
// PRG GET, or the field errors and flash of a form post that re-rendered with
// errors. The page's WebSocket connect renders from a fresh connState, so
// without this it would replace the messages with empty slots moments after
// they appeared.
//
// A page load (GET) drops the entry, so a reload does not bring back old
// errors. One connect takes it; another connect of the same session group
// within the TTL, such as a second tab, could take it first.
type pendingMessages struct {
	// Field errors under their field, flash under FlashPrefix+key. setFlash
	// rejects keys with ":", so no field name collides with the prefix.
	messages map[string]string
}

// browserKey is as near as core gets to one browser. An Authenticator can put several users
// into one session group, and no user may see the errors of a different one.
type browserKey struct{ groupID, userID string }

// withHTTP gives ctx the HTTP request and response of an action, and the
// template's TrustForwardedHeaders setting that SignIn reads.
func (h *liveHandler) withHTTP(ctx *Context, w http.ResponseWriter, r *http.Request) *Context {
	ctx.shared.inRequest = true
	return ctx.WithHTTP(w, r).withTrustForwardedHeaders(h.config.Template.config.TrustForwardedHeaders)
}

// parkPendingMessages keeps messages, which the caller must not change
// afterwards (getMessages returns a fresh copy).
func (h *liveHandler) parkPendingMessages(browser browserKey, messages map[string]string) {
	if len(messages) == 0 {
		return
	}
	entry := &pendingMessages{messages: messages}
	h.pendingMessages.Store(browser, entry)
	time.AfterFunc(pendingMessagesTTL, func() {
		h.pendingMessages.CompareAndDelete(browser, entry)
	})
}

// parkPendingFlash parks the flash of a PRG GET.
func (h *liveHandler) parkPendingFlash(browser browserKey, values url.Values) {
	messages := make(map[string]string, len(values))
	for key, vs := range values {
		if len(vs) > 0 {
			messages[lvtcontext.FlashPrefix+key] = vs[0]
		}
	}
	h.parkPendingMessages(browser, messages)
}

func (h *liveHandler) takePendingMessages(browser browserKey, connSt *connState) {
	v, ok := h.pendingMessages.LoadAndDelete(browser)
	if !ok {
		return
	}
	for key, message := range v.(*pendingMessages).messages {
		if flashKey, isFlash := strings.CutPrefix(key, lvtcontext.FlashPrefix); isFlash {
			connSt.setFlash(flashKey, message, 0)
		} else {
			connSt.setError(key, message)
		}
	}
}

// setCookieIfNew stores the session group in the browser's livetemplate-id
// cookie. It skips a signed-in request whose group is not an anonymous one:
// that group comes from the identity (often the user ID), and in the cookie it
// would outlive sign-out and become the browser's anonymous session.
func setCookieIfNew(w http.ResponseWriter, r *http.Request, userID, groupID string, cookieMaxAge time.Duration) {
	if userID != "" && !strings.HasPrefix(groupID, anonGroupPrefix) {
		return
	}
	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value == groupID {
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    groupID,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(cookieMaxAge.Seconds()),
	})
}

// startJSON begins an answer with JSON. No cache can keep it, because it has the
// address of the page, and Back would show it in place of the page. An app sets
// Cache-Control for its page, so this replaces it.
func startJSON(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
}

// pageRequest is an HTTP request for a page, or with an action of one.
type pageRequest struct {
	h               *liveHandler
	w               http.ResponseWriter
	r               *http.Request
	token           pageToken // what r said about the page
	userID, groupID string
	connectReq      *openRequest           // for Context.ConnectRequest
	query           map[string]interface{} // the parameters of the address
	connSt          *connState             // after open
	opened          time.Time
	saves           uint64      // of this session on this server, before open read the store
	start           any         // the state before Mount
	end             *sessionEnd // of the Mount of open
	isLoading       bool        // the browser gets the page without the work of Mount, see connectsLater
}

// open loads the stored fields and runs Mount. It returns false if it wrote the answer.
func (q *pageRequest) open() bool {
	// Get or create state for this session group
	h, w, r, groupID := q.h, q.w, q.r, q.groupID
	ctx := r.Context()
	isNewSession := false
	var typedState interface{}

	// Each path has its own stored fields. An asset request (favicon.ico, manifest.json)
	// that hits a catch-all handler is no page and gets none. A browser that opens /files/a.txt
	// as a page asks for HTML.
	isAssetRequest := r.Method != http.MethodPost && isKnownAssetExt(path.Ext(path.Clean(r.URL.Path))) && q.token.name == "" && !strings.Contains(r.Header.Get("Accept"), "text/html")
	isPageLoad := r.Method == http.MethodGet && !isAssetRequest // also if the client asks for JSON
	pageName, from, reader := h.pageName(r, q.token), "", readByOther
	switch {
	case isAssetRequest && r.Method == http.MethodGet:
		reader = readByAsset
	case isPageLoad || q.token.name != "":
		reader = readByPage
	case r.Method == http.MethodPost && wantsJSON(r):
		reader = readByLive
	case r.Method == http.MethodPost:
		from = h.referringPage(r)
	}

	if isPageLoad && h.persistable != nil {
		h.openedPages.Store(groupID, openedPage{pageName, time.Now()})
	}
	var opening *pageOpening
	if h.persistable != nil && q.token.name == "" && (isPageLoad || r.Method == http.MethodPost && !wantsJSON(r)) {
		opening = h.opens(ctx, groupID)
	}
	q.opened, q.saves = time.Now(), savesOf(groupID).Load()
	restored, known, ok, err := h.loadPage(ctx, groupID, pageName, from, reader)
	if ok && isPageLoad && opening != nil && !opening.keeps(pageName, r) {
		ok = false
		known = knownFields{id: known.id, loaded: true, since: known.since, broken: true, version: known.version}
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return false
	} else if ok {
		typedState = restored
		slog.Debug("Using existing session group",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID))
	} else {
		// This path has no stored fields — start fresh
		typedState, err = h.freshState(groupID, &known)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return false
		}
		if h.persistable != nil {
			isNewSession = true
			h.dropHTTPPage(groupID)
			slog.Info("Created new session group",
				slog.String("component", "live_handler"),
				slog.String("group_id", groupID))
		}
	}

	// Create connection state (messages are per-request)
	connSt := &connState{
		state:    typedState,
		messages: make(map[string]string),
		groupID:  groupID,
		pageName: cmp.Or(known.id, pageName),
		known:    known,
		ended:    q.token.hasEnded || isAssetRequest, // the browser itself asks for favicon.ico after each load
		token:    q.token,
	}
	asked := false
	if !connSt.isProven(h) {
		isOld, err := h.isOld(ctx, q.token.began)
		if isOld && q.token.name != "" {
			refuseOld(w)
			return false
		}
		if isOld {
			connSt.token.began = pageStamp{} // a load; the client sees the new stamp and drops the old text
		}
		asked = err == nil
	}
	connSt.begin(h, q.opened)
	if asked && r.Method == http.MethodPost && q.token.name != "" {
		connSt.proven(w)
	}
	if isAssetRequest && r.Method == http.MethodGet {
		connSt.pageName = ""
	}
	connSt.life.Store(h.life(groupID))
	q.connSt, q.start = connSt, typedState
	connSt.mountData = q.query // for a second Mount after the action, see refresh

	// Create lifecycle context with query params
	connectKind := ConnectKindAction
	if isPageLoad {
		connectKind = ConnectKindInitialMount
	}
	lifecycleCtx := q.mountContext(connSt, connectKind)

	if isPageLoad {
		// A page load's Mount can set cookies and redirect, as an HTTP
		// action can. On a POST, Mount runs before the action, which has
		// the response itself.
		lifecycleCtx = h.withHTTP(lifecycleCtx, w, r)
		// A fresh page load renders without the messages an earlier response
		// parked, so they must not reach its WebSocket connect either. Without a WebSocket, the
		// client asks for the page that it already shows, so it needs them.
		if browser := (browserKey{groupID, q.userID}); wantsJSON(r) && q.token.name != "" {
			h.takePendingMessages(browser, connSt)
		} else {
			h.pendingMessages.Delete(browser)
		}
	}

	// Read flash messages from cookie (set by POST redirect)
	if flashCookie, err := r.Cookie(flashCookieName); err == nil && flashCookie.Value != "" {
		if flashValues, err := url.ParseQuery(flashCookie.Value); err == nil {
			for key, values := range flashValues {
				if len(values) > 0 {
					connSt.setFlash(key, values[0], 0)
				}
			}
			h.parkPendingFlash(browserKey{groupID, q.userID}, flashValues)
			connSt.carried = flashValues
		}
		clearFlashCookie(w) // Clear cookie immediately (one-time read)
	}

	if isNewSession || !isAssetRequest {
		q.end = lifecycleCtx.shared.canEnd(h, connSt.mountEnds())
		newState, err := connSt.reads.mount(h, typedState, lifecycleCtx, false)
		if err == nil && len(lifecycleCtx.pendingAsync) > 0 && !lifecycleCtx.didRedirect() {
			if q.isLoading = isPageLoad && connectsLater(r); !q.isLoading {
				newState, err = lifecycleCtx.finishWork(connSt.reads.workContext(lifecycleCtx.Context, 0), newState)
				connSt.isFull = true
			}
		}
		if h.startOver(connSt, typedState, q.end, true) != 0 {
			h.parkPendingFlash(browserKey{groupID, q.userID}, connSt.carried) // it went away with the session
		}
		if err != nil {
			q.refuse(lifecycleCtx, err)
			return false
		}
		connSt.state = newState
		// Only after Mount worked, so that a second try finds the same.
		if opening != nil {
			defer opening.done(ctx, connSt.pageName)()
		}
		// Persist after Mount on GET/new-session only. On POST the action handler
		// will persist after the action succeeds, avoiding a redundant Set.
		if isPageLoad || isNewSession && !isAssetRequest {
			h.saveFields(ctx, connSt, nil)
		}
		// Drain ctx.Publish issued from Mount on the HTTP path. Per the spec,
		// Publish in Mount is NOT a no-op (unlike Subscribe) — it is
		// transport-agnostic and fans out to existing subscribers on every
		// GET/POST (excludeConn nil: the HTTP responder is not a WS subscriber).
		connSt.dropLate(lifecycleCtx)
		h.processTopicPublishes(nil, lifecycleCtx.pendingTopicPublishes())

		// Mount redirected: the response is written, so nothing renders.
		if lifecycleCtx.didRedirect() {
			return false
		}
	}
	return true
}

func (q *pageRequest) mountContext(connSt *connState, kind ConnectKind) *Context {
	ctx := NewContext(q.r.Context(), "", q.query).withConnectRequest(q.connectReq)
	ctx.shared.inRequest, ctx.shared.beforeAction = true, q.r.Method == http.MethodPost
	ctx.userID, ctx.groupID, ctx.connectKind = q.userID, q.groupID, kind
	ctx.topicSub, ctx.flashSetter = q.h.topicSubscriberFor(nil, q.r, false), connSt
	ctx.session = newLocalSession(q.h, q.groupID).of(connSt)
	return ctx
}

// mountRefuses asks Mount if this person still has the right to the page. The action runs on the
// page of a WebSocket, which has its data, but an app can check the right only in Mount. So Mount
// runs as before each action over HTTP, with a state of its own that starts from the stored
// fields. Only its error counts: this state and all that Mount asked for go away, and
// EndSession does nothing. It returns true if it wrote the answer.
func (q *pageRequest) mountRefuses() bool {
	h, ctx := q.h, q.r.Context()
	state, _, ok, err := h.loadPage(ctx, q.groupID, h.pageName(q.r, q.token), "", readByPage)
	if err == nil && !ok {
		state, err = h.cloneStateTyped()
	}
	if err != nil {
		http.Error(q.w, err.Error(), http.StatusInternalServerError)
		return true
	}
	connSt := &connState{messages: map[string]string{}, groupID: q.groupID}
	connSt.life.Store(h.life(q.groupID))
	mountCtx := q.mountContext(connSt, ConnectKindAction)
	mountCtx.topicSub = h.topicSubscriberFor(nil, q.connectReq.get(), false) // a check can read a form value, but not the file
	mountCtx.shared.canEnd(h, endsAgain)
	_, err = connSt.reads.mount(h, state, mountCtx, false)
	if err != nil {
		q.refuse(mountCtx, err)
	}
	mountCtx.shared.ended.Store(true)
	return err != nil
}

// refuse answers a request whose Mount failed. An action gets the answer of a page load.
func (q *pageRequest) refuse(ctx *Context, err error) {
	h, isAnswer := q.h, ctx.IsHTTP() || ctx.shared.beforeAction // the browser itself asks for an asset
	if to := ctx.shared.sendsTo; to != nil {
		ctx = h.withHTTP(ctx, q.w, q.r)
		ctx.shared.inGuard = true
		// With a different status, the browser could send the action to this page.
		if ctx.Redirect(*to, http.StatusSeeOther) == nil && errors.Is(err, ErrNoHTTPContext) {
			return
		}
	}
	notFound := isAnswer && errors.Is(err, ErrNotFound)
	refused, isRefused := refusalOf(err)
	switch {
	case notFound:
	case isRefused:
		logFailed(slog.LevelWarn, "Mount subscribed to a topic that TopicACL refuses, so the answer is 403", err,
			slog.String("topic", refused.Topic))
	default:
		h.metrics.ErrorEncountered()
		logFailed(slog.LevelError, "Mount failed", err)
	}
	switch {
	case ctx.didRedirect(): // the redirect is the response
	case notFound:
		h.notFound(q.w, q.r)
	case isRefused:
		http.Error(q.w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	default:
		http.Error(q.w, "Failed to initialize application state", http.StatusInternalServerError)
	}
}

func (h *liveHandler) handleHTTP(w http.ResponseWriter, r *http.Request, token pageToken, number uint64) {
	// Also for the page: a cache that keeps it must not give it to the client,
	// which asks the same address for JSON.
	w.Header().Add("Vary", "Accept")
	if wantsJSON(r) {
		w.Header().Set("Cache-Control", "no-store") // for the refusals too
	}

	// Handle HEAD request for capability check
	if r.Method == http.MethodHead {
		if isOld, _ := h.isOld(r.Context(), token.began); isOld {
			w.Header().Set(endedHeader, "1")
		}
		return
	}

	// A state-changing request must pass the WebSocket's origin check, before
	// any session or Mount work: otherwise a page on another origin could
	// dispatch actions over plain HTTP that it can't over the socket.
	if r.Method != http.MethodGet && !h.originAllowed(r) {
		http.Error(w, "Forbidden: request origin not allowed", http.StatusForbidden)
		return
	}

	userID, groupID, ok := h.identify(w, r)
	if !ok {
		return
	}

	if h.config.Template.config.Inspect != nil && r.Method == http.MethodPost && r.Header.Get("X-Lvt-Inspect") != "" {
		if answer, err := io.ReadAll(io.LimitReader(r.Body, inspect.MaxAnswer+1)); err == nil {
			h.answers(sessionName(groupID, r.URL.Path), answer)
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	setCookieIfNew(w, r, userID, groupID, h.config.CookieMaxAge)

	// A page load gives the browser a new page, so the next answer to a post has
	// the full page too. A post can come and go while this request runs, or come
	// before this function returns, so do it at both ends.
	if r.Method == http.MethodGet {
		h.dropHTTPPage(groupID)
		defer h.dropHTTPPage(groupID)
	}

	q := &pageRequest{
		h: h, w: w, r: r, token: token, userID: userID, groupID: groupID,
		connectReq: &openRequest{copy: withoutBody(r)}, query: send.QueryParamsToData(r),
	}
	if token.id == "" || !wantsJSON(r) {
		number = 0 // no answer can go over a WebSocket
	}
	defer h.closeTabs(&q.end, groupID, nil)
	asked := r.Context() // it ends when the browser does not wait any more
	// The action runs on the page with the WebSocket, so this request only asks for the right.
	var own *session.Connection
	if number != 0 {
		if own = h.connectionOf(token, userID, groupID); own != nil && !isSameLogin(own, r) {
			own = nil
		}
	}
	if own == nil && !q.open() || own != nil && q.mountRefuses() {
		return
	}
	ctx, queryData, connectReq := r.Context(), q.query, q.connectReq

	// Handle GET request
	if r.Method == http.MethodGet {
		if wantsJSON(r) {
			// JS client in HTTP mode: return initial tree as JSON
			tr := newTrace(h.config.Template, "http", "First tree").onSession(groupID, r.URL.Path)
			defer tr.finishLater()
			page := token.opened()
			page.hasEnded, page.began = page.hasEnded || q.connSt.ended, q.connSt.token.began
			if page.name == "" && isOfClient(r) { // after a redirect, for the next WebSocket of the client
				page.name = q.connSt.pageName
			}
			msg, err := h.config.Template.NewPage().update(q.connSt.state, q.connSt.getMessages(), send.Cause{Reply: &ResponseMetadata{
				Success:      true,
				Capabilities: h.config.Capabilities,
				Attributes:   h.config.Template.attributeCensus,
			}, Page: page.String()}, tr)
			writeUpdate(w, msg, err, tr)
			return
		}

		// Browser: return initial HTML page
		var loading *http.Request
		if q.isLoading {
			loading = r
			setFlashCookie(w, q.connSt.getFlashValues()) // a browser without JavaScript shows only the next page
		}
		to, copied := w, (*pageCopy)(nil)
		if h.config.Template.config.Inspect != nil {
			copied = &pageCopy{ResponseWriter: w}
			to = copied
		}
		writePage(to, http.StatusOK, h.config.Template, q.connSt.state, q.connSt.getMessages(), nil, q.connSt.nameInPage(), loading)
		if copied != nil {
			h.config.Template.config.Inspect.Offers(sessionName(groupID, r.URL.Path), offeredActions(copied.page.String(), h.config.Template.actionAttrs))
		}
		return
	}

	// Handle POST request for actions
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	readBefore := r.MultipartForm != nil // by middleware

	// Initialize upload registry for HTTP requests
	uploadRegistry := h.newUploadRegistry()

	ct := r.Header.Get("Content-Type")

	// Upload handshake over HTTP (WS-disabled fallback): the client posts the
	// upload_start JSON with the X-Lvt-Upload: start header when the socket isn't
	// open. Answer with the same UploadStartResponse the WS path produces so mode
	// dispatch + Direct presign work without a WebSocket. Gated on the header so
	// normal JSON action POSTs never pay a body read; the read is bounded since a
	// handshake is only small file-metadata.
	if r.Header.Get(uploadPhaseHeader) == "start" && strings.HasPrefix(ct, "application/json") {
		refusal, redirected := h.guardUpload(w, r, connectReq, userID, groupID, "upload_start", queryData)
		if redirected {
			return
		}
		body, readErr := io.ReadAll(io.LimitReader(r.Body, maxUploadHandshakeBytes))
		if readErr != nil {
			http.Error(w, "failed to read request body", http.StatusBadRequest)
			return
		}
		var response *upload.UploadStartResponse
		if refusal == nil {
			response, refusal = h.buildUploadStartResponse(body, "", uploadRegistry, true)
		}
		if refusal != nil {
			if response = upload.RefuseUploadStart(body, refusal.Error()); response == nil {
				status := http.StatusBadRequest
				if guard := (*actionRefusedError)(nil); errors.As(refusal, &guard) {
					status = http.StatusForbidden
				}
				http.Error(w, http.StatusText(status), status)
				return
			}
		} else if err := h.keepDirect(ctx, groupID, h.directPage(r), response); err != nil {
			if !isPanic(err) {
				slog.Error(directStoreFailed,
					slog.String("component", "upload_handler"),
					slog.String("upload_name", response.UploadName),
					slog.Any("error", err))
			}
			for i := range response.Entries {
				if e := &response.Entries[i]; e.External != nil {
					e.Valid, e.External, e.Error = false, nil, cannotTakeUpload
				}
			}
		}
		startJSON(w)
		if err := jsonutil.API.NewEncoder(w).Encode(response); err != nil {
			slog.Warn("Failed to write upload_start HTTP response",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
		}
		return
	}

	// Upload completion over HTTP (WS-disabled Direct, issue #448): after the
	// browser PUTs to the presigned URL, the client posts the entry metadata with
	// X-Lvt-Upload: complete. Reconstruct the completed entry into this request's
	// registry (the upload_start registry is gone) and dispatch the field's
	// upload_<field>_complete action through the normal HTTP path below — which
	// renders + persists + returns the tree, exactly like the WS completion.
	var body []byte // the message of the browser, for the record only
	var httpUploadCompleteAction string
	var httpUploadCompleteErrs []FieldError
	if r.Header.Get(uploadPhaseHeader) == "complete" && strings.HasPrefix(ct, "application/json") && len(h.config.UploadConfigs) > 0 {
		var readErr error
		body, readErr = io.ReadAll(io.LimitReader(r.Body, maxUploadHandshakeBytes))
		if readErr != nil {
			http.Error(w, "failed to read request body", http.StatusBadRequest)
			return
		}
		name, fieldErrs, buildErr := h.reconstructHTTPUploadComplete(ctx, body, groupID, h.directPage(r), uploadRegistry)
		if buildErr != nil {
			http.Error(w, buildErr.Error(), http.StatusBadRequest)
			return
		}
		// Dispatch the completion action even if every entry failed validation:
		// GetCompletedUploads then returns nothing, and the field errors are
		// surfaced below — same contract as the streaming-upload path, where the
		// follow-on action always runs and reads whatever uploads did succeed.
		httpUploadCompleteAction = fmt.Sprintf("upload_%s_complete", name)
		httpUploadCompleteErrs = fieldErrs
	}

	// A multipart POST stages or streams its file parts before the action
	// runs, so an upload passes the action guard before any part is read.
	// The action's name is in a part, so the guard sees "upload" here. The
	// action itself passes the guard again, by its own name, before it runs.
	folder := &uploadFolder{files: h.tempFileManager} // for the files of this request, if UploadConfig.Dir is empty
	if strings.HasPrefix(ct, "multipart/form-data") && len(h.config.UploadConfigs) > 0 {
		if err, redirected := h.guardUpload(w, r, connectReq, userID, groupID, "upload", nil); redirected {
			return
		} else if errors.Is(err, ErrNotFound) {
			h.notFound(w, r)
			return
		} else if err != nil {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		// A random name, and not the group ID: the browser can choose that text, and
		// two requests of one group can run at the same time.
		folder.name = rand.Text()
	}

	// Byte-level progress: wrap the multipart body before any parsing so both the
	// streaming (MultipartReader) and Tier-1 (ParseMultipartForm) paths broadcast
	// upload progress to connections in the group. ProgressReader is a pass-through
	// counter, so MultipartReader reads through it unaffected.
	var counted *countedBody
	if strings.HasPrefix(ct, "multipart/form-data") && !readBefore {
		counted = &countedBody{ReadCloser: r.Body}
		r.Body = counted
	}
	if strings.HasPrefix(ct, "multipart/form-data") && r.ContentLength > 0 && len(h.config.UploadConfigs) > 0 {
		pr := upload.NewProgressReader(r.Body, r.ContentLength)
		pr.OnProgress = func(bytesRead, total int64) { h.reportProgress(token, userID, groupID, bytesRead, total) }
		r.Body = pr
	}

	// Proxied streaming uploads: each file part is iterated via MultipartReader
	// (zero disk) and streamed straight to Controller.OnUpload, bypassing
	// ParseMultipartForm (which would stage large parts to os.TempDir).
	//
	// needsStreaming is static and true when ANY field is Proxied OR
	// Volume-with-Dir, so every multipart POST to this handler then takes the
	// streaming path — including requests carrying only Volume fields. That's
	// intentional: stageVolumePart stages those Volume parts to disk (retained
	// under Dir, the WS-disabled fallback for #449), and value parts are
	// reconstructed via BuildActionFromValues, so the outcome matches the
	// non-streaming path. The in-stream onFile classifier below keys on the
	// field's Mode directly (Proxied → stream to OnUpload), so a Volume part
	// routes to onStaged → stageVolumePart.
	streamingRequest := strings.HasPrefix(ct, "multipart/form-data") && h.needsStreaming

	var msg message
	var refusedFile error
	if streamingRequest {
		defer folder.endOfRequest()
		streamCtx := NewContext(r.Context(), "", nil).withConnectRequest(connectReq)
		streamCtx.shared.canEnd(h, endsNowhere)
		streamCtx = streamCtx.WithUserID(userID)
		streamCtx = streamCtx.WithGroupID(groupID)
		streamCtx = streamCtx.WithTopicSubscriber(h.topicSubscriberFor(nil, r, false))
		streamCtx = h.withHTTP(streamCtx, w, r)
		streamCtx = streamCtx.WithUploads(uploadRegistry)
		own := newLocalSession(h, groupID)
		own.life.Store(h.life(groupID))
		streamCtx = streamCtx.WithSession(own)

		var values map[string][]string
		var err error
		values, refusedFile, err = upload.StreamMultipart(r,
			func(field string) bool {
				c, ok := h.config.UploadConfigs[field] // Mode is never resolved
				return ok && c.Mode == uploadtypes.UploadModeProxied
			},
			func(part *multipart.Part, values map[string][]string) error {
				// Form fields seen before this file part are readable in OnUpload
				// (ordering invariant — see the UploadStreamer docstring).
				partMsg := send.BuildActionFromValues(values)
				partCtx := streamCtx.WithData(partMsg.Data).withSubmitter(partMsg.Submitter)
				return h.streamProxiedPart(part, uploadRegistry, partCtx)
			},
			// Staged sink: a Volume file part sharing a streaming request is
			// staged to disk rather than dropped (Direct/Preview carry no bytes
			// here, so non-Volume parts are skipped inside stageVolumePart).
			func(part *multipart.Part) error {
				return h.stageVolumePart(part, uploadRegistry, folder.name)
			},
		)
		if err != nil {
			removeKeptUploads(uploadRegistry, false)
			refuseBody(w, err)
			return
		}
		msg = send.BuildActionFromValues(values)
		// Unconditional here (unlike the else branch's Content-Type guard) because
		// streamingRequest already implies multipart/form-data.
		h.applyFormAction(&msg, h.config.State.Inner())
	} else if httpUploadCompleteAction != "" {
		// WS-disabled upload completion (#448): the entries were already
		// reconstructed above; dispatch the field's completion action. The body
		// was consumed building those entries, so there's nothing to parse here.
		msg = message{Action: httpUploadCompleteAction}
	} else {
		// net/http limits the values of a form, but not a JSON body.
		isForm := strings.HasPrefix(ct, "application/x-www-form-urlencoded") || strings.HasPrefix(ct, "multipart/form-data")
		if limit := h.config.Template.config.MaxMessageSize; limit > 0 && !isForm {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
			if isTooLarge(err) {
				refuseBody(w, err)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body)) // a body that ends too early is no valid JSON
		}

		// Parse message
		var err error
		if h.config.Template.config.Inspect != nil {
			msg, body, err = parseAndCopyAction(r)
		} else {
			msg, err = parseActionFromHTTP(r)
		}
		if err != nil {
			refuseBody(w, err)
			return
		}

		// Only a form can have no action. In JSON, an empty name is an unknown action.
		if isForm {
			h.applyFormAction(&msg, h.config.State.Inner())
		}

		// Tier 1 file uploads: extract multipart files into the upload registry.
		// ParseMultipartForm was already called by parseActionFromHTTP above,
		// so r.MultipartForm is populated. We iterate configured upload fields
		// and extract matching files.
		if strings.HasPrefix(ct, "multipart/form-data") && len(h.config.UploadConfigs) > 0 {
			if registry, ok := uploadRegistry.(*upload.Registry); ok {
				tempMgr, tempErr := upload.NewTempFileManager("")
				if tempErr != nil {
					slog.Warn("Failed to create temp file manager for multipart upload",
						slog.String("component", "live_handler"),
						slog.Any("error", tempErr))
				} else {
					folder.files = tempMgr
					defer folder.endOfRequest()
					for name := range h.config.UploadConfigs {
						u := registry.GetUpload(name)
						if u == nil {
							continue
						}
						upl, ok := u.(*upload.Upload)
						if !ok {
							continue
						}
						entries, err := upload.ParseMultipartUpload(r, name, upl.Config, folder.name, tempMgr)
						if err != nil {
							// No files for this field or parse error — not fatal
							slog.Debug("Multipart upload parse",
								slog.String("component", "live_handler"),
								slog.String("upload_name", name),
								slog.Any("result", err.Error()))
							continue
						}
						for _, entry := range entries {
							if err := upl.AddEntry(entry); err != nil {
								slog.Debug("Multipart upload entry rejected",
									slog.String("component", "live_handler"),
									slog.String("upload_name", name),
									slog.Any("error", err))
							}
						}
					}
				}
			}
		}
	}

	// These reserved actions are only for the WebSocket. Reject early
	// so HTTP clients get a clear "wrong transport" error, and not the one of an
	// unknown action.
	switch msg.Action {
	case actionNavigate, actionPing, actionFull:
		if msg.Action == actionFull && own != nil {
			break // the page asks its WebSocket, and wants the answer here
		}
		removeKeptUploads(uploadRegistry, false)
		http.Error(w, "action "+msg.Action+" is only supported over WebSocket", http.StatusBadRequest)
		return
	}

	msg.Dialog = msg.Dialog || r.Header.Get(dialogHeader) != ""
	// Merge query params with form data (form data takes precedence)
	msg.Data = send.MergeData(queryData, msg.Data)
	newTurn := func(transport string, n uint64) *turn {
		tr := newTrace(h.config.Template, transport, "")
		if transport == "http" {
			tr = tr.onSession(groupID, r.URL.Path)
		}
		tr = tr.asks(msg, body, max(int(r.ContentLength), len(body)))
		t := &turn{cause: causeAction, ctx: r.Context(), msg: msg, errs: fileErrors(refusedFile, httpUploadCompleteErrs), tr: tr}
		t.msg.N = n
		if httpUploadCompleteAction != "" {
			t.cause = causeUpload
			tr.kind("m5")
		} else {
			tr.kind("m7")
		}
		return t
	}

	// The parser of a form stops before the end of the body. Only after the end does
	// net/http see that the browser goes away. If middleware read the form, it can have
	// closed the body or taken it away.
	if !readBefore && (number != 0 || counted != nil && r.Context().Err() != nil) {
		_, err := io.CopyN(io.Discard, r.Body, 64<<10)
		if err == io.EOF || number == 0 {
			err = nil
		}
		if err == nil && counted != nil && !counted.isWhole(w, r) {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			removeKeptUploads(uploadRegistry, false)
			refuseBody(w, err)
			return
		}
	}

	// The body can take minutes, so the page can have a WebSocket now, or none any more.
	var waited *postedAction
	var beside, stranger *session.Connection // see postedAction
	newPosted := func() *postedAction {
		return &postedAction{
			turn: newTurn("websocket", number), request: r, opened: connectReq, w: w,
			uploads: uploadRegistry, folder: folder, ended: make(chan struct{}),
		}
	}
	if number != 0 {
		for conn := h.connectionOf(token, userID, groupID); conn != nil; conn = h.connectionOf(token, userID, groupID) {
			if !isSameLogin(conn, r) {
				stranger = conn
				break
			}
			own = conn
			waited = newPosted()
			if waited.run(conn) {
				defer waited.closeTabs(h, groupID)
				waited.answer(h)
				return
			}
			if conn.ClosedByApp.Load() {
				break
			}
			if conn.HasLeft() || waited.notRun {
				continue
			}
			if waited.isAgain { // the WebSocket brings the answer
				removeKeptUploads(uploadRegistry, false)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			beside = conn
			break
		}
		// The app closed the page, for example because the user signed out in the meantime.
		// Then the action must not run.
		if own != nil && own.ClosedByApp.Load() {
			removeKeptUploads(uploadRegistry, false)
			http.Error(w, "The page is closed", http.StatusServiceUnavailable)
			return
		}
		// The browser can be gone, for example after a reload, but the body is complete, so the
		// store and the app still work for this action.
		ctx, end := context.WithCancel(context.WithoutCancel(asked))
		defer end()
		if beside != nil {
			waited = newPosted() // the loop still has the one before, and will not run it
			ctx = waited.besideContext(beside)
		}
		r, connectReq = r.WithContext(ctx), connectReq.withContext(ctx)
		q.r, q.connectReq = r, connectReq
	}
	if msg.Action == actionFull {
		http.Error(w, "The page has no WebSocket", http.StatusGone)
		return
	}
	if q.connSt != nil {
		// The body of a large file needs a long time, and other actions can run meanwhile. A
		// usual form needs no second read of the store.
		if strings.HasPrefix(ct, "multipart/form-data") && (time.Since(q.opened) > quickBody || savesOf(q.groupID).Load() != q.saves) {
			h.takeChanges(q.connSt)
		}
	} else if !q.open() {
		removeKeptUploads(uploadRegistry, false)
		return
	}

	p := livePage{
		connState: q.connSt, h: h, uploads: uploadRegistry,
		userID: userID, path: r.URL.Path, opened: connectReq, request: r, browser: asked, w: w, waited: waited, beside: beside,
	}
	if beside != nil {
		waited.request, waited.opened = r, connectReq
		waited.runBeside(&p, q.start, token)
		return
	}
	if number != 0 { // the browser has a WebSocket, but not here
		q.connSt.ownTab, q.connSt.userID = token.String(), userID
	}
	h.answerAction(&p, newTurn("http", 0), token) // a request has only one answer, so the browser needs no number
	if stranger != nil {
		stranger.Behind.Store(true)
	}
}

// fileErrors gives the errors of the files of a request, by field. The action runs also with
// a refused file, and reads the files that are correct. refused is the error of a form, and
// ended are the errors at the end of a direct upload.
func fileErrors(refused error, ended []FieldError) map[string]string {
	errs := map[string]string{}
	if e, ok := refused.(*upload.ValidationError); ok {
		errs[e.Field] = e.Message
	} else if refused != nil {
		errs = actionErrors(refused)
	}
	for _, e := range ended {
		errs[e.Field] = e.Message
	}
	return errs
}

// answerAction runs the action of an HTTP request, and answers with the changes. A
// browser without JavaScript gets a page.
func (h *liveHandler) answerAction(p *livePage, t *turn, token pageToken) {
	defer h.closeTabs(&t.end, p.groupID, p.conn)
	before := p.state
	if p.ownTab != "" { // the browser shows the page of a WebSocket, so it needs the full one
		h.dropHTTPPage(p.groupID)
		defer h.dropHTTPPage(p.groupID)
	}
	res := p.run(t)
	if p.ownTab != "" && res.redirected == 0 { // the page can have a new WebSocket now
		h.leaveForm(token, &leftForm{
			owner: browserKey{p.groupID, p.userID}, login: loginOf(p.request), page: p.pageName, connSt: p.connState, uploads: p.uploads, request: p.browser,
		}, fieldsOf(before))
	}
	if p.waited != nil {
		p.waited.waits(false)
	}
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
		// The browser now shows this page, and not the last update.
		h.dropHTTPPage(p.groupID)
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

// answerUpdate answers the client with the changes.
func (h *liveHandler) answerUpdate(p *livePage, t *turn, res *outcome) {
	defer t.tr.finishLater()

	// The page of this session group. Its mutex puts the requests of one group
	// in order.
	cached, _ := h.httpPages.LoadOrStore(p.groupID, &httpPage{page: h.config.Template.NewPage()})
	entry := cached.(*httpPage)
	entry.lastAccessed.Store(time.Now().Unix())
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.stale.Swap(false) {
		entry.page = h.config.Template.NewPage()
	}
	entry.page.uploads = p.uploads
	p.page = entry.page
	// The time, so that the number also goes up after a restart of the server.
	entry.order = max(entry.order+1, uint64(time.Now().UnixMicro()))
	res.order = entry.order

	// The browser does not show what this page keeps, also after a panic. net/http takes a
	// small answer without an error also when the browser is gone, so ask the context.
	arrived := false
	defer func() {
		if !arrived || p.browser.Err() != nil {
			entry.stale.Store(true)
		}
	}()
	msg, _, err := p.message(t, res)
	arrived = writeUpdate(p.w, msg, err, t.tr)
}

// identify finds the user and the session group of a request, or answers the request
// and returns false.
func (h *liveHandler) identify(w http.ResponseWriter, r *http.Request) (userID, groupID string, ok bool) {
	auth := h.config.Authenticator
	if err := calledInRequest("Authenticator.Identify", func() (err error) {
		userID, err = auth.Identify(r)
		return err
	}); err != nil {
		logFailed(slog.LevelError, "Authentication failed", err)
		h.writeUnauthorized(w)
		return "", "", false
	}
	if err := calledInRequest("Authenticator.GetSessionGroup", func() (err error) {
		groupID, err = auth.GetSessionGroup(r, userID)
		return err
	}); err != nil {
		logFailed(slog.LevelError, "Failed to get session group", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return "", "", false
	}
	return userID, groupID, true
}

// originAllowed is false after a panic of the check.
func (h *liveHandler) originAllowed(r *http.Request) bool {
	if h.config.OriginCheck == nil {
		return true
	}
	var allowed bool
	err := calledInRequest("CheckOrigin", func() error { allowed = h.config.OriginCheck(r); return nil })
	if err == nil && !allowed {
		slog.Warn("HTTP action origin rejected",
			slog.String("component", "live_handler"),
			slog.String("origin", r.Header.Get("Origin")),
			slog.String("method", r.Method))
	}
	return allowed
}

func isTooLarge(err error) bool {
	tooLarge := new(http.MaxBytesError)
	return errors.As(err, &tooLarge) || errors.Is(err, multipart.ErrMessageTooLarge)
}

// refuseBody answers a request whose body the server cannot read. No action runs,
// because a part of a form must not replace the whole data of the user.
func refuseBody(w http.ResponseWriter, err error) {
	status, text := http.StatusBadRequest, err.Error()
	switch {
	case isTooLarge(err):
		status = http.StatusRequestEntityTooLarge
	case isOfServer(err):
		slog.Error("Failed to write a part of a request to a file",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		status, text = http.StatusInternalServerError, cannotTakeUpload
	}
	http.Error(w, text, status)
}

// countedBody counts the bytes of a form that core reads.
type countedBody struct {
	io.ReadCloser
	n int64
}

func (b *countedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	return n, err
}

// isWhole reports whether core read each byte of the body, after its end. When the limit of
// http.TimeoutHandler ends a request, net/http throws a part of the body away while core still
// reads it. The parser then finds the end of the form, but the middle of a file is missing.
// Without a length, only a writer that belongs to net/http shows that nobody else answered.
func (b *countedBody) isWhole(w http.ResponseWriter, r *http.Request) bool {
	if r.Context().Err() == nil {
		return true
	}
	if r.ContentLength > 0 {
		return b.n == r.ContentLength
	}
	return !errors.Is(http.NewResponseController(w).EnableFullDuplex(), http.ErrNotSupported)
}

// isOfServer reports whether err is of a file on the server. It has the path.
func isOfServer(err error) bool {
	var file *fs.PathError
	return errors.As(err, &file)
}

// dropHTTPPage makes the next answer to a post of this group have the full page.
// It does not wait for the lock of the page, because a post can hold it while it
// writes to a slow browser.
func (h *liveHandler) dropHTTPPage(groupID string) {
	if entry, ok := h.httpPages.Load(groupID); ok {
		entry := entry.(*httpPage)
		entry.stale.Store(true)
		if entry.mu.TryLock() { // nobody needs the old copy, so free its memory
			entry.page = h.config.Template.NewPage()
			entry.mu.Unlock()
		}
	}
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
		w.Header().Add("Vary", "Sec-Fetch-Dest, Referer, "+pageHeader)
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

const tooManyRequests = "Too many requests. Please slow down."

// writeRefusal answers an action that changes nothing on the page. The browser
// holds the form until its answer comes. The tree is empty and not null, because
// the client reads it.
func writeRefusal(conn outlet, action, field, text string, answers uint64, tr *updateTrace) error {
	b, _, err := send.Encode(&treeNode{}, send.Cause{Reply: &ResponseMetadata{Errors: map[string]string{field: text}, Action: action}, Answers: answers}, send.Outside{}, 0)
	if err != nil {
		return err
	}
	rule, err := conn.Deliver(WSTextMessage, b, true)
	tr.refuses(b, rule, err)
	return err
}

// pageError is the message for an update that the template cannot make, if the update is no
// reply. The client gives it to the app as the event lvt:error, and the page stays as it is.
type pageError struct {
	Type    string `json:"type"` // always "error"
	Code    string `json:"code"` // always "render"
	Message string `json:"message"`
	Answers uint64 `json:"answers,omitempty"` // the action that caused the update
}

func writePageError(conn outlet, isReply bool, answers uint64, tr *updateTrace) error {
	b, err := jsonutil.API.Marshal(pageError{Type: "error", Code: "render", Message: pageErrorText, Answers: answers})
	if err != nil {
		return err
	}
	rule, err := conn.Deliver(WSTextMessage, b, isReply)
	tr.saysError(b, rule, err)
	return err
}

// writeUpdate answers an HTTP request of the client with the update msg, or with the
// error of the page. It returns false when the browser misses an update that the server
// already keeps.
func writeUpdate(w http.ResponseWriter, msg []byte, err error, tr *updateTrace) bool {
	if err != nil {
		renderFailed(w, err)
		return true
	}
	startJSON(w)
	if err := tr.send(msg, func(msg []byte) (string, error) { _, err := w.Write(append(msg, '\n')); return "t1", err }); err != nil {
		slog.Warn("Failed to write update",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return false
	}
	return true
}

// newUploadRegistry returns a registry for one connection or HTTP request,
// with each declared upload set up after the app's UploadResolver.
func (h *liveHandler) newUploadRegistry() uploadRegistry {
	registry := newUploadRegistry()
	for name := range h.config.UploadConfigs {
		config, _ := h.uploadConfig(name)
		if err := registry.CreateUpload(name, config); err != nil {
			slog.Warn("Failed to create upload",
				slog.String("component", "live_handler"),
				slog.String("upload_name", name),
				slog.Any("error", err))
		}
	}
	return registry
}

// =============================================================================
// Controller+State Pattern Helpers
// =============================================================================

// cloneStateTyped creates a typed clone using the State interface.
// Returns the underlying value (not the State wrapper).
// This ensures state contains only pure data (serialization = purity marker).
func (h *liveHandler) cloneStateTyped() (interface{}, error) {
	if h.config.State == nil {
		return nil, fmt.Errorf("no state configured")
	}

	// Serialize the initial state
	var data []byte
	err := called("MarshalBinary", func() (err error) {
		data, err = h.config.State.MarshalBinary()
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("failed to serialize initial state: %w", err)
	}

	// Get the type of the inner value
	innerVal := h.config.State.Inner()
	innerType := reflect.TypeOf(innerVal)
	if innerType.Kind() == reflect.Pointer {
		innerType = innerType.Elem()
	}

	// Create new instance
	newStatePtr := reflect.New(innerType)

	// Deserialize into it (JSON since that's what jsonState uses)
	if err := called("UnmarshalJSON", func() error { return jsonutil.API.Unmarshal(data, newStatePtr.Interface()) }); err != nil {
		return nil, fmt.Errorf("failed to deserialize state: %w", err)
	}

	// Return the dereferenced value (to match method signatures)
	return newStatePtr.Elem().Interface(), nil
}

// tabSync carries what one action needs to tell the session's other tabs
// that it changed a sync field. beginTabSync makes it before the action
// runs; persist saves the state after it and sends the sync.
type tabSync struct {
	h      *liveHandler
	connSt *connState
	path   string
	origin *session.Connection // nil for an HTTP request
	before []uint64            // the fields before the action, see fieldPrint; nil sends no sync
	state  any                 // before the action
}

// beginTabSync records the fields of connSt's state before an action. A
// WebSocket knows them from its last save. An HTTP request encodes them here, because
// Mount can have changed them, and only a change of the action counts. It
// leaves before nil when no tab can follow: the state has no sync field, or the
// session has no other local connection and no broadcaster reaches other
// instances.
func (h *liveHandler) beginTabSync(p *livePage) tabSync {
	connSt, origin := p.connState, p.socket()
	ts := tabSync{h: h, connSt: connSt, path: p.path, origin: origin, state: connSt.state}
	ofForm := p.w != nil && (origin != nil || connSt.ownTab != "")
	if h.persistable == nil || !h.persistable.HasSyncFields() && !ofForm {
		return ts
	}
	if _, remote := h.config.PubSubBroadcaster.(pubsub.GroupActionBroadcaster); remote || ofForm ||
		h.persistable.HasSyncFields() && len(h.registry.GetByGroupExcept(connSt.groupID, origin)) > 0 {
		ts.before = connSt.known.prints
		if p.conn == nil || ts.before == nil {
			if fields, err := h.encodeFields(connSt.groupID, connSt.state); err == nil {
				ts.before = fields.prints
				fields.free()
			}
		}
	}
	return ts
}

// persist saves connSt's state after the action. If the action changed a sync field,
// the session's other tabs of the same page get the reserved __sync__
// action, so each takes the stored sync fields and re-runs Mount. If the action came over
// HTTP and its own tab is on a different server, this tab takes each field that changed. A
// failed save sends no sync: the store still holds the old fields, and a tab that took
// them could lose a newer value of its own.
func (ts tabSync) persist(ctx context.Context) {
	h, connSt := ts.h, ts.connSt
	if !h.saveFields(ctx, connSt, ts.state) || ts.before == nil {
		return
	}
	data := map[string]interface{}{}
	var changed []string
	for i, f := range h.persistable.PersistFields() {
		if ts.before[i] == connSt.known.prints[i] {
			continue
		}
		changed = append(changed, f.jsonName)
		if f.sync {
			data[syncPageKey], data[syncPathKey] = connSt.pageName, ts.path
		}
	}
	connSt.changed = changed
	if len(data) > 0 {
		enqueueSync(h.registry.GetByGroupExcept(connSt.groupID, ts.origin), connSt.pageName, ts.path)
	}
	if len(changed) > 0 && connSt.ownTab != "" {
		data[syncTabKey], data[syncUserKey], data[syncFieldsKey] = connSt.ownTab, connSt.userID, changed
	}
	if len(data) == 0 {
		return
	}
	if gab, ok := h.config.PubSubBroadcaster.(pubsub.GroupActionBroadcaster); ok {
		err := called(pubSubCall, func() error { return gab.PublishGroupAction(connSt.groupID, actionSync, data) })
		logFailed(slog.LevelWarn, "Failed to publish tab sync to PubSub", err, slog.String("group_id", connSt.groupID))
	}
}

// The data of a tab sync says which page changed, so only its tabs follow. A server
// before the page names reads and sends only the path. The other three are for the tab
// whose request changed the fields: its page token and its user, and the names of the fields.
const (
	syncPageKey   = "page"
	syncPathKey   = "path"
	syncTabKey    = "tab"
	syncUserKey   = "user"
	syncFieldsKey = "fields"
)

// syncTabs takes the tab sync of a different server.
func (h *liveHandler) syncTabs(conns []*session.Connection, groupID string, data map[string]interface{}) {
	text := func(key string) string { v, _ := data[key].(string); return v }
	if tab := text(syncTabKey); tab != "" {
		token := parsePageToken(tab, h.config.Template.name, "")
		if own := h.connectionOf(token, text(syncUserKey), groupID); own != nil {
			conns = slices.DeleteFunc(slices.Clone(conns), func(c *session.Connection) bool { return c == own })
			req := &session.DispatchRequest{Action: actionSync, Data: map[string]interface{}{syncFieldsKey: data[syncFieldsKey]}}
			if !own.TryEnqueueDispatch(req) { // no other sync has the same fields, so it cannot merge
				go own.EnqueueDispatchWait(context.Background(), req)
			}
		}
	}
	if page, path := text(syncPageKey), text(syncPathKey); page != "" || path != "" {
		enqueueSync(conns, page, path)
	}
}

// syncedFields gives the names of the fields that a tab takes beside those with sync.
func syncedFields(data map[string]interface{}) []string {
	switch fields := data[syncFieldsKey].(type) {
	case []string:
		return fields
	case []interface{}: // from JSON
		names := make([]string, 0, len(fields))
		for _, f := range fields {
			if name, ok := f.(string); ok {
				names = append(names, name)
			}
		}
		return names
	}
	return nil
}

// enqueueSync queues the reserved __sync__ action on the connections of the page. Its name
// also keeps another handler that shares the session and the broadcaster from following a
// change that is not its own.
func enqueueSync(conns []*session.Connection, page, path string) {
	for _, conn := range conns {
		if conn.PageName == page || page == "" && conn.Path == path {
			enqueueTopicAction(conn, &session.DispatchRequest{Action: actionSync})
		}
	}
}

// syncFromStore replaces the sync fields of connSt's state with the session's
// stored ones, and also the fields with the given names. It reports false when the store
// holds nothing to take.
func (h *liveHandler) syncFromStore(connSt *connState, names ...string) bool {
	found, err := h.takeFromStore(connSt, func(_ int, f persistFieldInfo, _ uint64) bool { return f.sync || slices.Contains(names, f.jsonName) })
	connSt.over = connSt.over || err == errSessionOver
	if err == nil && !found && h.persistable != nil {
		slog.Warn("Tab sync found no stored persist fields; instances that share a broadcaster must share a SessionStore",
			slog.String("component", "live_handler"),
			slog.String("group_id", connSt.groupID))
	}
	return found
}

// takeFromStore replaces the fields of connSt's state that take accepts with the stored
// ones. take gets the place of the field and the print of its stored value, which is 0 if
// the store has none. found is false when the store holds nothing to take.
func (h *liveHandler) takeFromStore(connSt *connState, take func(i int, f persistFieldInfo, stored uint64) bool) (found bool, err error) {
	if h.persistable == nil {
		return false, nil
	}
	known := connSt.known
	store := coreStore{h.config.SessionStore}
	name := store.session(connSt.groupID)
	r, err := store.get(context.Background(), name, known.id)
	if err != nil {
		logFailed(slog.LevelError, "Failed to read stored fields", err,
			slog.String("group_id", connSt.groupID))
		return false, err
	}
	if r.version != 0 && r.origin != known.origin {
		// Maybe the session ended, and it is the record of the next person.
		end, err := store.ended(context.Background(), name)
		if err != nil || known.isAfter(end) {
			return false, cmp.Or(err, errSessionOver)
		}
	}
	var merged any
	err = called("UnmarshalJSON", func() error {
		raw, err := r.fields()
		if found = len(raw) > 0; err != nil || !found {
			return err
		}
		if r.origin == known.origin && r.version < known.version {
			// The store lost what this tab knows, see knownFields.meet. The next save repairs it.
			merged = connSt.state
			return nil
		}
		fields := h.persistable.PersistFields()
		taken := make(map[int]bool, len(fields))
		for i, f := range fields {
			var print uint64
			if value, ok := raw[f.jsonName]; ok {
				print = fieldPrint(value)
			}
			taken[f.index] = take(i, f, print)
		}
		isTaken := func(f persistFieldInfo) bool { return taken[f.index] }
		known.know(&r, raw, fields, isTaken)
		merged, err = h.persistable.MergeFields(connSt.state, raw, isTaken)
		return err
	})
	if err != nil {
		logFailed(slog.LevelError, "Failed to merge stored fields", err,
			slog.String("group_id", connSt.groupID))
		return false, err
	}
	if found {
		connSt.state, connSt.known = merged, known
	}
	return found, nil
}

// processTopicPublishes drains pending ctx.Publish requests to topic
// subscribers. Called at the post-action, post-saveFields site so a
// reconciler that re-reads the group-keyed session store sees the
// originator's committed write (persist-before-publish ordering — a hard
// requirement).
func (h *liveHandler) processTopicPublishes(excludeConn *session.Connection, pubs []topicPublish) {
	for _, p := range pubs {
		h.dispatchToTopic(p.Topic, excludeConn, p.Action, p.Data)
	}
}

// dispatchToTopic fans out one Publish to the local subscribers of a topic and
// (when a PubSubBroadcaster is wired) republishes it for cross-instance
// delivery. Each receiver runs the action against its OWN state via
// socket.fromServer — that is what makes the per-connection-state/
// reconciler guarantee free (no merge machinery). segmentMatch must be passed
// in: internal/session cannot import the root package (import cycle), and nil +
// pattern subscribers panics by design (Phase 0 contract — never a silent
// exact-only degradation).
func (h *liveHandler) dispatchToTopic(topic string, excludeConn *session.Connection, action string, data map[string]interface{}) {
	// Local fan-out: every local subscriber runs the action against its OWN
	// state via socket.fromServer. Kind is KindAction (the only v1 value),
	// set explicitly as a forward-compat placeholder.
	conns := h.registry.GetByTopicExcept(topic, excludeConn, segmentMatch)
	for _, conn := range conns {
		enqueueTopicAction(conn, &session.DispatchRequest{Action: action, Data: data, Kind: session.KindAction, Topic: topic})
	}

	// Remote fan-out: publish to Redis over the single exact channel
	// livetemplate:topic:{name} for other instances. The publishing instance's
	// own SUBSCRIBE round-trips its message back, but RedisBroadcaster.handleMessage
	// drops same-instance messages (InstanceID filter) so local connections are
	// not double-dispatched.
	if tab, ok := h.config.PubSubBroadcaster.(pubsub.TopicActionBroadcaster); ok {
		logFailed(slog.LevelWarn, "Failed to publish topic action to PubSub", called(pubSubCall, func() error { return tab.PublishToTopic(topic, action, data) }),
			slog.String("topic", topic),
			slog.String("action", action))
	}

	slog.Debug("Dispatched publish to topic",
		slog.String("component", "live_handler"),
		slog.String("topic", topic),
		slog.String("action", action),
		slog.Int("local_connections", len(conns)))
}

// enqueueTopicAction queues a topic action on conn. If the queue is full, only the last
// request of each action waits for room, so a busy page still reloads. For a remount and a
// sync this loses nothing, because each run works against the latest data.
func enqueueTopicAction(conn *session.Connection, req *session.DispatchRequest) {
	if req.Action == actionRemount || req.Action == actionSync {
		conn.EnqueueDispatchMerged(req)
		return
	}
	conn.EnqueueDispatch(req)
}

// requestUploadConfig returns the configuration the request's upload
// registry resolved when it was created, so every part of one request is
// checked against the same limits even if the resolver's answer changes.
func (h *liveHandler) requestUploadConfig(reg uploadRegistry, name string) (uploadtypes.UploadConfig, bool) {
	if u, ok := reg.GetUpload(name).(*upload.Upload); ok {
		return u.Config, true
	}
	return h.uploadConfig(name)
}

// uploadConfig returns the configuration for a declared upload, after the
// app's UploadResolver, if any. The declared Mode, External and Dir always
// win, because startup decisions depend on them.
func (h *liveHandler) uploadConfig(name string) (uploadtypes.UploadConfig, bool) {
	declared, ok := h.config.UploadConfigs[name]
	if !ok || h.config.uploadResolver == nil {
		return declared, ok
	}
	var c uploadtypes.UploadConfig
	err := called("UploadResolver", func() error { c = h.config.uploadResolver(name, declared); return nil })
	if isPanic(err) {
		return declared, true
	}
	if err == nil && (c.MaxFileSize < 0 || c.MaxEntries < 0 || c.ChunkSize < 0) {
		// A negative MaxFileSize would mean no limit: fail closed instead.
		err = fmt.Errorf("negative limit (MaxFileSize %d, MaxEntries %d, ChunkSize %d)", c.MaxFileSize, c.MaxEntries, c.ChunkSize)
	}
	if err != nil {
		slog.Warn("UploadResolver failed; using the declared config",
			slog.String("component", "live_handler"),
			slog.String("upload_name", name),
			slog.Any("error", err))
		return declared, true
	}
	c.Mode, c.External, c.Dir = declared.Mode, declared.External, declared.Dir
	return c, true
}

// Close ends every connection subscribed to topic. See LiveHandler.Close.
//
// It does not go through the dispatch queue, which drops a request when a
// connection's queue is full: a revocation must not fail open. Local
// subscribers are closed directly. Other instances get the reserved
// __close__ action, which handleTopicActionMessage also applies directly, and
// a failure to reach them is returned.
func (h *liveHandler) Close(topic, reason string) error {
	if err := validatePublishTopic(topic); err != nil {
		return err
	}
	for _, conn := range h.closeTargets(topic) {
		closeByServer(conn, WSCloseByServer, reason)
	}
	if tab, ok := h.config.PubSubBroadcaster.(pubsub.TopicActionBroadcaster); ok {
		if err := called(pubSubCall, func() error {
			return tab.PublishToTopic(topic, actionClose, map[string]interface{}{"reason": reason})
		}); err != nil {
			return fmt.Errorf("livetemplate: Close reached local connections but not other instances: %w", err)
		}
	}
	return nil
}

// closeTargets returns the connections Close ends for topic. For a user
// topic that is every connection of the user, subscribed or not (#588):
// only the user's own connections can subscribe to it, and a developer
// wildcard such as "*" must not be closed with them.
func (h *liveHandler) closeTargets(topic string) []*session.Connection {
	if userID, ok := userTopicID(topic); ok {
		return h.registry.GetByUser(userID)
	}
	return h.registry.GetByTopicExcept(topic, nil, segmentMatch)
}

// closeGrace is how long a connection closed by LiveHandler.Close has to
// flush its close frame before the server closes the socket itself.
const closeGrace = 500 * time.Millisecond

// closeByServer sends the close frame and then force-closes the connection,
// so a client that ignores the frame cannot keep the session open.
func closeByServer(connection *session.Connection, code int, reason string) {
	connection.ClosedByApp.Store(true)
	if err := connection.Send(WSCloseMessage, WSFormatCloseMessage(code, reason)); err != nil {
		slog.Debug("close frame not sent; the socket closes without its code",
			slog.String("component", "live_handler"), slog.Int("code", code), slog.Any("error", err))
	}
	time.AfterFunc(closeGrace, func() { _ = connection.Close() })
}

// Remount re-runs Mount on every connection subscribed to topic and sends
// each one its diff. Use it when data a page loads in Mount changed outside
// livetemplate (a database hook, a webhook, a job), so the page needs no
// separate refresh action that repeats the loading code.
func (h *liveHandler) Remount(topic string) error {
	if err := validatePublishTopic(topic); err != nil {
		return err
	}
	h.dispatchToTopic(topic, nil, actionRemount, nil)
	return nil
}

// Publish is the out-of-band entry point (LiveHandler.Publish): same topic
// fan-out as ctx.Publish but with no Context. Validation mirrors ctx.Publish
// (empty checks; developer-grammar for non-lvt: topics; lvt: permitted on the
// send side without a SelfTopic()-equality check — anti-spoof is Subscribe-side
// only, §3). It runs NO ACL (send-side ungated, §3) and NO recursion guard
// (not inside a dispatched action — there is no Context to have one). There is
// no sender connection, so excludeConn is nil (every subscriber receives it).
//
// The symmetry-collision slog.Warn (the ctx.Publish footgun guard for
// copy-pasted client scaffolds reusing a wired action name) is intentionally
// NOT emitted here: out-of-band Publish is deliberate trusted server code, not
// a scaffold, and there is no per-Context template binding to resolve a
// client-wired name set against. (Recorded in learnings/phase-2.md.)
//
// Unlike ctx.Publish there is no action/saveFields cycle to order against:
// an out-of-band caller is responsible for committing any state mutation
// before calling Publish (the same contract any external mutation has), so the
// dispatch happens immediately rather than being queued for a post-action
// drain.
func (h *liveHandler) Publish(topic, action string, data map[string]interface{}) error {
	if err := validatePublishAction(action); err != nil {
		return err
	}
	if err := validatePublishTopic(topic); err != nil {
		return err
	}

	h.dispatchToTopic(topic, nil, action, data)
	return nil
}

// validatePublishAction rejects an empty action and the reserved names that
// Remount and Close send, so a Publish cannot impersonate them.
func validatePublishAction(action string) error {
	switch action {
	case "":
		return fmt.Errorf("livetemplate: cannot Publish with an empty action")
	case actionRemount, actionClose:
		return fmt.Errorf("livetemplate: action %q is reserved; use LiveHandler.Remount or Close", action)
	case actionSync, actionLeft, actionEndSession, actionChanged:
		return fmt.Errorf("livetemplate: action %q is reserved", action)
	}
	return nil
}

// validatePublishTopic applies the send-side topic rules shared by Publish,
// ctx.Publish, Remount and Close.
func validatePublishTopic(topic string) error {
	if topic == "" {
		return fmt.Errorf("livetemplate: cannot Publish to an empty topic")
	}
	// Publish targets a concrete topic; "*" is Subscribe-only (same rule as ctx.Publish — reject, don't panic GetByTopicExcept).
	if isPatternTopic(topic) {
		return fmt.Errorf("livetemplate: cannot Publish to wildcard pattern %q — publish to a concrete topic; patterns are Subscribe-only", topic)
	}
	if !isReservedTopic(topic) {
		return validateDeveloperTopic(topic)
	}
	return nil
}

// spawnAsyncWork launches a goroutine for an Async continuation. The goroutine
// runs work under a context tied to parent and to the connection's lifetime; on completion it
// enqueues the result onto DispatchChan as KindAsyncCompletion, and waits there
// while the queue is full. answers is the number of the action.
func spawnAsyncWork(parent context.Context, connection *session.Connection, cont asyncContinuation, answers uint64) {
	go func() {
		ctx, cancel := context.WithCancel(parent)
		go func() {
			select {
			case <-connection.Done():
				cancel()
			case <-ctx.Done():
			}
		}()
		defer cancel()
		runAsyncWork(ctx, cont, func(done *session.AsyncCompletion) {
			// Skip apply if the connection closed or the session ended during work.
			select {
			case <-connection.Done():
				return
			case <-parent.Done():
				return
			default:
			}
			done.Stopped = parent.Done()
			// The wait ends with the connection, so it needs no ctx, whose Done costs
			// an allocation when the work was fast.
			connection.EnqueueDispatchWait(context.Background(), &session.DispatchRequest{
				Kind: session.KindAsyncCompletion, Answers: answers, Async: done,
			})
		})
	}()
}

// runAsyncWork runs the work and gives its result to end, also after a panic and after
// runtime.Goexit, because "Loading" must end.
func runAsyncWork(ctx context.Context, cont asyncContinuation, end func(*session.AsyncCompletion)) {
	done := &session.AsyncCompletion{Err: errPanicked, Apply: cont.apply, From: cont.from}
	returned := false
	defer func() {
		if !returned {
			slog.Error("The work of an Async ended with runtime.Goexit",
				slog.String("component", "live_handler"))
		}
		end(done)
	}()
	done.Err = called("Async", func() (err error) {
		done.Result, err = cont.work(ctx)
		return err
	})
	returned = true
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

// httpPageSweepLoop periodically removes the pages of HTTP browsers, to prevent
// unbounded memory growth. In persistent mode, evicts entries whose session no
// longer exists in the SessionStore. In ephemeral mode (no SessionStore), evicts
// entries idle for longer than the configured ephemeralSweepTTL.
func (h *liveHandler) httpPageSweepLoop() {
	ticker := time.NewTicker(sweepInterval(h.persistable == nil, h.ephemeralSweepTTL))
	defer ticker.Stop()

	for {
		select {
		case <-h.shutdownChan:
			return
		case <-ticker.C:
			h.sweepStaleHTTPPages()
			h.refreshTabs()
		}
	}
}

func (h *liveHandler) sweepStaleHTTPPages() {
	sweptSessions := make(map[string]struct{})

	if h.persistable == nil {
		// No persist fields: no SessionStore to check. Evict entries idle longer than the TTL.
		cutoff := time.Now().Add(-h.ephemeralSweepTTL).Unix()
		h.httpPages.Range(func(key, value any) bool {
			groupID := key.(string)
			entry := value.(*httpPage)
			if entry.lastAccessed.Load() < cutoff {
				h.httpPages.Delete(groupID)
				sweptSessions[groupID] = struct{}{}
			}
			return true
		})
	} else {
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
		h.httpPages.Range(func(key, _ any) bool {
			if groupID := key.(string); !isActive(groupID) {
				h.httpPages.Delete(groupID)
				sweptSessions[groupID] = struct{}{}
			}
			return true
		})
		h.openedPages.Range(func(key, page any) bool {
			if groupID := key.(string); page.(openedPage).at.Before(started.Add(-time.Minute)) && !isActive(groupID) {
				h.openedPages.CompareAndDelete(groupID, page)
			}
			return true
		})
		h.shared.clean(isActive)
	}

	if len(sweptSessions) > 0 {
		slog.Debug("Swept the pages of stale HTTP sessions",
			slog.Int("sessions", len(sweptSessions)))
	}
}

// actionRefusedError marks an action the handler's action guard refused.
type actionRefusedError struct{ err error }

func (e *actionRefusedError) Error() string { return e.err.Error() }
func (e *actionRefusedError) Unwrap() error { return e.err }

// guardAction runs the handler's action guard for an action a client sent,
// and returns its refusal wrapped in actionRefusedError, or nil.
func (h *liveHandler) guardAction(ctx *Context) error {
	if h.actionGuard == nil {
		return nil
	}
	ctx.shared.inGuard = true
	defer func() { ctx.shared.inGuard = false }()
	if err := ctx.called("WithActionGuard", func() error { return h.actionGuard(ctx) }); err != nil {
		return &actionRefusedError{err: err}
	}
	return nil
}

// guardUpload runs the action guard for an upload over HTTP. If the guard sends the
// browser to a different page, this is the answer to the request.
func (h *liveHandler) guardUpload(w http.ResponseWriter, r *http.Request, connectReq *openRequest, userID, groupID, action string, data map[string]interface{}) (refusal error, redirected bool) {
	if h.actionGuard == nil {
		return nil, false
	}
	ctx := NewContext(r.Context(), action, data).withConnectRequest(connectReq)
	ctx.shared.canEnd(h, endsNowhere)
	ctx = h.withHTTP(ctx.WithUserID(userID).WithGroupID(groupID), w, r)
	return h.guardAction(ctx), ctx.didRedirect()
}

// dispatch runs an action and records it. An action of a client goes through the guard,
// but an action without a method never costs the work of the guard.
func (h *liveHandler) dispatch(state interface{}, ctx *Context, guard bool) (interface{}, error) {
	start := h.metrics.Now()
	controller := reflect.ValueOf(h.config.Controller)
	method := getMethodIndexNewSignature(controller.Type(), reflect.TypeOf(state), ctx.Action())
	if method < 0 {
		h.recordAction(start, errNoAction)
		return state, errNoAction
	}
	if guard && h.actionGuard != nil {
		if err := h.guardAction(ctx); err != nil {
			return state, err
		}
		start = h.metrics.Now()
	}
	var newState interface{}
	err := ctx.called(ctx.Action(), func() (err error) {
		newState, err = callAction(controller.Method(method), state, ctx)
		return err
	})
	if m := findFieldErrorMap(err); len(m) > 0 {
		slog.Debug("action error became field errors",
			slog.String("component", "live_handler"),
			slog.String("action", ctx.Action()),
			slog.Any("error", err))
		err = m
	}
	h.recordAction(start, err)
	return newState, err
}

// recordAction counts one processed action. An error counts toward the error
// total unless it is a validation result (FieldError, MultiError) or a missing
// method: a browser can send any name.
func (h *liveHandler) recordAction(start time.Time, err error) {
	if h.metrics == nil {
		return
	}
	h.metrics.ActionProcessed(time.Since(start))
	if err == nil || err == errNoAction {
		return
	}
	var fieldErr FieldError
	var multiErr MultiError
	if errors.As(err, &fieldErr) || errors.As(err, &multiErr) {
		return
	}
	h.metrics.ErrorEncountered()
}

// writeUnauthorized sends a 401 response, adding WWW-Authenticate if the
// authenticator implements ChallengeAuthenticator (e.g., BasicAuthenticator).
func (h *liveHandler) writeUnauthorized(w http.ResponseWriter) {
	if ca, ok := h.config.Authenticator.(ChallengeAuthenticator); ok {
		_ = calledInRequest("Authenticator.WWWAuthenticate", func() error {
			w.Header().Set("WWW-Authenticate", ca.WWWAuthenticate())
			return nil
		})
	}
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}

// sendPage sends the update after a message that no turn runs, as the start of an upload.
// rule is the one of list m that applies to this message.
func (h *liveHandler) sendPage(conn *session.Connection, rule string, state interface{}, messages map[string]string) error {
	page, ok := conn.Page.(*Page)
	if !ok {
		return fmt.Errorf("the connection has no page")
	}
	tr := newTrace(h.config.Template, "websocket", "Push").on(conn.Serial)
	tr.kind(rule)
	defer tr.finish()
	cause := send.Cause{Uploads: !page.behind}
	page.pending = page.isLoading()
	msg, err := page.update(state, messages, cause, tr)
	if err == nil {
		page.shown = state
	}
	defer conn.WriteNow() // more code can run in this turn
	return deliver(conn, conn, true, msg, err, cause, tr)
}

// outlet takes a message for the page: the WebSocket, or the answer to a request.
type outlet interface {
	Deliver(messageType int, data []byte, isReply bool) (rule string, err error)
}

// deliver sends an update, or tells the browser that the template has an error. isReply
// says if the message can wait for space in the queue. A browser that waits for a reply
// gets a refusal. If no action caused the error, the browser hears of it only one time,
// until an update works again: a Stream can have many events in a second.
func deliver(conn *session.Connection, out outlet, isReply bool, msg []byte, err error, cause send.Cause, tr *updateTrace) error {
	if err != nil && cause.Reply != nil {
		slog.Error("Template update execution failed",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		cause.Reply.Success, cause.Reply.Errors = false, map[string]string{"_general": pageErrorText}
		return writeRefusal(out, cause.Reply.Action, "_general", pageErrorText, cause.Answers, tr)
	}
	page, _ := conn.Page.(*Page)
	if err != nil {
		if cause.Answers == 0 && page.told {
			return err
		}
		page.told = page.told || cause.Answers == 0
		return errors.Join(err, writePageError(out, isReply, cause.Answers, tr))
	}
	page.told = false
	slog.Debug("sendUpdate",
		slog.String("component", "live_handler"),
		slog.Int("payload_bytes", len(msg)),
	)

	return tr.send(msg, func(msg []byte) (string, error) {
		if c, ok := out.(*session.Connection); ok {
			return c.DeliverAfterTurn(WSTextMessage, msg, isReply)
		}
		return out.Deliver(WSTextMessage, msg, isReply)
	})
}

// handleGroupActionMessage handles incoming group action messages from other instances.
//
// This is called by the RedisBroadcaster when a group action message is received from
// a remote instance. It enqueues the action dispatch on all local connections in the
// target group via their DispatchChan, ensuring state mutations happen in each
// connection's event loop goroutine.
// Note: own-instance messages are already filtered by RedisBroadcaster.handleMessage
// before routing here. No InstanceID check needed.
func (h *liveHandler) handleGroupActionMessage(msg *pubsub.GroupActionMessage) error {
	if msg.Action == actionEndSession {
		go h.process.endedElsewhere(msg.GroupID, msg.Data) // it reads the store, and other messages wait here
		return nil
	}
	connections := h.registry.GetByGroup(msg.GroupID)
	if len(connections) == 0 {
		slog.Debug("No local connections for group action",
			slog.String("component", "pubsub_handler"),
			slog.String("group_id", msg.GroupID),
			slog.String("action", msg.Action))
		return nil
	}

	if msg.Action == actionSync {
		h.syncTabs(connections, msg.GroupID, msg.Data)
		return nil
	}

	for _, conn := range connections {
		conn.EnqueueDispatch(&session.DispatchRequest{
			Action: msg.Action,
			Data:   msg.Data,
		})
	}

	slog.Debug("Enqueued group action for local connections",
		slog.String("component", "pubsub_handler"),
		slog.String("group_id", msg.GroupID),
		slog.String("action", msg.Action),
		slog.Int("connection_count", len(connections)))

	return nil
}

// handleTopicActionMessage handles incoming topic action messages from other
// instances. Called by the RedisBroadcaster when a "topic_action" message is
// received from a remote instance: it resolves the concrete topic to the local
// deduped subscriber set (exact ∪ matching patterns) and enqueues the action on
// each connection's DispatchChan, so each receiver runs it against its OWN
// state via socket.fromServer (the reconciler guarantee, cross-instance).
//
// excludeConn is nil: the publisher's sender-exclusion (use case I) is applied
// on the ORIGINATING instance's local fan-out (dispatchToTopic); the sending
// connection does not exist on this receiving instance. Own-instance messages
// are already dropped by RedisBroadcaster.handleMessage (InstanceID filter)
// before routing here, so the publisher's own subscribers are not
// double-dispatched.
func (h *liveHandler) handleTopicActionMessage(msg *pubsub.GroupActionMessage) error {
	if msg.Topic == changedTopic {
		changedElsewhere(msg.Data)
		return nil
	}
	if msg.Action == actionClose {
		// A revocation from another instance: close directly, never through
		// the queue that can drop it (see liveHandler.Close).
		reason, _ := msg.Data["reason"].(string)
		for _, conn := range h.closeTargets(msg.Topic) {
			closeByServer(conn, WSCloseByServer, reason)
		}
		return nil
	}

	connections := h.registry.GetByTopicExcept(msg.Topic, nil, segmentMatch)
	if len(connections) == 0 {
		slog.Debug("No local connections for topic action",
			slog.String("component", "pubsub_handler"),
			slog.String("topic", msg.Topic),
			slog.String("action", msg.Action))
		return nil
	}

	for _, conn := range connections {
		enqueueTopicAction(conn, &session.DispatchRequest{
			Action: msg.Action,
			Data:   msg.Data,
			Kind:   session.KindAction,
			Topic:  msg.Topic,
		})
	}

	slog.Debug("Enqueued topic action for local connections",
		slog.String("component", "pubsub_handler"),
		slog.String("topic", msg.Topic),
		slog.String("action", msg.Action),
		slog.Int("connection_count", len(connections)))

	return nil
}

// handleServerActionMessage handles incoming server action messages from other instances.
//
// The RedisBroadcaster's receive loop calls it. Like group and topic actions,
// it enqueues the action on each of the user's local connections, so each one
// runs it in its own event loop against its own state. Running the action
// here would leave that event loop's state stale, and a ctx.Subscribe inside
// the action would wait on the receive loop that is running it.
func (h *liveHandler) handleServerActionMessage(msg *pubsub.ServerActionMessage) error {
	connections := h.registry.GetByUser(msg.UserID)
	if len(connections) == 0 {
		slog.Debug("No local connections for server action",
			slog.String("component", "pubsub_handler"),
			slog.String("user_id", msg.UserID),
			slog.String("action", msg.Action))
		return nil
	}

	for _, conn := range connections {
		conn.EnqueueDispatch(&session.DispatchRequest{
			Action: msg.Action,
			Data:   msg.Data,
		})
	}

	slog.Debug("Enqueued server action for local connections",
		slog.String("component", "pubsub_handler"),
		slog.String("user_id", msg.UserID),
		slog.String("action", msg.Action),
		slog.Int("connection_count", len(connections)))

	return nil
}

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

// MetricsHandler returns an HTTP handler that exports Prometheus metrics.
func (h *liveHandler) MetricsHandler() http.Handler {
	if h.metricsExporter == nil {
		return http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Only allow GET requests
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Set content type for Prometheus text format
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")

		// Write metrics
		if err := h.metricsExporter.WriteMetrics(w); err != nil {
			slog.Error("Error writing metrics",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
	})
}

// handleUploadAction routes upload-related WebSocket actions to appropriate handlers.
// Returns (handled=true, err) if this was an upload action, (handled=false, nil) otherwise.
func (h *liveHandler) handleUploadAction(ctx context.Context, rawData []byte, msg message, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) (bool, error) {
	switch msg.Action {
	case "upload_start", "upload_chunk", "upload_complete", "cancel_upload":
		// handled below
	default:
		return false, nil // Not an upload action
	}

	// No blanket temp-manager requirement: only Volume mode stages to disk, and
	// its handshake branch guards a nil manager. Direct/Proxied/Preview need no
	// local filesystem, so their handshake/complete actions work without one.

	switch msg.Action {
	case "upload_start":
		return true, h.handleUploadStart(ctx, rawData, state, uploadRegistry, connection)
	case "upload_chunk":
		return true, h.handleUploadChunk(rawData, state, uploadRegistry, connection)
	case "upload_complete":
		return true, h.handleUploadComplete(ctx, rawData, state, uploadRegistry, connection)
	default: // cancel_upload — gate switch above guarantees only upload actions reach here
		return true, h.handleCancelUpload(rawData, uploadRegistry, connection)
	}
}

const (
	// uploadPhaseHeader names the upload handshake phase ("start" or "complete")
	// on an HTTP request (the WS-disabled fallback), so normal JSON action POSTs
	// are never probed.
	uploadPhaseHeader = "X-Lvt-Upload"
	// maxUploadHandshakeBytes bounds the handshake body read — it carries only
	// small file metadata, never file bytes.
	maxUploadHandshakeBytes = 1 << 20

	cannotTakeUpload = "the server cannot take this upload now"
)

// streamProxiedPart streams one Proxied file part straight to Controller.OnUpload
// with zero local-disk staging, then records the result as a completed upload
// entry (ExternalRef set by the handler via SetResult) so the follow-on action
// reads it via ctx.GetCompletedUploads. Accept is validated from the header
// before any bytes are read; MaxFileSize is enforced mid-stream by LimitGuard.
func (h *liveHandler) streamProxiedPart(part *multipart.Part, uploadRegistry uploadRegistry, ctx *Context) error {
	field := part.FormName()
	cfg, _ := h.requestUploadConfig(uploadRegistry, field)

	if err := upload.ValidateFileHeader(part, cfg); err != nil {
		return err
	}

	streamer, ok := h.config.Controller.(UploadStreamer)
	if !ok {
		return &upload.ValidationError{Field: field, Message: "controller does not implement OnUpload for streaming uploads"}
	}

	entryID, err := upload.GenerateEntryID()
	if err != nil {
		return fmt.Errorf("failed to generate entry ID: %w", err)
	}

	entry := &uploadtypes.UploadEntry{
		ID:         entryID,
		ClientName: part.FileName(),
		ClientType: part.Header.Get("Content-Type"),
		ClientSize: -1,
	}

	guard := upload.NewLimitGuard(part, cfg.MaxFileSize)
	up := &UploadPart{
		Reader:     guard,
		Field:      field,
		Filename:   entry.ClientName,
		ClientType: entry.ClientType,
		ClientSize: -1,
		entry:      entry,
	}

	err = ctx.called("OnUpload", func() error { return streamer.OnUpload(up, ctx) })
	if err == nil {
		dropWorkOfOnUpload(ctx)
	} else {
		// Preserve an app-targeted error (it may name a different field); surface
		// everything else — including ErrUploadTooLarge and opaque backend errors
		// — on this upload's field rather than as a general banner.
		switch err.(type) {
		case FieldError, MultiError, *upload.ValidationError:
			return err
		}
		if errors.Is(err, uploadtypes.ErrUploadTooLarge) {
			return &upload.ValidationError{Field: field, Message: fmt.Sprintf("file exceeds maximum size of %d bytes", cfg.MaxFileSize)}
		}
		return &upload.ValidationError{Field: field, Message: err.Error()}
	}

	entry.ClientSize = guard.Count()
	entry.Valid = true
	entry.Done = true
	entry.Progress = 100

	// The bytes have already been streamed to OnUpload, so a registry-lookup
	// miss here is a real failure (an orphaned upload), surfaced as a field error.
	return recordUploadEntry(uploadRegistry, field, entry)
}

// dropWorkOfOnUpload writes to the log that core does not do what OnUpload asked for.
// OnUpload has no state, and the action comes after it.
func dropWorkOfOnUpload(ctx *Context) {
	drop := func(name string, n int) {
		if n > 0 {
			slog.Warn(name+" calls inside OnUpload are ignored",
				slog.String("component", "upload_handler"), slog.Int("dropped", n))
		}
	}
	drop("Publish", len(ctx.pendingTopicPublishes()))
	drop("Async()", len(ctx.pendingAsyncOps()))
	drop("Stream()", len(ctx.pendingStreamOps()))
}

// findUpload returns the upload of a field, or a field error.
func findUpload(uploadRegistry uploadRegistry, field string) (*upload.Upload, error) {
	reg, ok := uploadRegistry.(*upload.Registry)
	if !ok {
		return nil, &upload.ValidationError{Field: field, Message: "invalid upload registry type"}
	}
	upl, ok := reg.GetUpload(field).(*upload.Upload)
	if !ok {
		return nil, &upload.ValidationError{Field: field, Message: fmt.Sprintf("upload %q not configured", field)}
	}
	return upl, nil
}

// recordUploadEntry adds a completed entry to its upload in the registry,
// mapping any lookup/validation failure to a field error.
func recordUploadEntry(uploadRegistry uploadRegistry, field string, entry *uploadtypes.UploadEntry) error {
	upl, err := findUpload(uploadRegistry, field)
	if err != nil {
		return err
	}
	if addErr := upl.AddEntry(entry); addErr != nil {
		return &upload.ValidationError{Field: field, Message: addErr.Error()}
	}
	return nil
}

// reconstructHTTPUploadComplete handles the end of a Direct upload without a
// WebSocket (issue #448). Each HTTP request has a fresh registry, so the entry of
// upload_start is gone. The browser sends the address that it uploaded to, and the
// SessionStore has the file for which the server gave this address. An address that
// this session did not get on this page for this field is an error, and no action sees
// it: an app can open the address on the server. It returns the name of the field and
// the errors to show before the completion action runs.
func (h *liveHandler) reconstructHTTPUploadComplete(ctx context.Context, body []byte, groupID, page string, uploadRegistry uploadRegistry) (string, []FieldError, error) {
	msg, err := upload.ParseUploadCompleteHTTPMessage(body)
	if err != nil {
		return "", nil, err
	}
	var fieldErrs []FieldError
	failed := func(err error) {
		fieldErrs = append(fieldErrs, FieldError{Field: msg.UploadName, Message: err.Error()})
	}
	u, err := findUpload(uploadRegistry, msg.UploadName)
	if err == nil {
		err = validateDirectCount(len(msg.Entries), u.Config)
	}
	if err != nil {
		failed(err)
		return msg.UploadName, fieldErrs, nil
	}
	var unknown []upload.CompletedEntryMeta
	store := coreStore{h.config.SessionStore}
	ended, storeErr := store.mark(ctx, store.session(groupID))
	for _, meta := range msg.Entries {
		file, err := h.directUpload(ctx, directFileKey(groupID, page, msg.UploadName, meta.Ref, meta.ClientName))
		if err != nil {
			storeErr = err
		}
		if file.ID == "" || storeErr != nil || !versionTime(file.version).After(versionTime(ended)) { // an address from before a sign-out
			unknown = append(unknown, meta)
			continue
		}
		if u.GetEntry(file.ID) != nil { // the same file two times
			if file.ID, err = upload.GenerateEntryID(); err != nil {
				return msg.UploadName, fieldErrs, err
			}
		}
		if err := recordUploadEntry(uploadRegistry, msg.UploadName, &uploadtypes.UploadEntry{
			ID:          file.ID,
			ClientName:  meta.ClientName,
			ClientType:  file.Type,
			ClientSize:  meta.Size,
			ExternalRef: meta.Ref,
			Done:        true,
			Progress:    100,
		}); err != nil {
			failed(err)
		}
	}
	if len(unknown) > 0 {
		if !isPanic(storeErr) {
			slog.Warn("Refused the address of a direct upload: this session did not get it on this page for this field and file name, or it is too old. Several servers must share one SessionStore",
				slog.String("component", "upload_handler"),
				slog.String("upload_name", msg.UploadName),
				slog.Int("files", len(unknown)),
				slog.Any("store_error", storeErr))
		}
		id, err := upload.GenerateEntryID()
		if err != nil {
			return msg.UploadName, fieldErrs, err
		}
		u.AddRefused(&uploadtypes.UploadEntry{ID: id, ClientName: unknown[0].ClientName, Error: errUnknownUpload.Error()})
		failed(errUnknownUpload)
	}
	return msg.UploadName, fieldErrs, nil
}

// stageVolumePart writes a Volume file part that shares a streaming (Proxied)
// request to disk — retained under Dir, or in the folder of the request —
// instead of dropping it. Non-Volume parts (Direct/Preview carry no bytes here)
// are skipped. MaxFileSize/Accept are enforced as on the WS-chunk path.
func (h *liveHandler) stageVolumePart(part *multipart.Part, uploadRegistry uploadRegistry, uploadDir string) error {
	field := part.FormName()
	cfg, ok := h.requestUploadConfig(uploadRegistry, field)
	if !ok || cfg.Mode != uploadtypes.UploadModeVolume {
		return nil
	}
	if err := upload.ValidateFileHeader(part, cfg); err != nil {
		return err
	}

	entryID, err := upload.GenerateEntryID()
	if err != nil {
		return fmt.Errorf("failed to generate entry ID: %w", err)
	}

	dstPath, err := h.newUploadFile(cfg.Dir, uploadDir, field, entryID)
	if err != nil {
		return &upload.ValidationError{Field: field, Message: err.Error()}
	}

	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return &upload.ValidationError{Field: field, Message: noUploadFile(field, err).Error()}
	}
	guard := upload.NewLimitGuard(part, cfg.MaxFileSize)
	_, copyErr := io.Copy(dst, guard)
	closeErr := dst.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		removeUploadFile(dstPath)
		if errors.Is(err, uploadtypes.ErrUploadTooLarge) {
			return &upload.ValidationError{Field: field, Message: fmt.Sprintf("file exceeds maximum size of %d bytes", cfg.MaxFileSize)}
		}
		if isOfServer(err) {
			return &upload.ValidationError{Field: field, Message: noUploadFile(field, err).Error()}
		}
		return err // the request ended too early, or is too large
	}

	entry := &uploadtypes.UploadEntry{
		ID:         entryID,
		ClientName: part.FileName(),
		ClientType: part.Header.Get("Content-Type"),
		ClientSize: guard.Count(),
		TempPath:   dstPath,
		Valid:      true,
		Done:       true,
		Progress:   100,
	}
	if err := recordUploadEntry(uploadRegistry, field, entry); err != nil {
		// The bytes are already written; if the entry can't be recorded, remove
		// the file so a retained Dir upload doesn't leak (the WS-chunk handshake
		// does the same on AddEntry failure).
		removeUploadFile(dstPath)
		return err
	}
	return nil
}

// handleUploadStart processes upload_start action from WebSocket client.
// Client sends file metadata, server creates upload entries and responds with entry IDs.
func (h *liveHandler) handleUploadStart(ctx context.Context, rawData []byte, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) error {
	// An upload starts staging files, so it passes the action guard first.
	if h.actionGuard != nil {
		guardCtx := NewContext(context.Background(), "upload_start", nil).withConnectRequest(state.opened)
		guardCtx.shared.canEnd(h, endsNowhere)
		guardCtx = guardCtx.WithUserID(connection.UserID).WithGroupID(connection.GroupID)
		if err := h.guardAction(guardCtx); err != nil {
			h.refuseUploadStart("m5", rawData, err.Error(), state, uploadRegistry, connection)
			return err
		}
	}
	// A new choice of files replaces the ones that failed.
	changed := false
	if startMsg, err := upload.ParseUploadStartMessage(rawData); err == nil {
		if u, err := findUpload(uploadRegistry, startMsg.UploadName); err == nil {
			changed = u.RemoveFailed()
		}
	}

	response, err := h.buildUploadStartResponse(rawData, state.uploadDir, uploadRegistry, false)
	if err != nil {
		h.refuseUploadStart("m5", rawData, err.Error(), state, uploadRegistry, connection)
		return err
	}
	// This connection knows the address. But the client uses HTTP for the end of the
	// upload if the connection is gone then.
	h.keepDirectLater(ctx, connection.GroupID, h.directPage(state.opened.r), response)

	if err := replyUploadStart(connection, response); err != nil {
		return err
	}

	// The client creates the new entries from this response, so the page needs
	// an update only to take an old error away or to show a new one.
	changed = changed || slices.ContainsFunc(response.Entries, func(e upload.UploadEntryInfo) bool { return !e.Valid })
	if changed {
		return h.sendPage(connection, "m5", state.state, state.getMessages())
	}
	return nil
}

// refuseUploadStart answers an upload_start that core cannot take, and shows the reason at
// the field. Without an answer, the client waits, and takes the answer to its next choice
// for this one. rule is the one of list m that applies to the message. It reports whether the
// message is an upload_start with the name of a field.
func (h *liveHandler) refuseUploadStart(rule string, rawData []byte, reason string, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) bool {
	response := upload.RefuseUploadStart(rawData, reason)
	if response == nil {
		return false
	}
	changed := keepRefusal(uploadRegistry, response)
	err := replyUploadStart(connection, response)
	if err == nil && changed {
		err = h.sendPage(connection, rule, state.state, state.getMessages())
	}
	if err != nil {
		slog.Warn("Cannot answer the start of an upload",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
	}
	return true
}

// keepRefusal puts the entry of a refused choice in place of the ones that failed before,
// and reports whether the page needs an update. A browser above the rate limit gets no
// update for each message.
func keepRefusal(uploadRegistry uploadRegistry, response *upload.UploadStartResponse) bool {
	u, err := findUpload(uploadRegistry, response.UploadName)
	if err != nil {
		return false // the app did not declare the field
	}
	refused := response.Entries[0]
	if refused.Error == tooManyRequests && u.GetError() == tooManyRequests {
		return false
	}
	u.RemoveFailed()
	u.AddRefused(&uploadtypes.UploadEntry{ID: refused.EntryID, ClientName: refused.ClientName, Error: refused.Error})
	return true
}

func replyUploadStart(connection *session.Connection, response *upload.UploadStartResponse) error {
	data, err := jsonutil.API.Marshal(response)
	if err != nil {
		return fmt.Errorf("failed to marshal upload_start response: %w", err)
	}
	if err := connection.Reply(WSTextMessage, data); err != nil {
		return fmt.Errorf("failed to send upload_start response: %w", err)
	}
	return nil
}

// buildUploadStartResponse checks the files of an upload_start and makes the answer,
// which the caller sends. A refused file has an entry in the registry with the reason, so
// that the page can show it. overHTTP is true without a WebSocket.
func (h *liveHandler) buildUploadStartResponse(rawData []byte, uploadDir string, uploadRegistry uploadRegistry, overHTTP bool) (*upload.UploadStartResponse, error) {
	// Parse upload_start message from raw transport data
	startMsg, err := upload.ParseUploadStartMessage(rawData)
	if err != nil {
		slog.Warn("Cannot read the start of an upload",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
		return nil, errors.New(cannotTakeUpload)
	}

	uploadInstance, err := findUpload(uploadRegistry, startMsg.UploadName)
	if err != nil {
		return nil, err
	}

	mode := uploadInstance.Config.Mode

	// Validate file count
	files := startMsg.Files
	countErr := upload.ValidateCount(len(files), uploadInstance.Config)
	if overHTTP && mode == uploadtypes.UploadModeDirect {
		countErr = validateDirectCount(len(files), uploadInstance.Config)
	}
	if countErr != nil {
		files = files[:1] // one entry has the reason for all, because the message can name very many
	}

	// Create upload entries for each file
	response := &upload.UploadStartResponse{
		UploadName: startMsg.UploadName,
		ChunkSize:  max(uploadInstance.Config.ChunkSize, 0),
		Entries:    make([]upload.UploadEntryInfo, 0, len(files)),
	}

	add := uploadInstance.Adder()
	for _, fileMeta := range files {
		entryID, err := upload.GenerateEntryID()
		if err != nil {
			return nil, fmt.Errorf("failed to generate entry ID: %w", err)
		}
		entry := &uploadtypes.UploadEntry{
			ID:         entryID,
			ClientName: fileMeta.Name,
			ClientType: fileMeta.Type,
			ClientSize: fileMeta.Size,
		}
		info := upload.UploadEntryInfo{
			EntryID:    entryID,
			ClientName: fileMeta.Name,
			AutoUpload: uploadInstance.Config.AutoUpload,
			Mode:       mode.String(),
		}
		refusal := countErr
		if refusal == nil {
			info.External, refusal = h.takeFile(uploadInstance, entry, add, uploadDir, overHTTP)
			info.ClientType = entry.ClientType
		}
		if refusal != nil {
			info.Error = refusal.Error()
			entry.Valid, entry.Error = false, info.Error
			uploadInstance.AddRefused(entry)
		}
		info.Valid = refusal == nil
		response.Entries = append(response.Entries, info)
	}

	return response, nil
}

// takeFile checks one file of an upload_start, and prepares what its mode needs before
// the bytes come. add is the Adder of the message. The user sees the text of the error.
func (h *liveHandler) takeFile(u *upload.Upload, entry *uploadtypes.UploadEntry, add func(*uploadtypes.UploadEntry) error, uploadDir string, overHTTP bool) (*upload.ExternalUploadMeta, error) {
	if entry.ClientSize == 0 {
		return nil, &upload.ValidationError{Field: "size", Message: "the file is empty"}
	}
	switch u.Config.Mode {
	case uploadtypes.UploadModeDirect:
		return presign(u, entry, add)

	case uploadtypes.UploadModeProxied:
		// The bytes come in a request of their own, and streamProxiedPart makes the entry
		// that counts.
		return nil, upload.ValidateEntry(entry, u.Config)

	case uploadtypes.UploadModePreview:
		// The file stays on the device. The app gets only its name, type and size.
		if err := upload.ValidateEntry(entry, u.Config); err != nil {
			return nil, err
		}
		entry.Preview, entry.Done, entry.Progress = true, true, 100
		return nil, add(entry)

	default: // UploadModeVolume
		if overHTTP {
			// stageVolumePart makes the file when the bytes come. Nothing would remove a file
			// from here, because each request has its own registry.
			return nil, upload.ValidateEntry(entry, u.Config)
		}
		return nil, h.stageUpload(u, entry, add, uploadDir)
	}
}

// presign gets the address in the storage to which the browser sends the file.
func presign(u *upload.Upload, entry *uploadtypes.UploadEntry, add func(*uploadtypes.UploadEntry) error) (*upload.ExternalUploadMeta, error) {
	if u.Config.External == nil {
		return nil, errors.New("direct upload mode requires an External presigner")
	}
	var meta uploadtypes.UploadMeta
	err := called("Presigner", func() (err error) {
		meta, err = u.Config.External.Presign(entry)
		return err
	})
	if isPanic(err) {
		return nil, err
	}
	if err != nil {
		if text := fieldErrorText(err); text != "" {
			return nil, errors.New(text)
		}
		slog.Error("Failed to get the address of an upload",
			slog.String("component", "upload_handler"),
			slog.String("upload_name", u.Name),
			slog.Any("error", err))
		return nil, errors.New(cannotTakeUpload)
	}
	entry.ExternalRef = meta.URL
	if err := add(entry); err != nil {
		return nil, err
	}
	return &upload.ExternalUploadMeta{
		Uploader: meta.Uploader,
		URL:      meta.URL,
		Fields:   meta.Fields,
		Headers:  meta.Headers,
	}, nil
}

// fieldErrorText returns the text that an app wrote for its user, or "" if err is no
// field error.
func fieldErrorText(err error) string {
	var one FieldError
	if errors.As(err, &one) {
		return one.Message
	}
	var many MultiError
	errors.As(err, &many)
	texts := make([]string, len(many))
	for i, e := range many {
		texts[i] = e.Message
	}
	return strings.Join(texts, "; ")
}

// stageUpload makes the file to which handleUploadChunk adds the bytes. With Dir it stays
// there, and the app owns it. If not, it goes with the folder of the connection.
func (h *liveHandler) stageUpload(u *upload.Upload, entry *uploadtypes.UploadEntry, add func(*uploadtypes.UploadEntry) error, uploadDir string) error {
	var err error
	if entry.TempPath, err = h.newUploadFile(u.Config.Dir, uploadDir, u.Name, entry.ID); err != nil {
		return err
	}
	if err := add(entry); err != nil {
		removeUploadFile(entry.TempPath)
		return err
	}
	return nil
}

// newUploadFile makes an empty file in dir, or in the folder temp of the server if dir is
// empty. The user can see the text of the error.
func (h *liveHandler) newUploadFile(dir, temp, field, entryID string) (path string, err error) {
	if dir != "" {
		path, err = upload.CreateRetainedFile(dir, field, entryID)
	} else if tfm, ok := h.tempFileManager.(*upload.TempFileManager); ok && tfm != nil {
		path, err = tfm.CreateTempFile(temp, entryID)
	} else {
		return "", errors.New("uploads unavailable: temp file manager not initialized")
	}
	if err != nil {
		return "", noUploadFile(field, err)
	}
	return path, nil
}

// noUploadFile puts err into the log, because it has a path of the server, and returns
// the error for the user.
func noUploadFile(field string, err error) error {
	slog.Error("Failed to write the file of an upload",
		slog.String("component", "upload_handler"),
		slog.String("upload_name", field),
		slog.Any("error", err))
	return errors.New(cannotTakeUpload)
}

// findUploadEntry returns an entry and the upload it belongs to, or nil.
func findUploadEntry(registry *upload.Registry, entryID string) (*upload.Upload, *uploadtypes.UploadEntry) {
	for _, u := range registry.GetAllUploads() {
		if entry := u.GetEntry(entryID); entry != nil {
			return u, entry
		}
	}
	return nil, nil
}

// takeUploadMessage reports whether a message belongs to an upload that the
// server accepted, and takes it from the budget of this upload. It reads the
// message only while an upload has a budget. Without one, a message that the
// rate limit refuses costs no JSON parsing.
func takeUploadMessage(data []byte, uploads uploadRegistry) bool {
	registry, ok := uploads.(*upload.Registry)
	if !ok {
		return false
	}
	all := registry.GetAllUploads()
	open := false
	for _, u := range all {
		open = open || u.HasBudget()
	}
	if !open {
		return false
	}
	var msg struct {
		Action     string   `json:"action"`
		UploadName string   `json:"upload_name"`
		EntryID    string   `json:"entry_id"`
		EntryIDs   []string `json:"entry_ids"`
	}
	if err := jsonutil.API.Unmarshal(data, &msg); err != nil {
		return false
	}
	switch msg.Action {
	case "upload_chunk", "cancel_upload":
		for _, u := range all {
			if u.TakeMessage(msg.EntryID, msg.Action == "cancel_upload") {
				return true
			}
		}
	case "upload_complete":
		u := all[msg.UploadName]
		if u == nil || len(msg.EntryIDs) == 0 {
			return false
		}
		free := true
		for _, id := range msg.EntryIDs {
			free = u.TakeMessage(id, true) && free
		}
		return free
	}
	return false
}

// failUpload ends an upload that cannot become whole. Its file goes, and its
// entry stays with the error until the next upload to the same field.
func failUpload(u *upload.Upload, entry *uploadtypes.UploadEntry) {
	removeUploadFile(u.File(entry))
	_ = u.UpdateEntry(entry.ID, func(e *uploadtypes.UploadEntry) {
		e.Valid = false
		e.Error = e.ClientName + " did not arrive complete, upload it again"
		e.TempPath = ""
	})
}

// removeUploadFile removes the file at a path, if there is one.
func removeUploadFile(path string) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		slog.Warn("Failed to remove upload file",
			slog.String("component", "upload_handler"),
			slog.String("path", path),
			slog.Any("error", err))
	}
}

// removeUploadFolder removes the files of one connection or one request. files is nil
// for an app whose uploads need no such folder.
func removeUploadFolder(files uploadTempFileManager, name string) {
	if files == nil {
		return
	}
	if err := files.RemoveSession(name); err != nil {
		slog.Warn("Failed to remove an upload folder",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
	}
}

// removeKeptUploads removes files from the folders of the app (UploadConfig.Dir) that no
// action got: all files of a refused request, or the parts of files that a closed
// connection leaves.
func removeKeptUploads(uploads uploadRegistry, onlyParts bool) {
	registry, ok := uploads.(*upload.Registry)
	if !ok {
		return
	}
	for _, u := range registry.GetAllUploads() {
		for _, entry := range u.GetEntries() {
			if onlyParts && entry.Done {
				continue
			}
			if u.Config.Dir != "" {
				removeUploadFile(u.File(entry))
			}
		}
	}
}

// appendChunk adds a chunk to the file of an entry. MaxFileSize was checked
// against the announced size, so the file never gets more bytes than that.
// Only in Volume mode is this file from core: a presigner can set TempPath to a file of the app.
func appendChunk(u *upload.Upload, entry *uploadtypes.UploadEntry, chunkBase64 string) (written int, err error) {
	if u.Config.Mode != uploadtypes.UploadModeVolume {
		return 0, fmt.Errorf("a field in %s mode takes no chunks", u.Config.Mode)
	}
	chunk, err := base64.StdEncoding.DecodeString(chunkBase64)
	if err != nil {
		return 0, fmt.Errorf("failed to decode chunk: %w", err)
	}
	if len(chunk) == 0 {
		return 0, errors.New("the chunk is empty")
	}
	if entry.BytesRecv+int64(len(chunk)) > entry.ClientSize {
		return 0, fmt.Errorf("more bytes than the announced %d", entry.ClientSize)
	}
	file, err := os.OpenFile(entry.TempPath, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return 0, fmt.Errorf("failed to open upload file: %w", err)
	}
	written, err = file.Write(chunk)
	// A buffered write can fail here.
	if err := errors.Join(err, file.Close()); err != nil {
		return 0, fmt.Errorf("failed to write chunk: %w", err)
	}
	return written, nil
}

// handleUploadChunk processes upload_chunk action from WebSocket client.
// Client sends base64-encoded chunk data, server decodes and appends to temp file.
func (h *liveHandler) handleUploadChunk(rawData []byte, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) error {
	// Parse upload_chunk message from raw WebSocket data
	chunkMsg, err := upload.ParseUploadChunkMessage(rawData)
	if err != nil {
		return fmt.Errorf("invalid upload_chunk message: %w", err)
	}

	// Type assert to get concrete Registry type
	registry, ok := uploadRegistry.(*upload.Registry)
	if !ok {
		return fmt.Errorf("invalid upload registry type")
	}

	targetUpload, entry := findUploadEntry(registry, chunkMsg.EntryID)
	if entry == nil {
		return fmt.Errorf("entry %q not found in any upload", chunkMsg.EntryID)
	}

	if entry.Error != "" {
		return nil // The client sent this chunk before it saw the error.
	}
	if !entry.Valid || entry.Done {
		return fmt.Errorf("entry %q takes no chunks (done: %t)", chunkMsg.EntryID, entry.Done)
	}

	written, err := appendChunk(targetUpload, entry, chunkMsg.ChunkBase64)
	if err != nil {
		failUpload(targetUpload, entry)
		sendErr := h.sendPage(connection, "m5", state.state, state.getMessages())
		return errors.Join(fmt.Errorf("upload %q ended by a chunk: %w", entry.ID, err), sendErr)
	}

	// Update entry progress
	err = targetUpload.UpdateEntry(chunkMsg.EntryID, func(e *uploadtypes.UploadEntry) {
		e.BytesRecv += int64(written)
		if e.ClientSize > 0 {
			e.Progress = int((e.BytesRecv * 100) / e.ClientSize)
		}
	})
	if err != nil {
		return fmt.Errorf("failed to update entry: %w", err)
	}

	// Broadcast progress update to this connection only
	progressMsg := &upload.UploadProgressMessage{
		Type:       "upload_progress",
		UploadName: targetUpload.Name,
		EntryID:    entry.ID,
		ClientName: entry.ClientName,
		Progress:   entry.Progress,
		BytesRecv:  entry.BytesRecv,
		BytesTotal: entry.ClientSize,
	}

	progressBytes, err := upload.SerializeUploadProgressMessage(progressMsg)
	if err != nil {
		slog.Warn("Failed to serialize progress message",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
		return nil // Don't fail chunk processing due to progress message error
	}

	if err := writeUpdateWebSocket(connection, progressBytes); err != nil {
		slog.Warn("Failed to send progress update",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
		// Don't fail - progress updates are best-effort
	}

	return nil
}

// handleUploadComplete processes upload_complete action from WebSocket client.
// Client indicates all chunks sent, server marks entries as done and calls ConsumeUpload.
func (h *liveHandler) handleUploadComplete(ctx context.Context, rawData []byte, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) error {
	// Parse upload_complete message from raw WebSocket data
	completeMsg, err := upload.ParseUploadCompleteMessage(rawData)
	if err != nil {
		return fmt.Errorf("invalid upload_complete message: %w", err)
	}

	uploadInstance, err := findUpload(uploadRegistry, completeMsg.UploadName)
	if err != nil {
		return err
	}

	tr := newTrace(h.config.Template, "websocket", "Upload")
	if tr != nil {
		if msg, err := parseActionFromWebSocket(rawData); err == nil {
			tr.asks(msg, rawData, len(rawData))
			tr.kind("m5")
		}
	}

	// Mark all entries as done. A file that came in chunks must have the size
	// that the client announced.
	inChunks := uploadInstance.Config.Mode == uploadtypes.UploadModeVolume
	arrived := false
	failed := map[string]string{} // the errors of this upload, by field
	for _, entryID := range completeMsg.EntryIDs {
		entry := uploadInstance.GetEntry(entryID)
		if entry == nil { // the user removed or replaced the file
			failed[completeMsg.UploadName] = "the file did not arrive complete, upload it again"
			continue
		}
		if entry.Error != "" {
			failed[completeMsg.UploadName] = entry.Error
			continue
		}
		if inChunks && !entry.Done && entry.TempPath != "" && entry.BytesRecv != entry.ClientSize {
			slog.Warn("Upload is not complete",
				slog.String("component", "upload_handler"),
				slog.String("entry_id", entryID),
				slog.Int64("bytes_received", entry.BytesRecv),
				slog.Int64("bytes_announced", entry.ClientSize))
			failUpload(uploadInstance, entry)
			failed[completeMsg.UploadName] = entry.Error
			continue
		}
		err := uploadInstance.UpdateEntry(entryID, func(e *uploadtypes.UploadEntry) {
			e.Done = true
			e.Progress = 100
		})
		if err != nil {
			slog.Warn("Failed to mark entry as done",
				slog.String("component", "upload_handler"),
				slog.String("entry_id", entryID),
				slog.Any("error", err))
			continue
		}
		arrived = true
	}

	// A controller can handle the action "upload_<field>_complete".
	p := h.livePage(state, uploadRegistry, connection, nil)
	p.turn(&turn{
		cause:    causeUpload,
		ctx:      ctx,
		msg:      message{Action: fmt.Sprintf("upload_%s_complete", completeMsg.UploadName), Data: map[string]interface{}{}, N: completeMsg.N},
		noMethod: !arrived || len(uploadInstance.GetCompletedEntries()) == 0,
		errs:     failed,
		tr:       tr,
	})
	return nil // an update that cannot go out is no fault of the upload
}

// handleCancelUpload processes cancel_upload action from WebSocket client.
// Client cancels an upload, server cleans up temp file and removes entry.
func (h *liveHandler) handleCancelUpload(rawData []byte, uploadRegistry uploadRegistry, connection *session.Connection) error {
	// Parse cancel_upload message from raw WebSocket data
	cancelMsg, err := upload.ParseCancelUploadMessage(rawData)
	if err != nil {
		return fmt.Errorf("invalid cancel_upload message: %w", err)
	}

	// Type assert to get concrete Registry type
	registry, ok := uploadRegistry.(*upload.Registry)
	if !ok {
		return fmt.Errorf("invalid upload registry type")
	}

	targetUpload, entry := findUploadEntry(registry, cancelMsg.EntryID)
	response := &upload.CancelUploadResponse{
		Type:    "upload_cancelled",
		EntryID: cancelMsg.EntryID,
		Success: true,
	}

	if targetUpload == nil {
		// Entry not found - might have already been removed
		slog.Warn("Entry not found for cancellation",
			slog.String("component", "upload_handler"),
			slog.String("entry_id", cancelMsg.EntryID))
	} else {
		removeUploadFile(targetUpload.File(entry))

		// Remove entry from registry
		targetUpload.RemoveEntry(cancelMsg.EntryID)
	}

	// Serialize and send response
	respBytes, err := upload.SerializeCancelUploadResponse(response)
	if err != nil {
		return fmt.Errorf("failed to serialize response: %w", err)
	}

	if err := writeUpdateWebSocket(connection, respBytes); err != nil {
		return fmt.Errorf("failed to send cancel_upload response: %w", err)
	}

	return nil
}
