package livetemplate

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"hash/maphash"
	"log/slog"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	pageIDSize    = 30
	handlerIDSize = 8 // the first part of a pageID
	prefixIDSize  = 4 // the second part

	// storedIsFresh is how long an action that changes no stored field also does not write.
	// Later it writes, because a store removes a record that nobody uses.
	storedIsFresh = 30 * time.Second

	// maxKeptFields limits what a tab remembers of the fields that a different tab changed.
	// Above it, each save of this tab first gets the record from the store.
	maxKeptFields = 8 << 10

	// maxSwaps is how often a save tries again because others changed the record first. Each
	// try that fails is a change of a different server, so the tries end when the others pause.
	maxSwaps = 1000

	// maxSaveWait is how long a save waits for the one before it of the same page.
	maxSaveWait = 5 * time.Second
)

// warnOfEqualFields finds fields that two handlers shared until v0.39.12, because they have
// one store of the app and equal names. Core cannot know if the app wanted this: two copies of
// one page behind http.StripPrefix also have equal names, and shared them by mistake.
func (h *liveHandler) warnOfEqualFields(p *process) {
	if h.persistable == nil || h.config.ownStore {
		return
	}
	for _, other := range p.all() {
		if other.persistable == nil || !sameStore(h, other) {
			continue
		}
		var names []string
		for _, f := range h.persistable.PersistFields() {
			if slices.ContainsFunc(other.persistable.PersistFields(), func(g persistFieldInfo) bool { return g.jsonName == f.jsonName }) {
				names = append(names, f.jsonName)
			}
		}
		if len(names) == 0 {
			continue
		}
		slog.Warn("Two handlers with one SessionStore have stored fields with equal names. Each page now has its own values. "+
			"Until v0.39.12, these handlers shared them. If your app needs this, for example in a wizard, keep the values in your own store, with ctx.GroupID() as the key",
			slog.String("component", "live_handler"),
			slog.String("template", h.config.Template.name),
			slog.String("other_template", other.config.Template.name),
			slog.String("fields", strings.Join(names, ", ")))
		return // one line for each handler
	}
}

// pageID names the stored fields of a path. Handlers can share a store and a session, so the
// first two parts name the handler. All parts are hashes, because an address can have a secret.
func pageID(handler, prefix, urlPath string) string {
	urlPath = path.Clean(urlPath)
	if urlPath == "." {
		urlPath = "/"
	}
	mount := noPrefix
	if prefix != "" {
		mount = hashName(prefix, prefixIDSize)
	}
	return hashName(handler, handlerIDSize) + mount + hashName(urlPath, pageIDSize-handlerIDSize-prefixIDSize)
}

var noPrefix = hashName("", prefixIDSize)

// sameHandler says if two pages can belong to one handler: the template is the same, and
// http.StripPrefix took off the same prefix, or nothing for one of them. So a WebSocket at a
// fixed address outside the prefix works, and /a/ and /b/ do not open each other's fields.
func sameHandler(a, b string) bool {
	if a == "" || b == "" || a[:handlerIDSize] != b[:handlerIDSize] {
		return false
	}
	a, b = a[handlerIDSize:][:prefixIDSize], b[handlerIDSize:][:prefixIDSize]
	return a == b || a == noPrefix || b == noPrefix
}

func hashName(name string, size int) string {
	sum := sha256.Sum256([]byte(name))
	return base64.RawURLEncoding.EncodeToString(sum[:])[:size]
}

func appendPadded(b []byte, n uint64, base, size int) []byte {
	var digits [20]byte
	text := strconv.AppendUint(digits[:0], n, base)
	for range size - len(text) {
		b = append(b, '0')
	}
	return append(b, text...)
}

// joinFields makes the JSON object of stored fields. The first ones have an order, so that
// equal data gives equal bytes.
func joinFields(first []persistFieldInfo, raw map[string]json.RawMessage) []byte {
	b := []byte{'{'}
	add := func(key []byte, value []byte) {
		if len(b) > 1 {
			b = append(b, ',')
		}
		b = append(append(append(b, key...), ':'), orNull(value)...)
	}
	for _, f := range first {
		if value, ok := raw[f.jsonName]; ok {
			add(f.key, value)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		if !slices.ContainsFunc(first, func(f persistFieldInfo) bool { return f.jsonName == name }) {
			key, _ := json.Marshal(name) // a string always encodes
			add(key, raw[name])
		}
	}
	return append(b, '}')
}

// orNull repairs a value of jsoniter, which decodes null into an empty RawMessage.
func orNull(value []byte) []byte {
	if len(value) == 0 {
		return []byte("null")
	}
	return value
}

// knownFields is what a tab knows about its stored fields.
type knownFields struct {
	id     string    // the pageID of its page, also in the store
	loaded bool      // it is a page load
	broken bool      // nobody can read the fields in the store, so the first save replaces them
	since  time.Time // the start of its request
	prints []uint64  // a hash of each field as the tab last loaded or saved it, or nil

	// The rest is what the store had at that time. If the record there still has this version,
	// the tab knows all its fields: they are its own ones, and kept in place of some.
	version int64 // 0 if the tab found no record
	origin  int64 // 0 also for a value of v0.39.12
	marked  bool  // see storedRecord.loaded
	kept    map[string]json.RawMessage
	forgot  bool      // kept got too large
	used    time.Time // when somebody last wrote the record

	// whole says that the method made the state empty, see emptied. The save then writes all
	// fields, and nothing of a different tab stays.
	whole bool

	// before says which fields the tab shows from before ctx.EndSession. A save writes such a
	// field only after it changed. nil if no field is of that time.
	before []bool
}

// The seed is new in each process, so a print is never stored or sent.
var printSeed = maphash.MakeSeed()

func fieldPrint(value []byte) uint64 { return maphash.Bytes(printSeed, orNull(value)) }

// know takes a record with the fields in raw. The tab now has the fields that take accepts. A
// field that is not in raw has the print 0, so the next save writes it.
func (k *knownFields) know(r *storedRecord, raw map[string]json.RawMessage, fields []persistFieldInfo, take func(persistFieldInfo) bool) {
	prints := make([]uint64, len(fields))
	copy(prints, k.prints)
	for i, f := range fields {
		if take(f) {
			if value, ok := raw[f.jsonName]; ok {
				prints[i] = fieldPrint(value)
			} else if k.before == nil || !k.before[i] {
				prints[i] = 0
			}
		}
	}
	k.prints, k.version, k.origin, k.marked = prints, r.version, r.origin, r.loaded
	k.used = time.Unix(r.used, 0)
	k.keep(raw, fields)
	k.limitKept()
}

// keep remembers the fields in raw that the tab does not have: a different tab changed
// them, or a different version of the app wrote them.
func (k *knownFields) keep(raw map[string]json.RawMessage, fields []persistFieldInfo) {
	k.kept = nil
	if k.prints == nil || k.whole {
		return
	}
	for name, value := range raw {
		i := slices.IndexFunc(fields, func(f persistFieldInfo) bool { return f.jsonName == name })
		if i >= 0 && k.prints[i] == fieldPrint(value) {
			if k.before != nil && k.before[i] { // it is also a field of the new record
				k.before = slices.Clone(k.before)
				k.before[i] = false
			}
			continue
		}
		if k.kept == nil {
			k.kept = map[string]json.RawMessage{}
		}
		k.kept[name] = bytes.Clone(orNull(value))
	}
}

func (k *knownFields) limitKept() {
	size := 0
	for name, value := range k.kept {
		size += len(name) + len(value)
	}
	if k.forgot = size > maxKeptFields; k.forgot {
		k.kept = nil
	}
}

// isAfter says if a sign-out at this time ended the session that the tab knows. The clocks of
// two servers differ, so a mark that is a little older counts too. A tab that found no record
// knows no old field, and the minute would only refuse the next person.
func (k *knownFields) isAfter(end time.Time) bool {
	switch {
	case end.IsZero():
		return false
	case k.origin == 0:
		return end.After(k.since)
	}
	return end.After(versionTime(k.origin).Add(-clockGap))
}

// meet takes the record that the store has now, for a save on top of it. A save writes a
// complete record, so this decides which fields of a different tab stay in it.
func (k *knownFields) meet(now *storedRecord, fields []persistFieldInfo, ended func() (time.Time, error)) error {
	raw, err := now.fields()
	nothing := err != nil || len(raw) == 0 || now.origin == 0 && k.version != 0
	same := now.origin != 0 && now.origin == k.origin
	older := same && now.version < k.version
	if now.version != 0 && (nothing || older || !same) {
		end, err := ended()
		if err != nil {
			return err
		}
		if k.isAfter(end) {
			return errSessionOver
		}
	}
	k.version, k.forgot = now.version, false
	if k.whole {
		k.prints = nil // the record gets a new version, because it can lose a field
	}
	if older {
		// For example, Redis started again from an older file. The tab gives back all that it
		// knows. A new origin tells the other tabs that it is a different record.
		k.origin = 0
		return nil
	}
	if nothing {
		// All that the tab shows, as in v0.39.12. The fields of a different tab can be those of
		// a session that ended.
		k.origin, k.kept = 0, nil
		return nil
	}
	k.origin, k.marked = now.origin, now.loaded
	k.used = time.Unix(now.used, 0)
	k.keep(raw, fields)
	return nil
}

// changes says if a save must write more than the time.
func (k *knownFields) changes(fields *encodedFields) bool {
	if k.before != nil && k.version == 0 { // a store without a record is right
		return k.whole || !slices.Equal(k.prints, fields.prints)
	}
	return k.origin == 0 || k.loaded && !k.marked || !slices.Equal(k.prints, fields.prints) || k.whole && len(k.kept) > 0
}

// leaves says if a save leaves the field i as the store has it. A field with sync is one value
// for all tabs, so only a tab that changed it writes it. The other fields belong to one tab,
// and a tab writes all of them together. So a reload shows the fields of one tab, and never a
// mix of two. changes is false if the save writes only the time.
func (k *knownFields) leaves(i int, fields *encodedFields, changes bool) bool {
	f := fields.info[i]
	if k.before != nil && k.before[i] && k.prints[i] == fields.prints[i] {
		return true
	}
	if _, isOther := k.kept[f.jsonName]; !isOther {
		return false
	}
	return !changes || f.sync && k.prints[i] == fields.prints[i]
}

// record gives the record as this tab must save it, see leaves. The data uses the memory of
// fields.
func (k *knownFields) record(fields *encodedFields, now time.Time) storedRecord {
	r := storedRecord{version: k.version, origin: k.origin, used: now.Unix(), loaded: k.loaded || k.marked}
	changes := k.changes(fields)
	if changes {
		r.version = newVersion(k.version)
		r.origin = cmp.Or(k.origin, r.version)
	}
	object := fields.all()
	if (len(k.kept) > 0 || k.before != nil) && !k.whole {
		raw := make(map[string]json.RawMessage, len(k.kept)+len(fields.info))
		maps.Copy(raw, k.kept)
		for i, f := range fields.info {
			if !k.leaves(i, fields, changes) {
				raw[f.jsonName] = fields.value(i)
			}
		}
		object = joinFields(fields.info, raw)
	}
	r.data = appendTail(object[:len(object)-1], r.origin, r.used, r.loaded)
	return r
}

// saved is called after the store took r. alone is false if other saves went with this one.
func (k *knownFields) saved(r *storedRecord, fields *encodedFields, alone bool) {
	k.stored(fields)
	changes := r.version != k.version
	switch {
	case !alone:
		k.prints, k.whole = fields.prints, false
		raw, _ := r.fields()
		k.keep(raw, fields.info)
	case k.whole:
		k.kept = nil
	case k.kept != nil:
		k.kept = maps.Clone(k.kept) // the tab can use the old one, if this save was too late for it
		for i, f := range fields.info {
			if !k.leaves(i, fields, changes) {
				delete(k.kept, f.jsonName)
			}
		}
	}
	k.prints, k.version, k.origin, k.marked = fields.prints, r.version, r.origin, r.loaded
	k.used, k.whole = time.Unix(r.used, 0), false
	k.limitKept()
}

// stored ends the rule of before for each field that a save wrote.
func (k *knownFields) stored(fields *encodedFields) {
	if k.before == nil || k.whole {
		k.before = nil
		return
	}
	k.before = slices.Clone(k.before)
	for i := range k.before {
		k.before[i] = k.before[i] && k.prints[i] == fields.prints[i]
	}
	if !slices.Contains(k.before, true) {
		k.before = nil
	}
}

// failed is called after a save with an error: nobody knows if the store has the changes. So
// the next save writes these fields, also if they are then as before.
func (k *knownFields) failed(fields *encodedFields) {
	k.prints = slices.Clone(k.prints) // the save can still read the old ones
	for i := range k.prints {
		if k.prints[i] != fields.prints[i] {
			k.prints[i] = 0
		}
	}
}

// storeReader says who reads the stored fields, and what it knows about its page.
type storeReader uint8

const (
	readByPage  storeReader = iota // a page load, or a request with the name of its page
	readByLive                     // a client that gives no name: its address is the page, if no option changes it
	readByOther                    // a form of a browser without JavaScript
	readByAsset                    // a file such as /favicon.ico, which is no page
)

// pageRecord finds the record of a request. A request that gives no name of a page uses its
// own path. If a page load did not make this record, the address is no page, and the request
// belongs to the page that the browser opened last. from is the page with the form, if
// the browser says it.
func (h *liveHandler) pageRecord(ctx context.Context, groupID, own, from string, by storeReader) (r storedRecord, id string, err error) {
	store := coreStore{h.config.SessionStore}
	session := store.session(groupID)
	if from != "" && from != own {
		if r, err = store.get(ctx, session, from); err != nil || r.loaded || r.version != 0 && r.origin == 0 {
			return r, from, err
		}
	}
	last := ""
	if by != readByPage {
		last = h.openedLast(groupID)
	}
	if by != readByAsset || last == "" {
		if r, err = store.get(ctx, session, own); err != nil || by == readByPage || r.loaded || last == own || last == "" && r.version != 0 {
			return r, own, err
		}
	}
	if last != "" {
		r, err = store.get(ctx, session, last)
		return r, last, err
	}
	// The server started again. Redis knows the page that was saved last.
	if redis, ok := store.store.(*RedisSessionStore); ok {
		if last = redis.lastPage(ctx, session); last != own && len(last) == pageIDSize && sameHandler(last, own) {
			if found, err := store.get(ctx, session, last); err == nil && (found.loaded || by != readByLive) {
				return found, last, nil
			}
		}
	}
	if from != "" && r.version == 0 { // the store lost the page with the form
		own = from
	}
	return r, own, nil
}

// openedPage is the page that a session opened last.
type openedPage struct {
	id string
	at time.Time
}

func (h *liveHandler) openedLast(groupID string) string {
	if page, ok := h.openedPages.Load(groupID); ok {
		return page.(openedPage).id
	}
	return ""
}

// loadPage makes a state from the stored fields of the page own. ok is false if there are
// none, and then the caller starts with a fresh state. If the browser loaded the page from, it
// is the one instead of own: a form can have a different address than its page.
func (h *liveHandler) loadPage(ctx context.Context, groupID, own, from string, by storeReader) (state any, known knownFields, ok bool, err error) {
	if h.persistable == nil {
		return nil, known, false, nil
	}
	known.loaded, known.since = by == readByPage, time.Now()
	r, id, err := h.pageRecord(ctx, groupID, own, from, by)
	known.id = id
	if isPanic(err) {
		return nil, known, false, err
	}
	if err != nil {
		// As in v0.39.12, the page starts with its start values. A save of it first finds out
		// what the store has, so it removes nothing.
		logFailed(slog.LevelError, "Failed to read the stored fields, so the page starts with its start values", err,
			slog.String("group_id", groupID))
		return nil, known, false, nil
	}
	if r.version == 0 {
		return nil, known, false, nil
	}
	err = called("UnmarshalJSON", func() error {
		raw, err := r.fields()
		if err != nil {
			return err
		}
		if ok = len(raw) > 0; !ok { // see pageSave.look
			known.version = r.version
			return nil
		}
		if state, err = h.persistable.InjectPersistFields(raw); err != nil {
			return err
		}
		known.know(&r, raw, h.persistable.PersistFields(), func(persistFieldInfo) bool { return true })
		return nil
	})
	if isPanic(err) {
		return nil, known, false, err
	}
	if err != nil {
		// For example, the app changed the type of a field. The next save replaces them all.
		slog.Error("Failed to inject persist fields",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID),
			slog.Any("error", err))
		return nil, knownFields{id: id, loaded: known.loaded, since: known.since, broken: true, version: r.version}, false, nil
	}
	return state, known, ok, nil
}

// freshState makes the state of a page for which loadPage found no fields.
func (h *liveHandler) freshState(groupID string, known *knownFields) (any, error) {
	state, err := h.cloneStateTyped()
	if err != nil {
		logFailed(slog.LevelError, "Failed to clone state", err)
		return nil, err
	}
	if h.persistable != nil && !known.broken {
		// If the store has fields after all, a save keeps those that the page did not change.
		if fields, err := h.encodeFields(groupID, state); err == nil {
			known.prints = fields.prints
			fields.free()
		}
	}
	return state, nil
}
