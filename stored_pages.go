package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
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

type swapResult uint8

const (
	swapped     swapResult = iota
	swappedNew             // the store did not have the page, or not its fields
	swapRefused            // a different tab changed the page, and found is what the store has
)

var (
	errChangesAllTheTime = errors.New("other tabs change the stored fields all the time")

	// errNeedsChange is for a save that swapScript does not do, see change.
	errNeedsChange = errors.New("a script cannot do this save")
)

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
// page own. A save in a store of an app needs all pages, because it writes them again.
func (h *liveHandler) getStored(ctx context.Context, groupID, own string, toChange bool) (stored any, err error) {
	switch store := h.config.SessionStore.(type) {
	case *MemorySessionStore:
		return store.getValue(groupID), nil
	case *RedisSessionStore:
		err = called("SessionStore.Get", func() error {
			stored = store.getPage(ctx, groupID, own)
			return nil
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

// sumOf finds a change that an app made in its own store without a new stamp. In a store of
// core, such a value came through Set, see renewStamps.
func (h *liveHandler) sumOf(page storedPage) uint64 {
	switch h.config.SessionStore.(type) {
	case *MemorySessionStore, *RedisSessionStore:
		return 0
	}
	return fieldPrint(page.fields)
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

// valueToSave is asValue for a value that a save writes again.
func valueToSave(stored any, groupID string) storedValue {
	v, err := asValue(stored, groupID)
	if err != nil {
		return storedValue{none: true} // no load can read it
	}
	return v
}

// valueToChange is valueToSave for a store of core.
func valueToChange(stored any, groupID string) storedValue {
	v := valueToSave(stored, groupID)
	if _, bySet := stored.([]byte); bySet {
		v.renewStamps()
	}
	return v
}

// renewStamps is for a value that came through Set: the app can have changed the fields,
// and left the stamps that the open tabs know.
func (v *storedValue) renewStamps() {
	v.stamp = newStamp(v.stamp)
	v.unpack()
	for i := range v.others {
		v.others[i].stamp = newStamp(v.others[i].stamp)
	}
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
	found, result = v.swap(base, page, now)
	s.groups[groupID], s.lastAccess[groupID] = v, now // also after a refusal, because the stamps can be new
	return found, result, nil
}

func (s *MemorySessionStore) toChange(groupID string) *storedValue {
	value := s.groups[groupID]
	if v, ok := value.(*storedValue); ok {
		return v
	}
	v := valueToChange(value, groupID)
	return &v
}

func (s *MemorySessionStore) save(ctx context.Context, groupID string, one fieldSave) (next knownFields, err error) {
	now := time.Now()
	saves := []*fieldSave{&one}
	if one.known.id != "" {
		err = swapSaves(ctx, s.swapPage, groupID, saves, now)
	} else {
		s.mu.Lock()
		defer s.mu.Unlock()
		v := s.toChange(groupID)
		v.change(saves, now)
		v.fields = bytes.Clone(v.fields) // see encodedFields
		s.groups[groupID], s.lastAccess[groupID] = v, now
	}
	if err == nil {
		one.next.saved(one.page, one.fields, now)
	}
	return one.next, err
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

	// largeMove is the size from which the script does not move or return the fields that
	// Redis has. Lua reads this size in approximately 0.25 ms, and Redis then serves nobody
	// else. The other way needs four more calls, but Redis is free between them.
	largeMove = 64 << 10

	// plainPause is how long a store sends no script after Redis refused a command.
	plainPause = time.Minute
)

// swapScript is a pageSwap. It does the same as storedValue.put. It never writes a large
// text: if ARGV[3] is empty, it only removes the old state, and an HSETNX in the same
// transaction then writes the new one. That does nothing if the script removed nothing.
//
// Answers: 1 swapped, 2 swappedNew, a page if swapRefused, and 0 for errNeedsChange.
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
	"LARGE", strconv.Itoa(largeMove),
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
    if redis.call('HSTRLEN', key, 'state') > LARGE then return 0 end
    return {page, redis.call('HGET', key, 'state')}
  else
    local others, known = redis.call('HGET', key, 'others') or '0000000000', base:sub(META + ID + 1)
    local total, at = tonumber(others:sub(1, 10)), 1
    others = others:sub(11)
    repeat
      at = others:find(id, at, true)
      local start = not at or at % HEADER == 1
      if not start then at = at + 1 end
    until start
    at = at or #others + 1
    local old, size = others:sub(at, at + NAME - 1), tonumber(others:sub(at + NAME, at + HEADER - 1))
    if size and old:sub(ID + 1, STAMP) ~= known then
      if old:sub(1, STAMP) == new:sub(1, STAMP) then return 1 end
      if size > LARGE then return 0 end
      return {old, redis.call('HGET', key, id)}
    end
    if redis.call('HSTRLEN', key, 'state') > LARGE then return 0 end
    local before = redis.call('HGET', key, 'state') or '{}'
    if size then
      redis.call('HDEL', key, id)
      total = total - size
    else
      result = 2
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
  redis.call('EXPIRE', key, ARGV[4])
end
return result
`))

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
		err := transaction(ctx, s.client, func(pipe redis.Pipeliner) error {
			answer = eval(pipe)
			pipe.HSetNX(ctx, keys[0], stateField, page.fields)
			// Not in the script: if Redis does not know it, only the HSETNX runs.
			pipe.Expire(ctx, keys[0], s.ttl)
			return nil
		})
		if err != nil {
			return nil, err
		}
		return answer.Result()
	}
	// The script can run again after a lost answer, because it then finds its own stamp.
	var answer any
	err = s.retryNoAnswer(ctx, func() (err error) {
		answer, err = run(func(c redis.Scripter) *redis.Cmd { return swapScript.EvalSha(ctx, c, keys, args...) })
		if err != nil && redis.HasErrorPrefix(err, "NOSCRIPT") {
			answer, err = run(func(c redis.Scripter) *redis.Cmd { return swapScript.Eval(ctx, c, keys, args...) })
		}
		return err
	})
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
		// Without its fields, the page needs a write of the whole hash.
		name, _ := answer[0].(string)
		object, _ := answer[len(answer)-1].(string)
		if len(answer) == 2 && len(name) == nameSize && len(object) >= 2 {
			found = readName(name)
			found.fields = []byte(object)
			return found, swapRefused, nil
		}
	}
	return found, swapRefused, errNeedsChange
}

// save writes each page with the script, all of them at the same time. The saves that the
// script cannot do go together into one change.
func (s *RedisSessionStore) save(ctx context.Context, groupID string, saves []*fieldSave, now time.Time) {
	var left []*fieldSave
	var cause error
	if s.plain() {
		left = saves
	} else {
		pages := byPage(saves)
		if len(pages) == 1 {
			s.savePage(ctx, groupID, pages[0], now)
		} else {
			var wg sync.WaitGroup
			for _, page := range pages {
				wg.Go(func() { s.savePage(ctx, groupID, page, now) })
			}
			wg.Wait()
		}
		for _, save := range saves {
			if save.err != nil && faultOf(save.err) != faultPasses {
				left, cause = append(left, save), save.err
			}
		}
	}
	if len(left) == 0 {
		return
	}
	err := called("SessionStore.Set", func() error {
		return s.change(ctx, groupID, cause, func(v *storedValue) { v.change(left, now) })
	})
	for _, save := range left {
		save.err = err
	}
}

func (s *RedisSessionStore) savePage(ctx context.Context, groupID string, saves []*fieldSave, now time.Time) {
	err := errNeedsChange // a form saves before a page has fields
	if saves[0].known.id != "" {
		err = swapSaves(ctx, s.swapPage, groupID, saves, now)
	}
	for _, save := range saves {
		save.err = err
	}
}

// byPage puts the saves of each page together.
func byPage(saves []*fieldSave) (pages [][]*fieldSave) {
	if len(saves) == 1 {
		return [][]*fieldSave{saves}
	}
	at := map[string]int{}
	for _, s := range saves {
		i, ok := at[s.known.id]
		if !ok {
			i = len(pages)
			at[s.known.id], pages = i, append(pages, nil)
		}
		pages[i] = append(pages[i], s)
	}
	return pages
}

// change writes what do makes of the stored value, if nobody writes the session in the
// meantime. It needs more calls than the script. cause is the error of the script, or nil.
//
// If Redis permits no scripts, it reads and then writes, and a change of a different server
// between the two gets lost.
func (s *RedisSessionStore) change(ctx context.Context, groupID string, cause error, do func(*storedValue)) error {
	if errors.As(cause, new(redis.Error)) && faultOf(cause) == faultOfOneSave && !strings.Contains(cause.Error(), "WRONGTYPE") {
		slog.Warn("The script for the stored fields failed, so this save needs more calls",
			slog.String("component", "redis_session_store"),
			slog.String("group_id", groupID),
			slog.Any("error", cause))
	}
	if !s.plain() && (cause == nil || faultOf(cause) != faultRefused) {
		err := s.changeWatched(ctx, groupID, do)
		if err == nil || faultOf(err) != faultRefused {
			return err
		}
		cause = err
	}
	stored, err := s.getToChange(ctx, groupID)
	if err != nil {
		return err
	}
	v := valueToChange(stored, groupID)
	do(&v)
	err = s.setValue(ctx, groupID, v)
	if err == nil && cause != nil {
		s.workedPlain(cause)
	}
	return err
}

func (s *RedisSessionStore) changeWatched(ctx context.Context, groupID string, do func(*storedValue)) (err error) {
	key := sessionKeyPrefix + groupID
	for range maxSwaps {
		var lost bool
		err = s.retryNoAnswer(ctx, func() error {
			err := s.client.Watch(ctx, func(tx *redis.Tx) error {
				stored, err := readAll(ctx, tx, key)
				if err != nil {
					return err
				}
				v := valueToChange(stored, groupID)
				do(&v)
				return transaction(ctx, tx, s.replace(ctx, key, hashOf(v)...))
			}, key)
			lost = errors.Is(err, redis.TxFailedErr)
			return err
		})
		if !lost {
			return err
		}
	}
	return errChangesAllTheTime
}

// transaction gives the error of the command that Redis refused. The error of EXEC only
// says that there was one.
func transaction(ctx context.Context, client interface {
	TxPipelined(context.Context, func(redis.Pipeliner) error) ([]redis.Cmder, error)
}, build func(redis.Pipeliner) error) error {
	cmds, err := client.TxPipelined(ctx, build)
	if err != nil && redis.HasErrorPrefix(err, "EXECABORT") {
		for _, cmd := range cmds {
			if err := cmd.Err(); err != nil && !redis.HasErrorPrefix(err, "EXECABORT") {
				return err
			}
		}
	}
	return err
}

// redisFault says what an error of a command means for the next try.
type redisFault uint8

const (
	faultPasses    redisFault = iota // the network, or a state of Redis that ends by itself
	faultOfOneSave                   // this save needs a different way, for example for a value in an old form
	faultRefused                     // Redis or a proxy does not permit the command
)

func faultOf(err error) redisFault {
	if errors.Is(err, errNeedsChange) {
		return faultOfOneSave
	}
	var answer redis.Error
	if !errors.As(err, &answer) {
		return faultPasses
	}
	text := answer.Error()
	for _, code := range []string{"LOADING ", "BUSY ", "MASTERDOWN ", "READONLY ", "CLUSTERDOWN ", "TRYAGAIN ", "OOM ", "MISCONF ", "NOREPLICAS ", "EXECABORT ", "ERR max number of clients"} {
		// Redis 6 puts the error of a command in a script into a text of its own.
		if strings.HasPrefix(text, code) || strings.Contains(text, ": -"+code) {
			return faultPasses
		}
	}
	// Redis 7 and Redis 6 say so when the user has no right to a command in the script.
	noRight := strings.Contains(text, "ACL failure") || strings.Contains(text, "can't run this command")
	if strings.Contains(text, "WRONGTYPE") || strings.Contains(text, "user_script") && !noRight {
		return faultOfOneSave
	}
	return faultRefused
}

// retryNoAnswer is retry, but an error that Redis would give again ends it.
func (s *RedisSessionStore) retryNoAnswer(ctx context.Context, do func() error) error {
	var last error
	err := s.retry(ctx, func() error {
		err := do()
		if err != nil && faultOf(err) != faultPasses {
			last = err
			return nil
		}
		return err
	})
	if last != nil {
		return last
	}
	return err
}

// plain is true for some time after Redis refused a command. The store then uses only the
// commands that core used before it had scripts.
func (s *RedisSessionStore) plain() bool {
	return time.Now().UnixNano() < s.plainUntil.Load()
}

// workedPlain is called after a command gave err and the plain way worked. A server or a
// proxy can forbid scripts, and a user can have a list of permitted commands.
func (s *RedisSessionStore) workedPlain(err error) {
	if s.plain() || faultOf(err) != faultRefused {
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
	return s.execWithRetry(ctx, s.replace(ctx, sessionKeyPrefix+groupID, hashOf(v)...))
}

// replace removes the key first, because the old hash can have more fields.
func (s *RedisSessionStore) replace(ctx context.Context, key string, hash ...any) func(redis.Pipeliner) error {
	return func(pipe redis.Pipeliner) error {
		pipe.Del(ctx, key)
		pipe.HSet(ctx, key, hash...)
		pipe.Expire(ctx, key, s.ttl)
		return nil
	}
}

// hashOf gives the fields of the hash. fromHash reads them.
func hashOf(v storedValue) []any {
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
	return hash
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
