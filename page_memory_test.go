package livetemplate

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
	"weak"
)

// memoryState has a value whose end a test can see.
type memoryState struct {
	N     int
	Big   *[1 << 20]byte
	Rows  []string
	Title string
}

// memoryController remembers each Big, without holding it.
type memoryController struct {
	olds    chan weak.Pointer[[1 << 20]byte]
	started chan struct{}
	end     chan struct{} // the Async runs until then
	feed    chan int
}

func newMemoryController() *memoryController {
	return &memoryController{olds: make(chan weak.Pointer[[1 << 20]byte], 100), started: make(chan struct{}, 1), end: make(chan struct{}), feed: make(chan int)}
}

func (c *memoryController) big() *[1 << 20]byte {
	big := new([1 << 20]byte)
	c.olds <- weak.Make(big)
	return big
}

func (c *memoryController) Mount(s memoryState, ctx *Context) (memoryState, error) {
	return s, ctx.Subscribe("news")
}

// Load starts long work while the state has a Big.
func (c *memoryController) Load(s memoryState, ctx *Context) (memoryState, error) {
	s.Big = c.big()
	Async(ctx, func(context.Context) (int, error) {
		c.started <- struct{}{}
		<-c.end
		return 7, nil
	}, func(s memoryState, n int, err error) (memoryState, error) {
		s.N = n
		return s, err
	})
	return s, nil
}

// Follow starts a stream while the state has a Big.
func (c *memoryController) Follow(s memoryState, ctx *Context) (memoryState, error) {
	s.Big = c.big()
	Stream(ctx, "feed", func(context.Context) (<-chan int, error) {
		c.started <- struct{}{}
		return c.feed, nil
	}, func(s memoryState, n int) (memoryState, error) {
		s.N, s.Big = n, c.big()
		return s, nil
	})
	return s, nil
}

func (c *memoryController) Next(s memoryState, ctx *Context) (memoryState, error) {
	s.N, s.Big = ctx.GetInt("n"), nil
	return s, nil
}

func (c *memoryController) Size(s memoryState, ctx *Context) (memoryState, error) {
	s.Rows = nil
	for i := range ctx.GetInt("size") {
		s.Rows = append(s.Rows, fmt.Sprintf("row %d of update %d", i, ctx.GetInt("n")))
	}
	return s, nil
}

const memoryPage = `<p>{{.N}}</p><ul>{{range .Rows}}<li>{{.}}</li>{{end}}</ul>`

func isFree(p weak.Pointer[[1 << 20]byte]) func() bool {
	return func() bool { runtime.GC(); return p.Value() == nil }
}

// TestLongWorkHoldsNoOldState: a page with an Async or a Stream that runs for a long time
// keeps only its newest state.
func TestLongWorkHoldsNoOldState(t *testing.T) {
	for _, action := range []string{"load", "follow"} {
		t.Run(action, func(t *testing.T) {
			c := newMemoryController()
			_, address, _ := setupTopicServerH(t, c, AsState(&memoryState{}), memoryPage,
				WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())
			ws := connectWS(t, address)
			frames := wsFrameReader(t, ws)
			sendWSAction(t, ws, action, nil)
			waitFrame(t, frames)
			<-c.started
			first := <-c.olds
			if first.Value() == nil {
				t.Fatal("the page lost its state")
			}
			sendWSAction(t, ws, "next", map[string]any{"n": 1})
			waitFrame(t, frames)
			waitFor(t, "the state before the work to go away", isFree(first))

			if action == "load" {
				close(c.end)
				waitFrame(t, frames)
				return
			}
			c.feed <- 2
			waitFrame(t, frames)
			second := <-c.olds
			c.feed <- 3
			waitFrame(t, frames)
			waitFor(t, "the state of an older event to go away", isFree(second))
		})
	}
}

// heapNow returns the used heap in bytes, after what the last update left is gone.
func heapNow() int64 {
	for range 4 {
		runtime.GC()
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// TestPageDoesNotGrow: a page needs the same memory after 1,000 and after 10,000 updates.
func TestPageDoesNotGrow(t *testing.T) {
	if testing.Short() {
		t.Skip("10,000 updates")
	}
	_, address, h := setupTopicServerH(t, newMemoryController(), AsState(&memoryState{}), memoryPage,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())
	frames := wsFrameReader(t, connectWS(t, address))
	update := func(from, to int) int64 {
		for n := from; n < to; n++ {
			if err := h.Publish("news", "size", map[string]any{"size": n % 7, "n": n}); err != nil {
				t.Fatal(err)
			}
			waitFrame(t, frames)
		}
		time.Sleep(50 * time.Millisecond)
		return heapNow()
	}
	update(1, 7)
	before := update(8, 1000)
	after := update(1001, 10_000)
	if grew := after - before; grew > 100_000 { // 11 bytes for each update
		t.Errorf("9,000 more updates of one page need %d bytes more", grew)
	}
}

// TestSmallListFreesItsRows: a list of 5,000 rows that gets small again needs no more
// memory than before.
func TestSmallListFreesItsRows(t *testing.T) {
	measure := func() (need, left int64) {
		_, address, h := setupTopicServerH(t, newMemoryController(), AsState(&memoryState{}), memoryPage,
			WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())
		frames := wsFrameReader(t, connectWS(t, address))
		n := 0
		size := func(rows int) int64 {
			for range 2 {
				n++
				if err := h.Publish("news", "size", map[string]any{"size": rows, "n": n}); err != nil {
					t.Fatal(err)
				}
				if frame := waitFrame(t, frames); !strings.Contains(frame, fmt.Sprintf("update %d", n)) {
					t.Fatalf("update %d brought %.200s", n, frame)
				}
			}
			time.Sleep(50 * time.Millisecond)
			return heapNow()
		}
		before, large, after := size(5), size(5000), size(5)
		return large - before, after - before
	}
	// An earlier test can free its memory during a measurement. Such a measurement shows
	// nothing, so a new page starts again.
	for range 10 {
		need, left := measure()
		if left > 50_000 {
			t.Fatalf("%d of the %d bytes for 5,000 rows are still in use", left, need)
		}
		if need >= 300_000 && left > -50_000 {
			return
		}
		t.Logf("not a clean measurement: 5,000 rows need %d bytes, and %d are left", need, left)
	}
	t.Fatal("no clean measurement")
}
