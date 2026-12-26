package livetemplate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate/inspect"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

// inspectTemplate, inspectState and inspectCtrl are a copy of the app in
// inspect/exampleapp, which imports this package. Kick, Pushed,
// Drop and OnConnect are only here.
const inspectTemplate = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>Todos</title></head><body><h1>{{.Title}}</h1><p>{{len .Todos}} to do</p><ul>{{range .Todos}}<li data-key="{{.ID}}" data-id="{{.ID}}" lvt-on:click="toggle">{{.Text}}{{if .Done}} (done){{end}}</li>{{else}}<li class="empty">Nothing to do</li>{{end}}</ul><form name="add"><input name="text"><button>Add</button></form><button name="tidy">Clear done and sort</button><button name="clear">Remove all</button><script src="/client.js"></script></body></html>
`

type inspectTodo struct {
	ID   int
	Text string
	Done bool
}

type inspectState struct {
	Title string
	Todos []inspectTodo
	Next  int
}

type inspectCtrl struct {
	h             *liveHandler
	dropOnConnect bool
}

func (c *inspectCtrl) drop() {
	for _, conn := range c.h.registry.GetAll() {
		_ = conn.Close()
	}
}

func (c *inspectCtrl) OnConnect(s inspectState, _ *Context) (inspectState, error) {
	if c.dropOnConnect {
		c.drop()
	}
	return s, nil
}

// Drop closes the connection, so that the reply to it fails.
func (c *inspectCtrl) Drop(s inspectState, _ *Context) (inspectState, error) {
	c.drop()
	return s, nil
}

func (*inspectCtrl) Add(s inspectState, ctx *Context) (inspectState, error) {
	s.Next++
	s.Todos = append(slices.Clone(s.Todos), inspectTodo{ID: s.Next, Text: ctx.GetString("text")})
	return s, nil
}

func (*inspectCtrl) Toggle(s inspectState, ctx *Context) (inspectState, error) {
	s.Todos = slices.Clone(s.Todos)
	for i := range s.Todos {
		if s.Todos[i].ID == ctx.GetInt("id") {
			s.Todos[i].Done = !s.Todos[i].Done
		}
	}
	return s, nil
}

func (*inspectCtrl) Tidy(s inspectState, _ *Context) (inspectState, error) {
	s.Todos = slices.DeleteFunc(slices.Clone(s.Todos), func(t inspectTodo) bool { return t.Done })
	sort.Slice(s.Todos, func(i, j int) bool { return s.Todos[i].Text < s.Todos[j].Text })
	return s, nil
}

func (*inspectCtrl) Clear(s inspectState, _ *Context) (inspectState, error) {
	s.Todos = nil
	return s, nil
}

// Kick starts a push, and changes the data that the client sent.
func (*inspectCtrl) Kick(s inspectState, ctx *Context) (inspectState, error) {
	ctx.data.Raw()["text"] = "changed by the action"
	return s, ctx.Session().TriggerAction("Pushed", nil)
}

func (*inspectCtrl) Pushed(s inspectState, _ *Context) (inspectState, error) {
	s.Title = "Pushed"
	return s, nil
}

// dialInspectApp serves the app, connects, and returns the frames of the
// server and the connection.
func dialInspectApp(t *testing.T, ctrl *inspectCtrl, opts ...Option) (<-chan string, *websocket.Conn) {
	t.Helper()
	tmpl, err := New("page", append([]Option{WithParseFS(fstest.MapFS{"page.tmpl": {Data: []byte(inspectTemplate)}}, "page.tmpl")}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	state := inspectState{Title: "Today", Next: 2, Todos: []inspectTodo{{1, "Write docs", false}, {2, "Review PR", false}}}
	ctrl.h = tmpl.Handle(ctrl, AsState(&state)).(*liveHandler)
	return dialFrames(t, ctrl.h)
}

// dialFrames opens a WebSocket to h, and gives the messages that come.
func dialFrames(t *testing.T, h http.Handler) (<-chan string, *websocket.Conn) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	ws, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), http.Header{"Origin": {srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return wsFrameReader(t, ws), ws
}

func sendText(t *testing.T, ws *websocket.Conn, msg string) {
	t.Helper()
	if err := ws.WriteMessage(websocket.TextMessage, []byte(msg)); err != nil {
		t.Fatal(err)
	}
}

var updateNumber = regexp.MustCompile(`,"number":\d+}$`)

// TestInspectOffSendsSameBytes sends the messages that Chrome sent in the
// recording, and compares each byte of the answers. Without WithInspect, a
// message has no number.
func TestInspectOffSendsSameBytes(t *testing.T) {
	b, err := os.ReadFile("inspect/exampleapp/data/recording.json")
	if err != nil {
		t.Fatal(err)
	}
	var steps []struct {
		Name   string
		Frames []struct {
			Dir   string
			Bytes int
			Data  json.RawMessage
		}
	}
	if err := json.Unmarshal(b, &steps); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"off", "on"} {
		t.Run(name, func(t *testing.T) {
			ctrl, rec, opts := &inspectCtrl{}, inspect.NewRecorder(inspect.Info{}, nil), []Option(nil)
			if name == "on" {
				opts = append(opts, WithInspect(rec))
			}
			frames, ws := dialInspectApp(t, ctrl, opts...)
			if name == "off" && ctrl.h.config.Template.config.Inspect != nil {
				t.Error("without WithInspect, the handler has a recorder")
			}
			n := 0
			for _, s := range steps {
				for _, f := range s.Frames {
					var msg bytes.Buffer
					if err := json.Compact(&msg, f.Data); err != nil || msg.Len() != f.Bytes {
						t.Fatalf("%s: %d bytes in the file, %d recorded, %v", s.Name, msg.Len(), f.Bytes, err)
					}
					if f.Dir == "to server" {
						sendText(t, ws, msg.String())
						continue
					}
					n++
					got, want := waitFrame(t, frames), msg.String()
					if name == "off" {
						want = updateNumber.ReplaceAllString(want, "}")
					} else { // the process counts the updates of all tests
						got = updateNumber.ReplaceAllString(got, fmt.Sprintf(`,"number":%d}`, n))
					}
					if got != want {
						t.Errorf("%s: the server sent\n  %s\nand the recording has\n  %s", s.Name, got, want)
					}
				}
			}
			if n != 5 {
				t.Errorf("%d frames compared, want 5", n)
			}
			if name == "on" {
				records(t, rec, 5)
			}
		})
	}
}

// records waits until the recorder has n records, and returns them. The clients
// of these tests are no browsers, so their connections count as closed.
func records(t *testing.T, rec *inspect.Recorder, n int) []inspect.Record {
	t.Helper()
	var list inspect.Updates
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		for i := range lastConnection.Load() + 1 {
			rec.Gone(socketName(i))
		}
		if getJSON(t, rec, "/updates", &list); len(list.List) >= n || time.Now().After(deadline) {
			break
		}
	}
	if len(list.List) != n {
		t.Fatalf("%d records, want %d: %+v", len(list.List), n, list.List)
	}
	out := make([]inspect.Record, n)
	for i, s := range list.List {
		getJSON(t, rec, fmt.Sprintf("/updates/%d", s.ID), &out[i])
	}
	return out
}

func TestInspectRecordsUpdates(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	frames, ws := dialInspectApp(t, &inspectCtrl{}, WithInspect(rec))
	sent := []string{waitFrame(t, frames)}

	// These get no record: a ping, and a message that is not JSON.
	sendText(t, ws, `{"action":"__ping__"}`)
	if f := waitFrame(t, frames); f != string(session.PongMessage) {
		t.Fatalf("a ping gives %s", f)
	}
	sendText(t, ws, `{`)

	const kick, noName = `{"action":"kick","data":{"text":"from the client"}}`, `{"data":{"a":1}}`
	sendText(t, ws, kick)
	sent = append(sent, waitFrame(t, frames), waitFrame(t, frames)) // the reply, then the push
	sendText(t, ws, noName)
	sent = append(sent, waitFrame(t, frames))

	const none = `none`
	for i, r := range records(t, rec, 4) {
		want := []struct{ title, click, up string }{
			{"First tree", none, none},
			{"kick", `{"Action":"kick","Data":{"text":"from the client"}}`, kick},
			{"Push", none, none},
			{"", `{"Action":"","Data":{"a":1}}`, noName}, // core does not give it another name
		}[i]
		if r.Title != want.title {
			t.Errorf("record %d has the title %q, want %q", i, r.Title, want.title)
		}
		wire := func(msg string) string {
			b, err := json.Marshal(inspect.WireData{Transport: "websocket", Bytes: len(msg), Message: msg})
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		message, err := json.Marshal(inspect.MessageData{Bytes: len(sent[i]), Message: sent[i]})
		if err != nil {
			t.Fatal(err)
		}
		up := none
		if want.up != none {
			up = wire(want.up)
		}
		if len(r.Stages) != 9 {
			t.Errorf("record %d has %d stages, want 9", i, len(r.Stages))
		}
		for stage, value := range map[string]string{"click": want.click, "up": up, "encode": string(message), "down": wire(sent[i])} {
			p := r.Stages[stage].Data
			got := none
			if !p.None && p.Value != nil {
				got = string(*p.Value)
			}
			if p.Source != inspect.SourceCore || got != value {
				t.Errorf("record %d, %s: source %q, value\n  %s\nwant\n  %s", i, stage, p.Source, got, value)
			}
		}
	}
}

// TestInspectAction: the record has the data before and after the method, also if the
// method changes a map in place or fails, and no text of an error.
func TestInspectAction(t *testing.T) {
	rec, done := inspect.NewRecorder(inspect.Info{}, nil), make(chan inspect.Record, 10)
	rec.OnRecord(func(r inspect.Record) { done <- r })
	tmpl := Must(New("page", WithInspect(rec), WithPermissiveOriginCheck(), WithParseText(`<p>{{len .Names}}</p>`)))
	h := tmpl.Handle(&namesCtrl{}, AsState(&namesState{Names: map[string]int{}})).(*liveHandler)
	frames, ws := dialFrames(t, h)
	answer := func(message string) inspect.Record {
		sendText(t, ws, answerTo(numberOf(t, message), "x"))
		return <-done
	}
	if r := answer(waitFrame(t, frames)); !r.Stages["action"].Data.None || !r.Stages["action"].Rules["r"].None {
		t.Errorf("the first tree has the action %+v", r.Stages["action"])
	}

	for _, c := range []struct{ action, rule, because, before, after, reply string }{
		{"add", "r6", "The method returned no error.", `{"Names":{}}`, `{"Names":{"a":1}}`, `"success":true`},
		{"fail", "r5", "The method returned an error.", `{"Names":{"a":1}}`, `{"Names":{"a":1,"b":2}}`, `"_general":"secret"`},
		{"panic", "r5", "The method had a panic.", `{"Names":{"a":1,"b":2}}`, `{"Names":{"a":1,"b":2}}`, `"success":false`},
	} {
		sendText(t, ws, `{"action":"`+c.action+`"}`)
		r := answer(waitFrame(t, frames))
		got := data[inspect.ActionData](t, r, "action")
		if string(got.Before) != c.before || string(got.After) != c.after || !strings.Contains(string(got.Reply), c.reply) {
			t.Errorf("%s: the data is %s, %s and %s", c.action, got.Before, got.After, got.Reply)
		}
		if d := decisions(r, "action", "r")[0]; d.Rule != c.rule || d.Because != c.because || d.Code.File != "run.go" || d.Code.Line == 0 {
			t.Errorf("%s: the rule is %+v", c.action, d)
		}
	}
	conn := h.registry.GetAll()[0]
	conn.EnqueueDispatch(&session.DispatchRequest{Action: "add"})
	r := answer(waitFrame(t, frames))
	if got := data[inspect.ActionData](t, r, "action"); got.Reply != nil || got.After == nil || !r.Stages["action"].Rules["m"].None {
		t.Errorf("a push has the action %+v", r.Stages["action"])
	}
}

type namesState struct{ Names map[string]int }

type namesCtrl struct{}

func (*namesCtrl) Add(s namesState, _ *Context) (namesState, error) {
	s.Names["a"] = 1
	return s, nil
}

func (*namesCtrl) Fail(s namesState, _ *Context) (namesState, error) {
	s.Names["b"] = 2
	return s, errors.New("secret")
}

func (*namesCtrl) Panic(namesState, *Context) (namesState, error) { panic("secret") }

// TestInspectFailedSend closes the connection before each kind of send. The
// record then has what Encode made, and nothing at Send.
func TestInspectFailedSend(t *testing.T) {
	check := func(t *testing.T, r inspect.Record) {
		t.Helper()
		if d := r.Stages["down"].Data; d.Source != "" || d.Value != nil {
			t.Errorf("%s: a failed send has the value %s", r.Title, *d.Value)
		}
		if got := ruleAt(r, "down", "t", "Page"); !slices.Equal(got, []string{"t2"}) {
			t.Errorf("%s: a send on a closed connection has the rules %v", r.Title, got)
		}
		if e := r.Stages["encode"].Data; e.Source != inspect.SourceCore || e.Value == nil {
			t.Errorf("%s: Encode has the value %v", r.Title, e)
		}
	}
	closed := func(t *testing.T, frames <-chan string) {
		t.Helper()
		select {
		case f, ok := <-frames:
			if ok {
				t.Errorf("a frame came: %s", f)
			}
		case <-time.After(5 * time.Second):
			t.Error("the event loop did not end")
		}
	}

	t.Run("first tree", func(t *testing.T) {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		frames, _ := dialInspectApp(t, &inspectCtrl{dropOnConnect: true}, WithInspect(rec))
		closed(t, frames)
		check(t, records(t, rec, 1)[0])
	})
	t.Run("reply", func(t *testing.T) {
		rec := inspect.NewRecorder(inspect.Info{}, nil)
		frames, ws := dialInspectApp(t, &inspectCtrl{}, WithInspect(rec))
		waitFrame(t, frames)
		sendText(t, ws, `{"action":"drop"}`)
		closed(t, frames)
		check(t, records(t, rec, 2)[1])
	})
	t.Run("push", func(t *testing.T) {
		rec, ctrl := inspect.NewRecorder(inspect.Info{}, nil), &inspectCtrl{}
		frames, _ := dialInspectApp(t, ctrl, WithInspect(rec))
		waitFrame(t, frames)
		conn := ctrl.h.registry.GetAll()[0]
		_ = conn.Close()
		if err := ctrl.h.sendUpdate(conn, inspectState{Title: "x"}); err == nil {
			t.Error("sendUpdate on a closed connection gives no error")
		}
		check(t, records(t, rec, 2)[1])
	})
}

// TestInspectRecordsUpload records the update that answers the end of an
// upload with the message of the browser, and not as a push.
func TestInspectRecordsUpload(t *testing.T) {
	rec := inspect.NewRecorder(inspect.Info{}, nil)
	tmpl := Must(New("test", WithUpload("avatar", UploadConfig{}), WithInspect(rec), WithParseText(`<div>{{.Ref}}</div>`)))
	h := tmpl.Handle(&persistUploadController{}, AsState(&persistUploadState{})).(*liveHandler)
	uploads := upload.NewRegistry()
	if err := uploads.CreateUpload("avatar", UploadConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := uploads.GetUpload("avatar").(*upload.Upload).AddEntry(&uploadtypes.UploadEntry{ID: "entry-1", ClientName: "a.txt", TempPath: "/tmp/a.txt", Valid: true}); err != nil {
		t.Fatal(err)
	}
	const raw = `{"action":"upload_complete","upload_name":"avatar","entry_ids":["entry-1"]}`
	state := &connState{state: persistUploadState{}, messages: map[string]string{}, groupID: "g1"}
	if err := h.handleUploadComplete(context.Background(), []byte(raw), state, uploads, &session.Connection{GroupID: "g1", Page: tmpl.NewPage()}); err != nil {
		t.Fatal(err)
	}
	r := records(t, rec, 1)[0]
	var up inspect.WireData
	if v := r.Stages["up"].Data.Value; v == nil {
		t.Fatal("the record has no message of the browser")
	} else if err := json.Unmarshal(*v, &up); err != nil {
		t.Fatal(err)
	}
	if r.Title != "upload_complete" || up.Message != raw || r.Stages["click"].Data.None {
		t.Errorf("the record is %q with the message %q", r.Title, up.Message)
	}
}
