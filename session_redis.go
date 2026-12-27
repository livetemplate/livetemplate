package livetemplate

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// The hash livetemplate:session:<session> in Redis:
//
//	_meta     {"version":"2","stamp":"<version>","page":"<page>","updated_at":<Unix time>}
//	state     the data of this page, the one that was saved last
//	v:<page>  <version><size>   of each other page
//	d:<page>  its data
//	older     the size of all d: fields
//
// v0.39.12 reads _meta and state, and writes them in place of the whole hash. So without a
// stamp in _meta, state is a value of v0.39.12. Each page that asks gets it, and the first
// one that saves takes it. In such a value, the version is a part of the SHA-1 of the data.
const (
	sessionKeyPrefix  = "livetemplate:session:"
	defaultSessionTTL = 24 * time.Hour
	defaultMaxRetries = 3
	defaultRetryDelay = 100 * time.Millisecond

	metaField   = "_meta"
	stateField  = "state"
	olderField  = "older"
	metaVersion = `{"version":"2"`
	metaStamp   = metaVersion + `,"stamp":"`
	metaPage    = `","page":`
	metaTime    = `,"updated_at":`

	// largeData is the size from which Redis gets the data beside the script. Lua reads each
	// byte of a text that it gets, and is then slower than one more command.
	largeData = 2 << 10

	// largeMove is the size from which the script does not move the data of the main page to a
	// different field. Lua reads this size in approximately 0.25 ms, and Redis then serves
	// nobody else. This page then stays the main page.
	largeMove = 64 << 10

	// refusedPause is how long a store does not send a command again that Redis refused.
	refusedPause = time.Minute
)

// RedisSessionStore implements SessionStore using Redis for distributed session management.
//
// Features:
// - Thread-safe for concurrent access
// - Connection retry with exponential backoff
// - Suitable for multi-instance deployments
//
// Redis Key Schema (v2):
//   - livetemplate:session:{session} -> Redis HASH with all pages of the session
//   - "_meta" and "state" have the page that was saved last. The other pages have
//     their own fields
//   - TTL: 24 hours (configurable)
//
// A save is one Lua script (EVALSHA), which writes only if no other tab or server changed
// the page in the meantime. If Redis refuses scripts, a save uses WATCH and a transaction. If
// Redis refuses this too, a save reads and writes, and two servers that save one session at
// the same moment can lose a change.
type RedisSessionStore struct {
	client     redis.UniversalClient
	ttl        time.Duration
	maxRetries int
	retryDelay time.Duration
	ctx        context.Context
	cancel     context.CancelFunc

	// Unix times in nanoseconds. Until then, the store does not use what Redis refused.
	noScripts, noWatch, noHMGet atomic.Int64
}

// RedisSessionStoreOption configures RedisSessionStore
type RedisSessionStoreOption func(*RedisSessionStore)

// WithSessionTTL sets the time-to-live for sessions.
// Sessions not accessed within this duration will be automatically expired by Redis.
// Default: 24 hours
func WithSessionTTL(ttl time.Duration) RedisSessionStoreOption {
	return func(s *RedisSessionStore) {
		s.ttl = ttl
	}
}

// WithMaxRetries sets the maximum number of retry attempts for Redis operations.
// Default: 3
func WithMaxRetries(maxRetries int) RedisSessionStoreOption {
	return func(s *RedisSessionStore) {
		s.maxRetries = maxRetries
	}
}

// WithRetryDelay sets the base delay between retry attempts.
// Actual delay uses exponential backoff: delay * 2^attempt
// Default: 100ms
func WithRetryDelay(delay time.Duration) RedisSessionStoreOption {
	return func(s *RedisSessionStore) {
		s.retryDelay = delay
	}
}

// NewRedisSessionStore creates a new Redis-backed session store.
//
// The client parameter can be:
//   - redis.Client for single-node Redis
//   - redis.ClusterClient for Redis Cluster
//   - redis.Ring for Redis Ring (sharding)
//   - redis.FailoverClient for Redis Sentinel
//
// Example:
//
//	client := redis.NewClient(&redis.Options{
//	    Addr: "localhost:6379",
//	})
//	store := livetemplate.NewRedisSessionStore(client,
//	    livetemplate.WithSessionTTL(24*time.Hour),
//	)
func NewRedisSessionStore(client redis.UniversalClient, opts ...RedisSessionStoreOption) *RedisSessionStore {
	ctx, cancel := context.WithCancel(context.Background())
	s := &RedisSessionStore{
		client:     client,
		ttl:        defaultSessionTTL,
		maxRetries: defaultMaxRetries,
		retryDelay: defaultRetryDelay,
		ctx:        ctx,
		cancel:     cancel,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// swapScript writes a page if Redis still has its old version. The usual way stands first:
// the page is the one that was saved last, and nobody changed it.
//
// It never writes large data. If ARGV[2] is empty, it only removes the old state, and an
// HSETNX in the same transaction then writes the new one. If the script refuses, there must be
// a state after it, so that the HSETNX does nothing.
//
// Answers: 1 saved, 0 refused, 3 send it again with the data. It gives 1 again if the answer
// got lost and the client sends it again.
//
// ARGV: the new _meta, the data, the TTL, the start of _meta with the old version, the name
// of the page as JSON, the old and the new version.
var swapScript = redis.NewScript(strings.NewReplacer(
	"OLD_FORM", strconv.Itoa(len(metaVersion)),
	"HEAD", strconv.Itoa(len(metaStamp)),
	"NAME", strconv.Itoa(len(metaStamp)+versionSize+len(metaPage)),
	"TAIL", strconv.Itoa(len(metaTime)+numberSize+len("}")),
	"MOVE", strconv.Itoa(largeMove),
	"SPACE", strconv.Itoa(maxOlderFields),
	"PAGES", strconv.Itoa(maxStoredPages),
).Replace(`
local key, meta, data = KEYS[1], ARGV[1], ARGV[2]
local now = redis.call('HGET', key, '_meta') or ''
local function write()
  if data == '' then
    redis.call('HDEL', key, 'state') -- first, because a user can have no right to do this
    redis.call('HSET', key, '_meta', meta)
  else
    redis.call('HSET', key, '_meta', meta, 'state', data)
  end
  redis.call('EXPIRE', key, ARGV[3])
  return 1
end
if now:sub(1, #ARGV[4]) == ARGV[4] then return write() end

local page, old, new = ARGV[5], ARGV[6], ARGV[7]
local none = '0000000000000000'
if now:sub(1, HEAD) ~= meta:sub(1, HEAD) then
  local state, version = redis.call('HGET', key, 'state') or '', none
  if state ~= '' and now:sub(1, OLD_FORM) == meta:sub(1, OLD_FORM) then
    version = '000000' .. redis.sha1hex(state):sub(1, 10)
  end
  if version ~= old then
    if version == none then
      redis.call('DEL', key)
      if data == '' then
        redis.call('HSET', key, 'state', '')
        redis.call('EXPIRE', key, 1)
      end
    end
    return 0
  end
  redis.call('DEL', key)
  return write()
end

local last, version = now:sub(NAME + 1, -TAIL - 1), now:sub(HEAD + 1, HEAD + 16)
if last == page then return version == new and 1 or 0 end
local before = redis.call('HGET', key, 'v:' .. page) or none
if before:sub(1, 16) ~= old then return before:sub(1, 16) == new and 1 or 0 end

local size = redis.call('HSTRLEN', key, 'state')
local moves = size <= MOVE
if not moves then
  if data == '' then return 3 end
  last, version, size = page, new, #data
end
redis.call('HSET', key, 'v:' .. last, version .. string.format('%010d', size), 'd:' .. last, moves and redis.call('HGET', key, 'state') or data)
if moves and before ~= none then redis.call('HDEL', key, 'v:' .. page, 'd:' .. page) end
local older = redis.call('HINCRBY', key, 'older', size - (tonumber(before:sub(17)) or 0))
if older > SPACE or redis.call('HLEN', key) > 3 + 2 * (PAGES - 1) then
  local names, others = {}, {}
  for _, name in ipairs(redis.call('HKEYS', key)) do
    if name:sub(1, 2) == 'v:' then names[#names + 1] = name end
  end
  for i, value in ipairs(redis.call('HMGET', key, unpack(names))) do others[i] = value .. names[i] end
  table.sort(others)
  local count = #others
  for _, other in ipairs(others) do
    if count < PAGES and older <= SPACE then break end
    redis.call('HDEL', key, other:sub(27), 'd:' .. other:sub(29))
    older, count = older - tonumber(other:sub(17, 26)), count - 1
  end
  redis.call('HSET', key, 'older', older)
end
if moves then return write() end
redis.call('EXPIRE', key, ARGV[3])
return 1
`))

// quotedPage is the name of a page as JSON.
func quotedPage(page string) string {
	if isBase64URL(page) {
		return `"` + page + `"`
	}
	quoted, _ := json.Marshal(page) // a string always encodes
	return string(quoted)
}

func hexVersion(version int64) string {
	return string(appendPadded(make([]byte, 0, versionSize), uint64(version), 16, versionSize))
}

func metaOf(version, quoted string, now time.Time) string {
	return metaStamp + version + metaPage + quoted + metaTime + strconv.FormatInt(now.Unix(), 10) + "}"
}

// Get returns the record of a page.
func (s *RedisSessionStore) Get(ctx context.Context, session, page string) (data []byte, version int64, err error) {
	name := quotedPage(page)
	hash, err := s.read(ctx, session, metaField, stateField, "v:"+name, "d:"+name)
	if err != nil {
		return nil, 0, err
	}
	text, stamp, _ := hash.find(name)
	if version, _ = strconv.ParseInt(stamp, 16, 64); version == 0 {
		return nil, 0, nil
	}
	return []byte(text), version, nil
}

// lastPage returns the page that was saved last, or "".
func (s *RedisSessionStore) lastPage(ctx context.Context, session string) string {
	hash, err := s.read(ctx, session, metaField)
	if err != nil {
		return ""
	}
	page, _, ok := hash.main()
	if !ok || json.Unmarshal([]byte(page), &page) != nil {
		return ""
	}
	return page
}

// read reads some fields of a session, or all if Redis refuses this. A key in the oldest form
// of core is no hash, and counts as no session.
func (s *RedisSessionStore) read(ctx context.Context, session string, names ...string) (hash redisHash, err error) {
	key := sessionKeyPrefix + session
	if refusedNow(&s.noHMGet) {
		return readHash(ctx, s.client, key)
	}
	values, err := s.client.HMGet(ctx, key, names...).Result()
	if err != nil {
		if hash, plainErr := readHash(ctx, s.client, key); faultOf(err) != faultPasses && plainErr == nil {
			refuse(&s.noHMGet, err)
			return hash, nil
		}
		return nil, err
	}
	hash = make(redisHash, len(names))
	for i, value := range values {
		if text, ok := value.(string); ok {
			hash[names[i]] = text
		}
	}
	return hash, nil
}

func readHash(ctx context.Context, client redis.Cmdable, key string) (redisHash, error) {
	hash, err := client.HGetAll(ctx, key).Result()
	if err != nil && redis.HasErrorPrefix(err, "WRONGTYPE") {
		return redisHash{}, nil
	}
	return hash, err
}

// Set writes the record of a page if Redis still has the version old. It tries again after an
// error that can end by itself.
func (s *RedisSessionStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (saved bool, err error) {
	var cause error
	if !refusedNow(&s.noScripts) {
		if saved, cause = s.setByScript(ctx, session, page, data, old, new); cause == nil || faultOf(cause) == faultPasses {
			return saved, cause
		}
	}
	key := sessionKeyPrefix + session
	if !refusedNow(&s.noWatch) {
		err := s.retry(ctx, func() error {
			return s.client.Watch(ctx, func(tx *redis.Tx) (err error) {
				saved, err = s.setByHand(ctx, tx, key, page, data, old, new)
				return err
			}, key)
		})
		if err == nil || faultOf(err) == faultPasses {
			if err == nil && cause != nil {
				refuse(&s.noScripts, cause)
			}
			return saved, err
		}
		cause = errors.Join(cause, err)
	}
	err = s.retry(ctx, func() (err error) {
		saved, err = s.setByHand(ctx, s.client, key, page, data, old, new)
		return err
	})
	if err == nil && cause != nil {
		refuse(&s.noScripts, cause)
		refuse(&s.noWatch, cause)
	}
	return saved, err
}

func (s *RedisSessionStore) setByScript(ctx context.Context, session, page string, data []byte, old, new int64) (saved bool, err error) {
	keys, name := []string{sessionKeyPrefix + session}, quotedPage(page)
	oldText, newText := hexVersion(old), hexVersion(new)
	args := []any{metaOf(newText, name, time.Now()), data, s.ttlSeconds(), metaStamp + oldText + metaPage + name + ",", name, oldText, newText}
	large := len(data) > largeData
	if large {
		args[1] = ""
	}
	run := func(eval func(redis.Scripter) *redis.Cmd) (int64, error) {
		if !large {
			return eval(s.client).Int64()
		}
		var answer *redis.Cmd
		err := transaction(ctx, s.client, func(pipe redis.Pipeliner) error {
			answer = eval(pipe)
			pipe.HSetNX(ctx, keys[0], stateField, data)
			if old == 0 { // if Redis does not know the script, HSETNX makes a new key
				pipe.Expire(ctx, keys[0], s.ttl)
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
		return answer.Int64()
	}
	var answer int64
	send := func() (err error) {
		answer, err = run(func(c redis.Scripter) *redis.Cmd { return swapScript.EvalSha(ctx, c, keys, args...) })
		if err != nil && redis.HasErrorPrefix(err, "NOSCRIPT") {
			answer, err = run(func(c redis.Scripter) *redis.Cmd { return swapScript.Eval(ctx, c, keys, args...) })
		}
		return err
	}
	if err = s.retry(ctx, send); err == nil && answer == 3 {
		args[1], large = data, false
		err = s.retry(ctx, send)
	}
	return answer == 1, err
}

// setByHand does what the script does. If client is a transaction of WATCH, nobody can write
// the session in the meantime.
func (s *RedisSessionStore) setByHand(ctx context.Context, client interface {
	redis.Cmdable
	pipeliner
}, key, page string, data []byte, old, new int64) (saved bool, err error) {
	hash, err := readHash(ctx, client, key)
	if err != nil {
		return false, err
	}
	if saved = hash.set(quotedPage(page), string(data), hexVersion(old), hexVersion(new), time.Now()); !saved {
		return false, nil
	}
	return true, transaction(ctx, client, func(pipe redis.Pipeliner) error {
		pipe.Del(ctx, key)
		pipe.HSet(ctx, key, map[string]string(hash))
		pipe.Expire(ctx, key, s.ttl)
		return nil
	})
}

// redisHash is the hash of a session, or a part of it.
type redisHash map[string]string

// main returns the name and the version of the page in state. ok is false for a value of
// v0.39.12.
func (h redisHash) main() (page, version string, ok bool) {
	rest, ok := strings.CutPrefix(h[metaField], metaStamp)
	if !ok || len(rest) < versionSize+len(metaPage)+len(metaTime)+numberSize+1 {
		return "", "", false
	}
	return rest[versionSize+len(metaPage) : len(rest)-len(metaTime)-numberSize-1], rest[:versionSize], true
}

func (h redisHash) find(page string) (data, version string, isMain bool) {
	main, version, ok := h.main()
	switch {
	case ok && main == page:
		return h[stateField], version, true
	case ok:
		if other := h["v:"+page]; len(other) == versionSize+numberSize {
			return h["d:"+page], other[:versionSize], false
		}
	case h[stateField] != "" && strings.HasPrefix(h[metaField], metaVersion):
		sum := sha1.Sum([]byte(h[stateField]))
		return h[stateField], fmt.Sprintf("000000%x", sum[:5]), true
	}
	return "", hexVersion(0), false
}

// set does the same as swapScript.
func (h redisHash) set(page, data, old, new string, now time.Time) (saved bool) {
	_, version, isMain := h.find(page)
	if version != old {
		return version == new
	}
	main, mainVersion, ok := h.main()
	if !ok {
		clear(h)
	}
	if ok && !isMain {
		other, otherData := main, h[stateField]
		moves := len(otherData) <= largeMove
		if !moves {
			other, otherData, mainVersion = page, data, new
		}
		older, _ := strconv.Atoi(h[olderField])
		older += len(otherData) - len(h["d:"+page])
		if moves {
			delete(h, "v:"+page)
			delete(h, "d:"+page)
		}
		h["v:"+other], h["d:"+other] = mainVersion+fmt.Sprintf("%010d", len(otherData)), otherData
		h.limit(older)
		if !moves {
			return true
		}
	}
	h[metaField], h[stateField] = metaOf(new, page, now), data
	return true
}

// limit removes the pages that nobody changed for the longest time.
func (h redisHash) limit(older int) {
	var others []string // <version><size><name>
	for name, value := range h {
		if page, ok := strings.CutPrefix(name, "v:"); ok {
			others = append(others, value+page)
		}
	}
	slices.Sort(others)
	for len(others) >= maxStoredPages || older > maxOlderFields {
		page := others[0][versionSize+numberSize:]
		older -= len(h["d:"+page])
		delete(h, "v:"+page)
		delete(h, "d:"+page)
		others = others[1:]
	}
	h[olderField] = strconv.Itoa(older)
}

// Delete removes the records of all pages of a session.
func (s *RedisSessionStore) Delete(ctx context.Context, session string) error {
	return s.retry(ctx, func() error { return s.client.Del(ctx, sessionKeyPrefix+session).Err() })
}

// List returns the sessions of the users.
func (s *RedisSessionStore) List(ctx context.Context) ([]string, error) {
	names := make([]string, 0)
	iter := s.client.Scan(ctx, 0, sessionKeyPrefix+"*", 0).Iterator()
	for iter.Next(ctx) {
		if name := strings.TrimPrefix(iter.Val(), sessionKeyPrefix); !strings.HasPrefix(name, ownSessions) {
			names = append(names, name)
		}
	}
	return names, iter.Err()
}

type pipeliner interface {
	TxPipelined(context.Context, func(redis.Pipeliner) error) ([]redis.Cmder, error)
}

// transaction gives the error of the command that Redis refused. The error of EXEC only
// says that there was one.
func transaction(ctx context.Context, client pipeliner, build func(redis.Pipeliner) error) error {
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
	faultOfOneSave                   // this save needs a different way, for example for a key in the oldest form
	faultRefused                     // Redis or a proxy does not permit the command
)

func faultOf(err error) redisFault {
	var answer redis.Error
	if !errors.As(err, &answer) || errors.Is(err, redis.TxFailedErr) {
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

func refusedNow(until *atomic.Int64) bool { return time.Now().UnixNano() < until.Load() }

// refuse is called after a different way worked. A server or a proxy can forbid a command,
// and a user can have a list of permitted commands.
func refuse(until *atomic.Int64, cause error) {
	if refusedNow(until) || strings.Contains(cause.Error(), "WRONGTYPE") {
		return
	}
	if faultOf(cause) == faultRefused {
		until.Store(time.Now().Add(refusedPause).UnixNano())
	}
	slog.Warn("Redis refused a command, so the stored fields need more calls. If Redis refuses scripts and WATCH, two servers that save one session at the same moment can lose a change",
		slog.String("component", "redis_session_store"),
		slog.Any("error", cause))
}

// ttlSeconds is the TTL as go-redis gives it to EXPIRE.
func (s *RedisSessionStore) ttlSeconds() int64 {
	if s.ttl > 0 && s.ttl < time.Second {
		return 1
	}
	return int64(s.ttl / time.Second)
}

// retry calls do until it works, with exponential backoff. An error that Redis would give
// again ends it. If a different server wrote the session after WATCH, it tries again at once.
func (s *RedisSessionStore) retry(ctx context.Context, do func() error) error {
	for attempt, others := 0, 0; ; {
		err := ctx.Err()
		if err == nil {
			err = do()
		}
		switch {
		case err == nil || ctx.Err() != nil || faultOf(err) != faultPasses:
			return err
		case errors.Is(err, redis.TxFailedErr) && others < maxSwaps:
			others++
			continue
		case attempt >= s.maxRetries:
			return fmt.Errorf("redis failed after %d retries: %w", s.maxRetries, err)
		}
		timer := time.NewTimer(time.Duration(float64(s.retryDelay) * math.Pow(2, float64(attempt))))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		attempt++
	}
}

// Ping checks if the Redis connection is healthy.
// Used for health check integration.
func (s *RedisSessionStore) Ping() error {
	return s.PingContext(s.ctx)
}

// PingContext pings the Redis server with the given context.
// The context can be used to set timeouts or cancel the operation early.
func (s *RedisSessionStore) PingContext(ctx context.Context) error {
	pingCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	defer cancel()

	return s.client.Ping(pingCtx).Err()
}

// Close closes the Redis client connection.
// Should be called when shutting down the application.
func (s *RedisSessionStore) Close() error {
	s.cancel()
	return s.client.Close()
}
