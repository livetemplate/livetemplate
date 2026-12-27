package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"hash/maphash"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

var (
	errStoreHangs        = errors.New("the SessionStore gives no answer")
	errChangesAllTheTime = errors.New("other servers change the stored fields all the time")
	errNewerSave         = errors.New("a newer save of this tab has all its changes")
)

// A save goes this way:
//
//	saveFields  finds out if the tab has something to save
//	saveQueue   one save of a page at a time uses the store, and takes those that wait
//	pageSave    puts each save on top of the one before it, and writes the last record. If the
//	            store has a different version than the tabs know, it reads the record and
//	            starts again
//	sharedPages has the last record of a page that several tabs save, so that they do not
//	            read it each time

// fieldSave is one save of a tab.
type fieldSave struct {
	h      *liveHandler
	known  knownFields // what the tab knew before the save
	next   knownFields // what the tab knows after the save
	fields *encodedFields
	skip   error // why it does not go into the record
	err    error // of the whole save

	tab    *atomic.Uint64 // counts the saves of the tab, or nil
	number uint64

	done  chan struct{} // closed when err is final, see saveQueue
	taken bool          // a save gives it to the store
}

// saveFields writes the stored fields that changed since this tab last loaded or saved
// them, so that no old value goes over the change of a different tab. It reports whether
// the store has them. connSt.known then has the new prints. before is the state before the
// action, or nil if there was none.
func (h *liveHandler) saveFields(ctx context.Context, connSt *connState, before any) bool {
	if h.persistable == nil {
		return false
	}
	fields, err := h.encodeFields(connSt.groupID, connSt.state)
	if err != nil {
		return false
	}
	known := &connSt.known
	next := *known
	next.whole = known.whole || before != nil && h.emptied(known, fields, before, connSt.state)
	if !next.whole && !known.changes(fields) && (known.version == 0 || time.Since(known.used).Abs() < h.freshFor()) {
		fields.free()
		return true
	}
	s := &fieldSave{h: h, known: next, fields: fields, tab: &connSt.saves, number: connSt.saves.Add(1)}
	if err = s.write(ctx, queueKey{h, connSt.groupID, known.id}); err == nil {
		*known = s.next
	} else {
		known.failed(fields)
		known.whole = next.whole
		if err == errSessionOver {
			connSt.over = true
		} else {
			logFailed(slog.LevelError, "Failed to store persist fields", err,
				slog.String("group_id", connSt.groupID))
		}
	}
	if err != errStoreHangs { // else somebody still reads fields
		fields.free()
	}
	return err == nil
}

// emptied says if a method made the state empty, as at a sign-out: each stored field is empty
// or has its start value. The save then writes all fields, also those that the method did not
// change. If not, a field that only a different tab showed stays, and the next person at this
// browser sees it. A click that empties the last field looks the same, so it can remove a
// newer value of a different tab, as each save in v0.39.12 did.
func (h *liveHandler) emptied(known *knownFields, fields *encodedFields, before, state any) bool {
	h.emptyOnce.Do(func() {
		h.startState, _ = h.cloneStateTyped()
		for _, state := range []any{h.startState, reflect.Zero(reflect.TypeOf(state)).Interface()} {
			if state == nil {
				continue
			}
			if fields, err := h.encodeFields("", state); err == nil {
				h.emptyPrints = append(h.emptyPrints, fields.prints)
				fields.free()
			}
		}
	})
	for i, print := range fields.prints {
		if print != printOfList && print != printOfObject && !slices.ContainsFunc(h.emptyPrints, func(empty []uint64) bool { return empty[i] == print }) {
			return false
		}
	}
	// If no stored field changed, only a method that made the whole state empty counts, and not
	// one that changed a different field.
	return !slices.Equal(known.prints, fields.prints) ||
		(reflect.ValueOf(state).IsZero() || reflect.DeepEqual(state, h.startState)) && !reflect.DeepEqual(before, state)
}

var printOfList, printOfObject = fieldPrint([]byte("[]")), fieldPrint([]byte("{}"))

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

// saveQueue has the saves of a page that wait. Only one at a time can use the store, and it
// takes the others with it. So with many users in one group, a save waits for the one before
// it and for its own, and not for one of each user.
type saveQueue struct {
	waiting []*fieldSave
	turn    chan struct{} // has an element while a save uses the store
	users   int
}

// queueKey names a queue. Handlers with one store do not wait for each other, because the
// store compares the versions.
type queueKey struct {
	h             *liveHandler
	groupID, page string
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

// take removes the saves that wait.
func (q *saveQueue) take() (saves []*fieldSave) {
	saves, q.waiting = q.waiting, nil
	for _, s := range saves {
		s.taken = true
	}
	return saves
}

// use gives s and the other saves that wait to the store.
func (q *saveQueue) use(ctx context.Context, groupID string, s *fieldSave, turn chan struct{}) {
	defer func() { <-turn }()
	var saves []*fieldSave
	saveQueues.Lock()
	if !s.taken {
		saves = q.take()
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
		s.err = errPanicked // until the save ends
	}
	if len(saves) > 1 {
		ctx = context.WithoutCancel(ctx) // it ends when one browser leaves
	}
	s.h.savePage(ctx, groupID, saves)

	// If Redis gives no answer, the ones that wait would each wait as long.
	if _, ok := s.h.config.SessionStore.(*RedisSessionStore); !ok || ctx.Err() != nil {
		return
	}
	for _, failed := range saves {
		if err := failed.err; err != nil && !slices.Contains(ownErrors, err) && faultOf(err) == faultPasses {
			saveQueues.Lock()
			defer saveQueues.Unlock()
			if q.turn == turn {
				for _, other := range q.take() {
					other.err = err
					close(other.done)
				}
			}
			return
		}
	}
}

// ownErrors say nothing about the next save.
var ownErrors = []error{errChangesAllTheTime, errStoreHides, errSessionOver, errNewerSave, errPanicked}

// pageSave writes the saves of one page.
type pageSave struct {
	ctx           context.Context
	store         coreStore
	session, page string
	saves         []*fieldSave
	known         int64                     // the newest version that a tab knows
	now           storedRecord              // what the store has, or had after the last save of this server
	looked        bool                      // now is set
	read          bool                      // now comes from the store
	ended         func() (time.Time, error) // see coreStore.ended, one call for each look
	err           error                     // of ended
}

// savePage puts the changed fields of each save into the record of the page.
func (h *liveHandler) savePage(ctx context.Context, groupID string, saves []*fieldSave) {
	store := coreStore{h.config.SessionStore}
	p := &pageSave{ctx: ctx, store: store, session: store.session(groupID), page: saves[0].known.id, saves: saves}
	p.askAgain()
	key := [2]string{groupID, p.page}
	err := p.write(h.freshFor(), h.shared.get(key))
	savesOf(groupID).Add(1)
	if err == nil {
		h.shared.keep(key, p)
	}
	for _, s := range saves {
		if s.err = s.skip; s.err == nil {
			s.err = err
		}
	}
}

func (p *pageSave) write(fresh time.Duration, last storedRecord) error {
	for _, s := range p.saves {
		p.known = max(p.known, s.known.version)
	}
	if p.known != 0 && last.version >= p.known {
		p.found(last)
	}
	for same, others := 0, 0; same < maxStoreTries; {
		record, old, ok := p.record()
		if !ok {
			if err := p.look(); err != nil {
				return err
			}
			record, old, _ = p.record()
		}
		if p.err != nil || record == nil {
			return p.err
		}
		if p.read && record.version == p.now.version && time.Since(time.Unix(p.now.used, 0)).Abs() < fresh {
			p.end(record)
			return nil // a different tab wrote it, and these saves change nothing
		}
		saved, err := p.store.set(p.ctx, p.session, p.page, record.data, old, record.version)
		if err != nil {
			return err
		}
		if saved {
			p.end(record)
			p.now = *record
			return nil
		}
		if err := p.look(); err != nil {
			return err
		}
		if p.now.version == old {
			same++
		} else if others++; others > maxSwaps {
			return errChangesAllTheTime
		}
	}
	return errStoreHides
}

// record puts each save on top of the one before it. old is the version that the store must
// have. The record is nil if no save is left. ok is false if the first save cannot say what the
// store has: it forgot it, or a different save knows a newer version.
func (p *pageSave) record() (record *storedRecord, old int64, ok bool) {
	at, now, below := time.Now(), p.now, p.looked
	old = now.version
	for _, s := range p.saves {
		s.next, s.skip = s.known, nil
		if s.tab != nil && s.tab.Load() != s.number {
			s.skip = errNewerSave // this one hung for a long time
			continue
		}
		if below {
			if err := s.next.meet(&now, s.fields.info, p.ended); err == errSessionOver {
				s.skip = err
				continue
			} else if err != nil {
				p.err = err
				return nil, 0, true
			}
		} else if s.known.forgot || s.known.version != p.known && !s.known.broken {
			return nil, 0, false
		} else {
			old, below = s.known.version, true
		}
		now = s.next.record(s.fields, at)
		record = &now
	}
	return record, old, true
}

// look reads what the store has. If the record is gone but a tab knew one, it writes an empty
// record. A sign-out after that removes it, and one before that left a mark. So the fields of
// a session that ended never come back.
func (p *pageSave) look() error {
	p.read = true
	for range maxStoreTries {
		now, err := p.store.get(p.ctx, p.session, p.page)
		if p.found(now); err != nil || now.version != 0 || p.known == 0 {
			return err
		}
		version := newVersion(p.known)
		data := appendTail([]byte("{"), version, time.Now().Unix(), false)
		saved, err := p.store.set(p.ctx, p.session, p.page, data, 0, version)
		if saved || err != nil {
			p.found(readRecord(data, version))
			return err
		}
	}
	return errStoreHides
}

func (p *pageSave) found(now storedRecord) {
	p.now, p.looked = now, true
	p.askAgain()
}

// askAgain drops the answer of ended, because a sign-out can come at any time.
func (p *pageSave) askAgain() {
	p.ended = sync.OnceValues(func() (time.Time, error) { return p.store.ended(p.ctx, p.session) })
}

// end is called after the store took the record. Each tab then knows it.
func (p *pageSave) end(record *storedRecord) {
	for _, s := range p.saves {
		if s.skip == nil {
			s.next.saved(record, s.fields, len(p.saves) == 1)
		}
	}
}

// quickBody is the time that the body of a form can need without a second read of the store.
const quickBody = 100 * time.Millisecond

// saveCounts counts the saves of this server. Many sessions share a counter, so it needs no
// memory for each session. A save of a different session then only brings one more read.
var saveCounts [4096]atomic.Uint64

func savesOf(groupID string) *atomic.Uint64 {
	return &saveCounts[maphash.String(printSeed, groupID)%uint64(len(saveCounts))]
}

// These limit what a handler remembers of the pages that several tabs save.
const (
	maxSharedBytes = 4 << 20
	maxSharedData  = 64 << 10 // of one page
)

// sharedPages has the last record of each page that more than one tab saved. Without it, a tab
// needs three calls if a different tab saved before it: a Set that the store refuses, a Get, and
// a Set. The store still compares the version, so an old record here only costs these calls.
type sharedPages struct {
	sync.Mutex
	records map[[2]string]storedRecord // the key is the session group and the page
	bytes   int
}

func (m *sharedPages) get(key [2]string) storedRecord {
	m.Lock()
	defer m.Unlock()
	return m.records[key]
}

func (m *sharedPages) keep(key [2]string, p *pageSave) {
	m.Lock()
	defer m.Unlock()
	last, ok := m.records[key]
	if !ok && !p.read && len(p.saves) == 1 {
		return // most pages have one tab
	}
	if ok {
		m.drop(key, last)
	}
	now := storedRecord{version: p.now.version, origin: p.now.origin, used: p.now.used, loaded: p.now.loaded, data: bytes.Clone(p.now.data)}
	if now.version == 0 || len(now.data) > maxSharedData {
		return
	}
	if m.records == nil {
		m.records = map[[2]string]storedRecord{}
	}
	m.records[key] = now
	m.bytes += now.size()
	for key, r := range m.records { // any order
		if m.bytes <= maxSharedBytes {
			return
		}
		m.drop(key, r)
	}
}

func (r storedRecord) size() int { return len(r.data) + 300 }

func (m *sharedPages) drop(key [2]string, r storedRecord) {
	m.bytes -= r.size()
	delete(m.records, key)
}

// clean forgets the pages of each session that is not active.
func (m *sharedPages) clean(isActive func(groupID string) bool) {
	m.Lock()
	defer m.Unlock()
	for key, r := range m.records {
		if !isActive(key[0]) {
			m.drop(key, r)
		}
	}
}
