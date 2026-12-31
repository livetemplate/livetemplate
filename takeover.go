package livetemplate

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	lvtcontext "github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/session"
)

// leftForm is what a form with a file changed. A page takes it over in two cases: its WebSocket
// broke and opened again while the form ran, or the form ran beside a slow click. The page
// takes the fields without a tag, the errors, the flash and the files. The store has the rest,
// but the slow click saves all fields of its tab again, so then the page also takes the
// lvt:"persist" fields.
//
// Core cannot see a change in the same slice, map or pointer. So Mount also runs again, as after
// Changed, except if the page after a slow click changes exactly as the one of the form did.
type leftForm struct {
	from    *session.Connection // that ran the form, or nil
	id      string              // of the page
	owner   browserKey
	login   string     // see loginOf
	page    string     // its pageName
	connSt  *connState // has the errors and the flash, also those of later actions
	uploads uploadRegistry
	stored  []string        // the lvt:"persist" fields that changed
	request context.Context // of the browser
	inPlace []int           // the fields that can have changed in place

	// Only of a method that ran beside a click.
	asked   *session.StateAsk // the state of the page at the end of the method
	view    *Page             // the page of the request before the method, see viewOf
	change  viewChange        // that the method made of it
	touched viewChange        // the part of it that was in place

	mu     sync.Mutex
	fields map[int]leftField // the other changed fields of the state, by index
}

type leftField struct {
	before, after reflect.Value
}

// leftFormTTL is the time in which a new WebSocket takes a form over. The client opens it
// soon after the break.
const leftFormTTL = pendingMessagesTTL

// fieldsOf gives the state with its fields as they are now.
func fieldsOf(state any) reflect.Value {
	v := reflect.ValueOf(state)
	if v.Kind() != reflect.Pointer {
		return v
	}
	c := reflect.New(v.Type().Elem()).Elem()
	if !v.IsNil() {
		c.Set(v.Elem())
	}
	return c
}

// sameValue compares two fields. It looks into no map, slice and pointer, because the app can
// share them with other goroutines, and only the app knows the lock. So a change inside the
// same map is no change here.
func sameValue(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Slice:
		return a.IsNil() == b.IsNil() && a.Len() == b.Len() && (a.Len() == 0 || a.UnsafePointer() == b.UnsafePointer())
	case reflect.Map, reflect.Func:
		return a.UnsafePointer() == b.UnsafePointer()
	case reflect.Array:
		for i := range a.Len() {
			if !sameValue(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i := range a.NumField() {
			if !sameValue(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	case reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return a.Elem().Type() == b.Elem().Type() && sameValue(a.Elem(), b.Elem())
	}
	return a.Equal(b)
}

// ownCopy gives a value that a different page can use while the old one still runs. A map has
// none, because a copy must read it.
func ownCopy(v reflect.Value) (reflect.Value, bool) {
	t := v.Type()
	if v.Kind() == reflect.Interface && !v.IsNil() {
		t = v.Elem().Type()
	}
	if hasMap(t) {
		return v, false
	}
	if v.Kind() == reflect.Slice && !v.IsNil() {
		return reflect.AppendSlice(reflect.MakeSlice(v.Type(), 0, v.Len()), v), true
	}
	return v, true
}

func hasMap(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Map:
		return true
	case reflect.Slice, reflect.Array:
		return hasMap(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if hasMap(t.Field(i).Type) {
				return true
			}
		}
	}
	return false
}

// refers reports whether a value can change in place, in a slice, a map or behind a pointer.
func refers(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Slice, reflect.Map, reflect.Pointer, reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return true
	case reflect.Array:
		return refers(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if refers(t.Field(i).Type) {
				return true
			}
		}
	}
	return false
}

// changedBy fills the fields of form. before is the state before the method.
func (form *leftForm) changedBy(h *liveHandler, before reflect.Value) {
	after := fieldsOf(form.connSt.state)
	form.fields = map[int]leftField{}
	if before.Kind() != reflect.Struct {
		return
	}
	isStored := map[int]bool{}
	if h.persistable != nil {
		for _, f := range h.persistable.PersistFields() {
			isStored[f.index] = f.sync || form.from != nil
		}
	}
	for i := range before.NumField() {
		old, now := before.Field(i), after.Field(i)
		if isStored[i] || !before.Type().Field(i).IsExported() {
			continue
		}
		if sameValue(old, now) {
			if !now.IsZero() && refers(now.Type()) {
				form.inPlace = append(form.inPlace, i)
			}
			continue
		}
		if form.from != nil {
			var ok bool
			if now, ok = ownCopy(now); !ok {
				continue
			}
		}
		form.fields[i] = leftField{before: old, after: now}
	}
	form.stored = form.connSt.changed
}

// leaveForm keeps what a form changed for a newer WebSocket of the page.
func (h *liveHandler) leaveForm(token pageToken, form *leftForm, before reflect.Value) {
	if form.connSt.over || isOver(&form.connSt.life) { // the session ended while the form ran, so its data is of the last person
		return
	}
	form.changedBy(h, before)
	h.keepLeft(token, form, form.from)
}

// keepLeft keeps form, and tells it to a WebSocket of the page that is newer than own.
func (h *liveHandler) keepLeft(token pageToken, form *leftForm, own *session.Connection) {
	h.keepForm(token, form)
	if newer := h.connectionOf(token, form.owner.userID, form.owner.groupID); newer != nil && newer != own {
		newer.EnqueueDispatchMerged(&session.DispatchRequest{Action: actionLeft})
	}
}

// afterRequest calls f when the handlers of a request ended. Middleware can commit its
// transaction only then, and before that, Mount of a WebSocket reads the old data.
func afterRequest(request context.Context, f func()) {
	if request.Done() == nil { // not from net/http
		f()
		return
	}
	context.AfterFunc(request, f)
}

func (h *liveHandler) keepForm(token pageToken, form *leftForm) {
	form.id = token.id
	form.connSt.left = form
	h.leftForms.Store(token.id, form)
	time.AfterFunc(leftFormTTL, func() { h.leftForms.CompareAndDelete(token.id, form) })
}

// followLeft gives a kept form the newer data of its page, so that later actions count too.
func (p *livePage) followLeft() {
	form := p.left
	if form == nil {
		return
	}
	if v, _ := p.h.leftForms.Load(form.id); v != any(form) { // its time is over, or a new WebSocket has it
		p.left = nil
		return
	}
	v := fieldsOf(p.state)
	form.mu.Lock()
	defer form.mu.Unlock()
	for i, field := range form.fields {
		field.after, _ = ownCopy(v.Field(i))
		form.fields[i] = field
	}
}

// leftForm gives the form that this WebSocket can take over, or nil. A different login takes
// nothing: the browser can belong to the next person now.
func (s *socket) leftForm() *leftForm {
	v, _ := s.h.leftForms.Load(s.token.id)
	form, _ := v.(*leftForm)
	if form == nil || form.from == s.connection || form.owner != (browserKey{s.groupID, s.userID}) || form.page != s.connSt.pageName ||
		form.login != loginOf(s.r) || form.from != nil && (form.from.ClosedByApp.Load() || form.from.Serial > s.connection.Serial) {
		return nil
	}
	return form
}

// fitting gives the changed fields that the page takes. all is false if the page has a newer
// value for some. On a new WebSocket, these are the values that its Mount loaded. Beside a click,
// they are those that the page got after the end of the method.
func (s *socket) fitting(form *leftForm, isBeside bool) (fields map[int]reflect.Value, all bool) {
	form.mu.Lock()
	defer form.mu.Unlock()
	fields, all = map[int]reflect.Value{}, true
	if len(form.fields) == 0 {
		return fields, true
	}
	var start reflect.Value
	if !isBeside {
		if state, err := s.h.cloneStateTyped(); err == nil {
			start = fieldsOf(state)
		}
	}
	now := fieldsOf(s.connSt.state)
	atEnd := now
	if isBeside && form.asked.IsAnswered {
		atEnd = fieldsOf(form.asked.State)
	}
	for i, field := range form.fields {
		if isBeside && sameValue(now.Field(i), atEnd.Field(i)) || sameValue(now.Field(i), field.before) || start.IsValid() && sameValue(now.Field(i), start.Field(i)) {
			fields[i] = field.after
		} else {
			all = false
		}
	}
	return fields, all
}

// takeLeft takes over what a form changed on an older WebSocket of this page.
func (s *socket) takeLeft() {
	form := s.leftForm()
	if form == nil || !s.h.leftForms.CompareAndDelete(s.token.id, form) {
		return
	}
	fields, _ := s.fitting(form, false)
	s.takeForm(form, fields)
	if len(form.inPlace) > 0 {
		afterRequest(form.request, func() { s.live.reads.signal(1) })
	}
}

// takeBeside changes the page as a form did whose method ran beside a click. If this is not the
// change that the form made of its own page, both changed the same data, or core does not see
// each change. Then Mount runs again and decides. It returns the address if Mount redirects.
func (s *socket) takeBeside(form *leftForm, n uint64) (to *redirect) {
	view, isOther := s.h.config.Template.viewOf(s.connSt.state), form.view.changeTo(s.connSt.state).overlaps(form.change)
	fields, _ := s.fitting(form, true)
	s.takeForm(form, fields)
	after, inPlace := fieldsOf(form.connSt.state), map[int]reflect.Value{}
	for _, i := range form.inPlace {
		field := map[int]reflect.Value{i: after.Field(i)}
		if view.changeTo(withFields(s.connSt.state, field)).overlaps(form.touched) {
			maps.Copy(inPlace, field)
		}
	}
	if len(inPlace) > 0 {
		s.live.keep(withFields(s.connSt.state, inPlace))
	}
	if isOther || !bytes.Equal(view.changeTo(s.connSt.state).message, form.change.message) {
		again := &turn{msg: message{N: n}}
		defer s.h.closeTabs(&again.end, s.groupID, s.connection)
		var err error
		if to, err = s.live.refresh(again); err != nil {
			s.live.reads.failed(1) // so Mount runs again later
		}
	}
	return to
}

// takeEnded takes over a form whose method ended after this WebSocket opened. If Mount loaded
// a field too early, it runs one more time.
func (s *socket) takeEnded() {
	form := s.leftForm()
	if form == nil {
		return
	}
	t := &turn{cause: causePush, ctx: context.Background(), msg: message{Action: actionLeft}, noMethod: true}
	if _, all := s.fitting(form, false); !all {
		if s.connection.ClosedByApp.Load() {
			return
		}
		t.cause, t.msg, t.noMethod = causeRemount, message{Action: actionRemount, Data: s.connSt.mountData}, false
		t.ctx = s.r.Context() // see fromServer
	}
	t.tr = newTrace(s.h.config.Template, "websocket", "Push")
	defer s.h.closeTabs(&t.end, s.groupID, s.connection)
	res := s.live.settle(t)
	if s.connection.ClosedByApp.Load() {
		return
	}
	s.takeLeft()
	res.silent = false
	s.live.show(t, &res)
}

// takeForm changes the page as the form did.
func (s *socket) takeForm(form *leftForm, fields map[int]reflect.Value) {
	// The store can have a later change of a different tab.
	if len(form.stored) > 0 {
		if _, err := s.h.takeFromStore(s.connSt, func(_ int, f persistFieldInfo, _ uint64) bool { return slices.Contains(form.stored, f.jsonName) }); err != nil && err != errSessionOver {
			slog.Warn("The page shows the stored fields from before a form with a file",
				slog.String("component", "live_handler"),
				slog.String("group_id", s.groupID),
				slog.Any("error", err))
		}
	}
	s.connSt.left = nil
	s.live.keep(withFields(s.connSt.state, fields))
	if len(fields)+len(form.stored) > 0 && s.page.mount.left > 0 {
		s.page.mount.stale = true // see changedData
	}
	s.connSt.takeMessages(form.connSt)
	s.page.uploads = showPosted(s.page.uploads, s.uploadRegistry, form.uploads)
	// The browser can lose this WebSocket too.
	next := &leftForm{from: s.connection, owner: form.owner, login: form.login, page: form.page, connSt: s.connSt, uploads: form.uploads, stored: form.stored, request: form.request,
		fields: map[int]leftField{}}
	form.mu.Lock()
	for i, field := range form.fields {
		if value, ok := ownCopy(fieldsOf(s.connSt.state).Field(i)); ok {
			next.fields[i] = leftField{before: field.before, after: value}
		}
	}
	form.mu.Unlock()
	s.h.keepForm(s.token, next)
}

// withFields gives a copy of state with some new fields.
func withFields(state any, fields map[int]reflect.Value) any {
	old := reflect.ValueOf(state)
	next := reflect.New(reflect.Indirect(old).Type())
	next.Elem().Set(reflect.Indirect(old))
	for i, value := range fields {
		next.Elem().Field(i).Set(value)
	}
	if old.Kind() == reflect.Pointer {
		return next.Interface()
	}
	return next.Elem().Interface()
}

// loginOf gives the cookies of a request. An app can have a login cookie of its own that core
// does not know. So two requests with different cookies can be of two persons. The cookies of
// the known counters of visitors change without a new person.
func loginOf(r *http.Request) string {
	return loginOfCookies(r.Header["Cookie"])
}

func loginOfCookies(headers []string) string {
	header := strings.Join(headers, "; ")
	if header == "" {
		return ""
	}
	cookies := strings.Split(header, ";")
	cookies = slices.DeleteFunc(cookies, func(c string) bool {
		name, _, _ := strings.Cut(strings.TrimSpace(c), "=")
		return name == "" || name == flashCookieName || counterCookies.MatchString(name)
	})
	for i := range cookies {
		cookies[i] = strings.TrimSpace(cookies[i])
	}
	slices.Sort(cookies) // the browser can change the order
	return strings.Join(cookies, ";")
}

// counterCookies are whole names, because an app can call its login cookie _gallery_session.
// A name that is missing here only makes a form run without the fields of its open page.
var counterCookies = regexp.MustCompile(`^(?:` + strings.Join([]string{
	`_ga(?:_[A-Z0-9]{10})?`, `_gat(?:_gtag)?(?:_UA[-_]\d+[-_]\d+)?`, `_gid`, `_gcl_(?:au|aw|dc|gb|gs|ag)`,
	`_fb[pc]`,
	`_hjSession(?:User)?_\d+`,
	`_pk_(?:id|ses|ref)(?:\.\d+\.[0-9a-f]+)?`,
	`_clck`, `_clsk`, `_uet[sv]id`,
	`__utm[abctvz]`,
	`mp_[0-9a-f]{32}_mixpanel`,
	`ph_phc_[A-Za-z0-9]+_posthog`,
	`__cf_bm`,
}, "|") + `)$`)

func isSameLogin(conn *session.Connection, r *http.Request) bool {
	return slices.Equal(conn.Cookies, r.Header["Cookie"]) || loginOfCookies(conn.Cookies) == loginOf(r)
}

// takeMessages replaces the errors of the page with those of a form on an older WebSocket,
// and adds its flash.
func (c *connState) takeMessages(from *connState) {
	messages := from.getMessages()
	from.messagesMu.RLock()
	expiry := maps.Clone(from.flashExpiry)
	from.messagesMu.RUnlock()
	c.clearErrors()
	for key, message := range messages {
		flash, isFlash := strings.CutPrefix(key, lvtcontext.FlashPrefix)
		if !isFlash {
			c.setError(key, message)
			continue
		}
		var rest time.Duration
		if end, ok := expiry[flashKey(flash)]; ok {
			rest = max(time.Until(end), 1)
		}
		c.setFlash(flash, message, rest)
	}
}
