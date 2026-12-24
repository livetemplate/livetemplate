package livetemplate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

// lostAnswer is a browser that is gone: no byte of the answer arrives.
type lostAnswer struct{ http.ResponseWriter }

func (lostAnswer) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func stepRequest(step int) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"action":"show","data":{"step":%d}}`, step)))
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Group", "http")
	return r
}

// answer gives a request to the handler and returns its message.
func answer(t *testing.T, h http.Handler, r *http.Request) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var message map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &message); err != nil {
		t.Errorf("%s: status %d: %s", r.Method, w.Code, w.Body)
	}
	return message
}

// showStep gives a step to the handler and returns the tree of the answer.
func showStep(t *testing.T, h http.Handler, step int) map[string]any {
	t.Helper()
	tree, _ := answer(t, h, stepRequest(step))["tree"].(map[string]any)
	return tree
}

// TestLostHTTPAnswer: the browser did not get an answer. So the next one has the
// full page, and not the changes to a page that the browser does not show.
func TestLostHTTPAnswer(t *testing.T) {
	_, _, h := setupTopicServerH(t, stepController{}, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	showStep(t, h, 0)
	h.ServeHTTP(lostAnswer{httptest.NewRecorder()}, stepRequest(1))

	if tree := showStep(t, h, 1); tree["s"] == nil {
		t.Errorf("the answer after a lost one is %v, want the full page", tree)
	}
	if tree := showStep(t, h, 1); len(tree) != 0 {
		t.Errorf("the answer after the full page is %v, want no change", tree)
	}
}

// TestLostHTTPAnswerBeforeAWaitingPost: a post that waits for the page while an
// answer gets lost uses the new page too.
func TestLostHTTPAnswerBeforeAWaitingPost(t *testing.T) {
	_, _, h := setupTopicServerH(t, stepController{}, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	showStep(t, h, 0)
	entry, _ := h.(*liveHandler).httpPages.Load("http")

	writing, goOn := make(chan struct{}), make(chan struct{})
	var all sync.WaitGroup
	all.Go(func() {
		h.ServeHTTP(slowLostAnswer{lostAnswer{httptest.NewRecorder()}, writing, goOn}, stepRequest(1))
	})
	<-writing // the first post holds the page
	entry.(*httpPage).lastAccessed.Store(0)
	second := httptest.NewRecorder()
	all.Go(func() { h.ServeHTTP(second, stepRequest(1)) })
	for entry.(*httpPage).lastAccessed.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	close(goOn)
	all.Wait()
	if !strings.Contains(second.Body.String(), `"s":[`) {
		t.Errorf("the waiting post got %s, want the full page", second.Body)
	}
}

// TestReloadDoesNotWaitForAPost: a post holds the page while it writes to a slow
// browser. A page load of the same user does not wait for it.
func TestReloadDoesNotWaitForAPost(t *testing.T) {
	_, _, h := setupTopicServerH(t, stepController{}, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	showStep(t, h, 0)
	writing, goOn := make(chan struct{}), make(chan struct{})
	var post sync.WaitGroup
	post.Go(func() {
		h.ServeHTTP(slowLostAnswer{lostAnswer{httptest.NewRecorder()}, writing, goOn}, stepRequest(1))
	})
	<-writing
	loaded := make(chan struct{})
	go func() {
		defer close(loaded)
		r := stepRequest(0)
		r.Method = http.MethodGet
		h.ServeHTTP(httptest.NewRecorder(), r)
	}()
	select {
	case <-loaded:
	case <-time.After(5 * time.Second):
		t.Error("the page load waits for the post")
	}
	close(goOn)
	post.Wait()
	<-loaded
}

type slowLostAnswer struct {
	lostAnswer
	writing, goOn chan struct{}
}

func (s slowLostAnswer) Write(b []byte) (int, error) {
	close(s.writing)
	<-s.goOn
	return s.lostAnswer.Write(b)
}

type leaveController struct {
	stepController
	arrived chan struct{}
}

// Leave ends when the browser is gone.
func (c leaveController) Leave(s stepState, ctx *Context) (stepState, error) {
	close(c.arrived)
	<-ctx.Done()
	return steps[1], nil
}

// TestBrowserLeavesDuringAPost: net/http takes a small answer into its buffer
// without an error also when the browser is gone. Only the context tells it.
func TestBrowserLeavesDuringAPost(t *testing.T) {
	c := leaveController{arrived: make(chan struct{})}
	_, _, h := setupTopicServerH(t, c, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	ended := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen := &writeErrors{ResponseWriter: w}
		h.ServeHTTP(seen, r)
		ended <- seen.err
	}))
	defer srv.Close()
	showStep(t, h, 0)

	ctx, leave := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader(`{"action":"leave"}`))
	req.Header = stepRequest(0).Header
	go func() { <-c.arrived; leave() }()
	if res, err := http.DefaultClient.Do(req); err == nil {
		_ = res.Body.Close()
		t.Fatal("the browser got an answer")
	}
	t.Logf("Write returned the error %v", <-ended)
	if tree := showStep(t, h, 1); tree["s"] == nil {
		t.Errorf("the answer after a lost one is %v, want the full page", tree)
	}
}

type writeErrors struct {
	http.ResponseWriter
	err error
}

func (w *writeErrors) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.err = errors.Join(w.err, err)
	return n, err
}

func (w *writeErrors) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// frames is a socket that keeps what core writes.
type frames struct{ all []map[string]any }

func (f *frames) ReadMessage() (int, []byte, error) { return 0, nil, errors.New("closed") }
func (f *frames) Close() error                      { return nil }
func (f *frames) WriteMessage(_ int, data []byte) error {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return err
	}
	f.all = append(f.all, m)
	return nil
}

type uploadReplyController struct {
	next stepState
	err  error
}

func (c *uploadReplyController) UploadPhotoComplete(stepState, *Context) (stepState, error) {
	return c.next, c.err
}

// TestFailedUploadAction: the answer says that the action failed, as the answer to
// another action does, and the page can show the error. The error of the form that
// the user submitted with the file stays.
func TestFailedUploadAction(t *testing.T) {
	t.Chdir(t.TempDir()) // for .uploads
	c := &uploadReplyController{}
	const page = stepPage + `{{if .lvt.HasError "title"}}<u>{{.lvt.Error "title"}}</u>{{end}}{{if .lvt.HasError "photo"}}<u>{{.lvt.Error "photo"}}</u>{{end}}{{if eq .Title "bad"}}{{index "" 5}}{{end}}`
	tmpl := Must(New("page", WithUpload("photo", UploadConfig{}), WithParseText(page)))
	h := tmpl.Handle(c, AsState(&stepState{})).(*liveHandler)
	registry := upload.NewRegistry()
	if err := registry.CreateUpload("photo", UploadConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := registry.GetUpload("photo").(*upload.Upload).AddEntry(&uploadtypes.UploadEntry{ID: "1", ClientName: "cat.png", Valid: true}); err != nil {
		t.Fatal(err)
	}
	socket := &frames{}
	conn := &session.Connection{Conn: socket, GroupID: "g", Page: tmpl.NewPage()}
	st := &connState{state: stepState{}, messages: map[string]string{"title": "no title"}, groupID: "g"}

	for _, step := range []struct {
		name, entry string
		next        stepState
		err         error
		errors      map[string]any
		tree        string // a part of the change of the page
	}{
		{"error of a field", "1", stepState{}, NewFieldError("name", errors.New("no name")), map[string]any{"name": "no name"}, "no name"},
		{"other error", "1", stepState{}, errors.New("the disk is full"), map[string]any{"_general": "the disk is full"}, "map[3:]"},
		{"error of the template", "1", stepState{Title: "bad"}, nil, map[string]any{"_general": pageErrorText}, "map[]"},
		{"no error", "1", stepState{Title: "good"}, nil, map[string]any{}, "map[0:good]"},
		{"a file that is gone", "2", stepState{}, nil, map[string]any{"photo": "the file did not arrive complete, upload it again"}, "the file did not arrive complete"},
		{"the file again", "1", stepState{Title: "good"}, nil, map[string]any{}, "map[6:]"},
	} {
		c.next, c.err = step.next, step.err
		socket.all = nil
		raw := []byte(`{"action":"upload_complete","upload_name":"photo","entry_ids":["` + step.entry + `"]}`)
		if err := h.handleUploadComplete(context.Background(), raw, st, registry, conn); err != nil {
			t.Fatal(err)
		}
		if len(socket.all) != 1 {
			t.Fatalf("%s: %d messages, want one", step.name, len(socket.all))
		}
		meta := socket.all[0]["meta"].(map[string]any)
		if meta["success"] != (len(step.errors) == 0) || meta["action"] != "upload_photo_complete" || !reflect.DeepEqual(meta["errors"], step.errors) {
			t.Errorf("%s: the answer says %v", step.name, meta)
		}
		if got := fmt.Sprint(socket.all[0]["tree"]); !strings.Contains(got, step.tree) {
			t.Errorf("%s: the change of the page is %s, want %s", step.name, got, step.tree)
		}
		want := map[string]string{"title": "no title"}
		for field, message := range step.errors {
			want[field] = message.(string)
		}
		if step.name != "error of the template" && !maps.Equal(st.getMessages(), want) {
			t.Errorf("%s: the page has the errors %v, want %v", step.name, st.getMessages(), want)
		}
	}
}

type badPageState struct{ N int }

type badPageController struct{}

func (badPageController) Set(s badPageState, ctx *Context) (badPageState, error) {
	s.N = ctx.GetInt("n")
	return s, nil
}

func (badPageController) Later(s badPageState, ctx *Context) (badPageState, error) {
	Async(ctx, func(context.Context) (int, error) { return 7, nil },
		func(s badPageState, n int, err error) (badPageState, error) { s.N = n; return s, err })
	s.N = 1
	return s, nil
}

// badPage has an error in the template when N is 1.
const badPage = `<p>{{.N}}</p>{{if eq .N 1}}{{index "" 5}}{{end}}{{if .lvt.Pending}}<i>wait</i>{{end}}`

// TestTemplateErrorAnswersTheAction: the browser holds the form until its answer
// comes, so an action whose page has an error gets an answer too.
func TestTemplateErrorAnswersTheAction(t *testing.T) {
	srv, _, _ := setupTopicServerH(t, badPageController{}, AsState(&badPageState{}), badPage, WithAuthenticator(headerGroupAuth{}))
	tab := openTab(t, srv, "/", "bad")
	logs := captureSlog(t)

	tab.send(t, "set", map[string]any{"n": 1})
	answer := tab.next(t, "the action whose page has an error")
	meta := answer["meta"].(map[string]any)
	if meta["success"] != false || meta["action"] != "set" || fmt.Sprint(answer["tree"]) != "map[]" {
		t.Errorf("the answer is %v", answer)
	}
	if errs := fmt.Sprint(meta["errors"]); !strings.Contains(errs, "_general") || strings.Contains(errs, "index") {
		t.Errorf("the errors are %s, want one without the text of the template error", errs)
	}
	if !strings.Contains(logs.String(), "error calling index") {
		t.Errorf("the log does not have the error of the template: %s", logs.String())
	}

	tab.send(t, "set", map[string]any{"n": 2})
	if tree := tab.next(t, "the next action")["tree"].(map[string]any); tree["0"] != "2" {
		t.Errorf("the next action sends %v", tree)
	}
}

// TestTemplateErrorKeepsAsyncWork: the action did its work, and only its page has
// an error. So the Async work of the action runs, and shows its result.
func TestTemplateErrorKeepsAsyncWork(t *testing.T) {
	srv, _, _ := setupTopicServerH(t, badPageController{}, AsState(&badPageState{}), badPage, WithAuthenticator(headerGroupAuth{}))
	tab := openTab(t, srv, "/", "bad")
	tab.send(t, "later", nil)
	tab.next(t, "the action whose page has an error")
	if tree := tab.next(t, "the result of the Async work")["tree"].(map[string]any); tree["0"] != "7" || strings.Contains(fmt.Sprint(tree), "wait") {
		t.Errorf("the result sends %v", tree)
	}
}

// TestRateLimitAnswerHasATree: the client reads the tree of each answer, and
// null stops it before it opens the form again.
func TestRateLimitAnswerHasATree(t *testing.T) {
	srv, _, _ := setupTopicServerH(t, badPageController{}, AsState(&badPageState{}), badPage, WithAuthenticator(headerGroupAuth{}), WithMessageRateLimit(0.001, 1))
	tab := openTab(t, srv, "/", "fast")
	tab.send(t, "set", map[string]any{"n": 2})
	tab.next(t, "the first action")
	tab.send(t, "set", map[string]any{"n": 3})
	answer := tab.next(t, "the refused action")
	if tree, ok := answer["tree"].(map[string]any); !ok || len(tree) != 0 {
		t.Errorf("the tree is %v, want an empty one", answer["tree"])
	}
}

// TestErrorsIsAnObject: an app reads Object.keys(event.detail.errors), so each
// message has an object, and never null.
func TestErrorsIsAnObject(t *testing.T) {
	srv, _, h := setupTopicServerH(t, badPageController{}, AsState(&badPageState{}), badPage, WithAuthenticator(headerGroupAuth{}))
	tab := openTab(t, srv, "/", "g")
	got := map[string]map[string]any{"the first tree of a socket": tab.first}

	tab.send(t, "set", map[string]any{"n": 2})
	got["an action"] = tab.next(t, "an action")

	tab.send(t, "set", map[string]any{"n": 1})
	got["a refusal"] = tab.next(t, "a refusal")
	delete(got["a refusal"]["meta"].(map[string]any)["errors"].(map[string]any), "_general")

	get := stepRequest(0)
	get.Method = http.MethodGet
	got["the first tree over HTTP"] = answer(t, h, get)

	for name, message := range got {
		if errs, ok := message["meta"].(map[string]any)["errors"].(map[string]any); !ok || len(errs) != 0 {
			t.Errorf("%s: errors is %v, want {}", name, message["meta"])
		}
	}
}

type pushController struct{ badPageController }

func (pushController) Feed(s badPageState, ctx *Context) (badPageState, error) {
	events := make(chan int, 1)
	events <- 5
	Stream(ctx, "feed", func(context.Context) (<-chan int, error) { return events, nil },
		func(s badPageState, n int) (badPageState, error) { s.N = n; return s, nil })
	return s, nil
}

// TestPushHasNoMeta: the browser opens the waiting form for each message with
// meta. So an update that answers no action of this browser has none.
func TestPushHasNoMeta(t *testing.T) {
	srv, _, h := setupTopicServerH(t, pushController{}, AsState(&badPageState{N: 2}), badPage, WithAuthenticator(headerGroupAuth{}))
	tab := openTab(t, srv, "/", "g")
	check := func(what, value string) {
		t.Helper()
		message := tab.next(t, what)
		if !isPush(message) {
			t.Errorf("%s is %v, want a tree and no meta", what, message)
		}
		if tree := message["tree"].(map[string]any); tree["0"] != value {
			t.Errorf("%s sends %v, want %s in slot 0", what, tree, value)
		}
	}

	for _, conn := range h.(*liveHandler).registry.GetByGroup("g") {
		conn.EnqueueDispatch(&session.DispatchRequest{Action: "set", Data: map[string]any{"n": 3}})
	}
	check("a push", "3")

	tab.send(t, "later", nil)
	if meta := tab.next(t, "the action")["meta"].(map[string]any); meta["action"] != "later" {
		t.Errorf("the reply says %v", meta)
	}
	check("the result of the Async work", "7")

	tab.send(t, "feed", nil)
	tab.next(t, "the action")
	check("the event of a stream", "5")
}

type reloadState struct {
	Name string `lvt:"persist"`
	Open bool
}

type reloadController struct{}

func (reloadController) Open(s reloadState, _ *Context) (reloadState, error) {
	s.Open = true
	return s, nil
}

// TestReloadOverHTTPStartsANewPage: after a reload, the browser has the page of
// the GET, and not the last answer to a post. This is also true for an app that
// keeps a field in the session.
func TestReloadOverHTTPStartsANewPage(t *testing.T) {
	_, _, h := setupTopicServerH(t, reloadController{}, AsState(&reloadState{}), `<p>{{if .Open}}open{{else}}closed{{end}}</p>`,
		WithAuthenticator(headerGroupAuth{}), WithSessionStore(NewMemorySessionStore()))
	do := func(method string) map[string]any {
		r := stepRequest(0)
		r.Method, r.Body = method, io.NopCloser(strings.NewReader(`{"action":"open"}`))
		tree, _ := answer(t, h, r)["tree"].(map[string]any)
		return tree
	}
	do(http.MethodGet)
	do(http.MethodPost)
	if tree := fmt.Sprint(do(http.MethodGet)); !strings.Contains(tree, "closed") {
		t.Fatalf("the reload shows %s", tree)
	}
	if tree := fmt.Sprint(do(http.MethodPost)); !strings.Contains(tree, "open") {
		t.Errorf("the page shows closed, and the answer to the action is %s", tree)
	}
}

// TestAPageLoadFreesTheOldCopy: after a GET nobody needs the page that the last post
// kept, so the server does not keep its tree. The address of a page can look like a file.
func TestAPageLoadFreesTheOldCopy(t *testing.T) {
	_, _, h := setupTopicServerH(t, stepController{}, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	for _, path := range []string{"/", "/files/app.js"} {
		showStep(t, h, 1)
		get := stepRequest(0)
		get.Method, get.URL.Path = http.MethodGet, path
		answer(t, h, get)
		entry, _ := h.(*liveHandler).httpPages.Load("http")
		if entry.(*httpPage).page.copy != nil {
			t.Errorf("%s: the server keeps the tree of a page that no browser shows", path)
		}
		if tree := showStep(t, h, 1); tree["s"] == nil {
			t.Errorf("%s: the answer after the reload is %v, want the full page", path, tree)
		}
	}
}

// TestPostDuringAPageLoad: the browser shows the page of the GET at the end, so the
// post that ran at the same time must not be the base of the next answer.
func TestPostDuringAPageLoad(t *testing.T) {
	c := &slowMountController{arrived: make(chan struct{}), goOn: make(chan struct{})}
	_, _, h := setupTopicServerH(t, c, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	loaded := make(chan struct{})
	go func() {
		defer close(loaded)
		get := stepRequest(0)
		get.Method = http.MethodGet
		answer(t, h, get)
	}()
	<-c.arrived
	showStep(t, h, 1)
	close(c.goOn)
	<-loaded
	if tree := showStep(t, h, 1); tree["s"] == nil {
		t.Errorf("the answer after the page load is %v, want the full page", tree)
	}
}

type slowMountController struct {
	stepController
	arrived, goOn chan struct{}
}

func (c *slowMountController) Mount(s stepState, ctx *Context) (stepState, error) {
	if ctx.IsInitialMount() {
		close(c.arrived)
		<-c.goOn
	}
	return s, nil
}

// TestSocketStartsANewPage: the first tree of a socket is a new page. When the socket
// is gone again, the next post has the full page.
func TestSocketStartsANewPage(t *testing.T) {
	srv, _, h := setupTopicServerH(t, stepController{}, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	showStep(t, h, 0)
	openTab(t, srv, "/", "http")
	if tree := showStep(t, h, 0); tree["s"] == nil {
		t.Errorf("the answer after a socket is %v, want the full page", tree)
	}
}

type redirectController struct{ stepController }

func (redirectController) Done(_ stepState, ctx *Context) (stepState, error) {
	return steps[1], ctx.Redirect("/done", http.StatusSeeOther)
}

// TestRedirectKeepsThePage: the browser throws the body of a redirect away. So the
// change goes with the next answer.
func TestRedirectKeepsThePage(t *testing.T) {
	_, _, h := setupTopicServerH(t, redirectController{}, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	showStep(t, h, 0)
	r := stepRequest(0)
	r.Body = io.NopCloser(strings.NewReader(`{"action":"done"}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || w.Body.Len() != 0 {
		t.Errorf("status %d with the body %q, want a redirect without a body", w.Code, w.Body)
	}
	if tree := showStep(t, h, 1); tree["0"] != "b" {
		t.Errorf("the next answer is %v, want the change of the title", tree)
	}
}

// TestHTMLAnswerDropsThePage: a form sent without the client gets a full HTML page
// with the errors. The browser then shows this page, so the next answer to the
// client has the full page, also for a post that already waits.
func TestHTMLAnswerDropsThePage(t *testing.T) {
	_, _, h := setupTopicServerH(t, stepController{}, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	showStep(t, h, 0)
	entry, _ := h.(*liveHandler).httpPages.Load("http")
	entry.(*httpPage).mu.Lock() // an earlier post holds the page
	entry.(*httpPage).lastAccessed.Store(0)
	waiting := make(chan map[string]any)
	go func() { waiting <- answer(t, h, stepRequest(0)) }()
	for entry.(*httpPage).lastAccessed.Load() == 0 {
		time.Sleep(time.Millisecond)
	}

	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("lvt-action=save"))
	r.Header.Set("Accept", "text/html")
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Group", "http")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), "no name") {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}

	entry.(*httpPage).mu.Unlock()
	if tree, _ := (<-waiting)["tree"].(map[string]any); tree["s"] == nil {
		t.Errorf("the waiting post got %v, want the full page", tree)
	}
}
