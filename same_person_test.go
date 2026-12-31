package livetemplate

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

// ask does what the client does after the close code 4001. It gives "yes", "later" or "no".
func (b *jarBrowser) ask(t *testing.T, token string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodHead, b.srv.URL, nil)
	req.Header = b.header()
	req.Header.Set(pageHeader, token)
	req.Header.Set(askHeader, "1")
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	address, _ := url.Parse(b.srv.URL)
	b.jar.SetCookies(address, res.Cookies())
	switch now := res.Header.Get(endedHeader); {
	case res.StatusCode == http.StatusOK && now == "":
		return "yes"
	case res.StatusCode == http.StatusGone && now == waitsForAnswer:
		if len(res.Cookies()) > 0 {
			t.Error("a page that waits gets a cookie: ", res.Cookies())
		}
		return "later"
	case res.StatusCode == http.StatusGone && now != "":
		return "no"
	}
	t.Fatalf("the question gets %d %v", res.StatusCode, res.Header)
	return ""
}

// connect opens a WebSocket for the page. It gives "" if core refuses the page.
func (b *jarBrowser) connect(t *testing.T, token string) (now, page string) {
	t.Helper()
	header := b.header()
	header.Del("Content-Type")
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(b.srv.URL, "http")+"/?"+pageParam+"="+token, header)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	var first struct{ Page string }
	_, text, err := ws.ReadMessage()
	if err != nil {
		if !websocket.IsCloseError(err, WSCloseSessionEnded) {
			t.Error(err)
		}
		return "", ""
	}
	if err := json.Unmarshal(text, &first); err != nil {
		t.Fatal(err)
	}
	return first.Page, string(text)
}

// login is an HTTP handler of the app that signs the user in, or out with "". The browser has the
// answer after arrive.
func (b *jarBrowser) login(h *liveHandler, user string) (arrive func()) {
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/login", nil)
	r.Header = b.header()
	w := httptest.NewRecorder()
	http.SetCookie(w, &http.Cookie{Name: "me", Value: user, Path: "/", MaxAge: map[bool]int{true: -1}[user == ""]})
	h.process.endByApp(w, r)
	cancel() // the handler returned
	return func() {
		address, _ := url.Parse(b.srv.URL)
		b.jar.SetCookies(address, w.Result().Cookies())
	}
}

// The tab of a user stays if he signs in again, also if the app does not say who signs in. All
// other tabs go. Until the answer of the sign-in arrives, no tab does anything.
func TestSamePerson(t *testing.T) {
	for _, c := range []struct{ before, after, want string }{
		{"alice", "alice", "yes"}, {"alice", "bob", "no"}, {"alice", "", "no"},
		{"", "", "no"}, {"", "alice", "no"},
	} {
		for _, isLost := range []bool{false, true} {
			t.Run(fmt.Sprintf("%q then %q, the answer is lost %v", c.before, c.after, isLost), func(t *testing.T) {
				b, h := ownLoginServer(t, ownLogin{})
				arrive := b.login(h, c.before)
				arrive()
				b.do(t, http.MethodGet, "", "")
				tb, token := b.open(t)
				tb.do(t, "set", "note", "PRIVATE")
				arrive = b.login(h, c.after)
				tb.wantClosed(t, "the tab")
				if got := b.ask(t, token); got != "later" {
					t.Errorf("before the answer: %s", got)
				}
				if res, body := b.do(t, http.MethodPost, token, "lvt-action=set&note=x"); res.StatusCode != http.StatusGone || res.Header.Get(endedHeader) != waitsForAnswer || strings.Contains(body, "PRIVATE") {
					t.Errorf("a click before the answer: %d %s", res.StatusCode, body)
				}
				if now, _ := b.connect(t, token); now != "" {
					t.Errorf("a WebSocket before the answer gives %s", now)
				}
				if isLost { // the login of before still works, so core believes it
					answersAreLost(h.process)
					c.after, c.want = c.before, map[bool]string{true: "yes", false: "no"}[c.before != ""]
				} else {
					arrive()
				}
				if got := b.ask(t, token); got != c.want {
					t.Errorf("after the answer: %s, want %s", got, c.want)
				}
				now, page := b.connect(t, token)
				res, _ := b.do(t, http.MethodPost, token, "lvt-action=set&note=x")
				if c.want == "no" {
					if now != "" || res.StatusCode != http.StatusGone || res.Header.Get(endedHeader) != sessionKey(b.session()) {
						t.Errorf("the page of %q works for %q: %s, a click %d %v", c.before, c.after, now, res.StatusCode, res.Header)
					}
					return
				}
				if got := parsePageToken(now, "test", ""); got.stamp != stampOf(sessionKey(b.session()), c.after) || res.StatusCode != http.StatusOK {
					t.Errorf("the page goes to %s, and a click gives %d", now, res.StatusCode)
				}
				if !isLost && !strings.Contains(page, "PRIVATE") {
					t.Errorf("the stored fields of %q are gone: %s", c.before, page)
				}
			})
		}
	}
}

// A page load before the answer of a sign-out shows the user, because the login still works. Its
// connection waits, so the page goes as soon as the answer is there.
func TestSamePerson_LoadBeforeTheAnswer(t *testing.T) {
	b, h := ownLoginServer(t, ownLogin{})
	b.login(h, "alice")()
	b.do(t, http.MethodGet, "", "")
	arrive := b.login(h, "")
	was := b.session()
	_, html := b.do(t, http.MethodGet, "", "")
	if b.session() != was {
		t.Error("the load takes the new name of the answer away")
	}
	token := nameInHTML(html)
	if now, _ := b.connect(t, token); now != "" || b.ask(t, token) != "later" {
		t.Errorf("the page of the load connects: %s", now)
	}
	arrive()
	if got := b.ask(t, token); got != "no" {
		t.Errorf("after the answer: %s", got)
	}
}

// A user whose login ran out signs in again. A page that loads before the answer is of nobody. It
// takes no new name, because its name would take the place of the one in the answer.
func TestSamePerson_LoadBeforeTheSignIn(t *testing.T) {
	b, h := ownLoginServer(t, ownLogin{})
	b.login(h, "alice")()
	b.do(t, http.MethodGet, "", "")
	_, token := b.open(t)
	address, _ := url.Parse(b.srv.URL)
	b.jar.SetCookies(address, []*http.Cookie{{Name: "me", Path: "/", MaxAge: -1}})
	b.do(t, http.MethodGet, "", "")
	arrive := b.login(h, "alice")
	was := b.session()
	b.do(t, http.MethodGet, "", "")
	if got := b.ask(t, token); b.session() != was || got != "later" {
		t.Errorf("the load gives the browser a new name: %v, and the tab gets %s", b.session() != was, got)
	}
	arrive()
	if got := b.ask(t, token); got != "yes" {
		t.Errorf("after the answer: %s", got)
	}
}

// An app that calls EndSession after it wrote the answer gives the browser no new cookie.
func TestSamePerson_EndIsTooLate(t *testing.T) {
	logs := captureWarnings(t)
	b, h := ownLoginServer(t, ownLogin{})
	b.login(h, "alice")()
	b.do(t, http.MethodGet, "", "")
	b.login(h, "") // the answer never arrives
	was := b.session()
	b.do(t, http.MethodGet, "", "")
	if strings.Contains(logs.String(), "too late") {
		t.Error("core warns while the answer can still arrive")
	}
	answersAreLost(h.process)
	b.do(t, http.MethodGet, "", "")
	if b.session() == was || !strings.Contains(logs.String(), "too late") {
		t.Errorf("the name is new: %v, the log: %s", b.session() != was, logs)
	}
}

// A different server learns this from the message.
func TestSamePerson_OtherServerWaitsToo(t *testing.T) {
	a, b := endServers(t, true)
	for _, want := range []bool{true, false} {
		key := sessionKey(rand.Text())
		a.h.process.endSession(key, true, want, nil)
		eventually(t, "the message arrives", func() bool { return b.h.process.isOver(key) })
		if _, _, got := b.h.process.ended.has(key); got != want {
			t.Errorf("the browser gets its name over HTTP: %v, want %v", got, want)
		}
	}
}

// Five tabs open at once, so each answer gives a name, and the last one wins. No text goes away.
func TestSamePerson_FirstPages(t *testing.T) {
	for _, user := range []string{"", "alice"} {
		b, h := ownLoginServer(t, ownLogin{})
		b = newJarBrowser(b.srv)
		if user != "" {
			b.extra = "me=" + user
		}
		var tokens []string
		var wins *http.Response
		for range 5 {
			one := newJarBrowser(b.srv)
			one.extra = b.extra
			res, html := one.do(t, http.MethodGet, "", "")
			tokens, wins = append(tokens, nameInHTML(html)), res
		}
		address, _ := url.Parse(b.srv.URL)
		b.jar.SetCookies(address, wins.Cookies())
		for i, token := range tokens {
			now, _ := b.connect(t, token)
			if got := parsePageToken(now, "test", ""); got.session() != sessionKey(b.session()) {
				t.Errorf("%q: tab %d gives %q", user, i, now)
			}
		}
		b.login(h, "")()
		b.extra = ""
		for i, token := range tokens {
			if now, _ := b.connect(t, token); now != "" {
				t.Errorf("%q: tab %d works after the sign-out", user, i)
			}
		}
		// The name of after a sign-out is no first name, so no old page fits to it.
		old := newJarBrowser(b.srv)
		_, html := old.do(t, http.MethodGet, "", "")
		if now, _ := b.connect(t, nameInHTML(html)); now != "" {
			t.Errorf("%q: the page of a different guest works after the sign-out", user)
		}
		// Also not if the browser lost its cookies after the end, and got a first name again.
		b = newJarBrowser(b.srv)
		b.do(t, http.MethodGet, "", "")
		if now, _ := b.connect(t, tokens[4]); now != "" {
			t.Errorf("%q: a page of before the end works in a new session", user)
		}
	}
}

// Two first names that are far apart are of two visits.
func TestSamePerson_Raced(t *testing.T) {
	first := func(ms string) string { return hashKey(ms) + ms }
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{first("mj1abc00"), first("mj1abc01"), true},
		{first("mj1abc00"), first("mj1b0000"), false},
		{first("mj1abc00"), hashKey("x"), false},
		{hashKey("y"), hashKey("x"), false},
		{"", "", false},
	} {
		if got := isRaced(c.a, c.b); got != c.want {
			t.Errorf("%s and %s: %v", c.a, c.b, got)
		}
	}
	for _, name := range []string{"plain", "a.b c", "a." + strings.Repeat("1", 20)} { // of a stranger
		if key := sessionKey(name); len(key) != stampHash {
			t.Errorf("%s has the key %s", name, key)
		}
	}
}

// A page that signed out in Mount runs Mount again, for example without a WebSocket. The next
// person stays signed in.
func TestSamePerson_SignOutPageAgain(t *testing.T) {
	auth := NewCookieAuthenticator("login", func(_ context.Context, token string) (string, error) { return token, nil })
	out := func(ctx *Context) error { return auth.SignOut(ctx) }
	srv, _, live := setupTopicServerH(t, byeController{loginController{auth}, out}, AsState(&loginState{}), `<p>user-{{.User}}</p>`, WithAuthenticator(auth), WithWebSocketDisabled())
	(&process{}).add(live.(*liveHandler))
	b := newJarBrowser(srv)
	b.srv = &httptest.Server{URL: srv.URL + "/?bye=1"}
	_, html := b.do(t, http.MethodGet, "", "")
	root := *b
	root.srv = srv
	root.do(t, http.MethodPost, "", "lvt-action=login&name=bob")
	name, _, _ := strings.Cut(nameInHTML(html), "!")
	token := name + endMark + waitMark
	b.srv.URL += "&" + pageParam + "=" + token
	res, _ := b.do(t, http.MethodGet, token, "")
	if got := strings.Join(res.Header["Set-Cookie"], "\n"); strings.Contains(got, "login=") {
		t.Errorf("the open page signs the next person out: %s", got)
	}
}

// The app deletes the login in its store and then calls the hook, so nobody knows the user. A tab
// without the session cookie has the same login cookie, so it closes too.
func TestSamePerson_LoginIsGoneInTheStore(t *testing.T) {
	var users sync.Map
	users.Store("token-of-alice", "alice")
	users.Store("token-of-phone", "alice")
	auth := NewCookieAuthenticator("login", func(_ context.Context, token string) (string, error) {
		user, _ := users.Load(token)
		name, _ := user.(string)
		return name, nil
	})
	srv, _, live := setupTopicServerH(t, loginController{auth}, AsState(&loginState{}), `<p>user-{{.User}} note-{{.Note}}</p>`, WithAuthenticator(auth))
	h := live.(*liveHandler)
	(&process{}).add(h)
	address := "ws" + strings.TrimPrefix(srv.URL, "http") + "/"
	old := dialTab(t, address, http.Header{"Cookie": {"login=token-of-alice"}}) // of before the update of core
	phone := dialTab(t, address, http.Header{"Cookie": {"login=token-of-phone"}})
	b := newJarBrowser(srv)
	b.extra = "login=token-of-alice"
	b.do(t, http.MethodGet, "", "") // no open tab with the new cookie
	users.Delete("token-of-alice")
	b.login(h, "")
	old.wantClosed(t, "the tab with the same login")
	phone.wantClosed(t, "the other device of the group") // it connects again
}

type toItselfController struct{ loginController }

func (c toItselfController) Come(s loginState, ctx *Context) (loginState, error) {
	if err := c.auth.SignIn(ctx, "bob"); err != nil {
		return s, err
	}
	return s, ctx.Redirect("/", http.StatusSeeOther)
}

// After a sign-in, the browser loads the page of the redirect, also if it is the same address. A
// fetch that follows the redirect by itself would put the page of the new user into the old one.
func TestSamePerson_RedirectToItself(t *testing.T) {
	auth := NewCookieAuthenticator("login", func(_ context.Context, token string) (string, error) { return token, nil })
	for _, isOnlyHTTP := range []bool{false, true} {
		opts := []Option{WithAuthenticator(auth)}
		if isOnlyHTTP {
			opts = append(opts, WithWebSocketDisabled())
		}
		srv, _, live := setupTopicServerH(t, toItselfController{loginController{auth}}, AsState(&loginState{}), `<p>user-{{.User}}</p>`, opts...)
		(&process{}).add(live.(*liveHandler))
		b := newJarBrowser(srv)
		_, html := b.do(t, http.MethodGet, "", "")
		res, _ := b.do(t, http.MethodPost, nameInHTML(html), "lvt-action=come")
		if res.StatusCode != http.StatusOK || res.Header.Get(locationHeader) != "/" || res.Header.Get(endedHeader) != sessionKey(b.session()) {
			t.Errorf("without a WebSocket %v: %d %v", isOnlyHTTP, res.StatusCode, res.Header)
		}
	}
}

// groupLogin gives each path its own group, as two handlers with two Authenticators do.
type groupLogin struct{ ownLogin }

func (groupLogin) GetSessionGroup(r *http.Request, user string) (string, error) {
	return "group-" + user + r.URL.Path, nil
}

type endHereController struct{ loginController }

func (endHereController) End(s loginState, ctx *Context) (loginState, error) {
	return loginState{}, ctx.EndSession()
}

// ctx.EndSession removes the stored fields of the open tabs, also of those in a different group.
func TestSamePerson_FieldsOfTheOpenTabs(t *testing.T) {
	srv, _, live := setupTopicServerH(t, endHereController{}, AsState(&loginState{}), `<p>user-{{.User}} note-{{.Note}}</p>`, WithAuthenticator(groupLogin{}))
	h := live.(*liveHandler)
	(&process{}).add(h)
	b := newJarBrowser(srv)
	b.login(h, "alice")()
	b.do(t, http.MethodGet, "", "")
	at := func(path string) *tab {
		tb := dialTab(t, "ws"+strings.TrimPrefix(srv.URL, "http")+path, b.header())
		tb.do(t, "set", "note", "PRIVATE")
		return tb
	}
	at("/one")
	two := at("/two")
	two.send(t, "end", nil)
	two.wantClosed(t, "the tab of the action")
	store := coreStore{h.config.SessionStore}
	for _, path := range []string{"/one", "/two"} {
		if data, _, _ := h.config.SessionStore.Get(t.Context(), store.session("group-alice"+path), pageID("test", "", path)); strings.Contains(string(data), "PRIVATE") {
			t.Errorf("%s: the store has %s", path, data)
		}
	}
}
