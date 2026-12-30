package session

import (
	"math/rand/v2"
	"runtime"
	"sync"
	"testing"
	"time"
)

// TestEachMessageRuns: many senders and few workers. Each round ends with no more sends, so a
// message that no worker takes stays in its queue, and the round does not end. In each round,
// one page also waits for all other pages, as a method that waits for a database would.
func TestEachMessageRuns(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	const pages, senders, each, rounds = 12, 6, 4, 1000
	r := NewConnectionRegistry()
	r.workers.most = 1

	var others, all sync.WaitGroup
	var release chan struct{}
	conns := make([]*Connection, pages)
	for i := range conns {
		conn := &Connection{GroupID: "g"}
		conn.Turn = func() {
			for {
				select {
				case req := <-conn.DispatchChan:
					if req.Action == "wait" {
						<-release
					} else {
						others.Done()
					}
					all.Done()
				default:
					if conn.EndTurn() {
						return
					}
				}
			}
		}
		r.Register(conn, 2)
		conn.FirstTurn()
		conns[i] = conn
	}

	late := time.NewTimer(30 * time.Second)
	end := make(chan struct{})
	go func() { <-late.C; close(end) }()
	defer late.Reset(0)
	send := func(conn *Connection, action string) {
		if !conn.EnqueueDispatchUntil(end, &DispatchRequest{Action: action}) {
			t.Error("a queue stays full")
		}
	}

	for round := range rounds {
		release = make(chan struct{})
		others.Add(senders * each)
		all.Add(senders*each + 1)
		for n := range senders {
			go func() {
				if n == senders/2 { // among the others, so that work waits behind it
					send(conns[0], "wait")
				}
				for range each {
					send(conns[1+rand.IntN(pages-1)], "A")
				}
			}()
		}
		done := make(chan struct{})
		go func() {
			others.Wait()
			close(release)
			all.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-end:
			waiting := 0
			for _, conn := range conns {
				waiting += len(conn.DispatchChan)
			}
			t.Fatalf("round %d: %d messages wait, and no worker takes them", round, waiting)
		}
	}
	for _, conn := range conns {
		r.Unregister(conn)
	}
}
