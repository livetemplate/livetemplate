package livetemplate

import (
	"cmp"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/redis/go-redis/v9"
)

// openedWorld is one session on one or two servers with one store.
type openedWorld struct {
	servers  []*httptest.Server
	next     int
	cookie   string
	released bool // the client: it does not name its page
}

// openedWorlds runs a test with one server for each store, and with two servers that the
// requests of the browser reach in turns.
func openedWorlds(t *testing.T, test func(t *testing.T, w *openedWorld)) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		test(t, &openedWorld{servers: []*httptest.Server{storedServer(t, store)}})
	})
	t.Run("two servers", func(t *testing.T) {
		mr := miniredis.RunT(t)
		w := &openedWorld{}
		for _, name := range []string{"one", "two"} {
			srv := storedServer(t, redisStoreWith(t, redis.NewClient(&redis.Options{Addr: mr.Addr()})))
			h := srv.Config.Handler.(*liveHandler)
			own := &process{name: name} // as in a process of its own
			own.add(h)
			w.servers = append(w.servers, srv)
		}
		test(t, w)
	})
	t.Run("two values for one Redis in one process", func(t *testing.T) {
		mr := miniredis.RunT(t)
		w := &openedWorld{}
		for range 2 {
			w.servers = append(w.servers, storedServer(t, redisStoreWith(t, redis.NewClient(&redis.Options{Addr: mr.Addr()}))))
		}
		test(t, w)
	})
}

func (w *openedWorld) server() *httptest.Server {
	w.next++
	return w.servers[w.next%len(w.servers)]
}

// visit loads a page as a link does.
func (w *openedWorld) visit(t *testing.T, path string) *browserPage {
	t.Helper()
	p := &browserPage{srv: w.server(), path: path, group: "g1", cookie: w.cookie}
	header := http.Header{"Accept": {"text/html"}}
	if w.cookie != "" {
		header.Set("Cookie", w.cookie)
	}
	_, html := p.do(t, http.MethodGet, path, nil, header)
	p.token = nameInHTML(html)
	_, text, _ := strings.Cut(html, "<p>")
	p.text, _, _ = strings.Cut(text, "</p>")
	return p
}

// open visits a page and opens its WebSocket, also on the other server.
func (w *openedWorld) open(t *testing.T, path string) *tab {
	t.Helper()
	p := w.visit(t, path)
	p.srv = w.server()
	if w.released {
		p.token = ""
	}
	return w.connect(t, p)
}

// connect opens the WebSocket of a page.
func (w *openedWorld) connect(t *testing.T, p *browserPage) *tab {
	t.Helper()
	tb := p.connect(t, p.path)
	tb.page = p
	tabs := p.srv.Config.Handler.(*liveHandler).registry.GetByGroup("g1")
	tb.conn = slices.MaxFunc(tabs, func(a, b *session.Connection) int { return cmp.Compare(a.Serial, b.Serial) })
	w.settle(t, tb)
	return tb
}

// leave closes the WebSocket as a browser does when the user leaves the page.
func (w *openedWorld) leave(t *testing.T, tb *tab) {
	t.Helper()
	_ = tb.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, ""), time.Now().Add(time.Second))
	w.closed(t, tb)
}

// closed waits until the server and the store know that the tab closed.
func (w *openedWorld) closed(t *testing.T, tb *tab) {
	t.Helper()
	receive(t, "the end of the connection", tb.conn.Left())
	w.settle(t, tb)
}

// settle waits until the store has the tabs that the server of tb sees.
func (w *openedWorld) settle(t *testing.T, tb *tab) {
	t.Helper()
	h, page := tb.page.srv.Config.Handler.(*liveHandler), tb.conn.PageName
	waitUntil(t, func() string {
		if tb.conn.HasLeft() && slices.Contains(h.registry.GetByGroup("g1"), tb.conn) {
			return "the server still has the connection"
		}
		if !h.sharesStore() {
			return ""
		}
		now, _, err := h.readOpened(t.Context(), "g1")
		if got, want := fmt.Sprint(now.Tabs[page][h.tabsName].Open), fmt.Sprint(h.localTabs("g1", page)); err != nil || got != want {
			return fmt.Sprintf("the store has the tabs %s, want %s (%v)", got, want, err)
		}
		return ""
	})
}

const (
	freshPage = "saved-10 note- tags-0 text-"
	savedPage = "saved-10 note-draft tags-0 text-"
)

// The stored fields survive a reload, and not a visit to a different page.
func TestOpenedPages(t *testing.T) {
	t.Parallel()
	draft := func(t *testing.T, w *openedWorld) *tab {
		t.Helper()
		tb := w.open(t, "/edit")
		tb.do(t, "setNote", "note", "draft")
		return tb
	}
	t.Run("a visit to a different page", func(t *testing.T) {
		openedWorlds(t, func(t *testing.T, w *openedWorld) {
			tb := draft(t, w)
			for range 3 {
				wantPage(t, w.visit(t, "/edit").text, savedPage) // a reload
			}
			w.visit(t, "/list")
			w.leave(t, tb)
			wantPage(t, w.visit(t, "/edit").text, freshPage)
			w.visit(t, "/list")
			tb = w.open(t, "/edit")
			tb.do(t, "setNote", "note", "draft")
			w.leave(t, tb)
			wantPage(t, w.visit(t, "/edit").text, savedPage) // no other page came between
		})
	})
	t.Run("an open tab", func(t *testing.T) {
		openedWorlds(t, func(t *testing.T, w *openedWorld) {
			tb := draft(t, w)
			w.visit(t, "/list") // in a new tab
			w.visit(t, "/other")
			for range 2 {
				wantPage(t, w.visit(t, "/edit").text, savedPage)
				w.visit(t, "/list")
			}
			tb.do(t, "save", "n", 1)
			wantPage(t, w.visit(t, "/edit").text, "saved-1 note-draft tags-0 text-")
		})
	})
	t.Run("a short break of the network", func(t *testing.T) {
		openedWorlds(t, func(t *testing.T, w *openedWorld) {
			tb := draft(t, w)
			w.visit(t, "/list")
			_ = tb.ws.Close() // without a close message
			w.closed(t, tb)
			wantPage(t, w.visit(t, "/edit").text, savedPage)
		})
	})
	for _, client := range []string{"new", "released"} {
		t.Run("a break, and then a visit, with the "+client+" client", func(t *testing.T) {
			openedWorlds(t, func(t *testing.T, w *openedWorld) {
				if client == "released" {
					w.servers = w.servers[:1] // its connection has no name of the tab
				}
				tb := draft(t, w)
				for _, seen := range []bool{true, false} { // does the server see the break first?
					next := *tb.page
					next.srv = w.server()
					if client == "released" {
						next.token = ""
					}
					if seen {
						_ = tb.ws.Close()
						w.closed(t, tb)
					} else if client == "released" {
						break
					}
					again := w.connect(t, &next)
					w.visit(t, "/list")
					wantPage(t, w.visit(t, "/edit").text, savedPage) // again is open
					tb = again
				}
				w.visit(t, "/list")
				w.leave(t, tb)
				wantPage(t, w.visit(t, "/edit").text, freshPage)
			})
		})
		t.Run("a visit during a break, with the "+client+" client", func(t *testing.T) {
			openedWorlds(t, func(t *testing.T, w *openedWorld) {
				w.released = client == "released"
				for i, last := range []string{"/edit", "/edit", "/list", "/list"} {
					tb := draft(t, w)
					w.visit(t, last)
					_ = tb.ws.Close() // the user goes from this tab to the list
					w.closed(t, tb)
					w.next += i // so each server loads the list one time
					w.visit(t, "/list")
					wantPage(t, w.visit(t, "/edit").text, freshPage)
				}
			})
		})
	}
	t.Run("a different person at this browser", func(t *testing.T) {
		openedWorlds(t, func(t *testing.T, w *openedWorld) {
			w.cookie = "login=ann; theme=dark"
			draft(t, w) // this tab stays open
			w.cookie = "login=ann; theme=dark; consent=yes"
			w.visit(t, "/list")
			wantPage(t, w.visit(t, "/edit").text, savedPage)
			for _, cookie := range []string{"theme=dark", "login=bob; theme=dark"} {
				w.visit(t, "/list")
				w.cookie = cookie
				wantPage(t, w.visit(t, "/edit").text, freshPage)
			}
		})
	})
	t.Run("a form without JavaScript", func(t *testing.T) {
		openedWorlds(t, func(t *testing.T, w *openedWorld) {
			p := w.visit(t, "/edit")
			w.visit(t, "/list")
			p.srv = w.server()
			p.do(t, http.MethodPost, "/edit", strings.NewReader("lvt-action=setNote&note=draft"), http.Header{
				"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"},
			})
			wantPage(t, w.visit(t, "/edit").text, savedPage) // the redirect of the answer
		})
	})
	t.Run("Mount fails", func(t *testing.T) {
		openedWorlds(t, func(t *testing.T, w *openedWorld) {
			w.leave(t, draft(t, w))
			w.visit(t, "/list")
			for range 2 {
				if text := w.visit(t, "/edit?fail=1").text; text != "" {
					t.Errorf("the page has %q", text)
				}
			}
			wantPage(t, w.visit(t, "/edit").text, freshPage)
		})
	})
}

// The tabs of a server that crashed count for a limited time.
func TestOpenedPages_Crash(t *testing.T) {
	store, _ := newRedisStore(t)
	w := &openedWorld{servers: []*httptest.Server{storedServer(t, store)}}
	h := w.servers[0].Config.Handler.(*liveHandler)
	for age, want := range map[time.Duration]string{time.Minute: savedPage, maxTabAge + time.Second: freshPage} {
		w.visit(t, "/edit").post(t, "/edit", "setNote", "note", "draft")
		h.changeOpened(t.Context(), "g1", nil, func(now *openedRecord) bool {
			login := loginHashes("g1", httptest.NewRequest(http.MethodGet, "/", nil))
			now.Tabs = map[string]map[string]tabInfo{pageID("test", "", "/edit"): {"crashed": {At: time.Now().Add(-age).Unix(), Open: []shownTab{{Login: login}}}}}
			return true
		})
		w.visit(t, "/list")
		wantPage(t, w.visit(t, "/edit").text, want)
	}
}

// The hourly cleanup writes the open tabs again, and a tab that left goes out of the record.
func TestOpenedPages_Refresh(t *testing.T) {
	store, _ := newRedisStore(t)
	w := &openedWorld{servers: []*httptest.Server{storedServer(t, store)}}
	h := w.servers[0].Config.Handler.(*liveHandler)
	tabs := func() map[string]map[string]tabInfo {
		now, _, err := h.readOpened(t.Context(), "g1")
		if err != nil {
			t.Fatal(err)
		}
		return now.Tabs
	}
	tb := w.open(t, "/edit")
	h.changeOpened(t.Context(), "g1", nil, func(now *openedRecord) bool { now.Tabs = nil; return true })
	h.refreshTabs()
	if got := tabs(); len(got) != 1 {
		t.Errorf("after the cleanup, the store has the tabs %v", got)
	}
	w.leave(t, tb)
	if got := tabs(); len(got) != 0 {
		t.Errorf("after the user left, the store has the tabs %v", got)
	}
}
