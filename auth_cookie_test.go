package livetemplate

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCookieAuthenticator(t *testing.T) {
	lookup := func(_ context.Context, token string) (string, error) {
		switch token {
		case "good":
			return "user-1", nil
		case "down":
			return "", fmt.Errorf("db: %w", ErrAuthUnavailable)
		case "partial":
			return "user-1", errors.New("expired") // a buggy lookup: ID plus error
		default:
			return "", errors.New("unknown token")
		}
	}
	auth := NewCookieAuthenticator("app_auth", lookup)

	request := func(cookies ...*http.Cookie) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		return r
	}
	authCookie := func(v string) *http.Cookie { return &http.Cookie{Name: "app_auth", Value: v} }

	t.Run("valid token signs in, group is user: plus the user ID", func(t *testing.T) {
		r := request(authCookie("good"))
		uid, err := auth.Identify(r)
		if err != nil || uid != "user-1" {
			t.Fatalf("Identify = %q, %v; want user-1, nil", uid, err)
		}
		if g, _ := auth.GetSessionGroup(r, uid); g != "user:user-1" {
			t.Errorf("GetSessionGroup = %q, want user:user-1", g)
		}
	})

	for _, tok := range []string{"bad", "partial", ""} {
		t.Run("token "+tok+" is signed out", func(t *testing.T) {
			uid, err := auth.Identify(request(authCookie(tok)))
			if err != nil || uid != "" {
				t.Errorf("Identify = %q, %v; want \"\", nil", uid, err)
			}
		})
	}

	t.Run("no cookie is signed out", func(t *testing.T) {
		if uid, err := auth.Identify(request()); err != nil || uid != "" {
			t.Errorf("Identify = %q, %v; want \"\", nil", uid, err)
		}
	})

	t.Run("an unavailable lookup rejects the request", func(t *testing.T) {
		_, err := auth.Identify(request(authCookie("down")))
		if !errors.Is(err, ErrAuthUnavailable) {
			t.Errorf("Identify error = %v, want ErrAuthUnavailable", err)
		}
	})

	t.Run("a forged livetemplate-id cannot join a user's group", func(t *testing.T) {
		r := request(&http.Cookie{Name: sessionCookieName, Value: "user-1"})
		uid, _ := auth.Identify(r)
		g, err := auth.GetSessionGroup(r, uid)
		if err != nil {
			t.Fatal(err)
		}
		if g == "user-1" || g == "user:user-1" || !strings.HasPrefix(g, anonGroupPrefix) {
			t.Errorf("GetSessionGroup = %q, want a fresh anon- group", g)
		}
	})

	t.Run("a user ID that looks anonymous can't be joined by a cookie", func(t *testing.T) {
		signedIn, _ := auth.GetSessionGroup(request(), "anon-abc")
		signedOut, _ := auth.GetSessionGroup(request(&http.Cookie{Name: sessionCookieName, Value: "anon-abc"}), "")
		if signedIn == signedOut {
			t.Errorf("user anon-abc and a browser with livetemplate-id=anon-abc share group %q", signedIn)
		}
	})

	t.Run("a signed-out browser keeps its anonymous group", func(t *testing.T) {
		r := request(&http.Cookie{Name: sessionCookieName, Value: "anon-abc"})
		if g, _ := auth.GetSessionGroup(r, ""); g != "anon-abc" {
			t.Errorf("GetSessionGroup = %q, want anon-abc", g)
		}
	})
}

func signInLookup(_ context.Context, token string) (string, error) {
	if token == "good" {
		return "user-1", nil
	}
	return "", errors.New("unknown token")
}

func httpContext(rec *httptest.ResponseRecorder, tlsOn bool, forwardedProto string) *Context {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	if tlsOn {
		r.TLS = &tls.ConnectionState{}
	}
	if forwardedProto != "" {
		r.Header.Set("X-Forwarded-Proto", forwardedProto)
	}
	return NewContext(context.Background(), "", nil).WithHTTP(rec, r)
}

func onlyCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1: %v", len(cookies), rec.Header()["Set-Cookie"])
	}
	return cookies[0]
}

func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	var found *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			found = c
		}
	}
	return found
}

func TestCookieAuthenticator_SignIn(t *testing.T) {
	auth := NewCookieAuthenticator("app_auth", signInLookup)

	t.Run("the cookie holds the token and the fixed attributes", func(t *testing.T) {
		rec := httptest.NewRecorder()
		ctx := httpContext(rec, false, "")
		if err := auth.SignIn(ctx, "good"); err != nil {
			t.Fatal(err)
		}
		c := onlyCookie(t, rec)
		if c.Name != "app_auth" || c.Value != "good" || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
			t.Errorf("cookie = %+v", c)
		}
		if c.Secure {
			t.Error("a plain HTTP request got a Secure cookie")
		}
		if c.MaxAge != 0 || !c.Expires.IsZero() {
			t.Errorf("MaxAge = %d, Expires = %v; want a session cookie", c.MaxAge, c.Expires)
		}
	})

	secureCases := []struct {
		name           string
		tls            bool
		forwardedProto string
		trust          bool
		want           bool
	}{
		{"TLS", true, "", false, true},
		{"trusted X-Forwarded-Proto https", false, "https", true, true},
		{"untrusted X-Forwarded-Proto https", false, "https", false, false},
		{"trusted X-Forwarded-Proto http", false, "http", true, false},
		{"TLS with a forged X-Forwarded-Proto http", true, "http", true, true},
	}
	for _, tc := range secureCases {
		t.Run("Secure: "+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			ctx := httpContext(rec, tc.tls, tc.forwardedProto).withTrustForwardedHeaders(tc.trust)
			if err := auth.SignIn(ctx, "good"); err != nil {
				t.Fatal(err)
			}
			if got := onlyCookie(t, rec).Secure; got != tc.want {
				t.Errorf("Secure = %v, want %v", got, tc.want)
			}
		})
	}

	maxAgeCases := []struct {
		d    time.Duration
		want int
	}{
		{time.Hour, 3600},
		{500 * time.Millisecond, 1},
		{0, 0},
		{-time.Hour, 0},
	}
	for _, tc := range maxAgeCases {
		t.Run("WithAuthCookieMaxAge "+tc.d.String(), func(t *testing.T) {
			timed := NewCookieAuthenticator("app_auth", signInLookup, WithAuthCookieMaxAge(tc.d))
			rec := httptest.NewRecorder()
			ctx := httpContext(rec, false, "")
			if err := timed.SignIn(ctx, "good"); err != nil {
				t.Fatal(err)
			}
			if got := onlyCookie(t, rec).MaxAge; got != tc.want {
				t.Errorf("MaxAge = %d, want %d", got, tc.want)
			}
		})
	}

	t.Run("a __Host- cookie on HTTPS meets the prefix rules", func(t *testing.T) {
		host := NewCookieAuthenticator("__Host-app_auth", signInLookup)
		rec := httptest.NewRecorder()
		if err := host.SignIn(httpContext(rec, true, ""), "good"); err != nil {
			t.Fatal(err)
		}
		if c := onlyCookie(t, rec); c.Name != "__Host-app_auth" || !c.Secure || c.Path != "/" || c.Domain != "" {
			t.Errorf("cookie = %+v, want a Secure __Host-app_auth on Path=/ with no Domain", c)
		}
	})

	t.Run("a prefixed cookie without Secure logs a warning", func(t *testing.T) {
		for _, name := range []string{"__Host-app_auth", "__secure-app_auth"} {
			logs := captureSlog(t)
			prefixed := NewCookieAuthenticator(name, signInLookup)
			if err := prefixed.SignIn(httpContext(httptest.NewRecorder(), false, "https"), "good"); err != nil {
				t.Fatal(err)
			}
			if err := prefixed.SignOut(httpContext(httptest.NewRecorder(), false, "https")); err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(logs.String(), "auth cookie is not Secure"); got != 2 {
				t.Errorf("%s: got %d warnings, want one each for SignIn and SignOut: %s", name, got, logs.String())
			}
		}
	})

	t.Run("a cookie the browser accepts logs no warning", func(t *testing.T) {
		logs := captureSlog(t)
		if err := NewCookieAuthenticator("__Host-app_auth", signInLookup).SignIn(httpContext(httptest.NewRecorder(), true, ""), "good"); err != nil {
			t.Fatal(err)
		}
		if err := auth.SignIn(httpContext(httptest.NewRecorder(), false, ""), "good"); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(logs.String(), "auth cookie is not Secure") {
			t.Errorf("unexpected warning: %s", logs.String())
		}
	})

	t.Run("a max age past the int32 range is clamped", func(t *testing.T) {
		long := NewCookieAuthenticator("app_auth", signInLookup, WithAuthCookieMaxAge(100*365*24*time.Hour))
		rec := httptest.NewRecorder()
		if err := long.SignIn(httpContext(rec, false, ""), "good"); err != nil {
			t.Fatalf("SignIn: %v", err)
		}
		if c := onlyCookie(t, rec); c.MaxAge != math.MaxInt32 {
			t.Errorf("MaxAge = %d, want %d", c.MaxAge, math.MaxInt32)
		}
	})

	t.Run("an empty token is an error and sets no cookie", func(t *testing.T) {
		rec := httptest.NewRecorder()
		ctx := httpContext(rec, false, "")
		if err := auth.SignIn(ctx, ""); !errors.Is(err, ErrEmptyAuthToken) {
			t.Errorf("SignIn error = %v, want ErrEmptyAuthToken", err)
		}
		if got := rec.Header()["Set-Cookie"]; len(got) != 0 {
			t.Errorf("Set-Cookie = %v, want none", got)
		}
	})
}

func TestCookieAuthenticator_SignOut(t *testing.T) {
	auth := NewCookieAuthenticator("app_auth", signInLookup)
	rec := httptest.NewRecorder()
	ctx := httpContext(rec, false, "")
	if err := auth.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	c := onlyCookie(t, rec)
	if c.Name != "app_auth" || c.Value != "" || c.Path != "/" || c.MaxAge >= 0 ||
		!c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure {
		t.Errorf("cookie = %+v, want an expired app_auth on Path=/ with HttpOnly, SameSite=Lax and no Secure", c)
	}
	if raw := rec.Header().Get("Set-Cookie"); !strings.Contains(raw, "Max-Age=0") {
		t.Errorf("Set-Cookie = %q, want Max-Age=0", raw)
	}
	if err := auth.SignIn(ctx, "next"); err != nil {
		t.Fatal(err)
	}
	if got := rec.Header().Values("Clear-Site-Data"); len(got) != 1 || got[0] != `"prefetchCache"` {
		t.Errorf("Clear-Site-Data = %q, want one time prefetchCache", got)
	}

	t.Run("Secure on HTTPS, so a __Host- cookie can be removed", func(t *testing.T) {
		host := NewCookieAuthenticator("__Host-app_auth", signInLookup)
		rec := httptest.NewRecorder()
		if err := host.SignOut(httpContext(rec, true, "")); err != nil {
			t.Fatal(err)
		}
		if c := onlyCookie(t, rec); !c.Secure || c.Domain != "" {
			t.Errorf("cookie = %+v, want Secure and no Domain", c)
		}
	})
}

func TestCookieAuthenticator_InvalidCookie(t *testing.T) {
	noCookie := func(t *testing.T, rec *httptest.ResponseRecorder, err error) {
		t.Helper()
		if err == nil {
			t.Error("error = nil, want an invalid cookie error")
		}
		if got := rec.Header()["Set-Cookie"]; len(got) != 0 {
			t.Errorf("Set-Cookie = %v, want none", got)
		}
	}
	for _, name := range []string{"", "app auth"} {
		auth := NewCookieAuthenticator(name, signInLookup)
		t.Run(fmt.Sprintf("SignIn with cookie name %q", name), func(t *testing.T) {
			rec := httptest.NewRecorder()
			noCookie(t, rec, auth.SignIn(httpContext(rec, false, ""), "good"))
		})
		t.Run(fmt.Sprintf("SignOut with cookie name %q", name), func(t *testing.T) {
			rec := httptest.NewRecorder()
			noCookie(t, rec, auth.SignOut(httpContext(rec, false, "")))
		})
	}
	t.Run("SignIn with a token byte that a cookie cannot hold", func(t *testing.T) {
		rec := httptest.NewRecorder()
		auth := NewCookieAuthenticator("app_auth", signInLookup)
		noCookie(t, rec, auth.SignIn(httpContext(rec, false, ""), "a;b"))
	})
}

func TestCookieAuthenticator_NoHTTP(t *testing.T) {
	auth := NewCookieAuthenticator("app_auth", signInLookup)
	ctx := NewContext(context.Background(), "login", nil)
	if err := auth.SignIn(ctx, "good"); !errors.Is(err, ErrNoHTTPContext) {
		t.Errorf("SignIn error = %v, want ErrNoHTTPContext", err)
	}
	if err := auth.SignOut(ctx); !errors.Is(err, ErrNoHTTPContext) {
		t.Errorf("SignOut error = %v, want ErrNoHTTPContext", err)
	}
	invalid := NewCookieAuthenticator("bad name", signInLookup)
	if err := invalid.SignIn(ctx, "good"); !errors.Is(err, ErrNoHTTPContext) {
		t.Errorf("SignIn error with an invalid cookie name = %v, want ErrNoHTTPContext", err)
	}
	if err := invalid.SignOut(ctx); !errors.Is(err, ErrNoHTTPContext) {
		t.Errorf("SignOut error with an invalid cookie name = %v, want ErrNoHTTPContext", err)
	}
}

func TestCookieAuthenticator_RoundTrip(t *testing.T) {
	auth := NewCookieAuthenticator("app_auth", signInLookup)
	identify := func(rec *httptest.ResponseRecorder) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, c := range rec.Result().Cookies() {
			if c.MaxAge >= 0 {
				r.AddCookie(c)
			}
		}
		uid, err := auth.Identify(r)
		if err != nil {
			t.Fatal(err)
		}
		return uid
	}

	in := httptest.NewRecorder()
	if err := auth.SignIn(httpContext(in, false, ""), "good"); err != nil {
		t.Fatal(err)
	}
	if uid := identify(in); uid != "user-1" {
		t.Errorf("after SignIn, Identify = %q, want user-1", uid)
	}

	out := httptest.NewRecorder()
	if err := auth.SignOut(httpContext(out, false, "")); err != nil {
		t.Fatal(err)
	}
	if uid := identify(out); uid != "" {
		t.Errorf("after SignOut, Identify = %q, want signed out", uid)
	}
}

type signInState struct{}

type signInController struct{ auth *CookieAuthenticator }

func (c *signInController) Login(s signInState, ctx *Context) (signInState, error) {
	return s, c.auth.SignIn(ctx, "good")
}

func (c *signInController) Logout(s signInState, ctx *Context) (signInState, error) {
	return s, c.auth.SignOut(ctx)
}

// TestCookieAuthenticator_ThroughHandler: an action's Context carries the
// template's TrustForwardedHeaders setting, for both SignIn and SignOut.
func TestCookieAuthenticator_ThroughHandler(t *testing.T) {
	cases := []struct {
		name string
		opts []Option
		want bool
	}{
		{"forwarded headers trusted by default", nil, true},
		{"WithTrustForwardedHeaders(false)", []Option{WithTrustForwardedHeaders(false)}, false},
	}
	for _, tc := range cases {
		for _, action := range []string{"login", "logout"} {
			t.Run(tc.name+"/"+action, func(t *testing.T) {
				auth := NewCookieAuthenticator("app_auth", signInLookup)
				tmpl := Must(New("signin", append(tc.opts, WithAuthenticator(auth), WithParseText(`<div>sign in</div>`))...))
				h := tmpl.Handle(&signInController{auth: auth}, AsState(&signInState{}))

				req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(url.Values{"lvt-action": {action}}.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("Accept", "text/html")
				req.Header.Set("X-Forwarded-Proto", "https")
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)

				got := findCookie(rec, "app_auth")
				if got == nil {
					t.Fatalf("no app_auth cookie; status %d, Set-Cookie %v", rec.Code, rec.Header()["Set-Cookie"])
				}
				if got.Secure != tc.want {
					t.Errorf("Secure = %v, want %v", got.Secure, tc.want)
				}
				if expired := got.MaxAge < 0; expired != (action == "logout") {
					t.Errorf("MaxAge = %d, want an expired cookie only for logout", got.MaxAge)
				}
			})
		}
	}
}

type signInWSController struct {
	auth *CookieAuthenticator
	errs chan error
}

func (c *signInWSController) Login(s signInState, ctx *Context) (signInState, error) {
	c.errs <- c.auth.SignIn(ctx, "good")
	return s, nil
}

func (c *signInWSController) Logout(s signInState, ctx *Context) (signInState, error) {
	c.errs <- c.auth.SignOut(ctx)
	return s, nil
}

// TestCookieAuthenticator_ThroughWebSocket: an action sent over a WebSocket
// has no HTTP response, so SignIn and SignOut return ErrNoHTTPContext.
func TestCookieAuthenticator_ThroughWebSocket(t *testing.T) {
	auth := NewCookieAuthenticator("app_auth", signInLookup)
	tmpl, err := New("signin", WithAuthenticator(auth), WithDevMode(true), WithParseText(`<div>sign in</div>`))
	if err != nil {
		t.Fatal(err)
	}
	ctrl := &signInWSController{auth: auth, errs: make(chan error, 1)}
	srv := httptest.NewServer(tmpl.Handle(ctrl, AsState(&signInState{})))
	defer srv.Close()

	ws := connectWS(t, wsDialURL(srv, "/"))
	defer func() { _ = ws.Close() }()

	for _, action := range []string{"login", "logout"} {
		if err := ws.WriteJSON(map[string]any{"action": action}); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-ctrl.errs:
			if !errors.Is(err, ErrNoHTTPContext) {
				t.Errorf("%s over a WebSocket: error = %v, want ErrNoHTTPContext", action, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s over a WebSocket: the action did not run", action)
		}
	}
}

type signInUploadController struct{ auth *CookieAuthenticator }

func (c *signInUploadController) OnUpload(part *UploadPart, ctx *Context) error {
	if _, err := io.Copy(io.Discard, part.Reader); err != nil {
		return err
	}
	return c.auth.SignIn(ctx, "good")
}

func (c *signInUploadController) Submit(s signInState, _ *Context) (signInState, error) {
	return s, nil
}

// TestCookieAuthenticator_ThroughStreamingUpload: the Context that a Proxied
// upload hands to OnUpload carries the template's TrustForwardedHeaders
// setting too. It is built on a separate path from an action's Context.
func TestCookieAuthenticator_ThroughStreamingUpload(t *testing.T) {
	cases := []struct {
		name string
		opts []Option
		want bool
	}{
		{"forwarded headers trusted by default", nil, true},
		{"WithTrustForwardedHeaders(false)", []Option{WithTrustForwardedHeaders(false)}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			auth := NewCookieAuthenticator("app_auth", signInLookup)
			opts := append(tc.opts,
				WithAuthenticator(auth),
				WithUpload("file", UploadConfig{Mode: UploadModeProxied, MaxFileSize: 1 << 20}),
			)
			tmpl, err := New("signin-upload", append(opts, WithParseText(`<div>sign in</div>`))...)
			if err != nil {
				t.Fatal(err)
			}
			h := tmpl.Handle(&signInUploadController{auth: auth}, AsState(&signInState{}))

			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			fw, err := mw.CreateFormFile("file", "a.txt")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := fw.Write([]byte("hello")); err != nil {
				t.Fatal(err)
			}
			if err := mw.Close(); err != nil {
				t.Fatal(err)
			}

			req := httptest.NewRequest(http.MethodPost, "/", &body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.Header.Set("X-Forwarded-Proto", "https")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			got := findCookie(rec, "app_auth")
			if got == nil {
				t.Fatalf("no app_auth cookie; status %d, Set-Cookie %v", rec.Code, rec.Header()["Set-Cookie"])
			}
			if got.Secure != tc.want {
				t.Errorf("Secure = %v, want %v", got.Secure, tc.want)
			}
		})
	}
}

// TestWithHTTPCallSitesSetForwardedTrust: every WithHTTP call in the package
// passes its result to withTrustForwardedHeaders, so no code path leaves the
// Context's zero value in place of the template's setting.
//
// The check matches the two method names only. After a rename of either
// method, change the name here. A new func that wraps WithHTTP must call
// withTrustForwardedHeaders on the result itself, because the check does not
// follow the callers of a wrapper.
func TestWithHTTPCallSitesSetForwardedTrust(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	isCall := func(n ast.Node, method string) (*ast.SelectorExpr, bool) {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return nil, false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		return sel, ok && sel.Sel.Name == method
	}
	fset := token.NewFileSet()
	sites := 0
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		trusted := map[ast.Node]bool{}
		ast.Inspect(file, func(n ast.Node) bool {
			if sel, ok := isCall(n, "withTrustForwardedHeaders"); ok {
				trusted[sel.X] = true
			}
			if _, ok := isCall(n, "WithHTTP"); ok {
				sites++
				if !trusted[n] {
					t.Errorf("%s: WithHTTP without withTrustForwardedHeaders", fset.Position(n.Pos()))
				}
			}
			return true
		})
	}
	if sites == 0 {
		t.Fatal("found no WithHTTP call site; the check no longer sees them")
	}
}
