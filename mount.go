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
	"maps"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strconv"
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
	//  2. Sends close frames to all active WebSocket connections. With a PubSub
	//     broadcaster and 100 pages or more, it does this in groups, over 5 seconds or
	//     half of the time of the context. A page works until its turn
	//  3. Waits until the connections end and no action runs on them
	//
	// The context timeout controls how long to wait for connections to close.
	// After the timeout, remaining connections are forcefully closed.
	//
	// Call it before Shutdown of the http.Server, which does not wait for WebSockets.
	// With several handlers, call it for all of them at the same time.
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
	leftForms       sync.Map // id of a page → *leftForm
	outbox          outbox   // the changes for the other servers
	lives           sync.Map // group → weak.Pointer[sessionLife]
	pendingMessages sync.Map // browserKey → *pendingMessages (messages an HTTP response showed, for the WebSocket connect that follows)

	// ephemeralSweepTTL is how long httpTabs keeps an idle tab of a page without persist fields.
	// Always positive; defaults to defaultEphemeralSweepTTL.
	ephemeralSweepTTL time.Duration

	// actionGuard runs before each action a client sends (WithActionGuard).
	actionGuard func(ctx *Context) error

	// notFoundHandler answers the handler's 404s (WithNotFoundHandler).
	notFoundHandler http.Handler

	// Graceful shutdown state
	shutdownTimeout time.Duration  // WithShutdownTimeout; 0 = only Shutdown's context bounds the wait
	shutdownChan    chan struct{}  // closed after shutdownWg is empty
	shutdownDone    chan struct{}  // closed after that, when the outbox is empty too
	shutdownWg      sync.WaitGroup // the WebSockets, from enter to the end
	shutdownMu      sync.Mutex     // so that no WebSocket enters after Shutdown started to wait
	isShutdown      atomic.Bool    // Shutdown started. Open pages still work, see IsClosing
	isDown          atomic.Bool    // as shutdownDone
	closeBy         time.Time      // when the last page gets its close message, with shutdownMu

	warnNoReadLimit sync.Once
	warnWriteLimit  sync.Once

	directUploads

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

// flashKey is a bare flash key (no "_flash:" prefix) — distinct from prefixed keys in connState.messages.
type flashKey string

type connState struct {
	state        interface{}            // Typed state (cloned per session)
	messages     map[string]string      // keys: field errors (plain) + flash (prefixed with "_flash:"); note: flashExpiry below uses bare keys (typed as flashKey)
	uploadErrors map[string]string      // the part of messages that the last upload action set
	fresh        []flashKey             // the flash that this turn set, for the message of a redirect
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
	loop         *socket                  // nil over HTTP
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
	c.fresh = append(c.fresh, flashKey(key))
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
	c.flashExpiry, c.fresh = nil, c.fresh[:0]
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

// getFlashValues returns all flash messages as url.Values for cookie encoding. A key has a second
// value if its message has a FlashExpiry: the seconds that are left.
func (c *connState) getFlashValues() url.Values {
	c.pruneExpiredFlash()
	c.messagesMu.RLock()
	defer c.messagesMu.RUnlock()
	vals := url.Values{}
	if isOver(&c.life) { // the cookie would be for the next person
		return vals
	}
	for k, v := range c.messages {
		if strings.HasPrefix(k, lvtcontext.FlashPrefix) {
			key := strings.TrimPrefix(k, lvtcontext.FlashPrefix)
			vals.Set(key, v)
			if end, ok := c.flashExpiry[flashKey(key)]; ok {
				vals.Add(key, strconv.Itoa(max(1, int(math.Ceil(time.Until(end).Seconds())))))
			}
		}
	}
	return vals
}

// flashOf reads one key of getFlashValues. left is 0 for a message that stays.
func flashOf(values []string) (message string, left time.Duration) {
	if len(values) > 1 {
		seconds, _ := strconv.ParseUint(values[1], 10, 32) // the browser can send any text
		left = time.Duration(seconds) * time.Second
	}
	return values[0], left
}

// newFlash starts a turn, see fresh.
func (c *connState) newFlash() {
	c.messagesMu.Lock()
	defer c.messagesMu.Unlock()
	c.fresh = c.fresh[:0]
}

// keepFresh removes the flash of earlier turns, as a new load of the page does.
func (c *connState) keepFresh() {
	for key := range c.getFlashValues() {
		if !slices.Contains(c.fresh, flashKey(key)) {
			c.clearFlashKey(key)
		}
	}
}

// takeFlash takes the flash for the next page. It is what this turn set. A new connection has had no
// turn, so all its flash goes along.
func (c *connState) takeFlash() url.Values {
	vals := c.getFlashValues()
	for key := range vals {
		if slices.Contains(c.fresh, flashKey(key)) {
			c.clearFlashKey(key)
		} else {
			delete(vals, key)
		}
	}
	return vals
}

// flashEnds gives the end of each message with a FlashExpiry.
func (c *connState) flashEnds() map[flashKey]time.Time {
	c.messagesMu.RLock()
	defer c.messagesMu.RUnlock()
	return maps.Clone(c.flashExpiry)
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

// maxCookie is how many bytes a browser takes for the name and the value of a cookie. It drops a
// longer one.
const maxCookie = 4096

// flashText is the flash as the value of its cookie.
func flashText(vals url.Values) string {
	text := vals.Encode()
	if size := len(flashCookieName) + len(text); size > maxCookie {
		slog.Warn("The flash of a redirect is too long for a cookie, so the browser drops it",
			slog.String("component", "live_handler"), slog.Int("bytes", size), slog.Int("max", maxCookie))
	}
	return text
}

func setFlashCookie(w http.ResponseWriter, vals url.Values) {
	if len(vals) == 0 {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     flashCookieName,
		Value:    flashText(vals),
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

	r, token, sent := h.takePageToken(r)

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
	if err := calledInRequest("request", func() error { h.handleHTTP(w, r, token, sent); return nil }); err != nil {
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
	expiry   map[flashKey]time.Time // see connState.flashExpiry
}

// browserKey is as near as core gets to one browser. An Authenticator can put several users
// into one session group, and no user may see the errors of a different one.
type browserKey struct{ groupID, userID string }

// withHTTP gives ctx the HTTP request and response of an action, and the
// template's TrustForwardedHeaders setting that SignIn reads.
func (h *liveHandler) withHTTP(ctx *Context, w http.ResponseWriter, r *http.Request) *Context {
	ctx.shared.inRequest, ctx.shared.hasHandler = true, true
	return ctx.WithHTTP(w, r).withTrustForwardedHeaders(h.config.Template.config.TrustForwardedHeaders)
}

// parkPendingMessages keeps messages, which the caller must not change afterwards.
func (h *liveHandler) parkPendingMessages(browser browserKey, entry *pendingMessages) {
	if len(entry.messages) == 0 {
		return
	}
	h.pendingMessages.Store(browser, entry)
	time.AfterFunc(pendingMessagesTTL, func() {
		h.pendingMessages.CompareAndDelete(browser, entry)
	})
}

// parkPendingFlash parks the flash of a PRG GET.
func (h *liveHandler) parkPendingFlash(browser browserKey, values url.Values) {
	flash := &connState{messages: make(map[string]string, len(values))}
	for key, vs := range values {
		message, left := flashOf(vs)
		flash.setFlash(key, message, left)
	}
	h.parkPendingMessages(browser, &pendingMessages{messages: flash.messages, expiry: flash.flashExpiry})
}

func (h *liveHandler) takePendingMessages(browser browserKey, connSt *connState) {
	v, ok := h.pendingMessages.LoadAndDelete(browser)
	if !ok {
		return
	}
	parked := v.(*pendingMessages)
	for key, message := range parked.messages {
		if name, isFlash := strings.CutPrefix(key, lvtcontext.FlashPrefix); isFlash {
			end, ends := parked.expiry[flashKey(name)]
			if left := time.Until(end); !ends {
				connSt.setFlash(name, message, 0)
			} else if left > 0 {
				connSt.setFlash(name, message, left)
			}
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
	since           uint64      // the last answer over HTTP before open read the data
	start           any         // the state before Mount
	end             *sessionEnd // of the Mount of open
	isLoading       bool        // the browser gets the page without the work of Mount, see connectsLater
}

// fields says which stored fields the request gets, see pageRecord.
func (q *pageRequest) fields(isAsset bool) (pageName, from string, reader storeReader) {
	r := q.r
	pageName, reader = q.h.pageName(r, q.token), readByOther
	switch {
	case isAsset && r.Method == http.MethodGet:
		reader = readByAsset
	case r.Method == http.MethodGet || q.token.name != "":
		reader = readByPage
	case r.Method == http.MethodPost && wantsJSON(r):
		reader = readByLive
	case r.Method == http.MethodPost:
		from = q.h.referringPage(r)
	}
	return pageName, from, reader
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
	pageName, from, reader := q.fields(isAssetRequest)

	if isPageLoad && h.persistable != nil {
		h.openedPages.Store(groupID, openedPage{pageName, time.Now()})
	}
	var opening *pageOpening
	if h.persistable != nil && q.token.name == "" && (isPageLoad || r.Method == http.MethodPost && !wantsJSON(r)) {
		opening = h.opens(ctx, groupID)
	}
	q.opened, q.since = time.Now(), tabsOfProcess.now()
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
				message, left := flashOf(values)
				connSt.setFlash(key, message, left)
			}
			h.parkPendingFlash(browserKey{groupID, q.userID}, flashValues)
			connSt.carried = flashValues
		}
		clearFlashCookie(w) // Clear cookie immediately (one-time read)
	}

	if isNewSession || !isAssetRequest {
		q.end = lifecycleCtx.shared.canEnd(h, connSt.mountEnds())
		newState, err := connSt.reads.mount(h, typedState, lifecycleCtx, false)
		if err == nil && len(lifecycleCtx.pendingAsync) > 0 && lifecycleCtx.shared.to == nil {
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

		if q.answerRedirect(lifecycleCtx, nil) {
			return false
		}
	}
	return true
}

func (q *pageRequest) mountContext(connSt *connState, kind ConnectKind) *Context {
	ctx := NewContext(q.r.Context(), "", q.query).withConnectRequest(q.connectReq)
	ctx.shared.inRequest, ctx.shared.hasHandler, ctx.shared.beforeAction = true, true, q.r.Method == http.MethodPost
	ctx.userID, ctx.groupID, ctx.connectKind = q.userID, q.groupID, kind
	ctx.topicSub, ctx.flashSetter = q.h.topicSubscriberFor(nil, q.r, false), connSt
	ctx.session = newLocalSession(q.h, q.groupID).of(connSt)
	return ctx
}

// mountRefuses asks Mount if this person still has the right to the page, before a file arrives
// or before an action runs on the page of a WebSocket, whose data are there already. An app can
// check the right only in Mount. This Mount has a state of its own that starts from the stored
// fields. Only its error counts: this state and all that Mount asked for go away, and EndSession
// does nothing. It returns true if it wrote the answer.
func (q *pageRequest) mountRefuses(hasSocket bool) bool {
	h, ctx := q.h, q.r.Context()
	pageName, from, reader := q.fields(false)
	state, known, ok, err := h.loadPage(ctx, q.groupID, pageName, from, reader)
	if err == nil && !ok {
		state, err = h.cloneStateTyped()
	}
	if err != nil {
		http.Error(q.w, err.Error(), http.StatusInternalServerError)
		return true
	}
	connSt := &connState{messages: map[string]string{}, groupID: q.groupID, known: known, token: q.token}
	if !hasSocket && q.token.name != "" && !connSt.isProven(h) { // else core closed the WebSocket
		if isOld, _ := h.isOld(ctx, q.token.began); isOld {
			refuseOld(q.w)
			return true
		}
	}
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
	if ctx.shared.beforeAction && q.answerRedirect(ctx, err) {
		return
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
	case q.answerRedirect(ctx, err):
	case notFound:
		h.notFound(q.w, q.r)
	case isRefused:
		http.Error(q.w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	default:
		http.Error(q.w, "Failed to initialize application state", http.StatusInternalServerError)
	}
}

func (h *liveHandler) handleHTTP(w http.ResponseWriter, r *http.Request, token pageToken, sent sentNumbers) {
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

	q := &pageRequest{
		h: h, w: w, r: r, token: token, userID: userID, groupID: groupID,
		connectReq: &openRequest{copy: withoutBody(r)}, query: send.QueryParamsToData(r),
	}
	number := sent.action
	if token.id == "" || !wantsJSON(r) || sent.hasShows {
		number = 0 // no answer can go over a WebSocket
	}
	defer h.closeTabs(&q.end, groupID, nil)
	asked := r.Context() // it ends when the browser does not wait any more
	var kept *keptAnswer
	if sent.action != 0 && token.id != "" && r.Method == http.MethodPost {
		first := h.firstRequest(w, r, h.tabOf(token, groupID, userID), sent.action)
		if first == nil {
			return
		}
		defer first.end()
		w, q.w, kept = first, first, first.kept
	}
	// The action runs on the page with the WebSocket, so this request only asks for the right.
	var own *session.Connection
	if number != 0 {
		if own = h.connectionOf(token, userID, groupID); own != nil && !isSameLogin(own, r) {
			own = nil
		}
	}
	ct := r.Header.Get("Content-Type")
	isUpload := strings.HasPrefix(ct, "multipart/form-data") || r.Header.Get(uploadPhaseHeader) == "start"
	switch {
	case r.Method == http.MethodGet:
		if !q.open() {
			return
		}
	case r.Method != http.MethodPost:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	case own != nil || isUpload: // else Mount runs after the body, which is short
		if q.mountRefuses(own != nil) {
			return
		}
	}
	queryData, connectReq := q.query, q.connectReq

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

	readBefore := r.MultipartForm != nil // by middleware

	// Initialize upload registry for HTTP requests
	uploadRegistry := h.newUploadRegistry()

	// Upload handshake over HTTP (WS-disabled fallback): the client posts the
	// upload_start JSON with the X-Lvt-Upload: start header when the socket isn't
	// open. Answer with the same UploadStartResponse the WS path produces so mode
	// dispatch + Direct presign work without a WebSocket. Gated on the header so
	// normal JSON action POSTs never pay a body read; the read is bounded since a
	// handshake is only small file-metadata.
	if r.Header.Get(uploadPhaseHeader) == "start" && strings.HasPrefix(ct, "application/json") {
		q.startUpload(uploadRegistry)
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
		var ok bool
		if body, httpUploadCompleteAction, httpUploadCompleteErrs, ok = q.endUpload(uploadRegistry); !ok {
			return
		}
	}

	// A multipart POST stages or streams its file parts before the action
	// runs, so an upload passes the action guard before any part is read.
	// The action's name is in a part, so the guard sees "upload" here. The
	// action itself passes the guard again, by its own name, before it runs.
	folder := &uploadFolder{files: h.tempFileManager} // for the files of this request, if UploadConfig.Dir is empty
	if strings.HasPrefix(ct, "multipart/form-data") && len(h.config.UploadConfigs) > 0 {
		if err, answered := h.guardUpload(w, r, connectReq, userID, groupID, "upload", nil); answered {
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
	var fileCtx *contextShared
	if streamingRequest {
		defer folder.endOfRequest()
		streamCtx := NewContext(r.Context(), "", nil).withConnectRequest(connectReq)
		streamCtx.shared.canEnd(h, endsNowhere)
		streamCtx = streamCtx.WithUserID(userID)
		streamCtx = streamCtx.WithGroupID(groupID)
		streamCtx = streamCtx.WithTopicSubscriber(h.topicSubscriberFor(nil, r, false))
		streamCtx, fileCtx = h.withHTTP(streamCtx, w, r), streamCtx.shared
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
		t.msg.N, t.ofFile = n, fileCtx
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
	if !readBefore && (kept != nil || counted != nil && r.Context().Err() != nil) {
		_, err := io.CopyN(io.Discard, r.Body, 64<<10)
		if err == io.EOF || kept == nil {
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
				kept.final = true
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
			beside = conn
			break
		}
		// The app closed the page, for example because the user signed out in the meantime.
		// Then the action must not run.
		if own != nil && own.ClosedByApp.Load() {
			kept.final = true
			removeKeptUploads(uploadRegistry, false)
			http.Error(w, "The page is closed", http.StatusServiceUnavailable)
			return
		}
	}
	if kept != nil {
		// The browser can be gone, or send the request again, but the body is complete. So the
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
	limitTime(w, r, false) // until the answer, see answerAction
	// Only now, because other actions can run while the body arrives.
	if !q.open() {
		limitTime(w, r, true)
		removeKeptUploads(uploadRegistry, false)
		return
	}

	if kept != nil {
		kept.final = true
	}
	p := livePage{
		connState: q.connSt, h: h, kept: kept, uploads: uploadRegistry,
		userID: userID, path: r.URL.Path, opened: connectReq, request: r, browser: asked, w: w, waited: waited, beside: beside,
		shows: sent.shows, since: q.since,
	}
	if sent.hasShows && token.id != "" {
		p.tab = h.tabOf(token, groupID, userID)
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
	if err := ctx.called("WithActionGuard", func() error { return h.actionGuard(ctx) }); err != nil {
		return &actionRefusedError{err: err}
	}
	return nil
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
