package livetemplate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
)

type rightState struct {
	Member string `lvt:"persist"`
	Text   string // without a tag
	Heard  string
	Saved  string
}

// theRight says what an app finds when it looks for the right of a person: "" if all is well,
// or how it refuses.
var theRight atomic.Value

func (s *rightState) BeforeMount(*Context) error {
	if theRight.Load() == "BeforeMount" {
		return errors.New("no right")
	}
	return nil
}

type rightController struct {
	saves, parts, works atomic.Int32
	busy, free          chan struct{}
	seen                atomic.Pointer[Context] // of the Mount before the last form
}

func (c *rightController) Mount(s rightState, ctx *Context) (rightState, error) {
	topic := "all"
	switch theRight.Load() {
	case "other topic":
		topic = "other"
	case "error":
		return s, errors.New("no right")
	case "missing":
		return s, fmt.Errorf("the project: %w", ErrNotFound)
	case "topic":
		return s, ctx.Subscribe("secret")
	case "redirect":
		return s, ctx.Redirect("/login", http.StatusSeeOther)
	case "redirect 307": // the browser must not send the form to this page
		return s, ctx.Redirect("/login", http.StatusTemporaryRedirect)
	case "redirect without its error":
		_ = ctx.Redirect("/login", http.StatusSeeOther)
	case "only members":
		if s.Member == "" {
			return s, errors.New("not a member")
		}
	case "much":
		c.seen.Store(ctx)
		s.Text = "of Mount"
		ctx.SetFlash("ok", "of Mount")
		Reads(ctx, "right")
		Async(ctx, func(context.Context) (int, error) { c.works.Add(1); return 0, nil },
			func(s rightState, _ int, err error) (rightState, error) { s.Heard = "late"; return s, err })
		Stream(ctx, "much", func(context.Context) (<-chan int, error) { c.works.Add(1); return nil, errors.New("no stream") },
			func(s rightState, _ int) (rightState, error) { return s, nil })
		if err := ctx.Publish("all", "Hear", map[string]any{"t": "of Mount"}); err != nil {
			return s, err
		}
		return s, ctx.EndSession()
	}
	return s, ctx.Subscribe(topic)
}

func (c *rightController) Join(s rightState, ctx *Context) (rightState, error) {
	s.Member, s.Text = "yes", "typed"
	return s, nil
}

func (c *rightController) Hear(s rightState, ctx *Context) (rightState, error) {
	s.Heard = ctx.GetString("t")
	return s, nil
}

func (c *rightController) Save(s rightState, ctx *Context) (rightState, error) {
	c.saves.Add(1)
	s.Saved = fmt.Sprint("form ", c.saves.Load())
	return s, nil
}

func (c *rightController) UploadDocComplete(s rightState, ctx *Context) (rightState, error) {
	return c.Save(s, ctx)
}

func (c *rightController) Wait(s rightState, _ *Context) (rightState, error) {
	c.busy <- struct{}{}
	<-c.free
	return s, nil
}

func (c *rightController) OnUpload(p *UploadPart, _ *Context) error {
	c.parts.Add(1)
	_, err := new(bytes.Buffer).ReadFrom(p)
	return err
}

const rightPage = `<p>{{printf "member-%s" .Member}}</p><p>{{printf "text-%s" .Text}}</p><p>{{printf "heard-%s" .Heard}}</p><p>{{.Saved}}</p><p>{{.lvt.Flash "ok"}}</p>`

// rightWorld is a page with a WebSocket, and a server that gets its forms.
type rightWorld struct {
	c     *rightController
	page  *browserPage
	ws    *tab
	forms *httptest.Server
	send  func() answered // the form or the end of the upload, over HTTP
	dir   string
	h     LiveHandler
}

var rightUploads = map[string]UploadConfig{
	"a form":              {MaxFileSize: 1000},
	"a form with Dir":     {MaxFileSize: 1000, Dir: "."},
	"a proxied form":      {MaxFileSize: 1000, Mode: UploadModeProxied},
	"the end of a Direct": {MaxFileSize: 1000, Mode: UploadModeDirect, External: &mockPresigner{meta: UploadMeta{Uploader: "s3", URL: "https://cdn.example/a.txt"}}},
}

func newRightWorld(t *testing.T, way string, servers int) *rightWorld {
	t.Helper()
	theRight.Store("")
	t.Chdir(t.TempDir())
	w := &rightWorld{c: &rightController{busy: make(chan struct{}), free: make(chan struct{})}, dir: t.TempDir()}
	config := rightUploads[way]
	if config.Dir != "" {
		config.Dir = w.dir
	}
	opts := []Option{WithAuthenticator(headerGroupAuth{}), WithUpload("doc", config),
		WithTopicACL(func(topic, _ string, r *http.Request) (bool, error) {
			if theRight.Load() == "a check that reads the form" {
				_ = r.FormValue("project")
			}
			return topic != "secret", nil
		})}
	var all []*httptest.Server
	_, mr := newRedisStore(t)
	for i := range servers {
		own := opts
		if servers > 1 {
			client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = client.Close() })
			own = append(own, WithSessionStore(redisStoreWith(t, client)), WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client)))
		}
		srv, _, h := setupTopicServerH(t, w.c, AsState(&rightState{}), rightPage, own...)
		(&process{name: fmt.Sprint("server ", i)}).add(h.(*liveHandler))
		all, w.h = append(all, srv), h
	}
	w.forms = all[servers-1]
	w.page = loadPageOf(t, all[0], "/", "g1")
	w.ws = w.page.connect(t, "/")
	w.ws.do(t, "join", "", nil)

	to := func(body, contentType, phase string, n int) answered {
		header := http.Header{"Accept": {"application/json"}, "Content-Type": {contentType}, pageHeader: {w.page.token}}
		if phase != "" {
			header.Set(uploadPhaseHeader, phase)
		}
		if n > 0 {
			header.Set(numberHeader, fmt.Sprint(n))
		}
		res, text := (&browserPage{srv: w.forms, group: "g1"}).do(t, http.MethodPost, "/", strings.NewReader(body), header)
		return answered{res.StatusCode, text, res.Header}
	}
	n := 1
	if config.Mode != UploadModeDirect {
		body, contentType := fileForm("save", "a.txt", 5)
		w.send = func() answered { n++; return to(string(body), contentType, "", n) }
		return w
	}
	got := to(`{"action":"upload_start","upload_name":"doc","files":[{"name":"a.txt","type":"text/plain","size":5}]}`, "application/json", "start", 0)
	var start upload.UploadStartResponse
	if err := json.Unmarshal([]byte(got.body), &start); err != nil || len(start.Entries) != 1 || start.Entries[0].External == nil {
		t.Fatalf("the start: %v %s", err, got.body)
	}
	end := fmt.Sprintf(`{"action":"upload_complete","upload_name":"doc","entries":[{"client_name":"a.txt","type":"text/plain","size":5,"sealed":%q}]}`, start.Entries[0].Sealed)
	w.send = func() answered { n++; return to(end, "application/json", "complete", n) }
	return w
}

// wantRefused sends the form without the right. The answer is the one of a page load.
func (w *rightWorld) wantRefused(t *testing.T, how string) {
	t.Helper()
	theRight.Store(how)
	res, text := (&browserPage{srv: w.forms, group: "g1"}).do(t, http.MethodGet, "/", nil, http.Header{"Accept": {"application/json"}})
	got := w.send()
	switch location := res.Header.Get("Location"); {
	case location == "":
		if wantStatus(t, how, got, res.StatusCode); got.body != text || got.status < 400 {
			t.Errorf("%s: the form gets %d %q, a page load %d %q", how, got.status, got.body, res.StatusCode, text)
		}
	case got.status != http.StatusOK || got.header.Get(locationHeader) != location || got.header.Get(doneHeader) != "" || got.body != `{"location":"/login","done":false,"replace":true}`:
		t.Errorf("%s: the client gets %d %s %v", how, got.status, got.body, got.header)
	}
	if saves, parts := w.c.saves.Load(), w.c.parts.Load(); saves != 0 || parts != 0 {
		t.Errorf("%s: the method ran %d times, and OnUpload %d times", how, saves, parts)
	}
	for _, dir := range []string{".", w.dir} {
		_ = filepath.WalkDir(dir, func(path string, e fs.DirEntry, _ error) error {
			if !e.IsDir() {
				t.Errorf("%s: the refused form left %s", how, path)
			}
			return nil
		})
	}
}

func (w *rightWorld) wantAllowed(t *testing.T, how string) {
	t.Helper()
	theRight.Store(how)
	got := w.send()
	wantStatus(t, how, got, http.StatusOK)
	wantIn(t, how, got.body, "form 1")
}

// An app can check in Mount who may use a page. The page stays open after a person lost the
// right, and then a form with a file must do nothing, as in v0.39.12.
func TestRightInMount(t *testing.T) {
	refusals := []string{"BeforeMount", "error", "missing", "topic", "redirect", "redirect 307"}
	for way := range rightUploads {
		for servers := 1; servers <= 2; servers++ {
			t.Run(fmt.Sprintf("%s/servers=%d", way, servers), func(t *testing.T) {
				w := newRightWorld(t, way, servers)
				for _, how := range refusals {
					w.wantRefused(t, how)
				}
				w.ws.expectNothing(t, "a refused form")
				w.wantAllowed(t, "")
				w.ws.send(t, "hear", map[string]any{"t": "a click"}) // the page still works
				w.ws.until(t, "a click")
			})
		}
	}

	t.Run("while a method of the page runs", func(t *testing.T) {
		w := newRightWorld(t, "a form", 1)
		w.ws.send(t, "wait", nil)
		receive(t, "the method", w.c.busy)
		w.wantRefused(t, "error")
		w.c.free <- struct{}{}
	})
}

// The same Mount refuses the same forms as in v0.39.12, and no others.
func TestRightInMount_Allowed(t *testing.T) {
	for _, how := range []string{"only members", "redirect without its error", "a check that reads the form"} {
		t.Run(how, func(t *testing.T) { // the first one needs the stored fields
			w := newRightWorld(t, "a proxied form", 1)
			w.wantAllowed(t, how)
		})
	}

	// The topics of the page are the ones of its own Mount.
	t.Run("other topic", func(t *testing.T) {
		w := newRightWorld(t, "a form", 1)
		theRight.Store("other topic")
		w.ws.brought(t, "the form", w.send())
		for _, topic := range []string{"other", "all"} {
			if err := w.h.Publish(topic, "Hear", map[string]any{"t": "news of " + topic}); err != nil {
				t.Fatal(err)
			}
		}
		if got := w.ws.until(t, "news of all"); strings.Contains(got, "news of other") {
			t.Errorf("the page has the topic of the form: %s", got)
		}
	})

	// Nothing of this Mount comes to the page, except that it runs.
	t.Run("much", func(t *testing.T) {
		w := newRightWorld(t, "a form", 1)
		other := loadPageOf(t, w.forms, "/", "g1").connect(t, "/")
		theRight.Store("much")
		got := w.send()
		update := asText(w.ws.brought(t, "the form", got))
		if wantIn(t, "the update", update, "form 1"); strings.Contains(update+fmt.Sprint(got.header), "of+Mount") || strings.Contains(update, "of Mount") {
			t.Errorf("the update has something of Mount: %s %v", update, got.header)
		}
		w.ws.expectNothing(t, "Publish in this Mount")
		other.expectNothing(t, "Publish in this Mount, or EndSession")
		if n := w.c.works.Load(); n != 0 {
			t.Errorf("the work of this Mount ran %d times", n)
		}
		ctx := w.c.seen.Load()
		if ctx == nil || ctx.IsInitialMount() || ctx.IsHTTP() || !errors.Is(ctx.SetCookie(&http.Cookie{Name: "a", Value: "b"}), ErrNoHTTPContext) {
			t.Error("this Mount is not the one before an action in v0.39.12")
		}
		theRight.Store("")
		w.ws.send(t, actionFull, nil)
		wantIn(t, "the page", asText(w.ws.update(t)), "member-yes", "text-typed", `"heard-"`, "form 1")
		wantIn(t, "a new page", asText(loadPageOf(t, w.forms, "/", "g1").connect(t, "/").first), "member-yes") // the session goes on
	})
}
