package livetemplate

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// jarBrowser is a browser with all its cookies.
type jarBrowser struct {
	jar   http.CookieJar
	srv   *httptest.Server
	extra string // cookies that the jar does not have
	proto string // what the proxy says
	basic string // the Authorization header
}

func newJarBrowser(srv *httptest.Server) *jarBrowser {
	jar, _ := cookiejar.New(nil)
	return &jarBrowser{jar: jar, srv: srv}
}

func (b *jarBrowser) header() http.Header {
	header := http.Header{"Accept": {"text/html"}, "Content-Type": {"application/x-www-form-urlencoded"}}
	if b.basic != "" {
		header.Set("Authorization", b.basic)
	}
	address, _ := url.Parse(b.srv.URL)
	if b.proto != "" {
		header.Set("X-Forwarded-Proto", b.proto)
		address.Scheme = b.proto // the jar gives a Secure cookie only to HTTPS
	}
	cookies := b.extra
	for _, c := range b.jar.Cookies(address) {
		cookies += "; " + c.Name + "=" + c.Value
	}
	if cookies = strings.TrimPrefix(cookies, "; "); cookies != "" {
		header.Set("Cookie", cookies)
	}
	return header
}

func (b *jarBrowser) do(t *testing.T, method, token, form string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, b.srv.URL, strings.NewReader(form))
	req.Header = b.header()
	if token != "" {
		req.Header.Set(pageHeader, token)
		req.Header.Set("Accept", "application/json")
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, _ := io.ReadAll(res.Body)
	address, _ := url.Parse(b.srv.URL)
	if b.proto != "" {
		address.Scheme = b.proto
	}
	b.jar.SetCookies(address, res.Cookies())
	return res, string(body)
}

func (b *jarBrowser) open(t *testing.T) (tb *tab, token string) {
	t.Helper()
	_, html := b.do(t, http.MethodGet, "", "")
	token = nameInHTML(html)
	header := b.header()
	header.Del("Content-Type")
	tb = dialTab(t, "ws"+strings.TrimPrefix(b.srv.URL, "http")+"/?"+pageParam+"="+token, header)
	token, _ = tb.first["page"].(string)
	return tb, token
}

func (b *jarBrowser) session() string {
	r := &http.Request{Header: b.header()}
	return sessionNameOf(r)
}

func loginServer(t *testing.T) (*httptest.Server, *liveHandler) {
	t.Helper()
	auth := NewCookieAuthenticator("login", func(_ context.Context, token string) (string, error) { return strings.TrimSuffix(token, "-again"), nil })
	srv, _, h := setupTopicServerH(t, loginController{auth}, AsState(&loginState{}), `<p>user-{{.User}} note-{{.Note}}</p>`, WithAuthenticator(auth))
	(&process{}).add(h.(*liveHandler))
	return srv, h.(*liveHandler)
}

// The browser takes the first name only over HTTPS. A second cookie of one name was planted.
func TestSessionName_Cookies(t *testing.T) {
	srv, h := loginServer(t)
	plain := newJarBrowser(srv)
	res, _ := plain.do(t, http.MethodGet, "", "")
	if got := strings.Join(res.Header["Set-Cookie"], "\n"); !strings.Contains(got, plainSessionCookie+"=") || strings.Contains(got, "__Host-") {
		t.Error("over HTTP: ", got)
	}
	was := plain.session()
	if plain.do(t, http.MethodGet, "", ""); plain.session() != was || was == "" {
		t.Error("the name changes at a second load")
	}
	safe := newJarBrowser(srv)
	safe.proto = "https"
	safe.extra = plainSessionCookie + "=PLANTED"
	res, _ = safe.do(t, http.MethodGet, "", "")
	if got := strings.Join(res.Header["Set-Cookie"], "\n"); !strings.Contains(got, safeSessionCookie+"=") || !strings.Contains(got, "; Secure") || strings.Contains(got, "Domain") {
		t.Error("over HTTPS: ", got)
	}
	was = safe.session()
	if safe.do(t, http.MethodGet, "", ""); safe.session() != was || was == "" || was == "PLANTED" {
		t.Error("the name over HTTPS: ", was, safe.session())
	}
	two := &http.Request{Header: http.Header{"Cookie": {plainSessionCookie + "=PLANTED; " + plainSessionCookie + "=own"}}}
	if got := sessionNameOf(two); got != "" {
		t.Error("two cookies of one name give ", got)
	}
	// A browser lets each host set a name that only looks like the one with the prefix.
	for _, space := range []string{"\u2000", "\u00a0", "\u0085"} {
		planted := space + safeSessionCookie + "=PLANTED"
		if got := sessionNameOf(&http.Request{TLS: &tls.ConnectionState{}, Header: http.Header{"Cookie": {planted}}}); got != "" {
			t.Errorf("%q gives %s", planted, got)
		}
		if got := sessionNameOf(&http.Request{TLS: &tls.ConnectionState{}, Header: http.Header{"Cookie": {planted + "; " + safeSessionCookie + "=own"}}}); got != "own" {
			t.Errorf("%q beside the own cookie gives %q", planted, got)
		}
	}
	if n := len(h.process.ended.at); n != 0 {
		t.Errorf("%d names are over", n)
	}
}

// Core forgets a session some time after its end, and not before. A name that nobody saw in a page
// takes no place of a session that had one.
func TestSessionName_OldNamesGo(t *testing.T) {
	var e endedSessions
	e.add("had a page", true, false)
	e.add("old page", true, false)
	e.add("old", false, false)
	e.opened[1].at = time.Now().Add(-keepOpened - time.Minute)
	e.at["old page"] = endedAt{Time: e.opened[1].at}
	e.opened[0], e.opened[1] = e.opened[1], e.opened[0]
	e.others[0].at = time.Now().Add(-keepOthers - time.Minute)
	e.at["old"] = endedAt{Time: e.others[0].at}
	for i := range maxOthers + 10 {
		e.add(fmt.Sprint("made up ", i), false, false)
	}
	want := func(when string, all int, has map[string]bool) {
		t.Helper()
		for key, want := range has {
			if got, _, _ := e.has(key); got != want {
				t.Errorf("%s: %s: %v", when, key, got)
			}
		}
		if len(e.at) != all {
			t.Errorf("%s: core remembers %d", when, len(e.at))
		}
	}
	want("while the answers can arrive", maxOthers+11, map[string]bool{"had a page": true, "old page": false, "old": false, "made up 0": true})
	for i := range e.others {
		e.others[i].at = e.others[i].at.Add(-answerTime)
		e.at[e.others[i].key] = endedAt{Time: e.others[i].at}
	}
	e.add("next", false, false)
	want("after it", maxOthers+1, map[string]bool{"had a page": true, "made up 0": false, "made up 11": true, "next": true})
	if e.add("next", false, false) {
		t.Error("a session ends two times")
	}
}

// Many ends take little memory: go test -run '^$' -bench EndedSessions -benchmem .
func BenchmarkEndedSessions(b *testing.B) {
	var e endedSessions
	keys := make([]string, b.N)
	for i := range keys {
		keys[i] = sessionKey(fmt.Sprint(i))
	}
	b.ReportAllocs()
	for _, key := range keys {
		e.add(strings.Clone(key), false, false)
	}
}

// Nothing stays in memory for a name that a stranger made up.
func TestSessionName_HeadOfAStranger(t *testing.T) {
	srv, h := loginServer(t)
	b := newJarBrowser(srv)
	b.extra = plainSessionCookie + "=made-up"
	token := pageToken{name: pageID("test", "", "/"), stamp: sessionKey("made-up") + guest}
	res, _ := b.do(t, http.MethodHead, token.String(), "")
	if res.Header.Get(endedHeader) == "" || !strings.Contains(strings.Join(res.Header["Set-Cookie"], " "), plainSessionCookie) {
		t.Error("no new session: ", res.Header)
	}
	if n := len(h.process.ended.at); n != 0 {
		t.Errorf("%d names stay in memory", n)
	}
	token.stamp = sessionKey("other") + guest
	if res, _ := b.do(t, http.MethodHead, token.String(), ""); res.Header.Get(endedHeader) != "" {
		t.Error("the page of a different session ends this one")
	}
}

// Who closes the open tab of a browser, and who does not.
func TestSessionName_SignIn(t *testing.T) {
	for _, c := range []struct {
		name, before, form string
		ends               bool
	}{
		{"a guest signs in", "", "lvt-action=login&name=alice", true},
		{"a user gets a new token", "alice", "lvt-action=login&name=alice-again", false},
		{"a different user signs in", "alice", "lvt-action=login&name=bob", true},
		{"a sign-out", "alice", "lvt-action=logout", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := loginServer(t)
			b := newJarBrowser(srv)
			b.do(t, http.MethodGet, "", "")
			if c.before != "" {
				b.do(t, http.MethodPost, "", "lvt-action=login&name="+c.before)
			}
			tb, token := b.open(t)
			device := newJarBrowser(srv)
			device.do(t, http.MethodPost, "", "lvt-action=login&name=alice")
			phone, _ := device.open(t)
			b.do(t, http.MethodPost, "", c.form)
			res, _ := b.do(t, http.MethodPost, token, "lvt-action=set&note=x")
			if c.ends {
				tb.wantClosed(t, c.name)
				if res.StatusCode != http.StatusGone {
					t.Errorf("a request of the old page: %d", res.StatusCode)
				}
			} else {
				tb.wantOpen(t, c.name)
				if res.StatusCode != http.StatusOK {
					t.Errorf("a request of the page: %d", res.StatusCode)
				}
			}
			phone.wantOpen(t, "a different browser of the same user")
		})
	}
}

// A frame on a different site sends no cookie of core. It closes with the other tabs of its user.
func TestSessionName_WithoutTheCookie(t *testing.T) {
	for _, first := range []bool{false, true} {
		srv, _ := loginServer(t)
		b := newJarBrowser(srv)
		b.do(t, http.MethodPost, "", "lvt-action=login&name=alice")
		b.open(t)
		frame := func() http.Header { return http.Header{"Cookie": {"login=alice"}} }
		inFrame := dialTab(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", frame())
		again := dialTab(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", frame())
		if first {
			req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader("lvt-action=logout"))
			req.Header = frame()
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			res, err := http.DefaultTransport.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
		} else {
			b.do(t, http.MethodPost, "", "lvt-action=logout")
		}
		inFrame.wantClosed(t, "the frame")
		again.wantClosed(t, "a second frame")
	}
}

// The hook closes the tabs after the answer, also if the app gives the request a context that
// never ends. Without the cookie it writes why it does nothing.
func TestSessionName_Hook(t *testing.T) {
	srv, h := loginServer(t)
	b := newJarBrowser(srv)
	b.do(t, http.MethodPost, "", "lvt-action=login&name=alice")
	tb, _ := b.open(t)
	tb.do(t, "set", "note", "PRIVATE")

	var log bytes.Buffer
	var mu sync.Mutex
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return log.Write(p) }), nil)))
	defer slog.SetDefault(old)
	h.process.endByApp(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/callback", nil))
	mu.Lock()
	if !strings.Contains(log.String(), "/callback") {
		t.Error("no log line: ", log.String())
	}
	mu.Unlock()

	r := httptest.NewRequest(http.MethodPost, "/logout", nil).WithContext(context.Background())
	r.Header = b.header()
	w := httptest.NewRecorder()
	h.process.endByApp(w, r)
	if len(w.Header()["Set-Cookie"]) < 2 {
		t.Error("the answer: ", w.Header())
	}
	select {
	case code := <-tb.closed:
		if code != WSCloseSessionEnded {
			t.Errorf("closed with %d", code)
		}
	case <-time.After(maxEndTime + 3*time.Second):
		t.Error("the tab is still open")
	}
	store := coreStore{h.config.SessionStore}
	if data, _, _ := h.config.SessionStore.Get(t.Context(), store.session("user:alice"), pageID("test", "", "/")); bytes.Contains(data, []byte("PRIVATE")) {
		t.Errorf("the store has %s", data)
	}
}

// The first page of a browser came before the cookie, and works only for this session too.
func TestSessionName_FirstPage(t *testing.T) {
	srv, _ := loginServer(t)
	b := newJarBrowser(srv)
	_, html := b.do(t, http.MethodGet, "", "")
	token := nameInHTML(html)
	if res, _ := b.do(t, http.MethodPost, token, "lvt-action=set&note=x"); res.StatusCode != http.StatusOK {
		t.Errorf("the page does not work: %d", res.StatusCode)
	}
	b.do(t, http.MethodPost, "", "lvt-action=logout")
	if res, _ := b.do(t, http.MethodPost, token, "lvt-action=set&note=x"); res.StatusCode != http.StatusGone {
		t.Errorf("the page after the sign-out: %d", res.StatusCode)
	}
	// A browser that keeps no cookie has a page of its own each time.
	none := newJarBrowser(srv)
	for range 2 {
		none.jar, _ = cookiejar.New(nil)
		_, html = none.do(t, http.MethodGet, "", "")
		none.jar, _ = cookiejar.New(nil)
		tb := dialTab(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/?"+pageParam+"="+nameInHTML(html), nil)
		token, _ = tb.first["page"].(string)
		none.jar, _ = cookiejar.New(nil)
		if res, _ := none.do(t, http.MethodPost, token, "lvt-action=set&note=x"); res.StatusCode != http.StatusOK || !strings.Contains(token, "!") {
			t.Errorf("a browser without cookies gets %d for %s", res.StatusCode, token)
		}
	}
}

// ownLogin is the Authenticator of an app that calls nothing of core.
type ownLogin struct {
	inside, release chan struct{} // of a WebSocket, if they are set
}

func (a ownLogin) Identify(r *http.Request) (string, error) {
	if a.inside != nil && WSIsUpgrade(r) {
		a.inside <- struct{}{}
		<-a.release
	}
	if user := r.URL.Query().Get("user"); user != "" {
		return user, nil
	}
	c, err := r.Cookie("me")
	if err != nil {
		return "", nil
	}
	return c.Value, nil
}

func (ownLogin) GetSessionGroup(_ *http.Request, userID string) (string, error) {
	return "group-" + userID, nil
}

func ownLoginServer(t *testing.T, auth ownLogin) (*jarBrowser, *liveHandler) {
	t.Helper()
	srv, _, h := setupTopicServerH(t, loginController{}, AsState(&loginState{}), `<p>user-{{.User}} note-{{.Note}}</p>`, WithAuthenticator(auth))
	(&process{}).add(h.(*liveHandler))
	b := newJarBrowser(srv)
	b.do(t, http.MethodGet, "", "")
	return b, h.(*liveHandler)
}

// An app with its own login changes the user, and nobody tells core.
func TestSessionName_NobodyCalls(t *testing.T) {
	t.Run("a request of the old page", func(t *testing.T) {
		b, _ := ownLoginServer(t, ownLogin{})
		b.extra = "me=alice"
		_, html := b.do(t, http.MethodGet, "", "")
		b.extra = "me=bob"
		if res, _ := b.do(t, http.MethodPost, nameInHTML(html), "lvt-action=set&note=x"); res.StatusCode != http.StatusGone {
			t.Errorf("got %d", res.StatusCode)
		}
	})
	t.Run("an open tab", func(t *testing.T) {
		b, _ := ownLoginServer(t, ownLogin{})
		b.extra = "me=alice"
		tb, _ := b.open(t)
		was := b.session()
		b.extra = "me=bob"
		b.do(t, http.MethodGet, "", "")
		tb.wantClosed(t, "the tab of the first user")
		if b.session() == was {
			t.Error("the browser keeps the session")
		}
	})
	t.Run("two users in two addresses", func(t *testing.T) {
		b, _ := ownLoginServer(t, ownLogin{})
		tb := dialTab(t, "ws"+strings.TrimPrefix(b.srv.URL, "http")+"/?user=alice", b.header())
		req, _ := http.NewRequest(http.MethodGet, b.srv.URL+"/?user=bob", nil)
		req.Header = b.header()
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		tb.wantOpen(t, "the tab of the first user")
	})
}

// The session ends while a WebSocket opens, so no list has its page yet.
func TestSessionName_EndsWhileATabOpens(t *testing.T) {
	auth := ownLogin{make(chan struct{}), make(chan struct{})}
	b, h := ownLoginServer(t, auth)
	header := b.header()
	closed := make(chan error, 1)
	go func() {
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(b.srv.URL, "http")+"/", header)
		if err != nil {
			closed <- err
			return
		}
		defer func() { _ = ws.Close() }()
		_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
		for err == nil {
			_, _, err = ws.ReadMessage()
		}
		closed <- err
	}()
	receive(t, "Identify", auth.inside)
	h.process.endSession(sessionKey(b.session()), "", false, false, nil)
	close(auth.release)
	if err := <-closed; !websocket.IsCloseError(err, WSCloseSessionEnded) {
		t.Errorf("the tab: %v", err)
	}
}

// A tab from before an update of core sends no session. It closes with the new tab beside it.
func TestSessionName_TabWithoutASession(t *testing.T) {
	for _, way := range []string{"action", "hook", "hook without the login", "hook, and only the old tab is open"} {
		t.Run(way, func(t *testing.T) {
			srv, h := loginServer(t)
			b := newJarBrowser(srv)
			b.do(t, http.MethodPost, "", "lvt-action=login&name=alice")
			old := dialTab(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/", http.Header{"Cookie": {"login=alice"}})
			hasNext := !strings.Contains(way, "only")
			var next *tab
			if hasNext {
				next, _ = b.open(t)
			}
			device := newJarBrowser(srv)
			device.do(t, http.MethodPost, "", "lvt-action=login&name=alice")
			phone, _ := device.open(t)
			if way == "action" {
				b.do(t, http.MethodPost, "", "lvt-action=logout")
			} else {
				ctx, cancel := context.WithCancel(t.Context())
				r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/logout", nil)
				r.Header = b.header()
				if way == "hook without the login" {
					r.Header.Set("Cookie", plainSessionCookie+"="+b.session())
				}
				h.process.endByApp(httptest.NewRecorder(), r)
				cancel()
			}
			if hasNext {
				next.wantClosed(t, "the new tab")
			}
			old.wantClosed(t, "the old tab")
			phone.wantOpen(t, "a different browser of the same user")
		})
	}
}

// A proxy can forget to say that it uses HTTPS. The browser still sends the safe name.
func TestSessionName_ProxyThatSaysNothing(t *testing.T) {
	srv, _ := loginServer(t)
	b := newJarBrowser(srv)
	b.extra = safeSessionCookie + "=own"
	res, _ := b.do(t, http.MethodPost, "", "lvt-action=logout")
	got := strings.Join(res.Header["Set-Cookie"], "\n")
	if !strings.Contains(got, safeSessionCookie+"=") || strings.Contains("\n"+got, "\n"+plainSessionCookie+"=") {
		t.Errorf("the sign-out gives %s", got)
	}
}

// byeController signs out in Mount.
type byeController struct {
	loginController
	out func(*Context) error
}

func (c byeController) Mount(s loginState, ctx *Context) (loginState, error) {
	if ctx.GetString("bye") != "" {
		return loginState{}, c.out(ctx)
	}
	return c.loginController.Mount(s, ctx)
}

// The page of a sign-out can stay open. It must not sign the next person out.
func TestSessionName_SignOutPage(t *testing.T) {
	auth := NewCookieAuthenticator("login", func(_ context.Context, token string) (string, error) { return token, nil })
	for way, out := range map[string]func(*Context) error{
		"EndSession": func(ctx *Context) error { return ctx.EndSession() },
		"SignOut": func(ctx *Context) error {
			if !ctx.IsHTTP() {
				return nil
			}
			return auth.SignOut(ctx)
		},
	} {
		t.Run(way, func(t *testing.T) {
			srv, _, live := setupTopicServerH(t, byeController{loginController{auth}, out}, AsState(&loginState{}), `<p>user-{{.User}} note-{{.Note}}</p>`, WithAuthenticator(auth))
			(&process{}).add(live.(*liveHandler))
			b := newJarBrowser(srv)
			b.do(t, http.MethodPost, "", "lvt-action=login&name=alice")
			tb, _ := b.open(t)
			was := b.session()

			root := b.srv.URL
			b.srv.URL += "/?bye=1"
			_, html := b.do(t, http.MethodGet, "", "")
			b.srv.URL = root
			token := nameInHTML(html)
			tb.wantClosed(t, "the tab of alice")
			if b.session() == was || !strings.Contains(token, endMark) {
				t.Fatalf("the sign-out gives the page %s", token)
			}
			address := "ws" + strings.TrimPrefix(root, "http") + "/?bye=1&" + pageParam + "=" + token
			dialTab(t, address, b.header()).wantOpen(t, "the page of the sign-out")
			b.do(t, http.MethodPost, "", "lvt-action=login&name=bob")
			bob, page := b.open(t)
			ws, _, err := websocket.DefaultDialer.Dial(address, b.header())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ws.Close() }()
			if _, _, err := ws.ReadMessage(); !websocket.IsCloseError(err, WSCloseSessionEnded) {
				t.Errorf("the page of the sign-out, after the sign-in of bob: %v", err)
			}
			bob.wantOpen(t, "the tab of bob")
			if res, _ := b.do(t, http.MethodPost, page, "lvt-action=set&note=x"); res.StatusCode != http.StatusOK {
				t.Errorf("a click of bob: %d", res.StatusCode)
			}
		})
	}
}

// The app calls the hook, and then a handler of core gives the page. Both have one new session.
func TestSessionName_HookBeforeThePage(t *testing.T) {
	_, h := loginServer(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bye" {
			h.process.endByApp(w, r)
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	b := newJarBrowser(srv)
	b.do(t, http.MethodGet, "", "")
	was := b.session()
	srv.URL += "/bye"
	res, html := b.do(t, http.MethodGet, "", "")
	if n := strings.Count(strings.Join(res.Header["Set-Cookie"], "\n"), plainSessionCookie+"="); n != 1 || b.session() == was || !strings.Contains(html, endMark) {
		t.Errorf("the page %s gives %d sessions", nameInHTML(html), n)
	}
	srv.URL = strings.TrimSuffix(srv.URL, "/bye")
	if res, _ := b.do(t, http.MethodPost, nameInHTML(html), "lvt-action=set&note=x"); res.StatusCode != http.StatusOK {
		t.Errorf("a click on the page: %d", res.StatusCode)
	}
}

// forgetEnds makes p as after a restart.
func forgetEnds(p *process) {
	p.ended.mu.Lock()
	defer p.ended.mu.Unlock()
	p.ended.at, p.ended.opened, p.ended.others = nil, nil, nil
}

// answersAreLost lets the time pass in which the answer of a sign-in or a sign-out can arrive.
func answersAreLost(p *process) {
	p.ended.mu.Lock()
	defer p.ended.mu.Unlock()
	for key, at := range p.ended.at {
		p.ended.at[key] = endedAt{at.Add(-answerTime), at.hasAnswer}
	}
}

// The file of a guest is for the session that began it, also if the page says nothing of it. A user
// can end his upload after he signed in again.
func TestSessionName_DirectUpload(t *testing.T) {
	for name, auth := range map[string]Authenticator{"a guest": &AnonymousAuthenticator{}, "a guest in a group of the app": headerGroupAuth{}, "a user": alice{}} {
		t.Run(name, func(t *testing.T) {
			url := addressServer(t, WithAuthenticator(auth)).URL
			p := newPerson(t, url)
			file := p.docFile(url)
			wantAccepted(t, p.complete(url, "doc", file), file)
			r := httptest.NewRequest(http.MethodPost, "/logout", nil)
			for _, c := range p.cookies {
				r.AddCookie(c)
			}
			w := httptest.NewRecorder()
			(&process{}).endByApp(w, r) // alone, because the handlers of other tests are in thisProcess
			p.cookies = slices.DeleteFunc(w.Result().Cookies(), func(c *http.Cookie) bool { return c.MaxAge < 0 })
			if got := p.complete(url, "doc", file); name == "a user" {
				wantAccepted(t, got, file)
			} else {
				wantRefused(t, got)
			}
		})
	}
}

// listedLogin gives the user of a login cookie from a list on the server. It takes the user of an
// address first.
type listedLogin struct {
	ownLogin
	users *sync.Map
}

func (a listedLogin) Identify(r *http.Request) (string, error) {
	id, err := a.ownLogin.Identify(r)
	if user, ok := a.users.Load(id); ok {
		id, _ = user.(string)
	}
	if id == "away" {
		return "", fmt.Errorf("db: %w", ErrAuthUnavailable)
	}
	return id, err
}

func TestSessionName_OtherUserAtAPage(t *testing.T) {
	serve := func(t *testing.T) (*jarBrowser, *sync.Map) {
		users := &sync.Map{}
		srv, _, h := setupTopicServerH(t, loginController{}, AsState(&loginState{}), `<p>user-{{.User}}</p>`, WithAuthenticator(listedLogin{users: users}))
		(&process{}).add(h.(*liveHandler))
		b := newJarBrowser(srv)
		b.do(t, http.MethodGet, "", "")
		return b, users
	}
	load := func(t *testing.T, b *jarBrowser, query string) {
		root := b.srv.URL
		b.srv.URL += "/" + query
		b.do(t, http.MethodGet, "", "")
		b.srv.URL = root
	}
	t.Run("the user of an address, and a cookie that changes", func(t *testing.T) {
		b, _ := serve(t)
		b.extra = "csrf=1"
		tb := dialTab(t, "ws"+strings.TrimPrefix(b.srv.URL, "http")+"/?user=alice", b.header())
		b.extra = "csrf=2"
		load(t, b, "?user=bob")
		tb.wantOpen(t, "the tab of the other address")
	})
	t.Run("the cookie stays", func(t *testing.T) {
		b, users := serve(t)
		b.extra = "me=cookie"
		users.Store("cookie", "alice")
		tb, _ := b.open(t)
		users.Store("cookie", "bob")
		load(t, b, "")
		tb.wantClosed(t, "the tab of the first user")
	})
	t.Run("no answer about the first user", func(t *testing.T) {
		b, users := serve(t)
		tb := dialTab(t, "ws"+strings.TrimPrefix(b.srv.URL, "http")+"/?user=alice", b.header())
		users.Store("alice", "away")
		load(t, b, "?user=bob")
		tb.wantOpen(t, "a tab whose user nobody knows")
	})
}

// A login that nobody can check is not a wrong login. The page, a click and the WebSocket get 503.
func TestSessionName_NoAnswerOfTheAuthenticator(t *testing.T) {
	cookie := NewCookieAuthenticator("me", func(context.Context, string) (string, error) { return "", fmt.Errorf("db: %w", ErrAuthUnavailable) })
	wrong := NewBasicAuthenticator(func(string, string) (bool, error) { return false, errors.New("wrong password") })
	away := &sync.Map{}
	away.Store("x", "away")
	for name, c := range map[string]struct {
		auth Authenticator
		want int
	}{
		"CookieAuthenticator": {cookie, http.StatusServiceUnavailable},
		"of the app":          {listedLogin{users: away}, http.StatusServiceUnavailable},
		"a wrong password":    {wrong, http.StatusUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			srv, url, _ := setupTopicServerH(t, loginController{}, AsState(&loginState{}), `<p>{{.User}}</p>`, WithAuthenticator(c.auth))
			b := newJarBrowser(srv)
			b.extra = "me=x"
			if c.auth == Authenticator(wrong) {
				b.basic = "Basic " + base64.StdEncoding.EncodeToString([]byte("a:b"))
			}
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				if res, _ := b.do(t, method, "", "lvt-action=set"); res.StatusCode != c.want {
					t.Errorf("%s: %d", method, res.StatusCode)
				}
			}
			header := b.header()
			ws, res, err := websocket.DefaultDialer.Dial(url, header)
			if err == nil {
				_ = ws.Close()
				t.Fatal("the WebSocket opens")
			}
			if res == nil || res.StatusCode != c.want {
				t.Errorf("the WebSocket: %v %v", err, res)
			}
		})
	}
}

// The app removed the login before it called the hook, so its Authenticator gives the group of the
// guests. If an open tab knows the group of the user, the fields of the guests stay.
func TestSessionName_HookAfterTheLogin(t *testing.T) {
	for _, hasTab := range []bool{true, false} {
		b, h := ownLoginServer(t, ownLogin{})
		store := coreStore{h.config.SessionStore}
		stored := func(group string) bool {
			data, _, _ := h.config.SessionStore.Get(t.Context(), store.session(group), pageID("test", "", "/"))
			return bytes.Contains(data, []byte("NOTE"))
		}
		guest := newJarBrowser(b.srv)
		guest.do(t, http.MethodPost, "", "lvt-action=set&note=NOTE")
		b.extra = "me=alice"
		b.do(t, http.MethodPost, "", "lvt-action=set&note=NOTE")
		if hasTab {
			b.open(t)
		}
		if !stored("group-") || !stored("group-alice") {
			t.Fatal("nothing is stored")
		}
		b.extra = ""
		r := httptest.NewRequest(http.MethodPost, "/logout", nil)
		r.Header = b.header()
		h.process.endByApp(httptest.NewRecorder(), r)
		if stored("group-") != hasTab || stored("group-alice") == hasTab {
			t.Errorf("with a tab %v: the guests have fields: %v, alice has: %v", hasTab, stored("group-"), stored("group-alice"))
		}
	}
}

// A browser without the cookies of core still gets the error of a form without JavaScript.
func TestSessionName_ErrorWithoutTheCookie(t *testing.T) {
	for name, c := range map[string]struct {
		auth   Authenticator
		header http.Header
	}{
		"a user":                        {alice{"a"}, http.Header{}},
		"a guest in a group of the app": {headerGroupAuth{}, http.Header{"X-Group": {"g9"}}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newEndServer(t, nil, WithAuthenticator(c.auth))
			req, _ := http.NewRequest(http.MethodPost, s.URL+"/", strings.NewReader("lvt-action=fail"))
			req.Header = c.header.Clone()
			req.Header.Set("Accept", "text/html")
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			res, err := http.DefaultTransport.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			_ = res.Body.Close()
			ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(s.URL, "http")+"/?"+pageParam+"="+nameInHTML(string(body)), c.header)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ws.Close() }()
			_, first, err := ws.ReadMessage()
			if want := "PRIVATE message"; err != nil || !strings.Contains(string(body), want) || !strings.Contains(string(first), want) {
				t.Errorf("%v: the page %s\nthe WebSocket %s", err, body, first)
			}
		})
	}
}
