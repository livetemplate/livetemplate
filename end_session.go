package livetemplate

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/url"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	lvtcontext "github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/pubsub"
)

// EndSession ends the session of this browser, as at a sign-out. It removes the
// lvt:"persist" fields of all pages of the session. After the answer to this action, the
// other open tabs of the session load their page again and start fresh:
//
//	func (c *AccountController) SignOut(_ AccountState, ctx *livetemplate.Context) (AccountState, error) {
//		return AccountState{}, ctx.EndSession()
//	}
//
// The page of the action shows the state that the method returns, so return one without
// the data of the user. Core stores only the fields that the method changed. It also stops
// each Async and Stream that this page started before.
//
// What still runs for the session, as a slow action of a tab, sends nothing to it from then
// on: without a user ID, its Publish to SelfTopic is dropped, TriggerAction of its Session returns an error, and
// its Async and Stream stop with its tab. A flash from before the sign-out goes away too.
//
// Over HTTP, the answer also tells the browser to forget the pages that it fetched before a click
// (Clear-Site-Data: "prefetchCache"). CookieAuthenticator.SignIn and SignOut do this too. An app
// that signs in or out without any of them sends this header itself. Else the browser can show
// such a page of the user before.
//
// EndSession does not remove a login cookie of the app. Do this in the same action, before or
// after it. If an Authenticator gives all devices of a user one session group, as
// CookieAuthenticator does, the session ends on all of them.
//
// If the SessionStore fails, EndSession returns an error with a text for the user, no tab
// closes, and the log has the cause. Without an error, the session is over, also if the
// action fails later. It returns an error in OnUpload, in WithActionGuard for an upload, and
// after the method ended.
//
// In Mount and OnConnect it does the same, one time for each visit: a page load, or a link of
// the page. When Mount runs again for the same page, as for Changed or a new WebSocket, a
// second call does nothing. So a sign-out page that stays open does not sign out the next person.
func (c *Context) EndSession() error {
	if c.shared == nil {
		return nil // a unit test without a handler
	}
	end := &c.shared.end
	err := end.run(c.Context, c.groupID)
	if err == nil && end.closesTabs() {
		c.beginLife(end.h)
		if page, ok := c.flashSetter.(*connState); ok && end.where == endsInAction { // in Mount, it is for this page
			page.dropFlash(page.carried)
		}
		c.forgetFetchedPages()
	}
	return err
}

// forgetFetchedPages tells the browser to drop the pages that it fetched before a click. They
// show the old user. A browser or a proxy that does not know this value does nothing.
func (c *Context) forgetFetchedPages() {
	const name, value = "Clear-Site-Data", `"prefetchCache"`
	if c.IsHTTP() && !slices.Contains(c.w.Header().Values(name), value) {
		c.w.Header().Add(name, value)
	}
}

// sessionLife is the time between two ends of a session. What started in a life that is over
// sends nothing to the session: the browser can belong to the next person.
type sessionLife struct {
	over atomic.Bool
	_    *byte // a weak pointer to a tiny object without a pointer can stay set
}

// life gives the life that the session is in now. Nothing keeps it but the pages and the
// Sessions of that time.
func (h *liveHandler) life(groupID string) *sessionLife {
	for {
		if v, ok := h.lives.Load(groupID); ok {
			if life := v.(weak.Pointer[sessionLife]).Value(); life != nil {
				return life
			}
			h.lives.CompareAndDelete(groupID, v)
			continue
		}
		life := new(sessionLife)
		pointer := weak.Make(life)
		if _, loaded := h.lives.LoadOrStore(groupID, pointer); !loaded {
			runtime.AddCleanup(life, func(groupID string) { h.lives.CompareAndDelete(groupID, pointer) }, groupID)
			return life
		}
	}
}

func (h *liveHandler) endLife(groupID string) {
	if v, ok := h.lives.LoadAndDelete(groupID); ok {
		if life := v.(weak.Pointer[sessionLife]).Value(); life != nil {
			life.over.Store(true)
		}
	}
}

func isOver(life *atomic.Pointer[sessionLife]) bool {
	l := life.Load()
	return l != nil && l.over.Load()
}

// beginLife lets the page whose method called EndSession go on. A Session that somebody
// got before stays in the old life.
func (c *Context) beginLife(h *liveHandler) {
	life := h.life(c.groupID)
	if s, ok := c.session.(*localSession); ok {
		s.life.Store(life)
	}
	if page, ok := c.flashSetter.(*connState); ok {
		page.life.Store(life)
	}
}

// dropFlash removes the flash that the request brought from before the sign-out.
func (c *connState) dropFlash(carried url.Values) {
	c.messagesMu.Lock()
	defer c.messagesMu.Unlock()
	for key, values := range carried {
		if len(values) > 0 && c.messages[lvtcontext.FlashPrefix+key] == values[0] {
			delete(c.messages, lvtcontext.FlashPrefix+key)
			delete(c.flashExpiry, flashKey(key))
		}
	}
}

// dropLate removes the publishes of a method to its own session, if the session ended while
// it ran. Its Async and Stream need no rule, because its tab closes.
func (c *connState) dropLate(ctx *Context) {
	if !isOver(&c.life) {
		return
	}
	// With a user ID, the own topic is the one of the user. The next person does not have it,
	// and the other devices of the user still wait for the news.
	if ctx.userID == "" {
		own := ctx.SelfTopic()
		ctx.topicPubs = slices.DeleteFunc(ctx.topicPubs, func(p topicPublish) bool { return p.Topic == own })
	}
}

// endPlace says which code of the app has a Context, and so what EndSession does.
type endPlace uint8

const (
	endsNoHandler endPlace = iota // a unit test
	endsInAction
	endsInMount // also OnConnect
	endsFields  // the Mount of a WebSocket that names no page: its page load maybe ended the session already
	endsAgain   // a later Mount of a page that ended the session, so there is nothing to do
	endsNowhere
)

// mountEnds says what EndSession does in a Mount of this page. Without this rule, two sign-out
// pages make each other load again without end, and one that stays open ends the session of the
// next person at each new WebSocket.
func (c *connState) mountEnds() endPlace {
	if c.ended {
		return endsAgain
	}
	return endsInMount
}

// sessionEnd is what EndSession needs, and what it did.
type sessionEnd struct { // small, because each action has one
	h     *liveHandler
	mu    sync.Mutex // an app can call EndSession in a goroutine
	mark  int64      // the version of the mark that EndSession wrote last
	marks []int64    // with those in the stores of other handlers
	where endPlace
	late  bool      // the method ended
	works bool      // a call returned no error
	taken bool      // take gave the mark already
	at    time.Time // after the mark was in the store
}

func (s *contextShared) canEnd(h *liveHandler, where endPlace) *sessionEnd {
	s.end.h, s.end.where = h, where
	return &s.end
}

func (e *sessionEnd) closesTabs() bool { return e.where == endsInAction || e.where == endsInMount }

// maxEndTime limits the calls to the store, because they go on if the browser leaves. Else
// the mark could be there, and the records too.
const maxEndTime = 5 * time.Second

var (
	errEndPlace = errors.New("livetemplate: EndSession works only in an action, in Mount and in OnConnect")
	errEndLate  = errors.New("livetemplate: EndSession works only while the method runs")
)

// endError is an error of the store. The page can show its text.
type endError struct{ cause error }

func (endError) Error() string   { return "The session did not end. Please try again." }
func (e endError) Unwrap() error { return e.cause }

func (e *sessionEnd) run(ctx context.Context, groupID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case e.where == endsNoHandler:
		return nil
	case e.where == endsNowhere:
		return errEndPlace
	case e.late:
		return errEndLate
	case e.where == endsAgain:
		e.works = true
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), maxEndTime)
	defer cancel()
	var ended []*liveHandler // one for each store
	var marks []int64
	lives := []*liveHandler{e.h} // the handlers whose late work is of this session
	for _, h := range e.h.process.all() {
		if h != e.h && sameStore(h, e.h) {
			lives = append(lives, h)
			h.forgetSession(groupID)
		}
		if h == e.h || !h.sharesLogin(e.h, groupID) {
			continue
		}
		lives = append(lives, h)
		if slices.ContainsFunc(ended, func(other *liveHandler) bool { return sameStore(h, other) }) {
			h.forgetSession(groupID)
			continue
		}
		mark, err := h.endInStore(ctx, groupID)
		if err != nil {
			return endError{err}
		}
		ended, marks = append(ended, h), append(marks, mark)
	}
	mark, err := e.h.endInStore(ctx, groupID)
	if err != nil {
		return endError{err}
	}
	e.mark, e.marks, e.taken, e.works, e.at = mark, append(marks, mark), false, true, time.Now()
	if e.closesTabs() { // else each goes on
		for _, h := range lives {
			h.endLife(groupID)
		}
	}
	return nil
}

// endInStore removes the stored fields of a session, and what the handler has in memory.
func (h *liveHandler) endInStore(ctx context.Context, groupID string) (mark int64, err error) {
	store := coreStore{h.config.SessionStore}
	mark, err = store.end(ctx, store.session(groupID))
	if err != nil {
		slog.Error("EndSession failed, so the session is not over",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID),
			slog.Any("error", err))
		return 0, err
	}
	h.forgetSession(groupID)
	return mark, nil
}

// take gives the mark one time, if EndSession worked since the last take. Else it gives 0.
// After the last one, the method ended.
func (e *sessionEnd) take(last bool) int64 {
	if e == nil {
		return 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.late = last
	if e.taken {
		return 0
	}
	e.taken = true
	return e.mark
}

// startOver makes a page that found no stored fields out of the page that called EndSession.
// before is its state before the method. No later save brings a field of it back. last says that
// the method ended. mark is 0 if the session is not over.
func (h *liveHandler) startOver(connSt *connState, before any, end *sessionEnd, last bool) (mark int64) {
	mark = end.take(last)
	connSt.noteMount(end)
	if mark == 0 {
		return 0
	}
	stopStreams(connSt)
	if connSt.stopAsyncs != nil {
		connSt.stopAsyncs()
		connSt.asyncs, connSt.stopAsyncs = nil, nil
	}
	connSt.over = false
	connSt.token.began.at, connSt.renewed = versionTime(mark).UnixMilli()+1, true
	if h.persistable == nil {
		return mark
	}
	connSt.known = knownFields{id: connSt.known.id, loaded: connSt.known.loaded, since: versionTime(mark)}
	if fields, err := h.encodeFields(connSt.groupID, before); err == nil {
		connSt.known.prints = fields.prints
		connSt.known.before = slices.Repeat([]bool{true}, len(fields.prints))
		fields.free()
	}
	return mark
}

// noteMount keeps whether the last Mount ended the session. What an action does says nothing
// about the next Mount.
func (c *connState) noteMount(end *sessionEnd) {
	if end == nil || end.where == endsInAction {
		return
	}
	end.mu.Lock()
	c.ended = end.works
	end.mu.Unlock()
}

// asyncContext is the parent of the Async calls of this page. It ends when EndSession stops them.
func (c *connState) asyncContext() context.Context {
	if c.asyncs == nil {
		c.asyncs, c.stopAsyncs = context.WithCancel(cmp.Or(c.values, context.Background()))
	}
	return c.asyncs
}

func (p *livePage) startOver(before any, end *sessionEnd, last bool) (mark int64) {
	mark = p.h.startOver(p.connState, before, end, last)
	if mark != 0 && p.page != nil {
		p.page.working = 0
		p.page.mount.end()
	}
	if mark != 0 {
		dropUploads(p.uploads)
		if tab := p.socket(); tab != nil { // a form with a file has uploads of its own
			dropUploads(tab.Uploads)
		}
	}
	return mark
}

// dropUploads makes the page that called EndSession forget its uploads.
func dropUploads(uploads any) {
	registry, ok := uploads.(*upload.Registry)
	if !ok {
		return
	}
	for _, u := range registry.GetAllUploads() {
		for _, entry := range u.GetEntries() {
			if !entry.Done { // the app can keep a complete file in its own folder, see UploadConfig.Dir
				removeUploadFile(u.File(entry))
			}
			u.RemoveEntry(entry.ID)
		}
	}
}

// loadAgain closes a page whose save the store refused, because the session ended in the
// meantime. It comes after the answer, which the request of a form with a file sends later.
func (p *livePage) loadAgain() {
	if p.over && p.conn != nil && p.out == outlet(p.conn) {
		closeEnded(p.conn)
	}
}

// closeEnded closes a tab whose session is over. The client then empties the page and loads it
// again. A page with endMark only connects again: else two such pages load again without end.
// The new WebSocket has the new cookies, and its page starts fresh too.
func closeEnded(conn *session.Connection) { closeByServer(conn, WSCloseSessionEnded, sessionEnded) }

const sessionEnded = "session ended"

// endMessageDelay is the shortest time from the mark to the message for the other servers. A new
// WebSocket there looks for the mark while it subscribes. If both together take less time than
// this, it cannot miss the mark and the message. Else it looks again.
const endMessageDelay = 20 * time.Millisecond

// closeTabs closes the other tabs, if the method called EndSession. It comes after the
// answer, because the answer can have the cookie of a sign-out: a tab that loads
// before the browser has it is still signed in. of is set when the method runs.
func (h *liveHandler) closeTabs(of **sessionEnd, groupID string, own *session.Connection) {
	end := *of
	if end == nil || end.mark == 0 || !end.closesTabs() { // nobody writes to it after the method
		return
	}
	marks := end.marks
	h.closeSession(groupID, own)
	go h.process.closeEnded(groupID, marks, h) // it can need the store, and the page of the method works on
	if gab, ok := h.config.PubSubBroadcaster.(pubsub.GroupActionBroadcaster); ok {
		time.Sleep(time.Until(end.at.Add(endMessageDelay))) // only at a sign-out
		texts := make([]string, len(marks))
		for i, mark := range marks {
			texts[i] = strconv.FormatInt(mark, 16)
		}
		err := called(pubSubCall, func() error {
			return gab.PublishGroupAction(groupID, actionEndSession, map[string]interface{}{endMarksKey: strings.Join(texts, " "), endFromKey: h.process.name})
		})
		logFailed(slog.LevelWarn, "Failed to tell the other servers that a session ended", err, slog.String("group_id", groupID))
	}
}

// The message to the other servers has the versions of the marks, and the name of the process
// that sent it. Two handlers of one process can have a broadcaster each, so the message can
// come back, and it must not close the page of the action.
const (
	endMarksKey = "marks"
	endFromKey  = "from"
)

// endedElsewhere closes the tabs of a session that a different server ended.
func (p *process) endedElsewhere(groupID string, data map[string]interface{}) {
	if data[endFromKey] == p.name {
		return
	}
	text, _ := data[endMarksKey].(string)
	var marks []int64
	for _, text := range strings.Fields(text) {
		if mark, err := strconv.ParseInt(text, 16, 64); err == nil && mark != 0 {
			marks = append(marks, mark)
		}
	}
	if len(marks) > 0 {
		p.closeEnded(groupID, marks, nil)
	}
}

// closeEnded closes the tabs of a session in each handler of this process that finds a mark
// in its own store. Two handlers can have two store values for one database, and a message
// says nothing about the store. by is the handler of the action on this server, or nil.
func (p *process) closeEnded(groupID string, marks []int64, by *liveHandler) {
	_ = called("end of a session", func() error {
		for _, h := range p.all() {
			_, runs := h.lives.Load(groupID) // work without a tab also ends
			if h != by && (runs || len(h.registry.GetByGroup(groupID)) > 0) && (by != nil && h.sharesLogin(by, groupID) || h.hasMark(groupID, marks)) {
				h.endLife(groupID)
				h.forgetSession(groupID)
				h.closeSession(groupID, nil)
			}
		}
		return nil
	})
}

// hasMark is also true if the store gives no answer: to load a page again is better than to
// show the data of a user who signed out.
func (h *liveHandler) hasMark(groupID string, marks []int64) bool {
	ctx, cancel := context.WithTimeout(context.Background(), maxEndTime)
	defer cancel()
	store := coreStore{h.config.SessionStore}
	found, err := store.mark(ctx, store.session(groupID))
	return err != nil || slices.Contains(marks, found)
}

// closeSession closes the tabs of a session, without own.
func (h *liveHandler) closeSession(groupID string, own *session.Connection) {
	for _, conn := range h.registry.GetByGroupExcept(groupID, own) {
		closeEnded(conn)
	}
}

// forgetSession removes what the handler has in memory for a session.
func (h *liveHandler) forgetSession(groupID string) {
	h.shared.clean(func(other string) bool { return other != groupID })
	tabsOfProcess.dropSession(h, groupID)
	h.pendingMessages.Range(func(key, _ any) bool {
		if key.(browserKey).groupID == groupID {
			h.pendingMessages.Delete(key)
		}
		return true
	})
	h.leftForms.Range(func(id, form any) bool {
		if form.(*leftForm).owner.groupID == groupID {
			h.leftForms.CompareAndDelete(id, form)
		}
		return true
	})
}

// sharesLogin says if a session of a different handler is also one of h. It is only for two
// handlers with different stores, because they share no mark. Two apps in one process can
// both have a user alice, so the login must be the same too.
func (h *liveHandler) sharesLogin(other *liveHandler, groupID string) bool {
	if sameStore(h, other) {
		return false
	}
	return sameLogin(h.config.Authenticator, other.config.Authenticator, groupID, func() bool {
		return h.openedLast(groupID) != "" || len(h.registry.GetByGroup(groupID)) > 0
	})
}

// sameLogin compares two authenticators. Core cannot look into one of an app. If it does not
// know the answer, one more page that loads again is better than old data that stays. isUsed
// says if a session with this name uses the handler of a.
func sameLogin(a, b Authenticator, groupID string, isUsed func() bool) bool {
	cookieName := func(auth Authenticator) (name string, ofCore bool) {
		switch auth := auth.(type) {
		case *AnonymousAuthenticator:
			return "", true
		case *CookieAuthenticator:
			return auth.cookieName, true
		}
		return "", false
	}
	nameA, coreA := cookieName(a)
	nameB, coreB := cookieName(b)
	if coreA && coreB {
		return nameA == nameB || strings.HasPrefix(groupID, anonGroupPrefix) // the cookie of core
	}
	switch typeA := reflect.TypeOf(a); {
	case isSame(a, b):
		return true
	case typeA != reflect.TypeOf(b):
		return isUsed()
	default:
		return typeA.Kind() == reflect.Pointer || !typeA.Comparable()
	}
}

func isSame(a, b any) bool {
	return reflect.TypeOf(a) == reflect.TypeOf(b) && reflect.ValueOf(a).Comparable() && a == b
}

// process has the handlers of this process, until nobody uses them any more.
type process struct {
	name     string // random, for the messages between servers
	mu       sync.Mutex
	handlers []weak.Pointer[liveHandler]
	closing  atomic.Int32 // how many calls of Shutdown run
}

var thisProcess = &process{name: rand.Text()}

func (p *process) add(h *liveHandler) {
	p.mu.Lock()
	defer p.mu.Unlock()
	h.process, h.tabsName = p, rand.Text()
	p.handlers = slices.DeleteFunc(p.handlers, func(h weak.Pointer[liveHandler]) bool { return h.Value() == nil })
	for _, other := range p.handlers {
		if other := other.Value(); other != nil && sameStore(h, other) {
			h.tabsName = other.tabsName
			break
		}
	}
	p.handlers = append(p.handlers, weak.Make(h))
}

// all gives also a handler whose Shutdown still runs, because its open pages work until
// their turn: a sign-out must close them, and their changes must go to the other servers.
func (p *process) all() (all []*liveHandler) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, h := range p.handlers {
		if h := h.Value(); h != nil && !h.isDown.Load() {
			all = append(all, h)
		}
	}
	return all
}
