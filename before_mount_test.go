package livetemplate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/livetemplate/livetemplate/inspect"
)

// libraryPage is what a library embeds in the state of an app.
type libraryPage struct {
	Ran   string `json:"ran"`
	Later string `json:"later"`
}

type beforeApp struct{ runs, fail atomic.Int64 }

var theBeforeApp = &beforeApp{}

type beforeState struct {
	libraryPage
	Seen string `json:"seen"`
	Note string `json:"note" lvt:"persist,sync"`
}

func (s *libraryPage) BeforeMount(ctx *Context) error {
	n := theBeforeApp.runs.Add(1)
	if theBeforeApp.fail.Load() != 0 {
		return errors.New("no store")
	}
	Reads(ctx, "before-mount")
	s.Ran = strings.Repeat("b", int(n))
	Async(ctx, func(context.Context) (string, error) { return "later", nil },
		func(s beforeState, r string, err error) (beforeState, error) {
			s.Later = r
			return s, err
		})
	return nil
}

type beforeController struct{}

func (beforeController) Mount(s beforeState, ctx *Context) (beforeState, error) {
	s.Seen = s.Ran // on the same state
	return s, ctx.Subscribe(ctx.SelfTopic())
}

func (beforeController) Set(s beforeState, ctx *Context) (beforeState, error) {
	s.Note = ctx.GetString("v")
	return s, nil
}

func TestBeforeMount(t *testing.T) {
	const text = `<p>{{.Seen}}|{{.Later}}|{{.Note}}</p>`
	theBeforeApp.runs.Store(0)
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	srv, _, h := setupTopicServerH(t, beforeController{}, AsState(&beforeState{}), text,
		WithAuthenticator(headerGroupAuth{}), WithInspect(rec))

	// Each way to run Mount runs BeforeMount first.
	ran := func(what string, do func()) {
		t.Helper()
		before := theBeforeApp.runs.Load()
		do()
		eventually(t, what+" did not run BeforeMount", func() bool { return theBeforeApp.runs.Load() > before })
	}
	var page *browserPage
	var first, second *tab
	ran("a load", func() { page = loadPageOf(t, srv, "/", "g1") })
	// Mount copies what BeforeMount wrote, and the page without a socket waited for its Async.
	if !strings.HasPrefix(page.text, "b|later|") {
		t.Errorf("the page after BeforeMount: %q", page.text)
	}
	ran("a socket", func() { first = page.connect(t, "/") })
	second = loadPageOf(t, srv, "/", "g1").connect(t, "/")
	ran("a link", func() { first.send(t, actionNavigate, nil) })
	ran("a Changed", func() { Changed(context.Background(), "before-mount") })
	ran("a Remount", func() {
		if err := h.Remount(sessionTopic("g1")); err != nil {
			t.Error(err)
		}
	})
	ran("a tab sync", func() { first.send(t, "set", map[string]interface{}{"v": "synced"}) })
	second.until(t, "synced")

	// Its error is an error of Mount.
	theBeforeApp.fail.Store(1)
	defer theBeforeApp.fail.Store(0)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("X-Group", "g2")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if body, _ := io.ReadAll(w.Body); w.Code != http.StatusInternalServerError {
		t.Errorf("a load with an error: %d %s", w.Code, body)
	}

	recorded := httptest.NewRecorder()
	rec.ServeHTTP(recorded, httptest.NewRequest(http.MethodGet, "http://localhost/", nil))
	if recorded.Code != http.StatusOK {
		t.Errorf("the inspector: %d", recorded.Code)
	}
}

type filePathState struct {
	Secret string `json:"secret"`
}

func (*filePathState) BeforeMount(ctx *Context) error { return errors.New("sign in first") }

type filePathController struct{ ran atomic.Bool }

func (c *filePathController) Mount(s filePathState, _ *Context) (filePathState, error) { return s, nil }

func (c *filePathController) Show(s filePathState, _ *Context) (filePathState, error) {
	c.ran.Store(true)
	s.Secret = "secret"
	return s, nil
}

// An action runs Mount first on each path, also if the path ends like the name of a file.
func TestActionOnFilePathRunsMount(t *testing.T) {
	for _, path := range []string{"/docs/a", "/docs/a.json", "/docs/a.png"} {
		c := &filePathController{}
		_, _, h := setupTopicServerH(t, c, AsState(&filePathState{}), `<p>{{.Secret}}</p>`, WithAuthenticator(headerGroupAuth{}))
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"action":"show","data":{}}`))
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Group", "g1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusInternalServerError || c.ran.Load() || strings.Contains(w.Body.String(), "secret") {
			t.Errorf("%s: status %d, the action ran: %v, %s", path, w.Code, c.ran.Load(), w.Body)
		}
	}
}

type awayState struct{ N int }

func (*awayState) BeforeMount(ctx *Context) error { return ctx.Redirect("/login", http.StatusSeeOther) }

type awayController struct{}

func (awayController) Click(s awayState, _ *Context) (awayState, error) { return s, nil }

// BeforeMount can send the browser away, as Mount can.
func TestRedirectOfBeforeMount(t *testing.T) {
	srv, _, _ := setupTopicServerH(t, awayController{}, AsState(&awayState{}), `<p>{{.N}}</p>`, WithAuthenticator(headerGroupAuth{}))
	p := &browserPage{srv: srv, group: "g1"}
	res, _ := p.do(t, http.MethodGet, "/", nil, http.Header{"Accept": {"text/html"}})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/login" {
		t.Errorf("a load: %d %v", res.StatusCode, res.Header)
	}
	if got, want := asText(p.connect(t, "/").first), `{"done":true,"location":"/login","replace":true}`; got != want {
		t.Errorf("a new connection: %s, want %s", got, want)
	}
}
