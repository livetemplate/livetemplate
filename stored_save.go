package livetemplate

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"
)

var (
	errStoreHangs = errors.New("the SessionStore gives no answer")
	errOnlyOne    = errors.New("the SessionStore takes the fields of only one path")
)

// fieldSave is one save of a tab.
type fieldSave struct {
	h       *liveHandler
	next    knownFields // what the tab knows after the save
	fields  *encodedFields
	page    storedPage // what the store has after the save
	swapErr error      // why pageSwap did not save page, or did not say that it did
	err     error

	done  chan struct{} // closed when err is final, see saveQueue
	taken bool          // a save gives it to the store
}

// saveFields writes the stored fields that changed since this tab last loaded or saved
// them, so that no old value goes over the change of a different tab. It reports whether
// the store has them. connSt.known then has the new prints.
func (h *liveHandler) saveFields(ctx context.Context, connSt *connState) bool {
	if h.persistable == nil {
		return false
	}
	fields, err := h.encodeFields(connSt.groupID, connSt.state)
	if err != nil {
		return false
	}
	known := &connSt.known
	changed := known.prints == nil || !slices.Equal(known.prints, fields.prints)
	if !changed && time.Since(known.used).Abs() < storedIsFresh {
		fields.free()
		return true
	}
	next := *known
	if store, ok := h.config.SessionStore.(*MemorySessionStore); ok { // it needs no turn
		err = store.save(ctx, connSt.groupID, &next, fields)
	} else {
		s := &fieldSave{h: h, next: next, fields: fields}
		if err = s.write(ctx, connSt.groupID); err == nil {
			next = s.next
		}
	}
	if err != errStoreHangs { // else somebody still reads fields
		fields.free()
	}
	if err != nil {
		logFailed(slog.LevelError, "Failed to store persist fields", err,
			slog.String("group_id", connSt.groupID))
		return false
	}
	*known = next
	return true
}

// encodeFields encodes the stored fields of the state. The log has an error.
func (h *liveHandler) encodeFields(groupID string, state any) (fields *encodedFields, err error) {
	err = called("MarshalJSON", func() (err error) {
		fields, err = h.persistable.EncodePersistFields(state)
		return err
	})
	logFailed(slog.LevelError, "Failed to extract persist fields", err,
		slog.String("group_id", groupID))
	return fields, err
}

// saveQueue has the saves of a session group that wait. Only one at a time can use the store,
// and it takes the others of its handler with it. So with many users in one group, a save
// waits for the one before it and for its own, and not for one of each user. All handlers
// use the queue of a group, because they can share a store.
type saveQueue struct {
	waiting []*fieldSave
	turn    chan struct{} // has an element while a save uses the store
	users   int
}

var saveQueues = struct {
	sync.Mutex
	groups map[string]*saveQueue
}{groups: map[string]*saveQueue{}}

// write waits for the turn of s, or for a different save that takes s with it.
func (s *fieldSave) write(ctx context.Context, groupID string) error {
	q := s.join(groupID)
	defer q.leave(groupID)
	var late chan struct{}
	for {
		turn, taken := q.now(s, late)
		mine := turn
		if taken {
			mine = nil // wait only for the end of the save that took s
		}
		got := false
		select {
		case mine <- struct{}{}: // most saves are alone, and need no timer
			got = true
		default:
			limit := time.NewTimer(maxSaveWait)
			select {
			case <-s.done:
			case mine <- struct{}{}:
				got = true
			case <-limit.C:
				late = turn
			}
			limit.Stop()
		}
		if got {
			q.use(ctx, groupID, s, turn)
		}
		select {
		case <-s.done:
			return s.err
		default:
			if taken {
				return errStoreHangs
			}
		}
	}
}

func (s *fieldSave) join(groupID string) *saveQueue {
	saveQueues.Lock()
	defer saveQueues.Unlock()
	q := saveQueues.groups[groupID]
	if q == nil {
		q = &saveQueue{turn: make(chan struct{}, 1)}
		saveQueues.groups[groupID] = q
	}
	q.users++
	s.done = make(chan struct{})
	q.waiting = append(q.waiting, s)
	return q
}

func (q *saveQueue) leave(groupID string) {
	saveQueues.Lock()
	defer saveQueues.Unlock()
	if q.users--; q.users == 0 {
		delete(saveQueues.groups, groupID)
	}
}

// now returns the turn for which s waits, and whether a different save took s. The save that
// has the turn late can hang for ever, so nobody waits for that turn any more.
func (q *saveQueue) now(s *fieldSave, late chan struct{}) (turn chan struct{}, taken bool) {
	saveQueues.Lock()
	defer saveQueues.Unlock()
	if q.turn == late {
		q.turn = make(chan struct{}, 1)
	}
	return q.turn, s.taken
}

// use gives s and the other saves that wait to the store.
func (q *saveQueue) use(ctx context.Context, groupID string, s *fieldSave, turn chan struct{}) {
	defer func() { <-turn }()
	var saves []*fieldSave
	saveQueues.Lock()
	if !s.taken {
		q.waiting = slices.DeleteFunc(q.waiting, func(other *fieldSave) bool {
			if other.h != s.h {
				return false
			}
			other.taken, other.err = true, errPanicked // until writeSaves ends
			saves = append(saves, other)
			return true
		})
	}
	saveQueues.Unlock()
	defer func() {
		for _, s := range saves {
			close(s.done)
		}
	}()
	if len(saves) > 1 {
		ctx = context.WithoutCancel(ctx) // it ends when one browser leaves
	}
	s.h.writeSaves(ctx, groupID, saves)
}

// writeSaves puts the changed fields of each save into its page of the store.
func (h *liveHandler) writeSaves(ctx context.Context, groupID string, saves []*fieldSave) {
	now := time.Now()
	left := saves
	if store, ok := h.config.SessionStore.(*RedisSessionStore); ok && !store.plain() {
		left = h.swapSaves(ctx, store, groupID, saves, now)
	}
	if len(left) > 0 {
		h.rewrite(ctx, groupID, left, now)
	}
	for _, s := range saves {
		if s.err == nil {
			s.next.saved(s.page, s.fields, now)
		}
	}
}

// swapSaves saves each page with one script, and returns the saves for which this is not
// possible.
func (h *liveHandler) swapSaves(ctx context.Context, store *RedisSessionStore, groupID string, saves []*fieldSave, now time.Time) (left []*fieldSave) {
	for _, s := range saves {
		if s.next.id == "" {
			var stored any
			if stored, s.err = h.getStored(ctx, groupID, s.next.own, false); s.err != nil {
				continue
			}
			if v, err := asValue(stored, groupID); err == nil {
				s.next.findPage(&v)
			}
		}
		if s.next.id != "" {
			s.page, s.swapErr = swapFields(ctx, store.swapPage, groupID, &s.next, s.fields, now)
			if s.swapErr == nil || errors.Is(s.swapErr, errChangesAllTheTime) {
				s.err = s.swapErr
				continue
			}
		}
		left = append(left, s)
	}
	return left
}

// change puts saves into the value. It returns false if the value already has all of them.
func (v *storedValue) change(saves []*fieldSave, now time.Time) (changed bool) {
	for _, s := range saves {
		s.next.findPage(v)
		var old storedPage
		if s.next.id != "" {
			old, _ = v.find(s.next.id)
		}
		if s.swapErr != nil && s.page.stamp != s.next.stamp && s.page.stamp == old.stamp {
			continue // the store took the page, and its answer got lost
		}
		// A page that is older than the one of the tab comes from a store that is late, such as
		// a copy of a database. The tab then writes all fields that it knows.
		if old.fields == nil || old.stamp > s.next.stamp {
			s.next.onto(old, s.fields.info)
		}
		s.page = s.next.page(s.fields)
		v.put(s.page, now)
		changed = true
	}
	return changed
}

// rewrite reads the value of the session, puts all saves into it and writes it, for a store
// that cannot compare.
func (h *liveHandler) rewrite(ctx context.Context, groupID string, saves []*fieldSave, now time.Time) {
	var v storedValue
	stored, err := h.getStored(ctx, groupID, "", true)
	if err == nil {
		if v, err = asValue(stored, groupID); err != nil {
			v = storedValue{none: true} // no load can read it
		}
		if err = nil; v.change(saves, now) {
			err = h.setValue(ctx, groupID, &v)
		}
	}
	for _, s := range saves {
		if s.err = err; err == errOnlyOne && s.page.id == v.id {
			s.err = nil
		}
		if redis, ok := h.config.SessionStore.(*RedisSessionStore); ok && err == nil && s.swapErr != nil {
			redis.workedPlain(s.swapErr)
		}
	}
}

// setValue writes all pages. A store of an app can have a limit for the size of a value. Then
// the page that was used last goes alone, because if not, each save fails.
func (h *liveHandler) setValue(ctx context.Context, groupID string, v *storedValue) error {
	if redis, ok := h.config.SessionStore.(*RedisSessionStore); ok && v.id != "" {
		return called("SessionStore.Set", func() error { return redis.setValue(ctx, groupID, *v) })
	}
	value := v.bytes()
	err := h.storeSet(ctx, groupID, value)
	if err == nil || isPanic(err) || len(v.others)+len(v.packed) == 0 || ctx.Err() != nil {
		return err
	}
	if h.storeSet(ctx, groupID, value) == nil { // the store had an error for one moment
		return nil
	}
	alone := storedValue{storedPage: v.storedPage, used: v.used}
	if h.storeSet(ctx, groupID, alone.bytes()) != nil {
		return err
	}
	slog.Warn("The SessionStore takes the stored fields of one path, but not of all paths of the session. So the other paths lose their fields",
		slog.String("component", "live_handler"),
		slog.String("group_id", groupID),
		slog.Int("bytes", len(value)),
		slog.Any("error", err))
	return errOnlyOne
}
