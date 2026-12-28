package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/livetemplate/livetemplate/internal/session"
)

// errStreamSuperseded marks an event whose stream was replaced or closed
// after the event was queued; the event loop drops it without a render.
var errStreamSuperseded = errors.New("livetemplate: stream superseded")

// streamStart is one Stream call, queued on the Context until the connection
// event loop starts it. run reads the source and calls emit for each event.
type streamStart struct {
	key   string
	run   func(ctx context.Context, emit func(any)) error
	apply func(state any, event any) (any, error)
	// from is of the Context of the method. apply can use this Context too.
	from *contextShared
}

// Stream feeds events from outside livetemplate into one connection for as
// long as it stays open: a database change feed, a message broker, a file
// watcher. Call it from Mount or an action.
//
//   - subscribe runs in its own goroutine after the render that called Stream
//     reaches the client, and returns the channel of events. Its ctx ends
//     when the connection closes; the source must then stop sending, and may
//     close the channel. livetemplate reads the channel until ctx ends or the
//     channel closes.
//   - apply runs on the connection event loop for each event, against the
//     current state, like a dispatched action, and the connection re-renders.
//   - livetemplate takes the next event only when the event loop has room, so
//     a running stream never drops an event; a slow page slows its own source.
//   - key names the stream within the connection. Starting a key that is
//     already running cancels the old one first, so a Mount that runs again
//     (navigate, Remount) restarts its stream instead of adding a second one.
//     Events read from the old channel but not applied yet are discarded; a
//     source without replay can miss what happens in between, so load current
//     data in Mount as well.
//   - If the method returns an error, its streams do not start. A stream that
//     already runs goes on.
//
// On a plain HTTP request there is no connection to feed, so Stream does
// nothing. Like ctx.Publish, call it after any ctx.With* call: a stream queued
// on a context that is then copied is lost.
//
//	func (c *Controller) Mount(s State, ctx *livetemplate.Context) (State, error) {
//	    livetemplate.Stream(ctx, "prices", c.feed.Subscribe, func(s State, p Price) (State, error) {
//	        s.Prices[p.Symbol] = p
//	        return s, nil
//	    })
//	    return s, nil
//	}
//
// Here c.feed.Subscribe is a func(context.Context) (<-chan Price, error) that
// unsubscribes when its context ends. ExampleStream shows the whole app: the
// feed, its Subscribe and Publish, the controller and the handler.
func Stream[S any, E any](
	ctx *Context,
	key string,
	subscribe func(ctx context.Context) (<-chan E, error),
	apply func(s S, event E) (S, error),
) {
	if ctx.shared.isLate(lateStream) {
		return
	}
	ctx.pendingStreams = append(ctx.pendingStreams, streamStart{
		key: key,
		run: func(c context.Context, emit func(any)) error {
			events, err := subscribe(c)
			if err != nil {
				return err
			}
			for {
				select {
				case e, ok := <-events:
					if !ok {
						return nil
					}
					emit(e)
				case <-c.Done():
					return nil
				}
			}
		},
		apply: func(state any, event any) (any, error) {
			s, ok := state.(S)
			if !ok {
				return state, fmt.Errorf("stream %q: state is %T, not the %T Stream was called with", key, state, s)
			}
			e, _ := event.(E) // a nil event of an interface type E stays its zero value
			next, err := apply(s, e)
			if err != nil {
				return next, fmt.Errorf("stream %q: %w", key, err)
			}
			return next, nil
		},
		from: ctx.shared,
	})
}

// runningStream is one started Stream: cancel stops it, and done closes when
// its subscribe loop has returned.
type runningStream struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// startStreams starts each queued stream for connection, and forgets streams that already
// ended, so dynamic keys do not pile up. It replaces a running stream with the same key, or
// with keep it leaves that one as it is. It runs on the connection event loop, the only
// goroutine that touches connSt.streams; stopStreams cancels them all when
// that loop exits.
func startStreams(connSt *connState, connection *session.Connection, ops []streamStart, answers uint64, keep bool) {
	if len(ops) == 0 {
		return
	}
	for key, rs := range connSt.streams {
		select {
		case <-rs.done:
			rs.cancel()
			delete(connSt.streams, key)
		default:
		}
	}
	for _, op := range ops {
		if connSt.streams == nil {
			connSt.streams = make(map[string]runningStream)
		}
		if rs, ok := connSt.streams[op.key]; ok {
			if keep { // a refresh leaves a stream that runs
				continue
			}
			rs.cancel() // no wait: errStreamSuperseded drops its queued events
		}
		ctx, cancel := context.WithCancel(context.Background())
		rs := runningStream{cancel: cancel, done: make(chan struct{})}
		connSt.streams[op.key] = rs
		go func() {
			defer close(rs.done)
			runStream(ctx, connection, op, answers)
		}()
	}
}

// stopStreams cancels every running stream of a connection. socket.close calls
// it, so a stream ends when its connection does.
func stopStreams(connSt *connState) {
	for _, rs := range connSt.streams {
		rs.cancel()
	}
	connSt.streams = nil
}

func runStream(ctx context.Context, connection *session.Connection, op streamStart, answers uint64) {
	// One Apply for the stream's life: the event arrives as its result.
	apply := func(state any, event any, _ error) (any, error) {
		// A stream replaced or closed after emit queued this event must not
		// apply it, nor re-render.
		if ctx.Err() != nil {
			return state, errStreamSuperseded
		}
		return op.apply(state, event)
	}
	emit := func(event any) {
		connection.EnqueueDispatchWait(ctx, &session.DispatchRequest{
			Kind:    session.KindAsyncCompletion,
			Answers: answers,
			Async:   &session.AsyncCompletion{Result: event, Apply: apply, From: op.from, Stream: true},
		})
	}

	err := called("Stream", func() error { return op.run(ctx, emit) })
	if ctx.Err() == nil {
		logFailed(slog.LevelWarn, "Stream stopped with an error", err, slog.String("stream", op.key))
	}
}
