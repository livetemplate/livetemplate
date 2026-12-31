package livetemplate

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"
)

// Authenticator identifies users and maps them to session groups.
//
// Session groups are the fundamental concept for state sharing: all connections
// with the same groupID share the same Stores instance. Different groupIDs have
// completely isolated state.
//
// The Authenticator is called for both HTTP and WebSocket requests to determine:
// 1. Who is the user? (userID) - can be "" for anonymous
// 2. Which session group should they join? (groupID)
//
// For most applications, groupID = userID (simple 1:1 mapping), but advanced
// scenarios can implement custom mappings (e.g., collaborative workspaces where
// multiple users share one groupID).
type Authenticator interface {
	// Identify returns the user ID from the request.
	// Returns "" for anonymous users.
	// Returns error if authentication fails (e.g., invalid credentials).
	Identify(r *http.Request) (userID string, err error)

	// GetSessionGroup returns the session group ID for this user.
	// Multiple requests with the same groupID share state.
	//
	// For anonymous users: typically returns a browser-based identifier.
	// For authenticated users: typically returns userID.
	//
	// The groupID determines which Stores instance is used from SessionStore.
	GetSessionGroup(r *http.Request, userID string) (groupID string, err error)
}

// ChallengeAuthenticator is an optional interface for authenticators that require
// the browser to prompt for credentials (e.g., HTTP Basic Auth). When Identify
// returns an error, the handler checks if the authenticator implements this
// interface and sets the WWW-Authenticate header per RFC 7235.
type ChallengeAuthenticator interface {
	// WWWAuthenticate returns the value for the WWW-Authenticate response header.
	// Example: `Basic realm="LiveTemplate"`
	WWWAuthenticate() string
}

// AnonymousAuthenticator provides browser-based session grouping for anonymous users.
//
// This is the default authenticator and implements the most common use case:
// - All tabs in the same browser share data (same groupID)
// - Different browsers have independent data (different groupID)
// - No user authentication required (userID is always "")
//
// The groupID is stored in a persistent cookie ("livetemplate-id") that survives
// browser restarts and lasts for 1 year. This provides seamless multi-tab
// experience without requiring user login.
//
// Group IDs it mints start with "anon-", and it ignores a cookie value without
// that prefix. So a custom Authenticator that uses the user ID as the group for
// signed-in users and falls back to AnonymousAuthenticator otherwise can't be
// joined by an anonymous request that sets the cookie to someone's user ID.
//
// Example behavior:
//   - User opens Tab 1 in Chrome → groupID = "anon-abc123"
//   - User opens Tab 2 in Chrome → groupID = "anon-abc123" (same cookie, shares state)
//   - User opens Tab 3 in Firefox → groupID = "anon-xyz789" (different browser, independent state)
type AnonymousAuthenticator struct{}

// Identify always returns empty string for anonymous users.
func (a *AnonymousAuthenticator) Identify(r *http.Request) (string, error) {
	return "", nil
}

// GetSessionGroup returns a browser-based session group ID.
//
// If the "livetemplate-id" cookie holds an anonymous group ID, returns it
// (persistent groupID). Otherwise generates a new random "anon-" groupID.
//
// The cookie is set by the handler when a new groupID is generated, ensuring
// it persists across requests and browser restarts.
func (a *AnonymousAuthenticator) GetSessionGroup(r *http.Request, userID string) (string, error) {
	// Check for existing session ID cookie
	cookie, err := r.Cookie(sessionCookieName)
	if err == nil && strings.HasPrefix(cookie.Value, anonGroupPrefix) && len(cookie.Value) > len(anonGroupPrefix) {
		return cookie.Value, nil
	}

	sessionID, err := generateSessionID()
	if err != nil {
		return "", fmt.Errorf("failed to generate session ID: %w", err)
	}
	return anonGroupPrefix + sessionID, nil
}

const (
	sessionCookieName = "livetemplate-id"
	anonGroupPrefix   = "anon-"
	userGroupPrefix   = "user:"
)

// CookieAuthenticator identifies users by a token cookie. Lookup maps the
// token to a user ID. A signed-in user's session group is "user:" plus their
// user ID, so all their tabs and devices share state; a signed-out request gets the
// AnonymousAuthenticator group.
//
//	auth := livetemplate.NewCookieAuthenticator("pb_auth",
//	    func(ctx context.Context, token string) (string, error) {
//	        rec, err := app.FindAuthRecordByToken(token, core.TokenTypeAuth)
//	        if err != nil {
//	            return "", err
//	        }
//	        return rec.Id, nil
//	    })
//	tmpl := livetemplate.Must(livetemplate.New("app", livetemplate.WithAuthenticator(auth)))
//
// SignIn and SignOut write and remove the same cookie from an action, so the
// cookie name is written once. An app whose sign-in sets the cookie elsewhere,
// or needs other cookie attributes, can still set it itself.
type CookieAuthenticator struct {
	cookieName string
	lookup     func(ctx context.Context, token string) (userID string, err error)
	maxAge     time.Duration
	anon       AnonymousAuthenticator
}

// CookieAuthOption configures a CookieAuthenticator.
type CookieAuthOption func(*CookieAuthenticator)

// WithAuthCookieMaxAge sets how long the cookie that SignIn writes lasts. With
// no option, or a duration of zero or less, SignIn writes a session cookie,
// which the browser drops when it closes. A part of a second counts as a whole one.
func WithAuthCookieMaxAge(d time.Duration) CookieAuthOption {
	return func(a *CookieAuthenticator) {
		a.maxAge = d
	}
}

// NewCookieAuthenticator returns a CookieAuthenticator that reads cookieName
// and resolves its value with lookup. It panics if lookup is nil.
func NewCookieAuthenticator(cookieName string, lookup func(ctx context.Context, token string) (string, error), opts ...CookieAuthOption) *CookieAuthenticator {
	if lookup == nil {
		panic("livetemplate: NewCookieAuthenticator needs a lookup func")
	}
	a := &CookieAuthenticator{cookieName: cookieName, lookup: lookup}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// SignIn signs the user in by setting the token cookie that Identify reads.
// The cookie is always HttpOnly, SameSite=Lax and on Path "/", and no option
// changes those three. It is Secure when the request arrived over TLS, or
// when the template trusts forwarded headers (see [WithTrustForwardedHeaders])
// and they say https.
//
// SignIn returns ErrNoHTTPContext on a WebSocket action, which has no HTTP
// response to carry a cookie, and ErrEmptyAuthToken for an empty token. It
// checks the token first, so an empty token on a WebSocket action returns
// ErrEmptyAuthToken.
//
// It ends the session of a guest or of a different user, as SignOut does, so their open tabs load
// again. An open tab of the same user keeps its page and the typed text, also if his login ran out.
//
// SignIn also returns an error when the cookie name, or a byte in the token,
// is not valid in a cookie.
//
// SignIn returns no error when it leaves Secure off. A browser rejects a
// cookie whose name starts with "__Host-" or "__Secure-" unless it is Secure,
// so with such a name the sign-in fails in the browser when the app runs
// behind a TLS-terminating proxy with WithTrustForwardedHeaders(false).
// SignIn and SignOut log a warning in that case. Set the cookie with
// ctx.SetCookie in that setup.
func (a *CookieAuthenticator) SignIn(ctx *Context, token string) error {
	if token == "" {
		return ErrEmptyAuthToken
	}
	cookie := a.cookie(ctx, token)
	if a.maxAge > 0 {
		// The clamp keeps the int conversion in range where int is 32 bits.
		cookie.MaxAge = int(math.Min(math.Ceil(a.maxAge.Seconds()), math.MaxInt32))
	}
	if err := a.setCookie(ctx, cookie); err != nil {
		return err
	}
	if before := ctx.UserID(); before != "" {
		if now, err := a.lookup(ctx, token); err == nil && now == before {
			return nil
		}
	}
	ctx.userChanged()
	return nil
}

// SignOut signs the user out by expiring the token cookie with the attributes
// that SignIn sets, which a "__Host-" or "__Secure-" cookie name requires. It
// returns ErrNoHTTPContext on a WebSocket action, and an error when the
// cookie name is not valid in a cookie.
//
// It ends the session of this browser, so its open tabs load again. The stored fields of the user stay.
// The page of a sign-out can call it in Mount. While this page is open, a later Mount signs nobody out.
func (a *CookieAuthenticator) SignOut(ctx *Context) error {
	if ctx.shared != nil && ctx.shared.end.where == endsNothing {
		return nil
	}
	cookie := a.cookie(ctx, "")
	// net/http writes a negative MaxAge as "Max-Age=0", which expires the cookie now.
	cookie.MaxAge = -1
	if err := a.setCookie(ctx, cookie); err != nil {
		return err
	}
	ctx.userChanged()
	return nil
}

// setCookie returns an error for a cookie that net/http cannot write as
// given. http.SetCookie writes no header for an invalid name and drops
// invalid bytes from a value, both with no message.
// It logs a warning for a cookie that the browser will reject because its
// name prefix needs Secure.
func (a *CookieAuthenticator) setCookie(ctx *Context, cookie *http.Cookie) error {
	// Checked first, so that a WebSocket action gets ErrNoHTTPContext and
	// not the cookie error below.
	if !ctx.IsHTTP() {
		return ErrNoHTTPContext
	}
	if err := cookie.Valid(); err != nil {
		return fmt.Errorf("livetemplate: auth cookie %q: %w", a.cookieName, err)
	}
	if !cookie.Secure && needsSecure(cookie.Name) {
		slog.Warn("auth cookie is not Secure, so the browser will reject it; its name prefix needs HTTPS",
			slog.String("cookie", cookie.Name))
	}
	return ctx.SetCookie(cookie)
}

// needsSecure reports whether a browser accepts a cookie of this name only
// with the Secure attribute. Browsers match the two prefixes in any case.
func needsSecure(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "__host-") || strings.HasPrefix(lower, "__secure-")
}

// cookie sets no Domain and keeps Path "/", because a browser rejects a
// "__Host-" cookie that has a Domain or another Path.
func (a *CookieAuthenticator) cookie(ctx *Context, value string) *http.Cookie {
	return &http.Cookie{
		Name:     a.cookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   ctx.isHTTPS(),
		SameSite: http.SameSiteLaxMode,
	}
}

// ErrAuthUnavailable is what a CookieAuthenticator lookup returns, wrapped or
// not, when it cannot check the token at all, for example because the auth
// store is down. The request then fails with 503 and an error log, instead of
// being served as signed out. Identify of an own Authenticator can return it too.
var ErrAuthUnavailable = errors.New("livetemplate: auth lookup unavailable")

// ErrEmptyAuthToken is returned by SignIn for an empty token. Identify reads
// an empty cookie as signed out, so setting one would fail with no message.
var ErrEmptyAuthToken = errors.New("livetemplate: SignIn needs a non-empty token")

// Identify returns the user ID for the request's token cookie. A request with
// no cookie, or a token that lookup rejects, is signed out: Identify returns
// "", so a stale cookie never locks a user out of the sign-in page. A lookup
// error that wraps ErrAuthUnavailable is returned instead.
func (a *CookieAuthenticator) Identify(r *http.Request) (string, error) {
	c, err := r.Cookie(a.cookieName)
	if err != nil || c.Value == "" {
		return "", nil
	}
	userID, err := a.lookup(r.Context(), c.Value)
	if errors.Is(err, ErrAuthUnavailable) {
		return "", fmt.Errorf("cookie %q: %w", a.cookieName, err)
	}
	if err != nil {
		slog.Debug("auth cookie rejected; treating request as signed out",
			slog.String("cookie", a.cookieName), slog.Any("error", err))
		return "", nil
	}
	return userID, nil
}

// GetSessionGroup returns "user:"+userID for a signed-in user, and the
// AnonymousAuthenticator group otherwise. The prefix keeps the two apart: a
// user ID that happens to start with "anon-" can't be joined by a signed-out
// browser whose livetemplate-id cookie holds the same string.
func (a *CookieAuthenticator) GetSessionGroup(r *http.Request, userID string) (string, error) {
	if userID != "" {
		return userGroupPrefix + userID, nil
	}
	return a.anon.GetSessionGroup(r, userID)
}

// BasicAuthenticator provides username/password authentication.
//
// This is a helper for integrating with existing authentication systems.
// It calls a user-provided validation function and maps authenticated users
// to session groups using a simple 1:1 mapping (groupID = userID).
//
// # Security Warnings
//
// HTTPS REQUIRED: BasicAuthenticator uses HTTP Basic Authentication, which sends
// credentials as base64-encoded strings. This is NOT encrypted and MUST only be
// used over HTTPS connections. Using HTTP Basic Auth over plain HTTP exposes
// credentials to network eavesdropping.
//
// BRUTE FORCE PROTECTION: This implementation has no built-in rate limiting or
// account lockout. For production use, you MUST implement protection against
// brute force attacks through one or more of:
//   - Rate limiting middleware (e.g., golang.org/x/time/rate)
//   - Account lockout after N failed attempts
//   - External protection (e.g., fail2ban, CloudFlare)
//   - Web Application Firewall (WAF) rules
//
// Example usage:
//
//	auth := livetemplate.NewBasicAuthenticator(func(username, password string) (bool, error) {
//	    // Integrate with your authentication system
//	    return db.ValidateUser(username, password)
//	})
//
//	tmpl := livetemplate.New("app", livetemplate.WithAuthenticator(auth))
//
// For production use, consider implementing a custom Authenticator with:
// - JWT tokens
// - OAuth
// - Session cookies from existing auth middleware
// - Custom session group mapping logic
// - Built-in rate limiting and brute force protection
type BasicAuthenticator struct {
	// ValidateFunc is called to verify username/password credentials.
	// Returns true if credentials are valid, false otherwise.
	// Returns error for system failures (e.g., database connection error).
	ValidateFunc func(username, password string) (bool, error)

	// Realm is the protection space identifier in WWW-Authenticate headers.
	// Default: "LiveTemplate"
	Realm string
}

// NewBasicAuthenticator creates a BasicAuthenticator with the given validation function.
func NewBasicAuthenticator(validateFunc func(username, password string) (bool, error)) *BasicAuthenticator {
	return &BasicAuthenticator{
		ValidateFunc: validateFunc,
		Realm:        "LiveTemplate",
	}
}

// WWWAuthenticate returns the WWW-Authenticate header value for HTTP Basic Auth.
func (a *BasicAuthenticator) WWWAuthenticate() string {
	realm := a.Realm
	if realm == "" {
		realm = "LiveTemplate"
	}
	return fmt.Sprintf(`Basic realm="%s"`, realm)
}

// Identify extracts and validates HTTP Basic Auth credentials.
//
// Returns the username if credentials are valid.
// Returns error if:
// - No Authorization header present
// - Invalid Basic Auth format
// - Credentials validation fails
// - System error during validation
func (a *BasicAuthenticator) Identify(r *http.Request) (string, error) {
	username, password, ok := r.BasicAuth()
	if !ok {
		return "", fmt.Errorf("no basic auth credentials provided")
	}

	valid, err := a.ValidateFunc(username, password)
	if err != nil {
		return "", fmt.Errorf("authentication error: %w", err)
	}

	if !valid {
		return "", fmt.Errorf("invalid credentials")
	}

	return username, nil
}

// GetSessionGroup returns userID as the session group ID (1:1 mapping).
//
// Each authenticated user gets their own isolated session group.
// Multiple tabs for the same user share state.
// Different users have completely isolated state.
//
// Example:
//   - User "alice" in Tab 1 → groupID = "alice"
//   - User "alice" in Tab 2 → groupID = "alice" (shares state with Tab 1)
//   - User "bob" in Tab 1 → groupID = "bob" (isolated from alice)
func (a *BasicAuthenticator) GetSessionGroup(r *http.Request, userID string) (string, error) {
	if userID == "" {
		return "", fmt.Errorf("cannot get session group for empty userID")
	}
	return userID, nil
}

// generateSessionID creates a cryptographically secure random identifier for session groups.
//
// Uses crypto/rand (not math/rand) to generate 32 bytes (256 bits) of entropy,
// which is then base64-encoded to produce a ~43 character string.
//
// This provides sufficient entropy to prevent:
// - Collision probability: negligible (2^256 possible values)
// - Brute force attacks: computationally infeasible
// - Prediction attacks: cryptographically secure random source
//
// The generated ID is suitable for:
// - Session group IDs (anonymous users)
// - Session cookies
// - Any security-sensitive identifier
func generateSessionID() (string, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	if err != nil {
		// crypto/rand.Read only fails on systems without entropy source
		// Return error gracefully instead of panicking
		return "", fmt.Errorf("crypto/rand.Read failed: %w", err)
	}
	return base64.URLEncoding.EncodeToString(b), nil
}
