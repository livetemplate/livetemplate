package livetemplate

import (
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
)

// loadFields is loadPage for a request of the session g1 whose address is the page.
func (h *liveHandler) loadFields(ctx context.Context, urlPath string, by storeReader) (any, knownFields, bool, error) {
	return h.loadPage(ctx, "g1", pageID(h.config.Template.name, urlPath), "", by)
}

// browserPage is a page in a browser with a client that knows the page tokens.
type browserPage struct {
	srv   *httptest.Server
	path  string
	group string
	token string
	text  string // of the first page, for example "saved-1 note-x tags-0 text-"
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
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Error(err)
		return nil, ""
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(res.Body)
	return res, string(data)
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
	return body
}

func (p *browserPage) connect(t *testing.T, address string) *tab {
	t.Helper()
	sep := "?"
	if strings.Contains(address, "?") {
		sep = "&"
	}
	tb := openTab(t, p.srv, address+sep+pageParam+"="+p.token, p.group)
	if token, ok := tb.first["page"].(string); ok {
		p.token = token
	}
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

	page := loadPageOf(t, srv, "/a", "g1")
	name := page.token
	if name != pageID("test", "/a") {
		t.Fatalf("the page has the name %q", name)
	}
	seen.take()

	// The parameters of the app stay as they are, also those that Go would write differently.
	asJSON := http.Header{"Accept": {"application/json"}}
	const query = "/a?q=a%2Fb&q=c&x=1+2&;=&lvt-pages=1"
	for _, address := range []string{
		query + "&lvt-page=" + name, "/a?lvt-page=" + name + "&" + strings.TrimPrefix(query, "/a?"),
		"/a?q=a%2Fb&lvt-page=" + name + "&q=c&x=1+2&;=&lvt-pages=1&lvt-page=again",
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
	if got := nameInHTML(html); got != pageID("test", "/b") {
		t.Errorf("the page after the redirect has the name %q", got)
	}
	isClean("GET after a redirect", "/b")
	// The answer to a form with an error is a page too.
	_, html = page.do(t, http.MethodPost, "/a", strings.NewReader("lvt-action=refuse"), http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}})
	if got := nameInHTML(html); got != name {
		t.Errorf("the answer to a form has the name %q", got)
	}

	if tb := openTab(t, srv, "/ws", "g1"); tb.first["page"] != nil {
		t.Errorf("a client without a name gets the page %v", tb.first["page"])
	}
	if _, body := page.do(t, http.MethodGet, "/a", nil, asJSON); strings.Contains(body, `"page"`) {
		t.Errorf("a client without a name gets %s", body)
	}
	id := first[len(name):]
	for _, bad := range []string{"", "x", name[1:], name + "x", name + strings.Repeat("a", 5000), name[:29] + "%2B", name + "%00",
		pageID("other", "/a"), pageID("other", "/a") + id, "." + name} {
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
			wantPage(t, loadPageOf(t, srv, at+"/a", group).text, "saved-1 note-live tags-0 text-")
			wantPage(t, loadPageOf(t, srv, at+"/b", group).text, "saved-2 note-post tags-0 text-")
			wantPage(t, loadPageOf(t, srv, at+"/", group).text, "saved-10 note- tags-0 text-")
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
			if old { // the form of the store before core knew pages
				if err := store.Set(t.Context(), group, []byte(`{"Saved":3,"note":"old","Tags":null}`)); err != nil {
					t.Fatal(err)
				}
			}
			a := &browserPage{srv: srv, group: group, token: pageID("test", "/a")}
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
		if got := nameInHTML(html); got != pageID("test", "/edit") {
			t.Errorf("the answer has the name %q", got)
		}
		wantPage(t, loadPageOf(t, srv, at+"/edit", "g1").text, "saved-5 note- tags-0 text-")
		wantPage(t, loadPageOf(t, srv, at+"/", "g1").text, "saved-10 note- tags-0 text-")

		for i, referer := range []string{"", "http://other.example" + at + "/edit", srv.URL + at + "/unknown", srv.URL + "/x/edit", "%"} {
			post(referer, "setNote", "note", fmt.Sprint("n", i))
			wantPage(t, loadPageOf(t, srv, at+"/", "g1").text, fmt.Sprintf("saved-10 note-n%d tags-0 text-", i))
		}
		wantPage(t, loadPageOf(t, srv, at+"/edit", "g1").text, "saved-5 note- tags-0 text-")
		wantPage(t, loadPageOf(t, srv, at+"/unknown", "g1").text, "saved-10 note- tags-0 text-")
	})
}

type kindState struct {
	Saved string `lvt:"persist"`
	Kind  string
}

type kindController struct{}

func (kindController) Mount(s kindState, ctx *Context) (kindState, error) {
	s.Kind = fmt.Sprint("kind-", ctx.IsInitialMount(), ctx.IsNewConnect(), ctx.IsReconnect())
	if ctx.IsHTTP() {
		return s, ctx.SetCookie(&http.Cookie{Name: "kind", Value: "x"})
	}
	return s, nil
}

func (kindController) Save(s kindState, ctx *Context) (kindState, error) {
	s.Saved = ctx.GetString("n")
	return s, nil
}

// The kind comes from what the browser knows, and not from what the store has.
func TestPageToken_ConnectKind(t *testing.T) {
	const initial, newConnect, reconnect = "kind-true false false", "kind-false true false", "kind-false false true"
	srv, _ := setupTopicServer(t, kindController{}, AsState(&kindState{}), `<p>{{.Kind}}</p>`, WithAuthenticator(headerGroupAuth{}))
	t.Cleanup(srv.Close)
	firstTree := func(p *browserPage) string {
		t.Helper()
		address := "/a"
		if p.token != "" {
			address += "?lvt-page=" + p.token
		}
		res, body := p.do(t, http.MethodGet, address, nil, http.Header{"Accept": {"application/json"}})
		if len(res.Cookies()) == 0 {
			t.Error("Mount cannot set a cookie in the request for the first tree")
		}
		var update struct{ Page string }
		if err := json.Unmarshal([]byte(body), &update); err != nil {
			t.Fatal(err)
		}
		if update.Page != "" {
			p.token = update.Page
		}
		return body
	}
	want := func(what, got, kind string) {
		t.Helper()
		if !strings.Contains(got, kind) {
			t.Errorf("%s: got %s, want %s", what, got, kind)
		}
	}
	for _, stored := range []bool{false, true} {
		what := fmt.Sprintf("stored %v, ", stored)
		if stored {
			loadPageOf(t, srv, "/a", "g1").post(t, "/a", "save", "n", "1")
		}
		p := loadPageOf(t, srv, "/a", "g1")
		want(what+"page load", p.text, initial)
		want(what+"first WebSocket", fmt.Sprint(p.connect(t, "/ws").first), newConnect)
		want(what+"second WebSocket", fmt.Sprint(p.connect(t, "/ws").first), reconnect)
		want(what+"first tree after a WebSocket", firstTree(p), reconnect)

		p = loadPageOf(t, srv, "/a", "g1")
		want(what+"first tree", firstTree(p), newConnect)
		want(what+"WebSocket after the first tree", fmt.Sprint(p.connect(t, "/ws").first), reconnect)

		old := &browserPage{srv: srv, group: "g1"}
		want(what+"first tree without a name", firstTree(old), initial)
		want(what+"WebSocket without a name", fmt.Sprint(openTab(t, srv, "/a", "g1").first), reconnect) // the page load stored its fields
	}
}
