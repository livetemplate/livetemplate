package livetemplate

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type connectReqState struct{ N int }

// connectReqController reports what ConnectRequest shows in each kind of
// call, as "<where>:<X-Probe header>".
type connectReqController struct{ seen chan string }

func (c *connectReqController) probe(where string, ctx *Context) {
	r := ctx.ConnectRequest()
	if r == nil {
		c.seen <- where + ":nil"
		return
	}
	if b, err := io.ReadAll(r.Body); err != nil || len(b) > 0 {
		c.seen <- where + ":has-body" // on HTTP too: reading it would empty the form
		return
	}
	c.seen <- where + ":" + r.Header.Get("X-Probe")
}

func (c *connectReqController) Mount(s connectReqState, ctx *Context) (connectReqState, error) {
	c.probe("mount", ctx)
	return s, ctx.Subscribe("room")
}

func (c *connectReqController) Look(s connectReqState, ctx *Context) (connectReqState, error) {
	c.probe("look", ctx)
	if v := ctx.GetString("note"); v != "" {
		c.seen <- "look-note:" + v
	}
	if ctx.Request() == nil {
		c.seen <- "look-request:nil"
	}
	return s, nil
}

func (c *connectReqController) Shout(s connectReqState, ctx *Context) (connectReqState, error) {
	return s, ctx.Publish("room", "Hear", nil)
}

func (c *connectReqController) Hear(s connectReqState, ctx *Context) (connectReqState, error) {
	c.probe("hear", ctx)
	return s, nil
}

// expectSeen waits for want among the reports, skipping others.
func expectSeen(t *testing.T, seen <-chan string, want string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	var got []string
	for {
		select {
		case s := <-seen:
			if s == want {
				return
			}
			got = append(got, s)
		case <-deadline:
			t.Fatalf("no %q; saw %v", want, got)
		}
	}
}

func dialProbe(t *testing.T, wsURL, probe string) *websocket.Conn {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"X-Probe": {probe}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := ws.ReadMessage(); err != nil {
		t.Fatalf("initial render: %v", err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	return ws
}

func connectReqServer(t *testing.T) (*connectReqController, string, string, LiveHandler) {
	t.Helper()
	ctrl := &connectReqController{seen: make(chan string, 64)}
	srv, wsURL, h := setupTopicServerH(t, ctrl, AsState(&connectReqState{}), `<div>{{.N}}</div>`, WithOpenTopics())
	return ctrl, srv.URL, wsURL, h
}

// TestContext_ConnectRequestOnHTTP: Mount on a page GET sees that GET, and
// an HTTP action sees its POST, the same request as Request.
func TestContext_ConnectRequestOnHTTP(t *testing.T) {
	ctrl, httpURL, _, _ := connectReqServer(t)

	req, _ := http.NewRequest(http.MethodGet, httpURL, nil)
	req.Header.Set("X-Probe", "page-get")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	expectSeen(t, ctrl.seen, "mount:page-get")

	post, _ := http.NewRequest(http.MethodPost, httpURL, strings.NewReader(url.Values{"lvt-action": {"look"}, "note": {"kept"}}.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Accept", "text/html")
	post.Header.Set("X-Probe", "form-post")
	res, err = http.DefaultClient.Do(post)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	expectSeen(t, ctrl.seen, "look:form-post")
	// Mount read ConnectRequest's body (probe), and the action still got
	// the form.
	expectSeen(t, ctrl.seen, "look-note:kept")
}

// TestContext_ConnectRequestOnWebSocket: Mount on connect and an action
// over the WebSocket see the upgrade request, with no body. Request stays
// nil over the WebSocket (#587).
func TestContext_ConnectRequestOnWebSocket(t *testing.T) {
	ctrl, _, wsURL, _ := connectReqServer(t)
	ws := dialProbe(t, wsURL, "upgrade")
	expectSeen(t, ctrl.seen, "mount:upgrade")
	sendWSAction(t, ws, "look", nil)
	expectSeen(t, ctrl.seen, "look:upgrade")
	expectSeen(t, ctrl.seen, "look-request:nil")
}

// TestContext_ConnectRequestOnRemount: a Remount's Mount sees the upgrade
// request of the connection it runs on.
func TestContext_ConnectRequestOnRemount(t *testing.T) {
	ctrl, _, wsURL, h := connectReqServer(t)
	dialProbe(t, wsURL, "remounted")
	expectSeen(t, ctrl.seen, "mount:remounted")
	if err := h.Remount("room"); err != nil {
		t.Fatal(err)
	}
	expectSeen(t, ctrl.seen, "mount:remounted")
}

// TestContext_ConnectRequestOnPeerAction: a published action runs on each
// subscriber with that subscriber's own upgrade request, not the sender's.
func TestContext_ConnectRequestOnPeerAction(t *testing.T) {
	ctrl, _, wsURL, _ := connectReqServer(t)
	sender := dialProbe(t, wsURL, "sender")
	dialProbe(t, wsURL, "peer")
	expectSeen(t, ctrl.seen, "mount:sender")
	expectSeen(t, ctrl.seen, "mount:peer")
	sendWSAction(t, sender, "shout", nil)
	expectSeen(t, ctrl.seen, "hear:peer")
}
