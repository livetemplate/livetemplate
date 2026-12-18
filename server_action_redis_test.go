package livetemplate

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/internal/testutil"
	"github.com/livetemplate/livetemplate/pubsub"
)

type reentrantSubController struct{}

func (c *reentrantSubController) Join(state testHandleState, ctx *Context) (testHandleState, error) {
	if ctx.UserID() != "reentrant-u" {
		return state, fmt.Errorf("the server action ran with user ID %q", ctx.UserID())
	}
	if err := ctx.Subscribe("fresh-room"); err != nil {
		return state, err
	}
	state.Count++
	return state, nil
}

// TestServerAction_SubscribeInsideIsNotStalled: a server action delivered
// through Redis runs while the broadcaster's receive loop waits for it. If
// the action subscribes to a new topic, that subscribe must not wait for a
// confirmation only the busy receive loop can deliver.
func TestServerAction_SubscribeInsideIsNotStalled(t *testing.T) {
	testutil.SkipIfNoDocker(t)
	client := testutil.GetTestRedisClient(t)
	subscriber := pubsub.NewRedisBroadcaster(client)
	defer func() { _ = subscriber.Close() }()
	publisher := pubsub.NewRedisBroadcaster(client)
	defer func() { _ = publisher.Close() }()

	tmpl, err := New("reentrant", WithAuthenticator(&fixedUserAuth{groupID: "reentrant-g", userID: "reentrant-u"}), WithPubSubBroadcaster(subscriber), WithOpenTopics())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>"); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	server := httptest.NewServer(tmpl.Handle(&reentrantSubController{}, AsState(&testHandleState{})))
	defer server.Close()
	ws, _ := connectWSRaw(t, "ws"+strings.TrimPrefix(server.URL, "http")+"/")
	defer func() { _ = ws.Close() }()

	start := time.Now()
	if err := publisher.PublishServerAction("reentrant-u", "join", nil); err != nil {
		t.Fatalf("PublishServerAction: %v", err)
	}
	readWSUpdate(t, ws, 5*time.Second)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the server action took %v; its subscribe waited on the receive loop that was running it", took)
	}
}

// TestServerAction_NextClientActionSeesItsState: a server action delivered
// through Redis changes the connection's state, and the user's next action
// starts from that state, not from the one before the server action.
func TestServerAction_NextClientActionSeesItsState(t *testing.T) {
	testutil.SkipIfNoDocker(t)
	client := testutil.GetTestRedisClient(t)
	subscriber := pubsub.NewRedisBroadcaster(client)
	defer func() { _ = subscriber.Close() }()
	publisher := pubsub.NewRedisBroadcaster(client)
	defer func() { _ = publisher.Close() }()

	tmpl, err := New("server-then-client", WithAuthenticator(&fixedUserAuth{groupID: "stc-g", userID: "stc-u"}), WithPubSubBroadcaster(subscriber))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if tmpl, err = tmpl.Parse("<div>Count: {{.Count}}</div>"); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	server := httptest.NewServer(tmpl.Handle(&testHandleController{}, AsState(&testHandleState{})))
	defer server.Close()
	ws, _ := connectWSRaw(t, "ws"+strings.TrimPrefix(server.URL, "http")+"/")
	defer func() { _ = ws.Close() }()

	if err := publisher.PublishServerAction("stc-u", "increment", nil); err != nil {
		t.Fatalf("PublishServerAction: %v", err)
	}
	readWSUpdate(t, ws, 5*time.Second)
	sendWSAction(t, ws, "increment", nil)
	update := readWSUpdate(t, ws, 5*time.Second)
	tree, _ := update["tree"].(map[string]interface{})
	if got := fmt.Sprintf("%v", tree["0"]); got != "2" {
		t.Fatalf("after a server action and a client action, Count = %q, want 2 (update %v)", got, update)
	}
}
