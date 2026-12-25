package routers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livetemplate/livetemplate"
)

const (
	viewers    = 10
	others     = 100
	patience   = 30 * time.Second
	roomHeader = "X-Room"
	holdHeader = "X-Hold"
)

// TestRequestValuesAfterOpen: an action reads the values of the request that
// opened its WebSocket, while 100 other requests arrive, wait and leave. It gets
// its own values, or its page gets an error. A value of another request can let
// a user into the wrong room, and a missing one can look like "allowed".
func TestRequestValuesAfterOpen(t *testing.T) {
	for _, router := range routers {
		t.Run(router.name, func(t *testing.T) { testRequestValues(t, router) })
	}
}

func testRequestValues(t *testing.T, router router) {
	app := &rooms{router: router, seen: map[string]map[string]string{}}
	tmpl, err := livetemplate.New("rooms",
		livetemplate.WithParseText(`<p>{{.Room}}</p><i>{{.Looks}}</i>`),
		livetemplate.WithPermissiveOriginCheck(),
		livetemplate.WithTopicACL(app.mayListen))
	if err != nil {
		t.Fatal(err)
	}
	live := tmpl.Handle(app, livetemplate.AsState(&State{}), livetemplate.WithActionGuard(app.guard))
	arrived, release := make(chan struct{}, others), make(chan struct{})
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(holdHeader) != "" {
			arrived <- struct{}{}
			<-release
		}
		live.ServeHTTP(w, r)
	})
	srv := httptest.NewServer(router.serve(t, page))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), patience)
		defer cancel()
		if err := live.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	releaseAll := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseAll)

	open := make([]*viewer, viewers)
	for i := range open {
		open[i] = openPage(t, srv.URL, fmt.Sprintf("viewer-%d", i))
	}
	look := func(when string) {
		t.Helper()
		for _, v := range open {
			v.ask(t)
		}
		for _, v := range open {
			v.check(t, app, when)
		}
	}
	look("before the other requests")

	var loads sync.WaitGroup
	for i := range others {
		loads.Go(func() {
			room := fmt.Sprintf("other-%d", i)
			if err := loadPage(srv.URL, room); err != nil {
				t.Errorf("%s: %v", room, err)
			}
		})
	}
	look("while the other requests arrive")
	for range others {
		select {
		case <-arrived:
		case <-time.After(patience):
			t.Fatal("not all other requests arrived")
		}
	}
	look("while the other requests wait")
	releaseAll()
	look("while the other requests end")
	loads.Wait()
	look("after the other requests")

	refused := 0
	for _, v := range open {
		refused += v.refused
	}
	if refused > 0 {
		t.Logf("core answered %d of %d actions with an error", refused, viewers*open[0].asked)
	}
}

type State struct {
	Room  string
	Looks int
}

// rooms is the app. It notes each value that it reads, under the name of the
// action that the page gave.
type rooms struct {
	router router
	mu     sync.Mutex
	seen   map[string]map[string]string
}

func (a *rooms) Mount(s State, ctx *livetemplate.Context) (State, error) {
	for _, room := range a.router.rooms(ctx) {
		s.Room = room
	}
	return s, nil
}

func (a *rooms) Look(s State, ctx *livetemplate.Context) (State, error) {
	a.note(ctx.GetString("look"), "action", ctx, ctx.ConnectRequest())
	s.Looks++
	return s, ctx.Subscribe("looks/" + ctx.GetString("look"))
}

func (a *rooms) guard(ctx *livetemplate.Context) error {
	a.note(ctx.GetString("look"), "guard", ctx, ctx.ConnectRequest())
	return nil
}

func (a *rooms) mayListen(topic, _ string, r *http.Request) (bool, error) {
	a.note(path.Base(topic), "topic check", r.Context(), r)
	return true, nil
}

func (a *rooms) note(look, place string, ctx context.Context, r *http.Request) {
	values := a.router.rooms(ctx)
	values["path value"] = r.PathValue("room")
	values["URL"] = path.Base(r.URL.Path)
	values["header"] = r.Header.Get(roomHeader)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.seen[look] == nil {
		a.seen[look] = map[string]string{}
	}
	for name, value := range values {
		a.seen[look][place+", "+name] = value
	}
}

func (a *rooms) take(look string) map[string]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	defer delete(a.seen, look)
	return a.seen[look]
}

// viewer is a page that is open over a WebSocket.
type viewer struct {
	room           string
	ws             *websocket.Conn
	asked, refused int
}

func openPage(t *testing.T, base, room string) *viewer {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/rooms/"+room, http.Header{roomHeader: {room}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ws.Close(); err != nil {
			t.Error(err)
		}
	})
	v := &viewer{room: room, ws: ws}
	if first, _ := v.receive(t); !strings.Contains(first, `"`+room+`"`) {
		t.Fatalf("the first tree of %s does not have its room: %s", room, first)
	}
	return v
}

func (v *viewer) look() string { return fmt.Sprintf("%s-%d", v.room, v.asked) }

func (v *viewer) ask(t *testing.T) {
	t.Helper()
	v.asked++
	err := v.ws.WriteJSON(map[string]any{"action": "look", "n": v.asked, "data": map[string]string{"look": v.look()}})
	if err != nil {
		t.Fatal(err)
	}
}

// check reads the answer to the last ask, and compares what the app saw.
func (v *viewer) check(t *testing.T, app *rooms, when string) {
	t.Helper()
	answer, ok := v.receive(t)
	seen := app.take(v.look())
	if !ok {
		v.refused++
	} else if want := 3 * (3 + len(app.router.rooms(context.Background()))); len(seen) != want {
		t.Errorf("%s, %s: the app read %d values, want %d: %v\n%s", v.room, when, len(seen), want, seen, answer)
	}
	maps.DeleteFunc(seen, func(_, got string) bool { return got == v.room || got == "" && !ok })
	if len(seen) > 0 {
		t.Errorf("%s, %s: the app read values that are not its own, or are missing without an error for the page: %q", v.room, when, seen)
	}
}

// receive reads one message, and reports whether it is a success.
func (v *viewer) receive(t *testing.T) (string, bool) {
	t.Helper()
	if err := v.ws.SetReadDeadline(time.Now().Add(patience)); err != nil {
		t.Fatal(err)
	}
	_, message, err := v.ws.ReadMessage()
	if err != nil {
		t.Fatalf("%s: %v", v.room, err)
	}
	var m struct{ Meta struct{ Success bool } }
	if err := json.Unmarshal(message, &m); err != nil {
		t.Fatal(err)
	}
	return string(message), m.Meta.Success
}

// loadPage loads the page of a room, and waits in the handler until release.
func loadPage(base, room string) error {
	r, err := http.NewRequest(http.MethodGet, base+"/rooms/"+room, nil)
	if err != nil {
		return err
	}
	r.Header.Set(roomHeader, room)
	r.Header.Set(holdHeader, "1")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	body, err := io.ReadAll(resp.Body)
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		return err
	}
	if !strings.Contains(string(body), "<p>"+room+"</p>") {
		return fmt.Errorf("status %d, the page does not have its room: %s", resp.StatusCode, body)
	}
	return nil
}
