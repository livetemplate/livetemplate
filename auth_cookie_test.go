package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
