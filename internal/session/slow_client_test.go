package session

import (
	"encoding/binary"
	"errors"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// noWriter returns a connection whose messages nobody writes.
func noWriter(limit int) *Connection {
	return &Connection{sendLimit: limit, done: make(chan struct{}), left: make(chan struct{}), pump: func() {}, workers: newWorkers()}
}

// TestNoSendAfterARefusal: the browser missed the refused message, so it must
// not get a later one. Send closes the queue before it returns the error.
func TestNoSendAfterARefusal(t *testing.T) {
	conn := noWriter(1)
	if err := conn.Send(wsTextMessage, []byte("1")); err != nil {
		t.Fatal(err)
	}
	if err := conn.Send(wsTextMessage, []byte("2")); err != ErrClientTooSlow {
		t.Fatalf("a full queue returns %v", err)
	}
	conn.next() // the writer takes a message, and the queue has room
	if err := conn.Send(wsTextMessage, []byte("3")); err != ErrConnectionClosed {
		t.Errorf("Send after a refusal returns %v, want %v", err, ErrConnectionClosed)
	}
}

// slowSocket writes slowly, and keeps the number in each message.
type slowSocket struct {
	mu  sync.Mutex
	got []uint32
}

func (s *slowSocket) ReadMessage() (int, []byte, error) { return 0, nil, errors.New("closed") }
func (s *slowSocket) Close() error                      { return nil }
func (s *slowSocket) WriteMessage(_ int, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, binary.BigEndian.Uint32(b))
	return nil
}

// TestSlowClientGetsNoGap: a page whose updates come faster than its socket
// writes gets a run of messages without a hole.
func TestSlowClientGetsNoGap(t *testing.T) {
	refused, gaps := 0, 0
	const runs = 2000
	for range runs {
		socket := &slowSocket{}
		conn := &Connection{Conn: socket, GroupID: "g"}
		registry := NewConnectionRegistry()
		registry.Register(conn, 2)
		for n := range uint32(200) {
			err := conn.Send(wsTextMessage, binary.BigEndian.AppendUint32(nil, n))
			if err == ErrClientTooSlow {
				refused++
			}
			if err == ErrConnectionClosed {
				break
			}
		}
		registry.Unregister(conn)
		socket.mu.Lock()
		for i, n := range socket.got {
			if int(n) != i {
				gaps++
				break
			}
		}
		socket.mu.Unlock()
	}
	if gaps > 0 {
		t.Errorf("%d of %d pages got a message after a missed one", gaps, runs)
	}
	if refused == 0 {
		t.Error("no message was refused, so the test shows nothing")
	}
	t.Logf("%d refused messages", refused)
}

// stuckSocket is a browser that takes no more bytes, for example a laptop that
// sleeps. Its write ends when the socket is closed.
type stuckSocket struct {
	writing, closed chan struct{}
	once            sync.Once
}

func (s *stuckSocket) ReadMessage() (int, []byte, error) {
	<-s.closed
	return 0, nil, errors.New("closed")
}
func (s *stuckSocket) Close() error { s.once.Do(func() { close(s.closed) }); return nil }
func (s *stuckSocket) WriteMessage(int, []byte) error {
	select {
	case s.writing <- struct{}{}:
	default:
	}
	<-s.closed
	return errors.New("closed")
}

// TestStuckClientStopsNobody: to close the socket of a stuck page ends its write,
// and the other pages do not wait for it.
func TestStuckClientStopsNobody(t *testing.T) {
	socket := &stuckSocket{writing: make(chan struct{}, 1), closed: make(chan struct{})}
	stuck, other := &Connection{Conn: socket, GroupID: "stuck"}, &Connection{GroupID: "other"}
	registry := NewConnectionRegistry()
	registry.Register(stuck, 1)
	registry.Register(other, 1)
	if err := stuck.Send(wsTextMessage, []byte("1")); err != nil {
		t.Fatal(err)
	}
	<-socket.writing

	gone := make(chan struct{})
	go func() { registry.Unregister(stuck); close(gone) }()
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	found := make(chan struct{})
	go func() { registry.GetByGroup("other"); close(found) }()
	select {
	case <-found:
		t.Logf("the registry answered after %v", time.Since(start))
	case <-time.After(8 * time.Second):
		t.Error("the registry answers no other page for 8 seconds")
	}
	select {
	case <-gone:
		t.Logf("the page was gone after %v", time.Since(start))
	case <-time.After(8 * time.Second):
		t.Error("the socket is not closed after 8 seconds")
	}
	_ = socket.Close() // so that the test leaves no goroutine
}

// TestNoSubscribeAfterUnregister: a removed connection must not come back into
// the topic index, also while its socket still closes.
func TestNoSubscribeAfterUnregister(t *testing.T) {
	socket := &stuckSocket{writing: make(chan struct{}, 1), closed: make(chan struct{})}
	conn := &Connection{Conn: socket, GroupID: "stuck"}
	registry := NewConnectionRegistry()
	registry.Register(conn, 1)
	if err := conn.Send(wsTextMessage, []byte("1")); err != nil {
		t.Fatal(err)
	}
	<-socket.writing
	registry.remove(conn)
	if registry.SubscribeConnectionToTopic(conn, "room") {
		t.Error("a removed connection got a topic")
	}
	_ = socket.Close()
	_ = conn.Close()
}

type queueGauge struct {
	mockMetrics
	size atomic.Int64
}

func (g *queueGauge) WSAddBufferSize(n int64) { g.size.Add(n) }

type brokenSocket struct{ slowSocket }

func (*brokenSocket) WriteMessage(int, []byte) error { return errors.New("the socket is closed") }

// TestFailedWriteLeavesNoQueue: the metric counts no message of a connection
// that ended.
func TestFailedWriteLeavesNoQueue(t *testing.T) {
	gauge := &queueGauge{}
	registry := NewConnectionRegistry()
	registry.SetMetrics(gauge)
	conn := &Connection{Conn: &brokenSocket{}, GroupID: "g"}
	registry.Register(conn, 10)
	start, ended := make(chan struct{}), make(chan struct{})
	conn.pump = func() { <-start; conn.writePump(); close(ended) } // so the queue fills
	for range 5 {
		if err := conn.Send(wsTextMessage, nil); err != nil {
			t.Fatal(err)
		}
	}
	close(start)
	<-ended // the write that failed ends the connection
	registry.Unregister(conn)
	if n := gauge.size.Load(); n != 0 {
		t.Errorf("the metric has %d messages of a closed connection", n)
	}
}

// TestFailedPongEndsNothing: an action can still run, so only a message that cannot
// go out ends the connection.
func TestFailedPongEndsNothing(t *testing.T) {
	registry := NewConnectionRegistry()
	conn := &Connection{Conn: &brokenSocket{}, GroupID: "g"}
	registry.Register(conn, 1)
	defer registry.Unregister(conn)
	for range 3 {
		conn.Pong()
		conn.wait()
	}
	if conn.isDone() {
		t.Error("a pong ended the connection")
	}
}

// wait returns when nothing writes.
func (c *Connection) wait() {
	for writing := true; writing; runtime.Gosched() {
		c.sendMu.Lock()
		writing = c.writing
		c.sendMu.Unlock()
	}
}

// endingSocket ends the goroutine of its writer.
type endingSocket struct {
	brokenSocket
	closed chan struct{}
}

func (e *endingSocket) WriteMessage(int, []byte) error { runtime.Goexit(); return nil }
func (e *endingSocket) Close() error                   { close(e.closed); return nil }

// TestWriterEndsItsGoroutine: the connection closes at once, so its browser connects again.
// The other connections still get their messages.
func TestWriterEndsItsGoroutine(t *testing.T) {
	registry := NewConnectionRegistry()
	ends := &endingSocket{closed: make(chan struct{})}
	conn := &Connection{Conn: ends, GroupID: "g"}
	registry.Register(conn, 10)
	defer registry.Unregister(conn)
	socket := &slowSocket{}
	other := &Connection{Conn: socket, GroupID: "g"}
	registry.Register(other, 10)
	defer registry.Unregister(other)
	_ = conn.Send(wsTextMessage, nil)
	select {
	case <-ends.closed:
	case <-time.After(3 * time.Second): // Close waits 5 seconds for a writer that writes
		t.Fatal("the connection stays open without a writer")
	}
	for range 5 {
		if err := other.Send(wsTextMessage, []byte{0, 0, 0, 1}); err != nil {
			t.Fatal(err)
		}
		other.wait()
	}
	if len(socket.got) != 5 {
		t.Errorf("%d messages arrived, want 5", len(socket.got))
	}
}

// TestSendBesideAFailedWrite: a message that comes at the moment when the pump ends
// does not stay in the metric.
func TestSendBesideAFailedWrite(t *testing.T) {
	for range 5000 {
		gauge := &queueGauge{}
		registry := NewConnectionRegistry()
		registry.SetMetrics(gauge)
		conn := &Connection{Conn: &brokenSocket{}, GroupID: "g"}
		registry.Register(conn, 100)
		var senders sync.WaitGroup
		for range 4 {
			senders.Go(func() {
				for range 20 {
					_ = conn.Send(wsTextMessage, nil)
				}
			})
		}
		senders.Wait()
		registry.Unregister(conn)
		for start := time.Now(); gauge.size.Load() != 0; runtime.Gosched() { // the pump can still take the last ones
			if time.Since(start) > 5*time.Second {
				t.Fatalf("the metric has %d messages of a closed connection", gauge.size.Load())
			}
		}
	}
}

// TestPongTakesNoPlace: 1,000 pongs for a browser that takes nothing leave the only
// place of the queue free, and the connection stays open.
func TestPongTakesNoPlace(t *testing.T) {
	socket := &stuckSocket{writing: make(chan struct{}, 1), closed: make(chan struct{})}
	conn := &Connection{Conn: socket, GroupID: "g"}
	registry := NewConnectionRegistry()
	registry.Register(conn, 1)
	conn.Pong()
	<-socket.writing
	for range 1000 {
		conn.Pong()
	}
	if err := conn.Send(wsTextMessage, nil); err != nil {
		t.Errorf("a message after the pongs: %v", err)
	}
	_ = socket.Close()
	registry.Unregister(conn)
	conn.Pong() // after the end, it does nothing
}

// TestReplyWaitsForRoom: 200 answers go through a queue of one place, and a socket
// that takes nothing is closed when the time is over.
func TestReplyWaitsForRoom(t *testing.T) {
	socket := &slowSocket{}
	conn := &Connection{Conn: socket, GroupID: "g"}
	registry := NewConnectionRegistry()
	registry.Register(conn, 1)
	for n := range uint32(200) {
		if err := conn.Reply(wsTextMessage, binary.BigEndian.AppendUint32(nil, n)); err != nil {
			t.Fatalf("answer %d: %v", n, err)
		}
	}
	registry.Unregister(conn)
	if len(socket.got) != 200 {
		t.Errorf("the browser got %d answers, want 200", len(socket.got))
	}

	conn = noWriter(1)
	for i, want := range []struct {
		rule string
		err  error
	}{{"t3", nil}, {"t4", ErrClientTooSlow}, {"t2", ErrConnectionClosed}} {
		if rule, err := conn.queue(wsTextMessage, nil, 10*time.Millisecond, false); rule != want.rule || err != want.err {
			t.Errorf("answer %d to a stuck browser returns %s, %v, want %s, %v", i, rule, err, want.rule, want.err)
		}
	}
}

// TestNoIdleWriter: a connection has a writer only while there is something to write.
func TestNoIdleWriter(t *testing.T) {
	registry := NewConnectionRegistry()
	socket := &slowSocket{}
	conn := &Connection{Conn: socket, GroupID: "g"}
	before := runtime.NumGoroutine()
	registry.Register(conn, 10)
	for n := range uint32(100) {
		if err := conn.Reply(wsTextMessage, binary.BigEndian.AppendUint32(nil, n)); err != nil {
			t.Fatal(err)
		}
		if n%10 == 0 {
			conn.wait()
		}
	}
	conn.wait()
	for start := time.Now(); runtime.NumGoroutine() > before && time.Since(start) < 5*time.Second; {
		runtime.Gosched()
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Errorf("%d goroutines more than before", n-before)
	}
	if len(socket.got) != 100 {
		t.Errorf("the browser got %d messages of 100", len(socket.got))
	}
	registry.Unregister(conn)
}

// TestSendFromManySides: no message waits without a writer, also if it comes at the
// moment when the writer ends. Each sender keeps its order.
func TestSendFromManySides(t *testing.T) {
	registry := NewConnectionRegistry()
	socket := &slowSocket{}
	conn := &Connection{Conn: socket, GroupID: "g"}
	registry.Register(conn, 10_000)
	const senders, each = 8, 1000
	var all sync.WaitGroup
	for s := range uint32(senders) {
		all.Go(func() {
			for n := range uint32(each) {
				if err := conn.Send(wsTextMessage, binary.BigEndian.AppendUint32(nil, s<<16|n)); err != nil {
					t.Error(err)
					return
				}
				conn.Pong()
				if n%7 == 0 {
					runtime.Gosched()
				}
			}
		})
	}
	all.Wait()
	conn.wait()
	last, messages := map[uint32]int{}, 0
	for _, v := range socket.got {
		if v>>16 == uint32(PongMessage[0])<<8|uint32(PongMessage[1]) {
			continue
		}
		messages++
		if next, ok := last[v>>16]; ok && int(v&0xffff) != next+1 {
			t.Fatalf("sender %d: %d came after %d", v>>16, v&0xffff, next)
		}
		last[v>>16] = int(v & 0xffff)
	}
	if messages != senders*each {
		t.Errorf("the browser got %d messages of %d", messages, senders*each)
	}
	registry.Unregister(conn)
}

// BenchmarkDrain: a queue with n messages goes out. The time for each message does not
// depend on n.
func BenchmarkDrain(b *testing.B) {
	for _, n := range []int{50, 1000, 10_000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			for b.Loop() {
				conn := noWriter(n)
				for range n {
					if err := conn.Send(wsTextMessage, nil); err != nil {
						b.Fatal(err)
					}
				}
				for ok := true; ok; {
					_, _, ok = conn.next()
				}
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(n), "ns/msg")
		})
	}
}
