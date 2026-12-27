package livetemplate

import (
	"log/slog"
	"maps"
	"reflect"
	"strings"
	"sync"
	"time"

	lvtcontext "github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/session"
)

// leftForm is what a form with a file changed on its page. If the WebSocket of the page
// breaks and opens again while the form runs, the new one starts from Mount and the stored
// fields. So it takes the rest from here: the fields without a tag, the errors, the flash
// and the files.
type leftForm struct {
	from    *session.Connection // that ran the form, or nil
	id      string              // of the page
	owner   browserKey
	page    string     // its pageName
	connSt  *connState // has the errors and the flash, also those of later actions
	uploads uploadRegistry

	mu     sync.Mutex
	fields map[int]reflect.Value // the changed fields of the state, by index
}

// leftFormTTL is the time in which a new WebSocket takes a form over. The client opens it
// soon after the break.
const leftFormTTL = pendingMessagesTTL

// copyFields copies the fields of a state. It goes one level into maps and slices, because a
// method can change them in place.
func copyFields(state any) map[int]reflect.Value {
	v := reflect.Indirect(reflect.ValueOf(state))
	if v.Kind() != reflect.Struct {
		return nil
	}
	fields := make(map[int]reflect.Value, v.NumField())
	for i := range v.NumField() {
		if v.Type().Field(i).IsExported() {
			fields[i] = copyField(v.Field(i))
		}
	}
	return fields
}

func copyField(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Slice:
		if !v.IsNil() {
			return reflect.AppendSlice(reflect.MakeSlice(v.Type(), 0, v.Len()), v)
		}
	case reflect.Map:
		if !v.IsNil() {
			m := reflect.MakeMapWithSize(v.Type(), v.Len())
			for key, value := range v.Seq2() {
				m.SetMapIndex(key, value)
			}
			return m
		}
	}
	c := reflect.New(v.Type()).Elem()
	c.Set(v)
	return c
}

// sameField compares two values. It does not follow a pointer, because other goroutines of
// the app can write there.
func sameField(a, b reflect.Value) bool {
	switch a.Kind() {
	case reflect.Slice, reflect.Array:
		if a.Kind() == reflect.Slice && a.IsNil() != b.IsNil() || a.Len() != b.Len() {
			return false
		}
		for i := range a.Len() {
			if !sameField(a.Index(i), b.Index(i)) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.IsNil() != b.IsNil() || a.Len() != b.Len() {
			return false
		}
		for key, value := range a.Seq2() {
			if other := b.MapIndex(key); !other.IsValid() || !sameField(value, other) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i := range a.NumField() {
			if !sameField(a.Field(i), b.Field(i)) {
				return false
			}
		}
		return true
	case reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() == b.IsNil()
		}
		return a.Elem().Type() == b.Elem().Type() && sameField(a.Elem(), b.Elem())
	case reflect.Func:
		return true // nobody can compare two of them
	}
	return a.Equal(b)
}

// leaveForm keeps what a form changed since before, and tells it to a newer WebSocket of the
// page.
func (h *liveHandler) leaveForm(token pageToken, form *leftForm, before map[int]reflect.Value) {
	if form.connSt.over { // the session ended while the form ran, so its data is of the last person
		return
	}
	after := reflect.Indirect(reflect.ValueOf(form.connSt.state))
	form.fields = map[int]reflect.Value{}
	for i, old := range before {
		if !sameField(old, after.Field(i)) {
			form.fields[i] = copyField(after.Field(i))
		}
	}
	h.keepForm(token, form)
	if newer := h.connectionOf(token, form.owner.userID, form.owner.groupID); newer != nil && newer != form.from {
		newer.EnqueueDispatchMerged(&session.DispatchRequest{Action: actionLeft})
	}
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
	v := reflect.Indirect(reflect.ValueOf(p.state))
	form.mu.Lock()
	defer form.mu.Unlock()
	for i := range form.fields {
		form.fields[i] = copyField(v.Field(i))
	}
}

// takeLeft takes over what a form changed on an older WebSocket of this page. It reports
// whether there was something.
func (s *socket) takeLeft() bool {
	v, _ := s.h.leftForms.Load(s.token.id)
	form, _ := v.(*leftForm)
	if form == nil || form.from == s.connection || form.owner != (browserKey{s.groupID, s.userID}) || form.page != s.connSt.pageName ||
		form.from != nil && (form.from.ClosedByApp.Load() || form.from.Serial > s.connection.Serial) || !s.h.leftForms.CompareAndDelete(s.token.id, form) {
		return false
	}
	form.mu.Lock()
	fields := maps.Clone(form.fields)
	form.mu.Unlock()

	// The store has the ones with a tag, perhaps with a later change of a different tab.
	if _, err := s.h.takeFromStore(s.connSt, func(_ int, f persistFieldInfo, _ uint64) bool { return fields[f.index].IsValid() }); err != nil && err != errSessionOver {
		slog.Warn("The page shows the stored fields from before a form with a file",
			slog.String("component", "live_handler"),
			slog.String("group_id", s.groupID),
			slog.Any("error", err))
	}
	if s.h.persistable != nil {
		for _, f := range s.h.persistable.PersistFields() {
			delete(fields, f.index)
		}
	}
	s.live.keep(withFields(s.connSt.state, fields))
	s.connSt.takeMessages(form.connSt)
	s.page.uploads = showPosted(s.page.uploads, s.uploadRegistry, form.uploads)
	// The browser can lose this WebSocket too.
	for i, value := range fields {
		fields[i] = copyField(value)
	}
	s.h.keepForm(s.token, &leftForm{from: s.connection, owner: form.owner, page: form.page, connSt: s.connSt, uploads: form.uploads, fields: fields})
	return true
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
