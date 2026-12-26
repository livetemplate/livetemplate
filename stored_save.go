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

// A save goes this way:
//
//	saveFields   finds out if the tab has something to save
//	saveQueue    one save of a session group at a time uses the store, and takes those that wait
//	writeSaves   RedisSessionStore.save or saveInApp
//	  swapSaves  writes one page, if no other tab changed it in the meantime
//	  change     puts the saves into the whole value, for a store or a value that cannot swap
//
// MemorySessionStore.save has a lock of its own and needs no queue.

// fieldSave is one save of a tab.
type fieldSave struct {
	h      *liveHandler
	known  knownFields // what the tab knew before the save
	next   knownFields // what the tab knows after the save
	fields *encodedFields
	page   storedPage // what the store has after the save
	err    error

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
	if !changed && time.Since(known.used).Abs() < h.freshFor() {
		fields.free()
		return true
	}
	var next knownFields
	if store, ok := h.config.SessionStore.(*MemorySessionStore); ok {
		next, err = store.save(ctx, connSt.groupID, fieldSave{h: h, known: *known, next: *known, fields: fields})
	} else {
		s := &fieldSave{h: h, known: *known, next: *known, fields: fields}
		redis, _ := h.config.SessionStore.(*RedisSessionStore)
		if err = s.write(ctx, queueKey{redis, connSt.groupID}); err == nil {
			next = s.next
		}
	}
	if err == nil {
		*known = next
	} else {
		known.failed(fields)
		logFailed(slog.LevelError, "Failed to store persist fields", err,
			slog.String("group_id", connSt.groupID))
	}
	if err != errStoreHangs { // else somebody still reads fields
		fields.free()
	}
	return err == nil
}

// freshFor is storedIsFresh, or less if a store of core removes a session before that.
func (h *liveHandler) freshFor() time.Duration {
	switch store := h.config.SessionStore.(type) {
	case *MemorySessionStore:
		return min(storedIsFresh, store.cleanupTTL/2)
	case *RedisSessionStore:
		return min(storedIsFresh, store.ttl/2)
	}
	return storedIsFresh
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
// waits for the one before it and for its own, and not for one of each user.
type saveQueue struct {
	waiting []*fieldSave
	turn    chan struct{} // has an element while a save uses the store
	users   int
}

// queueKey names a queue. All handlers with one store use the same queue. The key has the store
// only if it is one of core, because the type of an app can be one that no map takes as a key.
type queueKey struct {
	store   *RedisSessionStore
	groupID string
}

var saveQueues = struct {
	sync.Mutex
	groups map[queueKey]*saveQueue
}{groups: map[queueKey]*saveQueue{}}

// write waits for the turn of s, or for a different save that takes s with it. It waits a
// limited time, also if the browser leaves, because the change must not get lost.
func (s *fieldSave) write(ctx context.Context, key queueKey) error {
	q := s.join(key)
	defer q.leave(key)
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
			ctx = context.WithoutCancel(ctx)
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
			q.use(ctx, key.groupID, s, turn)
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

func (s *fieldSave) join(key queueKey) *saveQueue {
	saveQueues.Lock()
	defer saveQueues.Unlock()
	q := saveQueues.groups[key]
	if q == nil {
		q = &saveQueue{turn: make(chan struct{}, 1)}
		saveQueues.groups[key] = q
	}
	q.users++
	s.done = make(chan struct{})
	q.waiting = append(q.waiting, s)
	return q
}

func (q *saveQueue) leave(key queueKey) {
	saveQueues.Lock()
	defer saveQueues.Unlock()
	if q.users--; q.users == 0 {
		delete(saveQueues.groups, key)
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

// take removes the saves of a handler from those that wait, or all if h is nil.
func (q *saveQueue) take(h *liveHandler) (saves []*fieldSave) {
	q.waiting = slices.DeleteFunc(q.waiting, func(s *fieldSave) bool {
		if h != nil && s.h != h {
			return false
		}
		s.taken = true
		saves = append(saves, s)
		return true
	})
	return saves
}

// use gives s and the other saves that wait to the store.
func (q *saveQueue) use(ctx context.Context, groupID string, s *fieldSave, turn chan struct{}) {
	defer func() { <-turn }()
	var saves []*fieldSave
	saveQueues.Lock()
	if !s.taken {
		saves = q.take(s.h)
	}
	saveQueues.Unlock()
	if len(saves) == 0 {
		return
	}
	defer func() {
		for _, s := range saves {
			close(s.done)
		}
	}()
	for _, s := range saves {
		s.err = errPanicked // until writeSaves ends
	}
	if len(saves) > 1 {
		ctx = context.WithoutCancel(ctx) // it ends when one browser leaves
	}
	s.h.writeSaves(ctx, groupID, saves)

	// If Redis gives no answer, the ones that wait would each wait as long.
	if _, ok := s.h.config.SessionStore.(*RedisSessionStore); !ok || ctx.Err() != nil {
		return
	}
	for _, failed := range saves {
		if err := failed.err; err != nil && !errors.Is(err, errChangesAllTheTime) && faultOf(err) == faultPasses {
			saveQueues.Lock()
			defer saveQueues.Unlock()
			if q.turn == turn {
				for _, other := range q.take(nil) {
					other.err = err
					close(other.done)
				}
			}
			return
		}
	}
}

// writeSaves puts the changed fields of each save into its page of the store.
func (h *liveHandler) writeSaves(ctx context.Context, groupID string, saves []*fieldSave) {
	now := time.Now()
	if redis, ok := h.config.SessionStore.(*RedisSessionStore); ok {
		redis.save(ctx, groupID, saves, now)
	} else {
		h.saveInApp(ctx, groupID, saves, now)
	}
	for _, s := range saves {
		if s.err == nil {
			s.next.saved(s.page, s.fields, now)
			s.next.sum = h.sumOf(s.page)
		}
	}
}

// onto makes the page of a save, on top of the page old that the store has.
func (s *fieldSave) onto(old storedPage) {
	if old.fields == nil || old.stamp != s.next.stamp || s.h.sumOf(old) != s.next.sum {
		s.next.onto(old, s.fields.info)
	}
	s.page = s.next.page(s.fields)
}

// swapSaves writes one page with swap. If several tabs save it at the same moment, each save is
// on top of the one before it, and the store gets only the last page. After an error, nobody
// knows if the store has the page.
func swapSaves(ctx context.Context, swap pageSwap, groupID string, saves []*fieldSave, now time.Time) error {
	first := saves[0]
	for range maxSwaps {
		first.page = first.next.page(first.fields)
		page := first.page
		for _, s := range saves[1:] {
			s.next = s.known
			s.onto(page)
			page = s.page
		}
		var found storedPage
		var result swapResult
		err := called("SessionStore.Set", func() (err error) {
			found, result, err = swap(ctx, groupID, first.next.stamp, page, now)
			return err
		})
		switch {
		case err != nil:
			return err
		case result == swapRefused:
			first.next.onto(found, first.fields.info)
		case result == swappedNew && len(first.next.kept) > 0:
			// The session ended, and the fields of the other tabs with it.
			first.next.stamp, first.next.back = page.stamp, page.stamp
			first.next.marked, first.next.kept = page.loaded, nil
		default:
			return nil
		}
	}
	return errChangesAllTheTime
}

// change puts saves into the value. It can run again with a newer value.
func (v *storedValue) change(saves []*fieldSave, now time.Time) {
	for _, s := range saves {
		s.next = s.known
		s.next.findPage(v)
		var old storedPage
		if s.next.id != "" {
			old, _ = v.find(s.next.id)
		}
		s.onto(old)
		v.put(s.page, now)
	}
}

// saveInApp reads the value of the session, puts all saves into it and writes it, because the
// store of an app cannot compare.
func (h *liveHandler) saveInApp(ctx context.Context, groupID string, saves []*fieldSave, now time.Time) {
	var v storedValue
	stored, err := h.getStored(ctx, groupID, "", true)
	if err == nil {
		v = valueToSave(stored, groupID)
		v.change(saves, now)
		err = h.setValue(ctx, groupID, &v)
	}
	for _, s := range saves {
		if s.err = err; err == errOnlyOne && s.page.id == v.id {
			s.err = nil
		}
	}
}

// setValue writes all pages. A store of an app can have a limit for the size of a value. Then
// the page that was used last goes alone, because if not, each save fails.
func (h *liveHandler) setValue(ctx context.Context, groupID string, v *storedValue) error {
	value := v.bytes()
	err := h.storeSet(ctx, groupID, value)
	if err == nil || isPanic(err) || len(v.others)+len(v.packed) == 0 || ctx.Err() != nil {
		return err
	}
	if h.storeSet(ctx, groupID, value) == nil { // the store had an error for one moment
		return nil
	}
	// A store can take a value and still give an error. The page alone would then remove the others.
	var late interface{ Timeout() bool }
	if errors.As(err, &late) && late.Timeout() {
		return err
	}
	if stored, getErr := h.storeGet(ctx, groupID); getErr != nil {
		return err
	} else if has := valueToSave(stored, groupID); has.none || has.id == v.id && has.stamp == v.stamp {
		return err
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
