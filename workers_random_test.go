package livetemplate

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"
)

func (c *crowd) Nap(s crowdState, ctx *Context) (crowdState, error) {
	defer c.alone(ctx.GroupID())()
	time.Sleep(time.Duration(ctx.GetInt("ms")) * time.Millisecond)
	return s, nil
}

// TestWorkersRandom: pages with slow methods get messages and pushes, end a method's
// goroutine and break, all at once. No page runs two methods at one time or changes the
// order of its messages, and each one ends.
func TestWorkersRandom(t *testing.T) {
	const pages, lives, steps = 24, 6, 30
	seed := rand.Uint64()
	t.Logf("seed %d", seed)
	c := &crowd{}
	app, first := openCrowd(t, c, pages, WithWebSocketBufferSize(1<<14), WithMessageRateLimit(0, 0))
	var running sync.WaitGroup
	var oneUpgrade sync.Mutex // the fake upgrader takes one connection at a time
	for i, p := range first {
		running.Go(func() {
			r := rand.New(rand.NewPCG(seed, uint64(i)))
			for life := range lives {
				if life > 0 {
					oneUpgrade.Lock()
					p = app.connect(t, "")
					oneUpgrade.Unlock()
				}
				next := 0
				for range r.IntN(steps) {
					frame := `{"action":"Tick"}`
					switch r.IntN(8) {
					case 0:
						frame = fmt.Sprintf(`{"action":"Nap","data":{"ms":%d}}`, r.IntN(5))
					case 1:
						_ = app.handler.Publish("room", "Tick", nil)
						continue
					case 2, 3, 4:
						next++
						frame = fmt.Sprintf(`{"action":"Next","data":{"n":%d}}`, next)
					case 5:
						time.Sleep(time.Duration(r.IntN(3)) * time.Millisecond)
					}
					if p.conn.FeedRead([]byte(frame)) != nil {
						break
					}
				}
				if r.IntN(4) == 0 {
					_ = p.conn.FeedRead([]byte(`{"action":"Leave"}`))
				} else {
					_ = p.conn.Close()
				}
				select {
				case <-p.done:
				case <-time.After(20 * time.Second):
					t.Error("a page did not end")
					return
				}
			}
		})
	}
	running.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := app.handler.Shutdown(ctx); err != nil {
		t.Error(err)
	}
	if n := c.wrong.Load(); n > 0 {
		t.Errorf("%d messages were in a wrong order, or beside another one", n)
	}
	if got := c.left.Load(); got != pages*lives {
		t.Errorf("OnDisconnect ran %d times, want %d", got, pages*lives)
	}
}
