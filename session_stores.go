package livetemplate

import (
	"bytes"
	"context"
	"encoding/gob"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/redis/go-redis/v9"
)

// SessionStore manages session groups, where each group contains Stores shared across connections.
//
// A session group is the fundamental isolation boundary: all connections with the same groupID
// share the same Stores instance. Different groupIDs have completely isolated state.
//
// For anonymous users: groupID is typically a browser-based identifier (all tabs share state).
// For authenticated users: groupID is typically the userID (each user has isolated state).
//
// Thread-safety: All implementations must be safe for concurrent access from multiple goroutines.
// Selective persistence ([]byte contract): when the framework persists
// lvt:"persist" fields, it always passes []byte (JSON) to Set and requires
// Get to return that same []byte (or nil) unchanged. A custom implementation
// that transforms the value on the round-trip (e.g. unmarshals it into a map)
// will cause persist fields to silently fall back to fresh state on every
// request — no error, just a warning log. Both built-in stores honor this:
// MemorySessionStore returns the value as-is, and RedisSessionStore returns
// the stored JSON as []byte. Values other than []byte (e.g. the struct passed
// by SessionStoreHealthChecker) are accepted but are outside the persistence
// contract.
//
// The value of a session has the persist fields of each path that the session used, as one
// JSON object. The fields of the path that was used last are at the top. An app can also Set
// an object with only the names of its fields: the first path that reads it takes them.
//
// An action that changes a persist field calls Get and then Set, because Set cannot say that
// a different tab changed the value in the meantime. The two stores of this package do both
// in one call. Core uses this way only for a MemorySessionStore or a RedisSessionStore
// itself, and calls Get and Set of a type that contains one. An action that changes no
// persist field calls Set at most each 30 seconds, so a store can remove a session that got no Set
// for some minutes. Delete removes the fields of all paths. A tab that is still open stores
// the fields of its own path again.
//
// Get cannot return an error. If it returns nil because the store does not answer for a
// moment, the next save of a changed field takes the store for empty, and the other paths
// lose their fields. So try the read again in Get. RedisSessionStore does this for a save.
//
// The value can have the fields of the two paths that were used last and 64 KB more. If Set
// returns an error two times and Get still gives the old value, core tries it with the fields
// of the last path only. It does not do so after a timeout, which is an error with a method
// Timeout that returns true. Core makes one save of a session group at a time, and it takes
// the saves that wait with it. If a call takes more than 5 seconds, the next save starts
// beside it.
//
// A handler with a Direct upload also keeps a []byte value for each file, and one for
// each session that uploads. Their groupID begins with "lvt-direct-uploads:". They are
// no sessions, so a List of your own store can leave them out.
type SessionStore interface {
	// Get retrieves the state for a session group.
	// Returns nil if the group doesn't exist.
	// The context can be used for cancellation, timeouts, and tracing.
	// For selective persistence, must return the []byte passed to Set unchanged.
	Get(ctx context.Context, groupID string) interface{}

	// Set stores state for a session group.
	// Creates a new group if it doesn't exist, updates if it does.
	// The context can be used for cancellation, timeouts, and tracing.
	// For selective persistence, the framework always passes []byte (JSON).
	// Return an error when the state was not stored: the framework logs it and
	// does not tell the session's other tabs to read the store.
	Set(ctx context.Context, groupID string, state interface{}) error

	// Delete removes a session group and all its state.
	// The context can be used for cancellation, timeouts, and tracing.
	Delete(ctx context.Context, groupID string)

	// List returns all active session group IDs.
	// Used for peer-fan-out and cleanup operations.
	// The context can be used for cancellation, timeouts, and tracing.
	List(ctx context.Context) []string
}

// ========================================
// In-Memory Session Store
// ========================================

// MemorySessionStore is an in-memory session store with automatic cleanup.
//
// Features:
// - Thread-safe for concurrent access
// - Tracks last access time for each group
// - Automatic cleanup of inactive groups (configurable TTL)
// - Suitable for single-instance deployments
//
// For multi-instance deployments, use a persistent SessionStore (e.g., Redis).
type MemorySessionStore struct {
	groups          map[string]interface{} // groupID → state
	lastAccess      map[string]time.Time   // groupID → last access timestamp
	mu              sync.RWMutex           // Protects groups and lastAccess
	cleanupTTL      time.Duration          // Time to live for inactive groups
	cleanupInterval time.Duration          // How often to run cleanup (default: 1 hour)
	stopCh          chan struct{}          // Signal to stop cleanup goroutine
	ctx             context.Context        // Context for cleanup goroutine
	cancel          context.CancelFunc     // Cancel function for cleanup
}

// SessionStoreOption configures MemorySessionStore
type SessionStoreOption func(*MemorySessionStore)

// WithCleanupTTL sets the time-to-live for inactive session groups.
// Groups not accessed within this duration will be automatically cleaned up.
// Default: 24 hours
func WithCleanupTTL(ttl time.Duration) SessionStoreOption {
	return func(s *MemorySessionStore) {
		s.cleanupTTL = ttl
	}
}

// WithCleanupInterval sets how often the cleanup process runs.
// Lower intervals = more frequent cleanup but more CPU usage.
// Higher intervals = less frequent cleanup but potentially more memory usage.
// Default: 1 hour
func WithCleanupInterval(interval time.Duration) SessionStoreOption {
	return func(s *MemorySessionStore) {
		s.cleanupInterval = interval
	}
}

// NewMemorySessionStore creates a new in-memory session store with automatic cleanup.
//
// Default configuration:
// - Cleanup TTL: 24 hours
// - Cleanup interval: 1 hour
//
// The cleanup goroutine runs in the background and removes session groups that
// haven't been accessed within the TTL period. This prevents memory leaks from
// abandoned sessions.
//
// Call Close() to stop the cleanup goroutine when shutting down.
func NewMemorySessionStore(opts ...SessionStoreOption) *MemorySessionStore {
	ctx, cancel := context.WithCancel(context.Background())

	s := &MemorySessionStore{
		groups:          make(map[string]interface{}),
		lastAccess:      make(map[string]time.Time),
		cleanupTTL:      24 * time.Hour, // Default: 24 hours
		cleanupInterval: 1 * time.Hour,  // Default: 1 hour
		stopCh:          make(chan struct{}),
		ctx:             ctx,
		cancel:          cancel,
	}

	// Apply options
	for _, opt := range opts {
		opt(s)
	}

	// Start cleanup goroutine
	go s.cleanupLoop()

	return s
}

// Get retrieves the state for a session group.
// Updates the last access time for the group.
// The context parameter is accepted for interface compliance but not used for in-memory operations.
func (s *MemorySessionStore) Get(ctx context.Context, groupID string) interface{} {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := s.groups[groupID]
	if state != nil {
		s.lastAccess[groupID] = time.Now()
	}
	if v, ok := state.(*storedValue); ok {
		return v.bytes()
	}
	return state
}

// Set stores state for a session group.
// Updates the last access time for the group.
// The context parameter is accepted for interface compliance but not used for in-memory operations.
func (s *MemorySessionStore) Set(ctx context.Context, groupID string, state interface{}) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.groups[groupID] = state
	s.lastAccess[groupID] = time.Now()
	return nil
}

// Delete removes a session group and all its state.
// The context parameter is accepted for interface compliance but not used for in-memory operations.
func (s *MemorySessionStore) Delete(ctx context.Context, groupID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.groups, groupID)
	delete(s.lastAccess, groupID)
}

// List returns all active session group IDs.
// The context parameter is accepted for interface compliance but not used for in-memory operations.
func (s *MemorySessionStore) List(ctx context.Context) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	groupIDs := make([]string, 0, len(s.groups))
	for groupID := range s.groups {
		if !strings.HasPrefix(groupID, directPrefix) {
			groupIDs = append(groupIDs, groupID)
		}
	}
	return groupIDs
}

// Close stops the cleanup goroutine.
// Should be called when shutting down the application.
func (s *MemorySessionStore) Close() {
	s.cancel()
	<-s.stopCh
}

// cleanupLoop runs in the background and removes inactive session groups.
func (s *MemorySessionStore) cleanupLoop() {
	defer close(s.stopCh)

	ticker := time.NewTicker(s.cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.cleanup()
		}
	}
}

// cleanup removes session groups that haven't been accessed within the TTL period.
func (s *MemorySessionStore) cleanup() {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	for groupID, lastAccess := range s.lastAccess {
		if now.Sub(lastAccess) > s.cleanupTTL {
			delete(s.groups, groupID)
			delete(s.lastAccess, groupID)
		}
	}
}

// ========================================
// Redis Session Store
// ========================================

// Redis key schema (v2 - Hash-based):
// livetemplate:session:{groupID} -> Redis HASH
//   - "_meta" field: JSON {"version":"2","updated_at":timestamp}
//   - "state" field: the JSON that Set got
// TTL: Configurable (default: 24 hours)
//
// The persist fields of a page need more fields of the hash, see stored_pages.go.
//
// Migration: Legacy v1 keys (Gob-encoded blob of entire Stores map) are automatically
// detected and migrated to v2 format on read. The legacy key is deleted after migration.

const (
	sessionKeyPrefix       = "livetemplate:session:"
	sessionAccessKeySuffix = ":access" // Legacy v1, kept for cleanup
	defaultSessionTTL      = 24 * time.Hour
	defaultMaxRetries      = 3
	defaultRetryDelay      = 100 * time.Millisecond

	// Hash field names for v2 schema
	metaField      = "_meta"
	stateField     = "state"
	schemaVersion2 = "2"
)

// sessionMeta holds metadata for a session stored in the Redis hash.
type sessionMeta struct {
	Version   string `json:"version"`
	UpdatedAt int64  `json:"updated_at"`
}

// RedisSessionStore implements SessionStore using Redis for distributed session management.
//
// Features:
// - Thread-safe for concurrent access
// - Automatic TTL refresh on access
// - Connection retry with exponential backoff
// - Hash-based storage with JSON serialization (v2 schema)
// - Automatic migration from legacy Gob-encoded blob format (v1)
// - Suitable for multi-instance deployments
//
// Redis Key Schema (v2):
//   - livetemplate:session:{groupID} -> Redis HASH
//   - "_meta" field: JSON metadata (version, updated_at)
//   - "state" field: the JSON that Set got, or the persist fields of the page that was
//     used last. The other pages have their own fields
//   - TTL: 24 hours (configurable)
//
// A save of persist fields is one Lua script (EVALSHA), which writes only if no other tab
// or server changed the page in the meantime. For large pages, it can need WATCH and a
// transaction. If Redis refuses one of them, a save reads and writes, and two servers
// that save one session at the same moment can lose a change.
type RedisSessionStore struct {
	client       redis.UniversalClient
	ttl          time.Duration
	maxRetries   int
	retryDelay   time.Duration
	ctx          context.Context
	cancel       context.CancelFunc
	refreshChan  chan string    // Channel for TTL refresh requests
	refreshCache sync.Map       // Debounce map to avoid duplicate refreshes
	wg           sync.WaitGroup // Wait group for worker goroutine

	plainUntil atomic.Int64 // Unix time in nanoseconds, see workedPlain
}

// RedisSessionStoreOption configures RedisSessionStore
type RedisSessionStoreOption func(*RedisSessionStore)

// WithSessionTTL sets the time-to-live for session groups.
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
		client:      client,
		ttl:         defaultSessionTTL,
		maxRetries:  defaultMaxRetries,
		retryDelay:  defaultRetryDelay,
		ctx:         ctx,
		cancel:      cancel,
		refreshChan: make(chan string, 1000), // Buffered channel for async refresh
	}

	// Apply options
	for _, opt := range opts {
		opt(s)
	}

	// Start background worker for TTL refresh operations
	s.wg.Add(1)
	go s.refreshWorker()

	return s
}

// Get retrieves the state for a session group.
// Returns nil if the group doesn't exist or if deserialization fails.
// Automatically refreshes the TTL on successful access.
// The context is used for Redis operations and can timeout/cancel requests.
//
// Note: RedisSessionStore now stores state as JSON-encoded data.
func (s *RedisSessionStore) Get(ctx context.Context, groupID string) interface{} {
	key := sessionKeyPrefix + groupID

	// First, try to get as a hash (v2 schema)
	hashData, err := s.client.HGetAll(ctx, key).Result()
	if err != nil && err != redis.Nil {
		s.warnFailedRead(groupID, err)
		return nil
	}

	if value := fromHash(hashData); value != nil {
		s.queueTTLRefresh(groupID)
		if v, ok := value.(storedValue); ok {
			return v.bytes()
		}
		return value
	}

	// No v2 data found - check for legacy v1 blob
	// This happens when HGETALL returns empty (key doesn't exist as hash)
	// or when the key exists but isn't a hash (legacy string format)
	if len(hashData) == 0 {
		// Try legacy blob format
		data, err := s.getWithRetry(ctx, key)
		if err != nil || len(data) == 0 {
			return nil
		}

		// Legacy v1 format found - this is incompatible with Controller+State pattern.
		// Delete the old session so it will be recreated with Mount().
		// Note: In pre-1.0 library, breaking changes are expected.
		_, err = s.deserializeLegacyStores(data)
		if err != nil {
			slog.Warn("Found legacy v1 session but failed to decode",
				slog.String("component", "redis_session_store"),
				slog.String("group_id", groupID),
				slog.Any("error", err))
		} else {
			slog.Info("Found legacy v1 session, deleting (incompatible with Controller+State)",
				slog.String("component", "redis_session_store"),
				slog.String("group_id", groupID))
		}
		s.Delete(ctx, groupID)
		return nil
	}

	// Empty hash or corrupted data
	return nil
}

func (s *RedisSessionStore) warnFailedRead(groupID string, err error) {
	slog.Warn("Redis read failed, treating the session as empty",
		slog.String("component", "redis_session_store"),
		slog.String("operation", "Get"),
		slog.String("group_id", groupID),
		slog.Any("error", err))
}

// getToChange gives all pages to a caller that writes the value again, see fromHash. It
// tries again after an error, as Set does, and returns the error, because the caller would
// remove what it could not read.
func (s *RedisSessionStore) getToChange(ctx context.Context, groupID string) (value any, err error) {
	err = s.retry(ctx, func() (err error) {
		value, err = readAll(ctx, s.client, sessionKeyPrefix+groupID)
		return err
	})
	return value, err
}

func readAll(ctx context.Context, client redis.Cmdable, key string) (any, error) {
	hash, err := client.HGetAll(ctx, key).Result()
	if err != nil && strings.HasPrefix(err.Error(), "WRONGTYPE") {
		return nil, nil // the legacy v1 format, which a write replaces
	}
	return fromHash(hash), err
}

// queueTTLRefresh queues an asynchronous TTL refresh for the given group.
func (s *RedisSessionStore) queueTTLRefresh(groupID string) {
	select {
	case s.refreshChan <- groupID:
		// Queued successfully
	default:
		// Channel full - skip refresh (better than spawning goroutine)
	}
}

// Set stores state for a session group.
// For the Controller+State pattern, this stores the state as JSON.
// The context is used for Redis operations and can timeout/cancel requests.
func (s *RedisSessionStore) Set(ctx context.Context, groupID string, state interface{}) error {
	key := sessionKeyPrefix + groupID

	// Handle nil state by deleting the session
	if state == nil {
		s.Delete(ctx, groupID)
		return nil
	}

	// State can be raw JSON bytes or a struct. Selective persistence
	// (setValue in stored_save.go) always passes []byte and takes the first
	// branch. The jsonutil.API.Marshal branch is NOT dead: SessionStoreHealthChecker.Check
	// passes a *healthCheckState struct, and custom callers may pass arbitrary
	// values, so both paths must be supported.
	var stateJSON []byte
	var err error
	if raw, ok := state.([]byte); ok {
		stateJSON = raw
	} else {
		stateJSON, err = jsonutil.API.Marshal(state)
		if err != nil {
			return fmt.Errorf("failed to marshal state: %w", err)
		}
	}

	meta := sessionMeta{
		Version:   schemaVersion2,
		UpdatedAt: time.Now().Unix(),
	}
	metaJSON, err := jsonutil.API.Marshal(meta)
	if err != nil {
		return fmt.Errorf("failed to marshal session metadata: %w", err)
	}
	return s.execWithRetry(ctx, s.replace(ctx, key, metaField, metaJSON, stateField, stateJSON))
}

// Delete removes a session group and all its state.
// The context is used for Redis operations and can timeout/cancel requests.
func (s *RedisSessionStore) Delete(ctx context.Context, groupID string) {
	key := sessionKeyPrefix + groupID
	accessKey := key + sessionAccessKeySuffix

	// Delete both keys
	pipe := s.client.Pipeline()
	pipe.Del(ctx, key)
	pipe.Del(ctx, accessKey)

	// Execute pipeline (ignore errors on delete)
	_, _ = pipe.Exec(ctx)
}

// List returns all active session group IDs.
// Used for peer-fan-out and cleanup operations.
// The context is used for Redis operations and can timeout/cancel requests.
func (s *RedisSessionStore) List(ctx context.Context) []string {
	pattern := sessionKeyPrefix + "*"

	// Scan for all session keys
	keys := make([]string, 0)
	iter := s.client.Scan(ctx, 0, pattern, 0).Iterator()
	for iter.Next(ctx) {
		key := iter.Val()
		// Skip access keys
		if len(key) > len(sessionAccessKeySuffix) &&
			key[len(key)-len(sessionAccessKeySuffix):] == sessionAccessKeySuffix {
			continue
		}
		// Extract groupID from key
		groupID := key[len(sessionKeyPrefix):]
		if strings.HasPrefix(groupID, directPrefix) {
			continue
		}
		keys = append(keys, groupID)
	}

	if err := iter.Err(); err != nil {
		// Return empty list on error
		return []string{}
	}

	return keys
}

// deserializeLegacyStores converts gob-encoded bytes from Redis back to a map.
// This is used for v1 → v2 migration only (legacy format support).
//
// Note: In Controller+State pattern, this legacy format is incompatible with the new
// state type. Legacy sessions will be deleted and recreated as new sessions.
func (s *RedisSessionStore) deserializeLegacyStores(data []byte) (map[string]interface{}, error) {
	if len(data) == 0 {
		return nil, nil
	}

	buf := bytes.NewBuffer(data)
	dec := gob.NewDecoder(buf)

	var stores map[string]interface{}
	if err := dec.Decode(&stores); err != nil {
		return nil, fmt.Errorf("failed to gob-decode legacy stores: %w", err)
	}

	return stores, nil
}

// refreshTTL extends the TTL for a session group on access.
// This prevents active sessions from expiring.
func (s *RedisSessionStore) refreshTTL(groupID string) {
	key := sessionKeyPrefix + groupID

	ctx := context.Background()

	// Just extend the TTL on the hash key (v2 schema doesn't use separate access key)
	s.client.Expire(ctx, key, s.ttl)
}

// ttlSeconds is the TTL as go-redis gives it to EXPIRE.
func (s *RedisSessionStore) ttlSeconds() int64 {
	if s.ttl > 0 && s.ttl < time.Second {
		return 1
	}
	return int64(s.ttl / time.Second)
}

// getWithRetry performs a GET operation with exponential backoff retry.
// The context is used for Redis operations and respects cancellation/timeout.
func (s *RedisSessionStore) getWithRetry(ctx context.Context, key string) ([]byte, error) {
	var lastErr error

	for attempt := 0; attempt <= s.maxRetries; attempt++ {
		// Check context before each attempt
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		data, err := s.client.Get(ctx, key).Bytes()

		if err == nil {
			return data, nil
		}

		// Don't retry on key not found
		if err == redis.Nil {
			return nil, nil
		}

		lastErr = err

		// Don't sleep after last attempt
		if attempt < s.maxRetries {
			// Exponential backoff: delay * 2^attempt
			backoff := time.Duration(float64(s.retryDelay) * math.Pow(2, float64(attempt)))

			// Use context-aware sleep
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
	}

	return nil, fmt.Errorf("redis get failed after %d retries: %w", s.maxRetries, lastErr)
}

// execWithRetry runs the commands build queues in one transaction, with
// exponential backoff retry. It calls build again for each attempt, because
// Exec empties a pipeline even when it fails: a second Exec on the same
// pipeline sends nothing and reports success. The transaction keeps a reader
// from seeing the key between a DEL and the HSET after it.
func (s *RedisSessionStore) execWithRetry(ctx context.Context, build func(redis.Pipeliner) error) error {
	return s.retry(ctx, func() error {
		return transaction(ctx, s.client, build)
	})
}

// retry calls do until it works, with exponential backoff.
func (s *RedisSessionStore) retry(ctx context.Context, do func() error) error {
	var lastErr error

	for attempt := 0; attempt <= s.maxRetries; attempt++ {
		// Check context before each attempt
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		err := do()

		if err == nil {
			return nil
		}

		lastErr = err

		// Don't sleep after last attempt
		if attempt < s.maxRetries {
			// Exponential backoff: delay * 2^attempt
			backoff := time.Duration(float64(s.retryDelay) * math.Pow(2, float64(attempt)))

			// Use context-aware sleep
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}

	return fmt.Errorf("redis failed after %d retries: %w", s.maxRetries, lastErr)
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

// Close closes the Redis client connection and stops the refresh worker.
// Should be called when shutting down the application.
func (s *RedisSessionStore) Close() error {
	// Signal worker to stop
	s.cancel()

	// Wait for worker to finish
	s.wg.Wait()

	// Close Redis client
	return s.client.Close()
}

// refreshWorker processes TTL refresh requests in batches.
// Uses debouncing to avoid refreshing the same key multiple times in quick succession.
// Runs in a single goroutine to prevent goroutine leaks.
//
// Cleanup Behavior:
// On shutdown (ctx.Done()), pending refresh operations in the queue are dropped.
// This is acceptable because:
//   - Redis keys have their TTL set during Get/Set operations
//   - Refresh is a best-effort optimization to extend TTL for active sessions
//   - Dropped refreshes only affect edge cases during shutdown
//   - Sessions will naturally expire after TTL if not accessed again
func (s *RedisSessionStore) refreshWorker() {
	defer s.wg.Done()

	// Use a ticker for periodic batch processing
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	pending := make(map[string]struct{}) // Deduplicate refresh requests

	for {
		select {
		case <-s.ctx.Done():
			// Context cancelled - shutdown
			// Note: Pending refresh operations in the queue are dropped.
			// This is acceptable as explained in the function documentation.
			return

		case groupID := <-s.refreshChan:
			// Queue for batch processing
			pending[groupID] = struct{}{}

		case <-ticker.C:
			// Process pending refreshes in batch
			if len(pending) == 0 {
				continue
			}

			// Process all pending refreshes
			for groupID := range pending {
				// Check if recently refreshed (debounce)
				if _, exists := s.refreshCache.LoadOrStore(groupID, time.Now()); !exists {
					// Not in cache - perform refresh
					s.refreshTTL(groupID)

					// Schedule cache cleanup after 1 second (debounce window)
					go func(id string) {
						time.Sleep(1 * time.Second)
						s.refreshCache.Delete(id)
					}(groupID)
				}
			}

			// Clear pending map
			pending = make(map[string]struct{})
		}
	}
}
