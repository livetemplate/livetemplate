package livetemplate

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"strings"

	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/session"
)

// turnCause says why a page changes.
type turnCause uint8

const (
	causeAction  turnCause = iota // the browser sent an action
	causeLink                     // the browser follows a link to the same page
	causeUpload                   // the browser sent the last part of an upload
	causePush                     // Publish or TriggerAction
	causeRemount                  // LiveHandler.Remount
	causeSync                     // a different tab changed a lvt:"persist,sync" field
	causeAsync                    // the work of an Async ended
	causeStream                   // a Stream has an event
	causeFull                     // the browser asks for the full page
)

// clearedErrors says which old errors of the page a cause clears.
type clearedErrors uint8

const (
	clearsNone clearedErrors = iota
	clearsOwn                // those of the last upload
	clearsAll
)

// causeRules says what a cause does.
type causeRules struct {
	name       string // in the log
	mounts     bool   // it runs Mount
	guard      bool   // the action guard can refuse it
	clears     clearedErrors
	schema     bool // ValidateForm knows the form
	topicCheck bool // a check of a topic gets the request
	reply      bool // its update answers a message of this browser
	errorShown bool // the page shows the error of the method

	// What the method can ask for.
	publish, tabSync, async, streams bool

	failed string  // the line in the log if the method fails, or ""
	unsent logLine // if the update cannot go out
}

type logLine struct {
	level slog.Level
	text  string
}

var (
	replyUnsent = logLine{slog.LevelError, "WebSocket write failed"}
	pushUnsent  = logLine{slog.LevelWarn, "sendUpdate failed during dispatched action"}
)

// causes is the table of all causes. A save has no column, because each method that
// works is saved.
var causes = [...]causeRules{
	causeAction: {name: "action", guard: true, clears: clearsAll, schema: true, topicCheck: true, reply: true, errorShown: true,
		publish: true, tabSync: true, async: true, streams: true, unsent: replyUnsent},
	causeLink: {name: "navigate", mounts: true, clears: clearsAll, schema: true, topicCheck: true, reply: true, errorShown: true,
		publish: true, tabSync: true, streams: true, unsent: replyUnsent},
	causeUpload: {name: "end of an upload", guard: true, clears: clearsOwn, topicCheck: true, reply: true, errorShown: true,
		publish: true, tabSync: true, async: true, streams: true, failed: "Upload action failed", unsent: logLine{slog.LevelWarn, "Failed to send tree update after upload"}},
	causePush: {name: "push", schema: true,
		streams: true, failed: "Dispatched action failed", unsent: pushUnsent},
	causeRemount: {name: "Remount", mounts: true, schema: true, topicCheck: true,
		streams: true, failed: "Dispatched action failed", unsent: pushUnsent},
	causeSync: {name: "Sync", mounts: true, schema: true, topicCheck: true,
		streams: true, failed: "Dispatched action failed", unsent: pushUnsent},
	causeAsync: {name: "Async", errorShown: true,
		tabSync: true, failed: "Async apply failed", unsent: logLine{slog.LevelWarn, "sendUpdate failed during Async completion"}},
	causeStream: {name: "Stream",
		tabSync: true, failed: "Stream apply failed", unsent: logLine{slog.LevelWarn, "sendUpdate failed during Stream completion"}},
	causeFull: {name: "full page",
		reply: true, unsent: logLine{slog.LevelError, "Failed to send the full page"}},
}

// livePage is a page that a browser shows now. An HTTP request with an action makes one
// for itself.
type livePage struct {
	*connState
	h       *liveHandler
	page    *Page               // over HTTP, only message needs it
	conn    *session.Connection // nil over HTTP
	out     outlet              // conn, or the request of an action that came over HTTP
	uploads uploadRegistry
	userID  string
	path    string
	opened  *openRequest // for Context.ConnectRequest

	request *http.Request       // for the check of a topic; over HTTP also for Redirect and the cookies
	browser context.Context     // over HTTP, it ends when nobody waits for the answer
	w       http.ResponseWriter // nil on a WebSocket, if the action did not come over HTTP
	waited  *postedAction       // over HTTP, the action waited for a WebSocket that closed
	beside  *session.Connection // over HTTP, the WebSocket of the page, which was busy

	kept  *keptAnswer // over HTTP, if the action has a number
	tab   tabKey      // over HTTP, without a WebSocket, see httpTabs
	shows uint64      // the number of the answer that this tab shows
	since uint64      // the last answer before this request loaded its data
}

// socket gives the WebSocket of the page, or nil.
func (p *livePage) socket() *session.Connection { return cmp.Or(p.conn, p.beside) }

// livePage gives the page of a WebSocket.
func (h *liveHandler) livePage(connSt *connState, uploads uploadRegistry, conn *session.Connection, upgrade *http.Request) livePage {
	page, _ := conn.Page.(*Page)
	return livePage{
		connState: connSt, h: h, page: page, conn: conn, out: conn, uploads: uploads,
		userID: conn.UserID, path: conn.Path, opened: connSt.opened, request: upgrade,
	}
}

// turn is one change of a page.
type turn struct {
	cause    turnCause
	ctx      context.Context
	msg      message                  // from the browser or from the server
	done     *session.AsyncCompletion // for causeAsync and causeStream
	fields   []string                 // for causeSync, see syncFromStore
	noMethod bool                     // only the errors of the page can change
	errs     map[string]string        // what is already wrong before the method, by field
	tr       *updateTrace
	reads    *readFields    // of the method, if msg.Reads
	end      *sessionEnd    // of the method, or nil
	ofMount  bool           // for causeAsync: Mount asked for the work
	full     bool           // Mount does its work itself, because the work that ran is too old
	signal   bool           // for causeRemount: a Changed woke the page
	ofFile   *contextShared // of OnUpload, which ran before the method, or nil
}

func (t *turn) rules() *causeRules { return &causes[t.cause] }

// attrs name the turn in the log.
func (t *turn) attrs(more ...any) []any {
	component := "live_handler"
	if t.cause == causeUpload {
		component = "upload_handler"
	}
	attrs := []any{slog.String("component", component)}
	if t.msg.Action != "" {
		attrs = append(attrs, slog.String("action", t.msg.Action))
	}
	return append(attrs, more...)
}

// outcome is what a turn leaves for the update.
type outcome struct {
	err     error             // of the method
	errs    map[string]string // what the page shows, by field
	silent  bool              // the browser gets nothing
	to      *redirect         // the browser opens this address
	address string            // see send.UpdateResponse.Address
	reply   *ResponseMetadata
	order   uint64              // over HTTP, see send.UpdateResponse.Order
	resets  []string            // see Context.ResetField
	events  *[]send.PushedEvent // see Context.Push
	async   []asyncContinuation
	streams []streamStart
}

// worked says that the method did its work, and that the browser sent nothing wrong.
func (o *outcome) worked() bool { return o.err == nil && len(o.errs) == 0 }

// isNotFound says that the action guard refused with ErrNotFound. Over HTTP, this is status 404.
func (o *outcome) isNotFound() bool {
	refused := (*actionRefusedError)(nil)
	return errors.As(o.err, &refused) && errors.Is(o.err, ErrNotFound)
}

// run changes the data of the page, saves it and publishes. It writes nothing to the
// browser. message then makes the update, and start begins the work that the method asked
// for. A transport reads the message before run, and sends the update after message.
func (p *livePage) run(t *turn) (res outcome) {
	if t.cause == causeAsync {
		if p.page == nil {
			// Over HTTP, see workInRequest.
		} else if t.ofMount = p.page.mount.took(t.done); !t.ofMount { // first, so that no fault leaves "Loading" on the page
			p.page.working--
		} else if p.page.mount.stale { // the result goes away, and Mount asks again from the new data
			t.cause, t.ctx, t.msg.Data = causeRemount, p.asyncContext(), p.mountData
			t.done, t.ofMount, t.full = nil, false, true
		}
	}
	does := t.rules()
	if t.cause == causeAction && t.msg.Dialog && !HasActionMethod(p.h.config.Controller, p.state, t.msg.Action) {
		t.tr = nil // the page stays as it is, so there is no update to record
		return outcome{err: errNoAction, reply: &ResponseMetadata{Success: true, Action: t.msg.Action, NoMethod: true}}
	}
	if p.w != nil && p.conn != nil && !does.mounts {
		p.clearAllFlash() // of an earlier action, because a flash of an action over HTTP is for one answer
	}
	if does.clears == clearsAll {
		p.clearErrors()
	}
	res.errs = t.errs
	if !t.noMethod {
		t.tr.before(p.state)
		p.runMethod(t, &res)
		if t.ofFile != nil {
			t.ofFile.dropEvents("OnUpload")
			res.to = cmp.Or(res.to, t.ofFile.to)
		}
		if res.silent {
			res.to = nil // a push failed: the user did nothing, and the page stays as it is
		}
		t.tr.after(p.state)
	}
	if does.clears == clearsOwn {
		p.setUploadErrors(res.errs)
		res.reply = &ResponseMetadata{Success: len(res.errs) == 0, Errors: res.errs, Action: t.msg.Action}
		return res
	}
	p.setErrors(res.errs)
	if does.reply {
		res.reply = p.reply(t.msg.Action)
	}
	return res
}

func (p *livePage) runMethod(t *turn, res *outcome) {
	ts := tabSync{h: p.h, connSt: p.connState}
	if t.rules().tabSync && !t.ofMount { // else two tabs could make each other run Mount again forever
		ts = p.h.beginTabSync(p)
	}
	shown := p.state
	if t.cause == causeSync {
		if !p.h.syncFromStore(p.connState, t.fields...) {
			res.silent = true
			return
		}
		p.keep(p.state) // also if Mount fails
	}

	before := p.state
	ctx, next, err := p.call(t)
	if err == nil && t.rules().mounts {
		next, err = p.inMount(t, ctx, shown, next)
	}
	if t.rules().mounts {
		p.h.endMount(&p.topics, err == nil)
	}
	over := p.startOver(before, t.end, true)
	if errors.Is(err, errStreamSuperseded) {
		res.silent = true
		return
	}
	if p.page != nil && p.page.mount.left > 0 && p.changedData(t, shown, err) {
		p.page.mount.stale = true
	}
	if res.err = err; err != nil {
		p.fail(t, res)
	} else {
		t.tr.result("r6", "The method returned no error.")
		p.keep(next)
	}
	// The answer has the own change of an action. Not after a redirect, which loads a page.
	if ctx != nil && ctx.shared.page.wrote.Load() && over == 0 && ctx.shared.to == nil {
		ctx.shared.to, _ = p.refresh(t)
	}
	if err == nil {
		if over != 0 { // a tab sync would close the other tabs before the answer
			p.h.saveFields(t.ctx, p.connState, nil)
		} else {
			ts.persist(t.ctx)
		}
	}
	if t.done != nil {
		from, _ := t.done.From.(*contextShared)
		res.resets, res.events, res.to = from.takeLate(err == nil)
		if res.to != nil && t.ofMount {
			res.to.replaces = true
		}
		return
	}
	res.resets, res.events, res.to = ctx.fieldResets().take(), ctx.shared.events.Swap(nil), ctx.shared.to
	if res.to != nil && t.rules().mounts {
		res.to.replaces = true
	}
	if err == nil { // after an error, nothing else that the method asked for happens
		p.takeWork(t, ctx, res)
	}
	ctx.shared.ended.Store(true)
}

// refresh runs Mount again in the turn of a method that changed what its page reads.
// Over HTTP, the request does the work of Mount. If Mount fails, the page keeps its data. It
// returns the address to open, if there is one: Mount redirects, or the user must not see the page
// any more. For a page with a WebSocket, the loop does the second.
func (p *livePage) refresh(t *turn) (to *redirect, err error) {
	again := &turn{cause: causeRemount, ctx: p.request.Context(), msg: message{Action: actionRemount, N: t.msg.N, Data: p.mountData}, signal: true}
	before := p.state
	ctx, next, err := p.call(again)
	switch {
	case err != nil:
	case p.conn == nil:
		next, err = ctx.finishWork(p.reads.workContext(ctx.Context, ctx.shared.page.depth), next)
	default:
		next, err = p.inMount(again, ctx, before, next)
	}
	p.h.endMount(&p.topics, err == nil)
	if p.startOver(before, again.end, true) != 0 {
		t.end = again.end // the other tabs close after the answer
	}
	to = ctx.shared.to
	if err == nil {
		p.keep(next)
		if p.conn != nil && to == nil {
			p.page.mount.mounted(ctx.pendingAsyncOps(), t.msg.N, ctx.shared.page.depth, false)
			startStreams(p.connState, p.conn, ctx.pendingStreamOps(), 0, true)
		}
	}
	ctx.shared.ended.Store(true)
	if to != nil {
		to.replaces = true
	} else if isGone(err) && p.socket() == nil {
		to = p.ownAddress()
	}
	return to, err
}

// changedData reports whether a turn can have changed the data from which the work of Mount
// started. Each method that ran counts, also one with an error, because it can change a map or a
// slice of the state in place. The Mount of a link, a Remount or a tab sync is for inMount and
// mounted. But a tab sync keeps the new fields also if its Mount fails.
func (p *livePage) changedData(t *turn, shown any, err error) bool {
	if t.rules().mounts {
		return err != nil && t.cause == causeSync && !reflect.DeepEqual(shown, p.state)
	}
	var refused *actionRefusedError
	return !t.ofMount && err != errNoAction && !errors.As(err, &refused)
}

// keep takes new data, which the browser does not show yet.
func (p *livePage) keep(state any) {
	if p.conn != nil {
		p.conn.SetState(p.state, state)
	}
	p.state = state
	p.followLeft()
	if p.conn != nil {
		p.page.behind = true
	}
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
		next, err = p.remount(ctx, t.msg.Data, t.signal)
	default:
		next, err = p.h.dispatch(p.state, ctx, does.guard)
		if does.guard { // an action of a client
			t.tr.ran(p.h, ctx.Action(), err)
		}
	}
	own.ended()
	return ctx, next, err
}

// context makes the Context of a method.
func (p *livePage) context(t *turn) (*Context, *localSession) {
	does := t.rules()
	c := NewContext(t.ctx, t.msg.Action, t.msg.Data)
	c.submitter = t.msg.Submitter
	c.userID, c.groupID = p.userID, p.groupID
	c.connectReq = p.opened
	c.flashSetter = p.connState
	c.shared.hasHandler = true
	c.shared.page.of = &p.reads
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
	c.topicSub = p.h.topicSubscriberFor(&p.topics, request, does.mounts)

	if does.reply {
		c.uploads = p.uploads
	}
	if p.w != nil && !t.signal { // as the Mount before an action, which has no response
		c = p.h.withHTTP(c, p.w, p.request)
	}
	if t.msg.Reads {
		t.reads = c.data.noteReads()
	}
	own := p.session(t).of(p.connState)
	c.session = own
	where := endsInAction
	if does.mounts {
		p.ended = p.ended && t.cause != causeLink // a link is a new visit
		where = p.mountEnds()
	}
	t.end = c.shared.canEnd(p.h, where)
	return c, own
}

func (p *livePage) session(t *turn) *localSession {
	switch {
	case p.socket() == nil:
		return newLocalSession(p.h, p.groupID)
	case t.rules().reply:
		return newCallerSession(p.h, p.socket(), t.msg.N)
	default:
		// The method of a push can also call TriggerAction. Each call goes through the loop
		// of a connection, so only a method that calls itself again has no end. The log has it.
		return newLocalSessionFromDispatched(p.h, p.groupID)
	}
}

// remount runs Mount again on a live connection. data are the query parameters of a
// link, or those of the last Mount. signal says that a Changed is why it runs.
func (p *livePage) remount(ctx *Context, data map[string]interface{}, signal bool) (interface{}, error) {
	start := p.h.metrics.Now()
	next, err := p.reads.mount(p.h, p.state, ctx, signal)
	p.h.recordAction(start, err)
	if err == nil {
		p.mountData = maps.Clone(data) // Mount may change ctx.Data() later
	}
	return next, err
}

// fail keeps the old data. The error goes to the page or to the log.
func (p *livePage) fail(t *turn, res *outcome) {
	does := t.rules()
	if res.err == errNoAction {
		p.noAction(t, res)
		return
	}
	if p.page != nil {
		p.page.behind = true // the method can have changed a map or a slice of the old data
	}
	if does.failed != "" && !isPanic(res.err) {
		slog.Warn(does.failed, t.attrs(slog.String("group_id", p.groupID), slog.Any("error", res.err))...)
	}
	var refused *actionRefusedError
	switch { // the record has no text of the app
	case errors.As(res.err, &refused):
		t.tr.result("r3", "")
	case isPanic(res.err):
		t.tr.result("r5", "The method had a panic.")
	default:
		t.tr.result("r5", "The method returned an error.")
	}
	// An error of a Mount does not end the work, which is of the last Mount that worked. A refused
	// topic does. A Mount that did its work itself has no other work.
	_, isRefused := refusalOf(res.err)
	if waited := does.mounts && (t.full || isRefused) && p.page.mount.end(); does.errorShown || waited {
		err := res.err
		var missing *DispatchError
		if m := findFieldErrorMap(err); len(m) > 0 {
			err = m
		} else if errors.As(err, &missing) { // of DispatchWithState, and its text names a type
			slog.Warn("DispatchWithState found no method", t.attrs(slog.Any("error", err))...)
			err = errNoAction
		}
		errs := actionErrors(err)
		for field, text := range t.errs {
			if _, ok := errs[field]; !ok {
				errs[field] = text
			}
		}
		res.errs = errs
	} else {
		res.silent = true
	}
}

// noAction is for an action without a method. The page did not choose some names. For
// these, the app needs no method, and all is well.
func (p *livePage) noAction(t *turn, res *outcome) {
	name := t.msg.Action
	if t.cause == causePush || t.cause == causeUpload || name == defaultFormAction || p.h.isUploadComplete(name) {
		t.tr.result("r2", "")
		res.silent = t.cause == causePush
		return
	}
	t.tr.result("r1", "")
	slog.Warn("No method has the name of the action",
		slog.String("component", "live_handler"),
		slog.String("action", name[:min(len(name), maxLoggedAction)]))
	res.errs = actionErrors(res.err)
	maps.Copy(res.errs, t.errs)
}

// maxLoggedAction is how much of a name without a method the log gets. A browser can send
// any name.
const maxLoggedAction = 100

// isUploadComplete reports whether the client sends this action after the files of a field.
func (h *liveHandler) isUploadComplete(action string) bool {
	field, isUpload := strings.CutPrefix(action, "upload_")
	field, isComplete := strings.CutSuffix(field, "_complete")
	_, declared := h.config.UploadConfigs[field]
	return isUpload && isComplete && declared
}

// takeWork publishes, and keeps the work of the method for start.
func (p *livePage) takeWork(t *turn, ctx *Context, res *outcome) {
	does := t.rules()
	p.dropLate(ctx)
	if pubs := ctx.pendingTopicPublishes(); len(pubs) == 0 {
		// Nothing to do.
	} else if does.publish {
		p.h.processTopicPublishes(p.socket(), pubs)
	} else {
		// Every subscriber runs the action, so each could publish it again.
		slog.Error("Publish calls inside a dispatched action are ignored (prevents broadcast storms)",
			t.attrs(slog.Int("dropped_count", len(pubs)))...)
	}
	ops := ctx.pendingAsyncOps()
	if p.socket() == nil {
		res.async = ops
		if n := len(ctx.pendingStreamOps()); n > 0 {
			slog.Warn("Stream() calls are ignored in an action over HTTP, because the page has no WebSocket",
				t.attrs(slog.Int("dropped", n))...)
		}
		return
	}
	if does.mounts && res.to == nil {
		p.page.mount.mounted(ops, t.msg.N, ctx.shared.page.depth, t.cause == causeLink)
	} else if does.async || res.to != nil { // see dropWork
		res.async = ops
	} else if len(ops) > 0 {
		slog.Warn("Async() calls inside a dispatched action are ignored (Async is only supported inside action handlers)",
			t.attrs(slog.Int("dropped", len(ops)))...)
	}
	if does.streams {
		res.streams = ctx.pendingStreamOps()
	}
}

// message makes the update of a turn.
func (p *livePage) message(t *turn, res *outcome) ([]byte, send.Cause, error) {
	if p.conn != nil && p.conn.Behind.Load() {
		p.conn.Behind.Store(false)
		p.page.forget()
	}
	p.page.pending = p.page.isLoading() || len(res.async) > 0
	cause := send.Cause{Reply: res.reply, Answers: t.msg.N, Reset: res.resets, Push: res.events, Order: res.order, Address: res.address}
	if p.renewed {
		page := p.token
		page.hasEnded, p.renewed = p.ended, false
		cause.Page = page.String()
	}
	if t.msg.Reads && res.reply != nil {
		if cause.Read = t.reads.take(); cause.Read == nil {
			cause.Read = []string{} // no method ran, so the app read no field
		}
	}
	if res.reply != nil && res.reply.NoMethod { // over HTTP, a render would remove the errors of the page
		msg, err := p.page.encode(changes{tree: &treeNode{}}, cause, nil)
		return msg, cause, err
	}
	msg, err := p.page.update(p.state, p.getMessages(), cause, t.tr)
	if err == nil && p.conn != nil {
		p.page.shown = p.state
	}
	return msg, cause, err
}

// start begins the work that the method asked for. It comes after the update, so that the
// browser shows "Loading" before the result.
func (p *livePage) start(t *turn, res *outcome) {
	t.endValues()
	if len(res.async)+len(res.streams) > 0 {
		p.conn.WriteNow()
	}
	for _, work := range res.async {
		p.page.working++
		spawnAsyncWork(p.asyncContext(), p.conn, work, t.msg.N)
	}
	p.startMountWork()
	answers := t.msg.N
	if t.cause == causeLink {
		answers = 0 // the stream of a page is no result of the link to it
	}
	startStreams(p.connState, p.conn, res.streams, answers, t.signal)
}

// turn is the way of each change of the page over a WebSocket. It returns false when the
// connection must end, because the reply cannot go out. If the browser is gone, it returns
// true: the clicks that core already has still run, and the reader then ends the loop.
func (p *livePage) turn(t *turn) bool {
	p.newFlash()
	defer p.h.closeTabs(&t.end, p.groupID, p.conn)
	if !t.rules().reply {
		t.tr = newTrace(p.h.config.Template, "websocket", "Push")
	}
	res := p.settle(t)
	return p.show(t, &res)
}

// settle runs a turn of a WebSocket, and then does what follows from its Mount, or from the
// work of Mount: a new try after an error, or a new load of the page. The work of the Mount
// of the connection never loads the page again, as that Mount does not: the new page could
// get the same error, without end.
func (p *livePage) settle(t *turn) outcome {
	// The count of the work that runs or waits. The turn can end this work.
	owed := max(p.page.mount.runs, p.page.mount.depth)
	first := t.cause == causeAsync && p.page.mount.first
	res := p.run(t)
	ofWork := t.ofMount || t.full
	gone := isGone(res.err) && res.to == nil
	switch {
	case gone && ofWork && first:
		p.reads.part = true
	case gone && (ofWork || t.rules().mounts):
		closeByServer(p.conn, WSCloseSessionEnded, pageGone)
		res.silent = true
	case ofWork && res.err != nil:
		p.reads.part = true
		if p.reads.waits() {
			p.reads.failed(max(owed, p.reads.mark, 1))
		}
	case ofWork && p.page.mount.left == 0 && len(p.page.mount.next) == 0 && !p.reads.part:
		p.reads.done()
	}
	return res
}

const pageGone = "load the page again"

// show sends the update of a turn and starts the work that the method asked for.
func (p *livePage) show(t *turn, res *outcome) bool {
	defer p.loadAgain()
	does := t.rules()
	if res.silent {
		return true
	}
	if res.to != nil && p.loop != nil && p.out == outlet(p.conn) {
		if own, shown, ok := p.loop.renewed(t, res); ok {
			p.start(t, res)
			return p.show(own, shown)
		}
	}
	if err := p.send(t, res); err != nil {
		ends := t.cause == causeAction || t.cause == causeLink
		if !ends || !errors.Is(err, session.ErrConnectionClosed) {
			slog.Log(t.ctx, does.unsent.level, does.unsent.text, t.attrs(slog.Any("error", err))...)
			if ends {
				return false
			}
		}
	}
	p.start(t, res)
	return true
}

// send makes the update of a turn and gives it to the connection.
func (p *livePage) send(t *turn, res *outcome) error {
	defer func() {
		if t.tr != nil { // the checks of the record come after the write
			p.conn.WriteNow()
		}
		t.tr.finish()
	}()
	t.tr.on(p.conn.Serial)
	if res.to != nil {
		res.dropEvents(t)
		p.dropWork(t, res)
		return p.sendRedirect(t, res)
	}
	msg, cause, err := p.message(t, res)
	sent := deliver(p.conn, p.out, res.reply != nil, msg, err, cause, t.tr)
	if err != nil && (t.cause == causeAsync || t.full) {
		p.endLoading()
	}
	return sent
}

// endLoading is for the result of an Async with which the template has an error. The page
// then still says "Loading". So the browser gets the last data that worked, now without
// "Loading" and with the error. If the template also has an error with this data, the page
// stays as it is.
func (p *livePage) endLoading() {
	tr := newTrace(p.h.config.Template, "websocket", "Push").on(p.conn.Serial)
	defer tr.finish()
	messages := p.getMessages()
	messages["_general"] = pageErrorText
	msg, err := p.page.update(p.page.shown, messages, send.Cause{}, tr)
	if err != nil {
		return
	}
	p.page.behind = true
	_ = tr.send(msg, func(msg []byte) (string, error) { return p.conn.Deliver(WSTextMessage, msg, false) }) // the log has the error of the template
}
