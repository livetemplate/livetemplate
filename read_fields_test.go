package livetemplate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type readState struct {
	Title, Note string
}

// readController reads the field of a save in one of the ways that an app has.
type readController struct{ way string }

func (c readController) Change(s readState, ctx *Context) (readState, error) {
	switch c.way {
	case "GetString":
		s.Title = strings.TrimSpace(ctx.GetString("title"))
	case "other name":
		s.Title = ctx.GetString("name") + ctx.GetString("name")
	case "Has":
		if ctx.Has("title") {
			s.Note = "changed"
		}
	case "two times":
		s.Title = ctx.GetString("title") + fmt.Sprint(ctx.Get("title"))
	case "Bind":
		var form struct {
			Title string
			Other int `json:"other"`
		}
		return s, ctx.Bind(&form)
	case "Bind without the field":
		var form struct {
			Other string `json:"other"`
			title string
		}
		_ = form.title
		return s, ctx.Bind(&form)
	case "Bind of a map":
		var form map[string]any
		return s, ctx.Bind(&form)
	case "in work that goes on":
		Async(ctx, func(context.Context) (string, error) { return ctx.GetString("title"), nil },
			func(s readState, title string, err error) (readState, error) { return s, err })
		s.Note = ctx.GetString("note")
	case "error":
		_ = ctx.GetString("title")
		return s, fmt.Errorf("no")
	}
	return s, nil
}

// The reply says which fields the app read, also if it read none. Then the client knows that an app
// corrected the text to the value from before, and that a button of the form did not leave the text out.
func TestReadFields(t *testing.T) {
	const page = `<input name="title" value="{{.Title}}"><input name="note" value="{{.Note}}">`
	for _, test := range []struct{ way, message, want string }{
		{"GetString", `{"action":"change","data":{"title":"a "},"n":7,"reads":true}`, `["title"]`},
		{"GetString", `{"action":"change","data":{"title":"a "},"n":7}`, ``}, // a released client
		{"other name", `{"action":"change","data":{"title":"a"},"n":7,"reads":true}`, `[]`},
		{"Has", `{"action":"change","data":{"title":"a"},"n":7,"reads":true}`, `[]`},
		{"two times", `{"action":"change","data":{"title":"a"},"n":7,"reads":true}`, `["title"]`},
		{"Bind", `{"action":"change","data":{"title":"a","note":"b"},"n":7,"reads":true}`, `["title"]`},
		{"Bind without the field", `{"action":"change","data":{"title":"a"},"n":7,"reads":true}`, `[]`},
		{"Bind of a map", `{"action":"change","data":{"title":"a","note":"b"},"n":7,"reads":true}`, `["note","title"]`},
		{"in work that goes on", `{"action":"change","data":{"title":"a"},"n":7,"reads":true}`, `[]`},
		{"error", `{"action":"change","data":{"title":"a"},"n":7,"reads":true}`, `["title"]`},
	} {
		read := func(message []byte) string {
			var update struct{ Read json.RawMessage }
			if err := json.Unmarshal(message, &update); err != nil {
				t.Fatal(err)
			}
			return string(update.Read)
		}
		t.Run(test.way, func(t *testing.T) {
			srv, _, h := setupTopicServerH(t, readController{test.way}, AsState(&readState{}), page, WithAuthenticator(headerGroupAuth{}))
			tb := openTab(t, srv, "/", "g")
			sendText(t, tb.ws, test.message)
			message, _ := json.Marshal(tb.next(t, "the reply"))
			if got := read(message); got != test.want {
				t.Errorf("over the socket: got %s, want %s", got, test.want)
			}

			r := httptest.NewRequest(http.MethodPost, "/", nil)
			r.Body = io.NopCloser(strings.NewReader(test.message))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			want := test.want
			if test.way == "in work that goes on" { // the same answer has the result of this work
				want = `["title"]`
			}
			if got := read(w.Body.Bytes()); got != want {
				t.Errorf("over HTTP: got %s, want %s in %s", got, want, w.Body)
			}

			// With an open socket, the loop of the page runs the action and the request brings the update.
			p := loadPageOf(t, srv, "/", "g2")
			p.connect(t, "/")
			posted := p.sendFileTo(context.Background(), "/", strings.NewReader(test.message), "application/json", 7)
			if got := read([]byte(posted.body)); got != test.want || posted.header.Get(placeHeader) == "" {
				t.Errorf("posted: got %s, want %s with a place in %s", got, test.want, posted.body)
			}
		})
	}
}
