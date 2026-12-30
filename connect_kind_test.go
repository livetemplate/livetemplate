package livetemplate

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// The meaning of IsInitialMount, IsNewConnect and IsReconnect is the one of v0.39.12: a
// WebSocket is a reconnect if core found stored fields for it. The page id does not count.

type kindStored struct {
	V string `lvt:"persist"`
}

type kindPlain struct{ V string }

// kindLog has the kind of each Mount.
type kindLog struct {
	mu    sync.Mutex
	kinds []string
}

func (l *kindLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	kinds := l.kinds
	l.kinds = nil
	return kinds
}

func kindOf(ctx *Context) string {
	var kinds []string
	for kind, is := range map[string]bool{"page load": ctx.IsInitialMount(), "new": ctx.IsNewConnect(), "again": ctx.IsReconnect()} {
		if is {
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) == 0 {
		return "action"
	}
	return strings.Join(kinds, "+") // two at the same time are a fault
}

type kindController[T any] struct {
	*kindLog
	store SessionStore
	value func(string) T
}

func (c kindController[T]) Mount(s T, ctx *Context) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kinds = append(c.kinds, kindOf(ctx))
	if ctx.IsHTTP() { // also the JSON request for the first tree can write its response
		return s, ctx.SetCookie(&http.Cookie{Name: "kind", Value: "x"})
	}
	return s, nil
}

func (c kindController[T]) OnConnect(s T, ctx *Context) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if last := c.kinds[len(c.kinds)-1]; kindOf(ctx) != last {
		c.kinds = append(c.kinds, "OnConnect "+kindOf(ctx))
	}
	return s, nil
}

func (c kindController[T]) Save(_ T, ctx *Context) (T, error) {
	return c.value(ctx.GetString("v")), nil
}

func (c kindController[T]) SignOut(T, *Context) (T, error) {
	return c.value(""), c.store.Delete(context.Background(), "g1")
}

// restartable is a server that can lose its memory.
type restartable struct {
	*httptest.Server
	restart func()
}

func newRestartable(t *testing.T, start func(store SessionStore) http.Handler) restartable {
	t.Helper()
	var now atomic.Pointer[http.Handler]
	restart := func() {
		h := start(NewMemorySessionStore())
		now.Store(&h)
	}
	restart()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*now.Load()).ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	return restartable{srv, restart}
}

// kindBrowser does the steps of a case. knowsID is false for client 0.39.8, which does not
// say which page it is.
type kindBrowser struct {
	restartable
	pages   map[string]*browserPage
	sockets map[string]*tab
	knowsID bool
}

func (b *kindBrowser) step(t *testing.T, step string, log *kindLog) {
	t.Helper()
	what, path, _ := strings.Cut(step, " ")
	if what == "file" || what == "others" { // only their effect counts
		defer func(kinds []string) {
			log.take()
			log.kinds = kinds
		}(log.take())
	}
	p := b.pages[path]
	if p == nil {
		p = &browserPage{srv: b.Server, path: path, group: "g1"}
		b.pages[path] = p
	}
	switch what {
	case "load":
		b.pages[path] = loadPageOf(t, b.Server, path, "g1")
	case "cached": // the page came from the cache of a proxy, so the server saw no page load
		p.token = pageID("test", "", path)
	case "socket":
		if open := b.sockets[path]; open != nil {
			_ = open.ws.Close()
		}
		b.sockets[path] = p.connect(t, path)
	case "tree": // what a page without a WebSocket asks for
		address := path
		if p.token != "" {
			address += "?" + pageParam + "=" + p.token
		}
		if res, _ := p.do(t, http.MethodGet, address, nil, http.Header{"Accept": {"application/json"}}); len(res.Cookies()) == 0 {
			t.Errorf("%s: Mount cannot set a cookie", step)
		}
	case "post":
		p.post(t, path, "save", "v", "x")
	case "click":
		b.sockets[path].do(t, "save", "v", "x")
	case "signOut":
		b.sockets[path].do(t, "signOut", "", nil)
	case "link":
		b.sockets[path].do(t, "__navigate__", "q", "1")
	case "file":
		p.do(t, http.MethodGet, path, nil, http.Header{"Accept": {"image/*"}})
	case "restart":
		b.restart()
	case "others":
		for i := range 60 {
			loadPageOf(t, b.Server, fmt.Sprint("/other-", i), "g1")
		}
	default:
		t.Fatalf("no step %q", step)
	}
	if !b.knowsID && b.pages[path] != nil {
		b.pages[path].token = ""
	}
}

func TestConnectKind(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, steps string
		want        string // of an app with stored fields. Without them, each connection is "new"
		old         string // with client 0.39.8, if it is different
		released    string // of v0.39.12, if it is different. There, all paths have one set of fields
	}{
		{name: "a page load", steps: "load /a, socket /a", want: "page load, again"},
		{name: "a reload", steps: "load /a, socket /a, click /a, load /a, socket /a", want: "page load, again, page load, again"},
		{name: "a break of the network", steps: "load /a, socket /a, socket /a, click /a, socket /a", want: "page load, again, again, again"},
		{name: "a restart", steps: "load /a, socket /a, click /a, restart, socket /a, socket /a, load /a, socket /a", want: "page load, again, new, again, page load, again"},
		{name: "a restart with two tabs", steps: "load /a, load /a, restart, socket /a, socket /a", want: "page load, page load, new, again"},
		{name: "no WebSocket", steps: "load /a, tree /a, post /a, tree /a, load /a, tree /a", want: "page load, page load, action, page load, page load, page load"},
		{name: "no WebSocket, a restart", steps: "load /a, tree /a, restart, tree /a, socket /a", want: "page load, page load, page load, again"},
		{name: "a WebSocket after a POST", steps: "load /a, restart, post /a, socket /a", want: "page load, action, again"},
		{name: "a second path", steps: "load /a, socket /a, click /a, load /b, socket /b, socket /b, load /a, socket /a", want: "page load, again, page load, again, again, page load, again"},
		{name: "a link on the same path", steps: "load /a, socket /a, link /a, restart, socket /a, link /a", want: "page load, again, again, new, new"},
		{name: "a WebSocket without a page load", steps: "socket /a, socket /a", want: "new, again"},
		{name: "tabs on two paths", steps: "load /a, socket /a, load /b, socket /b, socket /a, socket /b", want: "page load, again, page load, again, again, again"},

		// Each path has its own stored fields. So a path can have none while another one has some.
		{name: "a restart with tabs on two paths", steps: "load /a, load /b, restart, socket /a, socket /b, socket /b", want: "page load, page load, new, new, again", released: "page load, page load, new, again, again"},
		{name: "a page from a cache", steps: "load /a, cached /b, socket /b, socket /b", want: "page load, new, again", old: "page load, again, again", released: "page load, again, again"},
		{name: "a sign-out with two paths", steps: "load /a, socket /a, load /b, socket /b, click /b, signOut /b, socket /a", want: "page load, again, page load, again, new", old: "page load, again, page load, again, again", released: "page load, again, page load, again, again"},
		{name: "more than 50 paths", steps: "load /a, socket /a, others, socket /a, socket /a", want: "page load, again, new, again", old: "page load, again, again, again", released: "page load, again, again, again"},
		// An action that changes no stored field, and the request of a file, save nothing.
		{name: "a second sign-out", steps: "load /a, socket /a, click /a, signOut /a, signOut /a, socket /a, socket /a", want: "page load, again, new, again", released: "page load, again, again, again"},
		{name: "a file before the page", steps: "file /a.png, socket /a, socket /a", want: "new, again", released: "again, again"},
	} {
		for _, stored := range []bool{true, false} {
			for _, knowsID := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/stored=%v/id=%v", c.name, stored, knowsID), func(t *testing.T) {
					log := &kindLog{}
					b := &kindBrowser{pages: map[string]*browserPage{}, sockets: map[string]*tab{}, knowsID: knowsID}
					b.restartable = newRestartable(t, func(store SessionStore) http.Handler {
						tmpl := Must(New("test", WithParseText(`<p>{{.V}}</p>`), WithAuthenticator(headerGroupAuth{}), WithSessionStore(store)))
						if stored {
							return tmpl.Handle(kindController[kindStored]{log, store, func(v string) kindStored { return kindStored{v} }}, AsState(&kindStored{}))
						}
						return tmpl.Handle(kindController[kindPlain]{log, store, func(v string) kindPlain { return kindPlain{v} }}, AsState(&kindPlain{}))
					})
					for step := range strings.SplitSeq(c.steps, ", ") {
						b.step(t, step, log)
					}
					want := c.want
					if !knowsID {
						want = cmp.Or(c.old, want)
					}
					if !stored {
						want = strings.ReplaceAll(want, "again", "new")
					}
					if got := strings.Join(log.take(), ", "); got != want {
						t.Errorf("%s\n got %s\nwant %s\nv0.39.12 with stored fields: %s", c.steps, got, want, cmp.Or(c.released, c.want))
					}
				})
			}
		}
	}
}

type mountController[T any] struct{ mount func(T, *Context) T }

func (c mountController[T]) Mount(s T, ctx *Context) (T, error) { return c.mount(s, ctx), nil }

type choiceState struct {
	Theme string `lvt:"persist"`
	Items string
}

type loadedState struct{ Items string }

// An app can use the helpers to decide what it loads, as the docs show.
func TestConnectKind_LoadsData(t *testing.T) {
	start := func(ctrl any, state State) func(SessionStore) http.Handler {
		return func(store SessionStore) http.Handler {
			text := `<p>{{.Items}}</p>`
			if _, ok := state.Inner().(*choiceState); ok {
				text = `<p>{{.Theme}}{{.Items}}</p>`
			}
			return Must(New("test", WithParseText(text), WithAuthenticator(headerGroupAuth{}), WithSessionStore(store))).Handle(ctrl, state)
		}
	}
	withChoice := func(mount func(choiceState, *Context) choiceState) func(SessionStore) http.Handler {
		return start(choiceController{mountController[choiceState]{mount}}, AsState(&choiceState{}))
	}

	t.Run("without stored fields, each connection is new", func(t *testing.T) {
		srv := newRestartable(t, start(mountController[loadedState]{func(s loadedState, ctx *Context) loadedState {
			if ctx.IsInitialMount() || ctx.IsNewConnect() {
				s.Items = "loaded"
			}
			return s
		}}, AsState(&loadedState{})))
		p := loadPageOf(t, srv.Server, "/a", "g1")
		assertTreeContains(t, p.connect(t, "/a").first, "loaded", "the first connection")
		assertTreeContains(t, p.connect(t, "/a").first, "loaded", "after a break")
	})
	t.Run("a default under IsNewConnect keeps the choice of the user", func(t *testing.T) {
		srv := newRestartable(t, withChoice(func(s choiceState, ctx *Context) choiceState {
			if ctx.IsNewConnect() {
				s.Theme = "light"
			}
			return s
		}))
		loadPageOf(t, srv.Server, "/a", "g1").connect(t, "/a").do(t, "choose", "theme", "dark")
		assertTreeContains(t, loadPageOf(t, srv.Server, "/a", "g1").connect(t, "/a").first, "dark", "after a reload")
	})
	t.Run("a load that IsReconnect skips runs after a restart", func(t *testing.T) {
		srv := newRestartable(t, withChoice(func(s choiceState, ctx *Context) choiceState {
			if !ctx.IsReconnect() {
				s.Theme = "fetched"
			}
			return s
		}))
		p := loadPageOf(t, srv.Server, "/a", "g1")
		p.connect(t, "/a")
		srv.restart()
		assertTreeContains(t, p.connect(t, "/a").first, "fetched", "after a restart")
	})
	t.Run("the first tree over HTTP has what IsInitialMount loads", func(t *testing.T) {
		srv := newRestartable(t, withChoice(func(s choiceState, ctx *Context) choiceState {
			if ctx.IsInitialMount() {
				s.Items = "loaded"
			}
			return s
		}))
		p := loadPageOf(t, srv.Server, "/a", "g1")
		if _, body := p.do(t, http.MethodGet, "/a?"+pageParam+"="+p.token, nil, http.Header{"Accept": {"application/json"}}); !strings.Contains(p.text, "loaded") || !strings.Contains(body, "loaded") {
			t.Errorf("the page has %q, and the first tree is %s", p.text, body)
		}
	})
}

type choiceController struct{ mountController[choiceState] }

func (choiceController) Choose(s choiceState, ctx *Context) (choiceState, error) {
	s.Theme = ctx.GetString("theme")
	return s, nil
}
