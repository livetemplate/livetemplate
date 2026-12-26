package livetemplate

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	lvtcontext "github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/observe"
	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
	"github.com/livetemplate/livetemplate/pubsub"
	"golang.org/x/time/rate"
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

// defaultEphemeralSweepTTL is how long idle HTTP template cache entries survive in
// ephemeral mode before being evicted by the sweep loop, unless overridden via
// WithEphemeralSweepTTL. 30 minutes balances memory reclamation for abandoned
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
	Attributes             []string                            // lvt-* attribute names found in the template, for the client's unhandled-attribute warning (attribute_census.go)
	TopicACL               TopicACLFunc                        // Topic-subscription ACL hook (nil unless WithTopicACL); deny-all default when nil and !OpenTopics
	OpenTopics             bool                                // WithOpenTopics(): permit every topic Subscribe (mutually exclusive with TopicACL)
	// OriginCheck is the same origin check the WebSocket handshake applies, run on
	// every HTTP request that can dispatch an action (any method but GET/HEAD).
	OriginCheck func(*http.Request) bool
}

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
	httpTemplates   sync.Map // groupID → *httpTemplateCacheEntry (cached for HTTP POST diff optimization)
	httpLastPaths   sync.Map // groupID → string (last served request path, for detecting URL changes)
	pendingMessages sync.Map // groupID → *pendingMessages (messages an HTTP response showed, for the WebSocket connect that follows)

	// ephemeralSweepTTL is the idle TTL for HTTP template cache entries in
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
	shutdownWg      sync.WaitGroup
	isShutdown      atomic.Bool

	warnNoReadLimit sync.Once

	directWriters atomic.Int64 // see keepDirectLater
}

// httpTemplateCacheEntry wraps a cached Template with a mutex.
// Concurrent HTTP requests for the same groupID (e.g., multiple tabs)
// must serialize template operations to avoid data races on lastTree/lastData.
type httpTemplateCacheEntry struct {
	mu           sync.Mutex
	tmpl         *Template
	lastAccessed atomic.Int64 // unix timestamp, for time-based eviction in ephemeral mode
}

// wsReadMessage carries data from the readPump goroutine to the event loop.
type wsReadMessage struct {
	data []byte
	err  error
}

// flashKey is a bare flash key (no "_flash:" prefix) — distinct from prefixed keys in connState.messages.
type flashKey string

type connState struct {
	state       interface{}              // Typed state (cloned per session)
	messages    map[string]string        // keys: field errors (plain) + flash (prefixed with "_flash:"); note: flashExpiry below uses bare keys (typed as flashKey)
	flashExpiry map[flashKey]time.Time   // keys: bare flash key WITHOUT "_flash:" prefix (typed flashKey, see comment above)
	messagesMu  sync.RWMutex             // Mutex for thread-safe message access
	groupID     string                   // Session/group ID for this connection
	uploadDir   string                   // Folder for the uploads of this connection, if UploadConfig.Dir is empty
	connectKind ConnectKind              // How the WebSocket connected (new connect or reconnect); zero on HTTP requests. A navigate re-mount reports it.
	savedSync   []byte                   // The lvt:"persist,sync" fields as this tab last saved or took them; nil before that.
	mountData   map[string]interface{}   // Query params of the latest connect or navigate Mount; a Remount reuses them.
	streams     map[string]runningStream // Stream calls by key; touched only on the event loop.
}

func (c *connState) setError(field, message string) {
	c.messagesMu.Lock()
	defer c.messagesMu.Unlock()
	c.messages[field] = message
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
func setFlashCookie(w http.ResponseWriter, vals url.Values) {
	if len(vals) == 0 {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "lvt-flash",
		Value:    vals.Encode(),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   10,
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
		h.handleWebSocket(w, r)
	} else {
		h.handleHTTP(w, r)
	}
}

func (h *liveHandler) Func() http.HandlerFunc { return h.ServeHTTP }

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

func (h *liveHandler) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	// Check if shutting down - reject new connections
	if h.isShutdown.Load() {
		http.Error(w, "Service is shutting down", http.StatusServiceUnavailable)
		return
	}

	// Track this connection goroutine for graceful shutdown
	h.shutdownWg.Add(1)
	defer h.shutdownWg.Done()

	// Authenticate user and get session group
	userID, err := h.config.Authenticator.Identify(r)
	if err != nil {
		slog.Error("Authentication failed",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		h.writeUnauthorized(w)
		return
	}

	groupID, err := h.config.Authenticator.GetSessionGroup(r, userID)
	if err != nil {
		slog.Error("Failed to get session group",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	// Check connection limits before upgrading
	if !h.limits.CanAccept(groupID) {
		stats := h.limits.Stats()
		slog.Warn("Connection rejected (at capacity)",
			slog.String("component", "live_handler"),
			slog.Int64("active", stats.ActiveConnections),
			slog.Int64("max", stats.MaxConnections),
			slog.String("group_id", groupID),
			slog.Int64("group_count", h.limits.GroupConnectionCount(groupID)),
			slog.Int64("max_per_group", stats.MaxPerGroup))
		http.Error(w, "Service at capacity, please try again later", http.StatusServiceUnavailable)
		return
	}

	setCookieIfNew(w, r, userID, groupID, h.config.CookieMaxAge)

	// Upgrade to WebSocket after authentication and limit check succeeds.
	// An upgrader writes the handshake itself and leaves out w's headers, so
	// the cookies set on w go in by hand.
	var handshake http.Header
	if cookies := w.Header().Values("Set-Cookie"); len(cookies) > 0 {
		handshake = http.Header{"Set-Cookie": cookies}
	}
	conn, err := h.config.Upgrader.Upgrade(w, r, handshake)
	if err != nil {
		attrs := []any{
			slog.String("component", "live_handler"),
			slog.Any("error", err),
		}
		if _, ok := w.(http.Hijacker); !ok {
			attrs = append(attrs, slog.String("hint", hijackerHint))
		}
		slog.Error("WebSocket upgrade failed", attrs...)
		return
	}
	// Once the connection is registered, Unregister closes the socket, so
	// this closes it only on the paths that return before that (#586).
	registered := false
	defer func() {
		if registered {
			return
		}
		if err := conn.Close(); err != nil {
			slog.Warn("WebSocket close error",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
		}
	}()

	// Acquire connection slot (increment counters)
	if err := h.limits.Acquire(groupID); err != nil {
		slog.Error("Failed to acquire connection slot",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		if writeErr := conn.WriteMessage(WSCloseMessage, WSFormatCloseMessage(WSCloseServiceRestart, "Service at capacity")); writeErr != nil {
			slog.Warn("Failed to send close message",
				slog.String("component", "live_handler"),
				slog.Any("error", writeErr))
		}
		return
	}
	defer h.limits.Release(groupID)

	slog.Info("Client connected",
		slog.String("component", "live_handler"),
		slog.String("user_id", userID),
		slog.String("group_id", groupID),
		slog.String("remote_addr", r.RemoteAddr),
		slog.Int64("active_connections", h.limits.ActiveConnections()))

	// Clone template for this connection to avoid state conflicts
	// Each WebSocket connection needs its own template instance because
	// ExecuteUpdates() tracks state (lastTree, lastData, etc.)
	connTmpl, err := h.config.Template.Clone()
	if err != nil {
		slog.Error("Failed to clone template",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return
	}

	// Get or create state for this session group.
	// If persist fields exist, try to restore them from SessionStore.
	// Otherwise, always start with a fresh clone (ephemeral).
	ctx := r.Context()
	var typedState interface{}
	var isReconnect bool
	if restored, ok := h.restorePersistedState(ctx, groupID); ok {
		typedState = restored
		isReconnect = true
	} else {
		typedState, err = h.cloneStateTyped()
		if err != nil {
			slog.Error("Failed to clone state",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
			return
		}
		if h.persistable == nil {
			slog.Debug("Using fresh state (no persist fields)",
				slog.String("component", "live_handler"),
				slog.String("group_id", groupID))
		} else {
			slog.Info("Created new session group",
				slog.String("component", "live_handler"),
				slog.String("group_id", groupID))
		}
	}

	// Initialize upload registry for this connection
	uploadRegistry := h.newUploadRegistry()
	connTmpl.SetUploadRegistry(uploadRegistry)
	h.limitMessages(conn, uploadRegistry)

	// Create Connection and register in registry
	// A deep copy, so a ConnectRequest that an app keeps after the
	// connection closes shares nothing with the server's request.
	upgrade := r.Clone(context.Background())
	upgrade.Body = http.NoBody
	connection := &session.Connection{
		Conn:     conn,
		GroupID:  groupID,
		UserID:   userID,
		Template: connTmpl,
		State:    typedState, // typed state for peer-fan-out
		Uploads:  uploadRegistry,
		Request:  upgrade,
	}

	h.registry.Register(connection, h.config.wsBufferSize)
	registered = true
	defer func() {
		h.registry.Unregister(connection)
		// Logged after Unregister, so the count leaves this connection out (#585).
		slog.Info("Client disconnected",
			slog.String("component", "live_handler"),
			slog.String("user_id", userID),
			slog.String("group_id", groupID),
			slog.Int("remaining_connections", h.registry.Count()))
	}()
	// Registered after the Unregister defer so LIFO runs this first, while
	// conn.subscribedTopics is still live (Unregister nils it). Balances the
	// cross-instance topic SUBSCRIBEs relayed during this connection's life.
	defer h.releaseRelayedTopics(connection)
	// A signed-in connection listens on its user topic's channel for Close
	// from other instances, without a topic subscription: Publish to that
	// topic still reaches only pages that subscribed (#588).
	if userID != "" {
		defer h.holdTopicChannel(UserTopic(userID))()
	}
	// The uploads of a connection have their own folder, so that no other tab
	// or page removes them.
	uploadDir, err := upload.GenerateEntryID()
	if err != nil {
		slog.Error("Failed to name the upload folder",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return
	}
	defer func() {
		removeKeptUploads(uploadRegistry, true)
		if h.tempFileManager != nil {
			removeUploadFolder(h.tempFileManager, uploadDir)
		}
	}()
	slog.Debug("Registered connection",
		slog.String("component", "live_handler"),
		slog.Int("total_connections", h.registry.Count()),
		slog.Int("total_groups", h.registry.GroupCount()))

	// Subscribe to scoped pub/sub channels for cross-instance broadcasting.
	// Subscribers retry internally; errors here mean retries were exhausted.
	//
	// Each successful Subscribe* increments a refcount in the broadcaster.
	// The matching deferred Unsubscribe* below decrements on disconnect so
	// idle channels are torn down (#214). Only successful subscribes are
	// recorded so partial-failure setup paths don't over-release.
	if ds, ok := h.config.PubSubBroadcaster.(pubsub.DynamicSubscriber); ok {
		var (
			subscribedGroup        bool
			subscribedGroupAction  bool
			subscribedUser         bool
			subscribedServerAction bool
		)
		gas, hasGroupAction := h.config.PubSubBroadcaster.(pubsub.GroupActionSubscriber)

		if err := ds.SubscribeToGroup(groupID); err != nil {
			slog.Error("Failed to subscribe to group channel",
				slog.String("component", "live_handler"),
				slog.String("group_id", groupID),
				slog.Any("error", err))
		} else {
			subscribedGroup = true
		}
		if hasGroupAction {
			if err := gas.SubscribeToGroupAction(groupID); err != nil {
				slog.Error("Failed to subscribe to group action channel",
					slog.String("component", "live_handler"),
					slog.String("group_id", groupID),
					slog.Any("error", err))
			} else {
				subscribedGroupAction = true
			}
		}
		if userID != "" {
			if err := ds.SubscribeToUser(userID); err != nil {
				slog.Error("Failed to subscribe to user channel",
					slog.String("component", "live_handler"),
					slog.String("user_id", userID),
					slog.Any("error", err))
			} else {
				subscribedUser = true
			}
			if err := ds.SubscribeToServerAction(userID); err != nil {
				slog.Error("Failed to subscribe to server action channel",
					slog.String("component", "live_handler"),
					slog.String("user_id", userID),
					slog.Any("error", err))
			} else {
				subscribedServerAction = true
			}
		}

		defer func() {
			if subscribedGroup {
				if err := ds.UnsubscribeFromGroup(groupID); err != nil {
					slog.Warn("Failed to unsubscribe from group channel",
						slog.String("component", "live_handler"),
						slog.String("group_id", groupID),
						slog.Any("error", err))
				}
			}
			if subscribedGroupAction {
				if err := gas.UnsubscribeFromGroupAction(groupID); err != nil {
					slog.Warn("Failed to unsubscribe from group action channel",
						slog.String("component", "live_handler"),
						slog.String("group_id", groupID),
						slog.Any("error", err))
				}
			}
			if subscribedUser {
				if err := ds.UnsubscribeFromUser(userID); err != nil {
					slog.Warn("Failed to unsubscribe from user channel",
						slog.String("component", "live_handler"),
						slog.String("user_id", userID),
						slog.Any("error", err))
				}
			}
			if subscribedServerAction {
				if err := ds.UnsubscribeFromServerAction(userID); err != nil {
					slog.Warn("Failed to unsubscribe from server action channel",
						slog.String("component", "live_handler"),
						slog.String("user_id", userID),
						slog.Any("error", err))
				}
			}
		}()
	}

	// Create connection state (messages are per-connection, not shared)
	connSt := &connState{
		state:       typedState,
		messages:    make(map[string]string),
		groupID:     groupID,
		uploadDir:   uploadDir,
		connectKind: ConnectKindNewConnect,
	}
	if isReconnect {
		connSt.connectKind = ConnectKindReconnect
	}
	h.takePendingMessages(groupID, connSt)

	// Use r.Context() (not context.Background()) so Mount/OnConnect cancel on disconnect (#303).
	wsQueryData := send.QueryParamsToData(r)
	connSt.mountData = wsQueryData
	lifecycleCtx := NewContext(ctx, "", wsQueryData).withConnectRequest(connection.Request)
	lifecycleCtx = lifecycleCtx.WithUserID(userID)
	lifecycleCtx = lifecycleCtx.WithGroupID(groupID)
	lifecycleCtx = lifecycleCtx.WithTopicSubscriber(h.topicSubscriberFor(connection, r))
	lifecycleCtx = lifecycleCtx.WithFlashSetter(connSt)
	lifecycleCtx = lifecycleCtx.WithSession(newLocalSession(h, groupID))
	lifecycleCtx = lifecycleCtx.WithConnectKind(connSt.connectKind)

	// Call Mount on every WebSocket connect (new session AND reconnect).
	// Mount() refreshes state from the database, ensuring actions always
	// work with fresh data. Keep Mount cheap — it runs on every connect.
	newState, err := callMount(h.config.Controller, connSt.state, lifecycleCtx)
	if err != nil {
		// Non-TopicForbidden Mount error: genuine server fault → log and close
		// (the deferred Unregister at the top of this handler closes the WS).
		var tfe *TopicForbiddenError
		if !errors.As(err, &tfe) {
			h.metrics.ErrorEncountered()
			slog.Error("Mount failed",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
			return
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
		h.sendTopicForbiddenEnvelope(connection, tfe.Topic)
		slog.Warn("Mount Subscribe denied by topic ACL; surfaced to client, connection kept open",
			slog.String("component", "live_handler"),
			slog.String("event", "topic_acl_denied_keep_open"),
			slog.String("topic", tfe.Topic),
			slog.Any("error", err))
	}
	connSt.state = newState
	h.persistState(ctx, groupID, connSt.state)

	// Call OnConnect lifecycle method
	newState, err = callOnConnect(h.config.Controller, connSt.state, lifecycleCtx)
	if err != nil {
		slog.Warn("OnConnect failed",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		// Continue anyway - OnConnect errors are non-fatal
	} else {
		connSt.state = newState
	}

	// Drain ctx.Publish issued from Mount/OnConnect (post-persistState, so a
	// reconciler re-reading shared state sees committed data). Per the spec
	// (§"Publish on the GET-phase Mount is not a no-op"), Publish in Mount IS
	// processed and fans out on every connect/load — the documented footgun
	// callers guard with ctx.IsInitialMount() / ctx.IsReconnect().
	h.processTopicPublishes(connection, lifecycleCtx.pendingTopicPublishes())

	if dropped := lifecycleCtx.pendingAsyncOps(); len(dropped) > 0 {
		slog.Warn("Async() calls in Mount/OnConnect are ignored (Async is only supported inside action handlers)",
			slog.String("component", "live_handler"),
			slog.Int("dropped", len(dropped)))
	}

	// Schedule OnDisconnect call when WebSocket closes
	defer callOnDisconnect(h.config.Controller)

	// Send initial tree
	var buf bytes.Buffer
	tree, title, err := renderUpdateTree(&buf, connTmpl, connSt.state, connSt.getMessages())
	if err != nil {
		slog.Error("Failed to generate initial tree",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return
	}

	response := UpdateResponse{
		Tree:  tree,
		Title: title,
		Meta: &ResponseMetadata{
			Success:      !connSt.hasErrors(),
			Errors:       connSt.getErrorsOnly(),
			Capabilities: h.config.Capabilities,
			Attributes:   h.config.Attributes,
		},
	}

	responseBytes, err := jsonutil.API.Marshal(response)
	if err != nil {
		slog.Error("Failed to marshal initial response",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return
	}
	h.recordUpdateSent(tree, len(responseBytes))

	if err = writeUpdateWebSocket(connection, responseBytes); err != nil {
		slog.Error("Failed to send initial tree",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		return
	}

	// Streams started in Mount begin once the first render reaches the client,
	// and all of this connection's streams end with its event loop.
	defer stopStreams(connSt)
	startStreams(connSt, connection, lifecycleCtx.pendingStreamOps())

	// Create rate limiter for this connection (prevents DoS attacks)
	var limiter *rate.Limiter
	if h.config.Template.config.MessageRateLimit > 0 {
		burst := h.config.Template.config.MessageRateBurst
		if burst < 1 {
			burst = 1
		}
		limiter = rate.NewLimiter(rate.Limit(h.config.Template.config.MessageRateLimit), burst)
	}

	// Start readPump goroutine: reads from WebSocket and sends to readChan.
	// This decouples WebSocket reads from state mutations, allowing the event
	// loop to also process broadcast dispatches via DispatchChan.
	// Buffer of 1: deliberately serializes client messages with dispatch processing.
	// During dispatch handling, the readPump blocks after buffering one message.
	// This bounds memory and ensures state mutations are strictly sequential.
	// Tradeoff: slow dispatched actions (e.g., DB calls) pause client message processing.
	//
	// This size is intentionally fixed (there is no WithReadBufferSize option). A
	// larger buffer would not improve latency or throughput even for bursty client
	// input (rapid typing, autocomplete): the event loop still applies messages one
	// at a time, so a deeper buffer only changes WHERE messages wait (this Go channel
	// vs the OS socket buffer), not how fast they are processed. The send buffer
	// (WithWebSocketBufferSize) is configurable because it addresses a different
	// problem — slow clients on the write path.
	readChan := make(chan wsReadMessage, 1)
	go func() {
		defer close(readChan)
		for {
			_, data, err := conn.ReadMessage()
			// If both readChan and Done are ready, Go's select may pick Done,
			// discarding the error. The event loop still exits via readChan close.
			select {
			case readChan <- wsReadMessage{data: data, err: err}:
			case <-connection.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	// Event loop: processes both client messages (readChan) and
	// broadcast action dispatches (DispatchChan) serially.
	// All state mutations happen in this single goroutine — no mutex needed.
eventLoop:
	for {
		select {
		case rm, ok := <-readChan:
			if !ok {
				break eventLoop
			}
			if rm.err != nil {
				if WSIsUnexpectedCloseError(rm.err, WSCloseGoingAway, WSCloseAbnormalClosure) {
					slog.Warn("WebSocket error",
						slog.String("component", "live_handler"),
						slog.Any("error", rm.err))
				}
				break eventLoop
			}

			// Rate limiting check. The messages of an upload that the server
			// accepted do not count: a dropped one would cut the file short.
			if limiter != nil && !takeUploadMessage(rm.data, uploadRegistry) && !limiter.Allow() {
				errorResp := UpdateResponse{
					Tree: nil,
					Meta: &ResponseMetadata{
						Success: false,
						Errors:  map[string]string{"_rate_limit": "Too many requests. Please slow down."},
					},
				}
				if respBytes, err := jsonutil.API.Marshal(errorResp); err == nil {
					_ = writeUpdateWebSocket(connection, respBytes)
				}
				continue
			}

			// Parse message
			msg, err := parseActionFromWebSocket(rm.data)
			if err != nil {
				slog.Warn("Failed to parse message",
					slog.String("component", "live_handler"),
					slog.Any("error", err))
				continue
			}

			// Liveness heartbeat: reply with a tiny pong and skip the whole
			// action/render pipeline. The client sends actionPing on a timer and
			// treats a missing pong as a dead/zombie socket → reconnect. Cheap and
			// stateless, so it stays ahead of the upload/dispatch machinery.
			if msg.Action == actionPing {
				if err := writeUpdateWebSocket(connection, pongMessage); err != nil {
					// Debug + continue (not Error + break, unlike the action-response
					// write below): a failed send means Connection.Send already
					// Close()d the conn internally (ErrClientTooSlow/ErrConnectionClosed),
					// so the read side unwinds the loop on its own. A dropped pong is
					// also self-correcting — the client's next tick reconnects.
					slog.Debug("pong write failed",
						slog.String("component", "live_handler"),
						slog.Any("error", err))
				}
				continue
			}

			// Check if this is an upload-related action
			uploadHandled, err := h.handleUploadAction(r.Context(), rm.data, msg, connSt, uploadRegistry, connection)
			if err != nil {
				slog.Warn("Upload action error",
					slog.String("component", "live_handler"),
					slog.Any("error", err))
				continue
			}
			if uploadHandled {
				continue
			}

			// Route forms without explicit action to the conventional Submit() method.
			applyDefaultAction(&msg)

			// Clear previous errors
			connSt.clearErrors()

			// Create Context for action dispatch.
			// Note: Query params from initial WS connection are NOT included here.
			// They're already available in Mount/OnConnect via wsQueryData.
			// WebSocket actions use only msg.Data from the client message.
			actionCtx := NewContext(r.Context(), msg.Action, msg.Data).withConnectRequest(connection.Request)
			actionCtx = actionCtx.withSubmitter(msg.Submitter)
			actionCtx = actionCtx.WithUserID(userID)
			actionCtx = actionCtx.WithGroupID(groupID)
			actionCtx = actionCtx.WithTopicSubscriber(h.topicSubscriberFor(connection, r))
			actionCtx = actionCtx.WithUploads(uploadRegistry)
			actionCtx = actionCtx.WithFlashSetter(connSt)
			actionCtx = actionCtx.WithSession(newLocalSession(h, groupID))
			if schema := connTmpl.formSchema; schema != nil {
				actionCtx = actionCtx.WithFormSchema(schema)
			}

			// actionNavigate re-runs Mount with msg.Data as query params. Rebind
			// actionCtx itself (not a discarded copy) so ctx.Publish calls in
			// Mount land on the context that processTopicPublishes reads.
			var newState interface{}
			var actionErr error
			ts := h.beginTabSync(connSt, connectPath(connection), connection)
			if msg.Action == actionNavigate {
				actionCtx, newState, actionErr = h.remount(connSt, actionCtx, msg.Data, "navigate")
			} else {
				newState, actionErr = h.dispatchFromClient(connSt.state, actionCtx)
			}
			if actionErr != nil {
				// Handle errors
				switch e := actionErr.(type) {
				case FieldError:
					connSt.setError(e.Field, e.Message)
				case MultiError:
					for _, fieldErr := range e {
						connSt.setError(fieldErr.Field, fieldErr.Message)
					}
				default:
					if !errors.Is(actionErr, ErrMethodNotFound) {
						connSt.setError("_general", actionErr.Error())
					}
				}
			} else {
				connSt.state = newState
			}

			if actionErr == nil {
				ts.persist(r.Context())
				connection.State = connSt.state
				h.processTopicPublishes(connection, actionCtx.pendingTopicPublishes())
			}

			// Set .lvt.Pending for this render: true when the action registered Async work.
			connTmpl.pending = len(actionCtx.pendingAsync) > 0

			// Generate tree update
			tree, title, err := renderUpdateTree(&buf, connTmpl, connSt.state, connSt.getMessages())
			if err != nil {
				slog.Error("Template update execution failed",
					slog.String("component", "live_handler"),
					slog.Any("error", err))
				continue
			}

			response := UpdateResponse{
				Tree:  tree,
				Title: title,
				Meta: &ResponseMetadata{
					Success: !connSt.hasErrors(),
					Errors:  connSt.getErrorsOnly(),
					Action:  msg.Action,
				},
			}

			responseBytes, err := jsonutil.API.Marshal(response)
			if err != nil {
				slog.Error("Failed to marshal response",
					slog.String("component", "live_handler"),
					slog.Any("error", err))
				continue
			}
			h.recordUpdateSent(tree, len(responseBytes))

			if err = writeUpdateWebSocket(connection, responseBytes); err != nil {
				slog.Error("WebSocket write failed",
					slog.String("component", "live_handler"),
					slog.Any("error", err))
				break eventLoop
			}

			// Spawn async continuations after render #1 reaches the client.
			for _, cont := range actionCtx.pendingAsyncOps() {
				spawnAsyncWork(connection, cont)
			}
			startStreams(connSt, connection, actionCtx.pendingStreamOps())

		case req := <-connection.DispatchChan:
			if req.Kind == session.KindAsyncCompletion {
				h.handleAsyncCompletion(connSt, connection, req)
				continue
			}
			h.handleDispatchedAction(connSt, connection, req, userID, r)
		}
	}
}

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
	h.notFoundHandler.ServeHTTP(nw, r)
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

// withHTTP gives ctx the HTTP request and response of an action, and the
// template's TrustForwardedHeaders setting that SignIn reads.
func (h *liveHandler) withHTTP(ctx *Context, w http.ResponseWriter, r *http.Request) *Context {
	return ctx.WithHTTP(w, r).withTrustForwardedHeaders(h.config.Template.config.TrustForwardedHeaders)
}

// parkPendingMessages keeps messages, which the caller must not change
// afterwards (getMessages returns a fresh copy).
func (h *liveHandler) parkPendingMessages(groupID string, messages map[string]string) {
	if len(messages) == 0 {
		return
	}
	entry := &pendingMessages{messages: messages}
	h.pendingMessages.Store(groupID, entry)
	time.AfterFunc(pendingMessagesTTL, func() {
		h.pendingMessages.CompareAndDelete(groupID, entry)
	})
}

// parkPendingFlash parks the flash of a PRG GET.
func (h *liveHandler) parkPendingFlash(groupID string, values url.Values) {
	messages := make(map[string]string, len(values))
	for key, vs := range values {
		if len(vs) > 0 {
			messages[lvtcontext.FlashPrefix+key] = vs[0]
		}
	}
	h.parkPendingMessages(groupID, messages)
}

func (h *liveHandler) takePendingMessages(groupID string, connSt *connState) {
	v, ok := h.pendingMessages.LoadAndDelete(groupID)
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

func (h *liveHandler) handleHTTP(w http.ResponseWriter, r *http.Request) {
	// Handle HEAD request for capability check
	if r.Method == http.MethodHead {
		return
	}

	// A state-changing request must pass the WebSocket's origin check, before
	// any session or Mount work: otherwise a page on another origin could
	// dispatch actions over plain HTTP that it can't over the socket.
	if r.Method != http.MethodGet && h.config.OriginCheck != nil && !h.config.OriginCheck(r) {
		slog.Warn("HTTP action origin rejected",
			slog.String("component", "live_handler"),
			slog.String("origin", r.Header.Get("Origin")),
			slog.String("method", r.Method))
		http.Error(w, "Forbidden: request origin not allowed", http.StatusForbidden)
		return
	}

	// Authenticate user and get session group
	userID, err := h.config.Authenticator.Identify(r)
	if err != nil {
		slog.Error("HTTP authentication failed",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		h.writeUnauthorized(w)
		return
	}

	groupID, err := h.config.Authenticator.GetSessionGroup(r, userID)
	if err != nil {
		slog.Error("Failed to get session group for HTTP",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	setCookieIfNew(w, r, userID, groupID, h.config.CookieMaxAge)

	// Get or create state for this session group
	ctx := r.Context()
	isNewSession := false
	var typedState interface{}

	// Detect URL path change on GET requests to reset stale cached state
	// (e.g., page-mode navigation from /posts/alpha to /posts/beta).
	// POST requests are excluded — they target actions, not page navigations.
	// Paths are normalized via path.Clean to treat /a/ and /a as identical.
	currentPath := path.Clean(r.URL.Path)
	if currentPath == "." {
		currentPath = "/"
	}
	// Asset requests (favicon.ico, manifest.json, etc.) that hit catch-all
	// handlers are not page navigations and must not trigger pathChanged.
	isAssetRequest := isKnownAssetExt(path.Ext(currentPath))
	pathChanged := false
	if h.persistable != nil && r.Method == http.MethodGet && !isAssetRequest {
		if prev, loaded := h.httpLastPaths.Load(groupID); loaded {
			pathChanged = prev.(string) != currentPath
		}
	}

	if pathChanged {
		// Path changed — use fresh state for the new URL (persist fields reset).
		typedState, err = h.cloneStateTyped()
		if err != nil {
			slog.Error("Failed to clone per-request state",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		isNewSession = true
		h.httpTemplates.Delete(groupID)
		slog.Debug("Refreshing session for new URL path",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID),
			slog.String("path", currentPath))
	} else if restored, ok := h.restorePersistedState(ctx, groupID); ok {
		typedState = restored
		slog.Debug("Using existing session group",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID))
	} else {
		// No stored state or no persist fields — start fresh
		typedState, err = h.cloneStateTyped()
		if err != nil {
			slog.Error("Failed to clone state",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if h.persistable == nil {
			// No persist fields — ephemeral mode.
			// On GET, delete cached template so first render sends full statics.
			// On POST, keep cache so responses are incremental diffs.
			if r.Method == http.MethodGet {
				h.httpTemplates.Delete(groupID)
			}
		} else {
			isNewSession = true
			h.httpTemplates.Delete(groupID)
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
	}

	// Create lifecycle context with query params
	queryData := send.QueryParamsToData(r)
	connectKind := ConnectKindAction
	if r.Method == http.MethodGet && !isAssetRequest {
		connectKind = ConnectKindInitialMount
	}
	lifecycleCtx := NewContext(ctx, "", queryData).withConnectRequest(withoutBody(r))
	lifecycleCtx = lifecycleCtx.WithUserID(userID)
	lifecycleCtx = lifecycleCtx.WithGroupID(groupID)
	lifecycleCtx = lifecycleCtx.WithTopicSubscriber(h.topicSubscriberFor(nil, r))
	lifecycleCtx = lifecycleCtx.WithFlashSetter(connSt)
	lifecycleCtx = lifecycleCtx.WithSession(newLocalSession(h, groupID))
	lifecycleCtx = lifecycleCtx.WithConnectKind(connectKind)

	if connectKind == ConnectKindInitialMount {
		// A page load's Mount can set cookies and redirect, as an HTTP
		// action can. On a POST, Mount runs before the action, which has
		// the response itself.
		lifecycleCtx = h.withHTTP(lifecycleCtx, w, r)
		// A fresh page load renders without the messages an earlier response
		// parked, so they must not reach its WebSocket connect either.
		h.pendingMessages.Delete(groupID)
	}

	// Read flash messages from cookie (set by POST redirect)
	if flashCookie, err := r.Cookie("lvt-flash"); err == nil && flashCookie.Value != "" {
		if flashValues, err := url.ParseQuery(flashCookie.Value); err == nil {
			for key, values := range flashValues {
				if len(values) > 0 {
					connSt.setFlash(key, values[0], 0)
				}
			}
			h.parkPendingFlash(groupID, flashValues)
		}
		// Clear cookie immediately (one-time read)
		http.SetCookie(w, &http.Cookie{
			Name:   "lvt-flash",
			Value:  "",
			Path:   "/",
			MaxAge: -1,
		})
	}

	isHTTPGet := connectKind == ConnectKindInitialMount
	isPageRequest := !isAssetRequest
	if isNewSession || isPageRequest {
		newState, err := callMount(h.config.Controller, connSt.state, lifecycleCtx)
		if err != nil {
			// httpLastPaths still holds the previous path (Store is deferred
			// until after success), so retries naturally re-detect the change.
			notFound := isHTTPGet && errors.Is(err, ErrNotFound)
			if !notFound {
				h.metrics.ErrorEncountered()
				slog.Error("Mount failed",
					slog.String("component", "live_handler"),
					slog.Any("error", err))
			}
			switch {
			case lifecycleCtx.didRedirect(): // the redirect is the response
			case notFound:
				h.notFound(w, r)
			default:
				http.Error(w, "Failed to initialize application state", http.StatusInternalServerError)
			}
			return
		}
		connSt.state = newState
		// Persist after Mount on GET/new-session only. On POST the action handler
		// will persist after the action succeeds, avoiding a redundant Set.
		if isNewSession || isHTTPGet {
			h.persistState(ctx, groupID, connSt.state)
		}
		// Drain ctx.Publish issued from Mount on the HTTP path. Per the spec,
		// Publish in Mount is NOT a no-op (unlike Subscribe) — it is
		// transport-agnostic and fans out to existing subscribers on every
		// GET/POST (excludeConn nil: the HTTP responder is not a WS subscriber).
		h.processTopicPublishes(nil, lifecycleCtx.pendingTopicPublishes())

		if dropped := lifecycleCtx.pendingAsyncOps(); len(dropped) > 0 {
			slog.Warn("Async() calls in Mount are ignored on HTTP requests (Async requires a WebSocket connection)",
				slog.String("component", "live_handler"),
				slog.Int("dropped", len(dropped)))
		}
		// Commit path after successful Mount (not before, to allow retries).
		// Skip when no persist fields — pathChanged is never checked.
		if isHTTPGet && h.persistable != nil {
			h.httpLastPaths.Store(groupID, currentPath)
		}
		// Mount redirected: the response is written, so nothing renders.
		if lifecycleCtx.didRedirect() {
			return
		}
	}

	// Handle GET request
	if r.Method == http.MethodGet {
		if wantsJSON(r) {
			// JS client in HTTP mode: return initial tree as JSON
			httpTmpl, cloneErr := h.config.Template.Clone()
			if cloneErr != nil {
				http.Error(w, "Failed to clone template", http.StatusInternalServerError)
				return
			}

			var buf bytes.Buffer
			tree, title, err := renderUpdateTree(&buf, httpTmpl, connSt.state, connSt.getMessages())
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}

			response := UpdateResponse{
				Tree:  tree,
				Title: title,
				Meta: &ResponseMetadata{
					Success:      true,
					Capabilities: h.config.Capabilities,
					Attributes:   h.config.Attributes,
				},
			}

			w.Header().Set("Content-Type", "application/json")
			if err := h.encodeUpdate(w, tree, response); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
			return
		}

		// Browser: return initial HTML page
		err := h.config.Template.Execute(w, connSt.state, connSt.getMessages())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}

	// Handle POST request for actions
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Initialize upload registry for HTTP requests
	uploadRegistry := h.newUploadRegistry()

	ct := r.Header.Get("Content-Type")

	// Upload handshake over HTTP (WS-disabled fallback): the client posts the
	// upload_start JSON with the X-Lvt-Upload: start header when the socket isn't
	// open. Answer with the same UploadStartResponse the WS path produces so mode
	// dispatch + Direct presign work without a WebSocket. Gated on the header so
	// normal JSON action POSTs never pay a body read; the read is bounded since a
	// handshake is only small file-metadata.
	if r.Header.Get(uploadPhaseHeader) == "start" && strings.HasPrefix(ct, "application/json") && len(h.config.UploadConfigs) > 0 {
		if !h.guardUpload(w, r, userID, groupID, "upload_start", queryData) {
			return
		}
		body, readErr := io.ReadAll(io.LimitReader(r.Body, maxUploadHandshakeBytes))
		if readErr != nil {
			http.Error(w, "failed to read request body", http.StatusBadRequest)
			return
		}
		response, buildErr := h.buildUploadStartResponse(body, "", uploadRegistry, true)
		if buildErr != nil {
			http.Error(w, buildErr.Error(), http.StatusBadRequest)
			return
		}
		if err := h.keepDirect(ctx, groupID, h.directPage(r), response); err != nil {
			slog.Error(directStoreFailed,
				slog.String("component", "upload_handler"),
				slog.String("upload_name", response.UploadName),
				slog.Any("error", err))
			for i := range response.Entries {
				if e := &response.Entries[i]; e.External != nil {
					e.Valid, e.External, e.Error = false, nil, "the server cannot take this upload now"
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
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
	var httpUploadCompleteAction string
	var httpUploadCompleteErrs []FieldError
	if r.Header.Get(uploadPhaseHeader) == "complete" && strings.HasPrefix(ct, "application/json") && len(h.config.UploadConfigs) > 0 {
		body, readErr := io.ReadAll(io.LimitReader(r.Body, maxUploadHandshakeBytes))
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
	var uploadDir string // for the files of this request, if UploadConfig.Dir is empty
	if strings.HasPrefix(ct, "multipart/form-data") && len(h.config.UploadConfigs) > 0 {
		if !h.guardUpload(w, r, userID, groupID, "upload", nil) {
			return
		}
		// A random name, and not the group ID: two requests of one group can run at the
		// same time.
		if uploadDir, err = upload.GenerateEntryID(); err != nil {
			slog.Error("Failed to name the upload folder",
				slog.String("component", "live_handler"),
				slog.Any("error", err))
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
	}

	// Byte-level progress: wrap the multipart body before any parsing so both the
	// streaming (MultipartReader) and Tier-1 (ParseMultipartForm) paths broadcast
	// upload progress to connections in the group. ProgressReader is a pass-through
	// counter, so MultipartReader reads through it unaffected.
	if strings.HasPrefix(ct, "multipart/form-data") && r.ContentLength > 0 && len(h.config.UploadConfigs) > 0 {
		pr := upload.NewProgressReader(r.Body, r.ContentLength)
		pr.OnProgress = func(bytesRead, total int64) {
			conns := h.registry.GetByGroupExcept(groupID, nil)
			if len(conns) == 0 {
				return
			}
			pct := int(bytesRead * 100 / total)
			progressMsg := &upload.UploadProgressMessage{
				Type:       "upload_progress",
				UploadName: "multipart",
				Progress:   pct,
				BytesRecv:  bytesRead,
				BytesTotal: total,
			}
			progressBytes, err := upload.SerializeUploadProgressMessage(progressMsg)
			if err != nil {
				return
			}
			for _, conn := range conns {
				if err := conn.Send(WSTextMessage, progressBytes); err != nil {
					// Client may have disconnected — non-fatal for progress updates
					continue
				}
			}
		}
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
	var streamErr error

	if streamingRequest {
		if h.tempFileManager != nil {
			defer removeUploadFolder(h.tempFileManager, uploadDir)
		}
		streamCtx := NewContext(r.Context(), "", nil).withConnectRequest(withoutBody(r))
		streamCtx = streamCtx.WithUserID(userID)
		streamCtx = streamCtx.WithGroupID(groupID)
		streamCtx = streamCtx.WithTopicSubscriber(h.topicSubscriberFor(nil, r))
		streamCtx = h.withHTTP(streamCtx, w, r)
		streamCtx = streamCtx.WithUploads(uploadRegistry)
		streamCtx = streamCtx.WithSession(newLocalSession(h, groupID))

		values, serr := upload.StreamMultipart(r,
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
				return h.stageVolumePart(part, uploadRegistry, uploadDir)
			},
		)
		if errors.Is(serr, multipart.ErrMessageTooLarge) {
			removeKeptUploads(uploadRegistry, false)
			http.Error(w, serr.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		streamErr = serr
		msg = send.BuildActionFromValues(values)
		// Unconditional here (unlike the else branch's Content-Type guard) because
		// streamingRequest already implies multipart/form-data.
		h.applyFormAction(&msg, connSt.state)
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
			if tooBig := new(http.MaxBytesError); errors.As(err, &tooBig) {
				http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body)) // a body that ends too early is no valid JSON
		}

		// Parse message
		var err error
		msg, err = parseActionFromHTTP(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		// Route browser form submissions without explicit action to Submit().
		// Only apply for form Content-Types, not JSON action requests.
		if isForm {
			h.applyFormAction(&msg, connSt.state)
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
					defer removeUploadFolder(tempMgr, uploadDir)
					for name := range h.config.UploadConfigs {
						u := registry.GetUpload(name)
						if u == nil {
							continue
						}
						upl, ok := u.(*upload.Upload)
						if !ok {
							continue
						}
						entries, err := upload.ParseMultipartUpload(r, name, upl.Config, uploadDir, tempMgr)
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

	// Clear previous errors
	connSt.clearErrors()

	// Surface a streaming-upload failure as a field error before dispatch, so the
	// follow-on action still runs (and reads whatever uploads did succeed).
	if streamErr != nil {
		switch e := streamErr.(type) {
		case FieldError:
			connSt.setError(e.Field, e.Message)
		case MultiError:
			for _, fe := range e {
				connSt.setError(fe.Field, fe.Message)
			}
		case *upload.ValidationError:
			connSt.setError(e.Field, e.Message)
		default:
			connSt.setError("_general", streamErr.Error())
		}
	}

	// Surface WS-disabled completion validation failures (#448) as field errors
	// before dispatch, so the completion action still runs for whatever entries
	// did validate.
	for _, fe := range httpUploadCompleteErrs {
		connSt.setError(fe.Field, fe.Message)
	}

	// __navigate__ and __ping__ are WebSocket-only reserved actions. Reject early
	// so HTTP clients get a clear "wrong transport" error instead of a confusing
	// ErrMethodNotFound fall-through (no controller method by these names exists).
	if msg.Action == actionNavigate || msg.Action == actionPing {
		removeKeptUploads(uploadRegistry, false)
		http.Error(w, fmt.Sprintf("action %s is only supported over WebSocket", msg.Action), http.StatusBadRequest)
		return
	}

	// Merge query params with form data (form data takes precedence)
	mergedData := send.MergeData(queryData, msg.Data)

	// Create Context for action dispatch (with HTTP context for SetCookie, Redirect)
	actionCtx := NewContext(r.Context(), msg.Action, mergedData).withConnectRequest(withoutBody(r))
	actionCtx = actionCtx.withSubmitter(msg.Submitter)
	actionCtx = actionCtx.WithUserID(userID)
	actionCtx = actionCtx.WithGroupID(groupID)
	actionCtx = actionCtx.WithTopicSubscriber(h.topicSubscriberFor(nil, r))
	actionCtx = h.withHTTP(actionCtx, w, r)
	actionCtx = actionCtx.WithUploads(uploadRegistry)
	actionCtx = actionCtx.WithFlashSetter(connSt)
	actionCtx = actionCtx.WithSession(newLocalSession(h, groupID))
	if schema := h.config.Template.formSchema; schema != nil {
		actionCtx = actionCtx.WithFormSchema(schema)
	}

	// Dispatch action using Controller+State pattern
	ts := h.beginTabSync(connSt, r.URL.Path, nil)
	newState, actionErr := h.dispatchFromClient(connSt.state, actionCtx)
	var refused *actionRefusedError
	if errors.As(actionErr, &refused) {
		removeKeptUploads(uploadRegistry, false)
		if errors.Is(actionErr, ErrNotFound) {
			h.notFound(w, r)
			return
		}
	}
	if actionErr != nil {
		switch e := actionErr.(type) {
		case FieldError:
			connSt.setError(e.Field, e.Message)
		case MultiError:
			for _, fieldErr := range e {
				connSt.setError(fieldErr.Field, fieldErr.Message)
			}
		default:
			if !errors.Is(actionErr, ErrMethodNotFound) {
				connSt.setError("_general", actionErr.Error())
			}
		}
	} else {
		connSt.state = newState
	}

	if actionErr == nil {
		ts.persist(r.Context())
	}

	// Get or create cached template for this session group.
	// Unlike WebSocket (which keeps a clone per connection), HTTP needs
	// a cache keyed by groupID so that subsequent POSTs can produce
	// diffs against the previous tree instead of full renders.
	// A per-entry mutex serializes concurrent requests for the same group
	// (e.g., multiple browser tabs) to avoid data races on template state.
	var entry *httpTemplateCacheEntry
	if cached, ok := h.httpTemplates.Load(groupID); ok {
		entry = cached.(*httpTemplateCacheEntry)
	} else {
		cloned, cloneErr := h.config.Template.Clone()
		if cloneErr != nil {
			http.Error(w, "Failed to clone template", http.StatusInternalServerError)
			return
		}
		newEntry := &httpTemplateCacheEntry{tmpl: cloned}
		newEntry.lastAccessed.Store(time.Now().Unix())
		if existing, loaded := h.httpTemplates.LoadOrStore(groupID, newEntry); loaded {
			entry = existing.(*httpTemplateCacheEntry)
		} else {
			entry = newEntry
		}
	}
	if h.persistable == nil {
		entry.lastAccessed.Store(time.Now().Unix())
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	httpTmpl := entry.tmpl
	httpTmpl.SetUploadRegistry(uploadRegistry)

	if actionErr == nil {
		h.processTopicPublishes(nil, actionCtx.pendingTopicPublishes())
	}

	if dropped := actionCtx.pendingAsyncOps(); len(dropped) > 0 {
		slog.Warn("Async() calls are ignored on HTTP POST (Async requires a WebSocket connection)",
			slog.String("component", "live_handler"),
			slog.String("action", actionCtx.action),
			slog.Int("dropped", len(dropped)))
	}

	// Check if we should return HTML for progressive enhancement
	// Progressive enhancement is enabled AND client does not want JSON
	if h.config.ProgressiveEnhancement && !wantsJSON(r) {
		// If the action handler already sent a redirect (via ctx.Redirect()),
		// skip the PRG redirect to avoid a superfluous redirect response.
		// Context.Redirect already wrote the flash cookie.
		if actionCtx.didRedirect() {
			return
		}

		// Non-JS client: return HTML response using POST-Redirect-GET pattern
		if connSt.hasErrors() {
			// Validation errors: re-render page with errors inline (no redirect)
			// Write to buffer first to handle template errors gracefully
			var buf bytes.Buffer
			messages := connSt.getMessages()
			if err := httpTmpl.Execute(&buf, connSt.state, messages); err != nil {
				slog.Error("Template execution failed",
					slog.String("component", "live_handler"),
					slog.Any("error", err))
				http.Error(w, "An error occurred rendering the page. Please try again.", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if _, err := w.Write(buf.Bytes()); err != nil {
				slog.Warn("Failed to write validation error response",
					slog.String("component", "live_handler"),
					slog.Any("error", err))
			}
			// Flash messages are preserved so they show in the re-rendered page,
			// and every message is kept for the page's WebSocket connect.
			h.parkPendingMessages(groupID, messages)
			return
		}

		// Success: redirect to prevent duplicate submissions on refresh (PRG pattern).
		// Emit a relative self-reference rather than r.URL.Path — under
		// http.StripPrefix the latter is the stripped path ("/" or ""), which would
		// redirect the non-JS client to the wrong location. The browser resolves the
		// relative reference against its own un-stripped URL. This assumes a
		// trailing-slash mount; see relativeSelfReference for the exact-match caveat.
		redirectURL := relativeSelfReference(r)
		if encoded := r.URL.Query().Encode(); encoded != "" {
			redirectURL += "?" + encoded
		}

		setFlashCookie(w, connSt.getFlashValues())

		writeRelativeRedirect(w, r, redirectURL, http.StatusSeeOther)
		return
	}

	// JS client: return JSON tree update (existing behavior)
	var buf bytes.Buffer
	tree, title, err := renderUpdateTree(&buf, httpTmpl, connSt.state, connSt.getMessages())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	response := UpdateResponse{
		Tree:  tree,
		Title: title,
		Meta: &ResponseMetadata{
			Success: !connSt.hasErrors(),
			Errors:  connSt.getErrorsOnly(),
			Action:  msg.Action,
		},
	}

	w.Header().Set("Content-Type", "application/json")
	if err := h.encodeUpdate(w, tree, response); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

}

// newUploadRegistry returns a registry for one connection or HTTP request,
// with each declared upload set up after the app's UploadResolver.
func (h *liveHandler) newUploadRegistry() uploadRegistry {
	registry := h.config.Template.newUploadRegistry()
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
	data, err := h.config.State.MarshalBinary()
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
	if err := jsonutil.API.Unmarshal(data, newStatePtr.Interface()); err != nil {
		return nil, fmt.Errorf("failed to deserialize state: %w", err)
	}

	// Return the dereferenced value (to match method signatures)
	return newStatePtr.Elem().Interface(), nil
}

// persistState saves persist-tagged fields to the SessionStore.
// No-op if the state has no persist fields.
func (h *liveHandler) persistState(ctx context.Context, groupID string, state interface{}) {
	all, _ := h.persistedFields(groupID, state)
	h.storePersistFields(ctx, groupID, all)
}

// storePersistFields writes data to the SessionStore and reports whether the
// store took it. No-op if data is nil.
func (h *liveHandler) storePersistFields(ctx context.Context, groupID string, data []byte) bool {
	if data == nil {
		return false
	}
	if err := h.config.SessionStore.Set(ctx, groupID, data); err != nil {
		slog.Error("Failed to store persist fields",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID),
			slog.Any("error", err))
		return false
	}
	return true
}

// persistedFields returns the persist-tagged fields of state as the
// SessionStore holds them, and its lvt:"persist,sync" fields on their own.
// Each is nil if the state has no such field.
func (h *liveHandler) persistedFields(groupID string, state interface{}) (all, synced []byte) {
	if h.persistable == nil {
		return nil, nil
	}
	all, synced, err := h.persistable.ExtractPersistFields(state)
	if err != nil {
		slog.Error("Failed to extract persist fields",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID),
			slog.Any("error", err))
		return nil, nil
	}
	return all, synced
}

// tabSync carries what one action needs to tell the session's other tabs
// that it changed a sync field. beginTabSync makes it before the action
// runs; persist saves the state after it and sends the sync.
type tabSync struct {
	h      *liveHandler
	connSt *connState
	path   string
	origin *session.Connection // nil for an HTTP request
	before []byte              // sync fields before the action; nil sends no sync
}

// beginTabSync records the sync fields of connSt's state before an action. The
// last save left them in connSt, so only a first action encodes them here. It
// leaves before nil when the state has none or no other tab can be listening: the
// session has no other local connection and no broadcaster reaches other
// instances.
func (h *liveHandler) beginTabSync(connSt *connState, path string, origin *session.Connection) tabSync {
	ts := tabSync{h: h, connSt: connSt, path: path, origin: origin}
	if h.persistable == nil || !h.persistable.HasSyncFields() {
		return ts
	}
	if _, remote := h.config.PubSubBroadcaster.(pubsub.GroupActionBroadcaster); remote ||
		len(h.registry.GetByGroupExcept(connSt.groupID, origin)) > 0 {
		if connSt.savedSync == nil {
			_, connSt.savedSync = h.persistedFields(connSt.groupID, connSt.state)
		}
		ts.before = connSt.savedSync
	}
	return ts
}

// persist saves connSt's state after the action. If the action changed a sync field,
// the session's other tabs on the same path get the reserved __sync__
// action, so each takes the stored sync fields and re-runs Mount. A failed save
// sends no sync: the store still holds the old fields, and a tab that took
// them could lose a newer value of its own.
func (ts tabSync) persist(ctx context.Context) {
	h, groupID := ts.h, ts.connSt.groupID
	all, synced := h.persistedFields(groupID, ts.connSt.state)
	if !h.storePersistFields(ctx, groupID, all) {
		return
	}
	ts.connSt.savedSync = synced
	if ts.before == nil || bytes.Equal(ts.before, synced) {
		return
	}

	enqueueSync(h.registry.GetByGroupExcept(groupID, ts.origin), ts.path)
	if gab, ok := h.config.PubSubBroadcaster.(pubsub.GroupActionBroadcaster); ok {
		if err := gab.PublishGroupAction(groupID, actionSync, map[string]interface{}{syncPathKey: ts.path}); err != nil {
			slog.Warn("Failed to publish tab sync to PubSub",
				slog.String("component", "live_handler"),
				slog.String("group_id", groupID),
				slog.Any("error", err))
		}
	}
}

// syncPathKey is the data key that carries the URL path of the tab that
// changed, so only tabs on the same path follow it.
const syncPathKey = "path"

// enqueueSync queues the reserved __sync__ action on the connections whose
// page is on path. The path also keeps another handler that shares the
// session and the broadcaster from following a change that is not its own.
func enqueueSync(conns []*session.Connection, path string) {
	for _, conn := range conns {
		if connectPath(conn) == path {
			enqueueTopicAction(conn, &session.DispatchRequest{Action: actionSync})
		}
	}
}

// connectPath is the URL path a connection's page was served from.
func connectPath(conn *session.Connection) string {
	if conn.Request == nil || conn.Request.URL == nil {
		return ""
	}
	return conn.Request.URL.Path
}

// syncFromStore replaces the sync fields of connSt's state with the session's
// stored ones. It reports false when the store holds nothing to take.
func (h *liveHandler) syncFromStore(connSt *connState) bool {
	if h.persistable == nil {
		return false
	}
	data := h.storedPersistFields(context.Background(), connSt.groupID)
	if data == nil {
		slog.Warn("Tab sync found no stored persist fields; instances that share a broadcaster must share a SessionStore",
			slog.String("component", "live_handler"),
			slog.String("group_id", connSt.groupID))
		return false
	}
	merged, err := h.persistable.MergeSyncFields(connSt.state, data)
	if err != nil {
		slog.Error("Failed to merge sync fields",
			slog.String("component", "live_handler"),
			slog.String("group_id", connSt.groupID),
			slog.Any("error", err))
		return false
	}
	connSt.state = merged
	return true
}

// storedPersistFields returns the persist fields the SessionStore holds for
// groupID, or nil if it holds none.
func (h *liveHandler) storedPersistFields(ctx context.Context, groupID string) []byte {
	stored := h.config.SessionStore.Get(ctx, groupID)
	if stored == nil {
		return nil
	}
	// stored can be []byte (from MemorySessionStore or RedisSessionStore)
	data, ok := stored.([]byte)
	if !ok {
		slog.Warn("Unexpected stored state type, ignoring",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID),
			slog.String("type", fmt.Sprintf("%T", stored)))
		return nil
	}
	return data
}

// restorePersistedState creates a state with persist fields restored from SessionStore.
// Returns nil if no stored state exists or no persist fields are configured.
func (h *liveHandler) restorePersistedState(ctx context.Context, groupID string) (interface{}, bool) {
	if h.persistable == nil {
		return nil, false
	}
	data := h.storedPersistFields(ctx, groupID)
	if data == nil {
		return nil, false
	}
	state, err := h.persistable.InjectPersistFields(data)
	if err != nil {
		slog.Error("Failed to inject persist fields",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID),
			slog.Any("error", err))
		return nil, false
	}
	return state, true
}

// processTopicPublishes drains pending ctx.Publish requests to topic
// subscribers. Called at the post-action, post-persistState site so a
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
// handleDispatchedAction — that is what makes the per-connection-state/
// reconciler guarantee free (no merge machinery). segmentMatch must be passed
// in: internal/session cannot import the root package (import cycle), and nil +
// pattern subscribers panics by design (Phase 0 contract — never a silent
// exact-only degradation).
func (h *liveHandler) dispatchToTopic(topic string, excludeConn *session.Connection, action string, data map[string]interface{}) {
	// Local fan-out: every local subscriber runs the action against its OWN
	// state via handleDispatchedAction. Kind is KindAction (the only v1 value),
	// set explicitly as a forward-compat placeholder.
	conns := h.registry.GetByTopicExcept(topic, excludeConn, segmentMatch)
	for _, conn := range conns {
		enqueueTopicAction(conn, &session.DispatchRequest{Action: action, Data: data, Kind: session.KindAction})
	}

	// Remote fan-out: publish to Redis over the single exact channel
	// livetemplate:topic:{name} for other instances. The publishing instance's
	// own SUBSCRIBE round-trips its message back, but RedisBroadcaster.handleMessage
	// drops same-instance messages (InstanceID filter) so local connections are
	// not double-dispatched.
	if tab, ok := h.config.PubSubBroadcaster.(pubsub.TopicActionBroadcaster); ok {
		if err := tab.PublishToTopic(topic, action, data); err != nil {
			slog.Warn("Failed to publish topic action to PubSub",
				slog.String("component", "live_handler"),
				slog.String("topic", topic),
				slog.String("action", action),
				slog.Any("error", err))
		}
	}

	slog.Debug("Dispatched publish to topic",
		slog.String("component", "live_handler"),
		slog.String("topic", topic),
		slog.String("action", action),
		slog.Int("local_connections", len(conns)))
}

// enqueueTopicAction queues a topic action on conn. A full queue drops a
// published action, but never a remount or a sync, so a busy page still
// reloads. Remounts that wait on one connection merge into one, and so do
// syncs, because each run works against the latest data.
func enqueueTopicAction(conn *session.Connection, req *session.DispatchRequest) {
	if req.Action == actionRemount || req.Action == actionSync {
		conn.EnqueueDispatchMerged(req)
		return
	}
	conn.EnqueueDispatch(req)
}

func resolveUpload(resolve UploadResolver, name string, declared uploadtypes.UploadConfig) (c uploadtypes.UploadConfig, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panicked: %v", r)
		}
	}()
	return resolve(name, declared), nil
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
	c, err := resolveUpload(h.config.uploadResolver, name, declared)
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

// remount re-runs Mount on a live connection, for a navigate (new query
// params from the client) or a Remount (the connection's latest params).
// ctx.Action()=="" matches connect-time Mount, and the connection keeps its
// connect kind, so IsNewConnect and IsReconnect answer as they did when the
// socket connected. It returns the context it ran Mount with, because the
// caller drains that context's publishes and streams.
func (h *liveHandler) remount(connSt *connState, ctx *Context, data map[string]interface{}, via string) (*Context, interface{}, error) {
	ctx = ctx.WithAction("").WithConnectKind(connSt.connectKind).WithData(data)
	start := h.metrics.Now()
	newState, err := callMount(h.config.Controller, connSt.state, ctx)
	h.recordAction(start, err)
	if err == nil {
		connSt.mountData = maps.Clone(data) // Mount may change ctx.Data() later
	}
	if dropped := ctx.pendingAsyncOps(); len(dropped) > 0 {
		slog.Warn("Async() calls in Mount are ignored (Async is only supported inside action handlers)",
			slog.String("component", "live_handler"),
			slog.String("via", via),
			slog.Int("dropped", len(dropped)))
	}
	return ctx, newState, err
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
		closeByServer(conn, reason)
	}
	if tab, ok := h.config.PubSubBroadcaster.(pubsub.TopicActionBroadcaster); ok {
		if err := tab.PublishToTopic(topic, actionClose, map[string]interface{}{"reason": reason}); err != nil {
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
func closeByServer(connection *session.Connection, reason string) {
	if err := connection.Send(WSCloseMessage, WSFormatCloseMessage(WSCloseByServer, reason)); err != nil {
		slog.Debug("close frame not sent; the socket closes without code 4000",
			slog.String("component", "live_handler"), slog.Any("error", err))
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
// Unlike ctx.Publish there is no action/persistState cycle to order against:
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
	case actionSync:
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

// handleDispatchedAction processes a broadcast action received via DispatchChan.
// Called from the connection's event loop goroutine, so all state access is serialized.
// Rate limiting is intentionally not applied — these are server-originated dispatches.
// Only a remount passes upgrade, the WebSocket upgrade request, to the topic ACL.
func (h *liveHandler) handleDispatchedAction(connSt *connState, connection *session.Connection, req *session.DispatchRequest, userID string, upgrade *http.Request) {
	connSt.clearErrors()

	ctx := NewContext(context.Background(), req.Action, req.Data).withConnectRequest(connection.Request)
	ctx = ctx.WithUserID(userID)
	ctx = ctx.WithGroupID(connSt.groupID)
	var aclRequest *http.Request
	if req.Action == actionRemount || req.Action == actionSync {
		aclRequest = upgrade
	}
	ctx = ctx.WithTopicSubscriber(h.topicSubscriberFor(connection, aclRequest))
	ctx = ctx.WithFlashSetter(connSt)
	// Wire Session so dispatched actions (from Publish fan-out or
	// Session.TriggerAction) can also call ctx.Session().TriggerAction
	// for follow-on server pushes. pendingTopicPublishes from ctx is still
	// dropped below to prevent storm loops, but TriggerAction goes
	// through a different queue (EnqueueDispatch directly) and is
	// allowed — each hop runs through a connection event loop, so the
	// only unbounded failure mode is a handler that recursively
	// re-triggers itself, which is a caller bug rather than framework
	// amplification. The dispatched-flagged session emits an
	// observability log on chained TriggerAction (#337).
	ctx = ctx.WithSession(newLocalSessionFromDispatched(h, connSt.groupID))
	if schema := h.config.Template.formSchema; schema != nil {
		ctx = ctx.WithFormSchema(schema)
	}

	var newState interface{}
	var err error
	var taken []byte // after a sync, the persist fields before Mount ran
	switch req.Action {
	case actionRemount:
		ctx, newState, err = h.remount(connSt, ctx, connSt.mountData, "Remount")
	case actionSync:
		if !h.syncFromStore(connSt) {
			return
		}
		taken, connSt.savedSync = h.persistedFields(connSt.groupID, connSt.state)
		connection.State = connSt.state // keep the stored fields even if Mount fails
		ctx, newState, err = h.remount(connSt, ctx, connSt.mountData, "Sync")
	default:
		newState, err = h.dispatch(connSt.state, ctx)
	}
	if err != nil {
		if !errors.Is(err, ErrMethodNotFound) {
			slog.Warn("Dispatched action failed",
				slog.String("component", "live_handler"),
				slog.String("action", req.Action),
				slog.String("group_id", connSt.groupID),
				slog.Any("error", err))
		}
		return
	}

	connSt.state = newState
	connection.State = connSt.state
	// A tab that follows a sync writes only when its own Mount changed a
	// persist field. Any other write could land after a newer one from the tab
	// that changed the field, and put the old value back.
	all, synced := h.persistedFields(connSt.groupID, connSt.state)
	if (taken == nil || !bytes.Equal(taken, all)) && h.storePersistFields(context.Background(), connSt.groupID, all) {
		connSt.savedSync = synced
	}

	// Chained Publish calls from dispatched actions are intentionally dropped:
	// the shared resolver means a topic action could re-Publish on every peer,
	// so the one-hop guard bounds the cascade (not the first hop).
	if dropped := ctx.pendingTopicPublishes(); len(dropped) > 0 {
		slog.Error("Publish calls inside a dispatched action are ignored (prevents broadcast storms)",
			slog.String("component", "live_handler"),
			slog.String("action", req.Action),
			slog.Int("dropped_count", len(dropped)))
	}

	if dropped := ctx.pendingAsyncOps(); len(dropped) > 0 {
		slog.Warn("Async() calls inside a dispatched action are ignored (Async is only supported inside action handlers)",
			slog.String("component", "live_handler"),
			slog.String("action", req.Action),
			slog.Int("dropped", len(dropped)))
	}

	if err := h.sendUpdate(connection, connSt.state, connSt.getMessages()); err != nil {
		slog.Warn("sendUpdate failed during dispatched action",
			slog.String("component", "live_handler"),
			slog.String("action", req.Action),
			slog.Any("error", err))
	}

	// A Remount's Mount (or a dispatched action) may restart its streams.
	startStreams(connSt, connection, ctx.pendingStreamOps())
}

// spawnAsyncWork launches a goroutine for an Async continuation. The goroutine
// runs work under a context tied to the connection's lifetime; on completion it
// enqueues the result onto DispatchChan as KindAsyncCompletion.
func spawnAsyncWork(connection *session.Connection, cont asyncContinuation) {
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			select {
			case <-connection.Done():
				cancel()
			case <-ctx.Done():
			}
		}()
		defer cancel()

		var result any
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("Async work panicked: %v", r)
				}
			}()
			result, err = cont.work(ctx)
		}()

		// Skip apply if the connection closed during work.
		select {
		case <-connection.Done():
			return
		default:
		}

		connection.EnqueueDispatch(&session.DispatchRequest{
			Kind: session.KindAsyncCompletion,
			Async: &session.AsyncCompletion{
				Result: result,
				Err:    err,
				Apply:  cont.apply,
			},
		})
	}()
}

// handleAsyncCompletion processes a KindAsyncCompletion dispatch request.
// Runs apply against the current connState (not a snapshot), persists, and
// re-renders the originating connection only.
func (h *liveHandler) handleAsyncCompletion(connSt *connState, connection *session.Connection, req *session.DispatchRequest) {
	what := "Async"
	if req.Async.Stream {
		what = "Stream"
	}
	var newState any
	var applyErr error
	ts := h.beginTabSync(connSt, connectPath(connection), connection)
	func() {
		defer func() {
			if r := recover(); r != nil {
				applyErr = fmt.Errorf("%s apply panicked: %v", what, r)
			}
		}()
		newState, applyErr = req.Async.Apply(connSt.state, req.Async.Result, req.Async.Err)
	}()
	if errors.Is(applyErr, errStreamSuperseded) {
		return
	}

	// Clear .lvt.Pending and re-render regardless of apply outcome so the
	// client never gets stuck on a "Loading…" frame. A stream event leaves it
	// to the Async work that set it.
	if tmpl, ok := connection.Template.(*Template); ok && !req.Async.Stream {
		tmpl.pending = false
	}

	if applyErr != nil {
		slog.Warn(what+" apply failed",
			slog.String("component", "live_handler"),
			slog.String("group_id", connSt.groupID),
			slog.Any("error", applyErr))
	} else {
		connSt.state = newState
		connection.State = connSt.state
		ts.persist(context.Background())
	}

	if err := h.sendUpdate(connection, connSt.state, connSt.getMessages()); err != nil {
		slog.Warn("sendUpdate failed during "+what+" completion",
			slog.String("component", "live_handler"),
			slog.Any("error", err))
	}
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

// httpTemplateSweepLoop periodically removes cached HTTP templates to prevent
// unbounded memory growth. In persistent mode, evicts entries whose session no
// longer exists in the SessionStore. In ephemeral mode (no SessionStore), evicts
// entries idle for longer than the configured ephemeralSweepTTL.
func (h *liveHandler) httpTemplateSweepLoop() {
	ticker := time.NewTicker(sweepInterval(h.persistable == nil, h.ephemeralSweepTTL))
	defer ticker.Stop()

	for {
		select {
		case <-h.shutdownChan:
			return
		case <-ticker.C:
			h.sweepStaleHTTPTemplates()
		}
	}
}

func (h *liveHandler) sweepStaleHTTPTemplates() {
	sweptSessions := make(map[string]struct{})

	if h.persistable == nil {
		// No persist fields: no SessionStore to check. Evict entries idle longer than the TTL.
		cutoff := time.Now().Add(-h.ephemeralSweepTTL).Unix()
		h.httpTemplates.Range(func(key, value any) bool {
			groupID := key.(string)
			entry := value.(*httpTemplateCacheEntry)
			if entry.lastAccessed.Load() < cutoff {
				h.httpTemplates.Delete(groupID)
				h.httpLastPaths.Delete(groupID)
				sweptSessions[groupID] = struct{}{}
			}
			return true
		})
	} else {
		activeSessions := make(map[string]struct{})
		for _, groupID := range h.config.SessionStore.List(context.Background()) {
			activeSessions[groupID] = struct{}{}
		}

		h.httpTemplates.Range(func(key, value any) bool {
			groupID := key.(string)
			if _, active := activeSessions[groupID]; !active {
				h.httpTemplates.Delete(groupID)
				h.httpLastPaths.Delete(groupID)
				sweptSessions[groupID] = struct{}{}
			}
			return true
		})

		// Sweep orphaned httpLastPaths entries from GET-only sessions that
		// never created httpTemplates entries.
		h.httpLastPaths.Range(func(key, value any) bool {
			groupID := key.(string)
			if _, active := activeSessions[groupID]; !active {
				h.httpLastPaths.Delete(groupID)
				sweptSessions[groupID] = struct{}{}
			}
			return true
		})
	}

	if len(sweptSessions) > 0 {
		slog.Debug("Swept stale HTTP cache entries",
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
	if err := h.actionGuard(ctx); err != nil {
		return &actionRefusedError{err: err}
	}
	return nil
}

// guardUpload runs the action guard for an upload over HTTP. After a refusal it writes
// the answer and returns false.
func (h *liveHandler) guardUpload(w http.ResponseWriter, r *http.Request, userID, groupID, action string, data map[string]interface{}) bool {
	if h.actionGuard == nil {
		return true
	}
	ctx := NewContext(r.Context(), action, data).withConnectRequest(withoutBody(r))
	err := h.guardAction(h.withHTTP(ctx.WithUserID(userID).WithGroupID(groupID), w, r))
	if errors.Is(err, ErrNotFound) {
		h.notFound(w, r)
	} else if err != nil {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	}
	return err == nil
}

// dispatchFromClient runs an action a client sent: after the action guard,
// and only for an action the controller has, so an unknown name never
// costs the guard's work.
func (h *liveHandler) dispatchFromClient(state interface{}, ctx *Context) (interface{}, error) {
	if h.actionGuard != nil && HasActionMethod(h.config.Controller, state, ctx.Action()) {
		if err := h.guardAction(ctx); err != nil {
			return state, err
		}
	}
	return h.dispatch(state, ctx)
}

// dispatch runs an action through DispatchWithState and records it.
func (h *liveHandler) dispatch(state interface{}, ctx *Context) (interface{}, error) {
	start := h.metrics.Now()
	newState, err := DispatchWithState(h.config.Controller, state, ctx)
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
// method, which the dispatch paths treat as a normal outcome.
func (h *liveHandler) recordAction(start time.Time, err error) {
	if h.metrics == nil {
		return
	}
	h.metrics.ActionProcessed(time.Since(start))
	if err == nil || errors.Is(err, ErrMethodNotFound) {
		return
	}
	var fieldErr FieldError
	var multiErr MultiError
	if errors.As(err, &fieldErr) || errors.As(err, &multiErr) {
		return
	}
	h.metrics.ErrorEncountered()
}

// recordUpdateSent records one tree update handed to a transport.
func (h *liveHandler) recordUpdateSent(tree map[string]interface{}, payloadBytes int) {
	if h.metrics == nil {
		return
	}
	h.recordSend(hasStaticsInTree(tree), payloadBytes)
}

func (h *liveHandler) recordSend(includesStatics bool, payloadBytes int) {
	if includesStatics {
		h.metrics.FullTreeSent()
	} else {
		h.metrics.DynamicsOnlySent()
	}
	h.metrics.UpdatePayloadSent(payloadBytes)
}

// encodeUpdate writes an update response as JSON to an HTTP client and records it.
func (h *liveHandler) encodeUpdate(w io.Writer, tree map[string]interface{}, response UpdateResponse) error {
	if h.metrics == nil {
		return jsonutil.API.NewEncoder(w).Encode(response)
	}
	cw := &countingWriter{w: w}
	if err := jsonutil.API.NewEncoder(cw).Encode(response); err != nil {
		return err
	}
	h.recordUpdateSent(tree, cw.n)
	return nil
}

type countingWriter struct {
	w io.Writer
	n int
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += n
	return n, err
}

// renderUpdateTree renders tmpl's next update into buf and returns it as the
// live handler sends it: decoded, with repeated statics interned (spec §2.5).
func renderUpdateTree(buf *bytes.Buffer, tmpl *Template, data interface{}, messages map[string]string) (map[string]interface{}, *string, error) {
	buf.Reset()
	title, err := tmpl.executeUpdates(buf, data, messages)
	if err != nil {
		return nil, nil, fmt.Errorf("template update failed: %w", err)
	}
	var tree map[string]interface{}
	if err := jsonutil.API.Unmarshal(buf.Bytes(), &tree); err != nil {
		return nil, nil, fmt.Errorf("failed to parse tree: %w", err)
	}
	send.InternStatics(tree)
	return tree, title, nil
}

// hasStaticsInTree recursively checks if a tree contains any statics.
// Used to determine if this is a full tree send or dynamics-only update.
func hasStaticsInTree(tree map[string]interface{}) bool {
	if tree == nil {
		return false
	}
	// Check for statics at current level, or a statics table (spec §2.5)
	if _, ok := tree["S"]; ok {
		return true
	}
	if s, ok := tree["s"]; ok {
		if arr, ok := s.([]interface{}); ok && len(arr) > 0 {
			return true
		}
		if arr, ok := s.([]string); ok && len(arr) > 0 {
			return true
		}
	}
	for _, v := range tree {
		if hasStaticsInValue(v) {
			return true
		}
	}
	return false
}

// hasStaticsInValue checks a decoded tree value: a nested node, or a list of
// them such as range items.
func hasStaticsInValue(v interface{}) bool {
	switch x := v.(type) {
	case map[string]interface{}:
		return hasStaticsInTree(x)
	case []interface{}:
		for _, item := range x {
			if hasStaticsInValue(item) {
				return true
			}
		}
	}
	return false
}

// writeUnauthorized sends a 401 response, adding WWW-Authenticate if the
// authenticator implements ChallengeAuthenticator (e.g., BasicAuthenticator).
func (h *liveHandler) writeUnauthorized(w http.ResponseWriter) {
	if ca, ok := h.config.Authenticator.(ChallengeAuthenticator); ok {
		w.Header().Set("WWW-Authenticate", ca.WWWAuthenticate())
	}
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}

// sendUpdate generates and sends a template update to a single connection.
// If messages is nil, no errors/flash will be included in the template.
func (h *liveHandler) sendUpdate(conn *session.Connection, data interface{}, messages map[string]string) error {
	return h.sendUpdateWith(conn, conn.Send, data, messages)
}

// sendReply is sendUpdate for the answer to a message of the browser of conn.
func (h *liveHandler) sendReply(conn *session.Connection, data interface{}, messages map[string]string) error {
	return h.sendUpdateWith(conn, conn.Reply, data, messages)
}

func (h *liveHandler) sendUpdateWith(conn *session.Connection, send func(int, []byte) error, data interface{}, messages map[string]string) error {
	// Use the connection's cloned template for independent tree diffing
	var buf bytes.Buffer

	// Type assert Template from interface{} to *Template
	tmpl, ok := conn.Template.(*Template)
	if !ok {
		return fmt.Errorf("invalid template type in connection")
	}

	tree, title, err := renderUpdateTree(&buf, tmpl, data, messages)
	if err != nil {
		return err
	}

	response := UpdateResponse{
		Tree:  tree,
		Title: title,
		Meta: &ResponseMetadata{
			Success: true,
			Errors:  nil,
		},
	}

	// Encode response
	responseBytes, err := jsonutil.API.Marshal(response)
	if err != nil {
		return fmt.Errorf("failed to marshal response: %w", err)
	}

	// Debug log wire format metrics
	includesStatics := hasStaticsInTree(tree)
	if h.metrics != nil {
		h.recordSend(includesStatics, len(responseBytes))
	}
	slog.Debug("sendUpdate",
		slog.String("component", "live_handler"),
		slog.Int("payload_bytes", len(responseBytes)),
		slog.Bool("includes_statics", includesStatics),
	)

	return send(WSTextMessage, responseBytes)
}

// handlePubSubMessage handles incoming pub/sub broadcast messages from other instances.
//
// This is called by the RedisBroadcaster subscriber when a message is received.
// It deserializes the payload and fans it out to relevant local connections.
func (h *liveHandler) handlePubSubMessage(msg *pubsub.BroadcastMessage) error {
	// Deserialize the payload
	var data interface{}
	if err := jsonutil.API.Unmarshal(msg.Payload, &data); err != nil {
		return fmt.Errorf("failed to unmarshal payload: %w", err)
	}

	// Fan out based on message scope
	switch msg.Scope {
	case pubsub.ScopeGlobal:
		// Broadcast to all local connections
		connections := h.registry.GetAll()
		for _, conn := range connections {
			if err := h.sendUpdate(conn, data, nil); err != nil {
				slog.Warn("Failed to send broadcast",
					slog.String("component", "pubsub_handler"),
					slog.String("scope", "global"),
					slog.Any("error", err))
			}
		}
		slog.Debug("Fanned out broadcast",
			slog.String("component", "pubsub_handler"),
			slog.String("scope", "global"),
			slog.Int("count", len(connections)))

	case pubsub.ScopeGroup:
		// Broadcast to all connections in the group
		connections := h.registry.GetByGroup(msg.GroupID)
		for _, conn := range connections {
			if err := h.sendUpdate(conn, data, nil); err != nil {
				slog.Warn("Failed to send broadcast",
					slog.String("component", "pubsub_handler"),
					slog.String("scope", "group"),
					slog.String("target_id", msg.GroupID),
					slog.Any("error", err))
			}
		}
		slog.Debug("Fanned out broadcast",
			slog.String("component", "pubsub_handler"),
			slog.String("scope", "group"),
			slog.String("target_id", msg.GroupID),
			slog.Int("count", len(connections)))

	case pubsub.ScopeUser:
		// Broadcast to all connections for the user
		connections := h.registry.GetByUser(msg.UserID)
		for _, conn := range connections {
			if err := h.sendUpdate(conn, data, nil); err != nil {
				slog.Warn("Failed to send broadcast",
					slog.String("component", "pubsub_handler"),
					slog.String("scope", "user"),
					slog.String("target_id", msg.UserID),
					slog.Any("error", err))
			}
		}
		slog.Debug("Fanned out broadcast",
			slog.String("component", "pubsub_handler"),
			slog.String("scope", "user"),
			slog.String("target_id", msg.UserID),
			slog.Int("count", len(connections)))

	default:
		return fmt.Errorf("unknown broadcast scope: %s", msg.Scope)
	}

	return nil
}

// handleGroupActionMessage handles incoming group action messages from other instances.
//
// This is called by the RedisBroadcaster when a group action message is received from
// a remote instance. It enqueues the action dispatch on all local connections in the
// target group via their DispatchChan, ensuring state mutations happen in each
// connection's event loop goroutine.
// Note: own-instance messages are already filtered by RedisBroadcaster.handleMessage
// (line ~434 in redis.go) before routing here. No InstanceID check needed.
func (h *liveHandler) handleGroupActionMessage(msg *pubsub.GroupActionMessage) error {
	connections := h.registry.GetByGroup(msg.GroupID)
	if len(connections) == 0 {
		slog.Debug("No local connections for group action",
			slog.String("component", "pubsub_handler"),
			slog.String("group_id", msg.GroupID),
			slog.String("action", msg.Action))
		return nil
	}

	if msg.Action == actionSync {
		path, _ := msg.Data[syncPathKey].(string)
		enqueueSync(connections, path)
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
// state via handleDispatchedAction (the reconciler guarantee, cross-instance).
//
// excludeConn is nil: the publisher's sender-exclusion (use case I) is applied
// on the ORIGINATING instance's local fan-out (dispatchToTopic); the sending
// connection does not exist on this receiving instance. Own-instance messages
// are already dropped by RedisBroadcaster.handleMessage (InstanceID filter)
// before routing here, so the publisher's own subscribers are not
// double-dispatched.
func (h *liveHandler) handleTopicActionMessage(msg *pubsub.GroupActionMessage) error {
	if msg.Action == actionClose {
		// A revocation from another instance: close directly, never through
		// the queue that can drop it (see liveHandler.Close).
		reason, _ := msg.Data["reason"].(string)
		for _, conn := range h.closeTargets(msg.Topic) {
			closeByServer(conn, reason)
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

// Shutdown gracefully shuts down the LiveHandler.
//
// It stops accepting new WebSocket connections, sends close frames to all
// active connections, and waits for connections to finish (respecting ctx timeout).
//
// This method can be called multiple times safely (only first call has effect).
func (h *liveHandler) Shutdown(ctx context.Context) error {
	var shutdownErr error

	if h.shutdownTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.shutdownTimeout)
		defer cancel()
	}

	h.shutdownOnce.Do(func() {
		slog.Info("Starting graceful shutdown",
			slog.String("component", "live_handler"))

		// Mark as shutting down (stops accepting new connections)
		h.isShutdown.Store(true)
		close(h.shutdownChan)

		// Get all active connections
		connections := h.registry.GetAll()
		slog.Info("Closing active connections",
			slog.String("component", "live_handler"),
			slog.Int("count", len(connections)))

		// Send close frames to all connections
		closeMessage := WSFormatCloseMessage(WSCloseGoingAway, "Server shutting down")
		for _, conn := range connections {
			// Send close frame (best effort, ignore errors)
			if conn.Conn != nil {
				_ = conn.Send(WSCloseMessage, closeMessage)
			}
		}

		// Wait for all connection goroutines to finish
		done := make(chan struct{})
		go func() {
			h.shutdownWg.Wait()
			close(done)
		}()

		// Wait for shutdown or timeout
		select {
		case <-done:
			slog.Info("All connections closed gracefully",
				slog.String("component", "live_handler"))
		case <-ctx.Done():
			slog.Warn("Shutdown timeout reached, forcing close of remaining connections",
				slog.String("component", "live_handler"))
			shutdownErr = ctx.Err()

			// Force close remaining connections
			for _, conn := range h.registry.GetAll() {
				if conn.Conn != nil {
					if err := conn.Conn.Close(); err != nil {
						slog.Warn("Failed to force close connection",
							slog.String("component", "live_handler"),
							slog.Any("error", err))
					}
				}
			}
		}

		slog.Info("Shutdown complete",
			slog.String("component", "live_handler"))
	})

	return shutdownErr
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
)

// streamProxiedPart streams one Proxied file part straight to Controller.OnUpload
// with zero local-disk staging, then records the result as a completed upload
// entry (ExternalRef set by the handler via SetResult) so the follow-on action
// reads it via ctx.GetCompletedUploads. Accept is validated from the header
// before any bytes are read; MaxFileSize is enforced mid-stream by LimitGuard.
func (h *liveHandler) streamProxiedPart(part *multipart.Part, uploadRegistry uploadRegistry, ctx *Context) error {
	field := part.FormName()
	cfg, _ := h.requestUploadConfig(uploadRegistry, field)

	if err := upload.ValidateFileHeader(part.FileName(), part.Header.Get("Content-Type"), cfg); err != nil {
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

	if err := streamer.OnUpload(up, ctx); err != nil {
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
	var storeErr error
	for _, meta := range msg.Entries {
		file, err := h.directUpload(ctx, directFileKey(groupID, page, msg.UploadName, meta.Ref, meta.ClientName))
		if err != nil {
			storeErr = err
		}
		if file.ID == "" {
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
		slog.Warn("Refused the address of a direct upload: this session did not get it on this page for this field and file name, or it is too old. Several servers must share one SessionStore",
			slog.String("component", "upload_handler"),
			slog.String("upload_name", msg.UploadName),
			slog.Int("files", len(unknown)),
			slog.Any("store_error", storeErr))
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
	if err := upload.ValidateFileHeader(part.FileName(), part.Header.Get("Content-Type"), cfg); err != nil {
		return err
	}

	entryID, err := upload.GenerateEntryID()
	if err != nil {
		return fmt.Errorf("failed to generate entry ID: %w", err)
	}

	var dstPath string
	if cfg.Dir != "" {
		dstPath, err = upload.CreateRetainedFile(cfg.Dir, field, entryID)
	} else if tfm, ok := h.tempFileManager.(*upload.TempFileManager); ok && tfm != nil {
		dstPath, err = tfm.CreateTempFile(uploadDir, field, entryID)
	} else {
		return &upload.ValidationError{Field: field, Message: "uploads unavailable: temp file manager not initialized"}
	}
	if err != nil {
		return fmt.Errorf("failed to create upload file: %w", err)
	}

	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("failed to open upload file: %w", err)
	}
	guard := upload.NewLimitGuard(part, cfg.MaxFileSize)
	_, copyErr := io.Copy(dst, guard)
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		if copyErr != nil && closeErr != nil {
			slog.Warn("Volume staging failed on both write and close",
				slog.String("component", "upload_handler"),
				slog.Any("write_error", copyErr),
				slog.Any("close_error", closeErr))
		}
		if rmErr := os.Remove(dstPath); rmErr != nil {
			slog.Warn("Failed to remove upload file",
				slog.String("component", "upload_handler"),
				slog.String("path", dstPath),
				slog.Any("error", rmErr))
		}
		if errors.Is(copyErr, uploadtypes.ErrUploadTooLarge) {
			return &upload.ValidationError{Field: field, Message: fmt.Sprintf("file exceeds maximum size of %d bytes", cfg.MaxFileSize)}
		}
		if copyErr != nil {
			return fmt.Errorf("failed to write upload file: %w", copyErr)
		}
		return fmt.Errorf("failed to close upload file: %w", closeErr)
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
		if rmErr := os.Remove(dstPath); rmErr != nil {
			slog.Warn("Failed to remove orphaned upload file",
				slog.String("component", "upload_handler"),
				slog.String("path", dstPath),
				slog.Any("error", rmErr))
		}
		return err
	}
	return nil
}

// handleUploadStart processes upload_start action from WebSocket client.
// Client sends file metadata, server creates upload entries and responds with entry IDs.
func (h *liveHandler) handleUploadStart(ctx context.Context, rawData []byte, state *connState, uploadRegistry uploadRegistry, connection *session.Connection) error {
	// An upload starts staging files, so it passes the action guard first.
	if h.actionGuard != nil {
		guardCtx := NewContext(context.Background(), "upload_start", nil).withConnectRequest(connection.Request)
		guardCtx = guardCtx.WithUserID(connection.UserID).WithGroupID(connection.GroupID)
		if err := h.guardAction(guardCtx); err != nil {
			return err
		}
	}
	// A new choice of files replaces the ones that failed.
	hadFailed := false
	if registry, ok := uploadRegistry.(*upload.Registry); ok {
		if startMsg, err := upload.ParseUploadStartMessage(rawData); err == nil {
			if u := registry.GetAllUploads()[startMsg.UploadName]; u != nil {
				hadFailed = u.RemoveFailed()
			}
		}
	}

	response, err := h.buildUploadStartResponse(rawData, state.uploadDir, uploadRegistry, false)
	if err != nil {
		return err
	}

	// This connection knows the address. But the client uses HTTP for the end of the
	// upload if the connection is gone then.
	h.keepDirectLater(ctx, connection.GroupID, h.directPage(connection.Request), response)

	// Send UploadStartResponse to client so it can create upload entries
	responseData, err := jsonutil.API.Marshal(response)
	if err != nil {
		return fmt.Errorf("failed to marshal upload_start response: %w", err)
	}

	if err := connection.Reply(WSTextMessage, responseData); err != nil {
		return fmt.Errorf("failed to send upload_start response: %w", err)
	}

	// The client creates the new entries from this response, so the page needs
	// an update only to take an old error away.
	if hadFailed {
		return h.sendReply(connection, state.state, state.getMessages())
	}
	return nil
}

// buildUploadStartResponse validates the requested files and produces the
// per-entry handshake reply (mode, validation, presigned meta) WITHOUT sending
// it. Both the WebSocket handler and the HTTP fallback (used when the socket is
// disabled) call this and transmit the result over their own transport.
// buildUploadStartResponse handles an upload_start handshake. overHTTP is true
// for the WebSocket-disabled HTTP fallback, where a Volume field's bytes arrive
// via a later multipart POST (stageVolumePart) rather than chunks — so it must
// not pre-create the chunk staging file, which would orphan an empty file at Dir.
func (h *liveHandler) buildUploadStartResponse(rawData []byte, uploadDir string, uploadRegistry uploadRegistry, overHTTP bool) (*upload.UploadStartResponse, error) {
	// Parse upload_start message from raw transport data
	startMsg, err := upload.ParseUploadStartMessage(rawData)
	if err != nil {
		return nil, fmt.Errorf("invalid upload_start message: %w", err)
	}

	// Type assert to get concrete Registry type
	registry, ok := uploadRegistry.(*upload.Registry)
	if !ok {
		return nil, fmt.Errorf("invalid upload registry type")
	}

	// Get upload configuration
	uploadObj := registry.GetUpload(startMsg.UploadName)
	if uploadObj == nil {
		return nil, fmt.Errorf("upload %q not configured", startMsg.UploadName)
	}

	uploadInstance, ok := uploadObj.(*upload.Upload)
	if !ok {
		return nil, fmt.Errorf("invalid upload object type")
	}

	// Validate file count
	validateCount := upload.ValidateCount
	if overHTTP && uploadInstance.Config.Mode == uploadtypes.UploadModeDirect {
		validateCount = validateDirectCount
	}
	if err := validateCount(len(startMsg.Files), uploadInstance.Config); err != nil {
		return nil, fmt.Errorf("file count validation failed: %w", err)
	}

	// Create upload entries for each file
	response := &upload.UploadStartResponse{
		UploadName: startMsg.UploadName,
		ChunkSize:  max(uploadInstance.Config.ChunkSize, 0),
		Entries:    make([]upload.UploadEntryInfo, 0, len(startMsg.Files)),
	}

	autoUpload := uploadInstance.Config.AutoUpload
	mode := uploadInstance.Config.Mode
	add := uploadInstance.Adder()

	for _, fileMeta := range startMsg.Files {
		// Generate entry ID
		entryID, err := upload.GenerateEntryID()
		if err != nil {
			return nil, fmt.Errorf("failed to generate entry ID: %w", err)
		}

		// Create upload entry with metadata
		entry := &uploadtypes.UploadEntry{
			ID:         entryID,
			ClientName: fileMeta.Name,
			ClientType: fileMeta.Type,
			ClientSize: fileMeta.Size,
			Progress:   0,
			Done:       false,
			Valid:      false, // Will be validated when entry is added
			BytesRecv:  0,
		}

		entryInfo := upload.UploadEntryInfo{
			EntryID:    entryID,
			ClientName: fileMeta.Name,
			AutoUpload: autoUpload,
		}

		switch mode {
		case uploadtypes.UploadModeDirect:
			// Direct: presign so the browser PUTs straight to cloud storage.
			// Guard a config that set Mode:Direct without an External presigner —
			// the back-compat shim only promotes External-without-Mode, so this
			// explicit shape would otherwise nil-panic.
			if uploadInstance.Config.External == nil {
				entryInfo.Error = "Direct upload mode requires an External presigner"
				break
			}
			presignMeta, err := uploadInstance.Config.External.Presign(entry)
			if err != nil {
				entryInfo.Error = fmt.Sprintf("failed to presign: %v", err)
			} else {
				entry.ExternalRef = presignMeta.URL
				if err := add(entry); err != nil {
					entryInfo.Error = err.Error()
				} else {
					entryInfo.Valid = true
					entryInfo.ClientType = entry.ClientType
					entryInfo.External = &upload.ExternalUploadMeta{
						Uploader: presignMeta.Uploader,
						URL:      presignMeta.URL,
						Fields:   presignMeta.Fields,
						Headers:  presignMeta.Headers,
					}
				}
			}

		case uploadtypes.UploadModeProxied:
			// Bytes arrive via a follow-on HTTP multipart POST that streams them
			// straight to OnUpload. Nothing stages here — validate metadata only
			// so the client can reject early before uploading. The returned
			// EntryID is informational: Proxied has no chunked/cancel-by-ID
			// protocol, and streamProxiedPart creates the authoritative entry when
			// the bytes arrive (validating Accept again from the part header).
			if err := upload.ValidateEntry(entry, uploadInstance.Config); err != nil {
				entryInfo.Error = err.Error()
			} else {
				entryInfo.Valid = true
			}

		case uploadtypes.UploadModePreview:
			// The file stays on the device; only its metadata reaches the server.
			// Record a metadata-only entry (Preview=true, no TempPath/ExternalRef)
			// so the app can render a placeholder via GetCompletedUploads, then
			// the client shows the bytes locally via URL.createObjectURL.
			if err := upload.ValidateEntry(entry, uploadInstance.Config); err != nil {
				entryInfo.Error = err.Error()
			} else {
				entry.Preview = true
				entry.Valid = true
				entry.Done = true
				entry.Progress = 100
				if err := add(entry); err != nil {
					entryInfo.Error = err.Error()
				} else {
					entryInfo.Valid = true
				}
			}

		default: // UploadModeVolume
			if overHTTP {
				// WS-disabled: the bytes arrive via a multipart POST that
				// stageVolumePart writes (retained under Dir), not via chunks. So
				// validate metadata only — pre-creating a staging file here would
				// orphan an empty file at Dir, since each HTTP request gets a fresh
				// registry and the chunk handler never runs.
				if err := upload.ValidateEntry(entry, uploadInstance.Config); err != nil {
					entryInfo.Error = err.Error()
				} else {
					entryInfo.Valid = true
				}
			} else {
				// Create the staging file the chunk handler appends to. With Dir set
				// the file is retained there (the app owns its lifecycle); otherwise
				// it stages in the folder of the connection and is cleaned on disconnect.
				var tempPath string
				var err error
				if dir := uploadInstance.Config.Dir; dir != "" {
					tempPath, err = upload.CreateRetainedFile(dir, startMsg.UploadName, entryID)
				} else if tfm, ok := h.tempFileManager.(*upload.TempFileManager); ok && tfm != nil {
					tempPath, err = tfm.CreateTempFile(uploadDir, startMsg.UploadName, entryID)
				} else {
					entryInfo.Error = "uploads unavailable: temp file manager not initialized"
					break
				}
				if err != nil {
					entryInfo.Error = fmt.Sprintf("failed to create upload file: %v", err)
				} else {
					entry.TempPath = tempPath
					if err := add(entry); err != nil {
						entryInfo.Error = err.Error()
						if rmErr := os.Remove(tempPath); rmErr != nil {
							slog.Warn("Failed to remove upload file",
								slog.String("component", "upload_handler"),
								slog.String("path", tempPath),
								slog.Any("error", rmErr))
						}
					} else {
						entryInfo.Valid = true
					}
				}
			}
		}

		entryInfo.Mode = mode.String()
		response.Entries = append(response.Entries, entryInfo)
	}

	return response, nil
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

// removeUploadFolder removes the files of one connection or one request.
func removeUploadFolder(files uploadTempFileManager, name string) {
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
		sendErr := h.sendReply(connection, state.state, state.getMessages())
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

	// Type assert to get concrete Registry type
	registry, ok := uploadRegistry.(*upload.Registry)
	if !ok {
		return fmt.Errorf("invalid upload registry type")
	}

	// Get upload object
	uploadObj := registry.GetUpload(completeMsg.UploadName)
	if uploadObj == nil {
		return fmt.Errorf("upload %q not found", completeMsg.UploadName)
	}

	uploadInstance, ok := uploadObj.(*upload.Upload)
	if !ok {
		return fmt.Errorf("invalid upload object type")
	}

	// Mark all entries as done. A file that came in chunks must have the size
	// that the client announced.
	inChunks := uploadInstance.Config.Mode == uploadtypes.UploadModeVolume
	arrived := false
	for _, entryID := range completeMsg.EntryIDs {
		entry := uploadInstance.GetEntry(entryID)
		if entry != nil && entry.Error != "" {
			continue
		}
		if inChunks && entry != nil && !entry.Done && entry.TempPath != "" && entry.BytesRecv != entry.ClientSize {
			slog.Warn("Upload is not complete",
				slog.String("component", "upload_handler"),
				slog.String("entry_id", entryID),
				slog.Int64("bytes_received", entry.BytesRecv),
				slog.Int64("bytes_announced", entry.ClientSize))
			failUpload(uploadInstance, entry)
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

	// Get completed valid entries
	completedEntries := uploadInstance.GetCompletedEntries()

	// Prepare response
	response := &upload.UploadCompleteResponse{
		UploadName: completeMsg.UploadName,
		Success:    true,
		Error:      "",
	}

	// Hybrid approach: Trigger action with special upload action name
	// Controllers can handle "upload_<field>_complete" action
	if arrived && len(completedEntries) > 0 {
		uploadAction := fmt.Sprintf("upload_%s_complete", completeMsg.UploadName)

		// Create Context for action dispatch
		actionCtx := NewContext(ctx, uploadAction, make(map[string]interface{})).withConnectRequest(connection.Request)
		actionCtx = actionCtx.WithUploads(uploadRegistry)
		actionCtx = actionCtx.WithUserID(connection.UserID)
		actionCtx = actionCtx.WithGroupID(connection.GroupID)
		actionCtx = actionCtx.WithTopicSubscriber(h.topicSubscriberFor(connection, nil))
		actionCtx = actionCtx.WithFlashSetter(state)
		actionCtx = actionCtx.WithSession(newLocalSession(h, connection.GroupID))

		// Dispatch action using Controller+State pattern
		ts := h.beginTabSync(state, connectPath(connection), connection)
		newState, actionErr := h.dispatchFromClient(state.state, actionCtx)
		if actionErr != nil && !errors.Is(actionErr, ErrMethodNotFound) {
			slog.Warn("Upload action failed",
				slog.String("component", "upload_handler"),
				slog.String("action", uploadAction),
				slog.Any("error", actionErr))
			response.Success = false
			response.Error = actionErr.Error()
		} else if actionErr == nil {
			state.state = newState
			// Persist the upload result so it survives a page refresh, matching
			// the WS-action and HTTP-POST action paths. Without this, uploads
			// completed over WebSocket (Direct, Volume) update only the in-memory
			// connection state and are lost on reload.
			ts.persist(ctx)
			connection.State = state.state
			// Drain ctx.Publish from an upload-complete handler — consistent
			// with the WS-action and HTTP-POST action paths.
			h.processTopicPublishes(connection, actionCtx.pendingTopicPublishes())

			if dropped := actionCtx.pendingAsyncOps(); len(dropped) > 0 {
				slog.Warn("Async() calls inside an upload handler are ignored (Async is only supported inside action handlers)",
					slog.String("component", "upload_handler"),
					slog.Int("dropped", len(dropped)))
			}
		}
	}

	// Send tree update to current connection to show upload completion immediately
	// This replaces the old upload_complete response to avoid duplicate messages
	if err := h.sendReply(connection, state.state, state.getMessages()); err != nil {
		slog.Warn("Failed to send tree update after upload",
			slog.String("component", "upload_handler"),
			slog.Any("error", err))
		return nil // Don't fail the upload, just skip the update
	}

	return nil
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
