package livetemplate

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	lvtcontext "github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/pubsub"
)

// A page belongs to the last person for whom core made it. A session is one person at one browser,
// from one sign-in or sign-out to the next, and a cookie has its random name. Core writes a hash of
// the name and one of the user into the page, and each request of the page brings both. The page
// stays until a different person comes or the session ends, see visitor.owns. Then the browser loads
// it again.
//
// The end of a session gives the browser a new name. So what is left under the old name, in core
// or in the browser, never gets to the next person. To clean it only saves memory.

// EndSession ends the session of the browser that sent r. All its open tabs, of each handler in
// this process, ask who is at the browser now. The tab of a user who is still signed in, or who is
// signed in again, keeps its page and the typed text. Each other tab loads its page again. Call it
// in each HTTP handler that signs a user in or out and that is no LiveTemplate action, before it
// writes the answer:
//
//	func logout(w http.ResponseWriter, r *http.Request) {
//		http.SetCookie(w, &http.Cookie{Name: "login", Path: "/", MaxAge: -1})
//		livetemplate.EndSession(w, r)
//		http.Redirect(w, r, "/", http.StatusSeeOther)
//	}
//
// The request must come from the browser of the user, on the host of the pages. In an action, use
// Context.EndSession. To close the pages of a user without a request of the browser, as when an
// admin blocks the user, use LiveHandler.Close with UserTopic.
func EndSession(w http.ResponseWriter, r *http.Request) { thisProcess.endByApp(w, r) }

func (p *process) endByApp(w http.ResponseWriter, r *http.Request) {
	name := sessionNameOf(r)
	w.Header().Set(endedHeader, renewSession(w, r))
	if name == "" {
		p.warnNoSession.Do(func() {
			slog.Warn("livetemplate.EndSession got a request without the cookie of core, so it cannot find the open tabs of this browser. "+
				"A POST from a different site brings no cookie: redirect to an own address first, and call it there.", slog.String("path", r.URL.Path))
		})
	}
	keys, users := p.removeFields(w, r, name), ""
	for key := range keys {
		if strings.HasPrefix(key, withoutCookie) {
			users += key
		}
	}
	go func() {
		// After the answer: a tab that loads before the browser has it is still signed in. An app
		// can give a request a context that never ends.
		select {
		case <-r.Context().Done():
		case <-time.After(maxEndTime):
		}
		for key := range keys {
			p.endSession(key, users, true, true, nil)
		}
	}()
}

// EndSession ends the session of this browser, as at a sign-out. After the answer to this
// action, its page loads again and starts fresh. The other open tabs do it too, but a tab of a user
// who is still signed in, or who is signed in again, keeps its page and the typed text:
//
//	func (c *AccountController) SignOut(_ AccountState, ctx *livetemplate.Context) (AccountState, error) {
//		return AccountState{}, ctx.EndSession()
//	}
//
// It removes the lvt:"persist" fields of the session group and of the open tabs, but not those of a
// user whom this answer signs in again. If the SessionStore fails, the session
// is over too, and EndSession returns an error. It does not remove a login cookie of the
// app. Do this in the same action, before or after it.
//
// In Mount it works when the browser loads the page. The page can stay open, and it does not end
// the session again when Mount runs again. Everywhere else it returns an error.
func (c *Context) EndSession() error {
	if c.shared == nil || c.shared.end.where <= endsNothing {
		return nil
	}
	return c.shared.end.run(c)
}

// endByPage gives a new session to the browser of a page that ended the old one over its
// WebSocket, which cannot change a cookie. Without an open tab here, there is nothing to end.
func (h *liveHandler) endByPage(w http.ResponseWriter, r *http.Request, token pageToken) {
	name := sessionNameOf(r)
	if name == "" || token.session() != sessionKey(name) {
		return // it has a new one already
	}
	w.Header().Set(endedHeader, renewSession(w, r))
	if slices.ContainsFunc(h.process.all(), func(h *liveHandler) bool { return len(h.registry.GetBySession(sessionKey(name))) > 0 }) {
		h.process.endSession(sessionKey(name), "", true, true, nil)
	}
}

// The browser accepts the first name only over HTTPS, and only from this host. So nobody can plant
// it from a different subdomain.
const (
	safeSessionCookie  = "__Host-livetemplate-session"
	plainSessionCookie = "livetemplate-session"
)

// sessionNameOf returns "" if the browser has no session. Two cookies of one name count as none,
// because somebody planted one of them.
func sessionNameOf(r *http.Request) string {
	found, plain := sessionCookies(r)
	if found.count == 0 && !isHTTPS(r) {
		found = plain
	}
	if found.count != 1 {
		return ""
	}
	return found.value
}

type foundCookie struct {
	value string
	count int
}

func sessionCookies(r *http.Request) (safe, plain foundCookie) {
	for _, header := range r.Header["Cookie"] { // r.Cookies is slow, and each request comes here
		for cookie := range strings.SplitSeq(header, ";") {
			switch name, value, _ := strings.Cut(strings.Trim(cookie, " \t"), "="); name {
			case safeSessionCookie:
				safe = foundCookie{value, safe.count + 1}
			case plainSessionCookie:
				plain = foundCookie{value, plain.count + 1}
			}
		}
	}
	return safe, plain
}

// isHTTPS trusts the header of a proxy. A browser that forges it only changes its own cookie.
func isHTTPS(r *http.Request) bool { return r.TLS != nil || forwardedScheme(r) == "https" }

// setSession gives the browser a random name. It has no time limit, so it goes when the browser ends.
// A browser that sent the safe cookie takes it again, also if a proxy did not say that it uses HTTPS.
// The first name of a browser has its time, see isRaced.
func setSession(w http.ResponseWriter, r *http.Request, isFirst bool) (key string) {
	cookie := &http.Cookie{
		Name: plainSessionCookie, Value: rand.Text(), Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	if isFirst {
		cookie.Value += "." + strconv.FormatInt(time.Now().UnixMilli(), 36)
	}
	if safe, _ := sessionCookies(r); isHTTPS(r) || safe.count > 0 {
		cookie.Name, cookie.Secure = safeSessionCookie, true
	}
	http.SetCookie(w, cookie)
	return sessionKey(cookie.Value)
}

// renewSession gives the browser a new session, and takes the group of the guest away.
func renewSession(w http.ResponseWriter, r *http.Request) (key string) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Path: "/", MaxAge: -1})
	if !slices.ContainsFunc(w.Header()["Set-Cookie"], func(c string) bool { return strings.HasPrefix(c, flashCookieName+"=") }) {
		clearFlashCookie(w) // of before the end, and not the one of this answer
	}
	return setSession(w, r, false)
}

// endPlace says which code of the app has a Context, and so what EndSession does.
type endPlace uint8

const (
	endsNoHandler endPlace = iota // a unit test, and a Mount that has nothing to end
	endsNothing                   // the page is of after the end
	endsNowhere
	endsInAction // also in the Mount of a link
	endsInLoad   // the Mount of a page load
)

// mountEnds says what EndSession does in a later Mount of an open page. If the load of the page
// ended the session, the page is of the new one, and must not end it.
func (c *connState) mountEnds() endPlace {
	if c.ended {
		return endsNothing
	}
	return endsNowhere
}

// sessionEnd is what EndSession needs, and what it did.
type sessionEnd struct {
	h     *liveHandler
	where endPlace
	late  atomic.Bool // the method ended
	works atomic.Bool // the session is over

	hasCookie bool // the answer to the request has the new session
}

func (s *contextShared) canEnd(h *liveHandler, where endPlace) *sessionEnd {
	s.end.h, s.end.where = h, where
	return &s.end
}

// maxEndTime limits the calls to the store, because they go on if the browser leaves.
const maxEndTime = 5 * time.Second

var (
	errEndPlace = errors.New("livetemplate: EndSession works only in an action, and in the Mount of a page load")
	errEndLate  = errors.New("livetemplate: EndSession works only while the method runs")
)

// endError is an error of the store. The page can show its text.
type endError struct{ cause error }

func (endError) Error() string   { return "The session ended, but its saved data is not removed yet." }
func (e endError) Unwrap() error { return e.cause }

func (e *sessionEnd) run(c *Context) error {
	switch {
	case e.where == endsNowhere:
		return errEndPlace
	case e.late.Load():
		return errEndLate
	}
	c.renewSession()
	if page, ok := c.flashSetter.(*connState); ok && e.where == endsInAction { // in Mount, it is for this page
		page.dropFlash(page.carried)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Context), maxEndTime)
	defer cancel()
	if err := e.removeFields(ctx, c); err != nil {
		return endError{err}
	}
	return nil
}

// removeFields removes the stored fields of the page, and of the open tabs of this browser. A
// different handler can give them a different group.
func (e *sessionEnd) removeFields(ctx context.Context, c *Context) error {
	var failed []error
	if c.userID == "" || c.userID != e.h.signsIn(c.w, c.r) {
		failed = append(failed, e.h.endInStores(ctx, c.groupID, c.r))
	}
	if page, ok := c.flashSetter.(*connState); ok {
		for _, h := range e.h.process.all() {
			for groupID := range h.groupsOfTabs(page.by.session.key, h.signsIn(c.w, c.r)) {
				if groupID != c.groupID {
					failed = append(failed, h.endInStore(ctx, groupID, nil))
				}
			}
		}
	}
	return errors.Join(failed...)
}

func (c *Context) renewSession() {
	if c.canWrite() {
		c.w.Header().Set(endedHeader, renewSession(c.w, c.r))
		c.shared.end.hasCookie = true
	}
	c.shared.end.works.Store(true)
}

// userChanged is EndSession for SignIn and SignOut of an Authenticator. The stored fields of the
// user stay for the next sign-in.
func (c *Context) userChanged() {
	if c.shared == nil || c.shared.end.late.Load() {
		return
	}
	if where := c.shared.end.where; where == endsInAction || where == endsInLoad {
		c.renewSession()
	}
}

// startOver makes the page one of the session that its answer gives to the browser. Nobody knows
// its user, because Mount ran for the last one.
func (c *connState) startOver(session string) {
	c.by.session.key, c.by.inPage, c.by.userID, c.by.person, c.ended = session, session, "", guest, true
}

func (e *sessionEnd) worked() bool { return e != nil && e.works.Load() }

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

// endAfter closes the tabs of the session, if the method called EndSession. It comes after the
// answer, because the answer can have the cookie of a sign-out: a tab that loads before the
// browser has it is still signed in. own is the page of the method.
func (h *liveHandler) endAfter(end **sessionEnd, of visitor, own *session.Connection) {
	if !(*end).worked() {
		return
	}
	if own != nil && !(*end).hasCookie {
		closeEnded(own, sessionEnded)
	}
	h.process.endSession(of.session.key, of.sharedKey(), true, (*end).hasCookie, own)
	h.process.endSession(of.sharedKey(), "", true, (*end).hasCookie, own)
}

// removeFields removes the stored fields of the browser that sent r. The Authenticator can give an
// error or no user, because the app deleted the login already. The open tabs still know the group.
// It returns the keys of the sessions that end.
func (p *process) removeFields(w http.ResponseWriter, r *http.Request, name string) (keys map[string]bool) {
	keys = map[string]bool{}
	if name != "" {
		keys[sessionKey(name)] = true
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), maxEndTime)
	defer cancel()
	for _, h := range p.all() {
		next := h.signsIn(w, r)
		groups, isFound := map[string]bool{}, false
		if name != "" {
			groups, isFound = h.groupsOfTabs(sessionKey(name), next), len(h.registry.GetBySession(sessionKey(name))) > 0
		}
		v, err := h.visitorOf(r)
		if err == nil && (v.userID != "" || !isFound) { // else the login is gone, and this is the group of a guest
			keys[v.sharedKey()], isFound = true, true
			if v.userID == "" || v.userID != next {
				groups[v.groupID] = true
			}
		}
		if v.userID == "" {
			h.addTabsOf(r, keys)
		}
		if h.persistable == nil {
			continue
		}
		for groupID := range groups {
			_ = h.endInStore(ctx, groupID, nil) // it has a log line
		}
		if !isFound {
			logFailed(slog.LevelWarn, "EndSession did not find the session group, so its stored fields stay", err)
		}
	}
	return keys
}

// groupsOfTabs gives the groups of the open tabs of a session, without those of the user next.
func (h *liveHandler) groupsOfTabs(session, next string) map[string]bool {
	groups := map[string]bool{}
	for _, conn := range h.registry.GetBySession(session) {
		if conn.UserID == "" || conn.UserID != next {
			groups[conn.GroupID] = true
		}
	}
	return groups
}

// addTabsOf finds the open tabs that sent no session cookie, but the same login as r. It is for an
// app that deleted the login in its store, so that nobody knows the user of r. A different device
// with the same cookie can lose its connection, and its tab then comes back.
func (h *liveHandler) addTabsOf(r *http.Request, keys map[string]bool) {
	if loginOf(r) == "" {
		return
	}
	for _, conn := range h.registry.GetAll() {
		if conn.Shared != "" && isSameLogin(conn, r) {
			keys[conn.Shared] = true
		}
	}
}

// signsIn gives the user whom the answer w signs in, or "". The Authenticator gets only the cookies
// of the answer, so it cannot give a user whose login is of before. The fields of a user who signs
// in again are his own, so they stay.
func (h *liveHandler) signsIn(w http.ResponseWriter, r *http.Request) (userID string) {
	if w == nil || r == nil || h.persistable == nil {
		return ""
	}
	next := &http.Request{Method: http.MethodGet, URL: &url.URL{Path: r.URL.Path}, Host: r.Host, RequestURI: r.URL.Path, Header: http.Header{}}
	for _, c := range (&http.Response{Header: w.Header()}).Cookies() {
		if c.Value != "" && c.MaxAge >= 0 && !isOfCore(c.Name) {
			next.AddCookie(c)
		}
	}
	if len(next.Header) == 0 {
		return ""
	}
	if called("Authenticator.Identify", func() (err error) {
		userID, err = h.config.Authenticator.Identify(next)
		return err
	}) != nil {
		return ""
	}
	return userID
}

func (h *liveHandler) visitorOf(r *http.Request) (v visitor, err error) {
	err = calledInRequest("Authenticator", func() (err error) {
		if v.userID, err = h.config.Authenticator.Identify(r); err == nil {
			v.groupID, err = h.config.Authenticator.GetSessionGroup(r, v.userID)
		}
		return err
	})
	return v, err
}

// endInStores removes the stored fields of a group for each handler that the session uses.
func (h *liveHandler) endInStores(ctx context.Context, groupID string, r *http.Request) error {
	var failed []error
	ended := []*liveHandler{h} // one for each store
	for _, other := range h.process.all() {
		switch {
		case other == h:
		case slices.ContainsFunc(ended, func(e *liveHandler) bool { return sameStore(other, e) }):
			other.shared.clean(func(id string) bool { return id != groupID })
		case other.sharesLogin(h, groupID):
			ended = append(ended, other)
		}
	}
	for _, h := range ended {
		failed = append(failed, h.endInStore(ctx, groupID, r))
	}
	return errors.Join(failed...)
}

// endInStore leaves a mark in the store, see coreStore.end. It leaves none if nobody can get the group
// again, because the mark would stay for a day and anybody can make many: the browser that sent r did
// not have the group, or the group has no record.
func (h *liveHandler) endInStore(ctx context.Context, groupID string, r *http.Request) error {
	store := coreStore{h.config.SessionStore}
	end := store.end
	if strings.HasPrefix(groupID, anonGroupPrefix) {
		if memory, ok := store.store.(*MemorySessionStore); ok && !memory.has(store.session(groupID)) {
			return nil
		}
		if r != nil && !slices.ContainsFunc(r.CookiesNamed(sessionCookieName), func(c *http.Cookie) bool { return c.Value == groupID }) {
			end = store.delete
		}
	}
	if err := end(ctx, store.session(groupID)); err != nil {
		slog.Error("EndSession could not remove the stored fields",
			slog.String("component", "live_handler"), slog.String("group_id", groupID), slog.Any("error", err))
		return err
	}
	h.shared.clean(func(other string) bool { return other != groupID })
	return nil
}

// loadAgain closes a page whose save the store refused, because a different browser of the same
// group ended its session. It comes after the answer, which the request of a form with a file
// sends later.
func (p *livePage) loadAgain() {
	if p.over && p.conn != nil && p.out == outlet(p.conn) {
		closeEnded(p.conn, otherSession)
	}
}

// The client knows both texts.
const (
	sessionEnded = "session ended" // by this page. It must ask for the new cookie
	otherSession = "other session" // the page is not of the session that the browser has now
)

func closeEnded(conn *session.Connection, why string) { closeByServer(conn, WSCloseSessionEnded, why) }

// sessionKey is what core keeps and sends in place of the name of a session, which is a secret. The
// key of a first name has its time behind the hash.
func sessionKey(name string) string {
	key := hashKey(name)
	if _, at, ok := strings.Cut(name, "."); ok && len(at) < stampHash && isBase64URL(at) {
		key += at
	}
	return key
}

const stampHash = 11 // the size of a hashKey

// raceTime is how far apart two first names of one browser can be.
const raceTime = 30 * time.Second

// isRaced says if a and b are first names of one browser. If it opens several tabs at the same
// moment, no request has a cookie, so each answer gives a name, and the last one wins. Nobody signed
// in or out between them. The end of a session gives a name without a time.
func isRaced(a, b string) bool {
	if len(a) <= stampHash || len(b) <= stampHash {
		return false
	}
	atA, errA := strconv.ParseInt(a[stampHash:], 36, 64)
	atB, errB := strconv.ParseInt(b[stampHash:], 36, 64)
	return errA == nil && errB == nil && max(atA, atB)-min(atA, atB) < raceTime.Milliseconds()
}

func hashKey(text string) string {
	sum := sha256.Sum256([]byte(text))
	return base64.RawURLEncoding.EncodeToString(sum[:8])
}

// withoutCookie begins the session key of a user whose browser sends no cookie, as in a frame on a
// different site. All these browsers of the user are one session, and it can end more than once.
const withoutCookie = "~"

// browserSession is the session of a page. After its end, the page saves nothing and sends
// nothing, because an app can give the group of the session to the next person too.
type browserSession struct {
	of  *process
	key string // see sessionKey
}

func (s browserSession) isOver() bool { return s.of != nil && s.of.isOver(s.key) }

// visitor is the browser of a request, and its user.
type visitor struct {
	userID, groupID string
	person          string // see personOf. If nobody is signed in, it is the last one of the page
	session         browserSession
	name            string // of the session, or "" if the browser did not bring one that works
	hasCookie       bool   // it can be of a session that is over
	inPage          string // the session key for the page: also a new one, if the answer is a page
	isEnded         bool   // the page of the request is of a different person, or waits
	waits           bool   // the answer with the new name is on its way to the browser, see answerTime
}

// browser is the same in each request of the person, also if the browser sends no cookie. Guests
// without the cookie are one browser, if the app gives them one group.
func (v visitor) browser() browserKey {
	session := v.keptSession()
	if session == "" && v.sharedKey() != "" {
		session = v.session.key // the next request brings the cookie of this answer
	}
	return browserKey{session, v.groupID, v.userID}
}

// keptSession is "" for a guest whose browser sent no cookie.
func (v visitor) keptSession() string {
	switch {
	case v.name != "":
		return v.session.key
	case v.userID != "":
		return v.sharedKey()
	}
	return ""
}

// sharedKey names all browsers of a user, or of a guest of core, that send no cookie. It is "" for
// a guest whose group the app gives, because the group can have all guests.
func (v visitor) sharedKey() string { return sharedKeyOf(v.userID, v.groupID) }

func sharedKeyOf(userID, groupID string) string {
	switch {
	case userID != "":
		return withoutCookie + personOf(userID)
	case strings.HasPrefix(groupID, anonGroupPrefix):
		return withoutCookie + hashKey(groupID)
	}
	return ""
}

// stamp names the session and the person in the page. Nobody can read the name of the session in
// it. Without a session it has only the person.
func (v visitor) stamp() string { return v.inPage + v.person }

var guest = hashKey("\n")

// personOf gives the person of a page. It has always the size of a hashKey.
func personOf(userID string) string {
	if userID == "" {
		return guest
	}
	return hashKey("\n" + userID)
}

// owns says if a page stays. The page of a user goes to nobody else, and it stays his in each
// session. If nobody is signed in, or if it is the page of a guest, only the session can tell who is
// there: a login that ran out does not end it, and a sign-out does. Several first tabs of one browser
// have one name each, see isRaced.
//
// The first page of a guest without the cookie has a session too, and nobody knows if the browser
// takes it. A page with an id brought the cookie once. And if a user has no cookie any more, the app
// maybe deleted all of them at a logout.
func (v visitor) owns(page pageToken) bool {
	key, person := page.session(), page.person()
	if v.userID != "" && person != guest {
		return person == personOf(v.userID)
	}
	switch {
	case key == "":
		return person == guest || !v.session.of.isOver(withoutCookie+person)
	case key == v.session.key:
		return true
	case !v.hasCookie:
		return person == guest && page.id == ""
	}
	return isRaced(key, v.session.key) && !v.session.of.isOver(key)
}

// answerTime is how long core waits for the answer of a sign-in or a sign-out to arrive. Until then,
// the browser sends the old name, and its login says nothing. If the answer is lost, core then takes
// the login of the browser as it is.
const answerTime = 15 * time.Second

// What endedHeader has in place of a session.
const (
	waitsForAnswer = "~" // the page must ask again
	noSession      = "none"
)

// refuse answers a request of a page that is of a different person.
func (v visitor) refuse(w http.ResponseWriter) {
	now := cmp.Or(v.session.key, noSession)
	if v.waits {
		now = waitsForAnswer
	}
	w.Header().Set(endedHeader, now)
	http.Error(w, otherSession, http.StatusGone)
}

// askHeader is in the HEAD request of a page whose session is maybe over. The status 200 says that
// the page is still of the person at the browser.
const askHeader = "X-Lvt-Ask"

func (h *liveHandler) answerAsk(w http.ResponseWriter, r *http.Request, token pageToken) {
	if _, v, ok := h.identify(w, r, token); ok && v.isEnded {
		v.refuse(w)
	}
}

// identify finds the session and the user of a request. It returns r without the cookies of a
// session that is over. It returns false if it answered the request.
func (h *liveHandler) identify(w http.ResponseWriter, r *http.Request, token pageToken) (_ *http.Request, v visitor, ok bool) {
	v.name = sessionNameOf(r)
	v.hasCookie = v.name != ""
	brought, sent := "", r
	if v.hasCookie {
		brought = sessionKey(v.name)
	}
	key := w.Header().Get(endedHeader) // the app called EndSession before it called the handler
	isOver, isNew, hasAnswer := key != "", false, false
	if !isOver && v.hasCookie {
		isOver, isNew, hasAnswer = h.process.ended.has(brought)
	}
	if isNew && token != (pageToken{}) {
		v.session, v.isEnded, v.waits = browserSession{h.process, brought}, true, true
		return r, v, true
	}
	if isOver {
		r, v.name = withoutSession(r), ""
	}
	if v.userID, v.groupID, ok = h.authenticate(w, r); !ok {
		return r, v, false
	}
	if v.name != "" && r.Method == http.MethodGet && h.hasNewUser(brought, v.userID, r) {
		h.process.endSession(brought, "", true, true, nil)
		r, v.name, isOver = withoutSession(r), "", true
	}
	isPage := func() bool { return !WSIsUpgrade(r) && !wantsJSON(r) }
	switch {
	case key != "":
	case v.name != "":
		key = brought
	case isNew && isPage() && (v.userID != "" || hasAnswer):
		// The answer can sign the user in or out. Its name comes first, so this page asks when it connects.
		key = brought
	case isOver:
		if hasAnswer {
			h.process.warnNoAnswer.Do(func() {
				slog.Warn("A browser did not get the new cookie of a session that ended, so its page waited. If this occurs after each sign-in or sign-out, "+
					"the app calls livetemplate.EndSession too late: call it before you write the answer.", slog.String("path", r.URL.Path))
			})
		}
		key = renewSession(w, sent)
	case r.Method != http.MethodHead:
		key = setSession(w, r, !v.hasCookie)
	}
	if r.Method != http.MethodHead {
		setCookieIfNew(w, r, v.userID, v.groupID, h.config.CookieMaxAge)
	}
	if v.name != "" || isPage() {
		v.inPage = key
	}
	v.session = browserSession{h.process, key}
	if !v.hasCookie && token.id != "" { // the frame of a different site
		_, v.waits, _ = h.process.ended.has(v.sharedKey())
	}
	v.isEnded = v.waits || token.stamp != "" && !v.owns(token)
	v.person = personOf(v.userID)
	if v.userID == "" && token.stamp != "" && !v.isEnded {
		v.person = token.person()
	}
	return r, v, true
}

func withoutSession(r *http.Request) *http.Request {
	r = r.WithContext(r.Context()) // a copy
	r.Header = r.Header.Clone()
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if !isOfCore(c.Name) {
			r.AddCookie(c)
		}
	}
	return r
}

func isOfCore(cookie string) bool {
	switch cookie {
	case safeSessionCookie, plainSessionCookie, sessionCookieName, flashCookieName:
		return true
	}
	return false
}

// hasNewUser says if an open tab of the session shows this page to a user, and would now show it to
// a different one. Then the first user is gone, and nobody told core. Core asks the Authenticator
// with the address of the tab, because an app can take the user from it, and then two tabs are right
// at the same time. A user who becomes nobody is not enough: a login cookie can be valid for a part
// of the addresses only. Then a cookie that is gone gives a log line, because the hook is maybe
// missing.
//
// A tab that connected again while nobody was signed in is of its last person. If a user comes, it
// asks if he is this person.
func (h *liveHandler) hasNewUser(key, userID string, r *http.Request) bool {
	for _, other := range h.process.all() {
		for _, conn := range other.registry.GetBySession(key) {
			if other == h && userID != "" && conn.UserID != "" && conn.UserID != userID && conn.PageName == h.pageName(r, pageToken{}) && h.isGone(conn, r) {
				return true
			}
			if userID != "" && conn.UserID == "" && conn.Person != guest {
				closeEnded(conn, otherSession)
			}
			if !slices.Equal(conn.Cookies, r.Header["Cookie"]) {
				warnIfGone(conn.Cookies, r)
			}
		}
	}
	return false
}

// isGone says if the browser that sent r would now open the page of conn for a different user.
func (h *liveHandler) isGone(conn *session.Connection, r *http.Request) bool {
	again := r.Clone(r.Context())
	again.URL.RawQuery = conn.Query
	path, _, _ := strings.Cut(r.RequestURI, "?")
	again.RequestURI = path + "?" + conn.Query
	var now string
	err := calledInRequest("Authenticator.Identify", func() (err error) {
		now, err = h.config.Authenticator.Identify(again)
		return err
	})
	return now != conn.UserID && !cannotAnswer(err)
}

// warnedCookies has the names that a log line named, because one line for each is enough.
var warnedCookies sync.Map

func warnIfGone(before []string, r *http.Request) {
	for cookie := range strings.SplitSeq(loginOfCookies(before), ";") {
		name, _, _ := strings.Cut(cookie, "=")
		if _, err := r.Cookie(name); err == nil || name == "" {
			continue
		}
		if _, warned := warnedCookies.LoadOrStore(name, true); !warned {
			slog.Warn("A cookie went away while a tab with it is open. If it is the login of your app, call livetemplate.EndSession(w, r) in the handler that removes it. If not, ignore this line.",
				slog.String("cookie", name), slog.String("path", r.URL.Path))
		}
	}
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

func sameStore(a, b *liveHandler) bool {
	return isSame(a.config.SessionStore, b.config.SessionStore)
}

// process has the handlers of this process, until nobody uses them any more.
type process struct {
	mu       sync.Mutex
	handlers []weak.Pointer[liveHandler]
	closing  atomic.Int32 // how many calls of Shutdown run

	warnNoSession sync.Once
	warnNoAnswer  sync.Once
	ended         endedSessions
}

var thisProcess = &process{}

func (p *process) isOver(key string) bool {
	isOver, _, _ := p.ended.has(key)
	return isOver
}

// endedSessions has the sessions that are over, by sessionKey. A WebSocket cannot change the cookie,
// and an answer can be lost, so a browser can still send the old name.
//
// Anybody can send a name that he made up. So only a session with an open page here stays for long,
// and the others cannot take its place. Each list has a limit. But nobody can push out a session in
// the time in which its browser still waits for the answer, see answerTime. After it, a browser
// needs the list only if the answer was lost.
type endedSessions struct {
	mu     sync.RWMutex
	at     map[string]endedAt
	opened []endedSession // had an open page here
	others []endedSession
}

type endedAt struct {
	time.Time
	hasAnswer bool // an answer over HTTP brings the browser its new name
}

type endedSession struct {
	key string
	at  time.Time
}

const (
	keepOpened = 24 * time.Hour
	keepOthers = 10 * time.Minute
	maxOpened  = 200_000 // 25 MB
	maxOthers  = 50_000  // 6 MB
)

// has says also if the end was less than answerTime ago.
func (e *endedSessions) has(key string) (isOver, isNew, hasAnswer bool) {
	e.mu.RLock()
	at, isOver := e.at[key]
	e.mu.RUnlock()
	return isOver, isOver && time.Since(at.Time) < answerTime, at.hasAnswer
}

// add notes the end of a session. It returns false if the session was over before.
func (e *endedSessions) add(key string, hadPage, hasAnswer bool) bool {
	return e.addAt(time.Now(), key, hadPage, hasAnswer)
}

// addOld is for a name that no answer takes away, because the browser does not have it any more.
func (e *endedSessions) addOld(key string) {
	e.addAt(time.Now().Add(-answerTime), key, true, false)
}

func (e *endedSessions) addAt(now time.Time, key string, hadPage, hasAnswer bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.opened = e.forget(e.opened, now, keepOpened, maxOpened)
	e.others = e.forget(e.others, now, keepOthers, maxOthers)
	if _, isOver := e.at[key]; isOver && !strings.HasPrefix(key, withoutCookie) {
		return false
	}
	if e.at == nil {
		e.at = map[string]endedAt{}
	}
	e.at[key] = endedAt{now, hasAnswer}
	if hadPage {
		e.opened = append(e.opened, endedSession{key, now})
	} else {
		e.others = append(e.others, endedSession{key, now})
	}
	return true
}

func (e *endedSessions) forget(list []endedSession, now time.Time, keep time.Duration, most int) []endedSession {
	for len(list) > 0 {
		if age := now.Sub(list[0].at); age < answerTime || age < keep && len(list) < most {
			break
		}
		if e.at[list[0].key].Equal(list[0].at) { // else it ended again
			delete(e.at, list[0].key)
		}
		list = list[1:]
	}
	return list
}

// endSession closes the tabs of a session in all handlers, and those of the same user without the
// cookie. If the session has a first name, it also ends the other first names of its users, because
// they can be of this browser, see isRaced. If one is of a different device, its page asks and stays.
// users has the sharedKeys of the users that the caller knows.
// tells is false for a message of a different server. For hasAnswer, see endedAt. The page
// own runs nothing more, but it gets time for the answer to its request, which can lead to a
// different page.
func (p *process) endSession(key, users string, tells, hasAnswer bool, own *session.Connection) {
	if key == "" {
		return
	}
	keys, handlers := map[string]bool{key: true}, p.all()
	hasPage := slices.ContainsFunc(handlers, func(h *liveHandler) bool { return len(h.registry.GetBySession(key)) > 0 })
	if !p.ended.add(key, hasPage, hasAnswer) {
		return
	}
	for _, h := range handlers {
		for _, conn := range h.registry.GetBySession(key) {
			keys[sharedKeyOf(conn.UserID, conn.GroupID)] = true
			if conn.Person != guest {
				users += withoutCookie + conn.Person
			}
		}
	}
	delete(keys, "")
	for other := range keys {
		if other != key {
			p.ended.add(other, false, hasAnswer)
		}
		p.closeTabsOf(other, hasAnswer, own)
		if tells {
			p.tellEnd(other, users, hasAnswer)
		}
	}
	for _, h := range handlers {
		for _, conn := range h.registry.GetAll() {
			if conn.Session != key && isRaced(conn.Session, key) && conn.Person != guest && strings.Contains(users, conn.Person) {
				p.ended.addOld(conn.Session)
				p.closeTabsOf(conn.Session, false, own)
			}
		}
	}
}

func (p *process) closeTabsOf(key string, hasAnswer bool, own *session.Connection) {
	for _, h := range p.all() {
		for _, conn := range h.registry.GetBySession(key) {
			p.ended.add(conn.Session, true, hasAnswer)
			if conn == own {
				own.ClosedByApp.Store(true)
				time.AfterFunc(maxEndTime, func() { closeEnded(own, otherSession) })
				continue
			}
			closeEnded(conn, otherSession)
		}
	}
}

func (p *process) tellEnd(key, users string, hasAnswer bool) {
	eachBroadcaster(func(_ *liveHandler, tab pubsub.TopicActionBroadcaster) {
		go func() {
			err := called(pubSubCall, func() error {
				return tab.PublishToTopic(changedTopic, actionEndSession, map[string]interface{}{"session": key, "users": users, "answer": hasAnswer})
			})
			logFailed(slog.LevelWarn, "Failed to tell the other servers that a session ended", err)
		}()
	})
}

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
