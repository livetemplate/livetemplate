package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/redis/go-redis/v9"
)

// The two stores of core keep the pages of a session apart, and save one page in one call.
// Only these two types themselves do it: a type of an app that contains one of them has its
// own Get and Set, and core must call those.

// pageSwap writes page into the value of a session group, if the page there still has the
// stamp base or if the value has no such page.
type pageSwap func(ctx context.Context, groupID string, base uint64, page storedPage, now time.Time) (found storedPage, result swapResult, err error)

var errChangesAllTheTime = errors.New("other tabs change the stored fields all the time")

type swapResult uint8

const (
	swapped     swapResult = iota
	swappedNew             // the store did not have the page, or not its fields
	swapRefused            // a different tab changed the page, and found is what the store has
)

// swapFields saves the changed fields with swap. next is then on top of the page that it
// wrote. After an error, nobody knows if the store has the page.
func swapFields(ctx context.Context, swap pageSwap, groupID string, next *knownFields, fields *encodedFields, now time.Time) (page storedPage, err error) {
	page = next.page(fields)
	for range maxSwaps {
		var found storedPage
		var result swapResult
		err = called("SessionStore.Set", func() (err error) {
			found, result, err = swap(ctx, groupID, next.stamp, page, now)
			return err
		})
		switch {
		case err != nil:
			return page, err
		case result == swapRefused:
			next.onto(found, fields.info)
			page = next.page(fields)
		case result == swappedNew && len(next.kept) > 0:
			// The session ended, and the fields of the other tabs with it.
			next.stamp, next.marked, next.kept = page.stamp, page.loaded, nil
			page = next.page(fields)
			page.stamp = newStamp(page.stamp)
		default:
			return page, nil
		}
	}
	return page, errChangesAllTheTime
}

func (v *storedValue) swap(base uint64, page storedPage, now time.Time) (found storedPage, result swapResult) {
	old, _ := v.find(page.id)
	if old.fields == nil {
		result = swappedNew
	} else if old.stamp != base {
		return old, swapRefused
	}
	v.put(page, now)
	return page, result
}

// getStored asks the SessionStore for the value of a session group. A load needs only the
// page own, and a save that removes the old value needs all pages. For a save, an error of
// the store is no empty store, because the save would remove what it did not read.
func (h *liveHandler) getStored(ctx context.Context, groupID, own string, toChange bool) (stored any, err error) {
	switch store := h.config.SessionStore.(type) {
	case *MemorySessionStore:
		return store.getValue(groupID), nil
	case *RedisSessionStore:
		err = called("SessionStore.Get", func() (err error) {
			if toChange {
				stored, err = store.getToChange(ctx, groupID)
			} else {
				stored = store.getPage(ctx, groupID, own)
			}
			return err
		})
		return stored, err
	}
	stored, err = h.storeGet(ctx, groupID)
	if err == nil && stored == nil && toChange && ctx.Err() != nil {
		// The browser is gone, and a store of an app can take this for a reason to stop.
		stored, err = h.storeGet(context.WithoutCancel(ctx), groupID)
	}
	return stored, err
}

// asValue reads what a SessionStore has. An error is one of the JSON.
func asValue(stored any, groupID string) (storedValue, error) {
	switch stored := stored.(type) {
	case nil:
		return storedValue{none: true}, nil
	case storedValue:
		return stored, nil
	case []byte:
		return parseStored(stored)
	}
	slog.Warn("Unexpected stored state type, ignoring",
		slog.String("component", "live_handler"),
		slog.String("group_id", groupID),
		slog.String("type", fmt.Sprintf("%T", stored)))
	return storedValue{none: true}, nil
}

// ---- MemorySessionStore

// It keeps a *storedValue, or what the app gave to Set. Only a save changes the first one,
// and all others get a copy.

// getValue returns a storedValue, or what the app gave to Set.
func (s *MemorySessionStore) getValue(groupID string) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	value := s.groups[groupID]
	if value != nil {
		s.lastAccess[groupID] = time.Now()
	}
	if v, ok := value.(*storedValue); ok {
		return *v
	}
	return value
}

func (s *MemorySessionStore) swapPage(_ context.Context, groupID string, base uint64, page storedPage, now time.Time) (found storedPage, result swapResult, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.toChange(groupID)
	page.fields = bytes.Clone(page.fields) // see encodedFields
	if found, result = v.swap(base, page, now); result != swapRefused {
		s.groups[groupID], s.lastAccess[groupID] = v, now
	}
	return found, result, nil
}

func (s *MemorySessionStore) toChange(groupID string) *storedValue {
	value := s.groups[groupID]
	if v, ok := value.(*storedValue); ok {
		return v
	}
	v, err := asValue(value, groupID)
	if err != nil {
		v = storedValue{none: true} // no load can read it
	}
	return &v
}

// save puts the changed fields into the store. next then knows its page.
func (s *MemorySessionStore) save(ctx context.Context, groupID string, next *knownFields, fields *encodedFields) (err error) {
	now := time.Now()
	var page storedPage
	if next.id != "" {
		page, err = swapFields(ctx, s.swapPage, groupID, next, fields, now)
	} else {
		s.mu.Lock()
		defer s.mu.Unlock()
		v, one := s.toChange(groupID), &fieldSave{next: *next, fields: fields}
		v.change([]*fieldSave{one}, now)
		v.fields = bytes.Clone(v.fields) // see encodedFields
		s.groups[groupID], s.lastAccess[groupID] = v, now
		*next, page = one.next, one.page
	}
	if err == nil {
		next.saved(page, fields, now)
	}
	return err
}

// ---- RedisSessionStore

// The hash of a session in Redis:
//
//	_meta     {"version":"2","page":"<name>","updated_at":1766750000}
//	state     {"Count":1,"Search":"milk"}      the page that was used last
//	others    <size><header><header>…          the other pages, the newest first, and the size of all their fields
//	<page>    {"Filter":"open"}                the fields of such a page
//
// A version of core without paths reads state. It writes _meta and state in place of the
// whole hash, and Set does the same. So without a page in _meta, state is a value as Set
// got it, see parseStored.
const (
	othersField = "others"
	metaPage    = `{"version":"2","page":"`
	metaTime    = `","updated_at":`
	noFields    = "----------" // in a header, in place of the size

	// largeState is the size from which Redis gets the fields beside the script. Lua reads
	// each byte of a text that it gets, and is then slower than one more command.
	largeState = 2 << 10

	// plainPause is how long a store sends no script after Redis refused a command.
	plainPause = time.Minute
)

// swapScript is a pageSwap. It does the same as storedValue.put. It never writes a large
// text: if ARGV[3] is empty, it only removes the old state, and an HSETNX in the same
// transaction then writes the new one. That does nothing if the script removed nothing.
//
// ARGV: the start of _meta with the page and the stamp base, the new _meta, the fields, the TTL.
var swapScript = redis.NewScript(strings.NewReplacer(
	"META", strconv.Itoa(len(metaPage)),
	"ID", strconv.Itoa(pageIDSize),
	"STAMP", strconv.Itoa(pageIDSize+stampSize),
	"NAME", strconv.Itoa(nameSize),
	"HEADER", strconv.Itoa(headerSize),
	"MARK", strconv.Itoa(len(markKey)+markSize+len(`"}`)),
	"PATHS", strconv.Itoa(maxStoredPaths),
	"PAGES", strconv.Itoa(maxStoredPages),
	"SPACE", strconv.Itoa(maxOlderFields),
).Replace(`
local key, base, state = KEYS[1], ARGV[1], ARGV[3]
local meta = redis.call('HGET', key, '_meta') or ''
local result = 1
if meta:sub(1, #base) ~= base then
  local page, new = meta:sub(META + 1, META + NAME), ARGV[2]:sub(META + 1, META + NAME)
  local id = new:sub(1, ID)
  if meta:sub(1, META) ~= base:sub(1, META) then
    local old = redis.call('HGET', key, 'state')
    if old and old:sub(-MARK, 12 - MARK - 1) == '"lvt:page":"' then return 0 end
    redis.call('DEL', key)
    result = 2
  elseif page:sub(1, ID) == id then
    if page:sub(1, STAMP) == new:sub(1, STAMP) then return 1 end
    return {page, redis.call('HGET', key, 'state')}
  else
    local rest = redis.call('HMGET', key, 'others', 'state')
    local others, before, known = rest[1] or '0000000000', rest[2] or '{}', base:sub(META + ID + 1)
    local total, at = tonumber(others:sub(1, 10)), 1
    others = others:sub(11)
    repeat
      at = others:find(id, at, true)
      local start = not at or at % HEADER == 1
      if not start then at = at + 1 end
    until start
    at = at or #others + 1
    local old, size = others:sub(at, at + NAME - 1), tonumber(others:sub(at + NAME, at + HEADER - 1))
    if not size then
      result = 2
    elseif old:sub(ID + 1, STAMP) ~= known then
      if old:sub(1, STAMP) == new:sub(1, STAMP) then return 1 end
      return {old, redis.call('HGET', key, id)}
    else
      redis.call('HDEL', key, id)
      total = total - size
    end
    size = #before
    total = total + size
    others = page .. string.format('%010d', size) .. others:sub(1, at - 1) .. others:sub(at + HEADER)
    if #others >= PAGES * HEADER or total > SPACE then
      local older, count = 0, 1
      total = size
      for i = HEADER + 1, #others, HEADER do
        count = count + 1
        if count >= PATHS then others = others:sub(1, i - 1) break end
        size = tonumber(others:sub(i + NAME, i + HEADER - 1))
        if size then
          older = older + size
          if older > SPACE or count >= PAGES then
            redis.call('HDEL', key, others:sub(i, i + ID - 1))
            others = others:sub(1, i + NAME - 1) .. '----------' .. others:sub(i + HEADER)
          else
            total = total + size
          end
        end
      end
    end
    redis.call('HSET', key, page:sub(1, ID), before, 'others', string.format('%010d', total) .. others)
  end
end
if state == '' then
  redis.call('HDEL', key, 'state') -- first, because a user can have no right to do this
  redis.call('HSET', key, '_meta', ARGV[2])
else
  redis.call('HSET', key, '_meta', ARGV[2], 'state', state)
end
redis.call('EXPIRE', key, ARGV[4])
return result
`))

// errOtherForm is the answer of the script to a value that Set got from core, for example
// through a store of an app. The next save without the script gives it the form of the hash.
var errOtherForm = errors.New("the value in Redis has the form of a different store")

func (s *RedisSessionStore) swapPage(ctx context.Context, groupID string, base uint64, page storedPage, now time.Time) (found storedPage, result swapResult, err error) {
	keys := []string{sessionKeyPrefix + groupID}
	want := make([]byte, 0, len(metaPage)+pageIDSize+stampSize)
	want = appendPadded(append(append(want, metaPage...), page.id...), base, 16, stampSize)
	large := len(page.fields) > largeState
	args := []any{want, pageMeta(page, now.Unix()), page.fields, s.ttlSeconds()}
	if large {
		args[2] = ""
	}
	run := func(eval func(redis.Scripter) *redis.Cmd) (any, error) {
		if !large {
			return eval(s.client).Result()
		}
		var answer *redis.Cmd
		_, err := s.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			answer = eval(pipe)
			pipe.HSetNX(ctx, keys[0], stateField, page.fields)
			return nil
		})
		if err != nil {
			return nil, err
		}
		return answer.Result()
	}
	answer, err := run(func(c redis.Scripter) *redis.Cmd { return swapScript.EvalSha(ctx, c, keys, args...) })
	if err != nil && redis.HasErrorPrefix(err, "NOSCRIPT") {
		answer, err = run(func(c redis.Scripter) *redis.Cmd { return swapScript.Eval(ctx, c, keys, args...) })
	}
	if err != nil {
		return found, swapRefused, err
	}
	switch answer := answer.(type) {
	case int64:
		switch answer {
		case 1:
			return page, swapped, nil
		case 2:
			return page, swappedNew, nil
		}
	case []any:
		if name, ok := answer[0].(string); ok && len(name) == nameSize {
			found = readName(name)
			if len(answer) > 1 {
				object, _ := answer[1].(string)
				found.fields = asFields(object)
			}
			return found, swapRefused, nil
		}
	}
	return found, swapRefused, errOtherForm
}

// plain is true for some time after Redis refused a command. The store then uses only the
// commands that core used before it had scripts.
func (s *RedisSessionStore) plain() bool {
	return time.Now().UnixNano() < s.plainUntil.Load()
}

// workedPlain is called after a command gave err and the plain way worked. A server or a
// proxy can forbid scripts, and a user can have a list of permitted commands. An error in
// the script or on the network says nothing about the next one.
func (s *RedisSessionStore) workedPlain(err error) {
	var refusal redis.Error
	if s.plain() || !errors.As(err, &refusal) || strings.Contains(err.Error(), "WRONGTYPE") {
		return
	}
	// Redis 7 and Redis 6 say so when the user has no right to a command in the script.
	noRight := strings.Contains(err.Error(), "ACL failure") || strings.Contains(err.Error(), "can't run this command")
	if strings.Contains(err.Error(), "user_script") && !noRight {
		return
	}
	slog.Warn("Redis refused a command. So each save now reads and writes, and two servers that save one session at the same moment can lose a change",
		slog.String("component", "redis_session_store"),
		slog.Any("error", err))
	s.plainUntil.Store(time.Now().Add(plainPause).UnixNano())
}

// getPage returns the value of a session with the fields of the page that was used last and
// of the page own. It returns nil after an error, as Get does.
func (s *RedisSessionStore) getPage(ctx context.Context, groupID, own string) any {
	hash, err := s.getPageHash(ctx, groupID, own)
	if err != nil {
		s.warnFailedRead(groupID, err)
		return nil
	}
	if strings.HasPrefix(hash[metaField], metaPage+own) {
		delete(hash, othersField) // a load needs no other page
	}
	value := fromHash(hash)
	if value != nil {
		s.queueTTLRefresh(groupID)
	}
	return value
}

func (s *RedisSessionStore) getPageHash(ctx context.Context, groupID, own string) (hash map[string]string, err error) {
	if s.plain() {
		return s.client.HGetAll(ctx, sessionKeyPrefix+groupID).Result()
	}
	names := []string{metaField, stateField, othersField, own}
	values, err := s.client.HMGet(ctx, sessionKeyPrefix+groupID, names...).Result()
	var refusal redis.Error
	if errors.As(err, &refusal) {
		if hash, plainErr := s.client.HGetAll(ctx, sessionKeyPrefix+groupID).Result(); plainErr == nil {
			s.workedPlain(err)
			return hash, nil
		}
	}
	hash = make(map[string]string, len(names))
	for i, value := range values {
		if text, ok := value.(string); ok {
			hash[names[i]] = text
		}
	}
	return hash, err
}

// setValue writes all pages, without a look at what is there.
func (s *RedisSessionStore) setValue(ctx context.Context, groupID string, v storedValue) error {
	key := sessionKeyPrefix + groupID
	hash := []any{metaField, pageMeta(v.storedPage, v.used), stateField, v.object()}
	var others []byte
	size := 0
	v.unpack()
	for _, p := range v.others {
		size += len(p.fields)
		others = p.appendName(others)
		if p.fields == nil {
			others = append(others, noFields...)
			continue
		}
		others = appendNumber(others, int64(len(p.fields)))
		hash = append(hash, p.id, p.fields)
	}
	if others != nil {
		hash = append(hash, othersField, append(appendNumber(nil, int64(size)), others...))
	}
	return s.execWithRetry(ctx, func(pipe redis.Pipeliner) error {
		pipe.Del(ctx, key)
		pipe.HSet(ctx, key, hash...)
		pipe.Expire(ctx, key, s.ttl)
		return nil
	})
}

// fromHash returns a storedValue, or the bytes that Set got, or nil.
func fromHash(hash map[string]string) any {
	meta := hash[metaField]
	if len(meta) < len(metaPage)+nameSize || !strings.HasPrefix(meta, metaPage) {
		var old sessionMeta
		if jsonutil.API.Unmarshal([]byte(meta), &old) != nil || old.Version != schemaVersion2 || hash[stateField] == "" {
			return nil
		}
		return []byte(hash[stateField])
	}
	name, rest := meta[len(metaPage):][:nameSize], meta[len(metaPage)+nameSize:]
	v := storedValue{storedPage: readName(name)}
	v.fields = asFields(hash[stateField])
	v.used, _ = strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(rest, metaTime), "}"), 10, 64)
	others := hash[othersField]
	for others = others[min(numberSize, len(others)):]; len(others) >= headerSize; others = others[headerSize:] {
		page := readName(others[:nameSize])
		if others[nameSize:headerSize] != noFields {
			object, ok := hash[page.id]
			page.fields, page.unread = asFields(object), !ok
		}
		v.others = append(v.others, page)
	}
	return v
}

func pageMeta(page storedPage, used int64) []byte {
	b := make([]byte, 0, len(metaPage)+nameSize+len(metaTime)+numberSize+1)
	b = append(page.appendName(append(b, metaPage...)), metaTime...)
	return append(strconv.AppendInt(b, used, 10), '}')
}

func asFields(object string) []byte {
	if len(object) < 2 {
		return nil
	}
	return []byte(object)
}
