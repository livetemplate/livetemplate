package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// These tests are for a form with a file and the end of a session, or the store, together.

// sendForm sends a form with a file and with the values of query, beside a WebSocket.
func (p *browserPage) sendForm(t *testing.T, n int, action string, query ...string) answered {
	t.Helper()
	values := url.Values{}
	for i := 0; i < len(query); i += 2 {
		values.Set(query[i], query[i+1])
	}
	body, contentType := fileForm(action, "a.txt", 5)
	return p.sendFileTo(t.Context(), "/?"+values.Encode(), bytes.NewReader(body), contentType, n)
}

// startForm sends the form with the number 5, and does not wait.
func (p *browserPage) startForm(t *testing.T, action string, query ...string) chan answered {
	t.Helper()
	done := make(chan answered, 1)
	go func() { done <- p.sendForm(t, 5, action, query...) }()
	return done
}

func newEndFileServer(t *testing.T, store SessionStore) *endServer {
	t.Helper()
	t.Chdir(t.TempDir()) // for .uploads
	return newEndServer(t, store, WithUpload("doc", UploadConfig{MaxFileSize: 1000}))
}

// breakSocket closes the only WebSocket of the page, and waits until core sees it.
func (s *endServer) breakSocket(t *testing.T, own *tab) {
	t.Helper()
	conn := s.h.registry.GetByGroup("g1")[0]
	_ = own.ws.Close()
	receive(t, "the end of the connection", conn.Left())
}

// endInOtherProcess ends the session as a server does that cannot reach this one.
func (s *endServer) endInOtherProcess(t *testing.T) {
	t.Helper()
	store := coreStore{s.store}
	if _, err := store.end(t.Context(), store.session("g1")); err != nil {
		t.Fatal(err)
	}
}

func (s *endServer) wantNothingPrivate(t *testing.T, paths ...string) {
	t.Helper()
	if got := s.stored(t, paths...); strings.Contains(got, "PRIVATE") {
		t.Errorf("the store has %s", got)
	}
	for _, path := range paths {
		if got := s.load(t, path); strings.Contains(got, "PRIVATE") {
			t.Errorf("the next person sees %s", got)
		}
	}
}

// A form with a file ends the session and redirects to its own page. The page then shows what
// the next person sees at a new load, and works on.
func TestEndSession_OwnPageAfterAFile(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		s := newEndFileServer(t, store)
		page, own := s.open(t, "/")
		_, other := s.open(t, "/other")
		own.do(t, "set", "note", "PRIVATE")
		other.do(t, "set", "note", "PRIVATE-other")
		own.send(t, "work", nil)
		own.update(t)
		receive(t, "the work", s.c.inside)

		got := page.sendForm(t, 5, "signOut", "how", "no cookie, own page")
		answer := asText(own.brought(t, "the sign-out", got))
		wantIn(t, "the page", answer, `"note-"`, `"theme-"`, `"text-"`, "idle", `"s":`)
		if strings.Contains(answer, "PRIVATE") {
			t.Errorf("the answer has old data: %s", answer)
		}
		other.wantClosed(t, "the other tab")
		own.wantOpen(t, "the page of the action")
		waitFor(t, "the end of the old work", func() bool { return s.c.gone.Load() == 2 })
		s.wantNothingPrivate(t, "/", "/other")

		own.do(t, "set", "note", "next")
		wantIn(t, "the store after a click", s.stored(t, "/"), "next")
		own.wantOpen(t, "the page after a click")
		wantPage(t, s.load(t, "/"), "note-next theme- text-")
	})
}

// The session ends while a form with a file waits for its turn. The form does not run.
func TestEndSession_WhileAFileWaits(t *testing.T) {
	s := newEndFileServer(t, nil)
	page, own := s.open(t, "/")
	_, other := s.open(t, "/other")
	own.send(t, "slow", map[string]any{"theme": "PRIVATE"})
	receive(t, "the slow click", s.c.inside)
	done := page.startForm(t, "set", "note", "PRIVATE")
	conn := s.h.connectionOf(parsePageToken(page.token, s.h.config.Template.name, ""), "", "g1")
	waitFor(t, "the form", func() bool { return conn.HasPosted(5) })
	other.do(t, "signOut", "", nil)
	close(s.c.release)
	wantStatus(t, "the form", receive(t, "the answer", done), http.StatusServiceUnavailable)
	own.wantClosed(t, "the page of the form")
	s.wantNothingPrivate(t, "/", "/other")
}

// The session ended on a server that cannot reach this one, so the store refuses the save of
// the form. The browser gets the answer, and then the page loads again.
func TestFile_StoreRefusesItsSave(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		s := newEndFileServer(t, store)
		page, own := s.open(t, "/")
		own.do(t, "set", "note", "PRIVATE")
		writing, goOn := make(chan struct{}), make(chan struct{})
		core := s.Config.Handler
		s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				w = &slowAnswer{ResponseWriter: w, wait: func() {
					select {
					case <-writing:
					default:
						close(writing)
					}
					<-goOn
				}}
			}
			core.ServeHTTP(w, r)
		})

		done := page.startForm(t, "slow", "theme", "PRIVATE")
		receive(t, "the method", s.c.inside)
		s.endInOtherProcess(t)
		close(s.c.release)
		receive(t, "the answer", writing)
		own.wantOpen(t, "before the answer")
		close(goOn)
		wantIn(t, "the answer", receive(t, "the end of the request", done).body, "theme-PRIVATE")
		own.wantClosed(t, "after the answer")
		s.wantNothingPrivate(t, "/")

		// An embed connects again. It must not get the data of the form.
		waitFor(t, "the end of the page", func() bool { return s.h.registry.Count() == 0 })
		page.wantRefused(t)
		if first := asText(page.connect(t, "/").first); strings.Contains(first, "PRIVATE") {
			t.Errorf("the new WebSocket has %s", first)
		}
	})
}

// The same over HTTP, for a page whose WebSocket is on its way. The new WebSocket is of the
// next person.
func TestFile_StoreRefusesItsSaveWithoutASocket(t *testing.T) {
	s := newEndFileServer(t, nil)
	page, own := s.open(t, "/")
	own.do(t, "set", "note", "PRIVATE")
	s.breakSocket(t, own)
	waitFor(t, "the end of the page", func() bool { return s.h.registry.Count() == 0 })
	done := page.startForm(t, "slow", "text", "PRIVATE", "theme", "PRIVATE")
	receive(t, "the method", s.c.inside)
	s.endInOtherProcess(t)
	page.wantRefused(t)
	next := page.connect(t, "/")
	close(s.c.release)
	wantStatus(t, "the form", receive(t, "the answer", done), http.StatusOK)
	next.expectNothing(t, "the data of the form")
	s.wantNothingPrivate(t, "/")
}

// Another tab saves while the form works, so the store first refuses the save of the form. The
// form ends last, so all its fields count, also on a new WebSocket that takes the form over.
func TestFile_AnotherTabSavesMeanwhile(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		for _, breaks := range []bool{false, true} {
			s := newEndFileServer(t, store)
			page, own := s.open(t, "/")
			own.do(t, "set", "note", "first")
			done := page.startForm(t, "slow", "note", "of the form", "text", "typed")
			receive(t, "the method", s.c.inside)
			shows := own
			if breaks {
				s.breakSocket(t, own)
				shows = page.connect(t, "/")
			}
			_, other := s.open(t, "/")
			other.do(t, "set", "theme", "of the tab")
			close(s.c.release)
			got := receive(t, "the answer", done)
			if breaks {
				wantIn(t, "the new WebSocket", asText(shows.update(t)), "note-of the form", "text-typed", "a.txt")
			} else {
				shows.brought(t, "the form", got)
			}
			wantIn(t, "the store after the form", s.stored(t, "/"), "of the form", `"Theme":""`)
			shows.do(t, "set", "lang", "de")
			wantIn(t, "the store after the next click", s.stored(t, "/"), "of the form", `"Theme":""`, "de")
			shows.wantOpen(t, "the page")
			s.endInOtherProcess(t) // for the next round with the same store
		}
	})
}

// The page connects again while its form signs out. The new WebSocket started with the old
// data, so it closes, but only after the answer. One that comes later is fresh.
func TestEndSession_FileOnANewSocket(t *testing.T) {
	s := newEndFileServer(t, nil)
	page, own := s.open(t, "/")
	own.do(t, "set", "note", "PRIVATE")
	own.send(t, "slow", map[string]any{"text": "PRIVATE"})
	receive(t, "the slow click", s.c.inside)
	done := page.startForm(t, "signOut", "how", "no cookie")
	conn := s.h.registry.GetByGroup("g1")[0]
	waitFor(t, "the form", func() bool { return conn.HasPosted(5) })
	newer := page.connect(t, "/")
	wantIn(t, "the new WebSocket", asText(newer.first), "PRIVATE")
	close(s.c.release)
	wantStatus(t, "the form", receive(t, "the answer", done), http.StatusOK)
	newer.wantClosed(t, "the new WebSocket")
	s.wantNothingPrivate(t, "/")
	page.wantRefused(t)
	if first := asText(page.connect(t, "/").first); strings.Contains(first, "PRIVATE") {
		t.Errorf("a later WebSocket has %s", first)
	}
}

// Core keeps for some seconds what a form changed. After the session ended, no WebSocket gets
// it, also not one with the same page id, as in an embed.
func TestEndSession_NoTakeover(t *testing.T) {
	for _, over := range []string{"WebSocket", "a different tab", "Mount"} {
		t.Run(over, func(t *testing.T) {
			s := newEndFileServer(t, nil)
			page, own := s.open(t, "/")
			other, otherWS := s.open(t, "/other")
			own.brought(t, "the form", page.sendForm(t, 5, "set", "text", "PRIVATE", "note", "PRIVATE"))
			_ = other
			switch over {
			case "WebSocket":
				own.send(t, "signOut", map[string]any{"how": "keep"})
				own.update(t)
				otherWS.wantClosed(t, "the other tab")
			case "a different tab":
				s.breakSocket(t, own)
				waitFor(t, "the end of the page", func() bool { return s.h.registry.Count() == 1 })
				otherWS.do(t, "signOut", "", nil)
				page.wantRefused(t)
			case "Mount":
				s.breakSocket(t, own)
				waitFor(t, "the end of the page", func() bool { return s.h.registry.Count() == 1 })
				s.c.inMount.Store(true)
			}
			first := asText(page.connect(t, "/").first)
			if strings.Contains(first, "PRIVATE") || strings.Contains(first, "a.txt") {
				t.Errorf("the new WebSocket has %s", first)
			}
		})
	}
}

// EndSession stops the Async of a form, and nothing counts it down. The files of the form must
// go all the same.
func TestEndSession_FilesOfStoppedWork(t *testing.T) {
	s := newEndFileServer(t, nil)
	page, own := s.open(t, "/")
	files := func() (n int) {
		_ = filepath.WalkDir(".", func(_ string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				n++
			}
			return nil
		})
		return n
	}
	own.brought(t, "the form", page.sendForm(t, 5, "work"))
	receive(t, "the work", s.c.inside)
	own.send(t, "signOut", nil)
	own.update(t)
	waitFor(t, "the end of the work", func() bool { return s.c.gone.Load() == 2 })
	if n := files(); n != 1 {
		t.Fatalf("%d files before the next form, want 1", n)
	}
	own.brought(t, "the next form", page.sendForm(t, 6, "set", "text", "next"))
	time.Sleep(20 * time.Millisecond)
	if n := files(); n != 1 {
		t.Errorf("%d files, want only the one of the last form", n)
	}
}

// After a redirect to its own page, a page shows what the store had at the second load, and a
// later save writes all fields that it shows.
func TestPostedToOwnPage_AnotherTabSavesMeanwhile(t *testing.T) {
	s := newEndFileServer(t, nil)
	page, own := s.open(t, "/")
	_, other := s.open(t, "/")
	calls := 0
	s.c.mount(func(*endState) error {
		if calls++; calls == 2 { // the first Mount only asks for the right
			s.c.mount(nil)
			other.do(t, "set", "theme", "first")
		}
		return nil
	})
	wantIn(t, "the page after the form", asText(own.brought(t, "the form", page.sendForm(t, 5, "setHere", "note", "a"))), "theme-first")
	other.do(t, "set", "theme", "second")
	own.do(t, "set", "note", "b")
	wantIn(t, "the store", s.stored(t, "/"), `"Theme":"first"`, `"Note":"b"`)
}

// A different server ended the session, and then a form redirects to its own page. The page
// starts again without the old fields, and its next save counts.
func TestPostedToOwnPage_AfterAnEndElsewhere(t *testing.T) {
	s := newEndFileServer(t, nil)
	page, own := s.open(t, "/")
	own.do(t, "set", "note", "PRIVATE")
	s.endInOtherProcess(t)
	got := asText(own.brought(t, "the form", page.sendForm(t, 5, "setHere", "text", "a")))
	if strings.Contains(got, "PRIVATE") {
		t.Errorf("the page has %s", got)
	}
	own.do(t, "set", "note", "b")
	own.wantOpen(t, "the page")
	wantIn(t, "the store", s.stored(t, "/"), `"Note":"b"`)
}

// If Mount fails after a redirect to its own page, the browser gets the redirect, and the page
// has its data as before.
func TestPostedToOwnPage_MountFails(t *testing.T) {
	for i, load := range []string{"first", "second"} {
		t.Run(load, func(t *testing.T) {
			s := newEndFileServer(t, nil)
			page, own := s.open(t, "/")
			calls := 0
			s.c.mount(func(*endState) error {
				if calls++; calls <= i+1 { // one more, because the first Mount only asks for the right
					return nil
				}
				return errors.New("not now")
			})
			wantStatus(t, "the form", page.sendForm(t, 5, "setHere", "text", "kept"), http.StatusSeeOther)
			own.send(t, "set", map[string]any{"note": "a"})
			wantIn(t, "the next update", asText(own.update(t)), "text-kept")
		})
	}
}

// contextStore notes what each Get sees of the request, for example the tenant that
// middleware put there.
type contextStore struct {
	SessionStore
	seen chan any
}

type tenantKey struct{}

func (s contextStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	if page != openedPageName { // no request reads the list of the open pages
		s.seen <- ctx.Value(tenantKey{})
	}
	return s.SessionStore.Get(ctx, session, page)
}

// A redirect to its own page loads the stored fields as a page load does, so the store sees the
// values of the form, and not those of the WebSocket.
func TestPostedToOwnPage_ContextOfTheStore(t *testing.T) {
	t.Chdir(t.TempDir())
	store := contextStore{newTableStore(), make(chan any, 100)}
	srv, _, h := setupTopicServerH(t, &panelController{}, AsState(&panelState{}), panelPage,
		WithAuthenticator(headerGroupAuth{}), WithSessionStore(store), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	useOwnProcess(t, h.(*liveHandler))
	core := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		core.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tenantKey{}, r.Method)))
	})
	p := loadPageOf(t, srv, "/", "g1")
	ws := p.connect(t, "/")
	for len(store.seen) > 0 {
		<-store.seen
	}
	ws.brought(t, "the file", p.saveTo(t, 1, "/"))
	if len(store.seen) == 0 {
		t.Fatal("the page did not load its stored fields")
	}
	for len(store.seen) > 0 {
		if got := <-store.seen; got != http.MethodPost {
			t.Errorf("the store saw the value %v, want the one of the form", got)
		}
	}
}

// gateState holds the render of its page until the work of the form has looked at its Context.
type gateState struct{ Holds bool }

func (s gateState) Gate() string {
	if s.Holds {
		select {
		case <-gateSeen:
		case <-time.After(5 * time.Second):
		}
	}
	return "open"
}

var gateSeen = make(chan struct{}, 1)

type gateController struct{ seen chan any }

func (c gateController) Mount(s gateState, ctx *Context) (gateState, error) {
	s.Holds = ctx.GetString("holds") != ""
	return s, nil
}

func (c gateController) Save(s gateState, ctx *Context) (gateState, error) {
	Async(ctx, func(context.Context) (int, error) {
		c.seen <- ctx.Value(tenantKey{})
		gateSeen <- struct{}{}
		return 0, nil
	}, func(gateState, int, error) (gateState, error) { return gateState{}, nil })
	return s, ctx.Redirect("/?holds=1", http.StatusSeeOther)
}

// The Async of a form starts before the page renders again. It already sees no value of the
// request, which a router can use for a different user.
func TestPostedToOwnPage_ContextOfTheWork(t *testing.T) {
	t.Chdir(t.TempDir())
	c := gateController{make(chan any, 1)}
	srv, _, h := setupTopicServerH(t, c, AsState(&gateState{}), `<p>{{.Gate}}</p>`,
		WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	useOwnProcess(t, h.(*liveHandler))
	core := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		core.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tenantKey{}, r.Method)))
	})
	p := loadPageOf(t, srv, "/", "g1")
	ws := p.connect(t, "/")
	ws.brought(t, "the form", p.saveFile("save", 1))
	if got := receive(t, "the work", c.seen); got != http.MethodGet {
		t.Errorf("the work sees the value %v, want the one of the WebSocket", got)
	}
}

// tenantController loads its rows for the tenant that a middleware put into the request.
type tenantController struct {
	tenants chan any
	saving  chan struct{}
	release chan struct{}
}

type tenantState struct{ Rows []string }

func (c tenantController) Mount(s tenantState, ctx *Context) (tenantState, error) {
	c.tenants <- ctx.Value(tenantKey{})
	tenant, _ := ctx.Value(tenantKey{}).(string)
	s.Rows = []string{"row of " + tenant}
	return s, nil
}

func (c tenantController) Save(s tenantState, _ *Context) (tenantState, error) {
	c.saving <- struct{}{}
	<-c.release
	s.Rows = []string{"saved"}
	return s, nil
}

// The Mount that a new WebSocket runs for a form that ended late has the values of its request.
func TestPostedForm_ContextOfTheMountAfterABreak(t *testing.T) {
	t.Chdir(t.TempDir())
	c := tenantController{make(chan any, 20), make(chan struct{}), make(chan struct{})}
	srv, _, h := setupTopicServerH(t, c, AsState(&tenantState{}), `<p>{{range .Rows}}{{.}}{{end}}</p>`,
		WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	useOwnProcess(t, h.(*liveHandler))
	core := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		core.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tenantKey{}, "acme")))
	})
	p := loadPageOf(t, srv, "/", "g1")
	ws := p.connect(t, "/")
	done := p.startForm(t, "save")
	receive(t, "the form", c.saving)
	conn := h.(*liveHandler).registry.GetByGroup("g1")[0]
	_ = ws.ws.Close()
	receive(t, "the end of the connection", conn.Left())
	p.connect(t, "/")
	for len(c.tenants) > 0 {
		<-c.tenants
	}
	close(c.release)
	receive(t, "the answer", done)
	if got := receive(t, "the second Mount", c.tenants); got != "acme" {
		t.Errorf("Mount sees the value %v, want the one of the WebSocket", got)
	}
}
