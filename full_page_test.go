package livetemplate

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/livetemplate/livetemplate/internal/send"
)

type fullState struct {
	Kept  int `lvt:"persist"`
	Count int
}

type fullController struct{}

func (fullController) Add(s fullState, _ *Context) (fullState, error) {
	s.Count++
	s.Kept++
	return s, nil
}

func (fullController) Fail(s fullState, _ *Context) (fullState, error) {
	return s, FieldError{Field: "name", Message: "too short"}
}

// TestFullPage: a browser that could not do an update asks for the full page. The
// server keeps the state of the connection and the errors of the fields, and the
// next update has only the changes again.
func TestFullPage(t *testing.T) {
	tmpl := Must(New("page", WithAuthenticator(&fixedGroupAuth{groupID: t.Name()}), WithParseText(
		`<b>{{.Kept}}</b><i>{{.Count}}</i>{{if .lvt.HasError "name"}}<p>{{.lvt.Error "name"}}</p>{{end}}`)))
	srv := httptest.NewServer(tmpl.Handle(fullController{}, AsState(&fullState{})))
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Close() }()
	read := func() string {
		t.Helper()
		b, err := json.Marshal(readWSUpdate(t, ws, 2*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	post := func(body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(b)
	}

	read()
	for _, action := range []string{"add", "fail"} {
		sendWSAction(t, ws, action, nil)
		read()
	}
	for range 2 { // the first post has the full page in any case
		post(`{"action":"add"}`)
	}

	sendWSAction(t, ws, actionFull, nil)
	const html = `"s":["\u003cb\u003e","\u003c/b\u003e\u003ci\u003e","\u003c/i\u003e",""]`
	full := read()
	for _, part := range []string{html, `"0":"1","1":"1","2":{"0":"too short"`, fmt.Sprintf(`"wire":%d`, send.Wire)} {
		if !strings.Contains(full, part) {
			t.Errorf("the full page has no %s: %s", part, full)
		}
	}
	if !strings.Contains(full, `"action":"__full__"`) { // the client tells it from a push
		t.Errorf("the full page does not say what it answers: %s", full)
	}
	if _, body := post(`{"action":"add"}`); !strings.Contains(body, html) {
		t.Errorf("the next answer over HTTP is not the full page: %s", body)
	}
	sendWSAction(t, ws, "add", nil)
	if next := read(); strings.Contains(next, html) || !strings.Contains(next, `"1":"2"`) {
		t.Errorf("the next update is %s", next)
	}
	if status, _ := post(`{"action":"__full__"}`); status != http.StatusBadRequest {
		t.Errorf("a post of __full__ gives the status %d", status)
	}
}

// TestFullPageRefused: the answer to __full__ names this action, also when the server
// refuses it. So the client knows that no form waits for the answer.
func TestFullPageRefused(t *testing.T) {
	open := func(t *testing.T, text string, opts ...Option) *websocket.Conn {
		t.Helper()
		srv := httptest.NewServer(Must(New("page", append(opts, WithParseText(text))...)).Handle(fullController{}, AsState(&fullState{})))
		t.Cleanup(srv.Close)
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ws.Close() })
		readWSUpdate(t, ws, 2*time.Second)
		return ws
	}
	answer := func(t *testing.T, ws *websocket.Conn, action string) ResponseMetadata {
		t.Helper()
		sendWSAction(t, ws, action, nil)
		b, err := json.Marshal(readWSUpdate(t, ws, 2*time.Second)["meta"])
		if err != nil {
			t.Fatal(err)
		}
		var meta ResponseMetadata
		if err := json.Unmarshal(b, &meta); err != nil {
			t.Fatal(err)
		}
		return meta
	}
	t.Run("rate limit", func(t *testing.T) {
		ws := open(t, `<i>{{.Count}}</i>`, WithMessageRateLimit(0.001, 1))
		answer(t, ws, "add")
		for _, action := range []string{actionFull, "add"} {
			want := map[string]string{actionFull: actionFull}[action]
			if meta := answer(t, ws, action); meta.Action != want || meta.Errors["_rate_limit"] == "" {
				t.Errorf("%s got %+v, want the action %q and _rate_limit", action, meta, want)
			}
		}
	})
	t.Run("template error", func(t *testing.T) {
		ws := open(t, `<i>{{if .Count}}{{index "" 5}}{{end}}</i>`)
		answer(t, ws, "add")
		if meta := answer(t, ws, actionFull); meta.Action != actionFull || meta.Errors["_general"] == "" {
			t.Errorf("the answer is %+v", meta)
		}
	})
}
