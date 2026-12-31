package livetemplate

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	neturl "net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

// UploadAccessor provides access to upload entries during action handling.
type UploadAccessor interface {
	HasUploads(name string) bool
	GetCompletedUploads(name string) []*uploadtypes.UploadEntry
}

// FlashSetter allows setting flash messages from action handlers.
// Flash messages are page-level notifications (success, info, warning, error)
// that don't affect ResponseMetadata.Success (unlike field validation errors).
//
// FlashSetter is the interface implemented by connState for flash message
// operations. The methods are intentionally unexported to ensure flash
// messages are only managed through the Context.SetFlash() / ClearFlash()
// public API, maintaining consistent behavior and preventing direct message
// map manipulation.
type FlashSetter interface {
	setFlash(key, message string, expiry time.Duration)
	clearFlashKey(key string)
	clearAllFlash()
	getFlashValues() neturl.Values
}

// ConnectKind classifies the lifecycle path that produced this Context.
// Use Context.IsInitialMount(), Context.IsNewConnect(), and
// Context.IsReconnect() instead of inspecting this value directly — those
// helpers encode the intended guard patterns.
type ConnectKind int

const (
	// ConnectKindAction is the default — a user-triggered action
	// (form submit, button click, peer-fan-out via ctx.Publish).
	ConnectKindAction ConnectKind = iota

	// ConnectKindInitialMount indicates Mount was invoked on an HTTP GET
	// request (initial page load or page refresh, not an action POST).
	ConnectKindInitialMount

	// ConnectKindNewConnect indicates Mount/OnConnect was invoked on the
	// first WebSocket connection for this path in this session group (no
	// prior persisted state was restored).
	ConnectKindNewConnect

	// ConnectKindReconnect indicates Mount/OnConnect was invoked on a
	// WebSocket connect where persisted state was restored from
	// SessionStore (true reconnect, or a returning user with a surviving
	// session).
	ConnectKindReconnect
)

// String returns a stable human-readable name for the ConnectKind, suitable
// for log lines and slog attributes. Unknown values fall back to
// "ConnectKind(<int>)" rather than panicking so future variants don't break
// existing log scrapers.
func (k ConnectKind) String() string {
	switch k {
	case ConnectKindAction:
		return "action"
	case ConnectKindInitialMount:
		return "initial_mount"
	case ConnectKindNewConnect:
		return "new_connect"
	case ConnectKindReconnect:
		return "reconnect"
	default:
		return fmt.Sprintf("ConnectKind(%d)", int(k))
	}
}

// Context provides unified context for all controller lifecycle methods.
// It embeds context.Context for cancellation, timeout, and request-scoped values.
//
// Context replaces ActionContext with a single type used across:
// - Mount(state, ctx) - session initialization
// - OnConnect(state, ctx) - WebSocket connect
// - Action methods(state, ctx) - user interactions
type Context struct {
	context.Context
	action         string
	submitter      string // SubmitEvent.submitter.name; distinct from action under lvt-on:submit routing
	data           *ActionData
	userID         string
	groupID        string
	session        Session
	uploads        UploadAccessor
	flashSetter    FlashSetter
	formSchema     *FormSchema
	topicSub       topicSubscriber
	topicPubs      []topicPublish
	pendingAsync   []asyncContinuation
	pendingStreams []streamStart
	connectKind    ConnectKind

	// HTTP context (nil for WebSocket actions)
	w          http.ResponseWriter
	r          *http.Request
	connectReq *openRequest // the request that opened the page or connection
	shared     *contextShared

	// trustForwardedHeaders is the template's TrustForwardedHeaders, which
	// isHTTPS reads. The handler sets it with withTrustForwardedHeaders after
	// WithHTTP. The zero value is false but the template default is true, so
	// a new code path that calls WithHTTP must set it too. Without it, SignIn
	// behind a TLS-terminating proxy writes a cookie that is not Secure.
	trustForwardedHeaders bool
}

// contextShared has what an action leaves for mount.go. All With*() copies of a
// Context share it. It has one pointer in Context for all its fields, because a
// larger Context makes each copy larger, and each action makes about nine copies.
type contextShared struct {
	inGuard      bool    // WithActionGuard runs, or Mount refused the action
	inRequest    bool    // of HTTP, see calledInRequest
	beforeAction bool    // Mount runs for an action over HTTP
	sendsTo      *string // that Mount called Redirect with this address
	redirected   uint16  // the status that Redirect wrote, or 0
	canRenew     bool    // the WebSocket of the page can show a redirect to its own path
	renew        *renewal
	resets       fieldResets

	// ended says that the method returned and core took its work. What a result of Async
	// or Stream then asks for with this Context gets no answer, so core only counts it.
	ended atomic.Bool
	late  [len(lateCalls)]atomic.Int32

	// applies says that the result of an Async comes while the request still waits.
	applies atomic.Bool

	end sessionEnd // see EndSession

	page reader // see Reads and Changed
}

// lateCall is a call that core ignores after the method returned.
type lateCall uint8

const (
	latePublish lateCall = iota
	lateAsync
	lateStream
)

var lateCalls = [...]string{latePublish: "Publish", lateAsync: "Async()", lateStream: "Stream()"}

// isLate reports whether the method returned, and then counts the call.
func (s *contextShared) isLate(call lateCall) bool {
	if s == nil || !s.ended.Load() {
		return false
	}
	s.late[call].Add(1)
	return true
}

// takeLate takes what the result of an Async or a Stream asked for with the Context of the
// method. Core does only ResetField. The log has the other calls if the result worked: after
// an error, nothing that it asked for happens.
func (s *contextShared) takeLate(worked bool) (resets []string) {
	if s == nil {
		return nil
	}
	for call, name := range lateCalls {
		if n := s.late[call].Swap(0); n > 0 && worked {
			slog.Warn(name+" calls inside the result of an Async or a Stream are ignored",
				slog.String("component", "live_handler"),
				slog.Int("dropped", int(n)))
		}
	}
	return s.resets.take()
}

// Value gives Reads and Changed the page of the method. For each other key, it is the Value
// of the embedded context.
func (c *Context) Value(key any) any {
	if key == (readerKey{}) && c.shared != nil && c.shared.page.of != nil {
		return &c.shared.page
	}
	return c.Context.Value(key)
}

// NewContext creates a new Context for action handling.
func NewContext(ctx context.Context, action string, data map[string]interface{}) *Context {
	return &Context{
		Context: ctx,
		action:  action,
		data:    newActionData(data),
		shared:  new(contextShared),
	}
}

// Action returns the action name that triggered this context.
func (c *Context) Action() string {
	return c.action
}

// withSubmitter returns a copy with the submitter set (unexported; apps read via Submitter()).
func (c *Context) withSubmitter(name string) *Context {
	newCtx := *c
	newCtx.submitter = name
	return &newCtx
}

// Submitter returns the name of the control that submitted the form — the
// clicked submit button — across all tiers: the client sends it explicitly on
// the WebSocket and HTTP-fetch paths, and the no-JS path resolves it from the
// submit button's form field. It is "" when no form submitter applies (e.g. a
// non-form action, or a no-JS submit button that carried a value). Under
// lvt-on:submit routing Action is the handler while Submitter is the button. Use
// it to branch custom validation in BindAndValidate flows, mirroring how
// ValidateForm honors formnovalidate.
func (c *Context) Submitter() string {
	return c.submitter
}

// UserID returns the authenticated user's ID.
func (c *Context) UserID() string {
	return c.userID
}

// WithUserID returns a new Context with the given user ID.
func (c *Context) WithUserID(userID string) *Context {
	newCtx := *c
	newCtx.userID = userID
	return &newCtx
}

// GroupID returns the session-group key for this connection's identity. The
// Authenticator (GetSessionGroup) always sets it for a real connection; it is
// "" only for genuinely empty identity (a misimplemented custom Authenticator).
func (c *Context) GroupID() string {
	return c.groupID
}

// WithGroupID returns a new Context with the given session-group ID. It is a
// framework-internal wiring point (injected at every WithUserID site, and by
// custom-Authenticator extensions) — controller code should not call it; it
// reads identity via ctx.GroupID() / ctx.SelfTopic(). A wrong groupID here
// yields a subtly wrong SelfTopic().
func (c *Context) WithGroupID(groupID string) *Context {
	newCtx := *c
	newCtx.groupID = groupID
	return &newCtx
}

// SelfTopic returns this connection's identity-derived reserved topic, picking
// the most-specific available identity scope (proposal §1):
//
//   - Authenticated (UserID != "") → lvt:user:<UserID>. Spans every device and
//     tab of that user regardless of the Authenticator's groupID strategy —
//     this is what makes phone→desktop self-sync work across devices, not just
//     same-session tabs.
//   - Anonymous (UserID == "", GroupID != "") → lvt:session:<GroupID>. Spans
//     the tabs of that one browser session. A custom Authenticator that
//     authenticates a session but leaves UserID empty silently degrades
//     multi-device to multi-tab; that is a valid anonymous-shaped topic, not an
//     error, so it is slog.Debug (not Warn) — legitimate for anonymous traffic.
//
// Invariant: both identity fields empty is a programmer error (a misimplemented
// custom Authenticator). It is fail-closed + loud — slog.Error and return ""
// (Subscribe("")/Publish("") are then rejected) — but logged, never a panic
// (a bad Authenticator must not crash the server). BasicAuthenticator /
// AnonymousAuthenticator never hit this.
//
// SelfTopic() is ACL-exempt and reserved-namespace; the canonical idiom is
// `_ = ctx.Subscribe(ctx.SelfTopic())` so the empty-identity case MUST be loud
// here, independent of whether the caller inspects the returned error.
func (c *Context) SelfTopic() string {
	if c.userID != "" {
		return UserTopic(c.userID)
	}
	if c.groupID != "" {
		slog.Debug("SelfTopic resolved to session scope; UserID empty", slog.String("groupID", c.groupID))
		return sessionTopic(c.groupID)
	}
	slog.Error("SelfTopic called with empty UserID and GroupID")
	return ""
}

// Session returns the Session for server-initiated actions.
func (c *Context) Session() Session {
	return c.session
}

// WithSession returns a new Context with the given session.
func (c *Context) WithSession(session Session) *Context {
	newCtx := *c
	newCtx.session = session
	return &newCtx
}

// Data extraction methods (delegate to ActionData)

func (c *Context) GetString(key string) string {
	if c.data == nil {
		return ""
	}
	return c.data.GetString(key)
}

func (c *Context) GetInt(key string) int {
	if c.data == nil {
		return 0
	}
	return c.data.GetInt(key)
}

func (c *Context) GetFloat(key string) float64 {
	if c.data == nil {
		return 0
	}
	return c.data.GetFloat(key)
}

func (c *Context) GetBool(key string) bool {
	if c.data == nil {
		return false
	}
	return c.data.GetBool(key)
}

func (c *Context) Has(key string) bool {
	if c.data == nil {
		return false
	}
	return c.data.Has(key)
}

func (c *Context) Get(key string) interface{} {
	if c.data == nil {
		return nil
	}
	return c.data.Get(key)
}

// Bind unmarshals the action data into a struct.
func (c *Context) Bind(v interface{}) error {
	if c.data == nil {
		return nil
	}
	return c.data.Bind(v)
}

// BindAndValidate binds data to struct and validates it in one step.
// Uses the provided go-playground/validator instance for validation.
func (c *Context) BindAndValidate(v interface{}, validate *validator.Validate) error {
	if c.data == nil {
		return nil
	}
	return c.data.BindAndValidate(v, validate)
}

// HTTP Methods

// ConnectRequest returns the request that opened this page: the GET of a
// page load, the POST of an HTTP action, or, for everything that runs on a
// WebSocket connection (Mount on connect, actions, remounts, server and
// peer actions), that connection's upgrade request. It is for what only
// the request knows, such as the client's address, its headers and its
// cookies. Treat it as read-only: all actions of an HTTP request share one
// copy. Its body and its form are empty, and on a WebSocket
// its cookies are as they were when the connection opened. A peer action
// sees the request of the connection it runs on, not the sender's. Over
// the WebSocket its Context() is not the request's: use the action's ctx.
// It is nil for a Context made outside a request, as in a test.
func (c *Context) ConnectRequest() *http.Request {
	return c.connectReq.get()
}

// withConnectRequest returns a copy of c whose ConnectRequest is the one of o.
func (c *Context) withConnectRequest(o *openRequest) *Context {
	newCtx := *c
	newCtx.connectReq = o
	return &newCtx
}

// withContext is for a request over HTTP, whose ConnectRequest ends with the action.
func (o *openRequest) withContext(ctx context.Context) *openRequest {
	return &openRequest{copy: o.get().WithContext(ctx)}
}

// openRequest is the request that opened a page, for ConnectRequest. For a WebSocket, core
// makes the copy at the first call, because most apps never call it, and each open page
// would keep one.
type openRequest struct {
	r    *http.Request // of a WebSocket
	once sync.Once
	copy *http.Request
}

// get returns the copy for the app, which shares nothing with r. The first call must come
// before the handler returns, so socket.close makes one too.
func (o *openRequest) get() *http.Request {
	if o == nil {
		return nil
	}
	o.once.Do(func() {
		if o.copy == nil {
			o.copy = o.r.Clone(context.Background())
			o.copy.Body = http.NoBody
		}
	})
	return o.copy
}

// withoutBody is a copy of r with an empty body, for ConnectRequest:
// reading the body there would take a form post from the action, and a
// change to its headers must not reach the request the server still reads.
func withoutBody(r *http.Request) *http.Request {
	c := r.Clone(r.Context())
	c.Body = http.NoBody
	return c
}

// didRedirect reports whether Redirect wrote the response.
func (c *Context) didRedirect() bool {
	return c.shared != nil && c.shared.redirected != 0
}

// IsHTTP reports whether ctx can write the HTTP response: in an action that
// arrived as an HTTP POST, and in Mount on a page load (IsInitialMount). If the
// page has no WebSocket, also in the result of an Async of this action. Then
// SetCookie, DeleteCookie, GetCookie and Redirect work; elsewhere they return
// ErrNoHTTPContext.
func (c *Context) IsHTTP() bool {
	return c.canWrite() && c.r != nil
}

// canWrite reports whether the HTTP response is still open. The result of an Async or a Stream
// can use the Context of its action. There, it is open only if workInRequest runs.
func (c *Context) canWrite() bool {
	return c.w != nil && (c.shared == nil || !c.shared.ended.Load() || c.shared.applies.Load())
}

// Request returns the HTTP request of an action that arrived as an HTTP POST,
// or of a page load in Mount, for what only the request knows, such as the
// client's address and headers. An action's body is already consumed. It
// returns nil on a WebSocket action and in any other Mount; see IsHTTP and
// ConnectRequest.
func (c *Context) Request() *http.Request {
	return c.r
}

// SetCookie sets an HTTP cookie on the response.
// Returns ErrNoHTTPContext where IsHTTP is false, as on the WebSocket.
func (c *Context) SetCookie(cookie *http.Cookie) error {
	if !c.canWrite() {
		return ErrNoHTTPContext
	}
	http.SetCookie(c.w, cookie)
	return nil
}

// DeleteCookie removes an HTTP cookie by setting MaxAge to -1.
// Returns ErrNoHTTPContext where IsHTTP is false, as on the WebSocket.
func (c *Context) DeleteCookie(name string) error {
	if !c.canWrite() {
		return ErrNoHTTPContext
	}
	http.SetCookie(c.w, &http.Cookie{
		Name:   name,
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	})
	return nil
}

// GetCookie retrieves an HTTP cookie from the request.
// Returns ErrNoHTTPContext where IsHTTP is false, as on the WebSocket.
func (c *Context) GetCookie(name string) (*http.Cookie, error) {
	if c.r == nil {
		return nil, ErrNoHTTPContext
	}
	return c.r.Cookie(name)
}

// Redirect sends an HTTP redirect response.
//
// The target may be an absolute-path reference ("/dashboard") or a relative
// reference — including a bare segment ("dashboard"), dot forms (".", "./settings",
// "../list"), and the empty string. Relative references are emitted
// as-is in the Location header so the browser resolves them against its own
// (un-stripped) request URL — this lets a recipe mounted behind
// http.StripPrefix redirect back to its own mount without knowing the prefix.
// The empty string means "reload self": Redirect("", http.StatusSeeOther) is
// the canonical POST-Redirect-GET target for a recipe's own mount. This assumes
// a trailing-slash mount — the canonical http.StripPrefix("/apps/login/", …)
// pattern — because "" resolves to "./", the current directory. An exact-match
// mount without a trailing slash (http.StripPrefix("/apps/login", …) serving
// /apps/login) would resolve "./" to the parent path; mount with a trailing
// slash to use the reload-self form.
//
// A flash set before the call shows on the page the redirect lands on.
//
// Returns ErrNoHTTPContext where IsHTTP is false, as on the WebSocket. In the Mount before an
// action over HTTP, return this error too: core then refuses the action, and the browser loads url.
// Returns ErrInvalidRedirectCode if code is not 3xx.
// Returns ErrInvalidRedirectURL if the target carries a scheme or host, or is a
// protocol-relative URL (open-redirect guards — see isValidRedirectURL).
func (c *Context) Redirect(url string, code int) error {
	if !c.IsHTTP() {
		if c.shared != nil && c.shared.beforeAction {
			to := url
			c.shared.sendsTo = &to
		}
		return ErrNoHTTPContext
	}
	if code < 300 || code >= 400 {
		return ErrInvalidRedirectCode
	}
	if !isValidRedirectURL(url) {
		return ErrInvalidRedirectURL
	}

	if c.shared != nil {
		c.shared.redirected = uint16(code)
		if done := c.redirectClient(url, code); done {
			return nil
		}
	}
	c.writeRedirect(url, code)
	return nil
}

// renewal is a redirect of a page with a WebSocket to its own path. The event loop shows the
// page as after a new load, in the order of all other updates. If it cannot, write gives the
// browser the redirect.
type renewal struct {
	to    *neturl.URL
	write func()
}

// redirectClient does a redirect for the client in a way that keeps the flash and what the
// user typed. A fetch follows a redirect with status 303 by itself, and so uses up the flash
// before the browser shows the new page. The statuses 307 and 308 say that the browser sends
// the form again, so they stay a real redirect.
func (c *Context) redirectClient(url string, code int) bool {
	if code < http.StatusMovedPermanently || code > http.StatusSeeOther || !isOfClient(c.r) {
		return false
	}
	if url == "" {
		url = relativeSelfReference(c.r)
	}
	at := addressOf(c.r)
	to, err := at.Parse(url)
	switch {
	case err != nil:
		return false
	case to.Path != at.Path || c.w.Header().Get(endedHeader) != "": // in the second case, the page is of a person who left
		c.setFlashCookie()
		c.writeLocation(hexEscapeNonASCII(url))
	case c.shared.canRenew:
		c.shared.renew = &renewal{to: to, write: func() { c.writeRedirect(url, code) }}
	default:
		return false // the answer is the page that the user has, so the text in other forms stays
	}
	return true
}

// writeLocation tells the client which page to load. The body has it too, because a proxy can
// remove a header that it does not know.
func (c *Context) writeLocation(to string) {
	c.shared.redirected = http.StatusOK
	sendAddress(c.w, to, !c.shared.inGuard)
}

func sendAddress(w http.ResponseWriter, to string, worked bool) {
	w.Header().Set(locationHeader, to)
	if worked {
		w.Header().Set(doneHeader, "1")
	}
	startJSON(w)
	body, _ := jsonutil.API.Marshal(redirectBody{to, worked})
	if _, err := w.Write(body); err != nil {
		slog.Warn("Failed to write redirect body", slog.String("component", "context"), slog.Any("error", err))
	}
}

type redirectBody struct {
	Location string `json:"location"` // the client looks for it at the start
	Done     bool   `json:"done"`
}

func (c *Context) setFlashCookie() {
	if c.flashSetter != nil {
		setFlashCookie(c.w, c.flashSetter.getFlashValues())
	}
}

func (c *Context) writeRedirect(url string, code int) {
	c.setFlashCookie() // first, because the redirect writes the header
	if strings.HasPrefix(url, "/") {
		// Absolute-path target: unchanged behaviour. http.Redirect does not
		// resolve absolute paths, so the stripped request path is irrelevant.
		http.Redirect(c.w, c.r, url, code)
	} else {
		// Relative target: emit the reference RAW so the client resolves it
		// against its effective (un-stripped) request URI. http.Redirect would
		// resolve it server-side against the http.StripPrefix-stripped path —
		// the bug we're avoiding. "" means "reload self": translate to
		// "./<last-segment>" so the Location is non-empty (an empty Location
		// breaks clients) and resolves back to the current URL.
		target := url
		if target == "" {
			target = relativeSelfReference(c.r)
		}
		writeRelativeRedirect(c.w, c.r, target, code)
	}
}

// relativeSelfReference returns "./<last-segment>", a relative reference a
// browser resolves back to the request's own URL under a trailing-slash mount —
// the StripPrefix-safe "reload self" target for a handler that cannot see the
// prefix http.StripPrefix removed from r.URL.Path. Under an exact-match mount
// without a trailing slash a browser resolves "./" to the parent path; see
// Context.Redirect's doc for that caveat.
func relativeSelfReference(r *http.Request) string {
	_, last := path.Split(r.URL.EscapedPath())
	return "./" + last
}

// writeRelativeRedirect emits target RAW in the Location header so the client
// resolves it against its effective (un-stripped) request URI — http.Redirect
// would instead resolve it server-side against the http.StripPrefix-stripped
// path, the bug this avoids. It mirrors http.Redirect's method-aware tail.
func writeRelativeRedirect(w http.ResponseWriter, r *http.Request, target string, code int) {
	h := w.Header()
	_, hadCT := h["Content-Type"]
	h.Set("Location", hexEscapeNonASCII(target))
	if !hadCT && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		h.Set("Content-Type", "text/html; charset=utf-8")
	}
	w.WriteHeader(code)
	if !hadCT && r.Method == http.MethodGet {
		if _, err := fmt.Fprintf(w, "<a href=\"%s\">%s</a>.\n", html.EscapeString(target), http.StatusText(code)); err != nil {
			slog.Warn("Failed to write redirect body",
				slog.String("component", "context"),
				slog.Any("error", err))
		}
	}
}

// hexEscapeNonASCII percent-encodes bytes >= 0x80 so a relative Location value
// stays within HTTP's ASCII header constraint. It mirrors the unexported
// net/http helper http.Redirect applies to the absolute-path branch, and only
// touches non-ASCII bytes — ASCII path delimiters ("/", ".", "?") are preserved,
// unlike url.PathEscape which would mangle them.
func hexEscapeNonASCII(s string) string {
	const upperhex = "0123456789ABCDEF"
	hasNonASCII := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			hasNonASCII = true
			break
		}
	}
	if !hasNonASCII {
		return s
	}
	var b []byte
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 0x80 {
			b = append(b, '%', upperhex[c>>4], upperhex[c&0x0f])
		} else {
			b = append(b, c)
		}
	}
	return string(b)
}

// WithHTTP returns a new Context with HTTP request/response.
func (c *Context) WithHTTP(w http.ResponseWriter, r *http.Request) *Context {
	newCtx := *c
	newCtx.w = w
	newCtx.r = r
	return &newCtx
}

// withTrustForwardedHeaders returns a copy that carries the template's
// TrustForwardedHeaders setting, which isHTTPS reads.
func (c *Context) withTrustForwardedHeaders(trust bool) *Context {
	newCtx := *c
	newCtx.trustForwardedHeaders = trust
	return &newCtx
}

// isHTTPS reports whether the action's request reached the client over HTTPS.
// A TLS request always counts, so a forged forwarded header cannot say
// otherwise. A forwarded header counts only when the template trusts them.
func (c *Context) isHTTPS() bool {
	if c.r == nil {
		return false
	}
	if c.r.TLS != nil {
		return true
	}
	return c.trustForwardedHeaders && forwardedScheme(c.r) == "https"
}

// WithAction returns a new Context with the given action name.
func (c *Context) WithAction(action string) *Context {
	newCtx := *c
	newCtx.action = action
	return &newCtx
}

// WithConnectKind returns a new Context with the given connect classification.
// The framework sets this at lifecycle-Context construction time; production
// controllers typically read the classification via IsInitialMount,
// IsNewConnect, and IsReconnect rather than calling this builder directly.
// Tests that need to construct a Context with a specific kind may use it.
func (c *Context) WithConnectKind(kind ConnectKind) *Context {
	newCtx := *c
	newCtx.connectKind = kind
	return &newCtx
}

// IsInitialMount reports whether this Mount call is from an initial HTTP GET
// (page load or refresh). Returns false for HTTP POST actions, WebSocket
// new-connects, and WebSocket reconnects. Use this to guard one-time setup
// that should only run on a page load — for example, spawning a background
// goroutine, kicking off lazy data fetches, or recording analytics:
//
//	func (c *MyController) Mount(state State, ctx *livetemplate.Context) (State, error) {
//	    if ctx.IsInitialMount() {
//	        state.Loading = true
//	        state.Data = ""
//	    }
//	    return state, nil
//	}
//
// This replaces the older `ctx.Action() == ""` idiom, which also returned
// true for WebSocket connects/reconnects and internal POST navigations.
func (c *Context) IsInitialMount() bool {
	return c.connectKind == ConnectKindInitialMount
}

// IsReconnect reports whether previously persisted state was restored from
// SessionStore for this Mount/OnConnect call — that is, "state was restored",
// not "a prior WebSocket connection existed." Use this when a pattern needs
// to recover background-pushed state across network blips, for example
// re-announcing presence or skipping a re-fetch the previous connection
// already completed:
//
//	func (c *ChatController) OnConnect(state State, ctx *livetemplate.Context) (State, error) {
//	    if ctx.IsReconnect() {
//	        state.SystemMessages = append(state.SystemMessages, "[reconnected]")
//	    }
//	    return state, nil
//	}
//
// Semantics — IsReconnect is true whenever the framework's SessionStore
// returned previously persisted state for this path in this group, which includes:
//
//   - A true WebSocket reconnect after a network blip.
//   - A returning user with a surviving SessionStore entry (e.g. opened a
//     bookmark after the prior tab was closed).
//   - The very first WebSocket connect that follows an HTTP GET in the same
//     session: the HTTP-path Mount persists state, then the WS connect
//     restores it. This is detectable in user controllers and may be
//     unexpected; pair this helper with [IsNewConnect] when you need to
//     distinguish a brand-new WS session from one that has any persisted
//     history.
//
// IsReconnect does NOT track whether a prior WebSocket connection actually
// existed — distinguishing that would require additional bookkeeping in
// SessionStore.
//
// During a __navigate__ re-mount, this value reflects the underlying WS
// connect-kind, not the navigate event — see docs/references/navigate.md
// for the full preservation rules.
func (c *Context) IsReconnect() bool {
	return c.connectKind == ConnectKindReconnect
}

// IsNewConnect reports whether this Mount/OnConnect call is the first
// WebSocket connection for this path in this session group, with no prior persisted
// state. In an app without lvt:"persist" fields, each connection has IsNewConnect.
// Mutually exclusive with IsReconnect (which fires when state was restored)
// and IsInitialMount (which fires on the HTTP-path Mount).
//
// Use this to gate one-time-per-WebSocket-session setup that must NOT run
// again on a reconnect:
//
//	func (c *ChatController) OnConnect(state State, ctx *livetemplate.Context) (State, error) {
//	    if ctx.IsNewConnect() {
//	        c.metrics.NewSessions.Inc()
//	    }
//	    return state, nil
//	}
//
// During a __navigate__ re-mount, this value reflects the underlying WS
// connect-kind, not the navigate event — see docs/references/navigate.md
// for the full preservation rules.
func (c *Context) IsNewConnect() bool {
	return c.connectKind == ConnectKindNewConnect
}

// WithData returns a new Context with the given data.
func (c *Context) WithData(data map[string]interface{}) *Context {
	newCtx := *c
	newCtx.data = newActionData(data)
	return &newCtx
}

// WithUploads returns a new Context with the given upload accessor.
func (c *Context) WithUploads(uploads UploadAccessor) *Context {
	newCtx := *c
	newCtx.uploads = uploads
	return &newCtx
}

// WithFormSchema returns a new Context with the given form validation schema.
func (c *Context) WithFormSchema(schema *FormSchema) *Context {
	newCtx := *c
	newCtx.formSchema = schema
	return &newCtx
}

// ValidateForm validates form data against HTML attributes inferred from the template.
// Uses validation rules extracted from HTML attributes like required, pattern, min, max,
// minlength, maxlength, and input type (email, url, number).
// Returns MultiError with field-level errors, or nil if all fields are valid.
//
// Note: the schema must be set via WithFormSchema(ExtractFormSchema(statics)).
// If no schema is set, returns nil (no validation). For production validation
// with complex rules, use BindAndValidate() with go-playground/validator tags.
//
// Validation is skipped when the form was submitted by a control carrying the
// formnovalidate attribute (e.g. <button name="save-draft" formnovalidate>) —
// matched by the submitter's name. This is a client-controlled convenience for
// draft/save-without-validation flows, NOT a security boundary: enforce
// server-authoritative rules unconditionally where it matters.
//
// Known limitation: ExtractFormSchema merges all forms in a template into one
// schema. If your template has multiple forms, use BindAndValidate() instead.
func (c *Context) ValidateForm() error {
	if c.formSchema == nil {
		return nil
	}
	// Guard direct Context construction; dispatch always produces non-nil data
	// via NewContext → newActionData, so this only fires for zero-value Contexts.
	if c.data == nil {
		return nil
	}
	// Submitter is unified across all tiers upstream (see Submitter godoc).
	if c.formSchema.NoValidateSubmitters[c.submitter] {
		return nil
	}
	return c.formSchema.Validate(c.data.raw) // a check is no use of the value
}

// HasUploads checks if there are any uploads for the given field name.
func (c *Context) HasUploads(name string) bool {
	if c.uploads == nil {
		return false
	}
	return c.uploads.HasUploads(name)
}

// GetCompletedUploads returns all completed upload entries for the given field name.
func (c *Context) GetCompletedUploads(name string) []*uploadtypes.UploadEntry {
	if c.uploads == nil {
		return nil
	}
	return c.uploads.GetCompletedUploads(name)
}

// WithFlashSetter returns a new Context with the given flash setter.
func (c *Context) WithFlashSetter(setter FlashSetter) *Context {
	newCtx := *c
	newCtx.flashSetter = setter
	return &newCtx
}

// FlashOption configures optional behavior for SetFlash.
type FlashOption func(*flashConfig)

type flashConfig struct {
	expiry time.Duration // 0 = no auto-expiry, persist until ClearFlash
}

// FlashExpiry sets an auto-expiry duration for the flash message. After
// the duration elapses, the message is pruned on the next render that walks
// flash state — there is no background timer. The render that the user
// triggers post-expiry is rendered without the expired flash. Use this for
// transient feedback ("Settings saved") that doesn't need explicit
// acknowledgement. Messages without an expiry persist until explicitly
// cleared via ClearFlash.
//
// A duration of 0 or less disables auto-expiry — the message behaves as if
// FlashExpiry were not provided and persists until ClearFlash is called.
//
// Note: FlashExpiry has no observable effect on HTTP connections — HTTP
// flash is inherently one-shot (per-request connSt is GC'd after the
// handler returns) regardless of the expiry duration set here.
//
// Example:
//
//	ctx.SetFlash("success", "Saved!", livetemplate.FlashExpiry(5*time.Second))
func FlashExpiry(d time.Duration) FlashOption {
	return func(c *flashConfig) { c.expiry = d }
}

// SetFlash sets a flash message that will be available in templates via .lvt.Flash(key).
// Flash messages are page-level notifications (success, info, warning, error).
// Unlike field errors, flash messages don't affect ResponseMetadata.Success.
//
// Flash messages persist until explicitly cleared via ClearFlash or until
// their optional expiry duration elapses. This matches the Phoenix LiveView
// model where flash is a separate namespace from assigns — background
// updates (TriggerAction / scan-loop Refresh) that modify state fields
// do not touch flash messages. Use ClearFlash in your action handlers
// when the user has acknowledged the message (e.g., after a navigation
// or a follow-up action).
//
// Migration note (v0.8 → v0.9): In earlier releases, flash was automatically
// cleared after each render (one-shot). Flash now persists on WebSocket
// connections until ClearFlash is explicitly called or FlashExpiry elapses.
// Existing handlers that relied on the auto-clear behavior and do not call
// ClearFlash will accumulate flash across re-renders. To restore one-shot
// behavior, either call ClearFlash in the next handler, or use FlashExpiry:
//
//	// Option A: persist and clear explicitly in the follow-up handler
//	ctx.SetFlash("success", "Saved!") // call ctx.ClearFlash("success") in the next handler
//	// Option B: auto-expire after a fixed duration (e.g., after 5 seconds)
//	ctx.SetFlash("success", "Saved!", livetemplate.FlashExpiry(5*time.Second))
//
// Transport lifetime note: On WebSocket connections the flash store survives
// across renders — messages persist until ClearFlash is called. On HTTP
// connections (form submissions with progressive enhancement) the flash
// store is per-request, so flash is inherently one-shot regardless of
// whether ClearFlash is called.
//
// Redirect note: a flash set before ctx.Redirect() shows on the page the
// redirect lands on. A flash set after it is lost, because the response is
// already written.
//
// Common keys: "success", "error", "info", "warning"
//
// Key conventions:
//   - Use simple, lowercase keys (e.g., "success", "error")
//   - Avoid keys containing colons or special characters
//   - Do not use keys starting with "_flash:" (reserved for internal use)
//
// Example:
//
//	ctx.SetFlash("success", "Changes saved successfully!")
//	ctx.SetFlash("error", "Failed to process your request.")
//	ctx.SetFlash("info", "Uploading...", livetemplate.FlashExpiry(3*time.Second))
func (c *Context) SetFlash(key, message string, opts ...FlashOption) {
	if c.flashSetter == nil {
		return
	}
	var cfg flashConfig
	for _, opt := range opts {
		opt(&cfg)
	}
	c.flashSetter.setFlash(key, message, cfg.expiry)
}

// ClearFlash explicitly removes a flash message by key. Use this when
// the user has acknowledged the message (e.g., after navigating away
// or completing a follow-up action). Flash messages without an expiry
// persist until ClearFlash is called — the framework does not auto-clear
// them after render.
//
// Example:
//
//	func (c *MyController) Acknowledge(state MyState, ctx *livetemplate.Context) (MyState, error) {
//	    ctx.ClearFlash("error")
//	    return state, nil
//	}
func (c *Context) ClearFlash(key string) {
	if c.flashSetter != nil {
		c.flashSetter.clearFlashKey(key)
	}
}

// ClearAllFlash atomically clears every flash message on this connection.
// Use this when navigating to a context where prior flash messages are no
// longer relevant — for example, on logout or before redirecting to a
// section where a stale "Saved!" notification from a different page would
// be confusing.
//
// Mirrors ClearFlash but operates on all keys at once. Field-validation
// errors (set via ctx.SetError) are unaffected.
//
// Example:
//
//	func (c *AuthController) Logout(state AuthState, ctx *livetemplate.Context) (AuthState, error) {
//	    ctx.ClearAllFlash()
//	    state.User = nil
//	    return state, nil
//	}
func (c *Context) ClearAllFlash() {
	if c.flashSetter != nil {
		c.flashSetter.clearAllFlash()
	}
}

// fieldResets has the names that ResetField collects for the next update.
type fieldResets []string

// take returns the names and empties the list, so only one update has them.
func (r *fieldResets) take() []string {
	if r == nil {
		return nil
	}
	names := *r
	*r = nil
	return names
}

// fieldResets returns the list that ResetField fills, or nil for a Context that
// NewContext did not make.
func (c *Context) fieldResets() *fieldResets {
	if c.shared == nil {
		return nil
	}
	return &c.shared.resets
}

// ResetField makes a field in the browser show the value of the server again,
// also if this value did not change. A name is the name of a field or the id of
// an element. For <details>, a dialog or a popover, it sets the open state of
// the template.
//
//	func (c *ChatController) ClearDraft(state ChatState, ctx *livetemplate.Context) (ChatState, error) {
//	    state.Draft = ""
//	    ctx.ResetField("draft") // also if Draft was empty, and the user typed since
//	    return state, nil
//	}
//
// The names go out with the update of the action, also if the action returns an
// error. So call ResetField after the save: a failed save must not remove the text
// of the user. After an error of a stream event there is no update, and the names go
// away. Each tab that runs the action resets its own fields. If more fields have the
// name, all of them reset. For one row of a list, use an id.
//
// Call it in the action, or in the apply function of Async or Stream with the ctx
// of the method that started it. A call in a goroutine is not safe. A call in Mount
// or OnConnect does nothing and writes a warning, because Mount also runs after a
// change in another tab.
func (c *Context) ResetField(names ...string) {
	if resets := c.fieldResets(); resets != nil {
		*resets = append(*resets, names...)
	}
}

// pendingStreamOps returns and clears the streams queued with Stream.
func (c *Context) pendingStreamOps() []streamStart {
	ops := c.pendingStreams
	c.pendingStreams = nil
	return ops
}

// pendingAsyncOps returns and clears pending Async continuations. Drained by
// the event loop after render #1, so the spinner-on frame reaches the client
// before the goroutine starts.
func (c *Context) pendingAsyncOps() []asyncContinuation {
	ops := c.pendingAsync
	c.pendingAsync = nil
	return ops
}
