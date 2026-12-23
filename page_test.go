package livetemplate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/livetemplate/livetemplate/internal/uploadtypes"
	"github.com/livetemplate/livetemplate/pubsub"
)

type stepState struct {
	Title string
	Open  bool
	Rows  []stepRow
	N     int
}

type stepRow struct{ ID, Text string }

const stepPage = `<h1>{{.Title}}</h1>{{if .Open}}<b>open</b>{{else}}<i>closed</i>{{end}}
<ul>{{range .Rows}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}</ul>
{{if .lvt.HasError "name"}}<em>{{.lvt.Error "name"}}</em>{{end}}{{range .lvt.Uploads "photo"}}<s>{{.ClientName}}</s>{{end}}`

var steps = []stepState{
	{Title: "a", Rows: []stepRow{{"1", "one"}, {"2", "two"}}},
	{Title: "b", Open: true, Rows: []stepRow{{"1", "one"}, {"2", "second"}, {"3", "three"}}},
	{Title: "b", Rows: []stepRow{{"3", "three"}, {"1", "one"}}},
}

type stepController struct{}

func (stepController) Work(s stepState, ctx *Context) (stepState, error) {
	Async(ctx, func(context.Context) (int, error) { return 0, nil },
		func(s stepState, _ int, err error) (stepState, error) { return s, err })
	return s, nil
}

func (stepController) Mount(stepState, *Context) (stepState, error) { return steps[0], nil }

func (stepController) Show(_ stepState, ctx *Context) (stepState, error) {
	return steps[ctx.GetInt("step")], nil
}

func (stepController) Save(s stepState, _ *Context) (stepState, error) {
	return s, NewFieldError("name", errors.New("no name"))
}

// post sends an action over HTTP and returns the body of the answer.
func post(t *testing.T, url, accept, contentType string, body io.Reader) []byte {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Group", "http")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("%s: status %d, error %v: %s", url, res.StatusCode, err, b)
	}
	return b
}

func postStep(t *testing.T, url string, step int) map[string]any {
	t.Helper()
	b := post(t, url, "application/json", "application/json", strings.NewReader(fmt.Sprintf(`{"action":"show","data":{"step":%d}}`, step)))
	var message map[string]any
	if err := json.Unmarshal(b, &message); err != nil {
		t.Fatal(err)
	}
	return message["tree"].(map[string]any)
}

// TestUpdateIsTheOnlyPath gives the same states to an action, a push from
// another server, an HTTP post and Page.Update. All four send the same trees.
func TestUpdateIsTheOnlyPath(t *testing.T) {
	srv, _, handler := setupTopicServerH(t, stepController{}, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}))
	h := handler.(*liveHandler)

	own := h.config.Template.NewPage()
	var want []map[string]any
	for _, state := range steps {
		tree, err := changesTo(own, state)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, onTheWire(t, tree))
	}
	if ops, _ := want[2]["2"].([]any); len(ops) == 0 {
		t.Fatalf("the last message has no change of the list: %v", want[2])
	}

	acting, pushed := openTab(t, srv, "/", "action"), openTab(t, srv, "/", "push")
	got := map[string][]map[string]any{
		"action": {acting.first["tree"].(map[string]any)},
		"push":   {pushed.first["tree"].(map[string]any)},
		"post":   {postStep(t, srv.URL, 0)},
	}
	for i := 1; i < len(steps); i++ {
		acting.send(t, "show", map[string]any{"step": i})
		got["action"] = append(got["action"], acting.next(t, "the action")["tree"].(map[string]any))

		payload, err := json.Marshal(steps[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := h.handlePubSubMessage(&pubsub.BroadcastMessage{Scope: pubsub.ScopeGroup, GroupID: "push", Payload: payload}); err != nil {
			t.Fatal(err)
		}
		got["push"] = append(got["push"], pushed.next(t, "the push")["tree"].(map[string]any))
		got["post"] = append(got["post"], postStep(t, srv.URL, i))
	}
	for name, trees := range got {
		for i, tree := range trees {
			if !reflect.DeepEqual(tree, want[i]) {
				t.Errorf("%s, message %d:\ngot  %v\nwant %v", name, i+1, tree, want[i])
			}
		}
	}
}

// TestHTMLAnswerStartsANewPage: after an HTML answer with an error, the browser
// shows another page than the last update. So the next update has the full page.
func TestHTMLAnswerStartsANewPage(t *testing.T) {
	t.Cleanup(func() { _ = os.RemoveAll(".uploads") })
	srv, _, _ := setupTopicServerH(t, stepController{}, AsState(&stepState{}), stepPage,
		WithAuthenticator(headerGroupAuth{}), WithUpload("photo", uploadtypes.UploadConfig{}))
	full := postStep(t, srv.URL, 0)
	if tree := postStep(t, srv.URL, 0); len(tree) != 0 {
		t.Fatalf("the second message of the same state is %v", tree)
	}

	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	_ = w.WriteField("lvt-action", "save")
	file, _ := w.CreateFormFile("photo", "cat.png")
	_, _ = file.Write([]byte("cat"))
	_ = w.Close()
	page := string(post(t, srv.URL, "text/html", w.FormDataContentType(), &form))
	if !strings.Contains(page, "<em>no name</em>") || !strings.Contains(page, "<s>cat.png</s>") {
		t.Errorf("the page has no error or no file:\n%s", page)
	}

	if tree := postStep(t, srv.URL, 0); !reflect.DeepEqual(tree, full) {
		t.Errorf("the update after the HTML answer is %v, want the full page", tree)
	}
}

// messages gives the states to a page, and returns what it writes.
func messages(t *testing.T, page *Page, states []stepState, between func()) (all []string) {
	for _, state := range states {
		var b bytes.Buffer
		if err := page.Update(&b, state); err != nil {
			t.Error(err)
		}
		all = append(all, b.String())
		if between != nil {
			between()
		}
	}
	return all
}

// TestPagesShareNothing runs the pages of one template at the same time. Each
// page writes the same messages as when it is alone.
func TestPagesShareNothing(t *testing.T) {
	tmpl := Must(Must(New("page")).Parse(stepPage))
	var all sync.WaitGroup
	for n := range 8 {
		var states []stepState
		for i := range 30 {
			state := steps[(i+n)%len(steps)]
			state.Title = fmt.Sprintf("page %d, state %d", n, i)
			states = append(states, state)
		}
		alone := messages(t, Must(Must(New("page")).Parse(stepPage)).NewPage(), states, nil)
		page := tmpl.NewPage()
		all.Go(func() {
			got := messages(t, page, states, nil)
			// The first message has the random id of the template.
			if !reflect.DeepEqual(got[1:], alone[1:]) {
				t.Errorf("page %d: the messages differ:\ngot  %s\nwant %s", n, got[1:], alone[1:])
			}
		})
	}
	all.Wait()
}

// TestExecuteKeepsNothing: a page load between two updates changes no message.
func TestExecuteKeepsNothing(t *testing.T) {
	tmpl := Must(Must(New("page")).Parse(stepPage))
	want := messages(t, tmpl.NewPage(), steps, nil)
	got := messages(t, tmpl.NewPage(), steps, func() {
		if err := tmpl.Execute(io.Discard, stepState{Title: "other"}); err != nil {
			t.Fatal(err)
		}
	})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TestIdlePageKeepsNoRows: after the first update, the server copy has a key and
// a hash of each row, and no text of it.
func TestIdlePageKeepsNoRows(t *testing.T) {
	const text = "a long text that only a row has"
	state := stepState{Title: "a"}
	for i := range 1000 {
		state.Rows = append(state.Rows, stepRow{fmt.Sprint(i), text})
	}
	page := Must(Must(New("page")).Parse(stepPage)).NewPage()
	if err := page.Update(io.Discard, state); err != nil {
		t.Fatal(err)
	}
	list := page.copy.Dynamics[2].(*treeNode)
	if kept := list.Range.StreamState; len(list.Range.Items) != 0 || kept == nil || len(kept.Keys) != 1000 {
		t.Errorf("the copy has %d rows, and the keys %v", len(list.Range.Items), kept)
	}
	if b, err := json.Marshal(page.copy); err != nil || bytes.Contains(b, []byte(text)) {
		t.Errorf("the copy has the text of a row (error %v)", err)
	}
}

// TestParseKeepsOpenPages: a page that is open keeps the files that it started
// with, and a new page gets the new ones.
func TestParseKeepsOpenPages(t *testing.T) {
	tmpl := Must(Must(New("reparse")).Parse(`<p>{{.N}}</p><q>{{.Title}}</q>`))
	open := tmpl.NewPage()
	for i, want := range []string{"", `{"0":"2","1":"b"}`} {
		var got bytes.Buffer
		if err := open.Update(&got, map[string]any{"N": i + 1, "Title": string(rune('a' + i))}); err != nil {
			t.Fatal(err)
		}
		if want != "" && got.String() != want {
			t.Errorf("the open page got %s, want %s", got.String(), want)
		}
		if _, err := tmpl.Parse(`<b>{{.N}}</b>`); err != nil {
			t.Fatal(err)
		}
	}
	tree, err := changesTo(tmpl.NewPage(), map[string]any{"N": 3})
	if err != nil {
		t.Fatal(err)
	}
	if html, err := htmlOf(tree); err != nil || !strings.Contains(html, "<b>3</b>") {
		t.Errorf("a new page shows %s (%v)", html, err)
	}
}

// TestPushDuringAsync: a push over Redis updates the page while an action starts
// Async work on it. It needs -race.
func TestPushDuringAsync(t *testing.T) {
	srv, _, h := setupTopicServerH(t, stepController{}, AsState(&stepState{}), stepPage, WithAuthenticator(headerGroupAuth{}), WithMessageRateLimit(0, 0))
	tab := openTab(t, srv, "/", "async")
	payload, err := json.Marshal(steps[0])
	if err != nil {
		t.Fatal(err)
	}
	const rounds = 30
	pushed := make(chan error, 1)
	go func() {
		var err error
		for range rounds {
			err = errors.Join(err, h.(*liveHandler).handlePubSubMessage(&pubsub.BroadcastMessage{Scope: pubsub.ScopeGroup, GroupID: "async", Payload: payload}))
		}
		pushed <- err
	}()
	for range rounds {
		tab.send(t, "work", nil)
	}
	for range 3 * rounds { // each action has a message for the work and one for its result
		tab.next(t, "an action, a result or a push")
	}
	if err := <-pushed; err != nil {
		t.Error(err)
	}
}
