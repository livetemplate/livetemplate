package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/internal/session"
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

type pendingStreamState struct{ Last string }

// pendingStreamController streams feed events and has a Load action whose
// Async work runs until release closes.
type pendingStreamController struct {
	streamController
	release chan struct{}
}

func (c *pendingStreamController) Mount(s pendingStreamState, ctx *Context) (pendingStreamState, error) {
	Stream(ctx, "feed", c.subscribe, func(s pendingStreamState, v string) (pendingStreamState, error) {
		s.Last = v
		return s, nil
	})
	return s, nil
}

func (c *pendingStreamController) Load(s pendingStreamState, ctx *Context) (pendingStreamState, error) {
	Async(ctx, func(context.Context) (string, error) {
		<-c.release
		return "loaded", nil
	}, func(s pendingStreamState, r string, _ error) (pendingStreamState, error) {
		s.Last = r
		return s, nil
	})
	return s, nil
}

// A stream event while Async work runs must not clear .lvt.Pending.
func TestStream_EventKeepsAsyncPending(t *testing.T) {
	ctrl := &pendingStreamController{streamController: streamController{feed: make(chan string)}, release: make(chan struct{})}
	tmpl, err := New("test", WithParseText(`<div>{{.lvt.Pending}} {{.Last}}</div>`))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(tmpl.Handle(ctrl, AsState(&pendingStreamState{})))
	defer server.Close()
	ws, _ := connectWSRaw(t, "ws"+strings.TrimPrefix(server.URL, "http")+"/")
	defer func() { _ = ws.Close() }()
	waitFor(t, "the stream to start", func() bool { return ctrl.active.Load() == 1 })

	sendWSAction(t, ws, "load", nil)
	if got := fmt.Sprintf("%v", readWSUpdate(t, ws, 3*time.Second)["tree"].(map[string]any)["0"]); got != "true" {
		t.Fatalf("after Load, Pending = %q, want true", got)
	}

	ctrl.feed <- "tick"
	tree := readWSUpdate(t, ws, 3*time.Second)["tree"].(map[string]any)
	if p, ok := tree["0"]; ok && fmt.Sprintf("%v", p) != "true" {
		t.Fatalf("a stream event set Pending to %v while Async work was running", p)
	}

	close(ctrl.release)
	tree = readWSUpdate(t, ws, 3*time.Second)["tree"].(map[string]any)
	if got := fmt.Sprintf("%v", tree["0"]); got != "false" {
		t.Fatalf("after the Async work finished, Pending = %q, want false", got)
	}
}

// Streams that ended are forgotten on the next start, so dynamic keys do not
// pile up on a long-lived connection.
func TestStartStreams_ForgetsEndedStreams(t *testing.T) {
	connSt := &connState{}
	ended := func(key string) streamStart {
		return streamStart{key: key, run: func(context.Context, func(any)) error { return nil }}
	}
	startStreams(connSt, nil, []streamStart{ended("row-1")}, 0, false)
	<-connSt.streams["row-1"].done
	startStreams(connSt, nil, []streamStart{ended("row-2")}, 0, false)
	if _, ok := connSt.streams["row-1"]; ok {
		t.Fatalf("an ended stream is still tracked: %v", connSt.streams)
	}
	if len(connSt.streams) != 1 {
		t.Fatalf("tracked %d streams, want 1", len(connSt.streams))
	}
}

// failingStreamController queues its stream, then fails Mount once fail is set.
type failingStreamController struct {
	streamController
	fail atomic.Bool
}

func (c *failingStreamController) Mount(s streamState, ctx *Context) (streamState, error) {
	s, err := c.streamController.Mount(s, ctx)
	if err == nil && c.fail.Load() {
		err = errors.New("database down")
	}
	return s, err
}

// A Remount whose Mount fails keeps the running stream: the stream it queued
// before failing never starts.
func TestStream_FailedRemountKeepsStream(t *testing.T) {
	t.Parallel()
	ctrl := &failingStreamController{streamController: streamController{feed: make(chan string)}}
	_, wsURL, h := setupTopicServerH(t, ctrl, AsState(&streamState{}), `<div>last={{.Last}}</div>`,
		WithAuthenticator(&fixedGroupAuth{groupID: "g"}), WithOpenTopics())
	ws := connectWS(t, wsURL)
	defer func() { _ = ws.Close() }()
	frames := wsFrameReader(t, ws)
	waitFor(t, "the stream to start", func() bool { return ctrl.runs.Load() == 1 })

	ctrl.fail.Store(true)
	if err := h.Remount("feed"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := ctrl.runs.Load(); n != 1 {
		t.Fatalf("a failed Remount started %d streams in total, want 1", n)
	}

	ctrl.feed <- "still-running"
	select {
	case body := <-frames:
		if !strings.Contains(body, "still-running") {
			t.Fatalf("frame = %s, want still-running", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the original stream stopped after a failed Remount")
	}
}

// A stream can have many events in a second, so an event costs its two structs
// and no function value.
func TestRunStream_AllocationsOfAnEvent(t *testing.T) {
	ctx := NewContext(context.Background(), "", nil)
	perRun := func(events int) float64 {
		Stream(ctx, "feed", func(context.Context) (<-chan int, error) {
			feed := make(chan int, 100)
			for range events {
				feed <- 1
			}
			close(feed)
			return feed, nil
		}, func(s streamState, _ int) (streamState, error) { return s, nil })
		op := ctx.pendingStreamOps()[0]
		return testing.AllocsPerRun(50, func() {
			connection := &session.Connection{DispatchChan: make(chan *session.DispatchRequest, 100)}
			runStream(context.Background(), connection, op, 0)
			if got := len(connection.DispatchChan); got != events {
				t.Fatalf("queued %d events, want %d", got, events)
			}
		})
	}
	if got := (perRun(100) - perRun(0)) / 100; got > 2 {
		t.Errorf("an event has %v allocations, want 2", got)
	}
}
