package livetemplate

import (
	"net/http"
	"testing"
)

// The price of the trial rule: which changes of a cookie give the browser a new session.
func TestTrialGroupOfLogin(t *testing.T) {
	group := func(cookies string) string {
		r, err := http.NewRequest(http.MethodGet, "/", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Cookie", "livetemplate-id=anon-x; "+cookies)
		id, err := (&AnonymousAuthenticator{}).GetSessionGroup(r, "")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	for _, c := range []struct {
		what, before, after string
		kept                bool
	}{
		{"the same cookies in a different order", "a=1; session=v1", "session=v1; a=1", true},
		{"a counter of the list of core", "session=v1; _ga=1", "session=v1; _ga=2", true},
		{"the same login after a sign-out", "session=ann", "session=ann", true},
		{"a session cookie that each answer writes again", "session=v1", "session=v2", false},
		{"a CSRF cookie with a new value", "session=v1; XSRF-TOKEN=1", "session=v1; XSRF-TOKEN=2", false},
		{"the cookie of a load balancer", "AWSALB=1", "AWSALB=2", false},
		{"a consent cookie that is new", "", "OptanonConsent=yes", false},
		{"a sign-in of a visitor", "", "session=ann", false},
		{"a sign-out", "session=ann", "", false},
	} {
		if kept := group(c.before) == group(c.after); kept != c.kept {
			t.Errorf("%s: kept %v, want %v", c.what, kept, c.kept)
		}
	}
}
