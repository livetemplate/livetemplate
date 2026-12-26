package livetemplate

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"

	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/session"
)

// turnCause says why a page changes.
type turnCause uint8

const (
	causeAction  turnCause = iota // the browser sent an action
	causeLink                     // the browser follows a link to the same page
	causePush                     // Publish or TriggerAction
	causeRemount                  // LiveHandler.Remount
	causeSync                     // a different tab changed a lvt:"persist,sync" field
	causeAsync                    // the work of an Async ended
	causeStream                   // a Stream has an event
	causeFull                     // the browser asks for the full page
)

// causeRules says what a cause does.
type causeRules struct {
	name       string // in the log
	mounts     bool   // it runs Mount
	guard      bool   // the action guard can refuse it
	clears     bool   // it clears the old errors of the page
	schema     bool   // ValidateForm knows the form
	topicCheck bool   // a check of a topic gets the request
	reply      bool   // its update answers a message of this browser
	errorShown bool   // the page shows the error of the method

	// What the method can ask for.
	publish, tabSync, async, streams bool

	inside string  // says in the log where Publish and Async do nothing
	failed string  // the line in the log if the method fails, or ""
	unsent logLine // if the update cannot go out
}

type logLine struct {
	level slog.Level
	text  string
}

const insideDispatched = "inside a dispatched action"

var (
	replyUnsent = logLine{slog.LevelError, "WebSocket write failed"}
	pushUnsent  = logLine{slog.LevelWarn, "sendUpdate failed during dispatched action"}
)

// causes is the table of all causes. A save has no column, because each method that
// works is saved.
var causes = [...]causeRules{
	causeAction: {name: "action", guard: true, clears: true, schema: true, topicCheck: true, reply: true, errorShown: true,
		publish: true, tabSync: true, async: true, streams: true, unsent: replyUnsent},
	causeLink: {name: "navigate", mounts: true, clears: true, schema: true, topicCheck: true, reply: true, errorShown: true,
		publish: true, tabSync: true, streams: true, unsent: replyUnsent},
	causePush: {name: "push", clears: true, schema: true,
		streams: true, inside: insideDispatched, failed: "Dispatched action failed", unsent: pushUnsent},
	causeRemount: {name: "Remount", mounts: true, clears: true, schema: true, topicCheck: true,
		streams: true, inside: insideDispatched, failed: "Dispatched action failed", unsent: pushUnsent},
	causeSync: {name: "Sync", mounts: true, clears: true, schema: true, topicCheck: true,
		streams: true, inside: insideDispatched, failed: "Dispatched action failed", unsent: pushUnsent},
	causeAsync: {name: "Async",
		tabSync: true, failed: "Async apply failed", unsent: logLine{slog.LevelWarn, "sendUpdate failed during Async completion"}},
	causeStream: {name: "Stream",
		tabSync: true, failed: "Stream apply failed", unsent: logLine{slog.LevelWarn, "sendUpdate failed during Stream completion"}},
	causeFull: {name: "full page",
		reply: true, unsent: logLine{slog.LevelError, "Failed to send the full page"}},
}

// livePage is a page that a browser shows now.
type livePage struct {
	*connState
	h       *liveHandler
	page    *Page
	conn    *session.Connection
	uploads uploadRegistry
	request *http.Request // for the check of a topic
}

// turn is one change of a page.
type turn struct {
	cause turnCause
	ctx   context.Context
	msg   message                  // from the browser or from the server
	done  *session.AsyncCompletion // for causeAsync and causeStream
	tr    *updateTrace
}

func (t *turn) rules() *causeRules { return &causes[t.cause] }

// attrs name the turn in the log.
func (t *turn) attrs(more ...any) []any {
	attrs := []any{slog.String("component", "live_handler")}
	if t.msg.Action != "" {
		attrs = append(attrs, slog.String("action", t.msg.Action))
	}
	return append(attrs, more...)
}

// outcome is what a turn leaves for the update.
type outcome struct {
	err     error // of the method
	silent  bool  // the browser gets nothing
	reply   *ResponseMetadata
	resets  []string // see Context.ResetField
	async   []asyncContinuation
	streams []streamStart
}

// run changes the data of the page, saves it and publishes. It writes nothing to the
// browser. message then makes the update, and start begins the work that the method asked
// for. A transport reads the message before run, and sends the update after message.
func (p *livePage) run(t *turn) (res outcome) {
	does := t.rules()
	if does.clears {
		p.clearErrors()
	}
	if t.cause != causeFull {
		p.runMethod(t, &res)
	}
	if does.reply {
		res.reply = p.reply(t.msg.Action)
	}
	return res
}

func (p *livePage) runMethod(t *turn, res *outcome) {
	ts := tabSync{h: p.h, connSt: p.connState}
	if t.rules().tabSync {
		ts = p.h.beginTabSync(p.connState, connectPath(p.conn), p.conn)
	}
	if t.cause == causeSync {
		if !p.h.syncFromStore(p.connState) {
			res.silent = true
			return
		}
		ts.taken, p.savedSync = p.h.persistedFields(p.groupID, p.state)
		p.conn.State = p.state // keep the stored fields even if Mount fails
	}

	ctx, next, err := p.call(t)
	if errors.Is(err, errStreamSuperseded) {
		res.silent = true
		return
	}
	if res.err = err; err != nil {
		p.fail(t, res)
		if res.silent {
			return
		}
	} else {
		p.state, p.conn.State = next, next
		ts.persist(t.ctx)
	}
	if t.done != nil {
		res.resets = (*fieldResets)(t.done.Resets).take()
		return
	}
	res.resets = ctx.fieldResets().take()
	p.takeWork(t, ctx, res)
}

// call runs the method of the cause.
func (p *livePage) call(t *turn) (ctx *Context, next any, err error) {
	does := t.rules()
	if done := t.done; done != nil {
		err = called(does.name, func() (err error) {
			next, err = done.Apply(p.state, done.Result, done.Err)
			return err
		})
		return nil, next, err
	}
	ctx, own := p.context(t)
	switch {
	case does.mounts:
		next, err = p.remount(ctx, t.msg.Data, does.name)
	case does.guard:
		next, err = p.h.dispatchFromClient(p.state, ctx)
	default:
		next, err = p.h.dispatch(p.state, ctx)
	}
	own.ended()
	return ctx, next, err
}

// context makes the Context of a method.
func (p *livePage) context(t *turn) (*Context, *localSession) {
	does := t.rules()
	c := NewContext(t.ctx, t.msg.Action, t.msg.Data)
	c.submitter = t.msg.Submitter
	c.userID, c.groupID = p.conn.UserID, p.groupID
	c.connectReq = p.conn.Request
	c.flashSetter = p.connState
	if does.mounts {
		// As at connect time, so IsNewConnect and IsReconnect answer as they did then.
		c.action, c.connectKind = "", p.connectKind
	}
	if does.schema {
		c.formSchema = p.h.config.Template.formSchema
	}
	var request *http.Request
	if does.topicCheck {
		request = p.request
	}
	c.topicSub = p.h.topicSubscriberFor(p.conn, request)

	var own *localSession
	if does.reply {
		own = newCallerSession(p.h, p.conn, t.msg.N)
		c.uploads = p.uploads
	} else {
		// The method of a push can also call TriggerAction. Each call goes through the loop
		// of a connection, so only a method that calls itself again has no end. The log has it.
		own = newLocalSessionFromDispatched(p.h, p.groupID)
	}
	c.session = own
	return c, own
}

// remount runs Mount again on a live connection. data are the query parameters of a
// link, or those of the last Mount.
func (p *livePage) remount(ctx *Context, data map[string]interface{}, via string) (interface{}, error) {
	start := p.h.metrics.Now()
	next, err := callMount(p.h.config.Controller, p.state, ctx)
	p.h.recordAction(start, err)
	if err == nil {
		p.mountData = maps.Clone(data) // Mount may change ctx.Data() later
	}
	if dropped := ctx.pendingAsyncOps(); len(dropped) > 0 {
		slog.Warn("Async() calls in Mount are ignored (Async is only supported inside action handlers)",
			slog.String("component", "live_handler"),
			slog.String("via", via),
			slog.Int("dropped", len(dropped)))
	}
	return next, err
}

// fail keeps the old data. The error goes to the page or to the log.
func (p *livePage) fail(t *turn, res *outcome) {
	does := t.rules()
	if does.failed != "" && !errors.Is(res.err, ErrMethodNotFound) && !isPanic(res.err) {
		slog.Warn(does.failed, t.attrs(slog.String("group_id", p.groupID), slog.Any("error", res.err))...)
	}
	if does.errorShown {
		p.setErrors(actionErrors(res.err))
	} else {
		// The result of an Async also ends "Loading" with an error.
		res.silent = t.done == nil
	}
}

// takeWork publishes, and keeps the work of the method for start.
func (p *livePage) takeWork(t *turn, ctx *Context, res *outcome) {
	does := t.rules()
	if pubs := ctx.pendingTopicPublishes(); res.err == nil && does.publish {
		p.h.processTopicPublishes(p.conn, pubs)
	} else if res.err == nil && len(pubs) > 0 {
		// Every subscriber runs the action, so each could publish it again.
		slog.Error("Publish calls "+does.inside+" are ignored (prevents broadcast storms)",
			t.attrs(slog.Int("dropped_count", len(pubs)))...)
	}
	if ops := ctx.pendingAsyncOps(); does.async {
		res.async = ops
	} else if len(ops) > 0 {
		slog.Warn("Async() calls "+does.inside+" are ignored (Async is only supported inside action handlers)",
			t.attrs(slog.Int("dropped", len(ops)))...)
	}
	if does.streams {
		res.streams = ctx.pendingStreamOps()
	}
}

// message makes the update of a turn.
func (p *livePage) message(t *turn, res *outcome) ([]byte, send.Cause, error) {
	switch t.cause {
	case causeAction, causeLink:
		p.page.pending = len(res.async) > 0
	case causeAsync:
		p.page.pending = false
	}
	cause := send.Cause{Reply: res.reply, Answers: t.msg.N, Reset: res.resets}
	msg, err := p.page.update(p.state, p.getMessages(), cause, t.tr)
	return msg, cause, err
}

// start begins the work that the method asked for. It comes after the update, so that the
// browser shows "Loading" before the result.
func (p *livePage) start(t *turn, res *outcome) {
	for _, work := range res.async {
		spawnAsyncWork(p.conn, work, t.msg.N)
	}
	startStreams(p.connState, p.conn, res.streams)
}

// turn is the way of each change of the page over a WebSocket. It returns false when the
// connection must end, because the reply cannot go out. If the browser is gone, it returns
// true: the clicks that core already has still run, and the reader then ends the loop.
func (s *socket) turn(t *turn) bool {
	res := s.live.run(t)
	if res.silent {
		return true
	}
	does := t.rules()
	if !does.reply {
		t.tr = newTrace(s.h.config.Template, "websocket", "Push")
	}
	if err := s.send(t, &res); err != nil {
		ends := t.cause == causeAction || t.cause == causeLink
		if !ends || !errors.Is(err, session.ErrConnectionClosed) {
			slog.Log(t.ctx, does.unsent.level, does.unsent.text, t.attrs(slog.Any("error", err))...)
			if ends {
				return false
			}
		}
	}
	s.live.start(t, &res)
	return true
}

// send makes the update of a turn and gives it to the connection.
func (s *socket) send(t *turn, res *outcome) error {
	defer t.tr.finish()
	t.tr.on(s.connection.Serial)
	write := s.connection.Send
	if res.reply != nil {
		write = s.connection.Reply
	}
	msg, cause, err := s.live.message(t, res)
	return deliver(s.connection, write, msg, err, cause, t.tr)
}
