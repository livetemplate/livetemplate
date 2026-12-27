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
	"math/rand/v2"
	"path"
	"slices"
	"strconv"
	"strings"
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

	pageIDSize    = 30
	handlerIDSize = 8 // the first part of a pageID
	prefixIDSize  = 4 // the second part
	stampSize     = 16
	numberSize    = 10
	nameSize      = pageIDSize + stampSize + 1         // page, stamp, L if a page load made it
	headerSize    = nameSize + numberSize              // and the size of the fields
	markSize      = nameSize + numberSize + numberSize // and the time, and the size of the others
	othersSpace   = len(othersKey) + 2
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

	// maxSaveWait is how long a save waits for the one before it in the same session group.
	maxSaveWait = 5 * time.Second
)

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

// storedPage has the stored fields of one path.
type storedPage struct {
	id     string // "" for a value without a path
	stamp  uint64 // new when a field changes, see newStamp, and never 0 in the store
	loaded bool   // a page load made it, and not a WebSocket or a post
	unread bool   // the store has the fields, and did not give them yet
	fields []byte // a JSON object, or nil if a limit removed them

	// raw has the parsed fields, or nil. A save sets it for the next one that goes with it.
	raw map[string]json.RawMessage
}

// clone takes the page out of the memory of a save, see encodedFields.
func (p storedPage) clone() storedPage {
	p.fields, p.raw = bytes.Clone(p.fields), nil
	return p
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
	if p.raw != nil {
		return p.raw, nil
	}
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
	broken bool     // nobody can read the fields in the store, so the first save replaces them
	marked bool     // see storedPage.loaded
	prints []uint64 // a hash of each field as the tab last loaded or saved it, or nil

	// The rest is what the store had at that time. If the page there still has this stamp,
	// the tab knows all its fields: they are its own ones, and kept in place of some.
	stamp uint64 // 0 if the tab does not know the page
	sum   uint64 // see sumOf
	back  uint64 // the stamp of the page that the tab knows, if the store lost it and has an older one
	kept  map[string]json.RawMessage
	used  time.Time // when somebody last wrote the page, if it is also the one used last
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

// page gives the page as this tab must save it: the fields that it changed, and the others
// as the store has them.
func (k *knownFields) page(fields *encodedFields) storedPage {
	p := storedPage{id: k.id, stamp: k.stamp, loaded: k.loaded || k.marked}
	if k.stamp == 0 || k.back != 0 || p.loaded != k.marked || !slices.Equal(k.prints, fields.prints) {
		p.stamp = newStamp(cmp.Or(k.back, k.stamp))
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
	p.fields, p.raw = joinFields(fields.info, raw), raw
	return p
}

// onto takes the page that the store has now, for a save on top of it.
func (k *knownFields) onto(now storedPage, fields []persistFieldInfo) {
	// For example, Redis started again from an older file. The tab then gives back all that
	// it knows. If a different tab saved something after that, its page is newer.
	if k.stamp != 0 && now.fields != nil && olderStamp(now.stamp, k.stamp) {
		k.back, k.stamp, k.marked = k.stamp, now.stamp, now.loaded
		return
	}
	k.back, k.stamp, k.marked, k.kept = 0, now.stamp, now.loaded, nil
	if now.fields == nil {
		k.stamp = 0
	} else if raw, err := now.decode(); err == nil {
		k.keep(raw, fields)
	}
}

// saved is called after the store took p.
func (k *knownFields) saved(p storedPage, fields *encodedFields, now time.Time) {
	if k.kept != nil {
		k.kept = maps.Clone(k.kept) // the tab can use the old one, if this save was too late for it
		for i, f := range fields.info {
			if k.prints[i] != fields.prints[i] {
				delete(k.kept, f.jsonName)
			}
		}
	}
	k.prints, k.stamp, k.marked, k.back, k.used = fields.prints, p.stamp, p.loaded, 0, now
	k.limitKept()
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

// findPage looks for the page of a tab that had none. It can have fields in the meantime.
func (k *knownFields) findPage(v *storedValue) {
	if k.id == "" && v.id != "" {
		_, k.id, _ = v.choose(k.own, readByOther)
	}
}

// loadPage makes a state from the stored fields of the page own. ok is false if there are
// none, and then the caller starts with a fresh state. After an error, nobody knows if there
// are some, and nothing may replace them. If the browser loaded the page from, it is the one
// instead of own: a form can have a different address than its page.
func (h *liveHandler) loadPage(ctx context.Context, groupID, own, from string, by storeReader) (state any, known knownFields, ok bool, err error) {
	if h.persistable == nil {
		return nil, known, false, nil
	}
	known.own = own
	known.loaded = by == readByPage
	stored, err := h.getStored(ctx, groupID, cmp.Or(from, own), false) // it has the headers of the others
	if err != nil {
		return nil, known, false, err
	}
	v, parseErr := asValue(stored, groupID)
	if from != "" {
		if page, _ := v.find(from); page.loaded && page.hasFields() {
			known.own = from
		}
	}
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
		known.broken = true
		return nil, known, false, nil
	}
	known.sum = h.sumOf(page)
	if v.id == id && id != "" && (v.loaded || !known.loaded) {
		known.used = time.Unix(v.used, 0)
	}
	return state, known, true, nil
}

// freshState makes the state of a page for which loadPage found no fields. If the store has
// some after all, for example because one read failed, a save then keeps those that the page
// did not change.
func (h *liveHandler) freshState(groupID string, known *knownFields) (any, error) {
	state, err := h.cloneStateTyped()
	if err != nil {
		logFailed(slog.LevelError, "Failed to clone state", err)
		return nil, err
	}
	if h.persistable != nil && !known.broken {
		if fields, err := h.encodeFields(groupID, state); err == nil {
			known.prints = fields.prints
			fields.free()
		}
	}
	return state, nil
}
