package livetemplate

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type streamState struct{ Last string }

// streamController starts one stream in Mount. Events come from feed; active
// counts running streams, and runs counts how many were ever started.
type streamController struct {
	feed   chan string
	active atomic.Int32
	runs   atomic.Int32
}

func (c *streamController) Mount(s streamState, ctx *Context) (streamState, error) {
	if err := ctx.Subscribe("feed"); err != nil {
		return s, err
	}
	Stream(ctx, "feed", c.subscribe, func(s streamState, v string) (streamState, error) {
		s.Last = v
		return s, nil
	})
	return s, nil
}

// subscribe hands out the shared feed and counts the stream as active until
// its context ends.
func (c *streamController) subscribe(sctx context.Context) (<-chan string, error) {
	c.runs.Add(1)
	c.active.Add(1)
	go func() {
		<-sctx.Done()
		c.active.Add(-1)
	}()
	return c.feed, nil
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStream_EmitsUntilDisconnect(t *testing.T) {
	ctrl := &streamController{feed: make(chan string)}
	_, wsURL, _ := setupTopicServerH(t, ctrl, AsState(&streamState{}), `<div>last={{.Last}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())

	ws := connectWS(t, wsURL)
	frames := wsFrameReader(t, ws)
	waitFor(t, "the stream to start", func() bool { return ctrl.active.Load() == 1 })

	for i := 1; i <= 3; i++ {
		want := fmt.Sprintf("event-%d", i)
		ctrl.feed <- want
		select {
		case body := <-frames:
			if !strings.Contains(body, want) {
				t.Fatalf("frame %d = %s, want %s", i, body, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no frame for %s", want)
		}
	}

	_ = ws.Close()
	waitFor(t, "the stream to stop after the client closed", func() bool { return ctrl.active.Load() == 0 })
}

func TestStream_RemountReplacesStream(t *testing.T) {
	ctrl := &streamController{feed: make(chan string)}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&streamState{}), `<div>last={{.Last}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())

	ws := connectWS(t, wsURL)
	defer func() { _ = ws.Close() }()
	frames := wsFrameReader(t, ws)
	waitFor(t, "the first stream", func() bool { return ctrl.runs.Load() == 1 })

	if err := h.Remount("feed"); err != nil {
		t.Fatal(err)
	}
	<-frames // the remount's render
	waitFor(t, "the replacement stream", func() bool { return ctrl.runs.Load() == 2 })
	waitFor(t, "exactly one running stream", func() bool { return ctrl.active.Load() == 1 })

	ctrl.feed <- "after-remount"
	select {
	case body := <-frames:
		if !strings.Contains(body, "after-remount") {
			t.Fatalf("frame = %s, want after-remount", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the replacement stream sent no frame")
	}
}

func TestStream_IgnoredOnHTTP(t *testing.T) {
	ctrl := &streamController{feed: make(chan string)}
	srv, _, _ := setupTopicServerH(t, ctrl, AsState(&streamState{}), `<div>last={{.Last}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	time.Sleep(100 * time.Millisecond)
	if n := ctrl.runs.Load(); n != 0 {
		t.Errorf("a plain HTTP GET started %d streams, want 0", n)
	}
}
