package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
)

type outState struct {
	Note  string `lvt:"persist"`
	Slow  string
	Heard string
}

// outController has a sign-out page at /out, which calls EndSession in one of the ways of an app.
type outController struct {
	how       string // each Mount, first Mount, OnConnect, or nobody signed in
	set       string // of Reads and Changed
	blocked   atomic.Bool
	works     atomic.Bool  // the sign-out page has slow work
	mounts    atomic.Int32 // of the sign-out page
	runs      atomic.Int32 // of each page
	entered   chan struct{}
	release   chan struct{}
	triggered chan error
}

func (c *outController) Mount(s outState, ctx *Context) (outState, error) {
	c.runs.Add(1)
	isOut := ctx.ConnectRequest().URL.Path == "/out"
	if !isOut { // each new page wakes the sign-out page
		Changed(ctx, c.set)
	}
	Reads(ctx, c.set)
	if isOut {
		c.mounts.Add(1)
		if c.works.Load() {
			Async(ctx, func(work context.Context) (string, error) {
				select {
				case <-work.Done():
					return "stopped", nil
				case <-c.release:
					return "done", nil
				}
			}, func(s outState, result string, _ error) (outState, error) {
				s.Slow = result
				return s, nil
			})
		}
	}
	ends := false
	switch c.how {
	case "each Mount":
		ends = isOut
	case "first Mount":
		ends = isOut && ctx.IsInitialMount()
	case "nobody signed in":
		ends = true
	}
	if ends || isOut && c.blocked.Load() {
		return outState{}, ctx.EndSession()
	}
	return s, ctx.Subscribe(ctx.SelfTopic())
}

func (c *outController) OnConnect(s outState, ctx *Context) (outState, error) {
	if c.how == "OnConnect" && ctx.ConnectRequest().URL.Path == "/out" {
		return outState{}, ctx.EndSession()
	}
	return s, nil
}

func (c *outController) Set(s outState, ctx *Context) (outState, error) {
	s.Note = ctx.GetString("note")
	return s, nil
}

func (c *outController) Change(s outState, ctx *Context) (outState, error) {
	Changed(ctx, c.set)
	return s, nil
}

func (c *outController) Slow(s outState, ctx *Context) (outState, error) {
	session := ctx.Session()
	c.entered <- struct{}{}
	<-c.release
	c.triggered <- session.TriggerAction("hear", map[string]any{"w": "late-trigger"})
	return s, ctx.Publish(ctx.SelfTopic(), "Hear", map[string]any{"w": "late-publish"})
}

func (c *outController) Hear(s outState, ctx *Context) (outState, error) {
	s.Heard = ctx.GetString("w")
	return s, nil
}

func (c *outController) GoOut(s outState, ctx *Context) (outState, error) {
	ctx.SetFlash("ok", "signed out")
	return s, ctx.Redirect("/out", http.StatusSeeOther)
}

type outServer struct {
	*httptest.Server
	c *outController
	h *liveHandler
}

// outServers gives one server, or two with one Redis.
func outServers(t *testing.T, how string, count int, opts ...Option) (servers []outServer) {
	t.Helper()
	c := &outController{how: how, set: t.Name(), entered: make(chan struct{}, 1), release: make(chan struct{}), triggered: make(chan error, 1)}
	_, mr := newRedisStore(t)
	for i := range count {
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		srv, _, h := setupTopicServerH(t, c, AsState(&outState{}), `<p>note-{{.Note}} slow-{{.Slow}} heard-{{.Heard}} flash-{{.lvt.Flash "ok"}}</p>`,
			append([]Option{WithAuthenticator(headerGroupAuth{}), WithSessionStore(redisStoreWith(t, client)), WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client))}, opts...)...)
		(&process{name: fmt.Sprint("server ", i)}).add(h.(*liveHandler))
		servers = append(servers, outServer{srv, c, h.(*liveHandler)})
	}
	return servers
}

// window is a tab of a browser that does what the client does after each close code.
type window struct {
	loads, connects atomic.Int32
	isLive          atomic.Bool
}

// The clients of a window. The client before 0.39.9 sends no name of its page, and only connects
// again. The new one sends no name if a middleware refuses the parameter.
const (
	newClient     = "new client"
	withoutName   = "new client without a name"
	releasedAlone = "client 0.39.8"
)

// emptied is the name with which a page connects after it took all of the last person away.
func emptied(token string) string {
	if len(token) < pageIDSize {
		return ""
	}
	name := token[:pageIDSize]
	if strings.Contains(token, endMark) {
		name += endMark
	}
	return name
}

// openWindow shows path until the test ends.
func openWindow(t *testing.T, srv outServer, path, client string) *window {
	t.Helper()
	w := &window{}
	ctx, stop := context.WithCancel(t.Context())
	over := make(chan struct{})
	t.Cleanup(func() { stop(); <-over })
	go func() {
		defer close(over)
		token := ""
		for loads := true; ctx.Err() == nil; {
			if loads {
				w.loads.Add(1)
				token = loadPageOf(t, srv.Server, path, "g1").token
			}
			address := "ws" + strings.TrimPrefix(srv.URL, "http") + path
			if client == newClient {
				address += "?" + pageParam + "=" + token
			}
			ws, _, err := websocket.DefaultDialer.DialContext(ctx, address, http.Header{"X-Group": {"g1"}})
			if err != nil {
				return
			}
			w.connects.Add(1)
			stopped := context.AfterFunc(ctx, func() { _ = ws.Close() })
			for err == nil {
				var message struct{ Page string }
				if err = ws.ReadJSON(&message); err == nil {
					w.isLive.Store(true)
					if message.Page != "" {
						token = message.Page
					}
				}
			}
			w.isLive.Store(false)
			stopped()
			_ = ws.Close()
			// A page that ended the session itself, or that never got an id, cannot load without end.
			loads = client != releasedAlone && websocket.IsCloseError(err, WSCloseSessionEnded) &&
				!strings.Contains(token, endMark) && strings.Contains(token, ".")
			if !loads {
				token = emptied(token)
			}
			time.Sleep(5 * time.Millisecond) // the client waits one second
		}
	}()
	waitFor(t, "the page "+path, w.isLive.Load)
	return w
}

// Two sign-out pages and usual pages are open. Each page loads again a few times at most, and
// then all of them stay, whichever way the app calls EndSession.
func TestEndSession_MountHasNoLoop(t *testing.T) {
	for _, how := range []string{"each Mount", "first Mount", "OnConnect", "nobody signed in"} {
		for _, count := range []int{1, 2} {
			for _, client := range []string{newClient, withoutName, releasedAlone} {
				t.Run(fmt.Sprintf("%s/%d servers/%s", how, count, client), func(t *testing.T) {
					t.Parallel() // each case waits most of its time
					servers := outServers(t, how, count)
					var all []*window
					for i, path := range []string{"/", "/out", "/other", "/out", "/out", "/"} {
						all = append(all, openWindow(t, servers[i%count], path, client))
					}
					sum := func() (n int32) {
						for _, w := range all {
							n += w.loads.Load() + w.connects.Load()
						}
						return n
					}
					last, since := sum(), time.Now()
					for start := time.Now(); time.Since(since) < 700*time.Millisecond; time.Sleep(10 * time.Millisecond) {
						if n := sum(); n != last {
							last, since = n, time.Now()
						}
						if time.Since(start) > 10*time.Second {
							t.Fatalf("the pages load again without end: %d loads and connections", last)
						}
					}
					for i, w := range all {
						if !w.isLive.Load() {
							t.Errorf("window %d is not connected", i)
						}
					}
					t.Logf("%d loads and connections of 6 windows", last)
				})
			}
		}
	}
}

// A slow action from before the sign-out page sends nothing to the next person, also from a
// different server, and its tab loads again.
func TestEndSession_MountStopsLateNews(t *testing.T) {
	for _, how := range []string{"each Mount", "first Mount"} {
		for _, count := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/%d servers", how, count), func(t *testing.T) {
				servers := outServers(t, how, count)
				here, there := servers[0], servers[count-1]
				old := loadPageOf(t, there.Server, "/", "g1").connect(t, "/")
				old.do(t, "set", "note", "PRIVATE")
				old.send(t, "slow", nil)
				receive(t, "the slow action", there.c.entered)
				life := there.h.life("g1")
				loadPageOf(t, here.Server, "/out", "g1")
				waitFor(t, "the end of the old life", life.over.Load)
				page := loadPageOf(t, there.Server, "/", "g1")
				wantPage(t, page.text, "note- slow- heard- flash-")
				next := page.connect(t, "/")
				close(there.c.release)
				if err := receive(t, "TriggerAction", there.c.triggered); !errors.Is(err, errSessionOver) {
					t.Errorf("TriggerAction of the ended session: %v", err)
				}
				old.wantClosed(t, "the tab of the first person")
				next.send(t, "set", map[string]any{"note": "next"})
				if got := next.until(t, "next"); strings.Contains(got, "late-") || strings.Contains(got, "PRIVATE") {
					t.Errorf("the next person got %s", got)
				}
				next.wantOpen(t, "the next person")
			})
		}
	}
}

// The sign-out page stays open while the next person works. A new run of its Mount ends
// nothing, and does not stop its slow work. Only a new visit ends the session again.
func TestEndSession_MountOneTimeForEachVisit(t *testing.T) {
	s := outServers(t, "each Mount", 1)[0]
	s.c.works.Store(true)
	page := &browserPage{srv: s.Server, path: "/out", group: "g1"}
	_, html := page.do(t, http.MethodGet, "/out", nil, http.Header{"Accept": {"text/html"}, "Sec-Fetch-Dest": {"document"}}) // so it does not wait for the work
	if page.token = nameInHTML(html); !strings.HasSuffix(page.token, endMark+waitMark) {
		t.Errorf("the name in the page is %s", page.token)
	}
	out := page.connect(t, "/out")
	if !strings.Contains(page.token, endMark+".") {
		t.Errorf("the name of the open page is %s", page.token)
	}

	next := loadPageOf(t, s.Server, "/", "g1").connect(t, "/")
	next.do(t, "set", "note", "next")
	kept := func(when string) {
		t.Helper()
		next.wantOpen(t, when)
		wantPage(t, loadPageOf(t, s.Server, "/", "g1").text, "note-next slow- heard- flash-")
	}
	mounts := s.c.mounts.Load()
	Changed(t.Context(), s.c.set)
	waitFor(t, "a refresh", func() bool { return s.c.mounts.Load() > mounts })
	kept("after a Changed")
	close(s.c.release)
	if got := out.until(t, "done"); strings.Contains(got, "stopped") {
		t.Errorf("the refresh stopped the slow work: %s", got)
	}

	_ = out.ws.Close()
	out = page.connect(t, "/out")
	kept("after a new WebSocket")
	page.post(t, "/out", "hear", "w", "x")
	kept("after an action over HTTP")
	page.do(t, http.MethodGet, "/out?"+pageParam+"="+page.token, nil, http.Header{"Accept": {"application/json"}})
	kept("after the client asked for the page")

	out.do(t, actionNavigate, "q", "1")
	next.wantClosed(t, "after a link of the sign-out page")
	wantPage(t, loadPageOf(t, s.Server, "/", "g1").text, "note- slow- heard- flash-")
	out.wantOpen(t, "the page of the link")
}

// A page finds out in a refresh that its user must go. This is its first EndSession, so it works.
func TestEndSession_MountOfARefresh(t *testing.T) {
	s := outServers(t, "", 1)[0]
	own := loadPageOf(t, s.Server, "/out", "g1").connect(t, "/out")
	own.do(t, "set", "note", "PRIVATE")
	other := loadPageOf(t, s.Server, "/other", "g1").connect(t, "/other")
	s.c.blocked.Store(true)
	Changed(t.Context(), s.c.set)
	other.wantClosed(t, "the other tab")
	own.wantOpen(t, "the page of the refresh")
	s.c.blocked.Store(false)
	before := s.c.mounts.Load()
	Changed(t.Context(), s.c.set)
	eventually(t, "no Mount without a sign-out ran", func() bool { return s.c.mounts.Load() > before })

	// The same in the turn of an action, whose own change shows that the user must go.
	other = loadPageOf(t, s.Server, "/other", "g1").connect(t, "/other")
	s.c.blocked.Store(true)
	own.do(t, "change", "", nil)
	other.wantClosed(t, "the other tab after an action")
	own.wantOpen(t, "the page of the action")
	s.c.blocked.Store(false)
	wantPage(t, loadPageOf(t, s.Server, "/out", "g1").text, "note- slow- heard- flash-")
}

// The login ends while the network of a page is broken. Its next WebSocket finds it out.
func TestEndSession_MountOfANewSocket(t *testing.T) {
	s := outServers(t, "", 1)[0]
	page := loadPageOf(t, s.Server, "/out", "g1")
	_ = page.connect(t, "/out").ws.Close()
	other := loadPageOf(t, s.Server, "/other", "g1").connect(t, "/other")
	s.c.blocked.Store(true)
	own := page.connect(t, "/out")
	other.wantClosed(t, "the other tab")
	own.wantOpen(t, "the page")
}

// The flash of an action that redirects to the sign-out page is for this page. It stays, also
// after the page connects.
func TestEndSession_MountKeepsItsFlash(t *testing.T) {
	s := outServers(t, "each Mount", 1)[0]
	page := loadPageOf(t, s.Server, "/", "g1")
	res, _ := page.do(t, http.MethodPost, "/", strings.NewReader("lvt-action=goOut"), http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}})
	cookie := ""
	for _, c := range res.Cookies() {
		if c.Name == flashCookieName {
			cookie = c.Name + "=" + c.Value
		}
	}
	out := &browserPage{srv: s.Server, path: "/out", group: "g1"}
	_, html := out.do(t, http.MethodGet, "/out", nil, http.Header{"Accept": {"text/html"}, "Cookie": {cookie}})
	wantIn(t, "the page", html, "flash-signed out")
	out.token = nameInHTML(html)
	wantIn(t, "the WebSocket", asText(out.connect(t, "/out").first), "signed out")
}

// A browser asks for favicon.ico by itself after each load. If this ended the session, the page
// would load again without end.
func TestEndSession_MountOfAnAsset(t *testing.T) {
	s := outServers(t, "nobody signed in", 1)[0]
	page := loadPageOf(t, s.Server, "/", "g1")
	tab := page.connect(t, "/")
	life := s.h.life("g1")
	deleteSession(t, s.h.config.SessionStore) // without a record, Mount runs for a file too
	before := s.c.runs.Load()
	page.do(t, http.MethodGet, "/favicon.ico", nil, http.Header{"Accept": {"image/*"}})
	if s.c.runs.Load() == before {
		t.Error("Mount did not run, so this test shows nothing")
	}
	tab.wantOpen(t, "after favicon.ico")
	if life.over.Load() {
		t.Error("favicon.ico ended the session")
	}
}
