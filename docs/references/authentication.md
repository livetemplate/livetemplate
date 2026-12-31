# Authentication Reference

Authentication in LiveTemplate handles two key responsibilities: **user identification** and **session grouping**. Below: the Authenticator interface, the built-in implementations, the HTTP methods for auth flows, and how to write your own.

## Overview

LiveTemplate's authentication system determines:
1. **Who is the user?** (`userID`) - Can be empty for anonymous users
2. **Which session group should they join?** (`groupID`) - Determines state sharing

Session groups are the fundamental isolation boundary: all connections with the same `groupID` share the same state instance. Different groupIDs have completely isolated state.

```
Browser Tab 1 ──┐
                ├── groupID: "alice" ──► Shared state instance
Browser Tab 2 ──┘

Browser Tab 3 ──── groupID: "bob" ────► Different state instance (isolated)
```

## Authenticator Interface

```go
type Authenticator interface {
    // Identify returns the user ID from the request.
    // Returns "" for anonymous users.
    // Returns error if authentication fails (e.g., invalid credentials).
    Identify(r *http.Request) (userID string, err error)

    // GetSessionGroup returns the session group ID for this user.
    // Multiple requests with the same groupID share state.
    GetSessionGroup(r *http.Request, userID string) (groupID string, err error)
}
```

### Method Details

**Identify(r *http.Request) (userID, error)**
- Called for every HTTP and WebSocket request
- Returns the user's identity (username, user ID, email, etc.)
- Returns `""` for anonymous/unauthenticated users
- Returns an error to reject the request (e.g., invalid credentials)

**GetSessionGroup(r *http.Request, userID string) (groupID, error)**
- Called after `Identify()` to determine session grouping
- For most applications: `groupID = userID` (simple 1:1 mapping)
- Advanced scenarios can implement custom mappings (e.g., collaborative workspaces)
- The `groupID` determines which state instance is retrieved from the session store

## Built-in Authenticators

### AnonymousAuthenticator (Default)

Browser-based session grouping for anonymous users. This is the default when no authenticator is configured.

**How it works:**
- All tabs in the same browser share state (same cookie, same `groupID`)
- Different browsers have independent state (different cookies, different `groupID`)
- No user authentication required (`userID` is always `""`)

**Cookie details:**
- Name: `livetemplate-id`
- Duration: 1 year (persistent)
- Security: HttpOnly, SameSite=Lax
- Written only for anonymous requests, or when the group is an anonymous
  (`anon-`) one. A signed-in request whose group comes from the identity, such
  as the user ID, never reaches this cookie, so it can't outlive sign-out.

**Session ID generation:**
- Uses `crypto/rand` (not `math/rand`) for cryptographic security
- 32 bytes (256 bits) of entropy
- Base64-encoded and prefixed with `anon-` (~49 characters)
- A cookie value without the `anon-` prefix is ignored and replaced, so an
  anonymous request can't claim a group that a custom authenticator keyed on a
  user ID
- Collision probability: negligible (2^256 possible values)

**Example behavior:**
```
User opens Tab 1 in Chrome → groupID = "anon-K7xR9mN2pQ8wL4vB..." (truncated)
User opens Tab 2 in Chrome → groupID = "anon-K7xR9mN2pQ8wL4vB..." (same cookie, shares state)
User opens Tab 3 in Firefox → groupID = "anon-Yt3hF6jM1nS5xC8d..." (different browser, isolated)
```

**When to use:**
- Applications that don't require user accounts
- Guest/anonymous functionality
- Quick prototypes and demos

### BasicAuthenticator

HTTP Basic Authentication wrapper for username/password authentication.

```go
auth := livetemplate.NewBasicAuthenticator(func(username, password string) (bool, error) {
    // Integrate with your authentication system
    return db.ValidateUser(username, password)
})

tmpl := livetemplate.New("app", livetemplate.WithAuthenticator(auth))
```

**How it works:**
- Extracts credentials from `Authorization: Basic ...` header
- Calls your validation function to verify credentials
- Maps to session groups via simple 1:1 mapping (`groupID = userID`)

**Example behavior:**
```
User "alice" in Tab 1 → groupID = "alice"
User "alice" in Tab 2 → groupID = "alice" (shares state with Tab 1)
User "bob" in Tab 1   → groupID = "bob" (isolated from alice)
```

**Security Warnings:**

> **HTTPS REQUIRED**: BasicAuthenticator uses HTTP Basic Authentication, which sends credentials as base64-encoded strings. This is NOT encrypted and MUST only be used over HTTPS connections.

> **NO BUILT-IN RATE LIMITING**: This implementation has no protection against brute force attacks. For production use, implement:
> - Rate limiting middleware (e.g., `golang.org/x/time/rate`)
> - Account lockout after N failed attempts
> - External protection (fail2ban, CloudFlare, WAF)

**Production recommendation:** Consider implementing a custom `Authenticator` with JWT tokens, OAuth, or session cookies from existing auth middleware.

### CookieAuthenticator

For apps whose own sign-in sets a token cookie, such as a PocketBase auth token or a session-store ID. You give it the cookie name and a function that maps the token to a user ID:

```go
auth := livetemplate.NewCookieAuthenticator("pb_auth",
    func(ctx context.Context, token string) (string, error) {
        rec, err := app.FindAuthRecordByToken(token, core.TokenTypeAuth)
        if err != nil {
            return "", err
        }
        return rec.Id, nil
    })

tmpl, err := livetemplate.New("app", livetemplate.WithAuthenticator(auth))
```

How it works:
- A signed-in user's session group is `user:` plus their user ID, so all their tabs and devices share state. The prefix keeps signed-in groups apart from anonymous `anon-` groups.
- `lookup` runs on every HTTP request and WebSocket connect. If it queries a database, cache the result for a short time.
- A request with no cookie, or a token that `lookup` rejects, is signed out and gets the `AnonymousAuthenticator` group. A stale cookie never locks anyone out of the sign-in page.
- A `lookup` error that wraps `livetemplate.ErrAuthUnavailable` fails the request with 503 and an error log. Return it when the auth store itself is down, so an outage doesn't show signed-in users the signed-out page. Any other error signs the request out, so wrap transient database errors: `return "", fmt.Errorf("%w: %v", livetemplate.ErrAuthUnavailable, err)`.
- A user ID returned together with an error is never trusted.

#### Sign in and sign out

`SignIn` sets the cookie that the authenticator reads, and `SignOut` removes it. The cookie name is written once, in the constructor.

```go
auth := livetemplate.NewCookieAuthenticator("session_token", tokens.lookup,
    livetemplate.WithAuthCookieMaxAge(time.Hour)) // optional

func (c *AuthController) Login(state AuthState, ctx *livetemplate.Context) (AuthState, error) {
    // Check the credentials and create a token first.
    if err := c.auth.SignIn(ctx, token); err != nil {
        return state, err
    }
    return state, ctx.Redirect("/", http.StatusSeeOther)
}

func (c *AuthController) Logout(state AuthState, ctx *livetemplate.Context) (AuthState, error) {
    if err := c.auth.SignOut(ctx); err != nil { // first, so that the cookie goes in each case
        return state, err
    }
    if err := ctx.EndSession(); err != nil { // removes the stored fields too
        return state, err
    }
    return AuthState{}, ctx.Redirect("/", http.StatusSeeOther)
}
```

If the `SessionStore` does not answer, `EndSession` returns an error and the page shows it. The user is signed out all the same, because `SignOut` came first.

Both methods also start a new session for this browser, so an open tab of a guest or of a different user loads again. A tab of the user who signs in keeps its page and the typed text, also if his login ran out before. The stored fields of the user stay for the next sign-in.

`ctx.EndSession()` also removes the `lvt:"persist"` fields of all paths, on all devices of the user. If you want to keep them, leave this call out. A different device stays signed in in both cases, because it has its own cookie. See [The end of a session](session.md#the-end-of-a-session).

A WebSocket message has no HTTP response to carry a cookie, so the forms for these actions post over HTTP. `lvt-form:no-intercept` makes a form do that:

```html
<form method="POST" lvt-form:no-intercept>
    <input type="text" name="username" required>
    <input type="password" name="password" required>
    <button type="submit" name="login">Sign in</button>
</form>

<form method="POST" lvt-form:no-intercept>
    <button type="submit" name="logout">Sign out</button>
</form>
```

The cookie that `SignIn` writes:

| Attribute | Value |
|---|---|
| `Name` | The authenticator's cookie name |
| `Path` | `/` |
| `HttpOnly` | Always, so page scripts cannot read the token |
| `SameSite` | Always `Lax`. No option changes it |
| `Secure` | Set when the request arrived over HTTPS. The notes below the table cover a proxy that ends TLS |
| `Max-Age` | Absent, or the seconds of `WithAuthCookieMaxAge` |

- With no `WithAuthCookieMaxAge` option, the cookie is a session cookie, which the browser drops when it closes.
- `SignIn` treats a request as HTTPS when it arrived over TLS. Behind a proxy that ends TLS, it reads the `X-Forwarded-Proto` and `Forwarded` headers, which the template trusts by default. A forged header cannot remove `Secure` from a TLS request.
- If the app runs behind such a proxy with `WithTrustForwardedHeaders(false)`, `SignIn` and `SignOut` omit `Secure`. Set and remove the cookie with `ctx.SetCookie` in that case. A browser rejects a cookie without `Secure` when its name starts with `__Host-` or `__Secure-`, so both methods log a warning for such a name.
- `SignOut` expires the cookie with the same `Path`, `HttpOnly`, `SameSite` and `Secure` values. A browser removes a cookie whose name starts with `__Host-` or `__Secure-` only when the expired cookie has `Secure`.
- Both methods return `ErrNoHTTPContext` on a WebSocket action, which is what a form without `lvt-form:no-intercept` sends once the page is connected.
- `SignIn` returns `ErrEmptyAuthToken` for an empty token. It checks the token first, so an empty token on a WebSocket action returns `ErrEmptyAuthToken`, not `ErrNoHTTPContext`.
- Both methods return an error when the cookie name is empty or not valid. `SignIn` also returns one when the token has a byte that a cookie cannot hold, such as `;`.
- An app that needs other attributes still sets the cookie with `ctx.SetCookie`. Examples are a lifetime chosen per sign-in, and `SameSite=None` for a sign-in that another site starts.

### An own login handler

If a handler of your own signs users in or out, call `livetemplate.EndSession(w, r)` there. LiveTemplate cannot see your login, so without this call the open tabs keep the page of the last user. In a sign-in handler, call it also for a user who signs in again. His open tabs keep their text, because the library asks your `Authenticator` who he is.

```go
func login(w http.ResponseWriter, r *http.Request) {
	// Check the password and create a token first.
	http.SetCookie(w, &http.Cookie{Name: "login", Value: token, Path: "/", HttpOnly: true})
	livetemplate.EndSession(w, r)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "login", Path: "/", MaxAge: -1})
	livetemplate.EndSession(w, r)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
```

- First change the login, also in your database, and then call `EndSession`. The answer must lead to a page with the LiveTemplate client.
- The request must come from the browser of the user, on the host of your pages. If a different site sends a POST to your callback, the browser sends no cookie of the library. Redirect to an address of your own first, and call `EndSession` there.
- Give each handler behind the login an `Authenticator`. Without one, each visitor is a guest for LiveTemplate, and a guest loses the text in his open tabs at each sign-in.
- A user must keep one user ID. If `Identify` gives a new one for each request, the page loads again, and its clicks without a WebSocket do not work.
- If the database for your logins does not answer, return an error that wraps `livetemplate.ErrAuthUnavailable` from `Identify`. The browser then gets the status 503. All other errors give 401.

### WithAuthenticator

Set a custom authenticator for user identification and session grouping:

```go
tmpl := livetemplate.New("app", livetemplate.WithAuthenticator(myAuth))
```

### WithCookieMaxAge

Set the maximum age for session cookies (used by `AnonymousAuthenticator`):

```go
// 30-day sessions instead of default 1 year
tmpl := livetemplate.New("app", livetemplate.WithCookieMaxAge(30*24*time.Hour))
```

Default: 365 days (1 year)

## Context HTTP Methods

The `*livetemplate.Context` provides HTTP-aware methods for authentication flows that need to set cookies or redirect users. These methods are available for HTTP POST actions but return `ErrNoHTTPContext` for WebSocket actions.

### Context Checking

```go
func (c *AuthController) Login(state AuthState, ctx *livetemplate.Context) (AuthState, error) {
    if ctx.IsHTTP() {
        // Can use SetCookie, Redirect, etc.
    } else {
        // WebSocket action - HTTP methods not available
    }
    return state, nil
}
```

### Cookie Operations

**SetCookie** - Add a Set-Cookie header to the response:

```go
ctx.SetCookie(&http.Cookie{
    Name:     "session_token",
    Value:    token,
    Path:     "/",
    HttpOnly: true,                    // Prevent XSS access
    Secure:   true,                    // HTTPS only
    SameSite: http.SameSiteStrictMode, // CSRF protection
    MaxAge:   86400 * 30,              // 30 days
})
```

**GetCookie** - Read a cookie from the request:

```go
cookie, err := ctx.GetCookie("session_token")
if err == http.ErrNoCookie {
    // Cookie doesn't exist
}
```

**DeleteCookie** - Remove a cookie:

```go
ctx.DeleteCookie("session_token") // Sets MaxAge = -1
```

### Redirect Operations

```go
// Redirect to dashboard after login
ctx.Redirect("/dashboard", http.StatusSeeOther) // 303
```

The target may be an **absolute-path reference** (`/dashboard`) or a **relative
reference** (`""`, `.`, `./settings`, `../list`). Relative references are
emitted as-is in the `Location` header, so the browser resolves them against
its own request URL.

**Redirecting to your own mount (recipes behind `http.StripPrefix`):** When a
handler is mounted at a subpath via `http.StripPrefix("/apps/login/", handler)`,
`r.URL.Path` is stripped before the handler sees it, so the handler can't
reconstruct its own mount. Use the empty string — "reload self" — and let the
browser resolve it against the full URL:

```go
// POST-Redirect-GET back to the recipe's own mount, wherever it's mounted.
return state, ctx.Redirect("", http.StatusSeeOther)
```

This lands back at `/apps/login/` in production and at `/` under a root-mounted
test server — no `mountPath` argument needs threading through the handler.

> **Mount with a trailing slash.** The empty-string "reload self" form resolves
> to `./` (the current directory), so it relies on the canonical trailing-slash
> mount `http.StripPrefix("/apps/login/", …)`. An exact-match mount *without* a
> trailing slash (`http.StripPrefix("/apps/login", …)` serving `/apps/login`)
> would resolve `./` to the parent path.

**Security:** Relative references are origin-confined (RFC 3986 resolution
keeps the current scheme+host), so they can't be open-redirect vectors. The
guard rejects anything that could escape the current origin:

```go
// Valid redirects
ctx.Redirect("/dashboard", http.StatusSeeOther)     // OK (absolute path)
ctx.Redirect("", http.StatusSeeOther)               // OK (reload self)
ctx.Redirect("./settings", http.StatusSeeOther)     // OK (relative)

// Invalid redirects (rejected with ErrInvalidRedirectURL)
ctx.Redirect("https://evil.com", http.StatusFound)  // Rejected (has scheme/host)
ctx.Redirect("//evil.com", http.StatusFound)        // Rejected (protocol-relative)
ctx.Redirect("/\\evil.com", http.StatusFound)       // Rejected (backslash bypass)
```

### Error Types

```go
var (
    // Returned when HTTP methods are called from WebSocket actions
    ErrNoHTTPContext = errors.New("HTTP methods require HTTP context")

    // Returned when Redirect is called with non-3xx status
    ErrInvalidRedirectCode = errors.New("invalid redirect status code (must be 3xx)")

    // Returned when Redirect URL could cause open redirect vulnerability
    ErrInvalidRedirectURL = errors.New("invalid redirect URL (must be a path or relative reference with no scheme or host)")
)
```

## Custom Authenticator Patterns

### JWT Token Authenticator

```go
type JWTAuthenticator struct {
    SecretKey []byte
}

func (a *JWTAuthenticator) Identify(r *http.Request) (string, error) {
    // Extract token from Authorization header
    authHeader := r.Header.Get("Authorization")
    if authHeader == "" {
        return "", nil // Anonymous user
    }

    // Parse "Bearer <token>"
    parts := strings.SplitN(authHeader, " ", 2)
    if len(parts) != 2 || parts[0] != "Bearer" {
        return "", fmt.Errorf("invalid authorization header format")
    }

    // Validate and parse JWT
    token, err := jwt.Parse(parts[1], func(t *jwt.Token) (interface{}, error) {
        return a.SecretKey, nil
    })
    if err != nil {
        return "", fmt.Errorf("invalid token: %w", err)
    }

    claims := token.Claims.(jwt.MapClaims)
    return claims["sub"].(string), nil
}

func (a *JWTAuthenticator) GetSessionGroup(r *http.Request, userID string) (string, error) {
    if userID == "" {
        // Anonymous users get browser-based grouping
        return generateBrowserSessionID(r)
    }
    return userID, nil // 1:1 mapping for authenticated users
}
```

### Multi-Tenant Authenticator

For applications where multiple users share state (e.g., collaborative workspaces):

```go
type TenantAuthenticator struct {
    SessionStore sessions.Store // Your session middleware
}

func (a *TenantAuthenticator) Identify(r *http.Request) (string, error) {
    // Extract user from session cookie (adapt to your auth system)
    session, err := a.SessionStore.Get(r, "session-name")
    if err != nil {
        return "", nil // Anonymous
    }
    userID, _ := session.Values["user_id"].(string)
    return userID, nil
}

func (a *TenantAuthenticator) GetSessionGroup(r *http.Request, userID string) (string, error) {
    // Extract tenant from subdomain: "acme.example.com" → "acme"
    host := r.Host
    if idx := strings.Index(host, "."); idx > 0 {
        return host[:idx], nil
    }
    // Or from header: X-Tenant-ID
    if tenantID := r.Header.Get("X-Tenant-ID"); tenantID != "" {
        return tenantID, nil
    }
    // Fallback to user-based grouping
    return userID, nil
}
```

**Example behavior:**
```
User "alice" in workspace "acme" → groupID = "acme"
User "bob" in workspace "acme"   → groupID = "acme" (shares state with alice!)
User "carol" in workspace "beta" → groupID = "beta" (isolated from acme)
```

### Session Cookie Authenticator

Integrate with existing session middleware:

```go
type SessionAuthenticator struct {
    SessionStore sessions.Store
}

func (a *SessionAuthenticator) Identify(r *http.Request) (string, error) {
    session, err := a.SessionStore.Get(r, "session-name")
    if err != nil {
        return "", nil // Anonymous
    }

    userID, ok := session.Values["user_id"].(string)
    if !ok {
        return "", nil // Anonymous
    }

    return userID, nil
}

func (a *SessionAuthenticator) GetSessionGroup(r *http.Request, userID string) (string, error) {
    if userID == "" {
        return generateBrowserSessionID(r)
    }
    return userID, nil
}
```

## Authentication Flow

### HTTP Request Flow

```
1. HTTP Request arrives
2. Authenticator.Identify(r) → userID (or "" for anonymous)
3. Authenticator.GetSessionGroup(r, userID) → groupID
4. Session store retrieves state (or creates new via Mount())
5. Handler processes request with session state
6. Response sent (with cookies if set)
```

### WebSocket Upgrade Flow

```
1. WebSocket upgrade request arrives
2. Authenticator.Identify(r) → userID
3. Authenticator.GetSessionGroup(r, userID) → groupID
4. Check connection limits
5. Set session cookie if new groupID
6. Upgrade to WebSocket
7. Get/create state for groupID (Mount() called for new sessions)
8. Register connection
9. Call OnConnect() on controller
10. Send initial template tree
11. Enter message loop
```

## Security Best Practices

### Secure Cookie Settings

`CookieAuthenticator.SignIn` picks these settings for you (see [CookieAuthenticator](#cookieauthenticator)). If you set an authentication cookie yourself, always use secure settings:

```go
ctx.SetCookie(&http.Cookie{
    Name:     "session_token",
    Value:    token,
    Path:     "/",
    HttpOnly: true,                    // Prevents JavaScript access (XSS protection)
    Secure:   true,                    // HTTPS only (prevents sniffing)
    SameSite: http.SameSiteStrictMode, // CSRF protection
    MaxAge:   86400 * 30,              // Explicit expiration
})
```

### HTTPS Requirement

All authentication mechanisms should use HTTPS in production:
- Basic Auth credentials are base64-encoded (not encrypted)
- Session cookies can be stolen over plain HTTP
- JWT tokens are visible in plain text

### Rate Limiting

Implement rate limiting for login endpoints:

```go
import "golang.org/x/time/rate"

var loginLimiter = rate.NewLimiter(rate.Every(time.Second), 5) // 5 requests/second

func (c *AuthController) Login(state AuthState, ctx *livetemplate.Context) (AuthState, error) {
    if !loginLimiter.Allow() {
        return state, errors.New("too many login attempts, please try again later")
    }

    // ... validate credentials and set cookie
    return state, nil
}
```

### Open Redirect Prevention

LiveTemplate's `Redirect()` method automatically prevents open redirects by:
- Only allowing relative paths starting with `/`
- Rejecting protocol-relative URLs (`//evil.com`)
- Rejecting absolute URLs (`https://evil.com`)

## See Also

- [Server Actions Reference](server-actions.md) - Push updates from server-side code
- [Session Reference](session.md) - Session stores and connection management
- [Error Handling](error-handling.md) - Validation and error display
- [Scaling Guide](../guides/SCALING.md) - Redis-backed session stores for distributed deployments
