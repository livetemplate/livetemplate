package pubsub

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/internal/testutil"
	"github.com/redis/go-redis/v9"
)

// errTestHandlerNilMsg is returned by test handlers when the
// broadcast layer delivers a nil message. The defensive return turns these
// closures into real contract validators (and stops unparam from flagging
// them as always-nil-result).
var errTestHandlerNilMsg = errors.New("test handler received nil message")

// waitForTimeout is the default deadline for waitFor. 2s is generous enough
// for slow CI runners while still failing fast on a real bug; all callers
// today share the same budget so it lives in one place.
const waitForTimeout = 2 * time.Second

// waitFor replaces time.Sleep-based synchronization when an observable state
// change (e.g. reconnect completion, message arrival) is the real trigger.
func waitFor(cond func() bool) bool {
	deadline := time.Now().Add(waitForTimeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

// newTestBroadcaster closes the broadcaster after the test.
func newTestBroadcaster(t *testing.T, client redis.UniversalClient) *RedisBroadcaster {
	t.Helper()
	b := NewRedisBroadcaster(client)
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Errorf("Failed to close the broadcaster: %v", err)
		}
	})
	return b
}

// listen starts b and sends each action of the group to the channel it returns.
func listen(t *testing.T, b *RedisBroadcaster, group string) <-chan *GroupActionMessage {
	t.Helper()
	got := make(chan *GroupActionMessage, 16)
	if err := b.RegisterGroupActionHandler(func(msg *GroupActionMessage) error {
		if msg == nil {
			return errTestHandlerNilMsg
		}
		got <- msg
		return nil
	}); err != nil {
		t.Fatalf("RegisterGroupActionHandler failed: %v", err)
	}
	if err := b.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if err := b.SubscribeToGroupAction(group); err != nil {
		t.Fatalf("SubscribeToGroupAction failed: %v", err)
	}
	return got
}

// publish sends one action to the group.
func publish(t *testing.T, b *RedisBroadcaster, group, action string) {
	t.Helper()
	if err := b.PublishGroupAction(group, action, map[string]interface{}{"k": "v"}); err != nil {
		t.Fatalf("PublishGroupAction failed: %v", err)
	}
}

// receive returns the next action, and fails the test if none arrives.
func receive(t *testing.T, got <-chan *GroupActionMessage) *GroupActionMessage {
	t.Helper()
	select {
	case msg := <-got:
		return msg
	case <-time.After(5 * time.Second):
		t.Fatal("no action arrived")
		return nil
	}
}

// getTestRedisClient returns a Redis client for testing using testcontainers.
func getTestRedisClient(t *testing.T) redis.UniversalClient {
	return testutil.GetTestRedisClient(t)
}

// An instance runs its own actions itself, so it ignores its own messages.
func TestRedisBroadcaster_LocalOptimization(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() { _ = client.Close() }()
	own, other := newTestBroadcaster(t, client), newTestBroadcaster(t, client)
	group := listen(t, own, "g1")
	user := make(chan string, 2)
	if err := own.RegisterServerActionHandler(func(msg *ServerActionMessage) error {
		if msg == nil {
			return errTestHandlerNilMsg
		}
		user <- msg.Action
		return nil
	}); err != nil {
		t.Fatalf("RegisterServerActionHandler failed: %v", err)
	}
	if err := own.SubscribeToServerAction("u1"); err != nil {
		t.Fatalf("SubscribeToServerAction failed: %v", err)
	}

	for _, sender := range []struct {
		b      *RedisBroadcaster
		action string
	}{{own, "own"}, {other, "other"}} {
		if err := sender.b.PublishServerAction("u1", sender.action, nil); err != nil {
			t.Fatalf("PublishServerAction failed: %v", err)
		}
		publish(t, sender.b, "g1", sender.action)
	}
	// The last message has arrived, so the ones before it have too.
	if msg := receive(t, group); msg.Action != "other" {
		t.Errorf("the instance got its own group action %q", msg.Action)
	}
	if action := <-user; action != "other" {
		t.Errorf("the instance got its own user action %q", action)
	}
}

func TestRedisBroadcaster_MultipleSubscribers(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() { _ = client.Close() }()
	first := listen(t, newTestBroadcaster(t, client), "g1")
	second := listen(t, newTestBroadcaster(t, client), "g1")

	publish(t, newTestBroadcaster(t, client), "g1", "tick")
	receive(t, first)
	receive(t, second)
}

func TestRedisBroadcaster_Start(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() { _ = client.Close() }()

	b := newTestBroadcaster(t, client)
	if err := b.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if err := b.Start(); err == nil {
		t.Error("a second Start gave no error")
	}

	closed := NewRedisBroadcaster(client)
	_ = closed.Close()
	if err := closed.Start(); err == nil {
		t.Error("Start after Close gave no error")
	}

	// An app can try again after an error.
	gone := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", DialTimeout: 100 * time.Millisecond, MaxRetries: -1})
	defer func() { _ = gone.Close() }()
	late := newTestBroadcaster(t, gone)
	for range 2 {
		if err := late.Start(); err == nil || strings.Contains(err.Error(), "already") {
			t.Errorf("Start without a Redis gave %v", err)
		}
	}

	// A ring panics without a channel. One with two servers does not work.
	ring := redis.NewRing(&redis.RingOptions{Addrs: map[string]string{"one": client.(*redis.Client).Options().Addr}})
	defer func() { _ = ring.Close() }()
	got := listen(t, newTestBroadcaster(t, ring), "g1")
	publish(t, b, "g1", "tick")
	receive(t, got)
}

// Close stops a Start that waits for a Redis that accepts the connection and
// then gives no answer.
func TestRedisBroadcaster_CloseStopsStart(t *testing.T) {
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	waits := make(chan struct{})
	go func() {
		conn, err := server.Accept()
		if err != nil {
			return
		}
		for lines := bufio.NewScanner(conn); lines.Scan(); {
			switch strings.ToLower(lines.Text()) {
			case "hello", "client":
				_, _ = conn.Write([]byte("-ERR unknown command\r\n"))
			case "subscribe":
				close(waits)
			}
		}
	}()

	client := redis.NewClient(&redis.Options{Addr: server.Addr().String(), DisableIdentity: true})
	defer func() { _ = client.Close() }()
	b := NewRedisBroadcaster(client)
	started := make(chan error, 1)
	go func() { started <- b.Start() }()
	select {
	case <-waits:
	case err := <-started:
		t.Fatalf("Start did not wait: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Errorf("Close failed: %v", err)
	}
	select {
	case err := <-started:
		if err == nil {
			t.Error("Start gave no error after Close")
		}
	case <-time.After(5 * time.Second):
		t.Error("Start still waits after Close")
	}
}

func TestRedisBroadcaster_Close(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)

	// Subscribe synchronously before closing.
	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Close broadcaster
	if err := broadcaster.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Try to publish after close (should fail)
	err := broadcaster.PublishGroupAction("g1", "tick", nil)
	if err == nil {
		t.Error("Expected error when publishing after close")
	}
}

func TestRedisBroadcaster_EmptyGroupID(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	err := broadcaster.PublishGroupAction("", "tick", nil)
	if err == nil {
		t.Error("Expected error for empty groupID")
	}
}

func TestRedisBroadcaster_EmptyUserID(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	err := broadcaster.PublishServerAction("", "tick", nil)
	if err == nil {
		t.Error("Expected error for empty userID")
	}
}

func TestRedisBroadcaster_ReconnectPreservesDynamicSubscriptions(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	publisher := NewRedisBroadcaster(client)
	defer func() {
		if err := publisher.Close(); err != nil {
			t.Errorf("Failed to close publisher: %v", err)
		}
	}()

	subscriber := NewRedisBroadcaster(client, WithReconnectDelay(10*time.Millisecond))
	defer func() {
		if err := subscriber.Close(); err != nil {
			t.Errorf("Failed to close subscriber: %v", err)
		}
	}()

	var mu sync.Mutex
	var serverActionMsgs []*ServerActionMessage

	if err := subscriber.RegisterServerActionHandler(func(msg *ServerActionMessage) error {
		mu.Lock()
		serverActionMsgs = append(serverActionMsgs, msg)
		mu.Unlock()
		return nil
	}); err != nil {
		t.Fatalf("RegisterServerActionHandler failed: %v", err)
	}

	// Subscribe to dynamic channels before reconnect (all synchronous).
	groupActions := listen(t, subscriber, "g1")
	if err := subscriber.SubscribeToServerAction("u1"); err != nil {
		t.Fatalf("SubscribeToServerAction failed: %v", err)
	}

	// Force a reconnect by closing the internal pubsub. Capture the pre-close
	// pubsub pointer so we can poll for it being swapped — checking only
	// "pubsub != nil" would race with the test (b.pubsub still references the
	// dead connection until reconnect() reassigns it).
	subscriber.mu.Lock()
	oldPubsub := subscriber.pubsub
	if subscriber.pubsub != nil {
		_ = subscriber.pubsub.Close()
	}
	subscriber.mu.Unlock()

	// Poll for reconnect completion: b.pubsub has been swapped to a new
	// connection AND the reconnecting flag has cleared.
	if !waitFor(func() bool {
		subscriber.mu.RLock()
		defer subscriber.mu.RUnlock()
		return subscriber.pubsub != nil && subscriber.pubsub != oldPubsub && !subscriber.reconnecting
	}) {
		t.Fatalf("reconnect did not complete within %v", waitForTimeout)
	}

	// Publish to all channel types after reconnect
	publish(t, publisher, "g1", "tick")
	if err := publisher.PublishServerAction("u1", "tick", nil); err != nil {
		t.Fatalf("PublishServerAction failed: %v", err)
	}

	if msg := receive(t, groupActions); msg.GroupID != "g1" {
		t.Errorf("an action of group %q arrived, want g1", msg.GroupID)
	}
	waitFor(func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(serverActionMsgs) >= 1
	})

	mu.Lock()
	defer mu.Unlock()

	if len(serverActionMsgs) != 1 {
		t.Fatalf("Expected 1 server action message, got %d", len(serverActionMsgs))
	}
	if serverActionMsgs[0].Action != "tick" {
		t.Errorf("Expected action='tick', got '%s'", serverActionMsgs[0].Action)
	}
}

func TestRedisBroadcaster_SubscribeDedup(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// First subscription should succeed
	if err := broadcaster.SubscribeToGroupAction("g1"); err != nil {
		t.Fatalf("First SubscribeToGroupAction failed: %v", err)
	}

	// Second subscription to same group should be a no-op (dedup)
	if err := broadcaster.SubscribeToGroupAction("g1"); err != nil {
		t.Fatalf("Second SubscribeToGroupAction failed: %v", err)
	}

	// Different group should succeed
	if err := broadcaster.SubscribeToGroupAction("g2"); err != nil {
		t.Fatalf("SubscribeToGroupAction for g2 failed: %v", err)
	}

	// Verify subscribedChannels has exactly 2 group entries
	broadcaster.mu.RLock()
	count := len(broadcaster.subscribedChannels)
	broadcaster.mu.RUnlock()

	if count != 2 {
		t.Errorf("Expected 2 entries in subscribedChannels, got %d", count)
	}

	// Same dedup for user channels
	if err := broadcaster.SubscribeToServerAction("u1"); err != nil {
		t.Fatalf("First SubscribeToServerAction failed: %v", err)
	}
	if err := broadcaster.SubscribeToServerAction("u1"); err != nil {
		t.Fatalf("Second SubscribeToServerAction failed: %v", err)
	}

	broadcaster.mu.RLock()
	count = len(broadcaster.subscribedChannels)
	broadcaster.mu.RUnlock()

	// 2 groups + 1 user = 3
	if count != 3 {
		t.Errorf("Expected 3 entries in subscribedChannels, got %d", count)
	}
}

func TestRedisBroadcaster_CrossInstanceGroupAction(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() { _ = client.Close() }()
	got := listen(t, newTestBroadcaster(t, client), "tenant-42")

	sender := newTestBroadcaster(t, client)
	publish(t, sender, "tenant-42", "tick")
	msg := receive(t, got)
	if msg.Type != "group_action" || msg.GroupID != "tenant-42" || msg.Action != "tick" || msg.Data["k"] != "v" {
		t.Errorf("the action is %+v", msg)
	}
	if msg.InstanceID != sender.instanceID || msg.Seq != 1 {
		t.Errorf("the action comes from %q with number %d, want %q with number 1", msg.InstanceID, msg.Seq, sender.instanceID)
	}
}

func TestRedisBroadcaster_UnsubscribedGroupNotReceived(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() { _ = client.Close() }()
	got := listen(t, newTestBroadcaster(t, client), "group-A")

	// Redis keeps the sequence, so the action of group-B would arrive first.
	sender := newTestBroadcaster(t, client)
	publish(t, sender, "group-B", "tick")
	publish(t, sender, "group-A", "tick")
	if msg := receive(t, got); msg.GroupID != "group-A" {
		t.Errorf("an action of %q arrived", msg.GroupID)
	}
}

func TestSubscribeTo_RetrySucceedsAfterTransientFailure(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Save the real pubsub, then nil it out to simulate transient failure
	broadcaster.mu.Lock()
	realPubSub := broadcaster.pubsub
	broadcaster.pubsub = nil
	broadcaster.mu.Unlock()

	// Restore immediately in a goroutine — the first trySubscribe attempt sees nil
	// and fails, then this goroutine restores pubsub before the 100ms retry delay elapses
	restored := make(chan struct{})
	go func() {
		broadcaster.mu.Lock()
		broadcaster.pubsub = realPubSub
		broadcaster.mu.Unlock()
		close(restored)
	}()
	defer func() { <-restored }()

	err := broadcaster.subscribeTo("test:retry-channel", "test", subExact)
	if err != nil {
		t.Fatalf("subscribeTo should have succeeded on retry, got: %v", err)
	}

	broadcaster.mu.RLock()
	_, subscribed := broadcaster.subscribedChannels["test:retry-channel"]
	broadcaster.mu.RUnlock()
	if !subscribed {
		t.Fatal("channel should be tracked in subscribedChannels after successful retry")
	}
}

func TestSubscribeTo_ExhaustsRetriesWhenPubSubNil(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	// Don't call Start — pubsub stays nil, all 3 attempts should fail
	err := broadcaster.subscribeTo("test:fail-channel", "test", subExact)
	if err == nil {
		t.Fatal("subscribeTo should fail when pubsub is permanently nil")
	}

	if !strings.Contains(err.Error(), "attempts") {
		t.Fatalf("error should mention exhausted attempts, got: %v", err)
	}
}

func TestSubscribeTo_RespectsContextCancellation(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	// Cancel context immediately so the retry wait exits early
	broadcaster.cancel()

	start := time.Now()
	err := broadcaster.subscribeTo("test:cancel-channel", "test", subExact)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("subscribeTo should fail when context is cancelled")
	}

	if !strings.Contains(err.Error(), "context cancelled") {
		t.Fatalf("error should mention context cancellation, got: %v", err)
	}

	// Should exit quickly — not wait for all retry delays
	if elapsed > 500*time.Millisecond {
		t.Fatalf("context cancellation should short-circuit retries, took %v", elapsed)
	}
}

func TestSubscribeTo_DeduplicatesAlreadySubscribed(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	channel := "test:dedup-channel"
	if err := broadcaster.subscribeTo(channel, "test", subExact); err != nil {
		t.Fatalf("first subscribeTo failed: %v", err)
	}

	// Second call should succeed immediately (dedup)
	if err := broadcaster.subscribeTo(channel, "test", subExact); err != nil {
		t.Fatalf("duplicate subscribeTo should succeed (dedup), got: %v", err)
	}
}

// TestSubscribeTo_DoesNotBlockConcurrentOperations verifies the fix for #215:
// subscribeTo() must NOT hold b.mu across the Redis SUBSCRIBE network call,
// so a slow Subscribe on one channel must not block concurrent publish or
// subscribe operations. The test uses subscribeHook to make one Subscribe
// pause inside trySubscribe, then asserts the racing Publish and the racing
// SubscribeToGroupAction on a different channel both complete quickly.
func TestSubscribeTo_DoesNotBlockConcurrentOperations(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Inject a hook that holds inside trySubscribe (after lock release, before
	// the Redis network call) until we explicitly release it.
	release := make(chan struct{})
	hookEntered := make(chan struct{})
	var hookOnce sync.Once
	prevHook := setSubscribeHook(func() {
		// trySubscribe can run concurrently from reconnect()'s channel
		// replay on the processMessages loop and the test's explicit
		// goroutine, so the close must be exactly-once (a select/default
		// guard is not atomic across goroutines).
		hookOnce.Do(func() { close(hookEntered) })
		<-release
	})
	defer setSubscribeHook(prevHook)

	// Start the slow subscribe in a goroutine.
	slowDone := make(chan error, 1)
	go func() {
		slowDone <- broadcaster.SubscribeToGroupAction("slow-group")
	}()

	// Wait for the slow subscribe to enter the hook (i.e. it has released
	// the lock and is sitting in the network-call window).
	select {
	case <-hookEntered:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("slow Subscribe never reached the hook")
	}

	// Concurrent Publish must NOT block on the held-during-Subscribe lock.
	// With the bug, this would block until the slow Subscribe completes.
	pubDone := make(chan error, 1)
	go func() {
		pubDone <- broadcaster.PublishGroupAction("g1", "tick", nil)
	}()

	select {
	case err := <-pubDone:
		if err != nil {
			t.Fatalf("PublishGroupAction failed: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("PublishGroupAction blocked while a peer SubscribeToGroupAction was in flight (#215 regression)")
	}

	// Concurrent SubscribeToGroupAction on a *different* channel must also not block.
	// Note: this call still goes through the same hook (the fix preserves
	// Subscribe-on-different-channel as concurrent at the b.mu level — the hook
	// stalls in the network-call window, not under the lock — so we expect
	// this goroutine to also reach hookEntered without contending on b.mu).
	// We verify the lock-side property by having a fast operation that only
	// touches b.mu (PublishGroupAction above) succeed; that's the load-bearing assertion.

	// Release the held subscribe and let it complete.
	close(release)

	select {
	case err := <-slowDone:
		if err != nil {
			t.Fatalf("SubscribeToGroupAction failed after release: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("slow SubscribeToGroupAction did not complete after release")
	}
}

// TestReconnect_DoesNotBlockConcurrentPublish verifies the fix for #215 on
// the reconnect() path: the lock must be released across the reconnect-delay
// sleep and the Redis SUBSCRIBE/Receive calls. With the bug, a 1s default
// reconnectDelay stalled all publishes for the full second.
//
// Synchronization uses reconnectHook (signalled when reconnect() has released
// its initial lock and is about to enter the sleep window) rather than
// time-based sleep, so the test is deterministic on slow CI runners.
func TestReconnect_DoesNotBlockConcurrentPublish(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	// Use a long reconnect delay to make the bug observable. With the fix,
	// publish during the sleep window completes in milliseconds.
	broadcaster := NewRedisBroadcaster(client, WithReconnectDelay(800*time.Millisecond))
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Hook fires after reconnect() has released its initial lock and is about
	// to enter the sleep window. Use it to deterministically time the publish
	// rather than guessing with time.Sleep.
	hookEntered := make(chan struct{})
	var hookOnce sync.Once
	prevHook := setReconnectHook(func() {
		// reconnect() can run concurrently from the processMessages loop and
		// the test's explicit goroutine, so the close must be exactly-once
		// (a select/default guard is not atomic across goroutines).
		hookOnce.Do(func() { close(hookEntered) })
	})
	defer setReconnectHook(prevHook)

	// Trigger a reconnect from a goroutine.
	reconnectDone := make(chan error, 1)
	go func() {
		reconnectDone <- broadcaster.reconnect()
	}()

	// Wait for reconnect() to enter the no-lock sleep window.
	select {
	case <-hookEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("reconnect never reached the hook (lock-release phase did not run)")
	}

	// Publish must not block on the lock while reconnect() is sleeping.
	start := time.Now()
	if err := broadcaster.PublishGroupAction("g1", "tick", nil); err != nil {
		t.Fatalf("PublishGroupAction failed during reconnect: %v", err)
	}
	elapsed := time.Since(start)

	if elapsed > 200*time.Millisecond {
		t.Fatalf("PublishGroupAction blocked for %v during reconnect sleep (#215 regression — should be <200ms)", elapsed)
	}

	// reconnect() must still complete successfully.
	select {
	case err := <-reconnectDone:
		if err != nil {
			t.Fatalf("reconnect failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reconnect did not complete")
	}
}

// TestReconnect_InterruptibleByContextCancel verifies that Close() (which
// cancels the broadcaster context) short-circuits a long reconnectDelay
// rather than blocking for the full delay.
//
// Uses reconnectHook to deterministically signal that reconnect() has entered
// its sleep window, then calls Close() (preferred over the bare cancel() so
// b.closed is set, matching production semantics).
func TestReconnect_InterruptibleByContextCancel(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client, WithReconnectDelay(5*time.Second))

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	hookEntered := make(chan struct{})
	var hookOnce sync.Once
	prevHook := setReconnectHook(func() {
		// reconnect() can run concurrently from the processMessages loop and
		// the test's explicit goroutine, so the close must be exactly-once
		// (a select/default guard is not atomic across goroutines).
		hookOnce.Do(func() { close(hookEntered) })
	})
	defer setReconnectHook(prevHook)

	reconnectDone := make(chan error, 1)
	go func() {
		reconnectDone <- broadcaster.reconnect()
	}()

	// Wait for reconnect to enter its sleep, then trigger Close to cancel
	// the context. Close() also sets b.closed = true (matches production
	// semantics; using the bare cancel() left b.closed = false).
	select {
	case <-hookEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("reconnect never reached the hook")
	}
	closeDone := make(chan error, 1)
	go func() {
		// Best-effort: Close may report an error because the racing reconnect
		// can tear down the pubsub from underneath it. The interrupt itself
		// is the load-bearing assertion below.
		closeDone <- broadcaster.Close()
	}()

	select {
	case <-reconnectDone:
		// Expected: reconnect returns promptly when ctx is cancelled.
	case <-time.After(1 * time.Second):
		t.Fatal("reconnect did not honor context cancellation; would have slept 5s")
	}

	// Drain Close to avoid leaking the goroutine.
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Close() did not return")
	}
}

// TestSubscribeTo_SucceedsDuringReconnectWindow verifies the fix for the
// follow-up issue surfaced in PR #389 review: with b.pubsub == nil during
// reconnect, a concurrent SubscribeToGroupAction must not fail-fast inside its
// 3×100ms retry budget. The extended retry window (bounded by reconnectDelay)
// keeps retrying until reconnect installs the new pubsub, then succeeds.
func TestSubscribeTo_SucceedsDuringReconnectWindow(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	// 600ms > 200ms naive retry budget; with the fix, subscribeTo waits for
	// the reconnect window before giving up.
	broadcaster := NewRedisBroadcaster(client, WithReconnectDelay(600*time.Millisecond))
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	hookEntered := make(chan struct{})
	var hookOnce sync.Once
	prevHook := setReconnectHook(func() {
		// reconnect() can run concurrently from the processMessages loop and
		// the test's explicit goroutine, so the close must be exactly-once
		// (a select/default guard is not atomic across goroutines).
		hookOnce.Do(func() { close(hookEntered) })
	})
	defer setReconnectHook(prevHook)

	// Start reconnect; pubsub is nilled inside the lock then released before
	// the hook fires.
	reconnectDone := make(chan error, 1)
	go func() {
		reconnectDone <- broadcaster.reconnect()
	}()

	// Wait until reconnect is in its sleep window — this is the worst case
	// for SubscribeToGroupAction because pubsub is observably nil for the full
	// reconnectDelay.
	select {
	case <-hookEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("reconnect never reached the hook")
	}

	// SubscribeToGroupAction MUST succeed even though it lands during the
	// pubsub-is-nil window. With the bug (3×100ms fail-fast), this would
	// return "not started" well before reconnect installs the new pubsub.
	subDone := make(chan error, 1)
	go func() {
		subDone <- broadcaster.SubscribeToGroupAction("late-subscribe-group")
	}()

	select {
	case err := <-subDone:
		if err != nil {
			t.Fatalf("SubscribeToGroupAction failed during reconnect window: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SubscribeToGroupAction did not complete within reconnect window")
	}

	// reconnect must complete successfully too.
	select {
	case err := <-reconnectDone:
		if err != nil {
			t.Fatalf("reconnect failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reconnect did not complete")
	}
}

// TestRedisBroadcaster_SubscribeRefcount_Increments verifies that repeated
// SubscribeTo calls for the same channel bump a per-channel refcount rather
// than silently deduplicating. Without refcounting, the first connection to
// disconnect would tear down the shared subscription for everyone (#214).
func TestRedisBroadcaster_SubscribeRefcount_Increments(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	for i := 0; i < 3; i++ {
		if err := broadcaster.SubscribeToGroupAction("g1"); err != nil {
			t.Fatalf("SubscribeToGroupAction attempt %d failed: %v", i+1, err)
		}
	}

	broadcaster.mu.RLock()
	count := broadcaster.subscribedChannels[channelGroupAction+"g1"]
	broadcaster.mu.RUnlock()
	if count != 3 {
		t.Errorf("Expected refcount=3 after 3 SubscribeToGroupAction calls, got %d", count)
	}
}

// TestRedisBroadcaster_SubscribeRefcount_DecrementsKeepsEntry verifies that
// the channel stays in subscribedChannels (and the underlying Redis SUBSCRIBE
// stays live) until the refcount drops to zero.
func TestRedisBroadcaster_SubscribeRefcount_DecrementsKeepsEntry(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	if err := broadcaster.SubscribeToGroupAction("g1"); err != nil {
		t.Fatalf("first SubscribeToGroupAction failed: %v", err)
	}
	if err := broadcaster.SubscribeToGroupAction("g1"); err != nil {
		t.Fatalf("second SubscribeToGroupAction failed: %v", err)
	}

	if err := broadcaster.UnsubscribeFromGroupAction("g1"); err != nil {
		t.Fatalf("UnsubscribeFromGroupAction failed: %v", err)
	}

	broadcaster.mu.RLock()
	count, present := broadcaster.subscribedChannels[channelGroupAction+"g1"]
	broadcaster.mu.RUnlock()
	if !present {
		t.Fatal("channel should still be tracked after partial unsubscribe (refcount > 0)")
	}
	if count != 1 {
		t.Errorf("Expected refcount=1 after 2 subscribes + 1 unsubscribe, got %d", count)
	}
}

// TestRedisBroadcaster_SubscribeRefcount_ZeroRemovesEntry verifies the 1→0
// transition: the entry is removed from subscribedChannels and a Redis
// UNSUBSCRIBE is issued so the broadcaster no longer pays for traffic on
// that channel.
func TestRedisBroadcaster_SubscribeRefcount_ZeroRemovesEntry(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	if err := broadcaster.SubscribeToGroupAction("g-removable"); err != nil {
		t.Fatalf("SubscribeToGroupAction failed: %v", err)
	}
	if err := broadcaster.SubscribeToGroupAction("g-removable"); err != nil {
		t.Fatalf("second SubscribeToGroupAction failed: %v", err)
	}

	if err := broadcaster.UnsubscribeFromGroupAction("g-removable"); err != nil {
		t.Fatalf("first UnsubscribeFromGroupAction failed: %v", err)
	}
	if err := broadcaster.UnsubscribeFromGroupAction("g-removable"); err != nil {
		t.Fatalf("second UnsubscribeFromGroupAction failed: %v", err)
	}

	broadcaster.mu.RLock()
	_, present := broadcaster.subscribedChannels[channelGroupAction+"g-removable"]
	broadcaster.mu.RUnlock()
	if present {
		t.Fatal("channel should be removed from subscribedChannels after refcount reaches 0")
	}

	// A subsequent SubscribeToGroupAction on the same channel must succeed and
	// re-establish a refcount of 1 (i.e. trigger a fresh SUBSCRIBE rather
	// than piggybacking on a stale entry).
	if err := broadcaster.SubscribeToGroupAction("g-removable"); err != nil {
		t.Fatalf("re-SubscribeToGroupAction after teardown failed: %v", err)
	}
	broadcaster.mu.RLock()
	count := broadcaster.subscribedChannels[channelGroupAction+"g-removable"]
	broadcaster.mu.RUnlock()
	if count != 1 {
		t.Errorf("Expected fresh refcount=1 after re-subscribe, got %d", count)
	}
}

// TestRedisBroadcaster_UnsubscribeOnNeverSubscribed verifies that calling
// Unsubscribe* on a channel that was never subscribed is a benign no-op.
// Disconnect-time cleanup in the WebSocket handler relies on this so that
// partial-failure setup paths (Subscribe returned error) don't underflow the
// refcount when the deferred unsubscribe still fires.
func TestRedisBroadcaster_UnsubscribeOnNeverSubscribed(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.UnsubscribeFromServerAction("never-subscribed-user"); err != nil {
		t.Errorf("UnsubscribeFromServerAction on unknown channel should be a no-op, got: %v", err)
	}
	if err := broadcaster.UnsubscribeFromGroupAction("never-subscribed"); err != nil {
		t.Errorf("UnsubscribeFromGroupAction on unknown channel should be a no-op, got: %v", err)
	}
}

// TestRedisBroadcaster_UnsubscribeAllScopes verifies that Unsubscribe*
// methods work for both channel scopes (server action and group action).
func TestRedisBroadcaster_UnsubscribeAllScopes(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	broadcaster := NewRedisBroadcaster(client)
	defer func() {
		if err := broadcaster.Close(); err != nil {
			t.Errorf("Failed to close broadcaster: %v", err)
		}
	}()

	if err := broadcaster.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	if err := broadcaster.SubscribeToServerAction("u-all"); err != nil {
		t.Fatalf("SubscribeToServerAction failed: %v", err)
	}
	if err := broadcaster.SubscribeToGroupAction("g-all"); err != nil {
		t.Fatalf("SubscribeToGroupAction failed: %v", err)
	}

	broadcaster.mu.RLock()
	if len(broadcaster.subscribedChannels) != 2 {
		broadcaster.mu.RUnlock()
		t.Fatalf("Expected 2 tracked channels, got %d", len(broadcaster.subscribedChannels))
	}
	broadcaster.mu.RUnlock()

	if err := broadcaster.UnsubscribeFromServerAction("u-all"); err != nil {
		t.Fatalf("UnsubscribeFromServerAction failed: %v", err)
	}
	if err := broadcaster.UnsubscribeFromGroupAction("g-all"); err != nil {
		t.Fatalf("UnsubscribeFromGroupAction failed: %v", err)
	}

	broadcaster.mu.RLock()
	remaining := len(broadcaster.subscribedChannels)
	broadcaster.mu.RUnlock()
	if remaining != 0 {
		t.Errorf("Expected 0 tracked channels after unsubscribing all, got %d", remaining)
	}
}

// TestRedisBroadcaster_RefcountSurvivesUnsubscribeUntilZero is the integration
// scenario for #214: two "connections" share a group channel; one disconnects
// (1 unsubscribe), and the channel must remain live for the other; only the
// final disconnect tears it down.
func TestRedisBroadcaster_RefcountSurvivesUnsubscribeUntilZero(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	publisher := NewRedisBroadcaster(client)
	defer func() {
		if err := publisher.Close(); err != nil {
			t.Errorf("Failed to close publisher: %v", err)
		}
	}()

	subscriber := NewRedisBroadcaster(client)
	defer func() {
		if err := subscriber.Close(); err != nil {
			t.Errorf("Failed to close subscriber: %v", err)
		}
	}()

	// Two "connections" subscribe to the same group. Only the first one sends a
	// SUBSCRIBE to Redis, the second one only adds to the count.
	got := listen(t, subscriber, "shared")
	if err := subscriber.SubscribeToGroupAction("shared"); err != nil {
		t.Fatalf("second SubscribeToGroupAction failed: %v", err)
	}

	// The first one disconnects, and actions must still arrive.
	if err := subscriber.UnsubscribeFromGroupAction("shared"); err != nil {
		t.Fatalf("first UnsubscribeFromGroupAction failed: %v", err)
	}
	publish(t, publisher, "shared", "tick")
	receive(t, got)

	// Second disconnect: refcount → 0, channel torn down.
	if err := subscriber.UnsubscribeFromGroupAction("shared"); err != nil {
		t.Fatalf("second UnsubscribeFromGroupAction failed: %v", err)
	}

	subscriber.mu.RLock()
	_, present := subscriber.subscribedChannels[channelGroupAction+"shared"]
	subscriber.mu.RUnlock()
	if present {
		t.Fatal("channel must be removed from subscribedChannels after final unsubscribe")
	}
}

// TestRedisBroadcaster_ReconnectPreservesPatternSubscriptions is the Phase 3
// twin of TestRedisBroadcaster_ReconnectPreservesDynamicSubscriptions: it pins
// the seam this phase built — subscribedPatterns is replayed via PSubscribe on
// the SAME new *redis.PubSub in reconnect(), so a wildcard subscription
// survives a Redis reconnection and a later concrete publish from another
// instance still pattern-matches it.
func TestRedisBroadcaster_ReconnectPreservesPatternSubscriptions(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	publisher := NewRedisBroadcaster(client)
	defer func() {
		if err := publisher.Close(); err != nil {
			t.Errorf("Failed to close publisher: %v", err)
		}
	}()

	subscriber := NewRedisBroadcaster(client, WithReconnectDelay(10*time.Millisecond))
	defer func() {
		if err := subscriber.Close(); err != nil {
			t.Errorf("Failed to close subscriber: %v", err)
		}
	}()

	var mu sync.Mutex
	var topicMsgs []*GroupActionMessage
	if err := subscriber.RegisterTopicActionHandler(func(msg *GroupActionMessage) error {
		mu.Lock()
		topicMsgs = append(topicMsgs, msg)
		mu.Unlock()
		return nil
	}); err != nil {
		t.Fatalf("RegisterTopicActionHandler failed: %v", err)
	}
	// Start() starts the processMessages pump and creates b.pubsub.
	if err := subscriber.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	// The wildcard subscription under test (PSUBSCRIBE livetemplate:topic:room/*).
	if err := subscriber.SubscribeToTopicPattern("room/*"); err != nil {
		t.Fatalf("SubscribeToTopicPattern failed: %v", err)
	}

	// Force a reconnect by closing the internal pubsub; poll for the swap.
	subscriber.mu.Lock()
	oldPubsub := subscriber.pubsub
	if subscriber.pubsub != nil {
		_ = subscriber.pubsub.Close()
	}
	subscriber.mu.Unlock()

	if !waitFor(func() bool {
		subscriber.mu.RLock()
		defer subscriber.mu.RUnlock()
		return subscriber.pubsub != nil && subscriber.pubsub != oldPubsub && !subscriber.reconnecting
	}) {
		t.Fatalf("reconnect did not complete within %v", waitForTimeout)
	}

	// A concrete publish from the other instance must still reach the wildcard
	// subscriber AFTER reconnect — only true if subscribedPatterns was replayed
	// via PSubscribe on the new PubSub. Retry: the publish can race the
	// post-reconnect PSUBSCRIBE registration.
	if !waitFor(func() bool {
		if err := publisher.PublishToTopic("room/42", "Reload", map[string]interface{}{"k": "v"}); err != nil {
			t.Fatalf("PublishToTopic failed: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		return len(topicMsgs) >= 1
	}) {
		t.Fatalf("wildcard subscription not replayed after reconnect: no topic message received within %v", waitForTimeout)
	}

	mu.Lock()
	defer mu.Unlock()
	if topicMsgs[0].Topic != "room/42" {
		t.Fatalf("expected Topic=room/42 (concrete published over the replayed room/* PSUBSCRIBE), got %q", topicMsgs[0].Topic)
	}
}

// TestSubscribeTo_ReturnsOnlyOnceRedisHasTheSubscription: a message published
// from another connection right after a dynamic subscribe returns must arrive.
// Each name is new, so every subscribe is a real SUBSCRIBE or PSUBSCRIBE.
func TestSubscribeTo_ReturnsOnlyOnceRedisHasTheSubscription(t *testing.T) {
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()
	publisher := NewRedisBroadcaster(client)
	defer func() { _ = publisher.Close() }()
	subscriber := NewRedisBroadcaster(client)
	defer func() { _ = subscriber.Close() }()

	var mu sync.Mutex
	got := map[string]bool{}
	record := func(key string) {
		mu.Lock()
		got[key] = true
		mu.Unlock()
	}
	if err := subscriber.RegisterServerActionHandler(func(msg *ServerActionMessage) error {
		record("user:" + msg.UserID)
		return nil
	}); err != nil {
		t.Fatalf("RegisterServerActionHandler failed: %v", err)
	}
	if err := subscriber.RegisterTopicActionHandler(func(msg *GroupActionMessage) error {
		record("topic:" + msg.Topic)
		return nil
	}); err != nil {
		t.Fatalf("RegisterTopicActionHandler failed: %v", err)
	}
	if err := subscriber.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	const n = 100
	var want []string
	for i := 0; i < n; i++ {
		user := fmt.Sprintf("early-user-%d", i)
		if err := subscriber.SubscribeToServerAction(user); err != nil {
			t.Fatalf("SubscribeToServerAction(%s) failed: %v", user, err)
		}
		if err := publisher.PublishServerAction(user, "ping", nil); err != nil {
			t.Fatalf("PublishServerAction(%s) failed: %v", user, err)
		}
		want = append(want, "user:"+user)

		if err := subscriber.SubscribeToTopicPattern(fmt.Sprintf("early-%d/*", i)); err != nil {
			t.Fatalf("SubscribeToTopicPattern(%d) failed: %v", i, err)
		}
		topic := fmt.Sprintf("early-%d/room", i)
		if err := publisher.PublishToTopic(topic, "ping", nil); err != nil {
			t.Fatalf("PublishToTopic(%s) failed: %v", topic, err)
		}
		want = append(want, "topic:"+topic)
	}

	var missing []string
	waitFor(func() bool {
		mu.Lock()
		defer mu.Unlock()
		missing = missing[:0]
		for _, k := range want {
			if !got[k] {
				missing = append(missing, k)
			}
		}
		return len(missing) == 0
	})
	if len(missing) > 0 {
		t.Fatalf("%d of %d messages published right after their subscribe were lost, e.g. %v", len(missing), len(want), missing[:min(5, len(missing))])
	}
}

// newUnpumpedBroadcaster returns a connected broadcaster whose pump does not
// run, so no subscribe is ever confirmed. Start the pump with startPump.
func newUnpumpedBroadcaster(t *testing.T) *RedisBroadcaster {
	t.Helper()
	client := getTestRedisClient(t)
	b := NewRedisBroadcaster(client, WithReconnectDelay(10*time.Millisecond))
	t.Cleanup(func() { _ = b.Close() })
	ps, err := b.open()
	if err != nil {
		t.Fatalf("open failed: %v", err)
	}
	b.pubsub = ps
	return b
}

func startPump(b *RedisBroadcaster) {
	b.wg.Add(1)
	go b.processMessages(b.pubsub.ChannelWithSubscriptions())
}

func confirmWaiterCount(b *RedisBroadcaster, kind subKind, channel string) int {
	b.confirmMu.Lock()
	defer b.confirmMu.Unlock()
	return len(b.confirmWaiters[confirmKey(kind, channel)])
}

// TestReconnect_WakesSubscribesWaitingForConfirmation: the confirmation of a
// subscribe sent on the old connection never comes once reconnect() closes
// it, so the caller must move to the new connection at once, not after
// subscribeConfirmTimeout (#613).
func TestReconnect_WakesSubscribesWaitingForConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		kind      subKind
		channel   string
		subscribe func(*RedisBroadcaster) error
	}{
		{"exact", subExact, channelTopic + "room/1", func(b *RedisBroadcaster) error { return b.SubscribeToTopicChannel("room/1") }},
		{"pattern", subPattern, channelTopic + "room/*", func(b *RedisBroadcaster) error { return b.SubscribeToTopicPattern("room/*") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newUnpumpedBroadcaster(t)
			got := make(chan string, 1)
			if err := b.RegisterTopicActionHandler(func(msg *GroupActionMessage) error {
				got <- msg.Topic
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)
			go func() { done <- tc.subscribe(b) }()
			if !waitFor(func() bool { return confirmWaiterCount(b, tc.kind, tc.channel) == 1 }) {
				t.Fatal("the subscribe never waited for its confirmation")
			}

			start := time.Now()
			if err := b.reconnect(); err != nil {
				t.Fatalf("reconnect failed: %v", err)
			}
			startPump(b)
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("subscribe failed: %v", err)
				}
			case <-time.After(2 * subscribeConfirmTimeout):
				t.Fatal("subscribe did not return")
			}
			if waited := time.Since(start); waited >= subscribeConfirmTimeout/2 {
				t.Errorf("subscribe returned %v after the reconnect, want it woken at once", waited)
			}

			b.mu.RLock()
			count := b.refcounts(tc.kind)[tc.channel]
			b.mu.RUnlock()
			if count != 1 {
				t.Errorf("refcount = %d, want 1", count)
			}
			// The new connection carries the subscription.
			publisher := NewRedisBroadcaster(b.client)
			defer func() { _ = publisher.Close() }()
			if err := publisher.PublishToTopic("room/1", "ping", nil); err != nil {
				t.Fatal(err)
			}
			select {
			case topic := <-got:
				if topic != "room/1" {
					t.Errorf("got topic %q, want room/1", topic)
				}
			case <-time.After(waitForTimeout):
				t.Error("a message published after the subscribe returned was lost")
			}
		})
	}
}

// TestSubscribeTo_CountsAnUnconfirmedSubscribe: a subscribe that Redis never
// confirms may still land, so it counts, and the log says so.
func TestSubscribeTo_CountsAnUnconfirmedSubscribe(t *testing.T) {
	b := newUnpumpedBroadcaster(t)
	var logs bytes.Buffer
	// slog.SetDefault also points the log package at the new handler, and
	// setting the old default again does not undo that.
	prev, prevOut, prevFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer func() {
		slog.SetDefault(prev)
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	}()

	if err := b.SubscribeToTopicChannel("room/1"); err != nil {
		t.Fatalf("SubscribeToTopicChannel failed: %v", err)
	}
	channel := channelTopic + "room/1"
	if count := b.subscribedChannels[channel]; count != 1 {
		t.Errorf("refcount = %d, want 1", count)
	}
	if n := confirmWaiterCount(b, subExact, channel); n != 0 {
		t.Errorf("%d waiters left after the timeout", n)
	}
	if !strings.Contains(logs.String(), "No confirmation from Redis for topic channel subscribe") {
		t.Errorf("no warning in the log:\n%s", logs.String())
	}
}

func TestDropConfirm_RemovesTheEntryWithItsLastWaiter(t *testing.T) {
	b := &RedisBroadcaster{confirmWaiters: make(map[string][]chan struct{})}
	first := b.expectConfirm(subExact, "c")
	second := b.expectConfirm(subExact, "c")

	b.dropConfirm(subExact, "c", first)
	if n := confirmWaiterCount(b, subExact, "c"); n != 1 {
		t.Fatalf("%d waiters after one of two left, want 1", n)
	}
	b.dropConfirm(subExact, "c", second)
	if len(b.confirmWaiters) != 0 {
		t.Errorf("confirmWaiters = %v after the last waiter left, want it empty", b.confirmWaiters)
	}
}
