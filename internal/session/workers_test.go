package session

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// TestTurnOnlyWhileOpen: other goroutines send to a connection from Register on. No worker
// runs its page before FirstTurn, or after the turn that found the end. This is also the
// way of a connection that core refuses after Register.
func TestTurnOnlyWhileOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turns, over := 0, false
		conn := &Connection{GroupID: "g"}
		conn.Turn = func() {
			turns++
			for {
				select {
				case <-conn.DispatchChan:
				default:
					if over || conn.EndTurn() {
						return
					}
				}
			}
		}
		r := NewConnectionRegistry()
		r.Register(conn, 10)
		send := func() {
			t.Helper()
			if !conn.TryEnqueueDispatch(&DispatchRequest{Action: "A"}) {
				t.Fatal("no room")
			}
			synctest.Wait()
		}
		send()
		send()
		if turns != 0 {
			t.Fatalf("%d turns before FirstTurn", turns)
		}
		conn.FirstTurn()
		synctest.Wait()
		if turns != 1 || len(conn.DispatchChan) != 0 {
			t.Fatalf("%d turns, and %d messages wait", turns, len(conn.DispatchChan))
		}
		send()
		if turns != 2 {
			t.Fatalf("%d turns, want 2", turns)
		}
		over = true
		send()
		send()
		if turns != 3 {
			t.Errorf("%d turns, want 3: one runs after the end", turns)
		}
		r.Unregister(conn)
		synctest.Wait()
		if idle, users := r.Workers(); idle != 0 || users != 0 {
			t.Errorf("%d idle workers and %d connections", idle, users)
		}
	})
}

// TestWorkersLetOthersGoFirst: while much work waits, a goroutine of the app that can run,
// for example after its timer, waits for two or three pieces of work. Without this, it waits
// for approximately 15, because Go stops a worker only after 10 ms.
func TestWorkersLetOthersGoFirst(t *testing.T) {
	if os.Getenv("WORKERS_ALONE") == "" {
		// In a process of its own, because timers and goroutines of earlier tests change the order
		// in which Go runs the goroutines.
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), "WORKERS_ALONE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	p := newWorkers()
	// All work comes at the same moment. On a busy computer this loop can need some ms, and then
	// callAgain adds a worker for each 100 µs of it. Each one is one more goroutine that can run.
	p.called = time.Now().Add(time.Hour)
	const pieces = 100
	var ended, waited atomic.Int32
	var all sync.WaitGroup
	for range pieces {
		all.Add(2)
		p.Go(func() {
			before := ended.Load()
			go func() {
				waited.Add(ended.Load() - before)
				all.Done()
			}()
			for end := time.Now().Add(2 * time.Millisecond); time.Now().Before(end); {
			}
			ended.Add(1)
			all.Done()
		})
	}
	all.Wait()
	if n := waited.Load() / pieces; n > 5 {
		t.Errorf("a goroutine waited for %d pieces of work of 2 ms", n)
	}
}

// msSocket needs 1 ms for each message, or never takes one if stuck is set.
type msSocket struct {
	brokenSocket
	stuck chan struct{}
	got   atomic.Int32
}

func (s *msSocket) Close() error { return nil }
func (s *msSocket) WriteMessage(int, []byte) error {
	if s.stuck != nil {
		<-s.stuck
	}
	time.Sleep(time.Millisecond)
	s.got.Add(1)
	return nil
}

// TestUpdatesFasterThanTheSocket: a stream makes updates without a pause. A browser that
// reads all the time gets each of them and stays open. One that takes nothing closes.
func TestUpdatesFasterThanTheSocket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := NewConnectionRegistry()
		reads := &msSocket{}
		conn := &Connection{Conn: reads, GroupID: "g", Turn: func() {}}
		r.Register(conn, 2)
		for n := range 100 {
			if _, err := conn.DeliverAfterTurn(wsTextMessage, nil, false); err != nil {
				t.Fatalf("update %d: %v", n, err)
			}
		}
		conn.WriteOwed()
		r.Unregister(conn)
		if n := reads.got.Load(); n != 100 {
			t.Errorf("the browser got %d updates of 100", n)
		}

		stuck := &msSocket{stuck: make(chan struct{})}
		conn = &Connection{Conn: stuck, GroupID: "g", Turn: func() {}}
		r.Register(conn, 2)
		var err error
		start := time.Now()
		for range 4 { // the socket has one, and the queue two
			_, err = conn.DeliverAfterTurn(wsTextMessage, nil, false)
			synctest.Wait()
		}
		if took := time.Since(start); err != ErrClientTooSlow || took > 100*time.Millisecond {
			t.Errorf("a browser that takes nothing gives %v after %v", err, took)
		}
		close(stuck.stuck)
		time.Sleep(time.Minute) // for the writer and the timers
		r.Unregister(conn)
	})
}

// TestWorkerHasNoLabelsOfItsCaller: a new goroutine gets the profiler labels of the one that
// starts it. A worker also works for other pages, so it must not keep them.
func TestWorkerHasNoLabelsOfItsCaller(t *testing.T) {
	p, end := newWorkers(), make(chan struct{})
	defer close(end)
	pprof.Do(context.Background(), pprof.Labels("caller", "one-page"), func(context.Context) {
		p.Go(func() { <-end })
	})
	time.Sleep(50 * time.Millisecond)
	var profile strings.Builder
	if err := pprof.Lookup("goroutine").WriteTo(&profile, 1); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(profile.String(), "TestWorkerHasNoLabelsOfItsCaller.func") {
		t.Fatal("the worker does not run")
	}
	if strings.Contains(profile.String(), "one-page") {
		t.Error("the worker has the labels of its caller")
	}
}
