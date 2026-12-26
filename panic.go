package livetemplate

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
)

// errPanicked is what a call of the app returns after a panic. The user can see its text.
// The log already has the panic, so nobody logs this error again.
var errPanicked error = panicError{}

type panicError struct{}

func (panicError) Error() string { return "An error occurred. Please try again." }

func isPanic(err error) bool { return errors.Is(err, errPanicked) }

// called runs code of the app: the controller, a function of an option, the SessionStore
// or the broadcaster. A panic goes to the log, and is errPanicked for the caller. what
// names the code in the log.
func called(what string, call func() error) (err error) {
	defer caught(&err, what, false)
	return call()
}

// calledInRequest is called for an HTTP request, where http.ErrAbortHandler tells net/http
// to give no answer.
func calledInRequest(what string, call func() error) (err error) {
	defer caught(&err, what, true)
	return call()
}

// called runs code of the app that gets c.
func (c *Context) called(what string, call func() error) (err error) {
	defer caught(&err, what, c.shared != nil && c.shared.inRequest)
	return call()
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
