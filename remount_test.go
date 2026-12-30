package livetemplate

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// remountStore is data that lives outside livetemplate, such as a database
// row, which Mount reads.
type remountStore struct {
	mu     sync.Mutex
	values map[string]string
}

func (s *remountStore) get(topic string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[topic]
}

func (s *remountStore) set(topic, v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[topic] = v
}

type remountState struct{ Msg string }

// remountController loads everything in Mount: the topic comes from the
// connection's query params, and the value from the external store.
type remountController struct {
	store  *remountStore
	mounts atomic.Int32
}

func (c *remountController) Mount(s remountState, ctx *Context) (remountState, error) {
	c.mounts.Add(1)
	topic := ctx.GetString("topic")
	if err := ctx.Subscribe(topic); err != nil {
		return s, err
	}
	s.Msg = topic + ":" + c.store.get(topic)
	return s, nil
}

func TestRemount_RerunsMountForSubscribers(t *testing.T) {
	t.Parallel()
	store := &remountStore{values: map[string]string{"news": "v1", "sports": "v1"}}
	ctrl := &remountController{store: store}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())

	news1 := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = news1.Close() }()
	news2 := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = news2.Close() }()
	sports := connectWS(t, wsURL+"?topic=sports")
	defer func() { _ = sports.Close() }()

	frames := map[string]<-chan string{
		"news1":  wsFrameReader(t, news1),
		"news2":  wsFrameReader(t, news2),
		"sports": wsFrameReader(t, sports),
	}
	if got := ctrl.mounts.Load(); got != 3 {
		t.Fatalf("Mount ran %d times on connect, want 3", got)
	}

	store.set("news", "v2")
	store.set("sports", "v2")
	if err := h.Remount("news"); err != nil {
		t.Fatalf("Remount: %v", err)
	}

	for _, name := range []string{"news1", "news2"} {
		select {
		case body := <-frames[name]:
			if !strings.Contains(body, "news:v2") {
				t.Errorf("%s got %s, want a diff with news:v2 (query params kept on remount)", name, body)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s got no frame after Remount", name)
		}
	}

	// Nothing else arrives: one frame per subscriber, none for other topics.
	quiet := time.After(300 * time.Millisecond)
	for {
		select {
		case body := <-frames["sports"]:
			t.Fatalf("sports was not on the topic but got %s", body)
		case body := <-frames["news1"]:
			t.Fatalf("news1 got a second frame: %s", body)
		case body := <-frames["news2"]:
			t.Fatalf("news2 got a second frame: %s", body)
		case <-quiet:
			if got := ctrl.mounts.Load(); got != 5 {
				t.Errorf("Mount ran %d times in total, want 5 (3 connects, 2 remounts)", got)
			}
			return
		}
	}
}

func TestRemount_RejectsInvalidTopic(t *testing.T) {
	_, _, h := setupTopicServerH(t, &remountController{store: &remountStore{values: map[string]string{}}},
		AsState(&remountState{}), `<div>{{.Msg}}</div>`, WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())
	for _, topic := range []string{"", "news.*"} {
		if err := h.Remount(topic); err == nil {
			t.Errorf("Remount(%q) = nil, want an error", topic)
		}
	}
}

func TestPublish_RejectsReservedActions(t *testing.T) {
	_, _, h := setupTopicServerH(t, &remountController{store: &remountStore{values: map[string]string{}}},
		AsState(&remountState{}), `<div>{{.Msg}}</div>`, WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())
	for _, action := range []string{actionRemount, actionClose, actionSync, actionLeft} {
		if err := h.Publish("news", action, nil); err == nil {
			t.Errorf("Publish(%q) = nil, want an error", action)
		}
		ctx := NewContext(context.Background(), "", nil)
		if err := ctx.Publish("news", action, nil); err == nil {
			t.Errorf("ctx.Publish(%q) = nil, want an error", action)
		}
	}
}

// flakyRemountController's Mount fails once fail is set, after a good connect.
type flakyRemountController struct {
	remountController
	fail atomic.Bool
}

func (c *flakyRemountController) Mount(s remountState, ctx *Context) (remountState, error) {
	if c.fail.Load() {
		return s, errors.New("database down")
	}
	return c.remountController.Mount(s, ctx)
}

func TestRemount_FailingMountKeepsState(t *testing.T) {
	t.Parallel()
	ctrl := &flakyRemountController{remountController: remountController{store: &remountStore{values: map[string]string{"news": "v1"}}}}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())
	ws := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = ws.Close() }()
	frames := wsFrameReader(t, ws)

	ctrl.fail.Store(true)
	ctrl.store.set("news", "v2")
	if err := h.Remount("news"); err != nil {
		t.Fatal(err)
	}
	select {
	case body := <-frames:
		t.Fatalf("a failed Mount sent a frame: %s", body)
	case <-time.After(300 * time.Millisecond):
	}

	ctrl.fail.Store(false)
	if err := h.Remount("news"); err != nil {
		t.Fatal(err)
	}
	select {
	case body := <-frames:
		if !strings.Contains(body, "news:v2") {
			t.Fatalf("frame after recovery = %s, want news:v2", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the connection stopped responding after a failed Mount")
	}
}

func TestTriggerAction_RejectsReservedActions(t *testing.T) {
	s := &localSession{groupID: "g"}
	for _, action := range []string{actionRemount, actionClose, actionSync, actionLeft} {
		if err := s.TriggerAction(action, nil); err == nil {
			t.Errorf("TriggerAction(%q) = nil, want an error", action)
		}
	}
}

// A full dispatch queue drops a published action, but a remount waits for
// room, so a busy page still reloads.
func TestRemount_WorksWhenDispatchQueueIsFull(t *testing.T) {
	ctrl := &blockingController{
		remountController: remountController{store: &remountStore{values: map[string]string{"news": "v1"}}},
		entered:           make(chan struct{}, 1),
		release:           make(chan struct{}),
	}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics(), WithDispatchBufferSize(2))
	ws := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = ws.Close() }()
	frames := wsFrameReader(t, ws)

	_ = h.Publish("news", "Block", nil)
	select {
	case <-ctrl.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Block never started")
	}
	_ = h.Publish("news", "Block", nil)
	_ = h.Publish("news", "Block", nil) // the 2-slot queue is now full

	ctrl.store.set("news", "v3")
	if err := h.Remount("news"); err != nil {
		t.Fatal(err)
	}
	close(ctrl.release)

	deadline := time.After(5 * time.Second)
	for {
		select {
		case body := <-frames:
			if strings.Contains(body, "news:v3") {
				return
			}
		case <-deadline:
			t.Fatal("the remount was dropped while the queue was full")
		}
	}
}

// badTopicController fails Mount for the topic "bad".
type badTopicController struct{ remountController }

func (c *badTopicController) Mount(s remountState, ctx *Context) (remountState, error) {
	if ctx.GetString("topic") == "bad" {
		return s, errors.New("no such topic")
	}
	return c.remountController.Mount(s, ctx)
}

// A navigate whose Mount fails keeps the previous query params, so the next
// Remount still loads the page the user is on.
func TestRemount_AfterFailedNavigateKeepsParams(t *testing.T) {
	t.Parallel()
	ctrl := &badTopicController{remountController{store: &remountStore{values: map[string]string{"news": "v1"}}}}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())
	ws := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = ws.Close() }()

	sendWSAction(t, ws, actionNavigate, map[string]interface{}{"topic": "bad"})
	frames := wsFrameReader(t, ws)
	time.Sleep(300 * time.Millisecond)

	ctrl.store.set("news", "v4")
	if err := h.Remount("news"); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case body := <-frames:
			if strings.Contains(body, "news:v4") {
				return
			}
		case <-deadline:
			t.Fatal("Remount after a failed navigate did not reload the news page")
		}
	}
}

// A Mount that subscribes to a developer topic still works on a remount when
// a topic ACL guards the topic: the ACL sees the WebSocket upgrade request,
// as it did on connect, instead of denying a request-less context.
func TestRemount_TopicACLSeesUpgradeRequest(t *testing.T) {
	store := &remountStore{values: map[string]string{"news": "v1"}}
	ctrl := &remountController{store: store}
	var nilRequests atomic.Int32
	acl := func(topic, _ string, r *http.Request) (bool, error) {
		if r == nil {
			nilRequests.Add(1)
			return false, nil
		}
		return topic == "news", nil
	}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithTopicACL(acl))

	ws := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = ws.Close() }()
	frames := wsFrameReader(t, ws)

	store.set("news", "v2")
	if err := h.Remount("news"); err != nil {
		t.Fatalf("Remount: %v", err)
	}
	select {
	case body := <-frames:
		if !strings.Contains(body, "news:v2") {
			t.Errorf("got %s, want a diff with news:v2", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no frame after Remount: the ACL refused the re-run Mount's Subscribe")
	}
	if n := nilRequests.Load(); n != 0 {
		t.Errorf("the ACL ran %d times with a nil request", n)
	}
}

// joinController's Join subscribes from an action and reports the error.
type joinController struct {
	remountController
	joined chan error
}

func (c *joinController) Join(s remountState, ctx *Context) (remountState, error) {
	c.joined <- ctx.Subscribe("news")
	return s, nil
}

// Only a remount gets the upgrade request: an action that Publish starts
// keeps a request-less context, so its Subscribe to a guarded topic fails.
func TestPublishedAction_TopicACLHasNoRequest(t *testing.T) {
	ctrl := &joinController{
		remountController: remountController{store: &remountStore{values: map[string]string{"news": "v1"}}},
		joined:            make(chan error, 1),
	}
	acl := func(topic, _ string, r *http.Request) (bool, error) { return r != nil, nil }
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithTopicACL(acl))

	ws := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = ws.Close() }()

	if err := h.Publish("news", "Join", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ctrl.joined:
		if !errors.Is(err, ErrNoRequestContext) {
			t.Errorf("Subscribe in a published action = %v, want ErrNoRequestContext", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Join never ran")
	}
}

type closedPageController struct {
	remountController
	busy, release chan struct{}
}

func (c *closedPageController) Slow(s remountState, _ *Context) (remountState, error) {
	close(c.busy)
	<-c.release
	return s, nil
}

// A Remount that waits for the loop runs no Mount on a page that the app closed.
func TestRefreshAfterClose(t *testing.T) {
	t.Parallel()
	ctrl := &closedPageController{
		remountController: remountController{store: &remountStore{values: map[string]string{"news": "v1"}}},
		busy:              make(chan struct{}),
		release:           make(chan struct{}),
	}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&remountState{}), `<div>{{.Msg}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())
	// This client reads nothing more, so it does not answer the close, and the loop goes on.
	ws := connectWS(t, wsURL+"?topic=news")
	defer func() { _ = ws.Close() }()
	if err := ws.WriteMessage(websocket.TextMessage, []byte(`{"action":"slow","data":{}}`)); err != nil {
		t.Fatal(err)
	}
	<-ctrl.busy
	if err := h.Remount("news"); err != nil {
		t.Fatal(err)
	}
	if err := h.Close("news", "gone"); err != nil {
		t.Fatal(err)
	}
	close(ctrl.release)
	time.Sleep(300 * time.Millisecond)
	if got := ctrl.mounts.Load(); got != 1 {
		t.Errorf("Mount ran %d times, want only the one of the connect", got)
	}
}
