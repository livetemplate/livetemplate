package session

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
)

type benchEvent struct {
	Symbol string
	Value  float64
}

// benchPages have a loop that only counts what comes.
func benchPages(b *testing.B, n int) (r *ConnectionRegistry, conns []*Connection, came *sync.WaitGroup) {
	r, came = NewConnectionRegistry(), &sync.WaitGroup{}
	for range n {
		c := &Connection{GroupID: "g"}
		c.Turn = func() {
			for {
				select {
				case req := <-c.DispatchChan:
					if req.Events == nil {
						came.Done()
					} else {
						came.Add(-len(req.Events.Take()))
					}
				default:
					if c.EndTurn() {
						return
					}
				}
			}
		}
		r.Register(c, 1)
		c.FirstTurn()
		conns = append(conns, c)
		b.Cleanup(func() { r.Unregister(c) })
	}
	return r, conns, came
}

// BenchmarkFeed is one change, from the source to the loop of each page that it is for. It
// has no work of the app and no update for the browser. Of the open pages, only the first ones
// follow the source.
func BenchmarkFeed(b *testing.B) {
	for _, c := range []struct{ open, pages, rooms int }{{1, 1, 1}, {100, 100, 1}, {1000, 1000, 1}, {1000, 1, 1}, {1000, 1000, 1000}} {
		name := fmt.Sprintf("open=%d/pages=%d/rooms=%d", c.open, c.pages, c.rooms)
		room := func(i int) string { return fmt.Sprint("room/", i%c.rooms) }
		b.Run("event/"+name, func(b *testing.B) {
			_, conns, came := benchPages(b, c.open)
			var f Feed
			for i, conn := range conns[:c.pages] {
				defer f.Leave(f.Follow(conn, room(i), "s"))
			}
			b.ReportAllocs()
			for b.Loop() {
				came.Add(c.pages / c.rooms)
				f.Send("room/0", benchEvent{"ACME", 12.5})
				came.Wait()
			}
		})
		b.Run("publish/"+name, func(b *testing.B) {
			r, conns, came := benchPages(b, c.open)
			for i, conn := range conns[:c.pages] {
				r.SubscribeConnectionToTopic(conn, room(i))
			}
			b.ReportAllocs()
			for b.Loop() {
				came.Add(c.pages / c.rooms)
				data := map[string]any{"symbol": "ACME", "value": 12.5}
				for _, conn := range r.GetByTopicExcept("room/0", nil, nil) {
					conn.EnqueueDispatch(&DispatchRequest{Action: "Hear", Data: data, Topic: "room/0"})
				}
				came.Wait()
			}
		})
	}
}

// BenchmarkFeedMemory is what one page with one stream needs more than a page without, after
// some events. A subscription is the control.
func BenchmarkFeedMemory(b *testing.B) {
	const pages = 10_000
	shared := func(int) string { return "room" }
	own := func(i int) string { return fmt.Sprint("room/", i) }
	for name, c := range map[string]struct {
		room   func(int) string
		stream bool
	}{
		"stream/one room": {shared, true}, "stream/a room for each page": {own, true},
		"topic/one name": {shared, false}, "topic/a name for each page": {own, false},
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				b.StopTimer()
				r, conns, came := benchPages(b, pages)
				names := make([]string, pages)
				for i := range names {
					names[i] = c.room(i)
				}
				var f Feed
				var streams []*Follower
				start := heapInUse()
				for i, conn := range conns {
					if c.stream {
						streams = append(streams, f.Follow(conn, names[i], "s"))
					} else {
						r.SubscribeConnectionToTopic(conn, names[i])
					}
				}
				for i := range streams {
					if i == 0 || c.room(i) != c.room(0) {
						came.Add(len(f.rooms[names[i]].pages))
						f.Send(names[i], benchEvent{})
					}
				}
				came.Wait()
				// The list streams is of this test.
				b.ReportMetric(float64(heapInUse()-start-int64(8*cap(streams)))/pages, "B/page")
				for _, s := range streams {
					f.Leave(s)
				}
				runtime.KeepAlive(names)
				b.StartTimer()
			}
		})
	}
}

func heapInUse() int64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}
