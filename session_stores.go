package livetemplate

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

// SessionStore keeps the lvt:"persist" fields. It has one record for each page of a
// session: some bytes and a version. Core makes the bytes and the versions, and a store only
// keeps them and compares. The guide for sessions has a store for SQL databases, and
// CheckSessionStore tests a store of your own.
//
// All methods can run at the same time, also on several servers. An error says that nobody
// knows the result. A page then starts with its start values, and core removes nothing.
//
// A session name has up to 200 bytes and can have any characters, also / and "..", because a
// browser can choose a part of it. So never use it as the name of a file. A page name has up
// to 30 bytes. The data is JSON in UTF-8, and Get must return the same bytes.
//
// A store must keep each record for 24 hours or more after its last Set. Core also keeps
// other records there, in sessions that begin with "lvt-". They are no sessions of a user, so
// List can leave them out.
type SessionStore interface {
	// Get returns the record of a page. Version 0 says that there is none. Get must see what
	// the last Set wrote, so read from the primary server of a database and not from a copy.
	// In DynamoDB, use ConsistentRead.
	Get(ctx context.Context, session, page string) (data []byte, version int64, err error)

	// Set writes the record only if the store still has the version old. With old 0, it
	// writes only if there is no record. saved is false if the version is a different one, and
	// then nothing changes. The versions old and new can be equal: core then only says that
	// somebody uses the record.
	//
	// The compare and the write are one step of the database, and not a lock in the app: a
	// second server does not see this lock. Set must copy the data that it keeps, because core
	// uses this memory again. If Get hides a record that is too old, a Set with old 0 must
	// write over it.
	Set(ctx context.Context, session, page string, data []byte, old, new int64) (saved bool, err error)

	// Delete removes the records of all pages of a session, for example at a sign-out.
	Delete(ctx context.Context, session string) error

	// List returns the sessions that have a record.
	List(ctx context.Context) ([]string, error)
}

// A browser chooses the path of a page, so it can make many records. The two stores of core
// keep this for each session. The page that nobody changed for the longest time goes first,
// and an open tab of it writes it again.
const (
	maxStoredPages = 50
	maxOlderFields = 1 << 20 // the bytes of all pages but the one that was saved last
)

// ========================================
// In-Memory Session Store
// ========================================

// MemorySessionStore is an in-memory session store with automatic cleanup.
//
// Features:
// - Thread-safe for concurrent access
// - Tracks last access time for each session
// - Automatic cleanup of inactive sessions (configurable TTL)
// - Suitable for single-instance deployments
//
// For multi-instance deployments, use a persistent SessionStore (e.g., Redis).
type MemorySessionStore struct {
	sessions        map[string]*memorySession
	mu              sync.Mutex         // Protects sessions
	cleanupTTL      time.Duration      // Time to live for inactive sessions
	cleanupInterval time.Duration      // How often to run cleanup (default: 1 hour)
	stopCh          chan struct{}      // Signal to stop cleanup goroutine
	ctx             context.Context    // Context for cleanup goroutine
	cancel          context.CancelFunc // Cancel function for cleanup
}

type memorySession struct {
	pages []memoryRecord // the first one was saved last
	older int            // the bytes of the others
	used  time.Time
}

type memoryRecord struct {
	page    string
	version int64
	data    []byte
}

func (s *memorySession) find(page string) int {
	return slices.IndexFunc(s.pages, func(r memoryRecord) bool { return r.page == page })
}

// SessionStoreOption configures MemorySessionStore
type SessionStoreOption func(*MemorySessionStore)

// WithCleanupTTL sets the time-to-live for inactive sessions.
// Sessions not accessed within this duration will be automatically cleaned up.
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
// The cleanup goroutine runs in the background and removes sessions that
// haven't been accessed within the TTL period. This prevents memory leaks from
// abandoned sessions.
//
// Call Close() to stop the cleanup goroutine when shutting down.
func NewMemorySessionStore(opts ...SessionStoreOption) *MemorySessionStore {
	ctx, cancel := context.WithCancel(context.Background())

	s := &MemorySessionStore{
		sessions:        make(map[string]*memorySession),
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

// Get returns a copy of the record of a page.
func (s *MemorySessionStore) Get(_ context.Context, session, page string) (data []byte, version int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pages := s.sessions[session]
	if pages == nil {
		return nil, 0, nil
	}
	pages.used = time.Now()
	i := pages.find(page)
	if i < 0 {
		return nil, 0, nil
	}
	return bytes.Clone(pages.pages[i].data), pages.pages[i].version, nil
}

func (s *MemorySessionStore) has(session string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[session] != nil
}

// Set writes the record of a page if the store still has the version old.
func (s *MemorySessionStore) Set(_ context.Context, session, page string, data []byte, old, new int64) (saved bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pages, i := s.sessions[session], -1
	if pages != nil {
		i = pages.find(page)
	}
	switch {
	case i < 0 && old != 0, i >= 0 && pages.pages[i].version != old:
		return false, nil
	case pages == nil:
		pages = &memorySession{}
		s.sessions[session] = pages
	}
	if i < 0 {
		i = len(pages.pages)
		pages.pages = append(pages.pages, memoryRecord{page: strings.Clone(page)}) // it can be a part of a long text
	}
	all := pages.pages
	if i > 0 {
		pages.older += len(all[0].data) - len(all[i].data)
		all[0], all[i] = all[i], all[0]
	}
	memory := all[0].data[:0]
	if cap(memory) > 4<<10 && cap(memory) > 2*len(data) {
		memory = nil // the page was large one time
	}
	all[0].data, all[0].version = append(memory, data...), new
	pages.used = time.Now()
	for len(pages.pages) > maxStoredPages || pages.older > maxOlderFields {
		pages.dropOldest()
	}
	return true, nil
}

func (s *memorySession) dropOldest() {
	oldest := 1
	for i, r := range s.pages[1:] {
		if r.version < s.pages[oldest].version {
			oldest = i + 1
		}
	}
	s.older -= len(s.pages[oldest].data)
	s.pages = slices.Delete(s.pages, oldest, oldest+1)
}

// Delete removes the records of all pages of a session.
func (s *MemorySessionStore) Delete(_ context.Context, session string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, session)
	return nil
}

// List returns the sessions of the users.
func (s *MemorySessionStore) List(context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.sessions))
	for name := range s.sessions {
		if !strings.HasPrefix(name, ownSessions) {
			names = append(names, name)
		}
	}
	return names, nil
}

// Close stops the cleanup goroutine.
// Should be called when shutting down the application.
func (s *MemorySessionStore) Close() {
	s.cancel()
	<-s.stopCh
}

// cleanupLoop runs in the background and removes inactive sessions.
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

// cleanup removes sessions that haven't been accessed within the TTL period.
func (s *MemorySessionStore) cleanup() {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	for name, session := range s.sessions {
		if now.Sub(session.used) > s.cleanupTTL {
			delete(s.sessions, name)
		}
	}
}
