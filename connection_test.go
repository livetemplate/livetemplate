package livetemplate

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// meeting is a broadcaster and a store. Each waits until the browser is in the other one too.
type meeting struct {
	fakeBroadcaster
	SessionStore
	subscribes chan struct{}
	on, alone  atomic.Bool
}

func (m *meeting) SubscribeToGroupAction(string) error {
	select {
	case m.subscribes <- struct{}{}:
	case <-time.After(3 * time.Second):
		m.alone.Store(true)
	}
	return nil
}

func (m *meeting) UnsubscribeFromGroupAction(string) error { return nil }

func (m *meeting) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	if m.on.Swap(false) {
		select {
		case <-m.subscribes:
		case <-time.After(3 * time.Second):
			m.alone.Store(true)
		}
	}
	return m.SessionStore.Get(ctx, session, page)
}

func TestConnect_SubscribesBesideTheStore(t *testing.T) {
	m := &meeting{SessionStore: newTableStore(), subscribes: make(chan struct{})}
	s := newEndServer(t, m, WithPubSubBroadcaster(m))
	page := loadPageOf(t, s.Server, "/", "g1")
	m.on.Store(true)
	page.connect(t, "/").wantOpen(t, "the page")
	if m.alone.Load() {
		t.Error("the connection waited for the broadcaster and for the store one after the other")
	}
}
