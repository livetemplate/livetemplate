package livetemplate

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// keepsBuffers shows a test what net/http keeps while the handler runs.
type keepsBuffers struct {
	http.ResponseWriter
	buffers *bufio.ReadWriter
}

func (k *keepsBuffers) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buffers, err := k.ResponseWriter.(http.Hijacker).Hijack()
	k.buffers = buffers
	return conn, buffers, err
}

// TestUpgradeFreesBuffers: net/http keeps no buffer of 4 KB for an open WebSocket, and
// messages of each size arrive in both directions. An app can set the sizes of gorilla to
// 0, and gorilla then works with the buffers of net/http.
func TestUpgradeFreesBuffers(t *testing.T) {
	for _, size := range []int{1024, 0} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			g := NewGorillaUpgrader()
			g.inner.CheckOrigin = func(*http.Request) bool { return true }
			if size == 0 {
				g.inner.ReadBufferSize, g.inner.WriteBufferSize, g.inner.WriteBufferPool = 0, 0, nil
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				k := &keepsBuffers{ResponseWriter: w}
				conn, err := g.Upgrade(k, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = conn.Close() }()
				if n := k.buffers.Writer.Size(); n > 16 {
					t.Errorf("net/http keeps a write buffer of %d bytes", n)
				}
				if n := k.buffers.Reader.Size(); size != 0 && n > 16 {
					t.Errorf("net/http keeps a read buffer of %d bytes", n)
				}
				for {
					kind, m, err := conn.ReadMessage()
					if err != nil {
						return
					}
					if err := conn.WriteMessage(kind, m); err != nil {
						t.Error(err)
						return
					}
				}
			}))
			defer server.Close()
			ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ws.Close() }()
			for _, n := range []int{0, 1, 125, 126, 247, 248, 249, 255, 256, 257, 1023, 1024, 4096, 65535, 65536, 1 << 20} {
				sent := bytes.Repeat([]byte("0123456789abcdef"), n/16+1)[:n]
				if err := ws.WriteMessage(websocket.TextMessage, sent); err != nil {
					t.Fatal(err)
				}
				if _, got, err := ws.ReadMessage(); err != nil || !bytes.Equal(got, sent) {
					t.Fatalf("%d bytes became %d: %v", n, len(got), err)
				}
			}
		})
	}
}

type lateRequest struct{ kept chan *Context }

func (c *lateRequest) Mount(s keptRequestState, ctx *Context) (keptRequestState, error) {
	return s, nil
}

func (c *lateRequest) Keep(s keptRequestState, ctx *Context) (keptRequestState, error) {
	c.kept <- ctx
	return s, nil
}

type keptRequestState struct{ N int }

// TestConnectRequestAfterTheEnd: an app keeps a Context, and asks it for the request only
// after the connection closed. The router already uses the original one again.
func TestConnectRequestAfterTheEnd(t *testing.T) {
	c := &lateRequest{kept: make(chan *Context, 1)}
	h := Must(New("t", WithParseText(`<p>{{.N}}</p>`), WithPermissiveOriginCheck())).Handle(c, AsState(&keptRequestState{}))
	ended := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		r.URL.Path = "/other"
		r.Header.Set("X-Team", "other")
		close(ended)
	}))
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.DialContext(context.Background(), "ws"+strings.TrimPrefix(server.URL, "http")+"/mine", http.Header{"X-Team": {"mine"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(websocket.TextMessage, []byte(`{"action":"Keep"}`)); err != nil {
		t.Fatal(err)
	}
	ctx := <-c.kept
	_ = ws.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler did not return")
	}
	r := ctx.ConnectRequest()
	if r.URL.Path != "/mine" || r.Header.Get("X-Team") != "mine" || r.Body != http.NoBody {
		t.Errorf("the request is of %q, team %q, body %v", r.URL.Path, r.Header.Get("X-Team"), r.Body)
	}
	if ctx.ConnectRequest() != r {
		t.Error("each call makes a new copy")
	}
}

type requestBesideCheck struct{ kept chan *http.Request }

func (c *requestBesideCheck) Mount(s keptRequestState, ctx *Context) (keptRequestState, error) {
	if ctx.IsInitialMount() {
		return s, nil
	}
	go func() { c.kept <- ctx.ConnectRequest() }()
	return s, ctx.Subscribe("room")
}

// TestConnectRequestBesideTopicCheck: the check of a topic changes its request, as
// r.FormValue and libraries for sessions do. At the same time, a goroutine of the app asks
// for the request, and gets it without these changes. Only -race shows the first fault.
func TestConnectRequestBesideTopicCheck(t *testing.T) {
	c := &requestBesideCheck{kept: make(chan *http.Request, 1)}
	check := func(_, _ string, r *http.Request) (bool, error) {
		room := r.FormValue("room")
		r.Header.Set("X-Checked", room)
		*r = *r.WithContext(context.WithValue(r.Context(), requestBesideCheck{}, room))
		return room == "a", nil
	}
	h := Must(New("t", WithParseText(`<p>{{.N}}</p>`), WithPermissiveOriginCheck(), WithTopicACL(check))).Handle(c, AsState(&keptRequestState{}))
	server := httptest.NewServer(h)
	defer server.Close()
	for range 30 {
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"?room=a&b=c", nil)
		if err != nil {
			t.Fatal(err)
		}
		if r := <-c.kept; r.Form != nil || r.Header.Get("X-Checked") != "" || r.URL.Query().Get("room") != "a" {
			t.Errorf("the app got a request that the check changed: %v %v", r.Form, r.Header)
		}
		_, first, err := ws.ReadMessage()
		if err != nil || bytes.Contains(first, []byte("topic_forbidden")) {
			t.Errorf("the check refused the topic: %s %v", first, err)
		}
		_ = ws.Close()
	}
}
