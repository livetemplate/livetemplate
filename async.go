package livetemplate

import "context"

type asyncContinuation struct {
	work  func(ctx context.Context) (any, error)
	apply func(state any, result any, err error) (any, error)
	// from is of the Context of the action. apply can use this Context too.
	from *contextShared
}

// Async runs work off the connection event loop, then re-enters the loop to
// apply its result to the CURRENT session state and re-render this connection.
//
//   - work runs in a supervised goroutine bound to the connection's context;
//     it must NOT touch session state (it has none) — only its own inputs.
//   - apply runs ON the event loop against the latest state at completion time
//     (exactly like a dispatched action), so it composes safely with any edits
//     that landed during the async window. It should mutate only the fields it owns.
//   - If the connection closes first, work is cancelled and apply never runs. Shutdown closes it
//     too, at each restart. So work that must end belongs in the action or in a background job.
//   - If the action returns an error, work does not start.
//
// Call it in an action, in the method for the end of an upload, in OnConnect or in Mount. In
// every other place, core does not start work, and the log has a warning.
//
// If the page has no WebSocket, the answer to the action waits for work and apply, and has the
// result. apply can then use Redirect, SetCookie and SetFlash of ctx.
//
// In Mount, it loads slow data after the browser shows the page. Mount needs no guard: if it runs
// again, its last run decides which work counts. A page load of a browser starts no work, because
// Mount runs again for the connection. In each other HTTP request, work and apply are a part of
// Mount, as a direct call is: for a robot, for curl, and for each action over HTTP. The same is so
// if a page connects again, so it keeps its data until then. The work of OnConnect goes on until
// its connection ends.
func Async[S any, R any](
	ctx *Context,
	work func(context.Context) (R, error),
	apply func(s S, result R, err error) (S, error),
) {
	if ctx.shared.isLate(lateAsync) {
		return
	}
	ctx.pendingAsync = append(ctx.pendingAsync, asyncContinuation{
		work: func(ctx context.Context) (any, error) {
			return work(ctx)
		},
		apply: func(state any, result any, err error) (any, error) {
			s := state.(S)
			var r R
			if result != nil {
				r = result.(R)
			}
			return apply(s, r, err)
		},
		from: ctx.shared,
	})
}
