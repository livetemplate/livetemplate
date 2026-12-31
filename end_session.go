package livetemplate

import (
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
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	lvtcontext "github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/pubsub"
)

// A page never changes its session. A session is one person at one browser, from one sign-out to
// the next, and a cookie has its random name. Core writes a hash of the name into the page, and
// each request of the page brings both. If they do not match, the browser loads the page again,
// see identify.
//
// The end of a session gives the browser a new name. So what is left under the old name, in core
// or in the browser, never gets to the next person. To clean it only saves memory.

// EndSession ends the session of the browser that sent r. All its open tabs, of each handler in
// this process, load their page again and start fresh. Call it in each HTTP handler that signs a
// user out and that is no LiveTemplate action, before it writes the answer:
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
	keys := p.removeFields(r, name)
	go func() {
		// After the answer: a tab that loads before the browser has it is still signed in. An app
		// can give a request a context that never ends.
		select {
		case <-r.Context().Done():
		case <-time.After(maxEndTime):
		}
		for key := range keys {
			p.endSession(key, true, nil)
		}
	}()
}

// EndSession ends the session of this browser, as at a sign-out. After the answer to this
// action, its open tabs load their page again and start fresh, also the one of the action:
//
//	func (c *AccountController) SignOut(_ AccountState, ctx *livetemplate.Context) (AccountState, error) {
//		return AccountState{}, ctx.EndSession()
//	}
//
// It removes the lvt:"persist" fields of the session group. If the SessionStore fails, the session
// is over too, and EndSession returns an error. It does not remove a login cookie of the
// app. Do this in the same action, before or after it.
//
// In Mount it works when the browser loads the page. The page can stay open, and it does not end
// the session again when Mount runs again. Everywhere else it returns an error.
func (c *Context) EndSession() error {
	if c.shared == nil || c.shared.end.where == endsNoHandler {
		return nil
	}
	return c.shared.end.run(c)
}

// endByPage gives a new session to the browser of a page that ended the old one over its
// WebSocket, which cannot change a cookie. Without an open tab here, there is nothing to end.
func (h *liveHandler) endByPage(w http.ResponseWriter, r *http.Request, token pageToken) {
	name := sessionNameOf(r)
	if name == "" || !strings.HasPrefix(token.stamp, sessionKey(name)) {
		return // it has a new one already
	}
	w.Header().Set(endedHeader, renewSession(w, r))
	if slices.ContainsFunc(h.process.all(), func(h *liveHandler) bool { return len(h.registry.GetBySession(sessionKey(name))) > 0 }) {
		h.process.endSession(sessionKey(name), true, nil)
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
func setSession(w http.ResponseWriter, r *http.Request) (key string) {
	cookie := &http.Cookie{
		Name: plainSessionCookie, Value: rand.Text(), Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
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
	return setSession(w, r)
}

// endPlace says which code of the app has a Context, and so what EndSession does.
type endPlace uint8

const (
	endsNoHandler endPlace = iota // a unit test, and a Mount that has nothing to end
	endsNowhere
	endsInAction // also in the Mount of a link
	endsInLoad   // the Mount of a page load
)

// mountEnds says what EndSession does in a later Mount of an open page. If the load of the page
// ended the session, the page is of the new one, and must not end it.
func (c *connState) mountEnds() endPlace {
	if c.ended {
		return endsNoHandler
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
	if err := e.h.endInStores(ctx, c.groupID); err != nil {
		return endError{err}
	}
	return nil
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
	c.by.session.key, c.by.inPage, c.by.userID, c.ended = session, session, "", true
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
	h.process.endSession(of.session.key, true, own)
	h.process.endSession(of.sharedKey(), true, own)
}

// removeFields removes the stored fields of the browser that sent r. The Authenticator can give an
// error or no user, because the app deleted the login already. The open tabs still know the group.
// It returns the keys of the sessions that end.
func (p *process) removeFields(r *http.Request, name string) (keys map[string]bool) {
	keys = map[string]bool{}
	if name != "" {
		keys[sessionKey(name)] = true
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), maxEndTime)
	defer cancel()
	for _, h := range p.all() {
		groups := map[string]bool{}
		if name != "" {
			for _, conn := range h.registry.GetBySession(sessionKey(name)) {
				groups[conn.GroupID] = true
			}
		}
		v, err := h.visitorOf(r)
		if err == nil && (v.userID != "" || len(groups) == 0) { // else the login is gone, and this is the group of a guest
			groups[v.groupID], keys[v.sharedKey()] = true, true
		}
		if h.persistable == nil {
			continue
		}
		for groupID := range groups {
			_ = h.endInStore(ctx, groupID) // it has a log line
		}
		if len(groups) == 0 {
			logFailed(slog.LevelWarn, "EndSession did not find the session group, so its stored fields stay", err)
		}
	}
	return keys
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
func (h *liveHandler) endInStores(ctx context.Context, groupID string) error {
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
		failed = append(failed, h.endInStore(ctx, groupID))
	}
	return errors.Join(failed...)
}

func (h *liveHandler) endInStore(ctx context.Context, groupID string) error {
	store := coreStore{h.config.SessionStore}
	if err := store.end(ctx, store.session(groupID)); err != nil {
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

// sessionKey is what core keeps and sends in place of the name of a session, which is a secret.
func sessionKey(name string) string { return hashKey(name) }

const stampHash = 11 // the size of a hashKey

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
	session         browserSession
	name            string // of the session, or "" if the browser did not bring one that works
	hasCookie       bool   // it can be of a session that is over
	inPage          string // the session key for the page: also a new one, if the answer is a page
	isEnded         bool   // the page of the request is of a different session, or of a different user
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
		return withoutCookie + hashKey("\n"+userID)
	case strings.HasPrefix(groupID, anonGroupPrefix):
		return withoutCookie + hashKey(groupID)
	}
	return ""
}

// stamp names the session and its user in the page. Nobody can read the name of the session in
// it. Without a session it has only the user.
func (v visitor) stamp() string { return stampOf(v.inPage, v.userID) }

func stampOf(key, userID string) string { return key + hashKey(key+"\n"+userID) }

// isOther says if a page is of a different session or of a different user. A guest who signs in
// keeps the open pages. The first page of a browser without the cookie has a session too, and nobody
// knows if the browser takes it. A page with an id brought the cookie once.
func (v visitor) isOther(page pageToken) bool {
	stamp := page.stamp
	key := stamp[:max(0, len(stamp)-stampHash)]
	return key != "" && key != v.session.key && (v.hasCookie || page.id != "") ||
		stamp != stampOf(key, v.userID) && stamp != stampOf(key, "")
}

// identify finds the session and the user of a request. It returns r without the cookies of a
// session that is over. It returns false if it answered the request.
func (h *liveHandler) identify(w http.ResponseWriter, r *http.Request, token pageToken) (_ *http.Request, v visitor, ok bool) {
	v.name = sessionNameOf(r)
	v.hasCookie = v.name != ""
	brought := ""
	if v.hasCookie {
		brought = sessionKey(v.name)
	}
	key := w.Header().Get(endedHeader) // the app called EndSession before it called the handler
	renew := func() {
		if key == "" {
			key = renewSession(w, r)
		}
		r, v.name = withoutSession(r), ""
	}
	if key != "" || v.name != "" && h.process.isOver(brought) {
		renew()
	}
	if v.userID, v.groupID, ok = h.authenticate(w, r); !ok {
		return r, v, false
	}
	if v.name != "" && r.Method == http.MethodGet && h.hasNewUser(brought, v.userID, r) {
		h.process.endSession(brought, true, nil)
		renew()
	}
	switch {
	case v.name != "":
		key = brought
	case key == "":
		key = setSession(w, r)
	}
	setCookieIfNew(w, r, v.userID, v.groupID, h.config.CookieMaxAge)
	if v.name != "" || !WSIsUpgrade(r) && !wantsJSON(r) {
		v.inPage = key
	}
	v.session = browserSession{h.process, key}
	v.isEnded = token.stamp != "" && v.isOther(token)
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
func (h *liveHandler) hasNewUser(key, userID string, r *http.Request) bool {
	for _, other := range h.process.all() {
		for _, conn := range other.registry.GetBySession(key) {
			if other == h && userID != "" && conn.UserID != "" && conn.UserID != userID && conn.PageName == h.pageName(r, pageToken{}) && h.isGone(conn, r) {
				return true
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

	warnNoSession sync.Once

	// ended has the sessions that are over, by sessionKey. A WebSocket cannot change the cookie,
	// and an answer can be lost, so a browser can still send the old name.
	ended   map[string]time.Time
	endedMu sync.RWMutex
	swept   time.Time
}

// keepEnded is how long core remembers that a session is over.
const keepEnded = 24 * time.Hour

var thisProcess = &process{}

func (p *process) isOver(key string) bool {
	p.endedMu.RLock()
	defer p.endedMu.RUnlock()
	_, over := p.ended[key]
	return over
}

// endSession closes the tabs of a session in all handlers, and those of the same user without the
// cookie. tells is false for a message of a different server. The page own runs nothing more,
// but it gets time for the answer to its request, which can lead to a different page.
func (p *process) endSession(key string, tells bool, own *session.Connection) {
	if key == "" || !strings.HasPrefix(key, withoutCookie) && !p.isNowOver(key) {
		return
	}
	keys, handlers := map[string]bool{key: true}, p.all()
	for _, h := range handlers {
		for _, conn := range h.registry.GetBySession(key) {
			keys[sharedKeyOf(conn.UserID, conn.GroupID)] = true
		}
	}
	delete(keys, "")
	for key := range keys {
		for _, h := range handlers {
			for _, conn := range h.registry.GetBySession(key) {
				p.isNowOver(conn.Session)
				if conn == own {
					own.ClosedByApp.Store(true)
					time.AfterFunc(maxEndTime, func() { closeEnded(own, otherSession) })
					continue
				}
				closeEnded(conn, otherSession)
			}
		}
		if tells {
			p.tellEnd(key)
		}
	}
}

func (p *process) tellEnd(key string) {
	eachBroadcaster(func(_ *liveHandler, tab pubsub.TopicActionBroadcaster) {
		go func() {
			err := called(pubSubCall, func() error {
				return tab.PublishToTopic(changedTopic, actionEndSession, map[string]interface{}{"session": key})
			})
			logFailed(slog.LevelWarn, "Failed to tell the other servers that a session ended", err)
		}()
	})
}

// isNowOver notes the end of a session. It returns false if the session was over before.
func (p *process) isNowOver(key string) bool {
	p.endedMu.Lock()
	defer p.endedMu.Unlock()
	if _, over := p.ended[key]; over {
		return false
	}
	if now := time.Now(); now.Sub(p.swept) > time.Hour {
		p.swept = now
		for key, at := range p.ended {
			if now.Sub(at) > keepEnded {
				delete(p.ended, key)
			}
		}
	}
	if p.ended == nil {
		p.ended = map[string]time.Time{}
	}
	p.ended[key] = time.Now()
	return true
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
