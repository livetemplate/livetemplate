package livetemplate

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/send"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

// postedAction is an action that comes over HTTP while its page has a WebSocket, as a form
// with a file does. The body can take minutes, and other actions run in this time. After
// it, the action runs in the loop of the WebSocket, on the data that the page has then.
//
// Middleware can hold a lock or a database transaction while the request runs, and a click of
// the page can need it. So the request waits for the loop only for maxLoopWait. If the loop is
// busy for longer, the method runs beside it: in the request, after Mount, as without a
// WebSocket. The request then ends, and the loop takes what the method changed. The request
// also runs the method if its cookies are not those of the WebSocket, because it can be of a
// different person. Then the page takes nothing.
//
// The update is the next message of the WebSocket, but the request brings it: it can be
// compressed, and it arrives also if the WebSocket is dead. The WebSocket gets a short
// message in its place, with the result. So the browser knows where the update belongs, and
// what has to wait for it. If nobody waits for the request any more, the WebSocket gets the
// update itself.
type postedAction struct {
	turn    *turn
	request *http.Request
	opened  *openRequest // for Context.ConnectRequest
	w       http.ResponseWriter
	uploads uploadRegistry
	folder  *uploadFolder

	taken    atomic.Bool   // by the loop to run it, or by the request to leave
	ended    chan struct{} // the loop is ready with it
	notRun   bool          // the loop took it too late
	outcome  outcome
	over     bool // see connState.over
	answered bool // the loop wrote the answer to the request
	end      postedEnd
	refused  bool // with ErrNotFound
	isAgain  bool // the browser sent the same request before

	left       *leftForm // what the method changed, if it ran beside the loop
	endContext func()    // of such a method

	conn    *session.Connection // that runs it
	places  []string            // see changedPlaces
	partial bool                // only places changes
	onPage  bool                // the WebSocket has a message for it
	body    []byte              // the update
	place   uint64              // of the update on the WebSocket
}

// postedContext is the Context of an action that came over HTTP. It lives as long as the
// connection, like the one of a click: neither the end nor the time limit of the request
// stops an action whose body is complete. Its values are of the request until the method and
// its update end. Later they are of the connection, because a router can use its values again
// for the request of a different user. An Async and a Stream still have this Context.
type postedContext struct {
	context.Context // of the connection
	request         context.Context
	ended           atomic.Bool
}

func (c *postedContext) Value(key any) any {
	if c.ended.Load() {
		return c.Context.Value(key)
	}
	return c.request.Value(key)
}

// endValues comes before the work of the turn starts, so that this work sees no value of the
// request.
func (t *turn) endValues() {
	if ctx, ok := t.ctx.(*postedContext); ok {
		ctx.ended.Store(true)
	}
}

// postedContext makes the Context of p, and puts it into the requests that the app sees.
func (s *socket) postedContext(p *postedAction) *postedContext {
	if s.postedCtx == nil {
		var end context.CancelFunc
		s.postedCtx, end = context.WithCancel(context.WithoutCancel(s.r.Context()))
		s.atClose(end)
	}
	return &postedContext{Context: s.postedCtx, request: context.WithoutCancel(p.request.Context())}
}

// postedEnd is how an action that came over HTTP ended. The socket keeps the last ones. If a
// server closes a connection without an answer, for example after its WriteTimeout, Chrome
// sends the same request again. Then the action must not run again.
type postedEnd struct {
	n       uint64      // of the action
	address string      // of the request, because a redirect with status 307 sends the same number
	status  uint16      // of a redirect, or 0
	fault   error       // of core, or http.ErrAbortHandler
	success bool        // the method worked
	header  http.Header // the cookies and the address of a redirect
}

const keptEnds = 32

// connectionOf finds the WebSocket of the page that sent a request, or nil. The token is no
// secret, so the page must also be of the same user. The older one of two connections can
// be dead already, and nobody saw it yet.
func (h *liveHandler) connectionOf(token pageToken, userID, groupID string) (newest *session.Connection) {
	if token.id == "" {
		return nil
	}
	for _, c := range h.registry.GetByGroup(groupID) {
		if c.PageID == token.id && c.PageName == token.name && c.UserID == userID && !c.HasLeft() && !c.IsClosing.Load() &&
			(newest == nil || c.Serial > newest.Serial) {
			newest = c
		}
	}
	return newest
}

// maxLoopWait is how long a request waits for the loop of its page. It is longer than a usual
// click. While it waits, middleware can hold a lock that a click of any page needs.
var maxLoopWait = 100 * time.Millisecond // a test changes it

// run gives the action to the loop of conn and waits for its end. It returns false if the
// loop did not run it, and will not. The server has the whole body, so the action also runs if
// the browser is gone or if a time limit ends the request. From the moment that the loop takes
// the action, only its end counts, because it writes to the request.
func (p *postedAction) run(conn *session.Connection) bool {
	p.waits(true)
	p.conn = conn
	n := p.turn.msg.N
	p.isAgain = !conn.AddPosted(n)
	defer func() {
		if !p.onPage && !p.isAgain {
			conn.RemovePosted(n)
		}
	}()
	wait, end := context.WithTimeout(context.Background(), maxLoopWait)
	defer end()
	if conn.EnqueueDispatchWait(wait, &session.DispatchRequest{Posted: p}) {
		select {
		case <-p.ended:
		case <-conn.Left():
		case <-wait.Done():
		}
	}
	if p.taken.CompareAndSwap(false, true) {
		return false
	}
	<-p.ended
	if p.notRun {
		return false
	}
	p.waits(false)
	return true
}

// waits takes the time limits of the server away while the action waits for its page. After
// the method, also if it runs over HTTP then, the answer has the full WriteTimeout. Without
// this, a slow click before the action ends the request. Middleware can hide the connection,
// and then the limits stay.
func (p *postedAction) waits(on bool) {
	server, _ := p.request.Context().Value(http.ServerContextKey).(*http.Server)
	if server == nil {
		return
	}
	control := http.NewResponseController(p.w)
	if on {
		// The body is complete, so only the look for a browser that leaves still reads. The
		// server sets this limit again for each request.
		_ = control.SetReadDeadline(time.Time{})
	}
	if server.WriteTimeout > 0 {
		var end time.Time
		if !on {
			end = time.Now().Add(server.WriteTimeout)
		}
		_ = control.SetWriteDeadline(end)
	}
}

// isOver reports whether nobody waits for the answer any more. A handler that a time limit
// ended can often still write, but the browser does not always get it.
func (p *postedAction) isOver() bool { return p.request.Context().Err() != nil }

// Deliver takes the update of the action, or its refusal. The request brings it, and the
// WebSocket gets the result in its place.
func (p *postedAction) Deliver(messageType int, data []byte, isReply bool) (rule string, err error) {
	p.onPage = true
	if p.isOver() {
		return p.conn.Deliver(messageType, data, isReply)
	}
	p.body = data
	result := send.Result{Answers: p.turn.msg.N}
	if p.outcome.reply != nil {
		result.Meta = *p.outcome.reply
	}
	if p.partial {
		result.Changes = &p.places
	}
	mark, err := jsonutil.API.Marshal(result)
	if err != nil {
		return "", err
	}
	rule, err = p.conn.Deliver(messageType, mark, true)
	p.place = p.conn.Place
	return rule, err
}

const maxChangedPlaces = 20

// changedPlaces names the places in the tree that an update changes, for example "0.3". Later
// updates for other places then need not wait for this one. It returns false if they must
// all wait: the update is a full page, has more than a tree, or changes many places.
func changedPlaces(c changes, cause send.Cause) (places []string, ok bool) {
	places = []string{}
	if c.Title != nil || len(c.Tags) > 0 || len(cause.Reset) > 0 || cause.Uploads {
		return nil, false
	}
	at, prefix := c.tree, ""
	for at != nil {
		if at.Statics != nil || at.Range != nil {
			if prefix == "" {
				return nil, false
			}
			return []string{strings.TrimSuffix(prefix, ".")}, true
		}
		var inner *treeNode
		n := 0
		for i, part := range at.Dynamics {
			if part == nil {
				continue
			}
			inner, _ = part.(*treeNode)
			places = append(places, prefix+strconv.Itoa(i))
			n++
		}
		switch {
		case n > maxChangedPlaces && prefix == "":
			return nil, false
		case n > maxChangedPlaces:
			return []string{strings.TrimSuffix(prefix, ".")}, true
		case n != 1 || inner == nil:
			return places, true
		}
		at, prefix, places = inner, places[0]+".", places[:0]
	}
	return places, true
}

// answer ends the request. If it has no update, the WebSocket has it.
func (p *postedAction) answer(h *liveHandler) {
	switch {
	case p.refused:
		h.notFound(p.w, p.request)
		return
	case p.end.fault == http.ErrAbortHandler:
		panic(p.end.fault)
	case p.end.fault != nil:
		http.Error(p.w, p.end.fault.Error(), http.StatusInternalServerError)
		return
	case p.answered:
		return
	case p.body != nil:
		p.w.Header().Set(placeHeader, strconv.FormatUint(p.place, 10))
		startJSON(p.w)
		if _, err := p.w.Write(p.body); err != nil {
			slog.Warn("Failed to write update", slog.String("component", "live_handler"), slog.Any("error", err))
		}
		return
	}
	maps.Copy(p.w.Header(), p.end.header) // of the first run, if this one is a second request
	if p.end.status != 0 {
		p.w.WriteHeader(int(p.end.status))
		return
	}
	if p.end.success {
		p.w.Header().Set(doneHeader, "1")
	}
	p.w.WriteHeader(http.StatusNoContent)
}

// closeTabs comes after the answer. It closes the tabs that must load again because the session
// ended: the other ones after ctx.EndSession, and this one if the store refused its save.
func (p *postedAction) closeTabs(h *liveHandler, groupID string) {
	h.closeTabs(&p.turn.end, groupID, p.conn)
	if p.over {
		closeEnded(p.conn)
	}
}

// posted runs an action that came over HTTP. It returns false when the connection must end.
func (s *socket) posted(p *postedAction) (goOn bool) {
	if !p.taken.CompareAndSwap(false, true) {
		return true
	}
	if p.endContext != nil {
		return s.finish(p)
	}
	defer func() { // also after a panic, because the request waits
		p.over = s.connSt.over
		close(p.ended)
	}()
	if s.connection.ClosedByApp.Load() || s.connection.IsClosing.Load() {
		p.notRun = true
		return true
	}
	n, address := p.turn.msg.N, addressOf(p.request)
	if i := slices.IndexFunc(s.posts, func(e postedEnd) bool { return e.n == n && e.address == address.String() }); i >= 0 {
		p.end = s.posts[i]
		removeKeptUploads(p.uploads, false)
		return true
	}
	defer func() {
		if p.end.fault != nil {
			s.page.forget()
		}
		p.end.n, p.end.address, p.end.status, p.end.header = n, address.String(), p.outcome.redirected, http.Header{}
		for _, name := range []string{"Set-Cookie", "Location", locationHeader, addressHeader, doneHeader} {
			if values := p.w.Header()[name]; values != nil {
				p.end.header[name] = values
			}
		}
		s.keepEnd(p.end, address)
	}()
	defer func() {
		if r := recover(); r != nil { // http.ErrAbortHandler, which is for net/http
			p.end.fault, goOn = http.ErrAbortHandler, true
		}
	}()

	ctx := s.postedContext(p)
	p.turn.ctx = ctx
	defer p.turn.endValues()
	if p.turn.msg.Action == actionFull {
		p.turn.cause, p.turn.noMethod, p.turn.errs = causeFull, true, nil
		s.page.forget()
	}
	s.page.watch = func(c changes, cause send.Cause) { p.places, p.partial = changedPlaces(c, cause) }
	defer func() { s.page.watch = nil }()
	page := s.live
	page.out = p
	page.request, page.opened, page.w, page.uploads = p.request.WithContext(ctx), p.opened.withContext(ctx), p.w, p.uploads
	page.browser = p.request.Context()
	shown, cookies := s.page.uploads, len(p.w.Header()["Set-Cookie"])
	s.page.uploads = showPosted(shown, s.uploadRegistry, p.uploads)
	goOn = true
	before := fieldsOf(s.connSt.state)
	p.end.fault = calledInRequest("message", func() error {
		p.outcome = page.run(p.turn)
		p.end.success = p.outcome.reply.Success
		if p.outcome.reply.NoMethod || p.turn.noMethod { // nothing changes, so the page also keeps its files
			s.page.uploads = shown
		} else {
			s.keepFiles(p)
		}
		if p.outcome.renew != nil {
			posted := s.page.uploads
			s.page.uploads = shown
			var ok bool
			if goOn, ok = s.renew(p, &page, cookies); ok {
				return nil
			}
			s.page.uploads = posted
			p.outcome.renew.write()
		}
		switch {
		case p.outcome.isNotFound():
			p.refused = true
			s.page.behind = true
		case p.outcome.redirected != 0: // this is the answer
			p.answered = true
			// The old page stays open if the address is a download. The flash is in the cookie.
			s.connSt.clearAllFlash()
			if p.isOver() { // the browser can have no answer, so its form ends here
				goOn = page.show(p.turn, &p.outcome)
			} else {
				page.start(p.turn, &p.outcome)
			}
		default:
			if s.connection.HasLeft() {
				s.page.forget()                               // the browser can have lost messages, so it needs the full page
				p.outcome.async, p.outcome.streams = nil, nil // as after each closed connection
			}
			goOn = page.show(p.turn, &p.outcome)
		}
		return nil
	})
	if p.end.fault == nil && !p.turn.noMethod && p.outcome.redirected == 0 && !p.outcome.reply.NoMethod {
		s.h.leaveForm(s.token, &leftForm{
			from: s.connection, owner: browserKey{s.groupID, s.userID}, login: loginOf(p.request), page: s.connSt.pageName, connSt: s.connSt, uploads: p.uploads, request: p.request.Context(),
		}, before)
	}
	return goOn
}

// finish does the rest of an action whose method ran beside the loop. Its update is the answer
// for the browser, because the request brought only the result.
func (s *socket) finish(p *postedAction) (goOn bool) {
	defer close(p.ended)
	s.atClose(p.endContext)
	goOn = true
	if s.survives(func() {
		page, res := s.live, &p.outcome
		s.keepFiles(p)
		if res.redirected != 0 || p.refused { // this was the answer
			page.start(p.turn, res)
			return
		}
		if !res.reply.NoMethod {
			s.connSt.clearAllFlash()
			s.takeBeside(p.left, p.turn.msg.N)
			s.h.saveFields(context.Background(), s.connSt, nil) // the click saved all its fields later
		}
		s.keepEnd(postedEnd{n: p.turn.msg.N, address: addressOf(p.request).String(), success: p.end.success}, addressOf(p.request))
		goOn = page.show(p.turn, res)
	}) {
		_ = writeRefusal(s.connection, p.turn.msg.Action, "_general", errPanicked.Error(), p.turn.msg.N, nil)
	}
	return goOn
}

// renew shows the page as after a new load, because the method redirects to its own path. It
// is a turn of the loop, so no other update can come between the old page and the new one.
// It returns false if the browser must load the page itself: the method signed the user in, or
// the app counts its connections in OnConnect and OnDisconnect.
func (s *socket) renew(p *postedAction, page *livePage, cookies int) (goOn, ok bool) {
	to, st := p.outcome.renew.to, s.connSt
	if s.connection.HasLeft() || len(p.w.Header()["Set-Cookie"]) != cookies || hasOnConnect(s.h.config.Controller) || !s.isStillUser(page.request) {
		return true, false
	}
	next := &turn{cause: causeLink, ctx: p.turn.ctx, tr: p.turn.tr, msg: message{
		Action: p.turn.msg.Action, N: p.turn.msg.N, Data: send.QueryParamsToData(&http.Request{URL: to}),
	}}
	var res outcome
	old, oldKnown, oldKind := st.state, st.known, st.connectKind
	page.opened = &openRequest{copy: loadOf(page.opened.get(), to)}
	// A new load runs Mount for the HTML and for the WebSocket, and an app can load its data in
	// only one of them. The second one starts from the stored fields.
	for i := range 2 {
		fresh, known, restored, ok := s.loadState(p.turn.ctx, st.pageName)
		if ok {
			kind := ConnectKindInitialMount
			if i > 0 {
				kind = kindOfConnect(restored)
			}
			st.known, st.connectKind = known, kind
			page.keep(fresh)
			res = page.run(next)
		}
		if ok && res.redirected != 0 { // Mount wrote the answer
			page.start(p.turn, &p.outcome)
			p.answered, p.outcome = true, res
			st.connectKind = oldKind
			return true, true
		}
		if !ok || res.err != nil {
			st.known, st.connectKind = oldKnown, oldKind
			page.keep(old)
			return true, false
		}
	}
	if to.String() != addressOf(p.request).String() {
		p.w.Header().Set(addressHeader, to.String())
	}
	page.start(p.turn, &p.outcome) // after Mount, which still reads the values of the request
	p.outcome = res
	s.page.forget()
	return page.show(next, &res), true
}

// loadOf gives the request that loads the page at the address to, which has the path of r.
func loadOf(r *http.Request, to *url.URL) *http.Request {
	r = r.Clone(r.Context())
	r.Method, r.URL.RawQuery, r.URL.Fragment, r.RequestURI = http.MethodGet, to.RawQuery, "", to.RequestURI()
	r.ContentLength, r.Body, r.Form, r.PostForm, r.MultipartForm = 0, http.NoBody, nil, nil, nil
	r.Header.Del("Content-Type")
	r.Header.Del("Content-Length")
	return r
}

// besideContext makes the Context of a method that runs beside the loop of conn.
func (p *postedAction) besideContext(conn *session.Connection) *postedContext {
	ctx, end := context.WithCancel(conn.Values)
	p.conn, p.endContext = conn, end
	c := &postedContext{Context: ctx, request: context.WithoutCancel(p.request.Context())}
	p.turn.ctx = c
	return c
}

// runBeside runs the method in the request, because the loop is busy, and answers. start is the
// state before Mount. The loop then does the rest, see finish.
func (p *postedAction) runBeside(page *livePage, start any, token pageToken) {
	h, conn, t := page.h, p.conn, p.turn
	defer t.endValues() // also if the loop never takes it
	defer h.closeTabs(&t.end, page.groupID, nil)
	conn.AddPosted(t.msg.N)
	page.state = h.withPlainFields(page.state, start, conn.CurrentState())
	before, goesOn := page.state, false
	view := h.config.Template.viewOf(before)
	defer func() {
		if !goesOn {
			conn.RemovePosted(t.msg.N)
		}
	}()
	p.outcome = page.run(t)
	asked := conn.AskState()
	p.waits(false)
	res := &p.outcome
	p.end = postedEnd{success: res.reply != nil && res.reply.Success, status: res.redirected}
	p.left = &leftForm{
		owner: browserKey{page.groupID, page.userID}, login: loginOf(p.request), page: page.pageName, connSt: page.connState, uploads: p.uploads, request: page.browser, asked: asked,
	}
	ended := t.end != nil && t.end.mark != 0 // the session, so the page of conn closes
	switch {
	case res.isNotFound():
		p.refused = true
	case ended || page.over || conn.HasLeft():
		p.endContext()
		if res.redirected == 0 {
			h.leaveForm(token, p.left, fieldsOf(before))
			h.dropHTTPPage(page.groupID)
			h.answerUpdate(page, t, res)
			h.dropHTTPPage(page.groupID)
		}
		return
	case res.redirected == 0:
		p.left.changedBy(h, fieldsOf(before))
		p.left.view, p.left.change, p.left.touched = view, view.changeTo(page.state), view.changeTo(before)
		h.keepLeft(token, p.left, conn)
	}
	goesOn = res.redirected == 0 && !p.refused
	p.folder.kept.Store(hasOwnFiles(p.uploads))
	if p.refused || res.redirected == 0 {
		p.answer(h)
	}
	t.endValues() // before the loop starts an Async
	afterRequest(page.browser, func() { go p.handOver(conn) })
}

// withPlainFields gives a method beside the loop the fields without a tag that the page has and
// Mount does not load, for example the id of the open record. It takes no slice, map or pointer,
// because the click can change it at the same time.
func (h *liveHandler) withPlainFields(state, start, page any) any {
	now, before, shown, fields := fieldsOf(state), fieldsOf(start), fieldsOf(page), map[int]reflect.Value{}
	if now.Kind() != reflect.Struct {
		return state
	}
	for i := range now.NumField() {
		field := now.Type().Field(i)
		if field.IsExported() && field.Tag.Get("lvt") == "" && !refers(field.Type) && sameValue(before.Field(i), now.Field(i)) {
			fields[i] = shown.Field(i)
		}
	}
	return withFields(state, fields)
}

// handOver gives the action to the loop. The request does not wait for it, because the loop can
// need a lock that the request holds.
func (p *postedAction) handOver(conn *session.Connection) {
	if conn.EnqueueDispatchWait(context.Background(), &session.DispatchRequest{Posted: p}) {
		select {
		case <-p.ended:
		case <-conn.Done():
		}
	}
	if p.taken.CompareAndSwap(false, true) { // the connection closed first
		p.endContext()
		p.folder.kept.Store(false)
		p.folder.endOfRequest()
	}
}

// isStillUser reports whether the page would load for the same user now.
func (s *socket) isStillUser(r *http.Request) bool {
	auth := s.h.config.Authenticator
	var userID, groupID string
	err := calledInRequest("Authenticator", func() (err error) {
		if userID, err = auth.Identify(r); err == nil {
			groupID, err = auth.GetSessionGroup(r, userID)
		}
		return err
	})
	return err == nil && userID == s.userID && groupID == s.groupID
}

// keepEnd keeps how an action ended, for a repeated request. After a redirect with status 307
// or 308, the browser sends the same request to the new address, and there the action runs
// again. So the end that this address already has goes away. If the redirect is to its own
// address, a request that the browser repeats is the same as this next one, and it does the
// same: it runs the next step.
func (s *socket) keepEnd(end postedEnd, address *url.URL) {
	if end.status == http.StatusTemporaryRedirect || end.status == http.StatusPermanentRedirect {
		if next, err := address.Parse(end.header.Get("Location")); err == nil {
			s.posts = slices.DeleteFunc(s.posts, func(e postedEnd) bool { return e.n == end.n && e.address == next.String() })
			if next.String() == end.address {
				return
			}
		}
	}
	s.posts = append(s.posts[max(0, len(s.posts)+1-keptEnds):], end)
}

// keepFiles keeps the files that core made for the action, because the page and the work of
// the action can still need them. They go with the connection, or when the page shows the
// files of a later request and the work ended. A refused action got no files.
func (s *socket) keepFiles(p *postedAction) {
	s.folders = slices.DeleteFunc(s.folders, func(f *uploadFolder) bool {
		if f.isUsed() {
			return false
		}
		removeUploadFolder(f.files, f.name)
		return true
	})
	if refused := (*actionRefusedError)(nil); errors.As(p.outcome.err, &refused) {
		removeKeptUploads(p.uploads, false)
	} else if p.outcome.err != errNoAction && hasOwnFiles(p.uploads) {
		p.folder.kept.Store(true)
		p.folder.workOf(&p.outcome, s.connSt)
		s.folders = append(s.folders, p.folder)
	}
}

// uploadFolder has the files of one request whose field has no UploadConfig.Dir.
type uploadFolder struct {
	files uploadTempFileManager
	name  string
	kept  atomic.Bool  // a connection removes it
	works atomic.Int32 // the Async and the Stream of the action that still run

	stopped <-chan struct{} // closed when EndSession stops this work, or nil
}

// isUsed says if the work of the action can still need the files. The result of an Async that
// EndSession stopped never comes, so nothing counts this Async down.
func (f *uploadFolder) isUsed() bool {
	select {
	case <-f.stopped:
		return false
	default:
		return f.works.Load() > 0
	}
}

// workOf counts the work that an action asked for, until it ends.
func (f *uploadFolder) workOf(res *outcome, of *connState) {
	f.works.Store(int32(len(res.async) + len(res.streams)))
	if len(res.async) > 0 {
		f.stopped = of.asyncContext().Done()
	}
	for i := range res.async {
		apply := res.async[i].apply
		res.async[i].apply = func(state, result any, err error) (any, error) {
			defer f.works.Add(-1)
			return apply(state, result, err)
		}
	}
	for i := range res.streams {
		run := res.streams[i].run
		res.streams[i].run = func(ctx context.Context, emit func(any)) error {
			defer f.works.Add(-1)
			return run(ctx, emit)
		}
	}
}

func (f *uploadFolder) endOfRequest() {
	if f.name != "" && !f.kept.Load() {
		removeUploadFolder(f.files, f.name)
	}
}

func hasOwnFiles(uploads uploadRegistry) bool {
	registry, ok := uploads.(*upload.Registry)
	if !ok {
		return false
	}
	for _, u := range registry.GetAllUploads() {
		if u.Config.Mode == uploadtypes.UploadModeVolume && u.Config.Dir == "" && len(u.GetEntries()) > 0 {
			return true
		}
	}
	return false
}

// shownUploads is what the template sees after an action that came over HTTP: the files of
// this request, until the browser chooses new ones over the WebSocket. The methods of the
// app see only the files of their own message.
type shownUploads struct {
	uploadRegistry // of the WebSocket
	posted         map[string]*upload.Upload
	at             time.Time
}

func showPosted(shown, own, request uploadRegistry) uploadRegistry {
	registry, ok := request.(*upload.Registry)
	if !ok {
		return shown
	}
	posted := map[string]*upload.Upload{}
	for name, u := range registry.GetAllUploads() {
		if len(u.GetEntries()) > 0 {
			posted[name] = u
		}
	}
	if len(posted) == 0 {
		return own
	}
	return &shownUploads{uploadRegistry: own, posted: posted, at: time.Now()}
}

func (s *shownUploads) GetUpload(name string) any {
	own := s.uploadRegistry.GetUpload(name)
	posted := s.posted[name]
	if posted == nil {
		return own
	}
	if u, ok := own.(*upload.Upload); ok && u.ChangedAfter(s.at) {
		return own
	}
	return posted
}

// takeChanges takes the fields that a different request or tab stored after connSt read
// them. Those that Mount changed stay.
func (h *liveHandler) takeChanges(connSt *connState) {
	_, err := h.takeFromStore(connSt, func(i int, _ persistFieldInfo, stored uint64) bool {
		return stored != 0 && (connSt.known.prints == nil || connSt.known.prints[i] != stored)
	})
	if err != nil {
		slog.Warn("The action runs with the stored fields from before its files arrived",
			slog.String("component", "live_handler"),
			slog.String("group_id", connSt.groupID),
			slog.Any("error", err))
	}
}

// reportProgress tells the page how much of a request arrived. A page that gave its id gets
// only its own progress. For an older client, each tab of the session gets it.
func (h *liveHandler) reportProgress(token pageToken, userID, groupID string, bytesRead, total int64) {
	var conns []*session.Connection
	if token.id == "" {
		conns = h.registry.GetByGroup(groupID)
	} else if own := h.connectionOf(token, userID, groupID); own != nil {
		conns = append(conns, own)
	}
	if len(conns) == 0 {
		return
	}
	data, err := upload.SerializeUploadProgressMessage(&upload.UploadProgressMessage{
		Type: "upload_progress", UploadName: "multipart",
		Progress: int(bytesRead * 100 / total), BytesRecv: bytesRead, BytesTotal: total,
	})
	if err != nil {
		slog.Warn("Cannot write the progress of an upload", slog.String("component", "upload_handler"), slog.Any("error", err))
		return
	}
	for _, conn := range conns {
		conn.SendIfRoom(WSTextMessage, data)
	}
}
