package livetemplate

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// hybridAuthenticator is the common custom shape: the "user" cookie signs a
// request in, and the group is the user ID; otherwise the request is
// anonymous and the group comes from AnonymousAuthenticator.
type hybridAuthenticator struct{ anon AnonymousAuthenticator }

func (a *hybridAuthenticator) Identify(r *http.Request) (string, error) {
	if c, err := r.Cookie("user"); err == nil {
		return c.Value, nil
	}
	return "", nil
}

func (a *hybridAuthenticator) GetSessionGroup(r *http.Request, userID string) (string, error) {
	if userID != "" {
		return userID, nil
	}
	return a.anon.GetSessionGroup(r, userID)
}

// perBrowserAuthenticator signs users in but keeps the anonymous per-browser
// group for them, as the PocketBase example does.
type perBrowserAuthenticator struct{ hybridAuthenticator }

func (a *perBrowserAuthenticator) GetSessionGroup(r *http.Request, userID string) (string, error) {
	return a.anon.GetSessionGroup(r, userID)
}

func sessionRequest(t *testing.T, h http.Handler, method string, cookies ...*http.Cookie) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(url.Values{"lvt-action": {"Increment"}}.Encode())
	}
	req := httptest.NewRequest(method, "/", body)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Accept", "text/html")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if method == http.MethodGet && rec.Code != http.StatusOK {
		t.Fatalf("GET: status %d", rec.Code)
	}
	return rec, rec.Body.String()
}

// TestSessionCookie_SignOutDoesNotInheritUserState signs in, changes the
// signed-in session's state, signs out, and checks that the browser's
// anonymous session does not see that state. Before the fix, the signed-in
// response overwrote livetemplate-id with the user ID, so the signed-out
// browser joined the user's group.
func TestSessionCookie_SignOutDoesNotInheritUserState(t *testing.T) {
	h := newWSDisabledHandler(t, WithAuthenticator(&hybridAuthenticator{}))

	rec, _ := sessionRequest(t, h, http.MethodGet)
	anon := extractSessionCookie(rec)
	if anon == nil {
		t.Fatal("anonymous GET set no session cookie")
	}

	user := &http.Cookie{Name: "user", Value: "alice"}
	rec, _ = sessionRequest(t, h, http.MethodPost, anon, user)
	if c := extractSessionCookie(rec); c != nil {
		t.Fatalf("signed-in response wrote livetemplate-id=%q; a user's group must not reach the anonymous cookie", c.Value)
	}
	if _, body := sessionRequest(t, h, http.MethodGet, anon, user); !strings.Contains(body, "Count: 1") {
		t.Fatalf("signed-in state not kept: %s", body)
	}

	if _, body := sessionRequest(t, h, http.MethodGet, anon); !strings.Contains(body, "Count: 0") {
		t.Errorf("signed-out browser sees the user's state: %s", body)
	}
}

// TestSessionCookie_ForgedUserIDDoesNotJoinUserGroup sets livetemplate-id to
// a user's ID on an anonymous request and checks it gets its own group.
func TestSessionCookie_ForgedUserIDDoesNotJoinUserGroup(t *testing.T) {
	h := newWSDisabledHandler(t, WithAuthenticator(&hybridAuthenticator{}))

	user := &http.Cookie{Name: "user", Value: "alice"}
	sessionRequest(t, h, http.MethodPost, user)

	forged := &http.Cookie{Name: sessionCookieName, Value: "alice"}
	rec, body := sessionRequest(t, h, http.MethodGet, forged)
	if !strings.Contains(body, "Count: 0") {
		t.Errorf("forged livetemplate-id joined the user's group: %s", body)
	}
	if c := extractSessionCookie(rec); c == nil || !strings.HasPrefix(c.Value, anonGroupPrefix) {
		t.Errorf("forged cookie not replaced with a fresh anonymous group: %v", c)
	}
}

// TestSessionCookie_PerBrowserGroupPersistsWhenSignedIn checks that a
// signed-in request whose group is the anonymous per-browser one still gets
// the cookie, so its state survives from one request to the next.
func TestSessionCookie_PerBrowserGroupPersistsWhenSignedIn(t *testing.T) {
	h := newWSDisabledHandler(t, WithAuthenticator(&perBrowserAuthenticator{}))

	user := &http.Cookie{Name: "user", Value: "alice"}
	rec, _ := sessionRequest(t, h, http.MethodPost, user)
	group := extractSessionCookie(rec)
	if group == nil {
		t.Fatal("signed-in request with an anonymous group set no session cookie")
	}
	if _, body := sessionRequest(t, h, http.MethodGet, group, user); !strings.Contains(body, "Count: 1") {
		t.Errorf("per-browser state lost between requests: %s", body)
	}
}
