package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
)

// errPanicked is what a call of the app returns after a panic. The user can see its text.
// The log already has the panic, so nobody logs this error again.
var errPanicked error = panicError{}

type panicError struct{}

func (panicError) Error() string { return "An error occurred. Please try again." }

// isPanic is false for a joined error in which one part is no panic, because nobody
// logged this part.
func isPanic(err error) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		parts := joined.Unwrap()
		return len(parts) > 0 && !slices.ContainsFunc(parts, func(part error) bool { return !isPanic(part) })
	}
	return err == errPanicked || err != nil && isPanic(errors.Unwrap(err))
}

// called runs code of the app: the controller, a function of an option, the SessionStore
// or the broadcaster. A panic goes to the log, and is errPanicked for the caller. what
// names the code in the log.
func called(what string, call func() error) (err error) {
	defer caught(&err, what, false)
	return readable(call())
}

// calledInRequest is called for an HTTP request, where http.ErrAbortHandler tells net/http
// to give no answer.
func calledInRequest(what string, call func() error) (err error) {
	defer caught(&err, what, true)
	return readable(call())
}

// called runs code of the app that gets c.
func (c *Context) called(what string, call func() error) (err error) {
	defer caught(&err, what, c.shared != nil && c.shared.inRequest)
	return readable(call())
}

// readable returns err, or panics if its text does, as the one of a nil *MyError can.
func readable(err error) error {
	if err != nil {
		_ = err.Error()
	}
	return err
}

// logFailed writes a failed call of the app to the log. A panic is there already.
func logFailed(level slog.Level, text string, err error, attrs ...any) {
	if err != nil && !isPanic(err) {
		attrs = append([]any{slog.String("component", "live_handler")}, append(attrs, slog.Any("error", err))...)
		slog.Log(context.Background(), level, text, attrs...)
	}
}

func caught(err *error, what string, inRequest bool) {
	r := recover()
	if r == nil {
		return
	}
	if inRequest && r == http.ErrAbortHandler {
		panic(r)
	}
	slog.Error("Recovered from a panic",
		slog.String("component", "live_handler"),
		slog.String("call", what),
		slog.String("panic", fmt.Sprint(r)),
		slog.String("stack", string(debug.Stack())))
	*err = errPanicked
}

const pubSubCall = "PubSubBroadcaster"
