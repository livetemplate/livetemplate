package livetemplate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

// stepRequest shows the step 0.
func stepRequest() *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"action":"show","data":{"step":0}}`))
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

	get := stepRequest()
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
