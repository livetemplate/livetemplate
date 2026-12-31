package livetemplate

import (
	"bytes"
	"context"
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
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/alicebob/miniredis/v2"
	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
)

type endState struct {
	Note  string `lvt:"persist"`
	Theme string `lvt:"persist"`
	Lang  string `lvt:"persist,sync"`
	Text  string
}

const endPageText = `<p>{{printf "note-%s" .Note}} {{printf "theme-%s" .Theme}} {{printf "text-%s" .Text}}</p><i>{{if .lvt.Pending}}loading{{else}}idle{{end}}</i><b>{{.lvt.Error "_general"}}</b>` +
	`<ul>{{range .lvt.Uploads "doc"}}<li>{{.ClientName}}</li>{{end}}</ul>`

// endController signs out in each way that an app can.
type endController struct {
	inside  chan string
	release chan struct{}
	inMount atomic.Bool
	inOpen  atomic.Pointer[func(*endState) error] // Mount calls it
	mounts  atomic.Int32
	late    chan func() error
	seen    atomic.Int32 // Publish came to a page
	gone    atomic.Int32 // work that core stopped
}

func newEndController() *endController {
	return &endController{inside: make(chan string, 10), release: make(chan struct{}), late: make(chan func() error, 10)}
}

func (c *endController) Mount(s endState, ctx *Context) (endState, error) {
	c.mounts.Add(1)
	if c.inMount.Load() {
		if ctx.IsInitialMount() {
			c.late <- ctx.EndSession
		}
		return endState{Text: "mounted"}, ctx.EndSession()
	}
	if open := c.inOpen.Load(); open != nil {
		if err := (*open)(&s); err != nil {
			return s, err
		}
	}
	return s, ctx.Subscribe(ctx.SelfTopic())
}

// mount gives Mount more to do.
func (c *endController) mount(f func(*endState) error) {
	if f == nil {
		c.inOpen.Store(nil)
		return
	}
	c.inOpen.Store(&f)
}

// SetHere is Set, and then the page shows what a new load of it has.
func (c *endController) SetHere(s endState, ctx *Context) (endState, error) {
	s, _ = c.Set(s, ctx)
	return s, ctx.Redirect("/", http.StatusSeeOther)
}

func (c *endController) Set(s endState, ctx *Context) (endState, error) {
	for name, field := range map[string]*string{"note": &s.Note, "theme": &s.Theme, "lang": &s.Lang, "text": &s.Text} {
		if ctx.Has(name) {
			*field = ctx.GetString(name)
		}
	}
	return s, nil
}

func (c *endController) Slow(s endState, ctx *Context) (endState, error) {
	c.inside <- "slow"
	<-c.release
	return c.Set(s, ctx)
}

func (c *endController) Seen(s endState, _ *Context) (endState, error) {
	c.seen.Add(1)
	return s, nil
}

func (c *endController) Fail(s endState, _ *Context) (endState, error) {
	return s, errors.New("PRIVATE message")
}

func (c *endController) UploadDirectComplete(s endState, ctx *Context) (endState, error) {
	for _, e := range ctx.GetCompletedUploads("direct") {
		s.Note = e.ClientName
	}
	return s, nil
}

// SignOut takes the ways from the browser.
func (c *endController) SignOut(s endState, ctx *Context) (endState, error) {
	how := ctx.GetString("how")
	cookie := func() { _ = ctx.SetCookie(&http.Cookie{Name: "login", MaxAge: -1}) } // an error on a WebSocket
	if strings.Contains(how, "cookie first") {
		cookie()
	}
	c.late <- ctx.EndSession
	if strings.Contains(how, "after the work") {
		close(c.release)
		time.Sleep(100 * time.Millisecond) // the result now waits for the end of this action
	}
	if err := ctx.EndSession(); err != nil {
		return s, err
	}
	if !strings.Contains(how, "cookie first") && !strings.Contains(how, "no cookie") {
		cookie()
	}
	if strings.Contains(how, "publish") {
		if err := ctx.Publish(ctx.SelfTopic(), "seen", nil); err != nil {
			return s, err
		}
	}
	switch {
	case strings.Contains(how, "error"):
		return s, errors.New("not today")
	case strings.Contains(how, "panic"):
		panic("not today")
	case strings.Contains(how, "keep"):
		s.Text = "bye"
		return s, nil
	case strings.Contains(how, "own page"):
		ctx.SetFlash("ok", "signed out")
		return endState{Text: "bye"}, ctx.Redirect("/", http.StatusSeeOther)
	case strings.Contains(how, "leave"):
		return endState{}, ctx.Redirect("/next", http.StatusSeeOther)
	}
	return endState{Text: "bye"}, nil
}

// Work starts an Async and a Stream. Both have the note of the user.
func (c *endController) Work(s endState, ctx *Context) (endState, error) {
	note := s.Note
	Async(ctx, func(work context.Context) (string, error) {
		c.inside <- "async"
		select {
		case <-work.Done():
			c.gone.Add(1)
		case <-c.release:
		}
		return "result of " + note, nil
	}, func(s endState, result string, _ error) (endState, error) {
		s.Text = result
		c.late <- ctx.EndSession
		return s, nil
	})
	Stream(ctx, "feed", func(feed context.Context) (<-chan string, error) {
		context.AfterFunc(feed, func() { c.gone.Add(1) })
		return make(chan string), nil
	}, func(s endState, event string) (endState, error) { return s, nil })
	return s, nil
}

func (c *endController) OnUpload(_ *UploadPart, ctx *Context) error {
	c.late <- ctx.EndSession
	return ctx.EndSession()
}

type endServer struct {
	*httptest.Server
	c     *endController
	h     *liveHandler
	store SessionStore
}

func newEndServer(t *testing.T, store SessionStore, opts ...Option) *endServer {
	t.Helper()
	c := newEndController()
	if store != nil {
		opts = append(opts, WithSessionStore(store))
	}
	srv, _, h := setupTopicServerH(t, c, AsState(&endState{}), endPageText, append([]Option{WithAuthenticator(headerGroupAuth{}),
		WithUpload("direct", UploadConfig{Mode: UploadModeDirect, External: uniqueAddress{}, MaxFileSize: 100})}, opts...)...)
	s := &endServer{srv, c, h.(*liveHandler), h.(*liveHandler).config.SessionStore}
	useOwnProcess(t, s.h)
	return s
}

func useOwnProcess(t *testing.T, h *liveHandler) {
	p, isOld := endProcesses.LoadOrStore(t.Name(), &process{name: t.Name()})
	if !isOld {
		t.Cleanup(func() { endProcesses.Delete(t.Name()) })
	}
	p.(*process).add(h)
}

// endProcesses has a process for each test, because EndSession also uses the stores of the
// other handlers, and those of a different test can be closed.
var endProcesses sync.Map

// alone makes the handler a server of its own. In a test, all are in one process. The other
// handlers stay there, because they can belong to a parallel test.
func (s *endServer) alone(name string) *endServer {
	s.h.process.mu.Lock()
	s.h.process.handlers = slices.DeleteFunc(s.h.process.handlers, func(h weak.Pointer[liveHandler]) bool { return h.Value() == s.h })
	s.h.process.mu.Unlock()
	(&process{name: name}).add(s.h)
	return s
}

func (s *endServer) open(t *testing.T, path string) (*browserPage, *tab) {
	t.Helper()
	p := loadPageOf(t, s.Server, path, "g1")
	return p, p.connect(t, path)
}

// load gives the text of a page as the next person sees it.
func (s *endServer) load(t *testing.T, path string) string {
	t.Helper()
	return loadPageOf(t, s.Server, path, "g1").text
}

// stored gives all that the store has for the session, without the marks.
func (s *endServer) stored(t *testing.T, paths ...string) (all string) {
	t.Helper()
	for _, path := range paths {
		all += string(inStore(t, s.store, path).data)
	}
	return all
}

func (tb *tab) wantClosed(t *testing.T, what string) {
	t.Helper()
	select {
	case got := <-tb.closed:
		if got != WSCloseSessionEnded {
			t.Errorf("%s: the close code is %d, want %d", what, got, WSCloseSessionEnded)
		}
	case <-time.After(3 * time.Second):
		t.Errorf("%s: the tab is still open", what)
	}
}

func (tb *tab) wantOpen(t *testing.T, what string) {
	t.Helper()
	select {
	case code := <-tb.closed:
		t.Errorf("%s: the tab closed with code %d", what, code)
	case <-time.After(150 * time.Millisecond):
	}
}

// The sign-out over each transport and with each end of the method. The next person sees
// nothing, the other tabs load again, and the page of the action works on.
func TestEndSession(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	hows := []string{"cookie first", "cookie last", "publish", "error", "panic", "keep"}
	for _, over := range []string{"WebSocket", "file beside a WebSocket", "JSON", "form without JavaScript"} {
		for _, how := range hows {
			t.Run(over+"/"+how, func(t *testing.T) {
				t.Parallel()
				withEachStore(t, func(t *testing.T, store SessionStore) {
					s := newEndServer(t, store, WithUpload("doc", UploadConfig{MaxFileSize: 1000}))
					_, other := s.open(t, "/other")
					other.do(t, "set", "note", "PRIVATE-other")
					page, own := s.open(t, "/")
					own.do(t, "set", "note", "PRIVATE")
					own.do(t, "set", "theme", "dark")

					answer := ""
					var header http.Header
					switch over {
					case "WebSocket":
						own.send(t, "signOut", map[string]any{"how": how})
						answer = asText(own.update(t))
					case "file beside a WebSocket":
						body, contentType := fileForm("signOut", "a.txt", 5)
						got := page.sendFileTo(t.Context(), "/?how="+url.QueryEscape(how), bytes.NewReader(body), contentType, 7)
						header = got.header
						answer = asText(own.brought(t, how, got))
					case "JSON":
						res, body := page.do(t, http.MethodPost, "/", strings.NewReader(url.Values{"lvt-action": {"signOut"}, "how": {how}}.Encode()), http.Header{
							"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"application/json"}, pageHeader: {page.token}})
						answer, header = body, res.Header
					default:
						res, body := page.do(t, http.MethodPost, "/", strings.NewReader(url.Values{"lvt-action": {"signOut"}, "how": {how}}.Encode()), http.Header{
							"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}, "Referer": {s.URL + "/"}})
						answer, header = body, res.Header
						if fails := how == "error" || how == "panic"; !fails && res.StatusCode != http.StatusSeeOther {
							t.Errorf("status %d", res.StatusCode)
						}
					}
					if header != nil && !strings.HasPrefix(header.Get("Set-Cookie"), "login=") && !strings.Contains(strings.Join(header.Values("Set-Cookie"), " "), "login=") {
						t.Errorf("the answer has no cookie of the sign-out: %v", header)
					}
					if header != nil && header.Get("Clear-Site-Data") != `"prefetchCache"` {
						t.Errorf("the browser keeps the pages that it fetched before: %v", header)
					}
					if how == "error" {
						wantIn(t, "the answer", answer, "not today")
					} else if over != "form without JavaScript" && how != "panic" {
						wantIn(t, "the answer", answer, "text-bye")
					}
					other.wantClosed(t, "the other tab")
					if got := s.stored(t, "/", "/other"); strings.Contains(got, "PRIVATE") || strings.Contains(got, "dark") {
						t.Errorf("the store has %s", got)
					}
					for _, path := range []string{"/", "/other"} {
						wantPage(t, s.load(t, path), "note- theme- text-")
					}
					if how == "publish" {
						// A worker runs the other page, maybe after the answers above.
						for end := time.Now().Add(5 * time.Second); s.c.seen.Load() == 0 && time.Now().Before(end); {
							time.Sleep(time.Millisecond)
						}
						if s.c.seen.Load() == 0 {
							t.Error("the Publish did not reach the other tab")
						}
					}
					if over == "WebSocket" || over == "file beside a WebSocket" {
						own.wantOpen(t, "the page of the action")
						own.send(t, "set", map[string]any{"text": "later"})
						wantIn(t, "the next click", asText(own.update(t)), "text-later")
						if got := s.stored(t, "/", "/other"); strings.Contains(got, "PRIVATE") {
							t.Errorf("after the next click, the store has %s", got)
						}
					} else {
						own.wantClosed(t, "a tab that core cannot tell from others")
					}
				})
			})
		}
	}
}

// The answer has the cookie of the sign-out. A tab that loads before the browser has it is
// still signed in, so the other tabs close after the answer.
func TestEndSession_AnswerFirst(t *testing.T) {
	for _, over := range []string{"form without JavaScript", "JSON", "file beside a WebSocket", "redirect"} {
		t.Run(over, func(t *testing.T) {
			t.Chdir(t.TempDir())
			s := newEndServer(t, nil, WithUpload("doc", UploadConfig{MaxFileSize: 1000}))
			page, own := s.open(t, "/")
			_, other := s.open(t, "/")
			own.do(t, "set", "lang", "de") // the sign-out empties it, and its tab sync would close the tab too early
			other.update(t)
			writing, goOn := make(chan struct{}), make(chan struct{})
			core := s.Config.Handler
			s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					w = &slowAnswer{ResponseWriter: w, wait: sync.OnceFunc(func() { close(writing); <-goOn })}
				}
				core.ServeHTTP(w, r)
			})
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				switch over {
				case "file beside a WebSocket":
					page.saveFile("signOut", 5)
				case "JSON":
					page.post(t, "/", "signOut", "", "")
				default:
					how := ""
					if over == "redirect" {
						how = "&how=leave"
					}
					page.do(t, http.MethodPost, "/", strings.NewReader("lvt-action=signOut"+how), http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}})
				}
			}()
			receive(t, "the answer", writing)
			other.wantOpen(t, "before the answer")
			close(goOn)
			receive(t, "the end of the request", ended)
			other.wantClosed(t, "after the answer")
		})
	}
}

type slowAnswer struct {
	http.ResponseWriter
	wait func()
}

func (w *slowAnswer) WriteHeader(code int) { w.wait(); w.ResponseWriter.WriteHeader(code) }
func (w *slowAnswer) Write(b []byte) (int, error) {
	w.wait()
	return w.ResponseWriter.Write(b)
}
func (w *slowAnswer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// The page of the action stores only what changes after the end, also beside the record of
// the next person.
func TestEndSession_NextClick(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		s := newEndServer(t, store)
		for _, over := range []string{"WebSocket", "HTTP"} {
			page, own := s.open(t, "/")
			own.do(t, "set", "note", "PRIVATE")
			own.do(t, "set", "theme", "dark")
			signOut := func() { own.do(t, "signOut", "how", "keep") } // the page still shows the old fields
			if over == "HTTP" {
				signOut = func() { page.post(t, "/", "signOut", "how", "keep") }
			}
			signOut()
			if got := s.stored(t, "/"); got != "" {
				t.Errorf("%s: the store has %s after the end", over, got)
			}
			if over == "HTTP" {
				page.post(t, "/", "set", "note", "next")
				wantPage(t, s.load(t, "/"), "note-next theme- text-")
				deleteSession(t, store)
				continue
			}
			own.do(t, "set", "text", "x")
			if got := s.stored(t, "/"); got != "" {
				t.Errorf("a click that changes no stored field stores %s", got)
			}
			own.do(t, "set", "theme", "light")
			wantPage(t, s.load(t, "/"), "note- theme-light text-")

			// The next person opens a tab. The page of the action changes one more field.
			_, next := s.open(t, "/")
			next.do(t, "set", "note", "next")
			own.do(t, "set", "theme", "blue")
			wantPage(t, s.load(t, "/"), "note-next theme-blue text-")

			// The same, but the next person is the first who stores something.
			own.do(t, "signOut", "how", "keep")
			next.wantClosed(t, "the second sign-out")
			_, next = s.open(t, "/")
			next.do(t, "set", "note", "next") // as the note of the page, or not
			own.do(t, "set", "theme", "red")
			wantPage(t, s.load(t, "/"), "note-next theme-red text-")
			own.do(t, "signOut", "", nil)
			deleteSession(t, store)
		}
	})
}

// waitingStore waits in Delete.
type waitingStore struct {
	SessionStore
	inside, release chan struct{}
}

func (s waitingStore) Delete(ctx context.Context, session string) error {
	s.inside <- struct{}{}
	<-s.release
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.SessionStore.Delete(ctx, session)
}

// The browser leaves between the two calls to the store.
func TestEndSession_BrowserLeaves(t *testing.T) {
	store := waitingStore{newTableStore(), make(chan struct{}), make(chan struct{})}
	s := newEndServer(t, store)
	page, other := s.open(t, "/")
	other.do(t, "set", "note", "PRIVATE")
	ctx, leave := context.WithCancel(t.Context())
	go page.sendFileTo(ctx, "/", strings.NewReader("lvt-action=signOut"), "application/x-www-form-urlencoded", 0)
	receive(t, "Delete", store.inside)
	leave()
	time.Sleep(50 * time.Millisecond) // until net/http sees it
	close(store.release)
	other.wantClosed(t, "the other tab")
	if got := s.stored(t, "/"); strings.Contains(got, "PRIVATE") {
		t.Errorf("the store has %s", got)
	}
}

// failingEnd has an error in one of the calls.
type failingEnd struct {
	SessionStore
	set, delete, get atomic.Bool
}

func (s *failingEnd) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	if s.get.Load() {
		return nil, 0, errBroken
	}
	return s.SessionStore.Get(ctx, session, page)
}

var errBroken = errors.New("10.0.0.7: no connection")

func (s *failingEnd) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	if s.set.Load() {
		return false, errBroken
	}
	return s.SessionStore.Set(ctx, session, page, data, old, new)
}

func (s *failingEnd) Delete(ctx context.Context, session string) error {
	if s.delete.Load() {
		return errBroken
	}
	return s.SessionStore.Delete(ctx, session)
}

// If the store fails, the session is not over: the page says it, and no tab closes.
func TestEndSession_StoreFails(t *testing.T) {
	t.Parallel()
	for _, call := range []string{"Set", "Delete"} {
		t.Run(call, func(t *testing.T) {
			store := &failingEnd{SessionStore: newTableStore()}
			s := newEndServer(t, store)
			_, own := s.open(t, "/")
			_, other := s.open(t, "/other")
			own.do(t, "set", "note", "kept")
			store.set.Store(call == "Set")
			store.delete.Store(call == "Delete")
			own.send(t, "signOut", nil)
			answer := asText(own.update(t))
			wantIn(t, "the answer", answer, "The session did not end. Please try again.")
			if strings.Contains(answer, "10.0.0.7") {
				t.Errorf("the user sees the error of the store: %s", answer)
			}
			other.wantOpen(t, "after an error")
			store.set.Store(false)
			store.delete.Store(false)
			own.do(t, "set", "theme", "dark")
			wantPage(t, s.load(t, "/"), "note-kept theme-dark text-")
		})
	}
}

// A sign-out in one handler reaches the pages of the other one, if both are of one session.
func TestEndSession_OtherHandler(t *testing.T) {
	t.Parallel()
	cookies := func(name string) *CookieAuthenticator {
		return NewCookieAuthenticator(name, func(context.Context, string) (string, error) { return "alice", nil })
	}
	_, mr := newRedisStore(t)
	redisStore := func() Option {
		return WithSessionStore(redisStoreWith(t, redis.NewClient(&redis.Options{Addr: mr.Addr()})))
	}
	memory := NewMemorySessionStore()
	shared := cookies("login")
	for name, c := range map[string]struct {
		a, b    []Option
		reaches bool
	}{
		"one store":                          {[]Option{WithSessionStore(memory)}, []Option{WithSessionStore(memory)}, true},
		"two values for one Redis":           {[]Option{redisStore()}, []Option{redisStore()}, true},
		"default stores":                     {nil, nil, true},
		"default stores, one Authenticator":  {[]Option{WithAuthenticator(shared)}, []Option{WithAuthenticator(shared)}, true},
		"default stores, one cookie name":    {[]Option{WithAuthenticator(cookies("login"))}, []Option{WithAuthenticator(cookies("login"))}, true},
		"default stores, two cookie names":   {[]Option{WithAuthenticator(cookies("login"))}, []Option{WithAuthenticator(cookies("admin"))}, false},
		"default stores, two kinds of login": {[]Option{WithAuthenticator(cookies("login"))}, []Option{WithAuthenticator(headerGroupAuth{})}, true}, // with one name for the session
		"two memory stores of the app":       {[]Option{WithSessionStore(NewMemorySessionStore())}, []Option{WithSessionStore(NewMemorySessionStore())}, true},
	} {
		t.Run(name, func(t *testing.T) {
			// The browser has the cookie of core and of both logins, and the header is the name of
			// its group. So both handlers have an equal name for the session.
			jar := &sameUser{cookie: "livetemplate-id=anon-1; login=x; admin=x", group: "user:alice"}
			a, b := newEndServer(t, nil, append([]Option{WithAuthenticator(&AnonymousAuthenticator{})}, c.a...)...), newEndServer(t, nil, append([]Option{WithAuthenticator(&AnonymousAuthenticator{})}, c.b...)...)
			for _, s := range []*endServer{a, b} {
				s.Server = jar.serve(t, s.h)
			}
			_, own := a.open(t, "/")
			_, other := b.open(t, "/")
			other.do(t, "set", "note", "PRIVATE")
			own.do(t, "signOut", "", nil)
			if !c.reaches {
				other.wantOpen(t, "a different app")
				wantPage(t, b.load(t, "/"), "note-PRIVATE theme- text-")
				return
			}
			other.wantClosed(t, "the tab of the other handler")
			wantPage(t, b.load(t, "/"), "note- theme- text-")
			own.wantOpen(t, "the page of the action")
		})
	}
}

// sameUser adds the cookies of a user to each request.
type sameUser struct{ cookie, group string }

func (u *sameUser) serve(t *testing.T, h http.Handler) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Cookie", u.cookie)
		r.Header.Set("X-Group", u.group)
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// loginController is the example in docs/references/authentication.md.
type loginController struct{ auth *CookieAuthenticator }

type loginState struct {
	User string
	Note string `lvt:"persist"`
}

func (loginController) Mount(s loginState, ctx *Context) (loginState, error) {
	s.User = ctx.UserID()
	return s, nil
}

func (loginController) Set(s loginState, ctx *Context) (loginState, error) {
	s.Note = ctx.GetString("note")
	return s, nil
}

func (c loginController) Login(s loginState, ctx *Context) (loginState, error) {
	if err := c.auth.SignIn(ctx, ctx.GetString("name")); err != nil {
		return s, err
	}
	return s, ctx.Redirect("/", http.StatusSeeOther)
}

func (c loginController) Logout(s loginState, ctx *Context) (loginState, error) {
	if err := c.auth.SignOut(ctx); err != nil {
		return s, err
	}
	if err := ctx.EndSession(); err != nil {
		return s, err
	}
	return loginState{}, ctx.Redirect("/", http.StatusSeeOther)
}

// The user signs out on one of two devices. The other one stays signed in and starts fresh.
func TestEndSession_CookieLogin(t *testing.T) {
	auth := NewCookieAuthenticator("login", func(_ context.Context, token string) (string, error) { return token, nil })
	store, fails := newAppStore(), atomic.Bool{}
	store.before = func(int32) error {
		if fails.Load() {
			return errors.New("no store")
		}
		return nil
	}
	srv, _, h := setupTopicServerH(t, loginController{auth}, AsState(&loginState{}), `<p>user-{{.User}} note-{{.Note}}</p>`, WithAuthenticator(auth), WithSessionStore(store))
	useOwnProcess(t, h.(*liveHandler))
	device := func() (post func(form url.Values) string, open func() *tab) {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		browser := &http.Client{Jar: jar}
		address, _ := url.Parse(srv.URL)
		name := "" // of the page
		post = func(form url.Values) string {
			t.Helper()
			req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(form.Encode()))
			if form == nil { // a load
				req, _ = http.NewRequest(http.MethodGet, srv.URL, nil)
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Accept", "text/html")
			res, err := browser.Do(req) // follows the redirect, as a browser does
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			page, _ := io.ReadAll(res.Body)
			name = nameInHTML(string(page))
			return string(page)
		}
		return post, func() *tab {
			t.Helper()
			header := http.Header{}
			for _, c := range jar.Cookies(address) {
				header.Add("Cookie", c.String())
			}
			return dialTab(t, "ws"+strings.TrimPrefix(srv.URL, "http")+"/?"+pageParam+"="+name, header)
		}
	}
	post, _ := device()
	postThere, openThere := device()
	wantIn(t, "device 1", post(url.Values{"lvt-action": {"login"}, "name": {"alice"}}), "user-alice")
	wantIn(t, "device 2", postThere(url.Values{"lvt-action": {"login"}, "name": {"alice"}}), "user-alice")
	there := openThere()
	there.do(t, "set", "note", "PRIVATE")
	wantIn(t, "before", post(url.Values{"lvt-action": {"set"}, "note": {"PRIVATE"}}), "user-alice note-PRIVATE")

	wantIn(t, "after the sign-out", post(url.Values{"lvt-action": {"logout"}}), "user- note-<")
	there.wantClosed(t, "the tab on device 2")
	wantIn(t, "device 2 loads again", postThere(nil), "user-alice note-<")
	wantIn(t, "device 2 connects again", asText(openThere().first), `"0":"alice","1":""`)
	wantIn(t, "alice comes back", post(url.Values{"lvt-action": {"login"}, "name": {"alice"}}), "user-alice note-<")

	fails.Store(true)
	post(url.Values{"lvt-action": {"logout"}})
	wantIn(t, "after a sign-out while the store gives no answer", post(url.Values{"lvt-action": {"set"}, "note": {"x"}}), "user- ")
}

// Two apps in one process or with one Redis for messages can both have a user alice. The
// sign-out of one says nothing about the other.
func TestEndSession_OtherApp(t *testing.T) {
	_, mr := newRedisStore(t)
	broadcaster := func() Option {
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		return WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client))
	}
	for name, elsewhere := range map[string]bool{"one process": false, "one Redis for messages": true} {
		t.Run(name, func(t *testing.T) {
			a, b := newEndServer(t, nil, WithAuthenticator(alice{"a"}), broadcaster()), newEndServer(t, nil, WithAuthenticator(alice{"b"}), broadcaster())
			if elsewhere {
				a.alone("a")
				b.alone("b")
			}
			_, own := a.open(t, "/")
			_, other := b.open(t, "/")
			other.do(t, "set", "note", "of the other app")
			other.do(t, "signOut", "how", "keep") // its store has a mark of its own
			own.do(t, "signOut", "", nil)
			other.wantOpen(t, "the other app")
			own.wantOpen(t, "the page of the action")
		})
	}
}

type alice struct{ app string }

func (alice) Identify(*http.Request) (string, error)                { return "alice", nil }
func (alice) GetSessionGroup(*http.Request, string) (string, error) { return "alice", nil }

// endServers gives two servers with one Redis.
func endServers(t *testing.T, withBroadcaster bool) (a, b *endServer) {
	t.Helper()
	_, mr := newRedisStore(t)
	servers := []*endServer{nil, nil}
	for i := range servers {
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		opts := []Option{}
		if withBroadcaster {
			opts = append(opts, WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client)))
		}
		servers[i] = newEndServer(t, redisStoreWith(t, client), opts...).alone(fmt.Sprint("server ", i))
	}
	return servers[0], servers[1]
}

func TestEndSession_OtherServer(t *testing.T) {
	a, b := endServers(t, true)
	_, own := a.open(t, "/")
	_, other := b.open(t, "/other")
	stranger := loadPageOf(t, b.Server, "/", "g2").connect(t, "/")
	other.do(t, "set", "note", "PRIVATE")
	own.do(t, "signOut", "", nil)
	other.wantClosed(t, "the tab on the other server")
	wantPage(t, b.load(t, "/other"), "note- theme- text-")
	own.wantOpen(t, "the page of the action")
	stranger.wantOpen(t, "a different session")

	// A tab that opens after the message stays open.
	_, next := b.open(t, "/other")
	next.do(t, "set", "note", "next")
	next.wantOpen(t, "the next person")
	wantPage(t, a.load(t, "/other"), "note-next theme- text-")
}

// Each handler of one process has a broadcaster of its own, so the message comes back to the
// process. It must not close the page of the action.
func TestEndSession_MessageComesBack(t *testing.T) {
	a, b := endServers(t, true)
	b.h.process.handlers = nil
	a.h.process.add(b.h)
	_, own := a.open(t, "/")
	_, other := b.open(t, "/other")
	own.do(t, "signOut", "", nil)
	other.wantClosed(t, "the tab of the other handler")
	own.wantOpen(t, "the page of the action")
}

// If a server cannot read the mark, its tab closes too: to load a page again costs less than
// to show the data of a user who signed out.
func TestEndSession_NoAnswerForMark(t *testing.T) {
	store := &failingEnd{SessionStore: newTableStore()}
	a, b := newEndServer(t, store.SessionStore), newEndServer(t, store)
	_, own := a.open(t, "/")
	_, other := b.open(t, "/other")
	store.get.Store(true)
	own.do(t, "signOut", "", nil)
	other.wantClosed(t, "the tab of the handler without its store")
}

// Without messages, a tab on a different server loads again after its next save.
func TestEndSession_WithoutBroadcaster(t *testing.T) {
	a, b := endServers(t, false)
	_, own := a.open(t, "/")
	_, other := b.open(t, "/other")
	other.do(t, "set", "note", "PRIVATE")
	own.do(t, "signOut", "", nil)
	other.wantOpen(t, "before the next click")
	other.do(t, "set", "theme", "dark") // its answer still comes
	other.wantClosed(t, "after the next click")
	wantPage(t, b.load(t, "/other"), "note- theme- text-")
	page, _ := b.open(t, "/other")
	own.do(t, "signOut", "", nil)
	page.wantGone(t, http.MethodPost, "set")
	page.wantRefused(t)
	wantIn(t, "a post after the end", page.post(t, "/other", "set", "text", "x"), "text-x")
}

// A click of a different tab runs during the sign-out. Its save finds the mark.
func TestEndSession_SaveOnItsWay(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		s := newEndServer(t, store)
		_, own := s.open(t, "/")
		_, other := s.open(t, "/other")
		other.do(t, "set", "note", "PRIVATE")
		other.send(t, "slow", map[string]any{"theme": "PRIVATE"})
		receive(t, "the slow action", s.c.inside)
		own.do(t, "signOut", "", nil)
		close(s.c.release)
		other.wantClosed(t, "the other tab")
		waitFor(t, "the end of the slow action", func() bool { return len(s.h.registry.GetByGroup("g1")) == 1 })
		if got := s.stored(t, "/", "/other"); strings.Contains(got, "PRIVATE") {
			t.Errorf("the store has %s", got)
		}
		wantPage(t, s.load(t, "/other"), "note- theme- text-")
	})
}

// In Mount, EndSession does the same as in an action, and the page of this Mount works on.
func TestEndSession_Mount(t *testing.T) {
	t.Parallel()
	withEachStore(t, func(t *testing.T, store SessionStore) {
		s := newEndServer(t, store)
		_, other := s.open(t, "/other")
		other.do(t, "set", "note", "PRIVATE")
		s.c.inMount.Store(true)
		page, own := s.open(t, "/")
		wantPage(t, page.text, "note- theme- text-mounted")
		other.wantClosed(t, "after Mount")
		if got := s.stored(t, "/", "/other"); strings.Contains(got, "PRIVATE") {
			t.Errorf("the store has %s", got)
		}
		s.c.inMount.Store(false)
		_, other = s.open(t, "/other")
		s.c.inMount.Store(true)
		own.do(t, actionNavigate, "q", "1")
		other.wantClosed(t, "after Mount for a link")
		own.wantOpen(t, "the page of the link")
		own.do(t, "set", "theme", "dark")
		wantIn(t, "the store", s.stored(t, "/"), `"Theme":"dark"`)
		if err := receive(t, "the Context of Mount", s.c.late)(); !errors.Is(err, errEndLate) {
			t.Errorf("EndSession after Mount: %v", err)
		}
		s.c.inMount.Store(false)
		wantPage(t, s.load(t, "/other"), "note- theme- text-")
	})
}

// The session ends after the new page read the store. Mount changes a field, and the store
// refuses it, so the page closes and the client loads it again.
func TestEndSession_WhileAPageOpens(t *testing.T) {
	withEachStore(t, func(t *testing.T, store SessionStore) {
		s := newEndServer(t, store)
		page, own := s.open(t, "/")
		own.do(t, "set", "note", "PRIVATE")
		s.c.mount(func(st *endState) error {
			s.endInOtherProcess(t)
			st.Theme = "of Mount"
			return nil
		})
		page.connect(t, "/").wantClosed(t, "the new page")
		s.c.mount(nil)
		if got := s.stored(t, "/"); strings.Contains(got, "PRIVATE") || strings.Contains(got, "of Mount") {
			t.Errorf("the store has %s", got)
		}
	})
}

func TestEndSession_LateCall(t *testing.T) {
	s := newEndServer(t, nil)
	_, own := s.open(t, "/")
	_, other := s.open(t, "/other")
	own.do(t, "work", "", nil)
	receive(t, "the work", s.c.inside)
	close(s.c.release)
	own.update(t) // the result of the Async
	if err := receive(t, "the Context of the action", s.c.late)(); !errors.Is(err, errEndLate) {
		t.Errorf("EndSession after the action: %v", err)
	}
	other.wantOpen(t, "after a late call")
	if err := NewContext(t.Context(), "signOut", nil).WithGroupID("g1").EndSession(); err != nil {
		t.Errorf("in a unit test: %v", err)
	}
}

// OnUpload and the guard of an upload run before the action, so a sign-out has no place there.
func TestEndSession_InOnUpload(t *testing.T) {
	s := newEndServer(t, nil, WithUpload("doc", UploadConfig{Mode: UploadModeProxied, MaxFileSize: 1000}))
	page, own := s.open(t, "/")
	own.do(t, "set", "note", "kept")
	page.saveFile("set", 0)
	if err := receive(t, "OnUpload", s.c.late)(); !errors.Is(err, errEndPlace) {
		t.Errorf("EndSession in OnUpload: %v", err)
	}
	wantPage(t, s.load(t, "/"), "note-kept theme- text-")
}

// The Async and the Stream of the page have the data of the old user, so they stop.
func TestEndSession_StopsWork(t *testing.T) {
	t.Parallel()
	s := newEndServer(t, nil)
	_, own := s.open(t, "/")
	own.do(t, "set", "note", "PRIVATE")
	own.send(t, "work", nil)
	wantIn(t, "during the work", asText(own.update(t)), "loading")
	receive(t, "the work", s.c.inside)
	own.send(t, "signOut", nil)
	if got := asText(own.update(t)); !strings.Contains(got, "idle") || strings.Contains(got, "PRIVATE") {
		t.Errorf("the page after the end: %s", got)
	}
	waitFor(t, "the end of the work", func() bool { return s.c.gone.Load() == 2 })
	own.expectNothing(t, "a result after the end")

	// New work of the page runs as before.
	own.do(t, "work", "", nil)
	receive(t, "the work", s.c.inside)
	close(s.c.release)
	if got := asText(own.update(t)); !strings.Contains(got, "result of ") || strings.Contains(got, "PRIVATE") {
		t.Errorf("the result of new work: %s", got)
	}
}

// A result that waits for the end of the sign-out also has the data of the old user.
func TestEndSession_ResultWaits(t *testing.T) {
	t.Parallel()
	s := newEndServer(t, nil)
	_, own := s.open(t, "/")
	own.do(t, "set", "note", "PRIVATE")
	own.send(t, "work", nil)
	own.update(t)
	receive(t, "the work", s.c.inside)
	own.send(t, "signOut", map[string]any{"how": "after the work"})
	wantIn(t, "the answer", asText(own.update(t)), "text-bye")
	own.expectNothing(t, "a result after the end")
}

// The message of a form waits for the WebSocket of its answer. A tab that connects after the
// sign-out must not get it.
func TestEndSession_WaitingMessage(t *testing.T) {
	for _, ends := range []bool{false, true} {
		s := newEndServer(t, nil)
		page, own := s.open(t, "/")
		page.do(t, http.MethodPost, "/", strings.NewReader("lvt-action=fail"), http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"text/html"}})
		if ends {
			own.do(t, "signOut", "", nil)
		}
		if got := asText(page.connect(t, "/").first); strings.Contains(got, "PRIVATE") == ends {
			t.Errorf("sign-out %v: the next tab has %s", ends, got)
		}
	}
}

// A handler remembers the record of a page with two tabs, to save calls to the store.
func TestEndSession_RememberedRecord(t *testing.T) {
	s := newEndServer(t, nil)
	_, own := s.open(t, "/")
	_, other := s.open(t, "/")
	remembers := func() (all string) {
		s.h.shared.Lock()
		defer s.h.shared.Unlock()
		for _, r := range s.h.shared.records {
			all += string(r.data)
		}
		return all
	}
	for i := range 3 {
		own.do(t, "set", "note", fmt.Sprint("PRIVATE", i))
		other.do(t, "set", "note", fmt.Sprint("PRIVATE of the other", i))
	}
	wantIn(t, "before", remembers(), "PRIVATE")
	_, account := s.open(t, "/account")
	account.do(t, "signOut", "", nil)
	if got := remembers(); strings.Contains(got, "PRIVATE") {
		t.Errorf("after the sign-out, the handler has %s", got)
	}
}

// Nobody can send the message of core with TriggerAction or Publish.
func TestEndSession_ReservedName(t *testing.T) {
	s := newEndServer(t, nil)
	if err := newLocalSession(s.h, "g1").TriggerAction(actionEndSession, nil); err == nil {
		t.Error("TriggerAction takes the name")
	}
	if err := s.h.Publish("room", actionEndSession, nil); err == nil {
		t.Error("Publish takes the name")
	}
	_, own := s.open(t, "/")
	_, other := s.open(t, "/")
	own.send(t, actionEndSession, map[string]any{endMarksKey: "1"})
	wantIn(t, "from a browser", asText(own.update(t)), "This action does not exist.")
	other.wantOpen(t, "after it")
}

// Each of two servers has the same two handlers, with one Redis for each. A sign-out in one
// handler closes the tabs of the other one also on the other server.
func TestEndSession_StoresThatDifferOnTwoServers(t *testing.T) {
	messages := miniredis.RunT(t)
	accounts, notes := miniredis.RunT(t), miniredis.RunT(t)
	server := func(name string) (account, note *endServer) {
		p := &process{name: name}
		open := func(mr *miniredis.Miniredis) *endServer {
			client := redis.NewClient(&redis.Options{Addr: messages.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			s := newEndServer(t, redisStoreWith(t, redis.NewClient(&redis.Options{Addr: mr.Addr()})), WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client)))
			p.add(s.h)
			return s
		}
		return open(accounts), open(notes)
	}
	account, _ := server("one")
	_, note := server("two")
	_, own := account.open(t, "/")
	_, other := note.open(t, "/")
	other.do(t, "set", "note", "PRIVATE")
	own.do(t, "signOut", "", nil)
	other.wantClosed(t, "the tab on the other server")
	wantPage(t, note.load(t, "/"), "note- theme- text-")
	own.wantOpen(t, "the page of the action")
}

type pointerAuth struct{ headerGroupAuth }

type otherAuth struct{ headerGroupAuth }

// Two handlers of one process have two stores and one login. After a call without an error,
// no stored field of this login is left, and no tab shows one.
func TestEndSession_StoresThatDiffer(t *testing.T) {
	t.Parallel()
	for name, stores := range map[string]func() [2]SessionStore{
		"a store for one handler":  func() [2]SessionStore { return [2]SessionStore{nil, NewMemorySessionStore()} },
		"a store for each handler": func() [2]SessionStore { return [2]SessionStore{NewMemorySessionStore(), NewMemorySessionStore()} },
		"two values for one Redis": func() [2]SessionStore {
			_, mr := newRedisStore(t)
			store := func() SessionStore { return redisStoreWith(t, redis.NewClient(&redis.Options{Addr: mr.Addr()})) }
			return [2]SessionStore{store(), store()}
		},
	} {
		for login, auth := range map[string]func(i int) Authenticator{
			"equal values": func(int) Authenticator { return headerGroupAuth{} },
			"two pointers": func(int) Authenticator { return &pointerAuth{} },
			"two types":    func(i int) Authenticator { return []Authenticator{headerGroupAuth{}, otherAuth{}}[i] },
		} {
			t.Run(name+", "+login, func(t *testing.T) {
				use := stores()
				a, b := newEndServer(t, use[0], WithAuthenticator(auth(0))), newEndServer(t, use[1], WithAuthenticator(auth(1)))
				_, own := a.open(t, "/")
				_, other := b.open(t, "/")
				other.do(t, "set", "note", "PRIVATE")
				own.do(t, "signOut", "", nil)
				other.wantClosed(t, "the tab of the other handler")
				own.wantOpen(t, "the page of the action")
				wantPage(t, b.load(t, "/"), "note- theme- text-")
			})
		}
	}
	t.Run("the store of the other handler fails", func(t *testing.T) {
		store, fails := newAppStore(), atomic.Bool{}
		store.before = func(int32) error {
			if fails.Load() {
				return errors.New("no store")
			}
			return nil
		}
		a, b := newEndServer(t, nil), newEndServer(t, store)
		_, own := a.open(t, "/")
		_, other := b.open(t, "/")
		other.do(t, "set", "note", "PRIVATE")
		fails.Store(true)
		own.send(t, "signOut", nil)
		wantIn(t, "the answer", asText(own.next(t, "signOut")), "The session did not end. Please try again.")
		other.wantOpen(t, "the tab of the other handler")
	})
}

// Until v0.39.12, handlers with one store shared the fields with equal names.
func TestStoredFields_WarnsOfEqualNames(t *testing.T) {
	var logs syncBuf
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(before) })
	store := NewMemorySessionStore()
	storedServer(t, store)
	if got := logs.String(); strings.Contains(got, "equal names") {
		t.Errorf("one handler gives the warning: %s", got)
	}
	storedServer(t, NewMemorySessionStore())
	storedServer(t, nil)
	storedServer(t, store)
	if got := logs.String(); strings.Count(got, "equal names") != 1 || !strings.Contains(got, `fields="Saved, note, Tags"`) {
		t.Errorf("the log has %s", got)
	}
}
