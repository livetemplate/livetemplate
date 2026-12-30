package livetemplate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// A SessionStore has one record for each page of a session. Its data is the JSON of the
// stored fields, with one more key at the end:
//
//	{"Count":1,"Search":"milk","lvt:record":"<origin><last use>L"}
//
// The origin is the version of the first save of this record. So a tab sees that a record is
// not the one that it knew, for example after a sign-out. L stands there if a page load made
// the record. A value without this key is one of v0.39.12, which ignores the key.
const (
	recordKey   = `"lvt:record":"`
	versionSize = 16 // hex
	numberSize  = 10
	recordSize  = versionSize + numberSize + 1
	tailSize    = len(recordKey) + recordSize + len(`"}`)
)

// A version has the time in milliseconds in the upper bits, and then a random number.
const versionRandom = 20

// newVersion is always larger than the version after, also if the clock of this server is late.
func newVersion(after int64) int64 {
	now := max(time.Now().UnixMilli(), after>>versionRandom+1)
	return now<<versionRandom | rand.Int64N(1<<versionRandom)
}

func versionTime(version int64) time.Time { return time.UnixMilli(version >> versionRandom) }

// storedRecord is a record as core reads it.
type storedRecord struct {
	version int64 // 0 if there is none
	origin  int64 // 0 if v0.39.12 wrote it
	used    int64 // Unix time
	loaded  bool  // a page load made it, and not a WebSocket or a post
	data    []byte
	raw     map[string]json.RawMessage // see fields
}

func readRecord(data []byte, version int64) storedRecord {
	r := storedRecord{version: version, data: data}
	if version == 0 {
		return r
	}
	if at := len(data) - tailSize; at > 0 && bytes.HasPrefix(data[at:], []byte(recordKey)) {
		r.readTail(data[at+len(recordKey):][:recordSize])
	}
	return r
}

func (r *storedRecord) readTail(tail []byte) {
	r.origin, _ = strconv.ParseInt(string(tail[:versionSize]), 16, 64)
	r.used, _ = strconv.ParseInt(string(tail[versionSize:][:numberSize]), 10, 64)
	r.loaded = tail[recordSize-1] == 'L'
}

// fields parses the JSON of the stored fields.
func (r *storedRecord) fields() (map[string]json.RawMessage, error) {
	if r.raw != nil || r.version == 0 {
		return r.raw, nil
	}
	if err := jsonutil.API.Unmarshal(r.data, &r.raw); err != nil {
		return nil, err
	}
	const name = "lvt:record"
	if tail, ok := r.raw[name]; ok {
		if r.origin == 0 && len(tail) == recordSize+2 { // a store wrote the same JSON in a different form
			r.readTail(tail[1:])
		}
		delete(r.raw, name)
	}
	return r.raw, nil
}

// appendTail adds the last key to a JSON object without its last bracket.
func appendTail(b []byte, origin, used int64, loaded bool) []byte {
	if len(b) > 1 {
		b = append(b, ',')
	}
	b = appendPadded(append(b, recordKey...), uint64(origin), 16, versionSize)
	b = appendPadded(b, uint64(used), 10, numberSize)
	flag := byte('-')
	if loaded {
		flag = 'L'
	}
	return append(b, flag, '"', '}')
}

// Core uses names that begin with lvt- for sessions of its own.
const (
	ownSessions = "lvt-"
	endSessions = "lvt-end:"
	endPage     = "end"

	// maxSessionName is the longest name that a store of an app must accept. The key of a
	// database has a limit, and the name of a session has none.
	maxSessionName = 200

	// clockGap is how much the clocks of two servers can differ.
	clockGap = time.Minute

	// maxStoreTries ends a save if the store refuses it and still has the version that core gave.
	maxStoreTries = 5
)

var (
	errSessionOver = errors.New("the session is over")
	errStoreHides  = errors.New("the SessionStore refuses a save, but its Get gives the version that the save has. " +
		"Get must read what the last Set wrote, and a record that Get hides must not stop a Set with the old version 0. CheckSessionStore finds most mistakes")
)

// coreStore is a SessionStore as core uses it: a panic of the store is errPanicked.
type coreStore struct{ store SessionStore }

func (s coreStore) get(ctx context.Context, session, page string) (r storedRecord, err error) {
	err = called("SessionStore.Get", func() error {
		data, version, err := s.store.Get(ctx, session, page)
		if err == nil {
			r = readRecord(data, version)
		}
		return err
	})
	return r, err
}

func (s coreStore) set(ctx context.Context, session, page string, data []byte, old, new int64) (saved bool, err error) {
	switch s.store.(type) {
	case *MemorySessionStore, *RedisSessionStore:
	default:
		data = bytes.Clone(data) // a store can encrypt the bytes in place
	}
	err = called("SessionStore.Set", func() (err error) {
		saved, err = s.store.Set(ctx, session, page, data, old, new)
		return err
	})
	return saved, err
}

func (s coreStore) delete(ctx context.Context, session string) error {
	return called("SessionStore.Delete", func() error { return s.store.Delete(ctx, session) })
}

// change writes what do makes of the data of a record, or of nil if there is none. If the
// record is usually a new one, isNew saves a call.
func (s coreStore) change(ctx context.Context, session, page string, isNew bool, do func(data []byte) []byte) (version int64, err error) {
	var now storedRecord
	for tries := 0; tries < maxStoreTries; {
		if !isNew {
			r, err := s.get(ctx, session, page)
			if err != nil {
				return 0, err
			}
			if r.version == now.version {
				tries++
			}
			now = r
		}
		isNew = false
		if err := ctx.Err(); err != nil { // a store can ignore the context
			return 0, err
		}
		version := newVersion(now.version)
		saved, err := s.set(ctx, session, page, do(now.data), now.version, version)
		if saved || err != nil {
			return version, err
		}
	}
	return 0, errStoreHides
}

// session is the name of a session group in the store. A user can choose a part of the name
// of a group, so it must not look like a session of core.
func (s coreStore) session(group string) string {
	if strings.HasPrefix(group, ownSessions) {
		group = "lvt-name:" + group
	}
	return s.short(group)
}

func (s coreStore) short(name string) string {
	if len(name) <= maxSessionName {
		return name
	}
	switch s.store.(type) {
	case *MemorySessionStore, *RedisSessionStore:
		return name // as in v0.39.12
	}
	sum := sha256.Sum256([]byte(name))
	return "lvt-long:" + hex.EncodeToString(sum[:])
}

// A sign-out leaves a mark in a session of its own, so that an open tab of the old user does
// not bring its fields back.

// sessionHash is the name of a session in its mark and in the stamp of a page. So a page can ask
// for the end of its own session, also when the browser has the login of the next person.
func sessionHash(session string) string {
	sum := sha256.Sum256([]byte(session))
	return base64.RawURLEncoding.EncodeToString(sum[:8])
}

// end removes all records of a session. The mark comes first, so that a save between the two
// calls finds it. It returns the version of the mark.
func (s coreStore) end(ctx context.Context, session string) (mark int64, err error) {
	mark, err = s.change(ctx, endSessions+sessionHash(session), endPage, true, func([]byte) []byte { return []byte("{}") })
	if err != nil {
		return 0, err
	}
	// So the time of each page and record of the next person is later than the mark. The clock of a
	// different server can be fast, and for its mark a longer wait is no help.
	time.Sleep(min(time.Until(versionTime(mark).Add(time.Millisecond)), 5*time.Millisecond))
	return mark, s.delete(ctx, session)
}

// mark gives the version of the mark, or 0.
func (s coreStore) mark(ctx context.Context, session string) (int64, error) {
	return s.markOf(ctx, sessionHash(session))
}

func (s coreStore) markOf(ctx context.Context, hash string) (int64, error) {
	r, err := s.get(ctx, endSessions+hash, endPage)
	return r.version, err
}

// ended gives the time of the mark, or the zero time.
func (s coreStore) ended(ctx context.Context, session string) (at time.Time, err error) {
	mark, err := s.mark(ctx, session)
	if mark != 0 {
		at = versionTime(mark)
	}
	return at, err
}
