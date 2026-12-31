package livetemplate

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/pubsub"
	"github.com/redis/go-redis/v9"
)

type fileState struct {
	Note   string `lvt:"persist"`
	Kept   string `lvt:"persist"`
	Synced string `lvt:"persist,sync"`
	Count  int
	Text   string
}

const filePage = `<p>{{printf "note-%s" .Note}}</p><p>{{printf "kept-%s" .Kept}}</p><p>{{printf "synced-%s" .Synced}}</p><p>{{printf "count-%d" .Count}}</p><p>{{.Text}}</p>` +
	`<ul>{{range .lvt.Uploads "doc"}}<li>{{.ClientName}} {{.Error}}</li>{{end}}</ul>`

// fileController has a method for each way in which an action can end.
type fileController struct {
	runs    atomic.Int32
	inside  chan string // a method or OnUpload says here that it waits
	release chan struct{}
	paths   chan string
}

func newFileController() *fileController {
	return &fileController{inside: make(chan string, 10), release: make(chan struct{}), paths: make(chan string, 10)}
}

func (c *fileController) wait(what string) {
	c.inside <- what
	<-c.release
}

func (c *fileController) Set(s fileState, ctx *Context) (fileState, error) {
	s.Note, s.Kept = ctx.GetString("note"), ctx.GetString("kept")
	return s, nil
}

func (c *fileController) SetNote(s fileState, ctx *Context) (fileState, error) {
	s.Note = ctx.GetString("note")
	return s, nil
}

func (c *fileController) SetSynced(s fileState, _ *Context) (fileState, error) {
	s.Synced = "yes"
	return s, nil
}

func (c *fileController) Inc(s fileState, _ *Context) (fileState, error) {
	s.Count++
	return s, nil
}

// Save is the action of the form with the file.
func (c *fileController) Save(s fileState, ctx *Context) (fileState, error) {
	c.runs.Add(1)
	for _, e := range ctx.GetCompletedUploads("doc") {
		s.Text += fmt.Sprintf("%s after [%s] at %d", e.ClientName, s.Note, s.Count)
		if e.TempPath != "" {
			c.paths <- e.TempPath
		}
	}
	s.Note += "-file"
	return s, nil
}

func (c *fileController) Slow(s fileState, ctx *Context) (fileState, error) {
	c.wait("the method")
	return c.Save(s, ctx)
}

func (c *fileController) Leave(s fileState, ctx *Context) (fileState, error) {
	s, _ = c.Save(s, ctx)
	return s, ctx.Redirect("/next", http.StatusSeeOther)
}

func (c *fileController) Boom(fileState, *Context) (fileState, error) {
	c.runs.Add(1)
	panic("boom")
}

func (c *fileController) Abort(fileState, *Context) (fileState, error) {
	c.runs.Add(1)
	panic(http.ErrAbortHandler)
}

// SignOut closes the pages of the user, as an app does.
func (c *fileController) SignOut(s fileState, ctx *Context) (fileState, error) {
	c.wait("the sign-out")
	return s, nil
}

// Later uses the file after the action.
func (c *fileController) Later(s fileState, ctx *Context) (fileState, error) {
	path := ctx.GetCompletedUploads("doc")[0].TempPath
	c.paths <- path
	Async(ctx, func(context.Context) (string, error) {
		c.wait("the work")
		data, err := os.ReadFile(path)
		return string(data), err
	}, func(s fileState, text string, err error) (fileState, error) {
		s.Text = fmt.Sprint(text, err, ctx.SetCookie(&http.Cookie{Name: "late", Value: "1"}))
		return s, nil
	})
	return s, nil
}

// Refused gets the files and gives a field error.
func (c *fileController) Refused(s fileState, _ *Context) (fileState, error) {
	return s, FieldError{Field: "note", Message: "is wrong"}
}

func (c *fileController) OnUpload(p *UploadPart, _ *Context) error {
	if p.Filename == "slow.txt" {
		c.wait("OnUpload")
	}
	_, err := io.Copy(io.Discard, p)
	return err
}

type fileServer struct {
	*httptest.Server
	c *fileController
	h LiveHandler
}

func newFileServer(t *testing.T, opts ...Option) *fileServer {
	t.Helper()
	t.Chdir(t.TempDir()) // for .uploads
	c := newFileController()
	srv, _, h := setupTopicServerH(t, c, AsState(&fileState{}), filePage,
		append([]Option{WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000})}, opts...)...)
	return &fileServer{srv, c, h}
}

func (s *fileServer) open(t *testing.T) (*browserPage, *tab) {
	t.Helper()
	p := loadPageOf(t, s.Server, "/", "g1")
	return p, p.connect(t, "/")
}

func fileForm(action, file string, size int) (body []byte, contentType string) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	_ = w.WriteField("lvt-action", action)
	f, _ := w.CreateFormFile("doc", file)
	_, _ = f.Write(bytes.Repeat([]byte("x"), size))
	_ = w.Close()
	return b.Bytes(), w.FormDataContentType()
}

// answered is the answer to a request. status is 0 if there is none.
type answered struct {
	status int
	body   string
	header http.Header
}

// sendFile posts a form with a file, as the client does. With n, the client has a WebSocket.
func (p *browserPage) sendFile(ctx context.Context, body io.Reader, contentType string, n int) answered {
	return p.sendFileTo(ctx, "/", body, contentType, n)
}

func (p *browserPage) sendFileTo(ctx context.Context, path string, body io.Reader, contentType string, n int) answered {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.srv.URL+path, body)
	req.Header = http.Header{"X-Group": {p.group}, "Accept": {"application/json"}, "Content-Type": {contentType}, pageHeader: {p.token}}
	if n > 0 {
		req.Header.Set(numberHeader, fmt.Sprint(n))
	}
	if p.cookie != "" {
		req.Header.Set("Cookie", p.cookie)
	}
	if p.browser != nil {
		p.browser.send(req.Header)
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return answered{body: err.Error()}
	}
	defer func() { _ = res.Body.Close() }()
	if p.browser != nil {
		p.browser.take(res)
	}
	data, _ := io.ReadAll(res.Body)
	return answered{res.StatusCode, string(data), res.Header}
}

func (p *browserPage) saveFile(action string, n int) answered {
	body, contentType := fileForm(action, "a.txt", 5)
	return p.sendFile(context.Background(), bytes.NewReader(body), contentType, n)
}

func wantStatus(t *testing.T, what string, got answered, want int) {
	t.Helper()
	if got.status != want {
		t.Errorf("%s: status %d, want %d: %s", what, got.status, want, got.body)
	}
}

func asText(message map[string]any) string {
	data, _ := json.Marshal(message)
	return string(data)
}

func wantIn(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s: %s has no %q", what, got, w)
		}
	}
}

// update gives the next message that is no progress.
func (tb *tab) update(t *testing.T) map[string]any {
	t.Helper()
	for {
		if m := tb.next(t, "an update"); m["type"] != "upload_progress" {
			return m
		}
	}
}

func (tb *tab) joined(t *testing.T, n int) (text string) {
	t.Helper()
	for range n {
		text += asText(tb.update(t))
	}
	return text
}

// brought gives the update that the answer to a request has. The WebSocket gets the result in
// its place, without the update.
func (tb *tab) brought(t *testing.T, what string, got answered) map[string]any {
	t.Helper()
	wantStatus(t, what, got, http.StatusOK)
	if got.header.Get(placeHeader) == "" {
		t.Errorf("%s: the answer has no place", what)
	}
	update, mark := map[string]any{}, tb.update(t)
	if err := json.Unmarshal([]byte(got.body), &update); err != nil {
		t.Fatalf("%s: %v: %s", what, err, got.body)
	}
	if mark["tree"] != nil || update["tree"] == nil || mark["answers"] != update["answers"] || !reflect.DeepEqual(mark["meta"], update["meta"]) {
		t.Errorf("%s: the WebSocket has %s, and the answer %s", what, asText(mark), got.body)
	}
	return update
}

func (s *fileServer) html(t *testing.T) string {
	t.Helper()
	p := &browserPage{srv: s.Server, group: "g1"}
	_, html := p.do(t, http.MethodGet, "/", nil, http.Header{"Accept": {"text/html"}})
	return html
}

func receive[T any](t *testing.T, what string, c <-chan T) (v T) {
	t.Helper()
	select {
	case v = <-c:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s does not come", what)
	}
	return v
}

// The WebSocket does not write its old data over the change of a form with a file.
func TestM5FileBesideSocket(t *testing.T) {
	s := newFileServer(t)
	p, ws := s.open(t)
	ws.do(t, "set", "note", "one")
	update := ws.brought(t, "the file", p.saveFile("save", 5))
	if update["answers"] != 5.0 {
		t.Errorf("the update answers %v, want 5", update["answers"])
	}
	wantIn(t, "the update", asText(update), "note-one-file", "a.txt after [one]")
	wantIn(t, "the store", s.html(t), "note-one-file")

	// The browser shows the value, so the next click knows it and can empty it.
	ws.do(t, "setNote", "note", "")
	if html := s.html(t); !strings.Contains(html, "<p>note-</p>") {
		t.Errorf("the emptied field is not empty: %s", html)
	}
}

// The answer to a form with a file has the data of the page, also the ones without a tag.
func TestM5FileBesideSocketPage(t *testing.T) {
	s := newFileServer(t)
	p, ws := s.open(t)
	ws.do(t, "inc", "", nil)
	for want := 1; want <= 2; want++ {
		update := asText(ws.brought(t, "the file", p.saveFile("save", want)))
		wantIn(t, "the update", update, fmt.Sprintf("at %d", want))
		if strings.Contains(update, "count-0") {
			t.Errorf("the update has the count of a new page: %s", update)
		}
		ws.do(t, "inc", "", nil)
	}
	ws.send(t, "__full__", nil)
	wantIn(t, "the full page", asText(ws.update(t)), "count-3", "at 1", "at 2")

	// The same without a WebSocket: the request has its own page, as in core v0.39.12.
	old := p.saveFile("save", 0)
	wantStatus(t, "a file without a number", old, http.StatusOK)
	wantIn(t, "its answer", old.body, "count-0", `"a.txt"`)
}

// The files of the last request stay on the page until the browser chooses new ones.
func TestPostedFileOnThePage(t *testing.T) {
	s := newFileServer(t)
	p, ws := s.open(t)
	wantIn(t, "the update", asText(ws.brought(t, "the file", p.saveFile("save", 1))), "a.txt")
	full := func() string {
		ws.send(t, "__full__", nil)
		return asText(ws.update(t))
	}
	ws.do(t, "inc", "", nil)
	wantIn(t, "the page after a click", full(), `"a.txt"`)

	body, contentType := fileForm("save", "large.txt", 100_001)
	ws.brought(t, "a refused file", p.sendFile(t.Context(), bytes.NewReader(body), contentType, 2))
	if got := full(); strings.Contains(got, `"a.txt"`) || !strings.Contains(got, "large.txt") || !strings.Contains(got, "exceeds") {
		t.Errorf("the page after a refused file: %s", got)
	}

	if err := ws.ws.WriteJSON(map[string]any{"action": "upload_start", "upload_name": "doc",
		"files": []map[string]any{{"name": "larger.txt", "type": "text/plain", "size": 200_000}}}); err != nil {
		t.Fatal(err)
	}
	ws.update(t)
	ws.update(t)
	if got := full(); strings.Contains(got, `"large.txt"`) || !strings.Contains(got, `"larger.txt"`) {
		t.Errorf("the page after a new choice: %s", got)
	}
}

// The server can still hold a WebSocket that the browser lost. The page then has two, and only
// the newer one works.
func TestPostedFileOnTheNewerSocket(t *testing.T) {
	s := newFileServer(t)
	p, older := s.open(t)
	newer := p.connect(t, "/")
	for n := 1; n <= 3; n++ {
		wantIn(t, "the newer WebSocket", asText(newer.brought(t, "the file", p.saveFile("save", n))), "a.txt")
	}
	older.expectNothing(t, "the older WebSocket")
}

// A button that only closes its dialog keeps the files of the page, also if its form has a file.
func TestPostedDialogButton(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("streaming %v", streaming), func(t *testing.T) {
			var opts []Option
			if streaming {
				opts = append(opts, WithUpload("other", UploadConfig{Mode: UploadModeProxied}))
			}
			s := newFileServer(t, opts...)
			p, ws := s.open(t)
			p.saveFile("save", 1)
			ws.update(t)
			path := receive(t, "the path", s.c.paths)

			body, contentType := fileForm("nosuch", "large.txt", 100_001)
			answer, reply := p.do(t, http.MethodPost, "/", bytes.NewReader(body), http.Header{"Accept": {"application/json"}, "Content-Type": {contentType},
				pageHeader: {p.token}, numberHeader: {"2"}, "X-Lvt-Dialog": {"1"}})
			wantIn(t, "the reply", asText(ws.brought(t, "the button", answered{answer.StatusCode, reply, answer.Header})), `"noMethod":true`, `"success":true`, `"tree":{}`)
			ws.send(t, "__full__", nil)
			if page := asText(ws.update(t)); !strings.Contains(page, `"a.txt"`) || strings.Contains(page, "large.txt") || strings.Contains(page, "exceeds") {
				t.Errorf("the page after it: %s", page)
			}
			if _, err := os.Stat(path); err != nil {
				t.Error("the file goes while the page shows it")
			}
		})
	}
}

// slowBody sends the start of a body, and the rest after a signal.
type slowBody struct {
	rest  *bytes.Reader
	start int
	wait  chan struct{}

	broken error // in place of the rest
}

func (b *slowBody) Read(p []byte) (int, error) {
	if b.start > 0 {
		n, err := b.rest.Read(p[:min(len(p), b.start)])
		b.start -= n
		return n, err
	}
	<-b.wait
	if b.broken != nil {
		return 0, b.broken
	}
	if b.rest.Len() == 0 {
		time.Sleep(20 * time.Millisecond) // the last chunk, which is empty, comes on its own
	}
	return b.rest.Read(p)
}

// While a body or OnUpload waits, the other actions of the page run. The action of the form
// then sees what they did.
func TestClickDuringUpload(t *testing.T) {
	for _, mode := range []UploadMode{UploadModeVolume, UploadModeProxied} {
		for _, hasSocket := range []bool{true, false} {
			t.Run(fmt.Sprintf("%v, WebSocket %v", mode, hasSocket), func(t *testing.T) {
				s := newFileServer(t, WithUpload("doc", UploadConfig{Mode: mode}))
				p := loadPageOf(t, s.Server, "/", "g1")
				var ws *tab
				number := 0
				if hasSocket {
					ws, number = p.connect(t, "/"), 100
				}
				click := func(note string) {
					t.Helper()
					if hasSocket {
						ws.do(t, "setNote", "note", note)
					} else {
						p.post(t, "/", "setNote", "note", note)
					}
				}
				click("before")

				for i, waitsIn := range []string{"the body", "OnUpload"} {
					if waitsIn == "OnUpload" && mode != UploadModeProxied {
						continue
					}
					name := map[string]string{"the body": "a.txt", "OnUpload": "slow.txt"}[waitsIn]
					data, contentType := fileForm("save", name, 5000)
					body := &slowBody{rest: bytes.NewReader(data), start: len(data), wait: make(chan struct{})}
					if waitsIn == "the body" {
						body.start = 200
					}
					done := make(chan answered, 1)
					go func() { done <- p.sendFile(context.Background(), body, contentType, number) }()
					if waitsIn == "OnUpload" {
						receive(t, waitsIn, s.c.inside)
					} else {
						time.Sleep(50 * time.Millisecond) // the server has the start of the body
					}
					note := fmt.Sprint("click", i)
					click(note)
					if waitsIn == "OnUpload" {
						s.c.release <- struct{}{}
					}
					close(body.wait)

					got := receive(t, "the answer", done)
					number++ // the server takes each number one time
					update := got.body
					if hasSocket {
						update = asText(ws.brought(t, waitsIn, got))
					} else {
						wantStatus(t, waitsIn, got, http.StatusOK)
					}
					wantIn(t, waitsIn, update, fmt.Sprintf("%s after [%s]", name, note), note+"-file")
					wantIn(t, "the store", s.html(t), note+"-file")
				}
			})
		}
	}
}

// A form with a small file needs one read and one write of the store, also while other
// sessions save. It reads again if the body was slow, or if its own session saved meanwhile.
func TestFileFormCalls(t *testing.T) {
	store := newAppStore()
	s := newFileServer(t, WithSessionStore(store))
	p := loadPageOf(t, s.Server, "/", "g1")
	send := func(pause time.Duration, meanwhile func()) (gets, sets int32) {
		data, contentType := fileForm("save", "a.txt", 5000)
		body := &slowBody{rest: bytes.NewReader(data), start: 200, wait: make(chan struct{})}
		gets, sets = store.gets.Load(), store.sets.Load()
		go func() {
			time.Sleep(20 * time.Millisecond) // the server has the start of the body
			meanwhile()
			time.Sleep(pause)
			close(body.wait)
		}()
		got := p.sendFile(t.Context(), body, contentType, 0)
		wantStatus(t, "a form with a file", got, http.StatusOK)
		p.token = cmp.Or(got.header.Get(pageHeader), p.token)
		receive(t, "the path", s.c.paths)
		return store.gets.Load() - gets, store.sets.Load() - sets
	}
	other := "g2"
	for savesOf(other) == savesOf("g1") {
		other += "x"
	}
	quick := 0
	for range 20 { // a busy computer can need more than 100 ms
		savesOf(other).Add(1)
		if gets, sets := send(0, func() { savesOf(other).Add(1) }); gets == 1 && sets == 1 {
			quick++
		}
	}
	if quick == 0 {
		t.Error("a form with a small file never needs only one read and one write")
	}
	if gets, _ := send(quickBody, func() {}); gets != 2 {
		t.Errorf("a slow body: %d reads, want 2", gets)
	}
	same := loadPageOf(t, s.Server, "/", "g1")
	if gets, sets := send(0, func() { same.post(t, "/", "setNote", "note", "in the meantime") }); gets != 3 || sets != 2 {
		t.Errorf("a save of the same session: %d reads and %d writes with its own ones, want 3 and 2", gets, sets)
	}
}

// mountingController changes a stored field in Mount, for example to keep it in a limit.
type mountingController struct{ *fileController }

func (c mountingController) Mount(s fileState, _ *Context) (fileState, error) {
	s.Kept = "mount"
	return s, nil
}

// A form with a file takes only the fields that a different request changed while its body
// arrived. A field that Mount changed stays.
func TestFileAfterMount(t *testing.T) {
	t.Chdir(t.TempDir())
	store, _ := newRedisStore(t)
	c := mountingController{newFileController()}
	srv, _ := setupTopicServer(t, c, AsState(&fileState{}), filePage, WithAuthenticator(headerGroupAuth{}),
		WithUpload("doc", UploadConfig{MaxFileSize: 100_000}), WithSessionStore(store))
	releasedWrite(t, store, `{"Note":"old","Kept":"old"}`)
	p := &browserPage{srv: srv, path: "/", group: "g1"}
	data, contentType := fileForm("save", "a.txt", 5000)
	got := p.sendFile(t.Context(), bytes.NewReader(data), contentType, 0)
	wantStatus(t, "the file", got, http.StatusOK)
	wantIn(t, "the answer", got.body, "after [old]", "mount")
	if value := string(inStore(t, store, "/").data); !strings.Contains(value, `"Kept":"mount"`) {
		t.Errorf("the store has %s", value)
	}
}

// The store goes back to older data while the body arrives. The action then runs on the newer
// data that it has, and gives it back to the store. A change that came later still counts.
func TestFileWithAnOlderStore(t *testing.T) {
	for name, store := range storesWithCopy(t) {
		for _, later := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, a change after it: %v", name, later), func(t *testing.T) {
				deleteSession(t, store.SessionStore)
				s := newFileServer(t, WithSessionStore(store.SessionStore))
				p := loadPageOf(t, s.Server, "/", "g1")
				set := func(note, kept string) {
					form := url.Values{"lvt-action": {"set"}, "note": {note}, "kept": {kept}}
					p.do(t, http.MethodPost, "/", strings.NewReader(form.Encode()), http.Header{
						"Content-Type": {"application/x-www-form-urlencoded"}, pageHeader: {p.token},
					})
				}
				set("old", "old")
				restore := store.copy()
				set("new", "new")

				data, contentType := fileForm("save", "a.txt", 5000)
				body := &slowBody{rest: bytes.NewReader(data), start: 200, wait: make(chan struct{})}
				done := make(chan answered, 1)
				go func() { done <- p.sendFile(context.Background(), body, contentType, 0) }()
				time.Sleep(50 * time.Millisecond) // the server has the start of the body
				restore()
				want := "new"
				if later {
					p.post(t, "/", "setNote", "note", "later")
					want = "later"
				}
				close(body.wait)

				got := receive(t, "the answer", done)
				wantStatus(t, "the file", got, http.StatusOK)
				wantIn(t, "the answer", got.body, "after ["+want+"]")
				html := s.html(t)
				wantIn(t, "the store", html, "note-"+want+"-file")
				if !later {
					wantIn(t, "the store", html, "kept-new")
				}
			})
		}
	}
}

// The method runs one time or never, and each request gets an answer.
func TestFileActionEnds(t *testing.T) {
	type world struct {
		*fileServer
		p    *browserPage
		ws   *tab
		body *slowBody
		ct   string
		done chan answered
	}
	start := func(t *testing.T, action string) *world {
		s := newFileServer(t)
		p, ws := s.open(t)
		data, contentType := fileForm(action, "a.txt", 5000)
		return &world{s, p, ws, &slowBody{rest: bytes.NewReader(data), start: 200, wait: make(chan struct{})}, contentType, make(chan answered, 1)}
	}
	post := func(w *world, ctx context.Context) {
		go func() { w.done <- w.p.sendFile(ctx, w.body, w.ct, 3) }()
	}
	// closed waits until the server knows that the WebSocket is gone.
	closed := func(t *testing.T, w *world) {
		t.Helper()
		_ = w.ws.ws.Close()
		for range 1000 {
			if w.h.(*liveHandler).registry.Count() == 0 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("the connection does not close")
	}
	// closes waits until the reader of the server sees that the browser closed the WebSocket.
	closes := func(t *testing.T, w *world) {
		t.Helper()
		conn := w.h.(*liveHandler).registry.GetByGroup("g1")[0]
		_ = w.ws.ws.Close()
		<-conn.Left()
	}
	runs := func(t *testing.T, w *world, want int32) {
		t.Helper()
		if got := w.c.runs.Load(); got != want {
			t.Errorf("the method ran %d times, want %d", got, want)
		}
	}
	// queued makes the loop busy, and waits until the file waits in its queue.
	queued := func(t *testing.T, w *world, ctx context.Context) {
		t.Helper()
		w.ws.send(t, "signOut", nil)
		receive(t, "the busy method", w.c.inside)
		close(w.body.wait)
		post(w, ctx)
		conn := w.h.(*liveHandler).registry.GetByGroup("g1")[0]
		for range 1000 {
			if len(conn.DispatchChan) > 0 {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("the action does not wait in the queue")
	}

	t.Run("the WebSocket closes before the body ends", func(t *testing.T) {
		w := start(t, "save")
		w.ws.do(t, "setNote", "note", "x")
		post(w, t.Context())
		time.Sleep(50 * time.Millisecond)
		closed(t, w)
		close(w.body.wait)
		got := receive(t, "the answer", w.done)
		wantStatus(t, "the file", got, http.StatusOK)
		wantIn(t, "the answer", got.body, "note-x-file")
		runs(t, w, 1)
	})

	// The browser closes the tab after a click. The click still counts, also with a push
	// in the queue that nobody can get any more.
	t.Run("a click before the WebSocket closes", func(t *testing.T) {
		for range 8 {
			w := start(t, "save")
			w.ws.send(t, "signOut", nil)
			receive(t, "the busy method", w.c.inside)
			conn := w.h.(*liveHandler).registry.GetByGroup("g1")[0]
			for range 3 {
				conn.EnqueueDispatchWait(t.Context(), &session.DispatchRequest{Action: "inc"})
			}
			w.ws.send(t, "setNote", map[string]any{"note": "last"})
			closes(t, w)
			w.c.release <- struct{}{}
			closed(t, w)
			wantIn(t, "the store", w.html(t), "note-last")
		}
	})

	t.Run("the WebSocket closes while the action waits", func(t *testing.T) {
		w := start(t, "save")
		queued(t, w, t.Context())
		_ = w.ws.ws.Close()
		time.Sleep(50 * time.Millisecond) // the reader sees it
		w.c.release <- struct{}{}
		// The loop takes the action or the end of the connection, whichever it sees first.
		got := receive(t, "the answer", w.done)
		wantStatus(t, "the file", got, http.StatusOK)
		runs(t, w, 1)
		wantIn(t, "the store", w.html(t), "-file")
	})

	t.Run("the WebSocket closes during the method", func(t *testing.T) {
		w := start(t, "slow")
		close(w.body.wait)
		post(w, t.Context())
		receive(t, "the method", w.c.inside)
		closes(t, w)
		w.c.release <- struct{}{}
		got := receive(t, "the answer", w.done)
		wantStatus(t, "the file", got, http.StatusOK)
		wantIn(t, "the answer", got.body, "-file", "a.txt after", `"success":true`)
		runs(t, w, 1)
		wantIn(t, "the store", w.html(t), "-file")
	})

	t.Run("the app closes the page while the action waits", func(t *testing.T) {
		w := start(t, "save")
		queued(t, w, t.Context())
		conn := w.h.(*liveHandler).registry.GetByGroup("g1")[0]
		conn.ClosedByApp.Store(true) // as LiveHandler.Close
		w.c.release <- struct{}{}
		wantStatus(t, "the file", receive(t, "the answer", w.done), http.StatusServiceUnavailable)
		runs(t, w, 0)
	})

	t.Run("Shutdown", func(t *testing.T) {
		for _, when := range []string{"before the body ends", "while it waits", "during the method"} {
			t.Run(when, func(t *testing.T) {
				w := start(t, map[bool]string{true: "slow", false: "save"}[when == "during the method"])
				switch when {
				case "before the body ends":
					post(w, t.Context())
					time.Sleep(50 * time.Millisecond)
				case "while it waits":
					queued(t, w, t.Context())
				default:
					close(w.body.wait)
					post(w, t.Context())
					receive(t, "the method", w.c.inside)
				}
				down := make(chan error, 1)
				go func() { down <- w.h.Shutdown(context.Background()) }()
				for !w.h.(*liveHandler).isShutdown.Load() {
					time.Sleep(time.Millisecond)
				}
				switch when {
				case "before the body ends":
					close(w.body.wait)
				case "during the method":
					w.c.release <- struct{}{} // the browser answers the close message at once, so mostly it has no WebSocket now
				default:
					w.c.release <- struct{}{}
				}
				got := receive(t, "the answer", w.done)
				wantStatus(t, "the file", got, http.StatusOK)
				if err := receive(t, "the end of Shutdown", down); err != nil {
					t.Error(err)
				}
				runs(t, w, 1)
			})
		}
	})

	t.Run("Redirect", func(t *testing.T) {
		w := start(t, "leave")
		close(w.body.wait)
		post(w, t.Context())
		got := receive(t, "the answer", w.done)
		wantStatus(t, "the file", got, http.StatusOK)
		if got.header.Get(locationHeader) != "/next" || got.body != `{"location":"/next","done":true}` {
			t.Errorf("the address is %q", got.header.Get(locationHeader))
		}
		w.ws.expectNothing(t, "after a redirect")
		w.ws.send(t, "inc", nil) // the address can be a download, and then the page stays
		wantIn(t, "the next update", asText(w.ws.update(t)), "count-1", "-file")
		runs(t, w, 1)
	})

	t.Run("panic", func(t *testing.T) {
		w := start(t, "boom")
		close(w.body.wait)
		post(w, t.Context())
		wantIn(t, "the update", asText(w.ws.brought(t, "the file", receive(t, "the answer", w.done))), errPanicked.Error())
		w.ws.do(t, "inc", "", nil)
		runs(t, w, 1)
	})

	t.Run("http.ErrAbortHandler", func(t *testing.T) {
		w := start(t, "abort")
		close(w.body.wait)
		post(w, t.Context())
		wantStatus(t, "the file", receive(t, "the end", w.done), 0)
		w.ws.send(t, "inc", nil)
		wantIn(t, "the next update", asText(w.ws.update(t)), "count-1", `"s":`)
		runs(t, w, 1)
	})

	t.Run("the end of the body is not valid", func(t *testing.T) {
		w := start(t, "save")
		conn, err := net.Dial("tcp", w.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		data, _ := io.ReadAll(w.body.rest)
		_, _ = fmt.Fprintf(conn, "POST / HTTP/1.1\r\nHost: x\r\nX-Group: g1\r\nCookie: "+w.p.browserIn(t).cookie+"\r\nAccept: application/json\r\n"+
			"Content-Type: %s\r\n%s: %s\r\n%s: 3\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\nno number\r\n",
			w.ct, pageHeader, w.p.token, numberHeader, len(data), data)
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("status %d, want 400", res.StatusCode)
		}
		runs(t, w, 0)
	})

	t.Run("the browser goes away", func(t *testing.T) {
		for _, when := range []string{"before the body ends", "after the last part", "while it waits", "during the method"} {
			t.Run(when, func(t *testing.T) {
				ctx, leave := context.WithCancel(t.Context())
				w := start(t, map[bool]string{true: "slow", false: "save"}[when == "during the method"])
				want := int32(1) // the server has the whole body, so the user expects that it counts
				switch when {
				case "before the body ends", "after the last part":
					want = 0
					if when == "after the last part" {
						w.body.start = w.body.rest.Len()
					}
					post(w, ctx)
					time.Sleep(50 * time.Millisecond)
					leave()
					w.body.broken = ctx.Err() // else the whole body can arrive
					close(w.body.wait)
				case "while it waits":
					want = 1 // the body is complete
					queued(t, w, ctx)
					leave()
					time.Sleep(50 * time.Millisecond) // the server sees it
					w.c.release <- struct{}{}
				default:
					close(w.body.wait)
					post(w, ctx)
					receive(t, "the method", w.c.inside)
					leave()
					w.c.release <- struct{}{}
				}
				receive(t, "the end", w.done)
				for range 200 { // the browser does not wait for the method
					if w.c.runs.Load() == want {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				w.ws.send(t, "inc", nil)
				updates := ""
				for !strings.Contains(updates, "count-1") || want == 1 && !strings.Contains(updates, `"answers":3`) {
					updates += asText(w.ws.update(t))
				}
				if want == 1 {
					// The server can see the end of the request too late. Then the browser asks for the full page.
					w.ws.send(t, "__full__", nil)
					wantIn(t, "the page", asText(w.ws.update(t)), "a.txt after")
				}
				runs(t, w, want)
			})
		}
	})
}

// A file without Dir stays until the WebSocket of its page closes. Without one, it goes with
// the answer.
func TestPostedFileStays(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("streaming %v", streaming), func(t *testing.T) {
			var opts []Option
			if streaming { // one such field makes core read each form part by part
				opts = append(opts, WithUpload("other", UploadConfig{Mode: UploadModeProxied}))
			}
			s := newFileServer(t, opts...)
			p, ws := s.open(t)
			other, otherWS := s.open(t)
			exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
			gone := func(path string) {
				t.Helper()
				for range 1000 {
					if !exists(path) {
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
				t.Errorf("the file %s stays", path)
			}

			p.saveFile("save", 1)
			first := receive(t, "the path", s.c.paths)
			other.saveFile("save", 1)
			third := receive(t, "the path", s.c.paths)
			_ = otherWS.ws.Close()
			gone(third)
			if !exists(first) {
				t.Error("a file goes while its page shows it")
			}
			// A page shows the files of the last request, so an older one goes. Without this,
			// one visitor can fill the disk.
			p.saveFile("save", 2)
			second := receive(t, "the path", s.c.paths)
			gone(first)
			p.saveFile("refused", 3)
			gone(second)
			gone(filepath.Dir(first))
			gone(filepath.Dir(second))

			// An Async of the action still needs its file.
			p.saveFile("later", 4)
			fourth := receive(t, "the path", s.c.paths)
			receive(t, "the work", s.c.inside)
			p.saveFile("save", 5)
			fifth := receive(t, "the path", s.c.paths)
			for ws.update(t)["answers"] != float64(5) {
				continue
			}
			s.c.release <- struct{}{}
			update := asText(ws.update(t))
			wantIn(t, "the result", update, "xxxxx", ErrNoHTTPContext.Error())
			p.saveFile("save", 6)
			gone(fourth)
			gone(fifth)
			sixth := receive(t, "the path", s.c.paths)
			_ = ws.ws.Close()
			gone(sixth)
			gone(filepath.Dir(sixth))

			wantStatus(t, "without a WebSocket", p.saveFile("save", 0), http.StatusOK)
			gone(receive(t, "the path", s.c.paths))
		})
	}
}

// If a server closes a connection without an answer, Chrome sends the request again. The
// action must not run again, and the second request gets the answer of the first one.
func TestPostedTwice(t *testing.T) {
	s := newFileServer(t)
	p, ws := s.open(t)
	files := func() int {
		found, _ := filepath.Glob(filepath.Join(".uploads", "*", "*"))
		return len(found)
	}
	for n, action := range []string{1: "save", 2: "leave", 3: "refused", 4: "boom", 5: "abort"} {
		if n == 0 {
			continue
		}
		t.Run(action, func(t *testing.T) {
			first := p.saveFile(action, n)
			runs, kept := s.c.runs.Load(), files()
			second := p.saveFile(action, n)
			if first.status == http.StatusOK && action != "leave" { // the browser already knows the place of the update
				first.status = http.StatusNoContent
				if action == "save" {
					first.header.Set(doneHeader, "1")
				}
			}
			if first.status != second.status || first.header.Get(locationHeader) != second.header.Get(locationHeader) ||
				first.header.Get(doneHeader) != second.header.Get(doneHeader) {
				t.Errorf("the second answer is %v, want %v", second, first)
			}
			if got := s.c.runs.Load(); got != runs {
				t.Errorf("the method ran %d times, want %d", got, runs)
			}
			for range 200 {
				if files() == kept {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			t.Errorf("%d files, want %d", files(), kept)
		})
	}
	// After a redirect with status 307 or 308, the browser sends the form to the new address.
	runs := s.c.runs.Load()
	for _, want := range []int{http.StatusOK, http.StatusNoContent} {
		body, contentType := fileForm("save", "a.txt", 5)
		wantStatus(t, "a different address", p.sendFileTo(t.Context(), "/other", bytes.NewReader(body), contentType, 1), want)
	}
	if got := s.c.runs.Load(); got != runs+1 {
		t.Errorf("the method ran %d times for a different address, want 1", got-runs)
	}
	ws.do(t, "setNote", "note", "alive") // also after a panic and a redirect
}

// A copied link can have the token of another page. The client adds its own at the end.
func TestFileAfterLinkWithToken(t *testing.T) {
	s := newFileServer(t)
	address := "/?" + pageParam + "=AAAAAAAAAAAAAAAAAAAAAA.BBBBBBBBBBBBBBBBBBBBBB"
	p := loadPageOf(t, s.Server, address, "g1")
	ws := p.connect(t, address)
	wantIn(t, "the update", asText(ws.brought(t, "the file", p.saveFile("save", 1))), "a.txt after")
}

// The WriteTimeout of a server is for the answer, not for the wait in the queue.
func TestPostedFileWriteTimeout(t *testing.T) {
	c := newFileController()
	t.Chdir(t.TempDir())
	h, err := New("page", WithParseText(filePage), WithDevMode(true), WithAuthenticator(headerGroupAuth{}),
		WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h.Handle(c, AsState(&fileState{})))
	srv.Config.WriteTimeout, srv.Config.ReadTimeout = 300*time.Millisecond, 300*time.Millisecond
	srv.Start()
	defer srv.Close()
	p := loadPageOf(t, srv, "/", "g1")
	ws := p.connect(t, "/")

	ws.send(t, "signOut", nil)
	receive(t, "the busy method", c.inside)
	done := make(chan answered, 1)
	go func() { done <- p.saveFile("save", 2) }()
	time.Sleep(600 * time.Millisecond)
	c.release <- struct{}{}
	wantStatus(t, "the file", receive(t, "the answer", done), http.StatusNoContent)
	if n := c.runs.Load(); n != 1 {
		t.Errorf("the method ran %d times", n)
	}
	time.Sleep(400 * time.Millisecond) // an old limit must not end the next request
	wantStatus(t, "the next file", p.saveFile("save", 3), http.StatusOK)
}

// The page closes while the file waits. Then the method runs over HTTP, and the limit of the
// server is still only for the answer. Middleware can also take the limit away for an upload.
func TestPostedFileWriteTimeoutAfterWait(t *testing.T) {
	s := newFileServer(t)
	srv := httptest.NewUnstartedServer(s.Config.Handler)
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	defer srv.Close()
	p := loadPageOf(t, srv, "/", "g1")
	ws := p.connect(t, "/")
	ws.send(t, "signOut", nil)
	receive(t, "the busy method", s.c.inside)
	done := make(chan answered, 1)
	go func() { done <- p.saveFile("slow", 2) }()
	time.Sleep(100 * time.Millisecond)
	_ = ws.ws.Close()
	receive(t, "the method of the file", s.c.inside)
	time.Sleep(600 * time.Millisecond)
	s.c.release <- struct{}{}
	s.c.release <- struct{}{}
	got := receive(t, "the answer", done)
	wantStatus(t, "the file", got, http.StatusOK)
	wantIn(t, "the answer", got.body, "a.txt after")
}

// Middleware can read the form, for example for a CSRF token. Then the body is closed or nil.
func TestPostedFormReadBefore(t *testing.T) {
	for name, after := range map[string]func(*http.Request){
		"closed": func(r *http.Request) { _ = r.Body.Close() },
		"nil":    func(r *http.Request) { r.Body = nil },
		"empty":  func(r *http.Request) { r.Body = http.NoBody },
	} {
		t.Run(name, func(t *testing.T) {
			s := newFileServer(t)
			inner := s.Config.Handler
			s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					if err := r.ParseMultipartForm(1 << 20); err != nil {
						t.Error(err)
					}
					after(r)
				}
				inner.ServeHTTP(w, r)
			})
			p, ws := s.open(t)
			wantIn(t, "the update", asText(ws.brought(t, "the file", p.saveFile("save", 1))), "a.txt after")
		})
	}
}

type userAuth struct{ headerGroupAuth }

func (userAuth) Identify(r *http.Request) (string, error) { return r.Header.Get("X-User"), nil }

// The token of a page is no secret, so it opens nothing for a different user.
func TestPageOfAnotherUser(t *testing.T) {
	s := newFileServer(t, WithAuthenticator(userAuth{}))
	p, ws := s.open(t)
	ws.do(t, "inc", "", nil)
	body, contentType := fileForm("save", "a.txt", 5)
	req, _ := http.NewRequest(http.MethodPost, s.URL+"/", bytes.NewReader(body))
	req.Header = http.Header{"X-Group": {"g1"}, "X-User": {"mallory"}, "Accept": {"application/json"}, "Content-Type": {contentType}, pageHeader: {p.token}, numberHeader: {"1"}}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusGone || strings.Contains(string(data), "count-1") {
		t.Errorf("a different user gets %d %s", res.StatusCode, data)
	}
	ws.expectNothing(t, "the action of a different user")

	// After a link from / to /b, the client has the name of /b. The data of / stay there.
	ws.do(t, "setNote", "note", "of the first page")
	b := loadPageOf(t, s.Server, "/b", "g1")
	if first := asText(b.connect(t, "/").first); strings.Contains(first, "of the first page") || !strings.Contains(first, "note-") {
		t.Errorf("the page /b gets %s", first)
	}
}

func TestProgressClosesNoTab(t *testing.T) {
	s := newFileServer(t, WithWebSocketBufferSize(10))
	p, _ := s.open(t)
	_, other := s.open(t)
	h := s.h.(*liveHandler)
	var progress []upload.UploadProgressMessage
	own := loadPageOf(t, s.Server, "/", "g1")
	ws := own.connect(t, "/")
	body, contentType := fileForm("save", "a.txt", 90_000)
	wantStatus(t, "the file", own.sendFile(t.Context(), bytes.NewReader(body), contentType, 1), http.StatusOK)
	for {
		update := ws.next(t, "the update")
		if update["type"] != "upload_progress" {
			wantIn(t, "the result", asText(update), `"answers":1`)
			break
		}
		var m upload.UploadProgressMessage
		if err := json.Unmarshal([]byte(asText(update)), &m); err != nil {
			t.Fatal(err)
		}
		progress = append(progress, m)
	}
	if len(progress) == 0 {
		t.Error("the page gets no progress")
	}
	other.expectNothing(t, "the progress of a different tab")

	// A queue that nobody empties.
	stuck := &session.Connection{Conn: stuckConn{make(chan struct{})}, GroupID: "stuck", PageName: p.token[:pageIDSize], PageID: strings.Repeat("a", pageRandomSize)}
	h.registry.Register(stuck, 10)
	token := pageToken{name: stuck.PageName, id: stuck.PageID}
	for i := range int64(100) {
		h.reportProgress(token, "", "stuck", i, 100)
	}
	if stuck.HasLeft() {
		t.Error("the progress closes the connection")
	}
	for range 5 { // the messages that the browser needs still have room
		if err := stuck.Send(WSTextMessage, []byte("{}")); err != nil {
			t.Fatal(err)
		}
	}
	if stuck.HasLeft() {
		t.Error("the queue has no room for an update")
	}
	close(stuck.Conn.(stuckConn).free)
	h.registry.Unregister(stuck)
}

// stuckConn takes no message until free is closed.
type stuckConn struct{ free chan struct{} }

func (c stuckConn) ReadMessage() (int, []byte, error) { <-c.free; return 0, nil, io.EOF }
func (c stuckConn) WriteMessage(int, []byte) error    { <-c.free; return nil }
func (c stuckConn) Close() error                      { return nil }

// The request with the file can go to a different server than the WebSocket of its page.
func TestFileOnAnotherServer(t *testing.T) {
	store, mr := newRedisStore(t)
	var servers [2]*fileServer
	for i := range servers {
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		servers[i] = newFileServer(t, WithSessionStore(store), WithPubSubBroadcaster(pubsub.NewRedisBroadcaster(client)))
	}
	here, away := servers[0], servers[1]
	p, ws := here.open(t)
	_, other := here.open(t)
	ws.do(t, "setNote", "note", "one")
	ws.do(t, "inc", "", nil)

	// It does not know the untagged data of the page, but the action works.
	toAway := *p
	toAway.srv = away.Server
	got := toAway.saveFile("save", 1)
	wantStatus(t, "the file", got, http.StatusOK)
	wantIn(t, "the answer", got.body, "note-one-file", "a.txt after [one] at 0")
	wantIn(t, "the HTML", away.html(t), "note-one-file")
	update := asText(ws.update(t))
	wantIn(t, "the sync of the own tab", update, "note-one-file")
	if strings.Contains(update, "count") {
		t.Errorf("the sync changes the count: %s", update)
	}
	other.expectNothing(t, "a field without sync, in a different tab")

	// So the next click of the page can empty the field.
	ws.do(t, "setNote", "note", "")
	if html := here.html(t); !strings.Contains(html, "<p>note-</p>") {
		t.Errorf("the emptied field is not empty: %s", html)
	}

	// A field with sync goes to all tabs of the page, one time to each.
	toAway.saveFile("setSynced", 2)
	wantIn(t, "the own tab", asText(ws.update(t)), "synced-yes")
	wantIn(t, "a different tab", asText(other.update(t)), "synced-yes")
	ws.expectNothing(t, "a second sync")
}

// contextController gives the Context of an action to a test.
type contextController struct{ *fileController }

type routeKey struct{}

// Keep reads the Context of its action in the method, in its Async and in the result.
func (c *contextController) Keep(s fileState, ctx *Context) (fileState, error) {
	route := func() string {
		of := func(ctx context.Context) string {
			v, _ := ctx.Value(routeKey{}).(*atomic.Value)
			return fmt.Sprint(v.Load())
		}
		return of(ctx) + " " + of(ctx.Request().Context()) + " " + of(ctx.ConnectRequest().Context())
	}
	c.wait("the method")
	s.Text = fmt.Sprint(route(), ctx.Err())
	Async(ctx, func(context.Context) (string, error) { early := route(); c.wait("the work"); return early, nil }, func(s fileState, early string, _ error) (fileState, error) {
		s.Text = fmt.Sprint(early, " ", route(), ctx.Err())
		return s, nil
	})
	return s, nil
}

// A router such as chi uses the value of a request again for the next one, and middleware
// can give a request a time limit.
func TestPostedContext(t *testing.T) {
	c := &contextController{newFileController()}
	t.Chdir(t.TempDir())
	tmpl, err := New("page", WithParseText(filePage), WithDevMode(true), WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	if err != nil {
		t.Fatal(err)
	}
	h := tmpl.Handle(c, AsState(&fileState{}))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := &atomic.Value{}
		route.Store(map[bool]string{true: "page", false: "form"}[r.Method == http.MethodGet])
		ctx, end := context.WithTimeout(context.WithValue(r.Context(), routeKey{}, route), 300*time.Millisecond)
		defer end()
		h.ServeHTTP(w, r.WithContext(ctx))
		route.Store("of a different user")
	}))
	t.Cleanup(srv.Close)
	p := loadPageOf(t, srv, "/", "g1")
	ws := p.connect(t, "/")
	done := make(chan answered, 1)
	go func() { done <- p.saveFile("keep", 1) }()
	receive(t, "the method", c.inside)
	time.Sleep(400 * time.Millisecond) // more than the limit
	c.release <- struct{}{}
	wantStatus(t, "the file", receive(t, "the answer", done), http.StatusNoContent)
	wantIn(t, "the method", asText(ws.update(t)), "form form form", "nil")
	receive(t, "the work", c.inside)
	c.release <- struct{}{}
	wantIn(t, "the result of the Async", asText(ws.update(t)), "page page page page page page", "nil")
}

type annAuth struct{ headerGroupAuth }

func (annAuth) Identify(*http.Request) (string, error) { return "ann", nil }

// A tab of the user waits with a file. What a different tab does decides if it runs.
func TestPostedWhileAnotherTab(t *testing.T) {
	for _, does := range []string{"closes", "ends the session"} {
		t.Run(does, func(t *testing.T) {
			waitForLoop(t, 10*time.Second)
			s := newFileServer(t, WithAuthenticator(annAuth{}))
			p, ws := s.open(t)
			_, other := s.open(t)
			ws.send(t, "signOut", nil)
			receive(t, "the busy method", s.c.inside)
			done := make(chan answered, 1)
			go func() { done <- p.saveFile("save", 2) }()
			time.Sleep(100 * time.Millisecond)
			status, runs := http.StatusOK, int32(1)
			if does == "closes" {
				_ = other.ws.Close()
			} else {
				status, runs = http.StatusServiceUnavailable, 0
				if err := s.h.Close(UserTopic("ann"), "signed out"); err != nil {
					t.Fatal(err)
				}
			}
			time.Sleep(50 * time.Millisecond)
			s.c.release <- struct{}{}
			wantStatus(t, "the file", receive(t, "the answer", done), status)
			if got := s.c.runs.Load(); got != runs {
				t.Errorf("the method ran %d times, want %d", got, runs)
			}
		})
	}
}

func waitForLoop(t *testing.T, d time.Duration) {
	old := maxLoopWait
	maxLoopWait = d
	t.Cleanup(func() { maxLoopWait = old })
}

// The user sends a file while the page works, and then loads the page again.
func TestPostedReload(t *testing.T) {
	store, _ := newRedisStore(t)
	s := newFileServer(t, WithSessionStore(store))
	p, ws := s.open(t)
	ws.send(t, "signOut", nil)
	receive(t, "the busy method", s.c.inside)
	ctx, leave := context.WithCancel(t.Context())
	body, contentType := fileForm("checked", "a.txt", 5)
	done := make(chan answered, 1)
	go func() { done <- p.sendFile(ctx, bytes.NewReader(body), contentType, 2) }()
	time.Sleep(100 * time.Millisecond)
	leave()
	time.Sleep(20 * time.Millisecond)
	_ = ws.ws.Close()
	for range 400 {
		if s.c.runs.Load() == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	wantIn(t, "the page after it", s.html(t), "note-saved")
	s.c.release <- struct{}{}
}

// Checked needs a request that did not end, as a query of a database does.
func (c *fileController) Checked(s fileState, ctx *Context) (fileState, error) {
	defer c.runs.Add(1)
	if err := ctx.Err(); err != nil {
		return s, err
	}
	s.Note = "saved"
	return s, nil
}

// Flash sets a flash.
func (c *fileController) Flash(s fileState, ctx *Context) (fileState, error) {
	ctx.SetFlash("ok", "Saved")
	return s, nil
}

// A flash of a form with a file is for the answer to this form.
func TestPostedFlash(t *testing.T) {
	const flash = `"Saved"`
	t.Chdir(t.TempDir())
	c := newFileController()
	srv, _, _ := setupTopicServerH(t, c, AsState(&fileState{}), `<p>{{.lvt.Flash "ok"}}</p><p>{{.Count}}</p><p>{{.lvt.Error "note"}}</p>`,
		WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	p := loadPageOf(t, srv, "/", "g1")
	ws := p.connect(t, "/")
	n := 0
	send := func(action string) string {
		n++
		body, contentType := fileForm(action, "a.txt", 5)
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/", bytes.NewReader(body))
		req.Header = http.Header{"X-Group": {"g1"}, "Accept": {"application/json"}, "Content-Type": {contentType}, pageHeader: {p.token}, numberHeader: {fmt.Sprint(n)}, dialogHeader: {"1"}}
		p.browserIn(t).send(req.Header)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		reply, _ := io.ReadAll(res.Body)
		tree, _ := json.Marshal(ws.brought(t, action, answered{res.StatusCode, string(reply), res.Header})["tree"])
		return string(tree)
	}
	for _, next := range []string{"save", "refused"} {
		wantIn(t, "the form with the flash", send("flash"), flash)
		if tree := send("noSuchMethod"); tree != "{}" { // of a button that only closes its dialog
			t.Errorf("a button without a method changes the page: %s", tree)
		}
		ws.send(t, "inc", nil) // a click keeps a flash until ClearFlash
		if tree := asText(ws.update(t)); strings.Contains(tree, `"0":`) {
			t.Errorf("a click changes the flash: %s", tree)
		}
		wantIn(t, "the form "+next, send(next), `"0":""`)
	}
}

// stepsController sends the form to the addresses in to, one after the other.
type stepsController struct {
	runs []string
	to   []string
	code int
}

func (c *stepsController) Save(s fileState, ctx *Context) (fileState, error) {
	c.runs = append(c.runs, ctx.Request().URL.RequestURI())
	if i := len(c.runs) - 1; i < len(c.to) {
		return s, ctx.Redirect(c.to[i], c.code)
	}
	s.Note = "ready"
	return s, nil
}

// After a redirect with status 307 or 308, the browser sends the form to the new address,
// and the action runs there. The new address can be the old one.
func TestPostedTo307(t *testing.T) {
	for name, to := range map[string][]string{
		"a different query":    {"./?step=2"},
		"the same address":     {""},
		"the same, two times":  {"", "/app/"},
		"there and back again": {"./?step=2", "/app/"},
	} {
		for _, code := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			t.Run(fmt.Sprint(name, " ", code), func(t *testing.T) {
				t.Chdir(t.TempDir())
				c := &stepsController{to: to, code: code}
				srv, _, h := setupTopicServerH(t, c, AsState(&fileState{}), filePage, WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
				srv.Config.Handler = http.StripPrefix("/app", h)
				p := loadPageOf(t, srv, "/app/", "g1")
				ws := p.connect(t, "/app/")
				at, body := "/app/", []byte(nil)
				for range to {
					var contentType string
					body, contentType = fileForm("save", "a.txt", 5)
					got := p.sendFileTo(t.Context(), at, bytes.NewReader(body), contentType, 1)
					wantStatus(t, "a step", got, code)
					next, err := (&url.URL{Path: "/app/"}).Parse(got.header.Get("Location"))
					if err != nil {
						t.Fatal(err)
					}
					at = next.String()
				}
				for _, status := range []int{http.StatusOK, http.StatusNoContent} { // the second one is a request that the browser repeats
					body, contentType := fileForm("save", "a.txt", 5)
					got := p.sendFileTo(t.Context(), at, bytes.NewReader(body), contentType, 1)
					wantStatus(t, "the last step", got, status)
					if status == http.StatusOK {
						wantIn(t, "the update", asText(ws.brought(t, "the last step", got)), "note-ready")
					}
				}
				if len(c.runs) != len(to)+1 {
					t.Errorf("the method ran at %q", c.runs)
				}
			})
		}
	}
}

// A request that the browser repeats gets the status of the first answer. With 303 in place
// of 307, the form would not go to the new address.
func TestPostedTwiceTo307(t *testing.T) {
	t.Chdir(t.TempDir())
	c := &stepsController{to: []string{"/other"}, code: http.StatusTemporaryRedirect}
	srv, _, _ := setupTopicServerH(t, c, AsState(&fileState{}), filePage, WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	p := loadPageOf(t, srv, "/", "g1")
	p.connect(t, "/")
	for range 2 {
		got := p.saveFile("save", 1)
		wantStatus(t, "the file", got, http.StatusTemporaryRedirect)
		if got.header.Get("Location") != "/other" || len(c.runs) != 1 {
			t.Errorf("to %q after %d runs", got.header.Get("Location"), len(c.runs))
		}
	}
}

// Steps calls a push 50 times, as for the progress of its work.
func (c *fileController) Steps(s fileState, ctx *Context) (fileState, error) {
	for i := range 50 {
		if err := ctx.Session().TriggerAction("step", map[string]any{"n": i + 1}); err != nil {
			return s, err
		}
	}
	return s, nil
}

func (c *fileController) Step(s fileState, ctx *Context) (fileState, error) {
	s.Count = ctx.GetInt("n")
	return s, nil
}

// A method that runs has the loop of its page, so its pushes wait. The last one arrives.
func TestLastPushArrives(t *testing.T) {
	for name, act := range map[string]func(*browserPage, *tab){
		"click": func(_ *browserPage, ws *tab) { ws.send(t, "steps", nil) },
		"file":  func(p *browserPage, _ *tab) { wantStatus(t, "the file", p.saveFile("steps", 1), http.StatusOK) },
	} {
		t.Run(name, func(t *testing.T) {
			s := newFileServer(t)
			p, ws := s.open(t)
			act(p, ws)
			for !strings.Contains(asText(ws.update(t)), "count-50") {
			}
		})
	}
}

// panelController has data that no tab and no reload keeps, and forms that redirect.
type panelController struct {
	wait  chan struct{}
	works atomic.Int32
}

type panelState struct {
	Open  bool
	Tab   string
	Count int
	Kept  string `lvt:"persist"`
}

const panelPage = `<p>{{if .Open}}open{{else}}closed{{end}}</p><p>count-{{.Count}}</p><p>tab-{{.Tab}}</p><p>kept-{{.Kept}}</p><p>flash-{{.lvt.Flash "ok"}}</p>`

func (c *panelController) Mount(s panelState, ctx *Context) (panelState, error) {
	s.Tab = ctx.GetString("tab") + ctx.UserID()
	if ctx.GetString("tab") == "away" {
		return s, ctx.Redirect("/other", http.StatusSeeOther)
	}
	if ctx.GetString("tab") == "broken" {
		return s, errors.New("the list is gone")
	}
	return s, nil
}

func (c *panelController) Open(s panelState, _ *Context) (panelState, error) {
	s.Open = true
	return s, nil
}

func (c *panelController) Tick(s panelState, _ *Context) (panelState, error) {
	s.Count++
	return s, nil
}

func (c *panelController) Work(s panelState, ctx *Context) (panelState, error) {
	Async(ctx, func(context.Context) (int, error) { <-c.wait; return 7, nil }, func(s panelState, n int, _ error) (panelState, error) {
		s.Count = n
		return s, nil
	})
	return s, nil
}

func (c *panelController) Save(s panelState, ctx *Context) (panelState, error) {
	s.Kept = ctx.GetString("kept")
	ctx.SetFlash("ok", "saved")
	if ctx.GetString("cookie") != "" {
		if err := ctx.SetCookie(&http.Cookie{Name: "theme", Value: "dark"}); err != nil {
			return s, err
		}
	}
	if ctx.GetString("async") != "" {
		Async(ctx, func(context.Context) (int32, error) { return c.works.Add(1), nil }, func(s panelState, _ int32, _ error) (panelState, error) { return s, nil })
	}
	return s, ctx.Redirect(ctx.GetString("to"), http.StatusSeeOther)
}

func panelServer(t *testing.T) (c *panelController, p *browserPage, ws *tab) {
	t.Chdir(t.TempDir())
	c = &panelController{wait: make(chan struct{})}
	srv, _, _ := setupTopicServerH(t, c, AsState(&panelState{}), panelPage, WithAuthenticator(headerGroupAuth{}), WithUpload("doc", UploadConfig{MaxFileSize: 100_000}))
	p = loadPageOf(t, srv, "/", "g1")
	return c, p, p.connect(t, "/")
}

func (p *browserPage) saveTo(t *testing.T, n int, to string, more ...string) answered {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for i, v := range append([]string{"lvt-action", "save", "to", to, "kept", "new"}, more...) {
		if i%2 == 1 {
			_ = w.WriteField(append([]string{"lvt-action", "save", "to", to, "kept", "new"}, more...)[i-1], v)
		}
	}
	f, _ := w.CreateFormFile("doc", "a.txt")
	_, _ = f.Write([]byte("x"))
	_ = w.Close()
	return p.sendFile(t.Context(), &b, w.FormDataContentType(), n)
}

// A form with a file that redirects to its own page shows this page as after a new load. The
// loop does it, so also the next push is right.
func TestPostedToOwnPage(t *testing.T) {
	for name, test := range map[string]struct{ to, address, tab string }{
		"the same address":  {"/", "", ""},
		"itself":            {"", "", ""},
		"a different query": {"/?tab=two", "/?tab=two", "two"},
		"a part of it":      {"/#list", "/#list", ""},
	} {
		t.Run(name, func(t *testing.T) {
			c, p, ws := panelServer(t)
			ws.send(t, "work", nil) // its result comes after the redirect
			ws.update(t)
			ws.send(t, "tick", nil)
			ws.update(t)
			ws.send(t, "open", nil)
			wantIn(t, "the click", asText(ws.update(t)), "open")

			var update map[string]any
			for _, done := range []string{"", "1"} { // the second one is a request that the browser repeats
				got := p.saveTo(t, 1, test.to)
				if done == "" {
					update = ws.brought(t, "the file", got)
				} else {
					wantStatus(t, "the repeated request", got, http.StatusNoContent)
				}
				if got.header.Get(addressHeader) != test.address || got.header.Get(doneHeader) != done || got.header.Get(locationHeader) != "" || strings.Contains(fmt.Sprint(got.header["Set-Cookie"]), "flash") {
					t.Errorf("the headers are %v", got.header)
				}
			}
			tree, _ := json.Marshal(update["tree"])
			wantIn(t, "the page", string(tree), `"s":["\u003cp\u003e"`, "closed", `"1":"0"`, `"2":"`+test.tab+`"`, `"3":"new"`, `"4":"saved"`)
			if update["answers"] != 1.0 {
				t.Errorf("the update answers %v, want 1", update["answers"])
			}
			ws.send(t, "tick", nil)
			wantIn(t, "a click after it", asText(ws.update(t)), `"tree":{"1":"1"}`)
			close(c.wait)
			wantIn(t, "the work", asText(ws.update(t)), `"1":"7"`)
		})
	}
}

// The browser must load the page itself if the method changes a cookie, or if Mount cannot
// make the page.
func TestPostedToOwnPageByBrowser(t *testing.T) {
	t.Run("cookie", func(t *testing.T) {
		_, p, _ := panelServer(t)
		got := p.saveTo(t, 1, "/", "cookie", "1")
		wantStatus(t, "the file", got, http.StatusSeeOther)
		wantIn(t, "the cookies", fmt.Sprint(got.header["Set-Cookie"]), "theme=dark", "lvt-flash=ok=saved")
		name, _, _ := strings.Cut(p.token, ".")
		_, page := p.do(t, http.MethodGet, "/", nil, http.Header{"Accept": {"application/json"}, pageHeader: {p.token}})
		wantIn(t, "the page for the client", page, `"page":"`+name+`"`)
	})
	t.Run("broken", func(t *testing.T) {
		c, p, ws := panelServer(t)
		ws.send(t, "tick", nil)
		ws.update(t)
		got := p.saveTo(t, 1, "/?tab=broken", "async", "1")
		wantStatus(t, "the file", got, http.StatusSeeOther)
		ws.send(t, "tick", nil) // the old page works as before
		wantIn(t, "a click", ws.joined(t, 2), `"1":"2"`)
		if n := c.works.Load(); n != 1 {
			t.Errorf("the Async of the method ran %d times", n)
		}
	})
	t.Run("away", func(t *testing.T) {
		_, p, _ := panelServer(t)
		got := p.saveTo(t, 1, "/?tab=away")
		wantStatus(t, "the file", got, http.StatusOK)
		wantIn(t, "the headers", fmt.Sprint(got.header), "X-Lvt-Location:[/other]", "lvt-flash")
	})
}

// A redirect to a different page comes in a header, so that no fetch loads the page and
// uses up its flash.
func TestRedirectOfClient(t *testing.T) {
	_, p, _ := panelServer(t)
	for n, how := range []string{"without a WebSocket", "with a WebSocket", "a repeated request"} {
		got := p.saveTo(t, min(n, 1), "/two")
		wantStatus(t, how, got, http.StatusOK)
		if got.header.Get(locationHeader) != "/two" || !strings.Contains(fmt.Sprint(got.header["Set-Cookie"]), "lvt-flash=ok=saved") {
			t.Errorf("%s: the headers are %v", how, got.header)
		}
	}
	old := &browserPage{srv: p.srv, group: "g1"} // a client that sends no token
	got := old.saveTo(t, 0, "/two")
	wantStatus(t, "an older client", got, http.StatusSeeOther)
	wantStatus(t, "the own page without a WebSocket", p.saveTo(t, 0, "/"), http.StatusSeeOther)
}

// If nobody waits for the request any more, the WebSocket gets the update itself. So a time
// limit of middleware loses nothing.
func TestPostedRequestEnds(t *testing.T) {
	s := newFileServer(t)
	p, ws := s.open(t)
	inner := s.Config.Handler
	s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			ctx, end := context.WithTimeout(r.Context(), 50*time.Millisecond)
			defer end()
			r = r.WithContext(ctx)
		}
		inner.ServeHTTP(w, r)
	})
	done := make(chan answered, 1)
	go func() { done <- p.saveFile("slow", 5) }()
	receive(t, "the method", s.c.inside)
	time.Sleep(100 * time.Millisecond)
	s.c.release <- struct{}{}
	got := receive(t, "the answer", done)
	wantStatus(t, "the file", got, http.StatusNoContent)
	if got.header.Get(doneHeader) != "1" {
		t.Error("the answer does not say that the action worked")
	}
	wantIn(t, "the update", asText(ws.update(t)), "a.txt after", `"answers":5`)
	ws.send(t, "inc", nil)
	if next := asText(ws.update(t)); strings.Contains(next, "a.txt") || !strings.Contains(next, "count-1") {
		t.Errorf("the next update is %s", next)
	}
}

// The browser can ask if a request arrived, also while the action runs. Without a number, the
// answer is the one that each client knows.
func TestPingAsksForAPost(t *testing.T) {
	s := newFileServer(t)
	p, ws := s.open(t)
	ask := func(n int) string {
		t.Helper()
		if err := ws.ws.WriteJSON(map[string]any{"action": "__ping__", "n": n}); err != nil {
			t.Fatal(err)
		}
		return asText(ws.update(t))
	}
	if got := ask(0); got != `{"pong":true}` {
		t.Errorf("a ping without a number gets %s", got)
	}
	wantIn(t, "an action that did not arrive", ask(7), `"has":false`)
	done := make(chan answered, 1)
	go func() { done <- p.saveFile("slow", 7) }()
	receive(t, "the method", s.c.inside)
	wantIn(t, "an action that runs", ask(7), `"has":true`, `"n":7`)
	s.c.release <- struct{}{}
	ws.brought(t, "the file", receive(t, "the answer", done))
	wantIn(t, "an action that ended", ask(7), `"has":true`)
}

// The places of the updates are the numbers of the messages of the WebSocket.
func TestPlaceOfAPostedUpdate(t *testing.T) {
	s := newFileServer(t)
	p := loadPageOf(t, s.Server, "/", "g1")
	ws := p.connect(t, "/")
	first := s.h.(*liveHandler).registry.GetByGroup("g1")[0].Place
	for i := range 3 {
		ws.do(t, "inc", "", nil)
		got := p.saveFile("save", i+1)
		ws.brought(t, "the file", got)
		if want := fmt.Sprint(first + uint64(2*i+2)); got.header.Get(placeHeader) != want {
			t.Errorf("the place is %s, want %s", got.header.Get(placeHeader), want)
		}
	}
}

// A browser whose WebSocket is dead can ask for the full page over HTTP.
func TestPostedFullPage(t *testing.T) {
	s := newFileServer(t)
	p, ws := s.open(t)
	ws.brought(t, "the file", p.saveFile("save", 1))
	ws.send(t, "inc", nil)
	ws.update(t)
	post := func(n int) answered {
		res, body := p.do(t, http.MethodPost, "/", strings.NewReader(`{"action":"__full__"}`), http.Header{"Accept": {"application/json"},
			"Content-Type": {"application/json"}, pageHeader: {p.token}, numberHeader: {fmt.Sprint(n)}})
		return answered{res.StatusCode, body, res.Header}
	}
	wantIn(t, "the full page", asText(ws.brought(t, "the full page", post(2))), `"s":`, "count-1", "a.txt after", `"a.txt"`)
	_ = ws.ws.Close()
	for s.h.(*liveHandler).registry.Count() > 0 {
		time.Sleep(time.Millisecond)
	}
	wantStatus(t, "without a WebSocket", post(3), http.StatusBadRequest)
}

func TestChangedPlaces(t *testing.T) {
	in := func(slots ...any) *treeNode { return &treeNode{Dynamics: slots} }
	list := []any{[]any{"r", "k"}}
	many := make([]any, maxChangedPlaces+1)
	for i := range many {
		many[i] = "a"
	}
	title := "T"
	for name, test := range map[string]struct {
		changes
		cause send.Cause
		want  string
	}{
		"two texts":        {changes{tree: in("a", nil, nil, "b")}, send.Cause{Answers: 1}, "[0 3]"},
		"a text and rows":  {changes{tree: in(in(nil, nil, in(nil, "a", list)))}, send.Cause{}, "[0.2.1 0.2.2]"},
		"a new block":      {changes{tree: in(in(nil, nil, &treeNode{Statics: []string{"a"}, Dynamics: []any{"b"}}))}, send.Cause{}, "[0.2]"},
		"a new list":       {changes{tree: in(nil, &treeNode{Range: &build.RangeData{}})}, send.Cause{}, "[1]"},
		"many in a block":  {changes{tree: in(in(many...))}, send.Cause{}, "[0]"},
		"nothing":          {changes{tree: in()}, send.Cause{}, "[]"},
		"many":             {changes{tree: in(many...)}, send.Cause{}, "all wait"},
		"a full page":      {changes{tree: &treeNode{Statics: []string{"a", "b"}, Dynamics: []any{"c"}}}, send.Cause{}, "all wait"},
		"a title":          {changes{tree: in("a"), Outside: send.Outside{Title: &title}}, send.Cause{}, "all wait"},
		"a field to reset": {changes{tree: in("a")}, send.Cause{Reset: []string{"note"}}, "all wait"},
	} {
		got := "all wait"
		if places, ok := changedPlaces(test.changes, test.cause); ok {
			got = fmt.Sprint(places)
		}
		if got != test.want {
			t.Errorf("%s: %s, want %s", name, got, test.want)
		}
	}
}
