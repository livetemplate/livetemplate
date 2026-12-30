package session

import (
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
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

// nextDispatch plays the event loop.
func nextDispatch(t *testing.T, conn *Connection) *DispatchRequest {
	t.Helper()
	select {
	case req := <-conn.DispatchChan:
		return req
	case <-time.After(2 * time.Second):
		t.Fatal("no request arrives")
		return nil
	}
}

func fullConnection(size int, metrics MetricsRecorder) *Connection {
	return &Connection{GroupID: "group-1", DispatchChan: make(chan *DispatchRequest, size), done: make(chan struct{}), left: make(chan struct{}), metrics: metrics}
}

// The last call of each action arrives, also if a busy page has no room for all of them.
// The order of these last calls stays.
func TestEnqueueDispatch_LastCallArrives(t *testing.T) {
	metrics := &countingMetrics{}
	conn := fullConnection(4, metrics)
	defer conn.stop()
	const calls = 50
	before := runtime.NumGoroutine()
	for i := 1; i <= calls; i++ {
		conn.EnqueueDispatch(&DispatchRequest{Action: "percent", Data: map[string]any{"n": i}})
		conn.EnqueueDispatch(&DispatchRequest{Action: "line", Data: map[string]any{"n": i}})
	}
	if extra := runtime.NumGoroutine() - before; extra > 1 {
		t.Errorf("a busy page has %d more goroutines, want at most 1", extra)
	}
	last, ran, end := map[string]int{}, 0, ""
	for last["percent"] < calls || last["line"] < calls {
		req := nextDispatch(t, conn)
		n := req.Data["n"].(int)
		if n <= last[req.Action] {
			t.Errorf("%s %d comes after %d", req.Action, n, last[req.Action])
		}
		last[req.Action], end = n, req.Action
		ran++
	}
	if end != "line" {
		t.Errorf("the last request is %s, want line", end)
	}
	if ran > 4+2+2 {
		t.Errorf("%d requests ran, so the queue has no limit", ran)
	}
	if dropped := int(metrics.dropped.Load()); dropped != 2*calls-ran {
		t.Errorf("%d requests count as dropped, want %d", dropped, 2*calls-ran)
	}
}

// Actions with many different names do not fill the memory.
func TestEnqueueDispatch_LimitOfNames(t *testing.T) {
	metrics := &countingMetrics{}
	conn := fullConnection(1, metrics)
	defer conn.stop()
	for i := range 10 * heldActions {
		conn.EnqueueDispatch(&DispatchRequest{Action: strconv.Itoa(i)})
	}
	conn.EnqueueDispatchMerged(&DispatchRequest{Action: "Remount"}) // this one has no limit
	ran := 1
	for nextDispatch(t, conn).Action != "Remount" {
		ran++
	}
	if ran > heldActions+3 || int(metrics.dropped.Load()) != 10*heldActions+1-ran {
		t.Errorf("%d requests ran and %d are dropped", ran, metrics.dropped.Load())
	}
}

// A connection that closes keeps no goroutine for the requests that it holds.
func TestEnqueueDispatch_HeldAtClose(t *testing.T) {
	conn := fullConnection(1, nil)
	before := runtime.NumGoroutine()
	for i := range 5 {
		conn.EnqueueDispatch(&DispatchRequest{Action: strconv.Itoa(i)})
	}
	conn.stop()
	for range 200 {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("the goroutine of the held requests still runs")
}

type countingMetrics struct {
	mockMetrics
	dropped, sent atomic.Int64
}

func (m *countingMetrics) WSDispatchDropped() { m.dropped.Add(1) }
func (m *countingMetrics) PublishSent()       { m.sent.Add(1) }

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
	afterHeldSend.Store(&hook)
	defer afterHeldSend.Store(nil)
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

// If a page that is busy leaves a topic, only the requests of this topic go away. One request
// for two topics still runs.
func TestEnqueueDispatch_HeldForTwoTopics(t *testing.T) {
	for _, topics := range [][2]string{{"room/1", "room/2"}, {"room/1", ""}, {"", "room/1"}, {"room/1", "room/1"}} {
		conn := &Connection{DispatchChan: make(chan *DispatchRequest, 1), done: make(chan struct{}), left: make(chan struct{})}
		conn.holding.Store(true) // so nothing leaves
		for _, topic := range topics {
			conn.EnqueueDispatch(&DispatchRequest{Action: "Refresh", Topic: topic})
		}
		want := ""
		if topics[0] == topics[1] {
			want = topics[0]
		}
		if len(conn.held) != 1 || conn.held[0].Topic != want {
			t.Errorf("%v: %d requests wait, the first one for %q, want one for %q", topics, len(conn.held), conn.held[0].Topic, want)
		}
	}
}
