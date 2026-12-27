package livetemplate

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type besideState struct {
	User   string
	Tab    string
	Rows   []string // Mount loads it
	Clicks int      // only a click changes it
	Name   string   // only a form changes it
	Done   string   // an Async sets it
	Told   int
	Kept   string `lvt:"persist"`
	Bought int    `lvt:"persist"` // only a click changes it
	Online map[string]int
}

// besideController is an app with rows in a database, which one lock guards.
type besideController struct {
	db      sync.Mutex
	rowsMu  sync.Mutex
	rows    []string
	online  map[string]int
	inside  chan string
	release chan struct{}
}

func (c *besideController) add(row string) {
	c.rowsMu.Lock()
	defer c.rowsMu.Unlock()
	c.rows = append(c.rows, row)
}

func (c *besideController) all() []string {
	c.rowsMu.Lock()
	defer c.rowsMu.Unlock()
	return slices.Clone(c.rows)
}

func (c *besideController) Mount(s besideState, ctx *Context) (besideState, error) {
	s.User, s.Rows, s.Online = "nobody", c.all(), c.online
	if r := ctx.ConnectRequest(); r != nil {
		s.Tab = r.Method + "-" + r.URL.Query().Get("tab")
		if cookie, err := r.Cookie("login"); err == nil {
			s.User = cookie.Value
		}
	}
	return s, ctx.Subscribe(ctx.SelfTopic())
}

// Slow is a click that needs the database at its end.
func (c *besideController) Slow(s besideState, _ *Context) (besideState, error) {
	c.inside <- "the click"
	<-c.release
	c.db.Lock()
	defer c.db.Unlock()
	s.Clicks++
	s.Bought++
	return s, nil
}

func (c *besideController) Click(s besideState, _ *Context) (besideState, error) {
	s.Clicks++
	return s, nil
}

// Load reads the rows after a different page added one.
func (c *besideController) Load(s besideState, _ *Context) (besideState, error) {
	c.add("newest")
	s.Rows = c.all()
	return s, nil
}

func (c *besideController) Save(s besideState, ctx *Context) (besideState, error) {
	for _, e := range ctx.GetCompletedUploads("doc") {
		s.Name = e.ClientName + "-of-" + s.User
		c.add(e.ClientName)
	}
	s.Rows, s.Kept = c.all(), "stored"
	ctx.SetFlash("ok", "Saved")
	Async(ctx, func(ctx context.Context) (string, error) { return "ready", ctx.Err() }, func(s besideState, result string, err error) (besideState, error) {
		s.Done = fmt.Sprint(result, err)
		return s, nil
	})
	return s, ctx.Publish(ctx.SelfTopic(), "Told", nil)
}

func (c *besideController) Keep(s besideState, _ *Context) (besideState, error) {
	s.Kept = "stored"
	return s, nil
}

func (c *besideController) Late(s besideState, ctx *Context) (besideState, error) {
	c.inside <- "the form"
	<-c.release
	return c.Save(s, ctx)
}

func (c *besideController) Told(s besideState, _ *Context) (besideState, error) {
	s.Told++
	return s, nil
}

func (c *besideController) Refused(s besideState, _ *Context) (besideState, error) {
	return s, FieldError{Field: "note", Message: "wrong"}
}

func (c *besideController) Go(s besideState, ctx *Context) (besideState, error) {
	return s, ctx.Redirect("/?tab=two", http.StatusSeeOther)
}

const besidePage = `<p>{{printf "user-%s" .User}}</p><p>{{printf "tab-%s" .Tab}}</p><p>{{printf "rows-%v" .Rows}}</p><p>{{printf "clicks-%d" .Clicks}}</p>` +
	`<p>{{printf "name-%s" .Name}}</p><p>{{printf "done-%s" .Done}}</p><p>{{printf "told-%d" .Told}}</p><p>{{printf "kept-%s-%d" .Kept .Bought}}</p>` +
	`<p>{{printf "flash-%s" (.lvt.Flash "ok")}}</p><p>{{printf "error-%s" (.lvt.Error "note")}}</p>{{range .lvt.Uploads "doc"}}<i>{{printf "file-%s" .ClientName}}</i>{{end}}`

type besideWorld struct {
	c  *besideController
	h  *liveHandler
	p  *browserPage
	ws *tab
}

func newBesideWorld(t *testing.T, opts ...HandleOption) *besideWorld {
	t.Helper()
	t.Chdir(t.TempDir())
	w := &besideWorld{c: &besideController{rows: []string{"old"}, online: map[string]int{}, inside: make(chan string, 10), release: make(chan struct{}, 10)}}
	tmpl, err := New("page", WithParseText(besidePage), WithDevMode(true), WithAuthenticator(headerGroupAuth{}),
		WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	if err != nil {
		t.Fatal(err)
	}
	h := tmpl.Handle(w.c, AsState(&besideState{}), opts...)
	w.h = h.(*liveHandler)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost { // a transaction for each POST
			w.c.db.Lock()
			defer w.c.db.Unlock()
		}
		h.ServeHTTP(rw, r)
	}))
	t.Cleanup(srv.Close)
	w.p = loadPageOf(t, srv, "/", "g1")
	w.ws = w.p.connect(t, "/")
	return w
}

// updates joins the messages until one has text.
func (w *besideWorld) until(t *testing.T, text string) (all string) {
	t.Helper()
	for range 10 {
		all += asText(w.ws.update(t)) + "\n"
		if strings.Contains(all, text) {
			return all
		}
	}
	t.Fatalf("no message has %s: %s", text, all)
	return ""
}

func testLaterClick(t *testing.T) {
	waitForLoop(t, 20*time.Millisecond)
	w := newBesideWorld(t)
	w.ws.send(t, "slow", nil)
	receive(t, "the click", w.c.inside)
	w.ws.send(t, "load", nil)
	done := make(chan answered, 1)
	go func() { done <- w.p.saveFile("save", 7) }()
	wantStatus(t, "the form", receive(t, "the answer to the form", done), http.StatusNoContent)
	w.c.release <- struct{}{}
	last := w.until(t, "newest")
	if !strings.Contains(last, "done-ready") {
		last += w.until(t, "done-ready")
	}
	if at := strings.LastIndex(last, "rows-"); at < 0 || !strings.HasPrefix(last[at:], "rows-[old a.txt newest]") {
		t.Errorf("the page lost the newest row: %s", last)
	}
}

// A click runs and needs a lock that the middleware of a form with a file holds. The form does
// not wait for the click, and the page then has what both did.
func TestFormBesideAClick(t *testing.T) {
	busy := func(t *testing.T, action string) (*besideWorld, answered) {
		t.Helper()
		waitForLoop(t, 20*time.Millisecond)
		w := newBesideWorld(t)
		w.ws.send(t, "slow", nil)
		receive(t, "the click", w.c.inside)
		done := make(chan answered, 1)
		go func() { done <- w.p.saveFile(action, 7) }()
		return w, receive(t, "the answer to the form", done)
	}
	t.Run("it works", func(t *testing.T) {
		w, got := busy(t, "save")
		wantStatus(t, "the form", got, http.StatusNoContent)
		if got.header.Get(doneHeader) != "1" {
			t.Error("the answer does not say that the form worked")
		}
		wantStatus(t, "the same request again", w.repeat(t), http.StatusNoContent)
		w.c.release <- struct{}{}
		all := w.until(t, "done-ready")
		wantIn(t, "the page", all, "clicks-1", "rows-[old a.txt]", "name-a.txt-of-nobody", "kept-stored-1", "flash-Saved", "file-a.txt", `"answers":7`)
		if strings.Contains(all, "told-") {
			t.Errorf("the page got its own Publish: %s", all)
		}
		if rows := w.c.all(); len(rows) != 2 {
			t.Errorf("the method ran more than one time: %v", rows)
		}
		w.ws.send(t, "click", nil)
		wantIn(t, "the next click", asText(w.ws.update(t)), "clicks-2")
	})
	t.Run("both store a field", func(t *testing.T) {
		w, got := busy(t, "keep")
		wantStatus(t, "the form", got, http.StatusNoContent)
		w.c.release <- struct{}{}
		// The click saved its fields after the form, and did not know those of the form.
		w.until(t, "stored-1")
		_, body := w.p.do(t, http.MethodGet, "/", nil, http.Header{})
		wantIn(t, "a reload", body, "kept-stored-1")
	})
	for range 10 { // the loop takes the click or the form first
		t.Run("a later click loads newer rows", testLaterClick)
	}
	t.Run("an error", func(t *testing.T) {
		w, got := busy(t, "refused")
		wantStatus(t, "the form", got, http.StatusNoContent)
		if got.header.Get(doneHeader) != "" {
			t.Error("the answer says that the form worked")
		}
		w.c.release <- struct{}{}
		wantIn(t, "the page", w.until(t, "error-wrong"), "clicks-1", "file-a.txt")
	})
	t.Run("a redirect", func(t *testing.T) {
		w, got := busy(t, "go")
		wantStatus(t, "the form", got, http.StatusSeeOther)
		if to := got.header.Get("Location"); to != "/?tab=two" {
			t.Errorf("the client goes to %q", to)
		}
		w.c.release <- struct{}{}
		wantIn(t, "the page", asText(w.ws.update(t)), "clicks-1")
	})
	t.Run("the page closes before the end of the click", func(t *testing.T) {
		w, got := busy(t, "save")
		wantStatus(t, "the form", got, http.StatusNoContent)
		conn := w.h.registry.GetByGroup("g1")[0]
		_ = w.ws.ws.Close()
		<-conn.Left()
		wantIn(t, "the next WebSocket", asText(w.p.connect(t, "/").first), "rows-[old a.txt]", "name-a.txt-of-nobody", "flash-Saved")
		w.c.release <- struct{}{}
	})
}

// repeat sends the form with the number 7 again, as a browser does after a lost connection. The
// click of the page still runs, so the request must not wait for it.
func (w *besideWorld) repeat(t *testing.T) answered {
	t.Helper()
	done := make(chan answered, 1)
	go func() { done <- w.p.saveFile("save", 7) }()
	return receive(t, "the answer to the second request", done)
}

// The user signed in as a different person in another tab. The form runs for the person of the
// request, and the page of the first person gets nothing of it.
func TestFormOfADifferentLogin(t *testing.T) {
	const counters = "; _ga=1; lvt-flash="
	w := newBesideWorld(t)
	w.p.cookie = "login=ann" + counters
	w.ws = w.p.connect(t, "/")

	w.p.cookie = "_ga=2; login=ann"
	w.ws.send(t, "click", nil)
	w.ws.update(t)
	w.ws.send(t, "click", nil)
	w.ws.update(t)
	wantIn(t, "a form with the same login", asText(w.ws.brought(t, "the form", w.p.saveFile("save", 1))), "name-a.txt-of-ann")
	w.until(t, "done-ready")

	w.p.cookie = "login=bob" + counters
	got := w.p.saveFile("save", 2)
	wantStatus(t, "the form of bob", got, http.StatusOK)
	wantIn(t, "the answer", got.body, "user-bob", "name-a.txt-of-bob", "clicks-0", `"s":[`)
	next := w.until(t, "told-1") // bob's Publish, which can have the full page already
	w.ws.send(t, "click", nil)
	next += asText(w.ws.update(t))
	wantIn(t, "the next updates of the old page", next, "clicks-3", "user-ann")
	if strings.Contains(next, "bob") {
		t.Errorf("the page of ann has data of bob: %s", next)
	}

	conn := w.h.registry.GetByGroup("g1")
	_ = w.ws.ws.Close()
	<-conn[len(conn)-1].Left()
	w.p.cookie = "login=eve"
	if first := asText(w.p.connect(t, "/").first); strings.Contains(first, "of-") || strings.Contains(first, "Saved") {
		t.Errorf("the page of eve has data of a form before: %s", first)
	}
}

// The state has a map that other goroutines write under a lock of the app. The template does
// not read it, so core must not read it too.
func TestFormWithASharedMap(t *testing.T) {
	w := newBesideWorld(t)
	for i := range 2000 {
		w.c.online[fmt.Sprint(i)] = i
	}
	stop := make(chan struct{})
	var writes sync.WaitGroup
	writes.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				w.c.online[fmt.Sprint(i%2000)] = i // only this goroutine uses it
			}
		}
	})
	defer writes.Wait()
	defer close(stop)
	w.ws = w.p.connect(t, "/")
	for n := range 30 {
		wantStatus(t, "the form", w.p.saveFile("save", n+1), http.StatusOK)
	}
}

// The page connects again after a form with a file. Mount of the new WebSocket has newer rows
// than the form.
func TestNewSocketHasNewerRows(t *testing.T) {
	gone := func(w *besideWorld) {
		conn := w.h.registry.GetByGroup("g1")[0]
		_ = w.ws.ws.Close()
		<-conn.Left()
	}
	t.Run("after the form", func(t *testing.T) {
		w := newBesideWorld(t)
		w.ws.brought(t, "the form", w.p.saveFile("save", 1))
		gone(w)
		w.c.add("of a colleague")
		wantIn(t, "the new page", asText(w.p.connect(t, "/").first), "rows-[old a.txt of a colleague]", "name-a.txt-of-nobody", "flash-Saved", "file-a.txt")
	})
	t.Run("while the form runs", func(t *testing.T) {
		w := newBesideWorld(t)
		done := make(chan answered, 1)
		go func() { done <- w.p.saveFile("late", 1) }()
		receive(t, "the form", w.c.inside)
		gone(w)
		w.c.add("of a colleague")
		w.ws = w.p.connect(t, "/")
		w.c.release <- struct{}{}
		receive(t, "the answer", done)
		wantIn(t, "the new page", w.until(t, "name-a.txt"), "rows-[old of a colleague a.txt]", "flash-Saved")
	})
}

// After a redirect to its own page with a new query, Mount sees the request of this address.
func TestConnectRequestAfterRedirect(t *testing.T) {
	w := newBesideWorld(t)
	wantIn(t, "the page", asText(w.ws.brought(t, "the form", w.p.saveFile("go", 1))), "tab-GET-two")
}

// The guard hides the page. A form gets status 404, also if its page is open.
func TestGuardHidesFormBesideSocket(t *testing.T) {
	w := newBesideWorld(t, WithActionGuard(func(ctx *Context) error {
		if ctx.Action() == "save" {
			return ErrNotFound
		}
		return nil
	}))
	wantStatus(t, "the form", w.p.saveFile("save", 1), http.StatusNotFound)
	w.ws.send(t, "click", nil)
	wantIn(t, "the next click", asText(w.ws.update(t)), "clicks-1")
}

func TestFormOfTheSameLogin(t *testing.T) {
	request := func(cookie string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(nil))
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		return r
	}
	for _, test := range []struct {
		a, b string
		same bool
	}{
		{"", "", true},
		{"a=1; b=2", "b=2; a=1", true},
		{"a=1; _ga_ABCDE12345=1; lvt-flash=x", "a=1; _ga_ABCDE12345=2", true},
		{"a=1", "a=2", false},
		{"a=1", "", false},
		{"a=1", "a=1; b=2", false},
	} {
		if got := loginOf(request(test.a)) == loginOf(request(test.b)); got != test.same {
			t.Errorf("%q and %q: %t", test.a, test.b, got)
		}
	}
	same := func(name string) bool { return loginOf(request(name+"=ann")) == loginOf(request(name+"=bob")) }
	for _, name := range []string{
		"_gallery_session", "_garage_session", "_gat_session", "_gid_session", "_gcl_session", "_ga_session", "_fbp_session",
		"_hjem_session", "_hjSession", "_pk_session", "_clck_session", "_uetli_session", "__utm_session", "mp_session",
		"mp_login_mixpanel", "ph_session", "ph_phc_session", "__cf_bm_session", "__Host-session", "x_ga",
	} {
		if same(name) {
			t.Errorf("a different person in the cookie %s is the same login", name)
		}
	}
	for _, name := range []string{
		"_ga", "_ga_ABCDE12345", "_gat", "_gid", "_gcl_au", "_fbp", "_fbc", "_hjSession_12345", "_hjSessionUser_12345",
		"_pk_id.1.1fff", "_pk_ses.1.1fff", "_clck", "_clsk", "_uetsid", "_uetvid", "__utma", "__utmz", "__cf_bm",
		"mp_0123456789abcdef0123456789abcdef_mixpanel", "ph_phc_AbC123_posthog",
	} {
		if !same(name) {
			t.Errorf("the statistics cookie %s counts as a login", name)
		}
	}
}
