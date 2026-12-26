package session

import (
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestEnqueueDispatch_DeliversToChannel(t *testing.T) {
	conn := &Connection{
		GroupID:      "group-1",
		DispatchChan: make(chan *DispatchRequest, 10),
	}

	conn.EnqueueDispatch(&DispatchRequest{
		Action: "RefreshMessages",
		Data:   map[string]interface{}{"key": "value"},
	})

	select {
	case req := <-conn.DispatchChan:
		if req.Action != "RefreshMessages" {
			t.Errorf("expected action RefreshMessages, got %s", req.Action)
		}
		if req.Data["key"] != "value" {
			t.Errorf("expected data key=value, got %v", req.Data["key"])
		}
	case <-time.After(time.Second):
		t.Fatal("timeout waiting for dispatch request")
	}
}

func TestEnqueueDispatch_DropsWhenFull(t *testing.T) {
	conn := &Connection{
		GroupID:      "group-1",
		DispatchChan: make(chan *DispatchRequest, 1),
	}

	// Fill the channel
	conn.EnqueueDispatch(&DispatchRequest{Action: "First"})

	// This should be dropped (non-blocking)
	conn.EnqueueDispatch(&DispatchRequest{Action: "Second"})

	// Only first should be in the channel
	select {
	case req := <-conn.DispatchChan:
		if req.Action != "First" {
			t.Errorf("expected First, got %s", req.Action)
		}
	default:
		t.Fatal("expected a message in channel")
	}

	// Channel should be empty now
	select {
	case req := <-conn.DispatchChan:
		t.Fatalf("expected empty channel, got %s", req.Action)
	default:
		// expected
	}
}

// mockMetrics is a MetricsRecorder that counts dispatch outcomes for assertion.
type mockMetrics struct {
	dispatchDropped int
	publishSent     int
	connections     int
	groups          int
}

func (m *mockMetrics) ConnectionAdded()   { m.connections++ }
func (m *mockMetrics) ConnectionRemoved() { m.connections-- }
func (m *mockMetrics) GroupCreated()      { m.groups++ }
func (m *mockMetrics) GroupRemoved()      { m.groups-- }

func (m *mockMetrics) WSBufferFull()           {}
func (m *mockMetrics) WSSlowClientClose()      {}
func (m *mockMetrics) WSWriteError()           {}
func (m *mockMetrics) WSAddBufferSize(_ int64) {}
func (m *mockMetrics) WSDispatchDropped()      { m.dispatchDropped++ }
func (m *mockMetrics) PublishSent()            { m.publishSent++ }

func TestEnqueueDispatch_DropIncrementsMetric(t *testing.T) {
	metrics := &mockMetrics{}
	conn := &Connection{
		GroupID:      "group-1",
		DispatchChan: make(chan *DispatchRequest, 1),
		metrics:      metrics,
	}

	// First enqueue fills the buffer; second is dropped and must increment the metric.
	conn.EnqueueDispatch(&DispatchRequest{Action: "First"})
	if got := len(conn.DispatchChan); got != 1 {
		t.Fatalf("precondition: expected buffer full (len 1) before drop, got %d", got)
	}
	conn.EnqueueDispatch(&DispatchRequest{Action: "Second"})

	if metrics.dispatchDropped != 1 {
		t.Errorf("expected WSDispatchDropped to be called once, got %d", metrics.dispatchDropped)
	}
	if metrics.publishSent != 1 {
		t.Errorf("expected PublishSent to be called once (for the delivered first enqueue), got %d", metrics.publishSent)
	}
}

func TestEnqueueDispatch_SuccessIncrementsPublishSent(t *testing.T) {
	metrics := &mockMetrics{}
	conn := &Connection{
		GroupID:      "group-1",
		DispatchChan: make(chan *DispatchRequest, 4),
		metrics:      metrics,
	}

	// Each delivered enqueue represents one peer-fan-out dispatch and must
	// bump PublishSent exactly once.
	conn.EnqueueDispatch(&DispatchRequest{Action: "First"})
	conn.EnqueueDispatch(&DispatchRequest{Action: "Second"})
	conn.EnqueueDispatch(&DispatchRequest{Action: "Third"})

	if metrics.publishSent != 3 {
		t.Errorf("expected PublishSent to be called 3 times, got %d", metrics.publishSent)
	}
	if metrics.dispatchDropped != 0 {
		t.Errorf("expected no drops, got %d", metrics.dispatchDropped)
	}
}

func TestEnqueueDispatch_NilChannelIsNoOp(t *testing.T) {
	conn := &Connection{
		GroupID: "group-1",
		// DispatchChan is nil (not registered)
	}

	// Should not panic
	conn.EnqueueDispatch(&DispatchRequest{Action: "Test"})
}

func TestRegister_InitializesDispatchChan(t *testing.T) {
	registry := NewConnectionRegistry()
	conn := &Connection{
		GroupID: "group-1",
		UserID:  "user-1",
	}

	registry.Register(conn, 10)
	defer registry.Unregister(conn)

	if conn.DispatchChan == nil {
		t.Fatal("DispatchChan should be initialized after Register")
	}

	if cap(conn.DispatchChan) != defaultDispatchBufferSize {
		t.Errorf("DispatchChan capacity should be %d (default), got %d", defaultDispatchBufferSize, cap(conn.DispatchChan))
	}
}

func TestRegistry_ConnectionAndGroupGauges(t *testing.T) {
	metrics := &mockMetrics{}
	registry := NewConnectionRegistry()
	registry.SetMetrics(metrics)

	a1 := &Connection{GroupID: "a"}
	a2 := &Connection{GroupID: "a"}
	b1 := &Connection{GroupID: "b"}
	for _, c := range []*Connection{a1, a2, b1} {
		registry.Register(c, 1)
	}
	if metrics.connections != 3 || metrics.groups != 2 {
		t.Fatalf("after register: connections=%d groups=%d, want 3 and 2", metrics.connections, metrics.groups)
	}

	registry.Unregister(a1)
	if metrics.connections != 2 || metrics.groups != 2 {
		t.Fatalf("group a still has a connection: connections=%d groups=%d, want 2 and 2", metrics.connections, metrics.groups)
	}

	registry.Unregister(a1)
	if metrics.connections != 2 || metrics.groups != 2 {
		t.Fatalf("second unregister must not count: connections=%d groups=%d, want 2 and 2", metrics.connections, metrics.groups)
	}

	registry.Unregister(a2)
	registry.Unregister(b1)
	if metrics.connections != 0 || metrics.groups != 0 {
		t.Fatalf("after unregister: connections=%d groups=%d, want 0 and 0", metrics.connections, metrics.groups)
	}
}

// Calls made while the queue is full merge into one waiter, so a stuck
// connection cannot pile up goroutines or requests.
func TestEnqueueDispatchMerged_OneWaiterPerConnection(t *testing.T) {
	conn := &Connection{DispatchChan: make(chan *DispatchRequest, 1), done: make(chan struct{}), left: make(chan struct{})}
	conn.EnqueueDispatch(&DispatchRequest{Action: "Busy"})

	before := runtime.NumGoroutine()
	for i := 0; i < 100; i++ {
		conn.EnqueueDispatchMerged(&DispatchRequest{Action: "Remount"})
	}
	if extra := runtime.NumGoroutine() - before; extra > 1 {
		t.Fatalf("100 merged calls on a full queue started %d goroutines, want at most 1", extra)
	}

	if got := (<-conn.DispatchChan).Action; got != "Busy" {
		t.Fatalf("first request = %s, want Busy", got)
	}
	select {
	case req := <-conn.DispatchChan:
		if req.Action != "Remount" {
			t.Fatalf("queued %s, want Remount", req.Action)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the waiting remount never reached the queue")
	}
	// The calls made while the waiter waited may add one follow-up, never
	// one per call.
	extra := 0
	for {
		select {
		case <-conn.DispatchChan:
			extra++
			continue
		case <-time.After(100 * time.Millisecond):
		}
		break
	}
	if extra > 1 {
		t.Fatalf("100 merged calls queued %d follow-ups, want at most 1", extra)
	}
}

// Two actions that wait on one full queue each reach it. A sync that merged
// into a waiting remount would run as a remount and never take the stored
// fields.
func TestEnqueueDispatchMerged_ActionsDoNotMerge(t *testing.T) {
	conn := &Connection{DispatchChan: make(chan *DispatchRequest, 1), done: make(chan struct{}), left: make(chan struct{})}
	conn.EnqueueDispatch(&DispatchRequest{Action: "Busy"})
	conn.EnqueueDispatchMerged(&DispatchRequest{Action: "Remount"})
	conn.EnqueueDispatchMerged(&DispatchRequest{Action: "Sync"})

	got := map[string]int{}
	for len(got) < 3 {
		select {
		case req := <-conn.DispatchChan:
			got[req.Action]++
		case <-time.After(2 * time.Second):
			t.Fatalf("queue delivered %v, want Busy, Remount and Sync", got)
		}
	}
}

// A call that lands right after the waiter's request was queued, which the
// event loop may already be running, must still produce a request.
func TestEnqueueDispatchMerged_CallDuringHandOffIsNotLost(t *testing.T) {
	conn := &Connection{DispatchChan: make(chan *DispatchRequest, 1), done: make(chan struct{}), left: make(chan struct{})}
	sent, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	hook := func() { once.Do(func() { sent <- struct{}{}; <-resume }) }
	afterMergeSend.Store(&hook)
	defer afterMergeSend.Store(nil)
	next := func(what string) *DispatchRequest {
		t.Helper()
		select {
		case req := <-conn.DispatchChan:
			return req
		case <-time.After(2 * time.Second):
			t.Fatalf("no request for %s", what)
			return nil
		}
	}

	conn.EnqueueDispatch(&DispatchRequest{Action: "Busy"})
	conn.EnqueueDispatchMerged(&DispatchRequest{Action: "Remount"})
	next("Busy")
	<-sent // the waiter queued its remount and has not yet cleared its state
	next("the waiting remount")
	conn.EnqueueDispatch(&DispatchRequest{Action: "Busy"}) // the page is busy again
	conn.EnqueueDispatchMerged(&DispatchRequest{Action: "Remount"})
	close(resume)

	next("Busy")
	if req := next("the remount after the hand-off"); req.Action != "Remount" {
		t.Fatalf("got %s, want Remount", req.Action)
	}
}
