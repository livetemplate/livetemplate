package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/livetemplate/livetemplate/internal/testutil"
	"github.com/redis/go-redis/v9"
)

// mustSet stores data in place of what the session has, and reports a failed write. It uses
// Errorf, so a test can call it from a goroutine.
func mustSet(t *testing.T, store SessionStore, session, data string) {
	t.Helper()
	ctx := context.Background()
	for range 100 {
		_, old, err := store.Get(ctx, session, "page")
		if err != nil {
			t.Errorf("Get(%q): %v", session, err)
			return
		}
		if saved, err := store.Set(ctx, session, "page", []byte(data), old, newVersion(old)); err != nil {
			t.Errorf("Set(%q): %v", session, err)
			return
		} else if saved {
			return
		}
	}
	t.Errorf("Set(%q): refused each time", session)
}

// mustGet returns the data of a session, or "".
func mustGet(t *testing.T, store SessionStore, session string) string {
	t.Helper()
	data, version, err := store.Get(context.Background(), session, "page")
	if err != nil || (version == 0) != (len(data) == 0) {
		t.Errorf("Get(%q): version %d, %d bytes, %v", session, version, len(data), err)
	}
	return string(data)
}

func mustList(t *testing.T, store SessionStore) []string {
	t.Helper()
	names, err := store.List(context.Background())
	if err != nil {
		t.Errorf("List: %v", err)
	}
	return names
}

func mustDelete(t *testing.T, store SessionStore, session string) {
	t.Helper()
	if err := store.Delete(context.Background(), session); err != nil {
		t.Errorf("Delete(%q): %v", session, err)
	}
}

// =============================================================================
// Memory Session Store Tests
// =============================================================================

// TestMemorySessionStore_SetAndGet tests basic set/get operations
func TestMemorySessionStore_SetAndGet(t *testing.T) {
	store := NewMemorySessionStore()
	defer store.Close()

	mustSet(t, store, "group-1", "42")
	if got := mustGet(t, store, "group-1"); got != "42" {
		t.Errorf("Get() = %q, want 42", got)
	}
}

// TestMemorySessionStore_GetNonExistent tests getting a non-existent group
func TestMemorySessionStore_GetNonExistent(t *testing.T) {
	store := NewMemorySessionStore()
	defer store.Close()

	if got := mustGet(t, store, "non-existent"); got != "" {
		t.Errorf("Get(non-existent) = %q, want nothing", got)
	}
}

// TestMemorySessionStore_Delete tests deletion of session groups
func TestMemorySessionStore_Delete(t *testing.T) {
	store := NewMemorySessionStore()
	defer store.Close()

	mustSet(t, store, "group-1", "100")
	if mustGet(t, store, "group-1") == "" {
		t.Fatal("State was not set")
	}
	mustDelete(t, store, "group-1")
	if got := mustGet(t, store, "group-1"); got != "" {
		t.Errorf("Get() after Delete() = %q, want nothing", got)
	}
}

// TestMemorySessionStore_List tests listing all groups
func TestMemorySessionStore_List(t *testing.T) {
	store := NewMemorySessionStore()
	defer store.Close()

	// Set multiple groups
	mustSet(t, store, "group-1", "1")
	mustSet(t, store, "group-2", "2")
	mustSet(t, store, "group-3", "3")

	// List
	groups := mustList(t, store)

	if len(groups) != 3 {
		t.Errorf("List() returned %d groups, want 3", len(groups))
	}

	// Verify all expected groups are present
	expected := map[string]bool{"group-1": true, "group-2": true, "group-3": true}
	for _, g := range groups {
		if !expected[g] {
			t.Errorf("Unexpected group %q in list", g)
		}
		delete(expected, g)
	}

	if len(expected) > 0 {
		t.Errorf("Missing groups: %v", expected)
	}
}

// TestMemorySessionStore_Update tests updating existing state
func TestMemorySessionStore_Update(t *testing.T) {
	store := NewMemorySessionStore()
	defer store.Close()

	mustSet(t, store, "group-1", "10")
	mustSet(t, store, "group-1", "20")
	if got := mustGet(t, store, "group-1"); got != "20" {
		t.Errorf("Get() = %q, want 20", got)
	}
}

// TestMemorySessionStore_ConcurrentAccess tests thread safety
func TestMemorySessionStore_ConcurrentAccess(t *testing.T) {
	store := NewMemorySessionStore()
	defer store.Close()

	var wg sync.WaitGroup
	numGoroutines := 10
	numOperations := 100

	// Concurrent writes
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < numOperations; j++ {
				groupID := "group-" + string(rune('a'+id))
				mustSet(t, store, groupID, fmt.Sprint(id*1000+j))
			}
		}(i)
	}

	// Concurrent reads
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < numOperations; j++ {
				groupID := "group-" + string(rune('a'+id))
				_ = mustGet(t, store, groupID)
			}
		}(i)
	}

	wg.Wait()

	// Verify we have the expected groups
	groups := mustList(t, store)
	if len(groups) != numGoroutines {
		t.Errorf("List() returned %d groups, want %d", len(groups), numGoroutines)
	}
}

// TestMemorySessionStore_Cleanup tests automatic cleanup of expired sessions
func TestMemorySessionStore_Cleanup(t *testing.T) {
	ttl := 100 * time.Millisecond
	cleanupInterval := 50 * time.Millisecond
	store := NewMemorySessionStore(WithCleanupTTL(ttl), WithCleanupInterval(cleanupInterval))
	defer store.Close()

	// Add sessions
	mustSet(t, store, "group-1", "1")
	mustSet(t, store, "group-2", "2")

	// Verify sessions exist
	if mustGet(t, store, "group-1") == "" {
		t.Fatal("group-1 should exist")
	}

	deadline := time.Now().Add(5 * time.Second)
	for len(mustList(t, store)) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("5s after a TTL of %v, the store has %d groups, want 0", ttl, len(mustList(t, store)))
		}
		time.Sleep(cleanupInterval)
	}
}

// TestMemorySessionStore_Close tests proper shutdown
func TestMemorySessionStore_Close(t *testing.T) {
	store := NewMemorySessionStore()

	// Add some data
	mustSet(t, store, "group-1", "1")

	// Close should not panic
	store.Close()
}

// TestMemorySessionStore_WithCleanupTTL tests the WithCleanupTTL option
func TestMemorySessionStore_WithCleanupTTL(t *testing.T) {
	customTTL := 30 * time.Minute
	store := NewMemorySessionStore(WithCleanupTTL(customTTL))
	defer store.Close()

	if store.cleanupTTL != customTTL {
		t.Errorf("WithCleanupTTL() set TTL to %v, want %v", store.cleanupTTL, customTTL)
	}
}

// TestSessionStore_Interface verifies that MemorySessionStore implements SessionStore
func TestSessionStore_Interface(t *testing.T) {
	var _ SessionStore = (*MemorySessionStore)(nil)
}

// =============================================================================
// Redis Session Store Tests
// =============================================================================

// getTestRedisClient returns a Redis client for testing using testcontainers
func getTestRedisClient(t testing.TB) redis.UniversalClient {
	return testutil.GetTestRedisClient(t)
}

func TestRedisSessionStore_SetAndGet(t *testing.T) {
	t.Parallel()
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	store := NewRedisSessionStore(client, WithSessionTTL(1*time.Hour))

	const state = `{"value":42,"message":"hello"}`
	mustSet(t, store, "test-group-1", state)
	if got := mustGet(t, store, "test-group-1"); got != state {
		t.Errorf("Get() = %q, want %q", got, state)
	}
}

func TestRedisSessionStore_GetNonExistent(t *testing.T) {
	t.Parallel()
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	store := NewRedisSessionStore(client)

	if got := mustGet(t, store, "non-existent"); got != "" {
		t.Errorf("Get(non-existent) = %q, want nothing", got)
	}
}

func TestRedisSessionStore_Delete(t *testing.T) {
	t.Parallel()
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	store := NewRedisSessionStore(client)

	mustSet(t, store, "test-group-delete", "99")
	if mustGet(t, store, "test-group-delete") == "" {
		t.Fatal("State was not set")
	}
	mustDelete(t, store, "test-group-delete")
	if got := mustGet(t, store, "test-group-delete"); got != "" {
		t.Errorf("Get() after Delete() = %q, want nothing", got)
	}
}

func TestRedisSessionStore_List(t *testing.T) {
	t.Parallel()
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	store := NewRedisSessionStore(client)

	// Clean up any existing test keys first
	mustDelete(t, store, "test-list-1")
	mustDelete(t, store, "test-list-2")
	mustDelete(t, store, "test-list-3")

	// Set multiple groups
	mustSet(t, store, "test-list-1", "1")
	mustSet(t, store, "test-list-2", "2")
	mustSet(t, store, "test-list-3", "3")

	// List all groups
	groups := mustList(t, store)

	// Should have at least our 3 test groups
	found := make(map[string]bool)
	for _, g := range groups {
		found[g] = true
	}

	expected := []string{"test-list-1", "test-list-2", "test-list-3"}
	for _, e := range expected {
		if !found[e] {
			t.Errorf("Missing expected group %q in list", e)
		}
	}

	// Cleanup
	mustDelete(t, store, "test-list-1")
	mustDelete(t, store, "test-list-2")
	mustDelete(t, store, "test-list-3")
}

func TestRedisSessionStore_ConcurrentAccess(t *testing.T) {
	t.Parallel()
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	store := NewRedisSessionStore(client)

	var wg sync.WaitGroup
	numGoroutines := 5
	numOperations := 20

	// Concurrent writes
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < numOperations; j++ {
				groupID := "redis-concurrent-" + string(rune('a'+id))
				mustSet(t, store, groupID, fmt.Sprint(id*1000+j))
			}
		}(i)
	}

	// Concurrent reads
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < numOperations; j++ {
				groupID := "redis-concurrent-" + string(rune('a'+id))
				_ = mustGet(t, store, groupID)
			}
		}(i)
	}

	wg.Wait()

	// Cleanup
	for i := 0; i < numGoroutines; i++ {
		groupID := "redis-concurrent-" + string(rune('a'+i))
		mustDelete(t, store, groupID)
	}
}

func TestRedisSessionStore_Ping(t *testing.T) {
	t.Parallel()
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	store := NewRedisSessionStore(client)

	err := store.Ping()
	if err != nil {
		t.Errorf("Ping() failed: %v", err)
	}
}

func TestRedisSessionStore_Options(t *testing.T) {
	t.Parallel()
	client := getTestRedisClient(t)
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Failed to close client: %v", err)
		}
	}()

	customTTL := 2 * time.Hour
	store := NewRedisSessionStore(client,
		WithSessionTTL(customTTL),
		WithMaxRetries(5),
		WithRetryDelay(100*time.Millisecond),
	)

	if store.ttl != customTTL {
		t.Errorf("WithSessionTTL() set TTL to %v, want %v", store.ttl, customTTL)
	}

	if store.maxRetries != 5 {
		t.Errorf("WithRetryPolicy() set maxRetries to %d, want 5", store.maxRetries)
	}
}

// =============================================================================
// Session Interface Tests
// =============================================================================

func TestSession_Interface(t *testing.T) {
	// Verify Session interface exists
	var _ = (Session)(nil)
}

// failOnceHook fails the first transaction and records the commands of the
// next one.
type failOnceHook struct {
	batches int
	names   []string
}

func (h *failOnceHook) DialHook(next redis.DialHook) redis.DialHook          { return next }
func (h *failOnceHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook { return next }
func (h *failOnceHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		h.batches++
		if h.batches == 1 {
			return errors.New("connection reset")
		}
		for _, cmd := range cmds {
			h.names = append(h.names, cmd.Name())
		}
		return next(ctx, cmds)
	}
}

// A write that fails once must reach Redis on the retry. A pipeline is empty
// after its first Exec, so running it again sent nothing and reported success.
func TestRedisSessionStore_SetRetriesTheWholeWrite(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	hook := &failOnceHook{}
	client.AddHook(hook)
	store := NewRedisSessionStore(client)
	t.Cleanup(func() { _ = store.Close() })

	data := `{"Count":"` + strings.Repeat("7", largeData) + `"}`
	if saved, err := store.Set(context.Background(), "g1", "page", []byte(data), 0, newVersion(0)); !saved || err != nil {
		t.Fatalf("Set: %v, %v", saved, err)
	}
	if got := mustGet(t, store, "g1"); got != data {
		t.Errorf("the store holds %d bytes after a retried write, want the new state", len(got))
	}
	if want := []string{"multi", "evalsha", "hsetnx", "expire", "exec"}; len(hook.names) < len(want) || !slices.Equal(hook.names[:len(want)], want) {
		t.Errorf("the write ran %v, want one transaction %v", hook.names, want)
	}
}

// redisThatStops gives a client, and a function that stops its server. After that, the client
// gets the error of a closed port. The port itself can belong to a different test then.
func redisThatStops(mr *miniredis.Miniredis) (client *redis.Client, stop func()) {
	var stopped atomic.Bool
	client = redis.NewClient(&redis.Options{Addr: mr.Addr(), Dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if stopped.Load() {
			return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
		}
		return new(net.Dialer).DialContext(ctx, network, addr)
	}})
	return client, func() {
		stopped.Store(true)
		mr.Close()
	}
}

func TestRedisSessionStore_SetReportsFailure(t *testing.T) {
	t.Parallel()
	mr := miniredis.RunT(t)
	client, stop := redisThatStops(mr)
	store := NewRedisSessionStore(client)
	t.Cleanup(func() { _ = store.Close() })
	stop()
	if saved, err := store.Set(context.Background(), "g1", "page", []byte(`{}`), 0, newVersion(0)); saved || err == nil {
		t.Error("Set returned no error with Redis down")
	}
}
