package livetemplate

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/livetemplate/livetemplate/internal/session"
)

// streamStart is one Stream call, queued on the Context until the connection
// event loop starts it.
type streamStart struct {
	key   string
	run   func(ctx context.Context, emit func(any)) error
	apply func(state any, event any, err error) (any, error)
}

// Stream feeds events from outside livetemplate into one connection for as
// long as it stays open: a database change feed, a message broker, a file
// watcher. Call it from Mount or an action.
//
//   - run starts in its own goroutine after the render that called Stream
//     reaches the client. It calls emit for each event and returns when ctx is
//     done, which happens when the connection closes. Clean up there.
//   - apply runs on the connection event loop for each event, against the
//     current state, like a dispatched action, and the connection re-renders.
//   - emit blocks until the event loop has room, so events are never dropped;
//     a slow page slows its own producer.
//   - key names the stream within the connection. Starting a key that is
//     already running cancels the old run first, so a Mount that runs again
//     (navigate, Remount) restarts its stream instead of adding a second one.
//
// On a plain HTTP request there is no connection to feed, so Stream does
// nothing.
//
//	func (c *Controller) Mount(s State, ctx *livetemplate.Context) (State, error) {
//	    livetemplate.Stream(ctx, "prices", func(sctx context.Context, emit func(Price)) error {
//	        sub := c.feed.Subscribe()
//	        defer sub.Close()
//	        for {
//	            select {
//	            case p := <-sub.C:
//	                emit(p)
//	            case <-sctx.Done():
//	                return nil
//	            }
//	        }
//	    }, func(s State, p Price) (State, error) {
//	        s.Prices[p.Symbol] = p
//	        return s, nil
//	    })
//	    return s, nil
//	}
func Stream[S any, E any](
	ctx *Context,
	key string,
	run func(ctx context.Context, emit func(E)) error,
	apply func(s S, event E) (S, error),
) {
	ctx.pendingStreams = append(ctx.pendingStreams, streamStart{
		key: key,
		run: func(c context.Context, emit func(any)) error {
			return run(c, func(e E) { emit(e) })
		},
		apply: func(state any, event any, _ error) (any, error) {
			return apply(state.(S), event.(E))
		},
	})
}

// startStreams starts each queued stream for connection, replacing a running
// stream with the same key. It runs on the connection event loop, the only
// goroutine that touches connSt.streams.
func startStreams(connSt *connState, connection *session.Connection, ops []streamStart) {
	for _, op := range ops {
		if connSt.streams == nil {
			connSt.streams = make(map[string]context.CancelFunc)
		}
		if cancel, ok := connSt.streams[op.key]; ok {
			cancel()
		}
		ctx, cancel := context.WithCancel(context.Background())
		connSt.streams[op.key] = cancel
		go runStream(ctx, cancel, connection, op)
	}
}

func runStream(ctx context.Context, cancel context.CancelFunc, connection *session.Connection, op streamStart) {
	defer cancel()
	go func() {
		select {
		case <-connection.Done():
			cancel()
		case <-ctx.Done():
		}
	}()

	emit := func(event any) {
		if ctx.Err() != nil {
			return
		}
		connection.EnqueueDispatchWait(&session.DispatchRequest{
			Kind: session.KindAsyncCompletion,
			Async: &session.AsyncCompletion{
				Result: event,
				Apply: func(state any, result any, err error) (any, error) {
					// A stream replaced or closed after emit queued this event
					// must not apply it.
					if ctx.Err() != nil {
						return state, nil
					}
					return op.apply(state, result, err)
				},
			},
		})
	}

	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("stream %q panicked: %v", op.key, r)
			}
		}()
		err = op.run(ctx, emit)
	}()
	if err != nil && ctx.Err() == nil {
		slog.Warn("Stream stopped with an error",
			slog.String("component", "live_handler"),
			slog.String("stream", op.key),
			slog.Any("error", err))
	}
}
