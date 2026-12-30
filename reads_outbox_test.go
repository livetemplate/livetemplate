package livetemplate

import (
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/pubsub"
)

// wire is a broadcaster to the other servers. Each try waits until the test takes it.
type wire struct {
	pubsub.TopicActionBroadcaster
	sent  chan string // the set of the change, or "all"
	fails atomic.Int32
}

func (w *wire) PublishToTopic(_, _ string, data map[string]interface{}) error {
	what := "all"
	if text, ok := data["change"].(string); ok {
		what = text
	}
	w.sent <- what
	if w.fails.Add(-1) >= 0 {
		return errors.New("Redis is away")
	}
	return nil
}

func (w *wire) next(t *testing.T) string {
	t.Helper()
	return receive(t, "a message", w.sent)
}

func changeOf(set string) rowChange { return rowChange{Set: set, Depth: 1} }

const changeA, changeB = `{"set":"a","depth":1}`, `{"set":"b","depth":1}`

func TestChangesWait(t *testing.T) {
	t.Parallel()
	stop := make(chan struct{})
	t.Run("in order", func(t *testing.T) {
		w := &wire{sent: make(chan string)}
		var o outbox
		o.add(changeOf("a"), w, stop) // returns, although nobody takes it
		o.add(changeOf("b"), w, stop)
		if got := []string{w.next(t), w.next(t)}; !slices.Equal(got, []string{changeA, changeB}) {
			t.Errorf("sent %v", got)
		}
		o.wait()
	})
	t.Run("too many", func(t *testing.T) {
		w := &wire{sent: make(chan string)}
		var o outbox
		for range maxUnsent + 20 {
			o.add(changeOf("a"), w, stop)
		}
		// The first one can be on its way already.
		got := w.next(t)
		if got == changeA {
			got = w.next(t)
		}
		if got != "all" {
			t.Errorf("sent %s, want the message to wake all pages", got)
		}
		// The last changes go out after it, if it was on its way before them.
		done := make(chan struct{})
		go func() { o.wait(); close(done) }()
		for {
			select {
			case <-w.sent:
			case <-done:
				return
			}
		}
	})
	t.Run("after an error", func(t *testing.T) {
		w := &wire{sent: make(chan string)}
		w.fails.Store(2)
		var o outbox
		o.add(changeOf("a"), w, stop)
		w.next(t)
		o.add(changeOf("b"), w, stop) // the message to wake all pages has it
		if got := []string{w.next(t), w.next(t)}; !slices.Equal(got, []string{"all", "all"}) {
			t.Errorf("sent %v", got)
		}
		o.wait()
	})
	t.Run("at the end", func(t *testing.T) {
		w := &wire{sent: make(chan string)}
		w.fails.Store(100)
		var o outbox
		down := make(chan struct{})
		o.add(changeOf("a"), w, down)
		w.next(t)
		close(down)
		done := make(chan struct{})
		go func() { o.wait(); close(done) }()
		for tries := 0; ; tries++ {
			select {
			case <-w.sent:
			case <-done:
				if tries > 1 {
					t.Errorf("%d tries after the end, want at most one", tries)
				}
				return
			case <-time.After(5 * time.Second):
				t.Fatal("it did not give up")
			}
		}
	})
}

// Shutdown returns after the changes went out.
func TestShutdownSendsChanges(t *testing.T) {
	t.Parallel()
	w := &wire{sent: make(chan string)}
	_, _, h := setupTopicServerH(t, &tasksApp{db: &tasksDB{set: t.Name()}}, AsState(&tasksState{}), tasksPage)
	live := h.(*liveHandler)
	live.outbox.add(changeOf("a"), w, live.shutdownChan)
	done := make(chan error)
	go func() { done <- h.Shutdown(t.Context()) }()
	select {
	case err := <-done:
		t.Fatal("Shutdown did not wait", err)
	case <-time.After(quiet):
	}
	w.next(t)
	if err := receive(t, "the end", done); err != nil {
		t.Fatal(err)
	}
}
