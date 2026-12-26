package livetemplate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/maphash"
	"log/slog"
	"maps"
	"math/rand/v2"
	"path"
	"slices"
	"strconv"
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
// say where each part ends, so a save copies the other pages and does not parse them.
const (
	othersKey = `"lvt:others":[`
	markKey   = `"lvt:page":"`

	pageIDSize  = 30
	stampSize   = 16
	numberSize  = 10
	headerSize  = pageIDSize + 1 + numberSize                          // page, L if a page load made it, size of the fields
	markSize    = stampSize + pageIDSize + 1 + numberSize + numberSize // stamp, page, L, time, size of the others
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
	loaded bool   // a page load made it, and not a WebSocket or a post
	fields []byte // a JSON object without its braces, or nil if a limit removed them
}

// storedValue is the value of a session group. Its parts share the memory of the store, so
// nothing may change them.
type storedValue struct {
	storedPage        // the page that was used last
	stamp      string // new with each write
	used       int64  // Unix time
	others     []byte // the JSON array of the other pages, without its brackets
	none       bool   // the store has nothing
	otherForm  bool   // the JSON is not as core wrote it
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
		page := storedPage{id: header[:pageIDSize], loaded: header[pageIDSize] == 'L'}
		if fields := bytes.TrimSpace(pair[1]); len(fields) >= 2 && fields[0] == '{' {
			page.fields = fields[1 : len(fields)-1]
		}
		v.others = page.appendTo(v.others)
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
		v.others = fields[start+len(othersKey) : len(fields)-2]
		fields = fields[:start]
	}
	v.fields = bytes.TrimSuffix(fields, []byte(","))
	return v, true
}

func (v *storedValue) readMark(mark string) (othersSize int, ok bool) {
	v.stamp, mark = mark[:stampSize], mark[stampSize:]
	v.id, v.loaded, mark = mark[:pageIDSize], mark[pageIDSize] == 'L', mark[pageIDSize+1:]
	v.used, _ = strconv.ParseInt(mark[:numberSize], 10, 64)
	othersSize, err := strconv.Atoi(mark[numberSize:])
	return othersSize, err == nil && othersSize >= 0
}

// bytes gives the value for the store, in new memory.
func (v *storedValue) bytes() []byte {
	b := make([]byte, 0, len(v.fields)+len(v.others)+othersSpace+len(markKey)+markSize+4)
	b = append(append(b, '{'), v.fields...)
	if v.id == "" {
		return append(b, '}')
	}
	if len(v.fields) > 0 {
		b = append(b, ',')
	}
	if len(v.others) > 0 {
		b = append(append(append(b, othersKey...), v.others...), "],"...)
	}
	b = append(append(b, markKey...), v.stamp...)
	b = append(append(b, v.id...), loadedFlag(v.loaded))
	return fmt.Appendf(b, `%0*d%0*d"}`, numberSize, v.used, numberSize, len(v.others))
}

func loadedFlag(loaded bool) byte {
	if loaded {
		return 'L'
	}
	return '-'
}

// appendTo adds the page to the others of a value.
func (p storedPage) appendTo(others []byte) []byte {
	if len(others) > 0 {
		others = append(others, ',')
	}
	others = append(append(others, '"'), p.id...)
	others = append(others, loadedFlag(p.loaded))
	others = fmt.Appendf(others, `%0*d",`, numberSize, len(p.fields))
	if p.fields == nil {
		return append(others, "null"...)
	}
	return append(append(append(others, '{'), p.fields...), '}')
}

// pages gives the page that was used last, and then the others.
func (v *storedValue) pages(yield func(storedPage) bool) {
	if v.none || !yield(v.storedPage) {
		return
	}
	for rest := v.others; len(rest) > headerSize+3; {
		header := string(rest[1 : 1+headerSize])
		rest = rest[headerSize+3:]
		size, err := strconv.Atoi(header[pageIDSize+1:])
		page, end := storedPage{id: header[:pageIDSize], loaded: header[pageIDSize] == 'L'}, len("null")
		if err != nil || size < 0 || len(rest) < end && len(rest) < size+2 {
			return
		}
		if rest[0] == '{' {
			if end = size + 2; len(rest) < end {
				return
			}
			page.fields = rest[1 : end-1]
		}
		if !yield(page) {
			return
		}
		rest = bytes.TrimPrefix(rest[end:], []byte(","))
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

// put makes page the one that was used last.
func (v *storedValue) put(page storedPage) {
	if !v.none && v.id != "" && v.id != page.id {
		var others []byte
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
			others = p.appendTo(others)
		}
		v.others = others
	}
	v.storedPage, v.none = page, false
	v.stamp, v.used = fmt.Sprintf("%0*x", stampSize, rand.Uint64()), time.Now().Unix()
}

// joinFields makes the fields of a storedPage. The first ones have an order, so that equal
// data gives equal bytes.
func joinFields(first []persistFieldInfo, raw map[string]json.RawMessage) []byte {
	b := []byte{}
	add := func(key []byte, value []byte) {
		if len(b) > 0 {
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
	return b
}

// orNull repairs a value of jsoniter, which decodes null into an empty RawMessage.
func orNull(value []byte) []byte {
	if len(value) == 0 {
		return []byte("null")
	}
	return value
}

func (p storedPage) decode() (raw map[string]json.RawMessage, err error) {
	object := make([]byte, 0, len(p.fields)+2)
	object = append(append(append(object, '{'), p.fields...), '}')
	err = jsonutil.API.Unmarshal(object, &raw)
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
	// stamp is the one of the stored value, if all fields in it are the ones of this tab.
	// A save then writes all fields and does not parse the old ones.
	stamp string
	used  time.Time // when somebody last wrote the page, if it is also the one used last
}

// The seed is new in each process, so a print is never stored or sent.
var printSeed = maphash.MakeSeed()

func fieldPrint(value []byte) uint64 { return maphash.Bytes(printSeed, orNull(value)) }

// know keeps the prints of raw for the fields that take accepts. A field that is not in raw
// has the print 0, so the next save writes it.
func (k *knownFields) know(v *storedValue, raw map[string]json.RawMessage, fields []persistFieldInfo, take func(persistFieldInfo) bool) {
	prints := make([]uint64, len(fields))
	copy(prints, k.prints)
	found, same := 0, true
	for i, f := range fields {
		var print uint64
		if value, ok := raw[f.jsonName]; ok {
			print = fieldPrint(value)
			found++
		}
		if take(f) {
			prints[i] = print
		}
		same = same && print != 0 && prints[i] == print
	}
	k.prints, k.stamp = prints, ""
	if same && found == len(raw) && v.id == k.id {
		k.stamp = v.stamp
	}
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
	if page.fields != nil {
		return page, own, true
	}
	if by == readByPage || known {
		return page, own, false
	}
	// The address is no page: a WebSocket or a form can have its own one. It belongs to the
	// page that this browser opened last.
	for p := range v.pages {
		if sameHandler(p.id, own) && p.fields != nil && (p.loaded || by == readByOther) {
			return p, p.id, true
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
	data, err := h.storedValue(ctx, groupID, false)
	if err != nil {
		return nil, known, false, err
	}
	v, parseErr := parseStored(data)
	page, id, ok := v.choose(known.own, by)
	known.id = id
	if parseErr == nil && !ok {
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
			known.know(&v, raw, h.persistable.PersistFields(), func(persistFieldInfo) bool { return true })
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
	if v.id == id && id != "" && (v.loaded || !known.loaded) {
		known.used = time.Unix(v.used, 0)
	}
	return state, known, true, nil
}

// storedValue returns what the SessionStore has for groupID, or nil if it has nothing. A
// save asks with toChange. Then an error of the store is no empty store, because the save
// would remove all pages.
func (h *liveHandler) storedValue(ctx context.Context, groupID string, toChange bool) ([]byte, error) {
	var stored any
	var err error
	if redis, ok := h.config.SessionStore.(*RedisSessionStore); ok && toChange {
		stored, err = redis.getToChange(ctx, groupID)
	} else {
		stored, err = h.storeGet(ctx, groupID)
	}
	if err == nil && stored == nil && toChange && ctx.Err() != nil {
		// The browser is gone, and a store of an app can take this for a reason to stop.
		stored, err = h.storeGet(context.WithoutCancel(ctx), groupID)
	}
	if err != nil || stored == nil {
		return nil, err
	}
	data, ok := stored.([]byte)
	if !ok {
		slog.Warn("Unexpected stored state type, ignoring",
			slog.String("component", "live_handler"),
			slog.String("group_id", groupID),
			slog.String("type", fmt.Sprintf("%T", stored)))
		return nil, nil
	}
	return data, nil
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
	if !changed && time.Since(known.used).Abs() < storedIsFresh {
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

// writeFields reads the value of the session, puts the changed fields into it and writes
// it. Only the store is called under the lock.
func (h *liveHandler) writeFields(ctx context.Context, groupID string, known *knownFields, fields *encodedFields) error {
	defer lockGroup(groupID)()

	data, err := h.storedValue(ctx, groupID, true)
	if err != nil {
		return err
	}
	v, err := parseStored(data)
	if err != nil {
		v = storedValue{none: true} // no load can read it
	}
	page := storedPage{id: known.id, loaded: known.loaded}
	var old storedPage
	if !v.none && v.id != "" {
		if page.id == "" { // a page took the fields in the meantime
			_, page.id, _ = v.choose(known.own, readByOther)
		}
		old, _ = v.find(page.id)
		page.loaded = page.loaded || old.loaded
	}
	same := true
	var raw map[string]json.RawMessage
	if old.fields != nil && known.prints != nil && (known.stamp == "" || known.stamp != v.stamp) {
		if raw, err = old.decode(); err != nil {
			raw = nil
		}
	}
	if raw == nil {
		page.fields = fields.all()
	} else {
		same = len(raw) == len(fields.info) // else a field of a different version is there
		for i, f := range fields.info {
			if value, ok := raw[f.jsonName]; !ok || known.prints[i] != fields.prints[i] {
				raw[f.jsonName] = fields.value(i)
				same = same && ok
			} else {
				same = same && fieldPrint(value) == fields.prints[i]
			}
		}
		page.fields = joinFields(fields.info, raw)
	}
	v.put(page)
	if err := h.storeSet(ctx, groupID, v.bytes()); err != nil {
		return err
	}
	known.id, known.prints, known.used, known.stamp = page.id, fields.prints, time.Now(), ""
	if same && page.id != "" {
		known.stamp = v.stamp
	}
	return nil
}

// groupLocks has a lock for each session group that is being saved. All handlers use it,
// because they can share a store. A slow store makes only its own session wait.
var groupLocks = struct {
	sync.Mutex
	groups map[string]*groupLock
}{groups: map[string]*groupLock{}}

type groupLock struct {
	sync.Mutex
	users int
}

func lockGroup(groupID string) (unlock func()) {
	groupLocks.Lock()
	lock := groupLocks.groups[groupID]
	if lock == nil {
		lock = &groupLock{}
		groupLocks.groups[groupID] = lock
	}
	lock.users++
	groupLocks.Unlock()
	lock.Lock()
	return func() {
		lock.Unlock()
		groupLocks.Lock()
		defer groupLocks.Unlock()
		if lock.users--; lock.users == 0 {
			delete(groupLocks.groups, groupID)
		}
	}
}
