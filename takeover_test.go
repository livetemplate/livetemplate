package livetemplate

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type leftState struct {
	Note  string `lvt:"persist"`
	Text  string
	Seen  map[string]string
	Mount string
}

type leftController struct {
	mounts  atomic.Int32
	waits   atomic.Bool
	inside  chan string
	release chan struct{}
	loads   chan struct{} // if set, a link loads the rows of the note in the background
}

func (c *leftController) Mount(s leftState, ctx *Context) (leftState, error) {
	s.Mount, s.Seen = fmt.Sprint("mount-", c.mounts.Add(1)), map[string]string{"a": "old"}
	if note := s.Note; ctx.GetString("q") != "" && c.loads != nil {
		Async(ctx, func(context.Context) (string, error) {
			<-c.loads
			return "rows-" + note, nil
		}, func(s leftState, rows string, err error) (leftState, error) {
			s.Mount = rows
			return s, err
		})
	}
	return s, nil
}

func (c *leftController) Save(s leftState, ctx *Context) (leftState, error) {
	if c.waits.Load() {
		c.inside <- "the method"
		<-c.release
	}
	s.Note, s.Text = "stored", "done"
	s.Seen["a"] = "new"
	ctx.SetFlash("ok", "Saved")
	return s, nil
}

func (c *leftController) Refused(s leftState, _ *Context) (leftState, error) {
	if c.waits.Load() {
		c.inside <- "the method"
		<-c.release
	}
	return s, FieldError{Field: "note", Message: "wrong"}
}

func (c *leftController) Clear(s leftState, ctx *Context) (leftState, error) {
	s.Text = "cleared"
	ctx.ClearAllFlash()
	return s, nil
}

type changingAuth struct {
	headerGroupAuth
	user atomic.Value
}

func (a *changingAuth) Identify(*http.Request) (string, error) { return a.user.Load().(string), nil }

// The WebSocket of a page breaks and opens again around a form with a file. The new one shows
// what the form did, also in fields without a tag.
func TestFormOnANewSocket(t *testing.T) {
	const saved = `note-stored text-done flash-Saved file-a.txt`
	const nothing = `text- seen-old flash- error- file-`
	type world struct {
		p    *browserPage
		ws   *tab
		c    *leftController
		h    *liveHandler
		auth *changingAuth
	}
	contains := func(t *testing.T, got, want string) {
		t.Helper()
		for _, w := range strings.Fields(want) {
			if !strings.Contains(got, `"`+w+`"`) {
				t.Errorf("%s has no %s", got, w)
			}
		}
	}
	gone := func(t *testing.T, w *world) {
		t.Helper()
		conn := w.h.registry.GetByGroup("g1")[0]
		_ = w.ws.ws.Close()
		<-conn.Left()
	}
	running := func(t *testing.T, w *world, action string) chan answered {
		t.Helper()
		w.c.waits.Store(true)
		done := make(chan answered, 1)
		go func() { done <- w.p.saveFile(action, 1) }()
		receive(t, "the method", w.c.inside)
		return done
	}
	for name, test := range map[string]struct {
		run  func(t *testing.T, w *world) (got string)
		want string
	}{
		"it opens while the method runs": {func(t *testing.T, w *world) string {
			done := running(t, w, "save")
			gone(t, w)
			next := w.p.connect(t, "/")
			w.c.release <- struct{}{}
			wantStatus(t, "the file", receive(t, "the answer", done), http.StatusOK)
			update := asText(next.update(t))
			if strings.Contains(update, "mount-") || strings.Contains(update, "answers") {
				t.Errorf("the update has more than the change of the form: %s", update)
			}
			return update
		}, saved},
		"the server does not see the break": {func(t *testing.T, w *world) string {
			done := running(t, w, "save")
			next := w.p.connect(t, "/")
			w.c.release <- struct{}{}
			w.ws.brought(t, "the file", receive(t, "the answer", done))
			return asText(next.update(t))
		}, saved},
		"it opens after the method": {func(t *testing.T, w *world) string {
			w.ws.brought(t, "the file", w.p.saveFile("save", 1))
			gone(t, w)
			return asText(w.p.connect(t, "/").first)
		}, saved + " mount-4"}, // the page, two WebSockets, and one that only asks for the right
		"it breaks two times": {func(t *testing.T, w *world) string {
			w.ws.brought(t, "the file", w.p.saveFile("save", 1))
			gone(t, w)
			w.p.connect(t, "/")
			return asText(w.p.connect(t, "/").first)
		}, saved + " mount-5"},
		"an error": {func(t *testing.T, w *world) string {
			done := running(t, w, "refused")
			gone(t, w)
			next := w.p.connect(t, "/")
			w.c.release <- struct{}{}
			receive(t, "the answer", done)
			return asText(next.update(t))
		}, "error-wrong file-a.txt"},
		"a later action counts": {func(t *testing.T, w *world) string {
			w.ws.brought(t, "the file", w.p.saveFile("save", 1))
			w.ws.send(t, "clear", nil)
			w.ws.update(t)
			gone(t, w)
			return asText(w.p.connect(t, "/").first)
		}, "note-stored text-cleared flash- file-a.txt"},
		"a link loads data while the method runs": {func(t *testing.T, w *world) string {
			w.c.loads = make(chan struct{}, 10)
			done := running(t, w, "save")
			gone(t, w)
			next := w.p.connect(t, "/")
			next.send(t, actionNavigate, map[string]any{"q": "x"})
			next.update(t)
			w.c.release <- struct{}{}
			wantStatus(t, "the file", receive(t, "the answer", done), http.StatusOK)
			update := asText(next.update(t))
			w.c.loads <- struct{}{} // the rows of the empty note
			w.c.loads <- struct{}{}
			rows := asText(next.update(t))
			if !strings.Contains(rows, `"rows-stored"`) {
				t.Errorf("the rows are of the note from before the form: %s", rows)
			}
			return update
		}, saved},
		"there is none when the file is complete": {func(t *testing.T, w *world) string {
			data, contentType := fileForm("save", "a.txt", 5000)
			body := &slowBody{rest: bytes.NewReader(data), start: 200, wait: make(chan struct{})}
			done := make(chan answered, 1)
			go func() { done <- w.p.sendFile(t.Context(), body, contentType, 1) }()
			time.Sleep(50 * time.Millisecond)
			gone(t, w)
			for w.h.registry.Count() > 0 {
				time.Sleep(time.Millisecond)
			}
			w.c.waits.Store(true)
			close(body.wait)
			receive(t, "the method", w.c.inside)
			next := w.p.connect(t, "/")
			w.c.release <- struct{}{}
			wantStatus(t, "the file", receive(t, "the answer", done), http.StatusOK)
			return asText(next.update(t))
		}, saved},
		"a different user": {func(t *testing.T, w *world) string {
			w.ws.brought(t, "the file", w.p.saveFile("save", 1))
			gone(t, w)
			w.auth.user.Store("mallory")
			w.p.wantRefused(t)
			return asText(loadPageOf(t, w.p.srv, "/", "g1").connect(t, "/").first)
		}, nothing},
		"the app closed the page": {func(t *testing.T, w *world) string {
			w.ws.brought(t, "the file", w.p.saveFile("save", 1))
			if err := w.h.Close(UserTopic("ann"), "signed out"); err != nil {
				t.Fatal(err)
			}
			return asText(w.p.connect(t, "/").first)
		}, nothing},
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			w := &world{c: &leftController{inside: make(chan string, 10), release: make(chan struct{})}, auth: &changingAuth{}}
			w.auth.user.Store("ann")
			srv, _, h := setupTopicServerH(t, w.c, AsState(&leftState{}),
				`{{range .lvt.Uploads "doc"}}<i>{{printf "file-%s" .ClientName}}</i>{{else}}<i>{{print "file-"}}</i>{{end}}`+
					`<p>{{printf "note-%s" .Note}}</p><p>{{printf "text-%s" .Text}}</p><p>{{printf "seen-%s" (index .Seen "a")}}</p><p>{{printf "%s" .Mount}}</p>`+
					`<p>{{printf "flash-%s" (.lvt.Flash "ok")}}</p><p>{{printf "error-%s" (.lvt.Error "note")}}</p>`,
				WithAuthenticator(w.auth), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
			w.h = h.(*liveHandler)
			w.p = loadPageOf(t, srv, "/", "g1")
			w.ws = w.p.connect(t, "/")
			contains(t, test.run(t, w), test.want)
		})
	}
}
