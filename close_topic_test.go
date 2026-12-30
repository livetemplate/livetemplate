package livetemplate

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

// readUntilClosed reads until the connection fails, once, with one overall
// deadline (no retry after an error, which would panic gorilla).
func readUntilClosed(ws *websocket.Conn, within time.Duration) error {
	_ = ws.SetReadDeadline(time.Now().Add(within))
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			return err
		}
	}
}

// wantSignedOut asserts ws gets a WSCloseByServer frame with reason "signed out".
func wantSignedOut(t *testing.T, name string, ws *websocket.Conn) {
	t.Helper()
	const reason = "signed out"
	err := readUntilClosed(ws, 5*time.Second)
	var ce *websocket.CloseError
	if !errors.As(err, &ce) {
		t.Fatalf("%s: read error = %v, want a close frame", name, err)
	}
	if ce.Code != WSCloseByServer || ce.Text != reason {
		t.Errorf("%s: close = %d %q, want %d %q", name, ce.Code, ce.Text, WSCloseByServer, reason)
	}
}

func wantStillOpen(t *testing.T, name string, ws *websocket.Conn) {
	t.Helper()
	err := readUntilClosed(ws, 300*time.Millisecond)
	var ne interface{ Timeout() bool }
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Errorf("%s: want the connection still open, got %v", name, err)
	}
}

func TestClose_TopicClosesSubscribers(t *testing.T) {
	t.Parallel()
	ctrl := &remountController{store: &remountStore{values: map[string]string{}}}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())

	news1 := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = news1.Close() }()
	news2 := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = news2.Close() }()
	sports := connectWS(t, wsURL+"?topic=sports")
	defer func() { _ = sports.Close() }()

	if err := h.Close("news", "signed out"); err != nil {
		t.Fatalf("Close: %v", err)
	}

	wantSignedOut(t, "news1", news1)
	wantSignedOut(t, "news2", news2)
	wantStillOpen(t, "sports", sports)
}

// A client that ignores the close frame still loses the connection, so a
// revoked session cannot be kept open. gorilla reports the close frame as a
// read error whatever the close handler does, so this reads the raw socket
// after it: the server must drop TCP without the client's reply.
func TestClose_ForcesCloseWhenClientIgnoresFrame(t *testing.T) {
	t.Parallel()
	ctrl := &remountController{store: &remountStore{values: map[string]string{}}}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())

	ws := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = ws.Close() }()
	ws.SetCloseHandler(func(int, string) error { return nil }) // never answers the close

	if err := h.Close("news", "revoked"); err != nil {
		t.Fatal(err)
	}
	var ce *websocket.CloseError
	if err := readUntilClosed(ws, 5*time.Second); !errors.As(err, &ce) {
		t.Fatalf("read error = %v, want the close frame", err)
	}

	raw := ws.UnderlyingConn()
	_ = raw.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 64)
	for {
		_, err := raw.Read(buf)
		if err == nil {
			continue
		}
		var ne interface{ Timeout() bool }
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatal("server kept the socket open for 3s after a close the client never answered")
		}
		return // EOF or reset: the server closed it
	}
}

// blockingController's Block action holds the connection event loop until
// release closes, so the dispatch queue behind it fills up.
type blockingController struct {
	remountController
	entered chan struct{}
	release chan struct{}
}

func (c *blockingController) Block(s remountState, _ *Context) (remountState, error) {
	select {
	case c.entered <- struct{}{}:
	default:
	}
	<-c.release
	return s, nil
}

// A full dispatch queue drops new requests; Close must not go through it, or
// a busy page would keep a revoked session.
func TestClose_WorksWhenDispatchQueueIsFull(t *testing.T) {
	ctrl := &blockingController{
		remountController: remountController{store: &remountStore{values: map[string]string{}}},
		entered:           make(chan struct{}, 1),
		release:           make(chan struct{}),
	}
	defer close(ctrl.release)
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics(), WithDispatchBufferSize(2))

	ws := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = ws.Close() }()

	_ = h.Publish("news", "Block", nil)
	select {
	case <-ctrl.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Block never started")
	}
	for i := 0; i < 10; i++ { // fill the 2-slot queue; the rest are dropped
		_ = h.Publish("news", "Block", nil)
	}

	if err := h.Close("news", "revoked"); err != nil {
		t.Fatal(err)
	}
	var ce *websocket.CloseError
	if err := readUntilClosed(ws, 5*time.Second); !errors.As(err, &ce) || ce.Code != WSCloseByServer {
		t.Fatalf("read error = %v, want a WSCloseByServer close while the event loop is blocked", err)
	}
}

// A reason longer than a close frame holds is cut at a UTF-8 boundary, and
// the client still gets code 4000.
func TestClose_LongReasonIsTruncated(t *testing.T) {
	_, wsURL, h := setupTopicServerH(t, &remountController{store: &remountStore{values: map[string]string{}}},
		AsState(&remountState{}), `<div>{{.Msg}}</div>`, WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())
	ws := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = ws.Close() }()

	reason := strings.Repeat("é", 100) // 200 bytes
	if err := h.Close("news", reason); err != nil {
		t.Fatal(err)
	}
	var ce *websocket.CloseError
	if err := readUntilClosed(ws, 5*time.Second); !errors.As(err, &ce) || ce.Code != WSCloseByServer {
		t.Fatalf("read error = %v, want a WSCloseByServer close", err)
	}
	if len(ce.Text) > 123 || !utf8.ValidString(ce.Text) || !strings.HasPrefix(reason, ce.Text) {
		t.Fatalf("reason = %d bytes %q, want a valid UTF-8 prefix of at most 123 bytes", len(ce.Text), ce.Text)
	}
}
