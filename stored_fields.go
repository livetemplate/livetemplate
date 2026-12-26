package livetemplate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"hash/maphash"
	"log/slog"
	"maps"
	"math/rand/v2"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// The SessionStore keeps one value for a session group. It has the stored fields of each
// path that the session used, as one JSON object:
//
//	{"Count":1,"Search":"milk","lvt:others":["<header>",{…},"<header>",null],"lvt:page":"<mark>"}
//
// The fields of the page that was used last are at the top. So a version of core without
// paths reads them, and a value without "lvt:page" is one that such a version wrote, or
// the app. The others follow, the newest first. The sizes in the mark and in the headers
// say where each part ends, so nobody parses the JSON of the other pages.
//
// The two stores of core keep the pages apart, see stored_pages.go. Get of these stores
// makes this object.
const (
	othersKey = `"lvt:others":[`
	markKey   = `"lvt:page":"`

	pageIDSize  = 30
	stampSize   = 16
	numberSize  = 10
	nameSize    = pageIDSize + stampSize + 1         // page, stamp, L if a page load made it
	headerSize  = nameSize + numberSize              // and the size of the fields
	markSize    = nameSize + numberSize + numberSize // and the time, and the size of the others
	othersSpace = len(othersKey) + 2
)

const (
	// maxStoredPages and maxOlderFields limit what the other pages add to each save. The
	// page that was used before this one always keeps its fields. A page above a limit
	// loses them, and only its header stays, so that core still knows its path.
	maxStoredPages = 50
	maxStoredPaths = 200
	maxOlderFields = 64 << 10

	// storedIsFresh is how long an action that changes no stored field also does not write.
	// Later it writes, because some stores remove a value that nobody writes.
	storedIsFresh = 30 * time.Second

	// maxKeptFields limits what a tab remembers of the fields that a different tab changed.
	// Above it, each save of this tab first gets the page from the store.
	maxKeptFields = 8 << 10

	// maxSwaps is how often a save tries again because other tabs changed the page first.
	// Each try that fails is a change of a different tab, so the tries end when the others
	// pause. Three tabs on two servers that save all the time need up to 100.
	maxSwaps = 1000
)

// pageID names the stored fields of a path. Handlers can share a store and a session, so
// the first part names the handler.
func pageID(handler, urlPath string) string {
	urlPath = path.Clean(urlPath)
	if urlPath == "." {
		urlPath = "/"
	}
	return hashName(handler, 8) + hashName(urlPath, 22)
}

func sameHandler(a, b string) bool { return a != "" && b != "" && a[:8] == b[:8] }

func hashName(name string, size int) string {
	sum := sha256.Sum256([]byte(name))
	return base64.RawURLEncoding.EncodeToString(sum[:])[:size]
}

// storedPage has the stored fields of one path.
type storedPage struct {
	id     string // "" for a value without a path
	stamp  uint64 // new when a field changes, see newStamp, and never 0 in the store
	loaded bool   // a page load made it, and not a WebSocket or a post
	unread bool   // the store has the fields, and did not give them yet
	fields []byte // a JSON object, or nil if a limit removed them
}

func (p storedPage) hasFields() bool { return p.fields != nil || p.unread }

func (p storedPage) object() []byte {
	if p.fields == nil {
		return []byte("{}")
	}
	return p.fields
}

// storedValue is the value of a session group. A store can share its parts, so nothing may
// change them.
type storedValue struct {
	storedPage              // the page that was used last
	used       int64        // Unix time
	others     []storedPage // the newest first, see unpack
	packed     []byte       // the JSON of the others, until something needs one of them
	none       bool         // the store has nothing
	otherForm  bool         // the JSON is not as core wrote it
}

func parseStored(data []byte) (storedValue, error) {
	if len(data) == 0 {
		return storedValue{none: true}, nil
	}
	if v, ok := splitStored(data); ok {
		return v, nil
	}
	// The value has no mark, or a store wrote the same JSON in a different form.
	var raw map[string]json.RawMessage
	if err := jsonutil.API.Unmarshal(data, &raw); err != nil {
		return storedValue{}, err
	}
	var mark string
	_ = jsonutil.API.Unmarshal(raw["lvt:page"], &mark)
	var others []json.RawMessage
	_ = jsonutil.API.Unmarshal(raw["lvt:others"], &others)
	delete(raw, "lvt:page")
	delete(raw, "lvt:others")
	v := storedValue{storedPage: storedPage{fields: joinFields(nil, raw)}, otherForm: true}
	if len(mark) != markSize {
		return v, nil
	}
	v.readMark(mark)
	for pair := range slices.Chunk(others, 2) {
		var header string
		if _ = jsonutil.API.Unmarshal(pair[0], &header); len(pair) != 2 || len(header) != headerSize {
			break
		}
		page := readName(header)
		if pair[1] = bytes.TrimSpace(pair[1]); len(pair[1]) >= 2 && pair[1][0] == '{' {
			page.fields = pair[1]
		}
		v.others = append(v.others, page)
	}
	return v, nil
}

// splitStored splits a value that is as appendTo wrote it, without parsing it.
func splitStored(data []byte) (v storedValue, ok bool) {
	at := len(data) - len(markKey) - markSize - len(`"}`)
	if at < 1 || data[0] != '{' || !bytes.HasPrefix(data[at:], []byte(markKey)) || !bytes.HasSuffix(data, []byte(`"}`)) {
		return v, false
	}
	size, ok := v.readMark(string(data[at+len(markKey) : at+len(markKey)+markSize]))
	if !ok {
		return v, false
	}
	fields := data[1:at]
	if size > 0 {
		start := len(fields) - size - othersSpace
		if start < 0 || !bytes.HasPrefix(fields[start:], []byte(othersKey)) || !bytes.HasSuffix(fields, []byte("],")) {
			return v, false
		}
		v.packed = fields[start+len(othersKey) : len(fields)-2]
		fields = fields[:start]
	}
	fields = bytes.TrimSuffix(fields, []byte(","))
	v.fields = append(append(append(make([]byte, 0, len(fields)+2), '{'), fields...), '}')
	return v, true
}

func (v *storedValue) readMark(mark string) (othersSize int, ok bool) {
	name := readName(mark)
	v.id, v.stamp, v.loaded, mark = name.id, name.stamp, name.loaded, mark[nameSize:]
	v.used, _ = strconv.ParseInt(mark[:numberSize], 10, 64)
	othersSize, err := strconv.Atoi(mark[numberSize:])
	return othersSize, err == nil && othersSize >= 0
}

// unpack splits the JSON array of the other pages, without its brackets.
func (v *storedValue) unpack() {
	rest := v.packed
	v.packed = nil
	for len(rest) > headerSize+3 {
		header := string(rest[1 : 1+headerSize])
		rest = rest[headerSize+3:]
		page, end := readName(header), len("null")
		if rest[0] == '{' {
			end, _ = strconv.Atoi(header[nameSize:])
		}
		if end < 2 || len(rest) < end {
			break
		}
		if rest[0] == '{' {
			page.fields = rest[:end]
		}
		v.others = append(v.others, page)
		rest = bytes.TrimPrefix(rest[end:], []byte(","))
	}
}

// bytes gives the value as one JSON object, in new memory.
func (v *storedValue) bytes() []byte {
	size := len(v.fields) + len(v.packed) + othersSpace + len(markKey) + markSize + 4
	for _, p := range v.others {
		size += len(p.fields) + headerSize + len(`"",null,`)
	}
	b := append(make([]byte, 0, size), v.object()...)
	if v.id == "" {
		return b
	}
	b = b[:len(b)-1]
	if len(b) > 1 {
		b = append(b, ',')
	}
	othersSize := 0
	if len(v.others)+len(v.packed) > 0 {
		b = append(b, othersKey...)
		start := len(b)
		b = append(b, v.packed...)
		for i, p := range v.others {
			if i > 0 {
				b = append(b, ',')
			}
			b = p.appendTo(b)
		}
		othersSize = len(b) - start
		b = append(b, "],"...)
	}
	b = v.appendName(append(b, markKey...))
	b = appendNumber(appendNumber(b, v.used), int64(othersSize))
	return append(b, `"}`...)
}

// appendName writes what all forms of the value say about a page, and readName reads it.
func (p storedPage) appendName(b []byte) []byte {
	flag := byte('-')
	if p.loaded {
		flag = 'L'
	}
	return append(appendPadded(append(b, p.id...), p.stamp, 16, stampSize), flag)
}

func readName(name string) storedPage {
	stamp, _ := strconv.ParseUint(name[pageIDSize:pageIDSize+stampSize], 16, 64)
	return storedPage{id: name[:pageIDSize], stamp: stamp, loaded: name[nameSize-1] == 'L'}
}

func appendNumber(b []byte, n int64) []byte { return appendPadded(b, uint64(n), 10, numberSize) }

func appendPadded(b []byte, n uint64, base, size int) []byte {
	var digits [20]byte
	text := strconv.AppendUint(digits[:0], n, base)
	for range size - len(text) {
		b = append(b, '0')
	}
	return append(b, text...)
}

// appendTo adds the page to the JSON array of the others.
func (p storedPage) appendTo(b []byte) []byte {
	b = p.appendName(append(b, '"'))
	b = append(appendNumber(b, int64(len(p.fields))), `",`...)
	if p.fields == nil {
		return append(b, "null"...)
	}
	return append(b, p.fields...)
}

// pages gives the page that was used last, and then the others.
func (v *storedValue) pages(yield func(storedPage) bool) {
	if v.none || !yield(v.storedPage) {
		return
	}
	v.unpack()
	for _, p := range v.others {
		if !yield(p) {
			return
		}
	}
}

// find returns the page with an ID. ok is false if the value does not know it.
func (v *storedValue) find(id string) (page storedPage, ok bool) {
	for p := range v.pages {
		if p.id == id {
			return p, true
		}
	}
	return storedPage{}, false
}

// put makes page the one that was used last. swapScript does the same in Redis.
func (v *storedValue) put(page storedPage, now time.Time) {
	if !v.none && v.id != "" && v.id != page.id {
		others := make([]storedPage, 0, len(v.others)+1)
		count, size := 0, 0
		for p := range v.pages {
			if p.id == page.id {
				continue
			}
			if count++; count >= maxStoredPaths {
				break
			}
			if count > 1 {
				size += len(p.fields)
			}
			if size > maxOlderFields || count >= maxStoredPages {
				p.fields = nil
			}
			others = append(others, p)
		}
		v.others = others
	}
	v.otherForm = v.otherForm && v.id != "" // the only page of such a value is gone
	v.storedPage, v.none, v.used = page, false, now.Unix()
}

// newStamp has the time in milliseconds in the upper 36 bits and a random number in the
// others. It is newer than the stamp after, also in the same millisecond and if the clock of
// a different server is ahead.
func newStamp(after uint64) uint64 {
	const random = 28
	stamp := uint64(time.Now().UnixMilli()) << random
	if after != 0 && !olderStamp(after, stamp) {
		stamp = (after>>random + 1) << random
	}
	return stamp | rand.Uint64N(1<<random) | 1
}

// olderStamp also works when the time starts again at 0, each two years.
func olderStamp(a, b uint64) bool { return int64(a-b) < 0 }

// joinFields makes the JSON of a storedPage. The first ones have an order, so that equal
// data gives equal bytes.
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

func (p storedPage) decode() (raw map[string]json.RawMessage, err error) {
	err = jsonutil.API.Unmarshal(p.fields, &raw)
	return raw, err
}

// pageFields decodes a page of v for a tab, which then compares it with its own fields. If
// the store changed the form of the JSON, each field that core knows gets the form of core.
func (h *liveHandler) pageFields(v *storedValue, page storedPage) (map[string]json.RawMessage, error) {
	raw, err := page.decode()
	if err != nil || !v.otherForm {
		return raw, err
	}
	state, err := h.persistable.InjectPersistFields(raw)
	if err != nil {
		return nil, err
	}
	fields, err := h.persistable.EncodePersistFields(state)
	if err != nil {
		return nil, err
	}
	defer fields.free()
	for i, f := range fields.info {
		if _, ok := raw[f.jsonName]; ok {
			raw[f.jsonName] = bytes.Clone(fields.value(i))
		}
	}
	return raw, nil
}

// knownFields is what a tab knows about its stored fields.
type knownFields struct {
	own    string   // the pageID of its path
	id     string   // the page in the store that it uses, "" if it has no path
	loaded bool     // it is a page load
	prints []uint64 // a hash of each field as the tab last loaded or saved it, or nil

	// The rest is what the store had at that time. If the page there still has this stamp,
	// the tab knows all its fields: they are its own ones, and kept in place of some.
	stamp  uint64 // 0 if the tab does not know the page
	sum    uint64 // see sumOf
	marked bool   // see storedPage.loaded
	back   bool   // the store lost the page that the tab knows, and has an older one
	kept   map[string]json.RawMessage
	used   time.Time // when somebody last wrote the page, if it is also the one used last
}

// The seed is new in each process, so a print is never stored or sent.
var printSeed = maphash.MakeSeed()

func fieldPrint(value []byte) uint64 { return maphash.Bytes(printSeed, orNull(value)) }

// know takes page with the fields in raw for the page of the store. The tab now has the
// fields that take accepts. A field that is not in raw has the print 0, so the next save
// writes it.
func (k *knownFields) know(page storedPage, raw map[string]json.RawMessage, fields []persistFieldInfo, take func(persistFieldInfo) bool) {
	prints := make([]uint64, len(fields))
	copy(prints, k.prints)
	for i, f := range fields {
		if take(f) {
			prints[i] = 0
			if value, ok := raw[f.jsonName]; ok {
				prints[i] = fieldPrint(value)
			}
		}
	}
	k.prints, k.stamp, k.marked = prints, page.stamp, page.loaded
	k.keep(raw, fields)
	k.limitKept()
}

// keep remembers the fields in raw that the tab does not have: a different tab changed
// them, or a different version of the app wrote them.
func (k *knownFields) keep(raw map[string]json.RawMessage, fields []persistFieldInfo) {
	k.kept = nil
	if k.prints == nil {
		return
	}
	for name, value := range raw {
		i := slices.IndexFunc(fields, func(f persistFieldInfo) bool { return f.jsonName == name })
		if i >= 0 && k.prints[i] == fieldPrint(value) {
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
	if k.stamp == 0 || size > maxKeptFields {
		k.kept, k.stamp = nil, 0
	}
}

// findPage looks for the page of a tab that had none. It can have fields in the meantime.
func (k *knownFields) findPage(v *storedValue) {
	if k.id == "" && v.id != "" {
		_, k.id, _ = v.choose(k.own, readByOther)
	}
}

// page gives the page as this tab must save it: the fields that it changed, and the others
// as the store has them.
func (k *knownFields) page(fields *encodedFields) storedPage {
	p := storedPage{id: k.id, stamp: k.stamp, loaded: k.loaded || k.marked}
	if k.stamp == 0 || k.back || p.loaded != k.marked || !slices.Equal(k.prints, fields.prints) {
		p.stamp = newStamp(k.stamp)
	}
	if len(k.kept) == 0 {
		p.fields = fields.all()
		return p
	}
	raw := maps.Clone(k.kept)
	for i, f := range fields.info {
		if _, ok := raw[f.jsonName]; !ok || k.prints[i] != fields.prints[i] {
			raw[f.jsonName] = fields.value(i)
		}
	}
	p.fields = joinFields(fields.info, raw)
	return p
}

// onto takes the page that the store has now, for a save on top of it.
func (k *knownFields) onto(now storedPage, fields []persistFieldInfo) {
	// For example, Redis started again from an older file. The tab then gives back all that
	// it knows. If a different tab saved something after that, its page is newer.
	k.back = k.stamp != 0 && now.fields != nil && olderStamp(now.stamp, k.stamp)
	k.stamp, k.marked = now.stamp, now.loaded
	if k.back {
		return
	}
	k.kept = nil
	if now.fields == nil {
		k.stamp = 0
	} else if raw, err := now.decode(); err == nil {
		k.keep(raw, fields)
	}
}

// saved is called after the store took p.
func (k *knownFields) saved(p storedPage, fields *encodedFields, now time.Time) {
	for i, f := range fields.info {
		if k.kept != nil && k.prints[i] != fields.prints[i] {
			delete(k.kept, f.jsonName)
		}
	}
	k.prints, k.stamp, k.marked, k.back, k.used = fields.prints, p.stamp, p.loaded, false, now
	k.limitKept()
}

// storeReader says who reads the stored fields, and what it knows about its page.
type storeReader uint8

const (
	readByPage  storeReader = iota // a page load: its address is the page
	readByLive                     // the client: its address is the page, if no option changes it
	readByOther                    // a form of a browser without JavaScript, or a file of the page
)

// choose picks the page of the value for a request. ok is false if it has no fields.
func (v *storedValue) choose(own string, by storeReader) (page storedPage, id string, ok bool) {
	if v.none {
		if by == readByOther {
			own = "" // the page that the browser opens next can take it
		}
		return page, own, false
	}
	if v.id == "" { // from an older version, or from the app
		if by == readByOther {
			own = ""
		}
		return v.storedPage, own, true
	}
	page, known := v.find(own)
	if page.hasFields() {
		return page, own, true
	}
	if by == readByPage || known {
		return page, own, false
	}
	// The address is no page: a WebSocket or a form can have its own one. It belongs to the
	// page that this browser opened last.
	for p := range v.pages {
		if sameHandler(p.id, own) && p.hasFields() && (p.loaded || by == readByOther) {
			return p, strings.Clone(p.id), true // the ID can be a part of a long text
		}
	}
	return storedPage{}, own, false
}

// loadFields makes a state from the stored fields. ok is false if there are none, and then
// the caller starts with a fresh state. After an error, nobody knows if there are some, and
// nothing may replace them.
func (h *liveHandler) loadFields(ctx context.Context, groupID, urlPath string, by storeReader) (state any, known knownFields, ok bool, err error) {
	if h.persistable == nil {
		return nil, known, false, nil
	}
	known.own = pageID(h.config.Template.name, urlPath)
	known.loaded = by == readByPage
	stored, err := h.getStored(ctx, groupID, known.own, false)
	if err != nil {
		return nil, known, false, err
	}
	v, parseErr := asValue(stored, groupID)
	page, id, ok := v.choose(known.own, by)
	known.id = id
	if page.unread {
		// All of it again, because a save can have moved the fields in the meantime.
		if stored, err = h.getStored(ctx, groupID, id, false); err != nil {
			return nil, known, false, err
		}
		v, parseErr = asValue(stored, groupID)
		page, _ = v.find(id)
		ok = page.fields != nil
	}
	if parseErr == nil && !ok {
		known.marked = page.loaded
		return nil, known, false, nil
	}
	err = parseErr
	if err == nil {
		err = called("UnmarshalJSON", func() error {
			raw, err := h.pageFields(&v, page)
			if err != nil {
				return err
			}
			if state, err = h.persistable.InjectPersistFields(raw); err != nil {
				return err
			}
			known.know(page, raw, h.persistable.PersistFields(), func(persistFieldInfo) bool { return true })
			return nil
		})
	}
	if isPanic(err) {
		return nil, known, false, err
	}
	if err != nil {
		// For example, the app changed the type of a field. The next save replaces them all.
		slog.Error("Failed to inject persist fields",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID),
			slog.Any("error", err))
		return nil, known, false, nil
	}
	known.sum = h.sumOf(page)
	if v.id == id && id != "" && (v.loaded || !known.loaded) {
		known.used = time.Unix(v.used, 0)
	}
	return state, known, true, nil
}

// saveFields writes the stored fields that changed since this tab last loaded or saved
// them, so that no old value goes over the change of a different tab. It reports whether
// the store has them. connSt.known then has the new prints.
func (h *liveHandler) saveFields(ctx context.Context, connSt *connState) bool {
	if h.persistable == nil {
		return false
	}
	fields, err := h.encodeFields(connSt)
	if err != nil {
		return false
	}
	defer fields.free()
	known := &connSt.known
	changed := known.prints == nil || !slices.Equal(known.prints, fields.prints)
	if !changed && time.Since(known.used).Abs() < h.freshFor() {
		return true
	}
	if err := h.writeFields(ctx, connSt.groupID, known, fields); err != nil {
		logFailed(slog.LevelError, "Failed to store persist fields", err,
			slog.String("group_id", connSt.groupID))
		return false
	}
	return true
}

// encodeFields encodes the stored fields of the state. The log has an error.
func (h *liveHandler) encodeFields(connSt *connState) (fields *encodedFields, err error) {
	err = called("MarshalJSON", func() (err error) {
		fields, err = h.persistable.EncodePersistFields(connSt.state)
		return err
	})
	logFailed(slog.LevelError, "Failed to extract persist fields", err,
		slog.String("group_id", connSt.groupID))
	return fields, err
}

// writeFields puts the changed fields into the page of the store. Only the store is called
// under the lock. MemorySessionStore has its own one.
func (h *liveHandler) writeFields(ctx context.Context, groupID string, known *knownFields, fields *encodedFields) (err error) {
	switch store := h.config.SessionStore.(type) {
	case *MemorySessionStore:
	case *RedisSessionStore:
		lock, lockErr := lockGroup(ctx, lockKey{store, groupID})
		if lockErr != nil {
			return lockErr
		}
		defer func() {
			// If Redis gave this tab no answer, the ones that wait would each wait as long.
			if err != nil && ctx.Err() == nil && faultOf(err) == faultPasses && !errors.Is(err, errChangesAllTheTime) {
				lock.unlock(err)
			} else {
				lock.unlock(nil)
			}
		}()
	default:
		lock, _ := lockGroup(context.Background(), lockKey{groupID: groupID})
		defer lock.unlock(nil)
	}
	return h.putFields(ctx, groupID, known, fields)
}

// putFields is writeFields without the lock.
func (h *liveHandler) putFields(ctx context.Context, groupID string, known *knownFields, fields *encodedFields) error {
	next, page, now, err := *known, storedPage{}, time.Now(), errNeedsChange
	if next.id != "" {
		switch store := h.config.SessionStore.(type) {
		case *MemorySessionStore:
			page, err = swapFields(ctx, store.swapPage, groupID, &next, fields, now)
		case *RedisSessionStore:
			if !store.plain() {
				page, err = swapFields(ctx, store.swapPage, groupID, &next, fields, now)
			}
		}
	}
	if err != nil && faultOf(err) != faultPasses {
		next, page, err = h.changeFields(ctx, groupID, *known, fields, now, err)
	}
	if err == nil {
		next.saved(page, fields, now)
		next.sum = h.sumOf(page)
		*known = next
		return nil
	}
	// Nobody knows if the store has the changes. So the next save writes these fields,
	// also if they are then as before.
	for i := range known.prints {
		if known.prints[i] != fields.prints[i] {
			known.prints[i] = 0
		}
	}
	return err
}

// changeFields is swapFields for a store that has to change the whole value. cause says why
// core could not swap the page.
func (h *liveHandler) changeFields(ctx context.Context, groupID string, known knownFields, fields *encodedFields, now time.Time, cause error) (next knownFields, page storedPage, err error) {
	// save can run again with a newer value. It then forgets the value of the first time, which
	// can have stamps that nobody stored.
	save := func(v storedValue) storedValue {
		next = known
		next.findPage(&v)
		var old storedPage
		if next.id != "" {
			old, _ = v.find(next.id)
		}
		if old.stamp != next.stamp || old.fields == nil || h.sumOf(old) != next.sum {
			next.onto(old, fields.info)
		}
		page = next.page(fields)
		v.put(page, now)
		return v
	}
	change := func(stored any) storedValue { return save(valueToChange(stored, groupID)) }

	switch store := h.config.SessionStore.(type) {
	case *MemorySessionStore:
		store.change(groupID, change)
		return next, page, nil
	case *RedisSessionStore:
		err = called("SessionStore.Set", func() error { return store.change(ctx, groupID, cause, change) })
		return next, page, err
	}
	stored, err := h.getStored(ctx, groupID, known.own, true)
	if err != nil {
		return next, page, err
	}
	v, err := asValue(stored, groupID)
	if err != nil {
		v = storedValue{none: true} // no load can read it
	}
	v = save(v)
	return next, page, h.storeSet(ctx, groupID, v.bytes())
}

// groupLocks has a lock for each session group that is being saved. All handlers use it,
// because they can share a store. A slow store makes only its own session wait.
var groupLocks = struct {
	sync.Mutex
	groups map[lockKey]*groupLock
}{groups: map[lockKey]*groupLock{}}

// lockKey has the store only if it is one of core, because the type of an app can be one
// that no map takes as a key.
type lockKey struct {
	store   *RedisSessionStore
	groupID string
}

type groupLock struct {
	key   lockKey
	users int
	free  chan struct{} // has a value while nobody holds the lock, and is closed after err is set
	err   error         // nobody gets this lock again
}

// lockGroup waits for the lock of a session group. It returns an error if ctx ends, or if
// the one that has the lock gives an error to unlock. The next caller gets a new lock.
func lockGroup(ctx context.Context, key lockKey) (*groupLock, error) {
	groupLocks.Lock()
	lock := groupLocks.groups[key]
	if lock == nil {
		lock = &groupLock{key: key, free: make(chan struct{}, 1)}
		lock.free <- struct{}{}
		groupLocks.groups[key] = lock
	}
	lock.users++
	groupLocks.Unlock()
	var got bool
	select {
	case _, got = <-lock.free: // also if ctx ended
	default:
		select {
		case _, got = <-lock.free:
		case <-ctx.Done():
			lock.leave()
			return nil, ctx.Err()
		}
	}
	if !got {
		lock.leave()
		return nil, lock.err
	}
	return lock, nil
}

func (l *groupLock) unlock(failed error) {
	if failed == nil {
		l.free <- struct{}{}
	} else {
		groupLocks.Lock()
		delete(groupLocks.groups, l.key)
		groupLocks.Unlock()
		l.err = failed
		close(l.free)
	}
	l.leave()
}

func (l *groupLock) leave() {
	groupLocks.Lock()
	defer groupLocks.Unlock()
	if l.users--; l.users == 0 && groupLocks.groups[l.key] == l {
		delete(groupLocks.groups, l.key)
	}
}
