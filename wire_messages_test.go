package livetemplate

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/livetemplate/livetemplate/internal/send"
)

// testdata/messages.json has one message of each kind that is no update of a WebSocket, as a
// live handler sent it. The client reads each one (tests/wire-types.test.ts in the client repo).
//
//	go test -run TestWireMessages .           compares the messages with the file
//	go test -run TestWireMessages . -update   writes the file

type wireMessage struct {
	Name    string `json:"name"`
	Message string `json:"message"`
}

type messagesState struct {
	Text string
	Bad  bool // the template gives an error
}

type messagesController struct{}

func (messagesController) Mount(s messagesState, ctx *Context) (messagesState, error) {
	if topic := ctx.GetString("topic"); topic != "" {
		return s, ctx.Subscribe(topic)
	}
	if ctx.GetString("away") != "" {
		return s, ctx.Redirect("/next", http.StatusSeeOther)
	}
	return s, nil
}

func (messagesController) Save(s messagesState, _ *Context) (messagesState, error) {
	s.Text += "saved "
	return s, nil
}

func (messagesController) Empty(s messagesState, ctx *Context) (messagesState, error) {
	ctx.ResetField("note")
	return s, nil
}

func (messagesController) Leave(s messagesState, ctx *Context) (messagesState, error) {
	return s, ctx.Redirect("/next", http.StatusSeeOther)
}

func (messagesController) LeaveWithFlash(s messagesState, ctx *Context) (messagesState, error) {
	ctx.SetFlash("note", "The file is saved")
	return s, ctx.Redirect("/next?id=1#end", http.StatusSeeOther)
}

func (messagesController) Stay(s messagesState, ctx *Context) (messagesState, error) {
	return s, ctx.Redirect("?id=2#end", http.StatusSeeOther)
}

func (messagesController) Tell(s messagesState, ctx *Context) (messagesState, error) {
	ctx.ResetField("note")
	ctx.Push("sales", "points", map[string]int{"n": 2})
	ctx.Push("sales", "drawn", nil)
	return s, nil
}

func (messagesController) Pay(s messagesState, ctx *Context) (messagesState, error) {
	return s, ctx.RedirectExternal("https://pay.example/7")
}

func (messagesController) Break(s messagesState, _ *Context) (messagesState, error) {
	return messagesState{Bad: true}, nil
}

func (messagesController) BreakLater(s messagesState, ctx *Context) (messagesState, error) {
	Async(ctx, func(context.Context) (bool, error) { return true, nil }, func(s messagesState, bad bool, _ error) (messagesState, error) {
		s.Bad = bad
		return s, nil
	})
	return s, nil
}

var (
	randomID     = regexp.MustCompile(`("entry_id":)"[^"]+"`)
	randomSealed = regexp.MustCompile(`("sealed":)"[^"]+"`)
)

func TestWireMessages(t *testing.T) {
	file, err := filepath.Abs("testdata/messages.json")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir()) // for .uploads
	srv, _, _ := setupTopicServerH(t, messagesController{}, AsState(&messagesState{}), `<p>{{.Text}}</p>{{if .Bad}}{{index "" 5}}{{end}}`,
		WithAuthenticator(headerGroupAuth{}),
		WithUpload("doc", UploadConfig{MaxFileSize: 100}),
		WithUpload("photo", UploadConfig{Mode: UploadModeDirect, External: presignFunc(func(*UploadEntry) (UploadMeta, error) {
			return UploadMeta{Uploader: "s3", URL: "https://files.example/a", Headers: map[string]string{"Content-Type": "image/png"}}, nil
		})}))
	page := loadPageOf(t, srv, "/", "g1")
	// ask sends a message, and gives the next answer that starts with this text.
	connect := func(query string) (ask func(message, start string) string) {
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/?"+query, http.Header{"X-Group": {"g1"}})
		if err != nil {
			t.Fatal(err)
		}
		frames := wsFrameReader(t, ws)
		return func(message, start string) string {
			t.Helper()
			if message != "" {
				sendText(t, ws, message)
			}
			for {
				if m := waitFrame(t, frames); strings.HasPrefix(m, start) {
					return m
				}
			}
		}
	}

	var got []wireMessage
	add := func(name, message string) string {
		t.Helper()
		saved := randomSealed.ReplaceAllString(randomID.ReplaceAllString(message, `$1"e1"`), `$1"text"`)
		got = append(got, wireMessage{name, saved})
		return message
	}
	post := func(action string, n int) string {
		t.Helper()
		answer := page.saveFile(action, n)
		wantStatus(t, action, answer, http.StatusOK)
		return answer.body
	}

	add("a topic that the user cannot have", connect("topic=room/1")("", `{"type":"error"`))

	ask := connect(pageParam + "=" + page.token)
	var first send.UpdateResponse
	if err := json.Unmarshal([]byte(ask("", `{"tree"`)), &first); err != nil {
		t.Fatal(err)
	}
	page.token = first.Page
	add("a pong", ask(`{"action":"__ping__"}`, `{"pong"`))
	add("a pong for an action that did not arrive", ask(`{"action":"__ping__","n":1}`, `{"pong"`))
	add("an update over HTTP", post("save", 1))
	add("the place of this update", ask("", `{"answers":1`))
	add("a pong for an action that arrived", ask(`{"action":"__ping__","n":1}`, `{"pong"`))
	post("empty", 2)
	add("the place of an update for which all must wait", ask("", `{"answers":2`))
	add("a redirect over HTTP", post("leave", 3))

	const start = `{"action":"upload_start","upload_name":"%s","files":[{"name":"a.png","type":"image/png","size":%d}]}`
	add("a refused upload", ask(fmt.Sprintf(start, "doc", 500), `{"upload_name":"doc"`))
	add("the start of an upload to a storage", ask(fmt.Sprintf(start, "photo", 4), `{"upload_name":"photo"`))
	id := randomID.FindString(add("the start of an upload", ask(fmt.Sprintf(start, "doc", 4), `{"upload_name":"doc"`)))
	add("the progress of an upload", ask(`{"action":"upload_chunk",`+id+`,"chunk_base64":"YWI=","offset":0,"total":4}`, `{"type":"upload_progress","upload_name":"doc"`))
	add("a cancelled upload", ask(`{"action":"cancel_upload",`+id+`}`, `{"type":"upload_cancelled"`))

	add("a redirect of a click", ask(`{"action":"leaveWithFlash","n":4}`, `{"location"`))
	add("a redirect to the own page", ask(`{"action":"stay","n":5}`, `{"tree"`))
	add("an update with events", ask(`{"action":"tell","n":6}`, `{"tree"`))
	add("a redirect to a different site", ask(`{"action":"pay","n":7}`, `{"location"`))
	add("a redirect of a new connection", connect("away=1")("", `{"location"`))

	add("a later result that the template cannot show", ask(`{"action":"breakLater","n":8}`, `{"type":"error"`))
	add("an action whose result the template cannot show", connect("")(`{"action":"break","n":9}`, `{"tree":{},"meta":{"success":false`))

	compareWithFile(t, file, asSavedJSON(t, got))
}
