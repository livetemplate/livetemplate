package pubsub

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// The last page of a topic leaves while others come. As long as one has the topic, Redis must
// have it too.
func TestTopicStaysWhileTheLastOneLeaves(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	b := NewRedisBroadcaster(client)
	t.Cleanup(func() { _ = b.Close() })
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []struct {
		topic   string
		on, off func(string) error
		count   func(topic string) int64
	}{
		{"room/1", b.SubscribeToTopicChannel, b.UnsubscribeFromTopicChannel, func(topic string) int64 {
			return client.PubSubNumSub(context.Background(), channelTopic+topic).Val()[channelTopic+topic]
		}},
		{"room/*", b.SubscribeToTopicPattern, b.UnsubscribeFromTopicPattern, func(string) int64 {
			return client.PubSubNumPat(context.Background()).Val()
		}},
	} {
		try := func(f func(string) error) {
			if err := f(kind.topic); err != nil {
				t.Error(err)
			}
		}
		for n := range 1000 {
			try(kind.on)
			var all sync.WaitGroup
			all.Go(func() { try(kind.off) })
			all.Go(func() { try(kind.on) })
			for range 4 {
				all.Go(func() { try(kind.on); try(kind.off) })
			}
			all.Wait()
			waitForCount(t, kind.topic, func() int64 { return kind.count(kind.topic) }, 1, n)
			try(kind.off)
		}
		waitForCount(t, kind.topic, func() int64 { return kind.count(kind.topic) }, 0, 1000)
	}
}

// waitForCount waits, because Redis does the last command a moment after it is written.
func waitForCount(t *testing.T, topic string, count func() int64, want int64, round int) {
	t.Helper()
	end := time.Now().Add(time.Second)
	for count() != want {
		if time.Now().After(end) {
			t.Fatalf("%s, round %d: Redis has %d subscriptions, want %d", topic, round, count(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

// While Redis is slow with the command for one channel, pages can join and leave a channel
// that others have.
func TestSharedTopicDoesNotWaitForASlowOne(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	b := NewRedisBroadcaster(client)
	t.Cleanup(func() { _ = b.Close() })
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	if err := b.SubscribeToTopicChannel("shared"); err != nil {
		t.Fatal(err)
	}
	inside, free := make(chan struct{}), make(chan struct{})
	defer setSubscribeHook(setSubscribeHook(func() { close(inside); <-free }))
	slow, shared := make(chan error, 1), make(chan error, 1)
	go func() { slow <- b.SubscribeToTopicChannel("slow") }()
	<-inside
	go func() {
		shared <- errors.Join(b.SubscribeToTopicChannel("shared"), b.UnsubscribeFromTopicChannel("shared"), b.UnsubscribeFromTopicChannel("none"))
	}()
	select {
	case err := <-shared:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(2 * time.Second):
		t.Error("a shared topic waits for the slow one")
	}
	close(free)
	if err := <-slow; err != nil {
		t.Error(err)
	}
}
