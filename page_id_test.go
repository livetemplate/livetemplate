package livetemplate

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
)

// loadFields is loadPage for a WebSocket of the session g1 whose address is the page.
func (h *liveHandler) loadFields(ctx context.Context, urlPath string) (any, knownFields, bool, error) {
	return h.loadPage(ctx, "g1", pageID(h.config.Template.name, "", urlPath), "", readByLive)
}

// browserPage is a page in a browser with a client that knows the page tokens.
type browserPage struct {
	srv     *httptest.Server
	path    string
	group   string
	token   string
	cookie  string
	browser *testBrowser // see browserIn
	text    string       // of the first page, for example "saved-1 note-x tags-0 text-"
}

var pageNameInHTML = regexp.MustCompile(`<div data-lvt-id="[^"]*"[^>]* data-lvt-page="([^"]*)"`)

func nameInHTML(html string) string {
	if found := pageNameInHTML.FindStringSubmatch(html); found != nil {
		return found[1]
	}
	return ""
}

func loadPageOf(t *testing.T, srv *httptest.Server, path, group string) *browserPage {
	t.Helper()
	p := &browserPage{srv: srv, path: path, group: group}
	_, html := p.do(t, http.MethodGet, path, nil, http.Header{"Accept": {"text/html"}})
	p.token = nameInHTML(html)
	_, text, _ := strings.Cut(html, "<p>")
	p.text, _, _ = strings.Cut(text, "</p>")
	return p
}

// do sends a request as the client does, but the caller gives the token.
func (p *browserPage) do(t *testing.T, method, address string, body io.Reader, header http.Header) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, p.srv.URL+address, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header = header.Clone()
	req.Header.Set("X-Group", p.group)
	browser := p.browserIn(t)
	browser.send(req.Header)
	client := *cmp.Or(p.srv.Client(), http.DefaultClient)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		t.Error(err)
		return nil, ""
	}
	defer func() { _ = res.Body.Close() }()
	browser.take(res)
	data, _ := io.ReadAll(res.Body)
	return res, string(data)
}

// testBrowser keeps the cookie of the session. Each group of a test is one browser.
type testBrowser struct {
	mu     sync.Mutex
	cookie string
}

var testBrowsers sync.Map

func browserOf(t *testing.T, group string) *testBrowser {
	b, had := testBrowsers.LoadOrStore([2]string{t.Name(), group}, &testBrowser{})
	if !had {
		t.Cleanup(func() { testBrowsers.Delete([2]string{t.Name(), group}) })
	}
	return b.(*testBrowser)
}

// browserIn stays the same for a page, also in a subtest.
func (p *browserPage) browserIn(t *testing.T) *testBrowser {
	if p.browser == nil {
		p.browser = browserOf(t, p.group)
	}
	return p.browser
}

func (b *testBrowser) send(header http.Header) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cookie != "" && !strings.Contains(header.Get("Cookie"), plainSessionCookie) {
		header.Set("Cookie", strings.TrimPrefix(header.Get("Cookie")+"; "+b.cookie, "; "))
	}
}

func (b *testBrowser) take(res *http.Response) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range res.Cookies() {
		if c.Name == plainSessionCookie {
			b.cookie = c.Name + "=" + c.Value
		}
	}
}

// post sends an action over HTTP, without a WebSocket.
func (p *browserPage) post(t *testing.T, address, action, name, value string) string {
	t.Helper()
	res, body := p.do(t, http.MethodPost, address, strings.NewReader(url.Values{"lvt-action": {action}, name: {value}}.Encode()), http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"application/json"}, pageHeader: {p.token},
	})
	if res == nil || res.StatusCode != http.StatusOK {
		t.Errorf("%s at %s: %v %s", action, address, res, body)
	}
	if res != nil && res.Header.Get(pageHeader) != "" {
		p.token = res.Header.Get(pageHeader)
	}
	p.renamed(body)
	return body
}

// unstamped is the name of the page alone.
func unstamped(token string) string { return parsePageToken(token, "test", "").name }

// renamed takes the new name of the page from an answer, as the client does.
func (p *browserPage) renamed(body string) {
	var message struct{ Page string }
	if json.Unmarshal([]byte(body), &message) == nil && message.Page != "" {
		p.token = message.Page
	}
}

func (p *browserPage) connect(t *testing.T, address string) *tab {
	t.Helper()
	sep := "?"
	if strings.Contains(address, "?") {
		sep = "&"
	}
	header := http.Header{"X-Group": {p.group}}
	if p.cookie != "" {
		header.Set("Cookie", p.cookie)
	}
	p.browserIn(t).send(header)
	tb := dialTab(t, "ws"+strings.TrimPrefix(p.srv.URL, "http")+address+sep+pageParam+"="+p.token, header)
	if token, ok := tb.first["page"].(string); ok {
		p.token = token
	}
	tb.page = p
	return tb
}

// seenRequests keeps what the code of the app sees of each request.
type seenRequests struct {
	mu   sync.Mutex
	seen []string
}

func (s *seenRequests) add(who string, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, fmt.Sprintf("%s uri=%s url=%s header=%s%s", who, r.RequestURI, r.URL, r.Header.Get(pageHeader), r.Header.Get(numberHeader)))
}

func (s *seenRequests) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := s.seen
	s.seen = nil
	return seen
}

type seeingAuth struct {
	headerGroupAuth
	*seenRequests
}

func (a seeingAuth) Identify(r *http.Request) (string, error) {
	a.add("auth", r)
	return "", nil
}

type tokenState struct{ Q string }

type tokenController struct{ *seenRequests }

func (c tokenController) Mount(s tokenState, ctx *Context) (tokenState, error) {
	c.add("mount "+ctx.GetString(pageParam), ctx.ConnectRequest())
	s.Q = ctx.GetString("q")
	return s, nil
}

func (tokenController) Act(s tokenState, _ *Context) (tokenState, error) { return s, nil }

func (tokenController) Refuse(s tokenState, _ *Context) (tokenState, error) {
	return s, FieldError{Field: "q", Message: "wrong"}
}

func (tokenController) Go(s tokenState, ctx *Context) (tokenState, error) {
	return s, ctx.Redirect("/b", http.StatusSeeOther)
}

func TestPageToken(t *testing.T) {
	seen := &seenRequests{}
	srv, _ := setupTopicServer(t, tokenController{seen}, AsState(&tokenState{}), `<p>q-{{.Q}}</p>`,
		WithAuthenticator(seeingAuth{seenRequests: seen}))
	t.Cleanup(srv.Close)
	isClean := func(what string, uris ...string) {
		t.Helper()
		got := seen.take()
		if len(got) == 0 {
			t.Errorf("%s: the app saw no request", what)
		}
		for _, s := range got {
			if strings.Contains(s, "lvt-page") || !strings.HasSuffix(s, "header=") {
				t.Errorf("%s: the app sees %s", what, s)
			}
			for _, uri := range uris {
				if !strings.Contains(s, "uri="+uri+" url="+uri+" ") {
					t.Errorf("%s: the app sees %s, want the address %s", what, s, uri)
				}
			}
		}
	}

	loadPageOf(t, srv, "/a", "g1") // the browser gets its session
	page := loadPageOf(t, srv, "/a", "g1")
	name := page.token
	if unstamped(name) != pageID("test", "", "/a") || name[pageIDSize] != '!' {
		t.Fatalf("the page has the name %q", name)
	}
	seen.take()

	// The parameters of the app stay as they are, also those that Go would write differently.
	asJSON := http.Header{"Accept": {"application/json"}}
	const query = "/a?q=a%2Fb&q=c&x=1+2&;=&lvt-pages=1"
	for _, address := range []string{
		query + "&lvt-page=" + name, "/a?lvt-page=" + name + "&" + strings.TrimPrefix(query, "/a?"),
		"/a?lvt-page=old&q=a%2Fb&q=c&lvt-page=" + name + "&x=1+2&;=&lvt-pages=1",
	} {
		_, body := page.do(t, http.MethodGet, address, nil, asJSON)
		if !regexp.MustCompile(`"page":"` + name + `\.[A-Za-z0-9_-]{22}"`).MatchString(body) {
			t.Errorf("GET %s: no name and id in %s", address, body)
		}
		for _, s := range seen.take() {
			if !strings.Contains(s, "uri="+query+" ") || !strings.Contains(s, "url="+query+" ") {
				t.Errorf("GET %s: the app sees %s", address, s)
			}
		}
	}
	page.do(t, http.MethodGet, "/a?lvt-page="+name, nil, asJSON)
	isClean("GET with no other parameter", "/a")

	ws := page.connect(t, "/ws?q=1")
	isClean("WebSocket", "/ws?q=1")
	first := page.token
	if !strings.HasPrefix(first, name+".") || len(first) != len(name)+1+pageRandomSize {
		t.Errorf("the first message has the page %q", first)
	}
	assertTreeContains(t, ws.first, "1", "the parameter of the app")
	if page.connect(t, "/ws"); page.token != first {
		t.Errorf("the page connects again with %q and gets %q", first, page.token)
	}
	if other := loadPageOf(t, srv, "/a", "g1"); other.connect(t, "/ws") == nil || other.token == first {
		t.Errorf("two pages have the token %q", first)
	}
	seen.take()
	ws.send(t, "act", nil)
	if update := ws.next(t, "act"); update["page"] != nil {
		t.Errorf("a later message has the page too: %v", update)
	}

	page.post(t, "/a", "act", "", "")
	isClean("POST", "/a")
	// A browser follows a redirect with the same headers. The new page is not the old one.
	res, _ := page.do(t, http.MethodPost, "/a", strings.NewReader("lvt-action=go"), http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"}, pageHeader: {first}, numberHeader: {"3"}})
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("status %d, want a redirect", res.StatusCode)
	}
	seen.take()
	_, html := page.do(t, http.MethodGet, res.Header.Get("Location"), nil, http.Header{"Accept": {"text/html"}, pageHeader: {first}, numberHeader: {"3"}})
	if got := nameInHTML(html); unstamped(got) != pageID("test", "", "/b") {
		t.Errorf("the page after the redirect has the name %q", got)
	}
	isClean("GET after a redirect", "/b")
	// The answer to a form with an error is a page too.
	_, html = page.do(t, http.MethodPost, "/a", strings.NewReader("lvt-action=refuse"), http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}})
	if got := nameInHTML(html); unstamped(got) != unstamped(name) {
		t.Errorf("the answer to a form has the name %q", got)
	}

	if tb := openTab(t, srv, "/ws", "g1"); tb.first["page"] != nil {
		t.Errorf("a client without a name gets the page %v", tb.first["page"])
	}
	if _, body := page.do(t, http.MethodGet, "/a", nil, asJSON); strings.Contains(body, `"page"`) {
		t.Errorf("a client without a name gets %s", body)
	}
	id := first[len(name):]
	for _, bad := range []string{name + "x", name + strings.Repeat("a", 5000), name + "%00"} {
		(&browserPage{srv: srv, group: "g1", path: "/ws", token: bad}).wantRefused(t) // a wrong stamp
	}
	for _, bad := range []string{"", "x", name[1:], name[:29] + "%2B",
		pageID("other", "", "/a"), pageID("other", "", "/a") + id, "." + name} {
		seen.take()
		if tb := openTab(t, srv, "/ws?lvt-page="+bad, "g1"); tb.first["page"] != nil {
			t.Errorf("the name %.40q counts: %v", bad, tb.first["page"])
		}
		isClean("a wrong name", "/ws")
	}
	for _, bad := range []string{".", ".x", id + "x", id[:22] + "+"} {
		tb := openTab(t, srv, "/ws?lvt-page="+name+url.QueryEscape(bad), "g1")
		if got, _ := tb.first["page"].(string); !strings.HasPrefix(got, name+".") || got == name+bad || len(got) != len(first) {
			t.Errorf("the id %q gives the page %q", bad, got)
		}
	}
}

// pageServers gives a server of one handler for each way to mount it. path is where the
// browser finds the handler.
func pageServers(t *testing.T, test func(t *testing.T, srv *httptest.Server, path string, store SessionStore)) {
	for _, prefix := range []string{"", "/app"} {
		t.Run("prefix "+prefix, func(t *testing.T) {
			withEachStore(t, func(t *testing.T, store SessionStore) {
				h := Must(New("test", WithParseText(storedTemplate), WithAuthenticator(headerGroupAuth{}), WithSessionStore(store))).
					Handle(storedController{store: store}, AsState(&storedState{Saved: 10}))
				srv := httptest.NewServer(http.StripPrefix(prefix, h))
				t.Cleanup(srv.Close)
				test(t, srv, prefix, store)
			})
		})
	}
}

func TestPageName_FixedAddress(t *testing.T) {
	pageServers(t, func(t *testing.T, srv *httptest.Server, at string, _ SessionStore) {
		// The address of the WebSocket is a page too, and it is the newest one.
		for i, ws := range []string{"/ws", "/b", "/"} {
			group := fmt.Sprint("g", i)
			a := loadPageOf(t, srv, at+"/a", group)
			a.post(t, at+"/a", "save", "n", "1")
			b := loadPageOf(t, srv, at+"/b", group)
			b.post(t, at+"/b", "save", "n", "2")
			loadPageOf(t, srv, at+"/", group)

			first := a.connect(t, at+ws)
			assertTreeContains(t, first.first, "1", "the WebSocket of /a at "+ws)
			first.do(t, "setNote", "note", "live")
			b.post(t, at+"/", "setNote", "note", "post")
			wantPage(t, keptAt(t, srv, at, "/a", group), "saved-1 note-live tags-0 text-")
			wantPage(t, keptAt(t, srv, at, "/b", group), "saved-2 note-post tags-0 text-")
			wantPage(t, keptAt(t, srv, at, "/", group), "saved-10 note- tags-0 text-")
			again := a.connect(t, at+ws)
			assertTreeContains(t, again.first, "live", "the next WebSocket of /a")
		}
	})
}

// A new instance of the app has no page in its memory, but an open tab knows its name.
func TestPageName_BeforeFirstPageLoad(t *testing.T) {
	pageServers(t, func(t *testing.T, srv *httptest.Server, at string, store SessionStore) {
		for _, old := range []bool{false, true} {
			group := fmt.Sprint("g", old)
			if old { // the form of Redis before core knew pages
				inRedis, ok := store.(*RedisSessionStore)
				if !ok {
					break
				}
				releasedWriteTo(t, inRedis, group, `{"Saved":3,"note":"old","Tags":null}`)
			}
			a := &browserPage{srv: srv, group: group, token: pageID("test", at, "/a")}
			ws := a.connect(t, at+"/ws")
			want := "saved-10 note-new tags-0 text-"
			if old {
				assertTreeContains(t, ws.first, "old", "the WebSocket")
				want = "saved-3 note-new tags-0 text-"
			}
			ws.do(t, "setNote", "note", "new")
			b := loadPageOf(t, srv, at+"/b", group)
			b.post(t, at+"/b", "setNote", "note", "b")
			wantPage(t, loadPageOf(t, srv, at+"/a", group).text, want)
		}
	})
}

func TestPageName_Sync(t *testing.T) {
	t.Parallel()
	srv := newTabSyncServer(t, &tabSyncController{})
	a, b, other := loadPageOf(t, srv, "/a", "g1"), loadPageOf(t, srv, "/a", "g1"), loadPageOf(t, srv, "/b", "g1")
	tabA, tabB, tabOther := a.connect(t, "/ws"), b.connect(t, "/ws"), other.connect(t, "/ws")
	tabA.do(t, "increment", "", nil)
	assertTreeContains(t, tabB.next(t, "the sync"), "count-1", "the other tab of the page")
	tabOther.expectNothing(t, "a tab of a different page")

	c := loadPageOf(t, srv, "/a", "g1")
	c.post(t, "/any", "increment", "", "")
	assertTreeContains(t, tabA.next(t, "the sync after a POST"), "count-2", "the first tab")
	assertTreeContains(t, tabB.next(t, "the sync after a POST"), "count-2", "the other tab")
	tabOther.expectNothing(t, "a tab of a different page")
}

func (storedController) Refuse(s storedState, _ *Context) (storedState, error) {
	return s, errors.New("wrong")
}

func TestPageName_FormWithoutJavaScript(t *testing.T) {
	pageServers(t, func(t *testing.T, srv *httptest.Server, at string, _ SessionStore) {
		post := func(referer, action, name, value string) string {
			t.Helper()
			p := &browserPage{srv: srv, group: "g1"}
			_, html := p.do(t, http.MethodPost, at+"/", strings.NewReader(url.Values{"lvt-action": {action}, name: {value}}.Encode()), http.Header{
				"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}, "Referer": {referer},
			})
			return html
		}
		loadPageOf(t, srv, at+"/", "g1")
		loadPageOf(t, srv, at+"/edit", "g1")
		loadPageOf(t, srv, at+"/last", "g1")
		post(srv.URL+at+"/edit?x=1", "save", "n", "5")
		html := post(srv.URL+at+"/edit", "refuse", "", "")
		if !strings.Contains(html, "saved-5 ") {
			t.Errorf("the answer has other fields: %s", html)
		}
		if got := nameInHTML(html); unstamped(got) != pageID("test", at, "/edit") {
			t.Errorf("the answer has the name %q", got)
		}
		wantPage(t, loadPageOf(t, srv, at+"/edit", "g1").text, "saved-5 note- tags-0 text-")
		wantPage(t, loadPageOf(t, srv, at+"/", "g1").text, "saved-10 note- tags-0 text-")

		for i, referer := range []string{"", "http://other.example" + at + "/edit", srv.URL + at + "/unknown", srv.URL + "/x/edit", "%"} {
			post(referer, "setNote", "note", fmt.Sprint("n", i))
			wantPage(t, loadPageOf(t, srv, at+"/", "g1").text, fmt.Sprintf("saved-10 note-n%d tags-0 text-", i))
		}
		wantPage(t, keptAt(t, srv, at, "/edit", "g1"), "saved-5 note- tags-0 text-")
		wantPage(t, keptAt(t, srv, at, "/unknown", "g1"), "saved-10 note- tags-0 text-")
	})
}

// A POST with a name uses this page, also if the store does not have its fields any more. A
// form without JavaScript uses the page in the Referer only if the browser loaded it.
func TestPageName_NoFieldsOfAnotherPage(t *testing.T) {
	pageServers(t, func(t *testing.T, srv *httptest.Server, at string, _ SessionStore) {
		early := &browserPage{srv: srv, group: "g1"}
		early.post(t, at+"/early", "save", "n", "7") // no page load made this page

		a := loadPageOf(t, srv, at+"/a", "g1")
		a.post(t, at+"/a", "save", "n", "1")
		gone := &browserPage{srv: srv, group: "g1", token: pageID("test", at, "/gone")}
		gone.post(t, at+"/any", "setNote", "note", "x")
		wantPage(t, keptAt(t, srv, at, "/gone", "g1"), "saved-10 note-x tags-0 text-")
		wantPage(t, keptAt(t, srv, at, "/a", "g1"), "saved-1 note- tags-0 text-")

		early.do(t, http.MethodPost, at+"/a", strings.NewReader("lvt-action=setNote&note=form"), http.Header{
			"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}, "Referer": {srv.URL + at + "/early"},
		})
		wantPage(t, keptAt(t, srv, at, "/a", "g1"), "saved-1 note-form tags-0 text-")

		// Without a Referer, it uses the page that the browser opened last. The answer names it.
		_, html := early.do(t, http.MethodPost, at+"/form", strings.NewReader("lvt-action=refuse"), http.Header{
			"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"},
		})
		if got := nameInHTML(html); unstamped(got) != pageID("test", at, "/a") || !strings.Contains(html, "saved-1 ") {
			t.Errorf("the answer has the name %q: %s", got, html)
		}
	})
}

// A form without JavaScript can have a different address than its page. The open tabs of the
// page follow it.
func TestPageName_SyncAfterAForm(t *testing.T) {
	srv := newTabSyncServer(t, &tabSyncController{})
	page := loadPageOf(t, srv, "/a", "g1")
	tab := page.connect(t, "/ws")
	page.do(t, http.MethodPost, "/any", strings.NewReader("lvt-action=increment"), http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}, "Referer": {srv.URL + "/a"},
	})
	assertTreeContains(t, tab.next(t, "the sync after a form"), "count-1", "the tab")
}

// Two handlers with one template name, one store and one session, behind different prefixes.
func TestPageName_StripPrefix(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		mux := http.NewServeMux()
		add := func(name, prefix string) {
			h := Must(New(name, WithParseText(storedTemplate), WithAuthenticator(headerGroupAuth{}), WithSessionStore(store))).
				Handle(storedController{store: store}, AsState(&storedState{}))
			mux.Handle(prefix+"/", http.StripPrefix(prefix, h))
		}
		add("app", "/a")
		add("app", "/b")
		add("app", "/x/y")
		add("app/x", "/y")
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)

		for _, from := range []string{"/a", "/x/y"} {
			group := "g" + from
			page := loadPageOf(t, srv, from+"/", group)
			page.post(t, from+"/", "setNote", "note", "secret")
			wantPage(t, loadPageOf(t, srv, from+"/", group).text, "saved-0 note-secret tags-0 text-")
			for _, to := range []string{"/b", "/y"} {
				if text := loadPageOf(t, srv, to+"/", group).text; strings.Contains(text, "secret") {
					t.Errorf("%s shows the fields of %s by its address: %s", to, from, text)
				}
				stranger := &browserPage{srv: srv, group: group, token: page.token}
				if text := fmt.Sprint(stranger.connect(t, to+"/").first); strings.Contains(text, "secret") {
					t.Errorf("%s shows the fields of %s by its page name: %s", to, from, text)
				}
				if text := fmt.Sprint(openTab(t, srv, to+"/ws", group).first); strings.Contains(text, "secret") {
					t.Errorf("%s shows the fields of %s without a name: %s", to, from, text)
				}
				_, html := stranger.do(t, http.MethodPost, to+"/", strings.NewReader("lvt-action=refuse"), http.Header{
					"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}, "Referer": {srv.URL + from + "/"},
				})
				if !strings.Contains(html, "note-") || strings.Contains(html, "secret") {
					t.Errorf("%s shows the fields of %s by the Referer: %s", to, from, html)
				}
			}
		}
	})
}

// Two pages behind a prefix have their WebSockets at one address outside of it.
func TestPageName_FixedAddressOutside(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		server := func() *httptest.Server {
			h := Must(New("app", WithParseText(storedTemplate), WithAuthenticator(headerGroupAuth{}), WithSessionStore(store))).
				Handle(storedController{store: store}, AsState(&storedState{}))
			mux := http.NewServeMux()
			mux.Handle("/app/", http.StripPrefix("/app", h))
			mux.Handle("/ws", h)
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			return srv
		}
		one := server()
		for i, other := range []*httptest.Server{one, server()} {
			group := fmt.Sprint("g", i)
			a, b := loadPageOf(t, one, "/app/a", group), loadPageOf(t, one, "/app/b", group)
			a.post(t, "/app/a", "setNote", "note", "of-a")
			b.post(t, "/app/b", "setNote", "note", "of-b")
			a.srv, b.srv = other, other
			tabA, tabB := a.connect(t, "/ws"), b.connect(t, "/ws")
			assertTreeContains(t, tabA.first, "of-a", "the WebSocket of /app/a")
			assertTreeContains(t, tabB.first, "of-b", "the WebSocket of /app/b")
			tabA.do(t, "setNote", "note", "live-a")
			tabB.do(t, "setNote", "note", "live-b")
			wantPage(t, loadPageOf(t, one, "/app/a", group).text, "saved-0 note-live-a tags-0 text-")
			wantPage(t, loadPageOf(t, one, "/app/b", group).text, "saved-0 note-live-b tags-0 text-")
		}
	})
}

// wantGone sends a request that core must refuse, because the session of the page is over.
func (p *browserPage) wantGone(t *testing.T, method, action string) {
	t.Helper()
	res, body := p.do(t, method, p.path, strings.NewReader("note=PRIVATE&lvt-action="+action), http.Header{
		"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"application/json"}, pageHeader: {p.token},
	})
	if res == nil || res.StatusCode != http.StatusGone || res.Header.Get(endedHeader) == "" || strings.Contains(body, "PRIVATE") {
		t.Errorf("%s of an old page: %v %s", method, res, body)
	}
}

// wantRefused connects as a page does whose session ended in the meantime. Then the page
// forgets all that it has, as the client does.
func (p *browserPage) wantRefused(t *testing.T) {
	t.Helper()
	header := http.Header{"X-Group": {p.group}}
	p.browserIn(t).send(header)
	ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(p.srv.URL, "http")+p.path+"?"+pageParam+"="+p.token, header)
	if err != nil {
		t.Fatal(err)
	}
	p.browserIn(t).take(res)
	defer func() { _ = ws.Close() }()
	if _, text, err := ws.ReadMessage(); !websocket.IsCloseError(err, WSCloseSessionEnded) {
		t.Errorf("an old page connects and gets %s %v", text, err)
	}
	p.token = unstamped(p.token)
}
