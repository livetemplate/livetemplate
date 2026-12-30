package livetemplate

import (
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// quietController is a page that never subscribes to any topic.
type quietController struct{}

func (c *quietController) Mount(s xinstState, _ *Context) (xinstState, error) { return s, nil }
func (c *quietController) Ping(s xinstState, _ *Context) (xinstState, error) {
	s.Msg = "pinged"
	return s, nil
}

func anyUserAuth() Authenticator {
	return NewBasicAuthenticator(func(_, password string) (bool, error) { return password == "pass", nil })
}

func setupQuietServer(t *testing.T, opts ...Option) (string, LiveHandler) {
	t.Helper()
	_, wsURL, h := setupTopicServerH(t, &quietController{}, AsState(&xinstState{}), xinstTmpl,
		append([]Option{WithAuthenticator(anyUserAuth())}, opts...)...)
	return wsURL, h
}

func TestClose_UserTopicReachesUnsubscribedPage(t *testing.T) {
	wsURL, h := setupQuietServer(t)
	tab1 := connectWSWithAuth(t, wsURL, "alice")
	defer func() { _ = tab1.Close() }()
	tab2 := connectWSWithAuth(t, wsURL, "alice")
	defer func() { _ = tab2.Close() }()

	if err := h.Close(UserTopic("alice"), "signed out"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	wantSignedOut(t, "tab1", tab1)
	wantSignedOut(t, "tab2", tab2)
}

func TestClose_UserTopicSkipsOtherUsers(t *testing.T) {
	t.Parallel()
	wsURL, h := setupQuietServer(t)
	alice := connectWSWithAuth(t, wsURL, "alice")
	defer func() { _ = alice.Close() }()
	bob := connectWSWithAuth(t, wsURL, "bob")
	defer func() { _ = bob.Close() }()

	if err := h.Close(UserTopic("alice"), "signed out"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	wantSignedOut(t, "alice", alice)
	wantStillOpen(t, "bob", bob)
}

// A page subscribed to the wildcard "*" also matches a user topic's single
// segment, but it is not that user's page, so Close leaves it open.
func TestClose_UserTopicSkipsWildcardSubscriber(t *testing.T) {
	t.Parallel()
	ctrl := &remountController{store: &remountStore{values: map[string]string{}}}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(anyUserAuth()), WithOpenTopics())
	alice := connectWSWithAuth(t, wsURL+"?topic=news", "alice")
	defer func() { _ = alice.Close() }()
	wild := connectWSWithAuth(t, wsURL+"?topic=*", "bob")
	defer func() { _ = wild.Close() }()

	if err := h.Close(UserTopic("alice"), "signed out"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	wantSignedOut(t, "alice", alice)
	wantStillOpen(t, "bob on *", wild)
}

// Only Close reaches every page of a user. Actions published to the user
// topic still reach only the pages that subscribed to it.
func TestClose_PublishToUserTopicStaysOptIn(t *testing.T) {
	t.Parallel()
	wsURL, h := setupQuietServer(t)
	alice := connectWSWithAuth(t, wsURL, "alice")
	defer func() { _ = alice.Close() }()

	if err := h.Publish(UserTopic("alice"), "Ping", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	expectNoMessage(t, alice, 300*time.Millisecond, "an action published to the user topic reached a page that never subscribed")
}

func TestClose_UserTopicAcrossInstances(t *testing.T) {
	bA, bB := newSharedRedisBroadcasters(t)
	_, hA := setupQuietServer(t, WithPubSubBroadcaster(bA))
	wsURLB, _ := setupQuietServer(t, WithPubSubBroadcaster(bB))

	alice := connectWSWithAuth(t, wsURLB, "alice")
	defer func() { _ = alice.Close() }()

	// The topic channel has no replay, so repeat Close until B's SUBSCRIBE
	// has reached Redis and the page closes.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(150 * time.Millisecond)
		defer tick.Stop()
		for {
			_ = hA.Close(UserTopic("alice"), "signed out")
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()
	wantSignedOut(t, "alice on B", alice)
}

func TestDisconnect_NoCloseWarning(t *testing.T) {
	logs := captureSlog(t)
	wsURL, _ := setupQuietServer(t)
	ws := connectWSWithAuth(t, wsURL, "alice")
	_ = ws.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	_ = ws.Close()

	waitForLog(t, logs, "Client disconnected")
	if out := logs.String(); strings.Contains(out, "WebSocket close error") {
		t.Errorf("a normal close logged a warning:\n%s", out)
	}
}

func TestDisconnect_LogsRemainingCount(t *testing.T) {
	logs := captureSlog(t)
	wsURL, _ := setupQuietServer(t)
	ws := connectWSWithAuth(t, wsURL, "remaining-count") // no test before this one has this user
	_ = ws.Close()

	line := waitForLog(t, logs, `msg="Client disconnected" component=live_handler user_id=remaining-count`)
	if !strings.Contains(line, "remaining_connections=0") {
		t.Errorf("the only connection closed, want remaining_connections=0: %s", line)
	}
}

// waitForLog returns the first log line that contains msg.
func waitForLog(t *testing.T, logs *syncBuffer, msg string) string {
	t.Helper()
	waitFor(t, msg+" log line", func() bool { return strings.Contains(logs.String(), msg) })
	for line := range strings.SplitSeq(logs.String(), "\n") {
		if strings.Contains(line, msg) {
			return line
		}
	}
	t.Fatalf("no %q log line in:\n%s", msg, logs.String())
	return ""
}
