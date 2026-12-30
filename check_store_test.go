package livetemplate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/livetemplate/livetemplate/internal/testutil"
)

// wrongStore is a store with a mistake that an author can make.
type wrongStore struct {
	mu        sync.Mutex
	rows      map[[2]string]*wrongRow
	keeps     bool // keeps the slice of the caller, and gives it to each reader
	lag       time.Duration
	batch     int  // Delete removes at most so many, as one call of DynamoDB does
	sameIsNo  bool // MySQL: an UPDATE that changes nothing counts 0 rows
	conflicts bool // a refused Set is an error
	upsert    bool // INSERT ... ON CONFLICT DO UPDATE WHERE version = old
	jsonb     bool // PostgreSQL changes the text of the JSON
	hides     time.Duration
	noContext bool // a Get after the end of the context says that there is no record
	pages     bool // List gives a session for each page
	noCompare bool
	upper     bool // the names of a column can ignore upper and lower case
	prefix    bool // Delete with LIKE 'session%'
}

type wrongRow struct {
	data    []byte
	version int64
	at      time.Time
	before  *wrongRow
}

func (s *wrongStore) key(session, page string) [2]string {
	if s.upper {
		return [2]string{strings.ToLower(session), strings.ToLower(page)}
	}
	return [2]string{session, page}
}

func (s *wrongStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	if err := ctx.Err(); err != nil {
		if s.noContext {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.rows[s.key(session, page)]
	for r != nil && time.Since(r.at) < s.lag { // a copy that is late
		r = r.before
	}
	if r == nil || r.version == 0 || s.hides > 0 && time.Since(r.at) > s.hides {
		return nil, 0, nil
	}
	if s.keeps {
		return r.data, r.version, nil
	}
	return bytes.Clone(r.data), r.version, nil
}

func (s *wrongStore) Set(_ context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, now := s.rows[s.key(session, page)], int64(0)
	if r != nil {
		now = r.version
	}
	if now != old && (!s.upsert || now != 0) && !s.noCompare {
		if s.conflicts {
			return false, errors.New("conflict")
		}
		return false, nil
	}
	if s.sameIsNo && r != nil && old == new && bytes.Equal(r.data, data) {
		return false, nil
	}
	if !s.keeps {
		data = bytes.Clone(data)
	}
	if s.jsonb {
		var v any
		_ = json.Unmarshal(data, &v)
		data, _ = json.Marshal(v)
	}
	s.rows[s.key(session, page)] = &wrongRow{data, new, time.Now(), r}
	return true, nil
}

func (s *wrongStore) Delete(_ context.Context, session string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for k, r := range maps.Clone(s.rows) {
		if r.version == 0 || k[0] != s.key(session, "")[0] && (!s.prefix || !strings.HasPrefix(k[0], session)) {
			continue
		}
		if n++; s.batch > 0 && n > s.batch {
			break
		}
		if s.lag > 0 {
			s.rows[k] = &wrongRow{nil, 0, time.Now(), r}
		} else {
			delete(s.rows, k)
		}
	}
	return nil
}

func (s *wrongStore) List(context.Context) (all []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for k, r := range s.rows {
		if r.version != 0 && (!seen[k[0]] || s.pages) {
			seen[k[0]] = true
			all = append(all, k[0])
		}
	}
	return all, nil
}

// fileStore has a folder for each session and a file for each page. The name of a session is
// the name of its folder, so it is wrong.
type fileStore struct {
	dir   string
	clean func(string) string
	mu    sync.Mutex
}

func (s *fileStore) path(session, page string) string {
	return filepath.Join(s.dir, s.clean(session), s.clean(page))
}

func (s *fileStore) Get(ctx context.Context, session, page string) ([]byte, int64, error) {
	b, err := os.ReadFile(s.path(session, page))
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, ctx.Err()
	}
	version, data, _ := bytes.Cut(b, []byte("\n"))
	n, _ := strconv.ParseInt(string(version), 10, 64)
	return data, n, errors.Join(err, ctx.Err())
}

func (s *fileStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	s.mu.Lock() // only this process
	defer s.mu.Unlock()
	_, now, err := s.Get(ctx, session, page)
	if err != nil || now != old {
		return false, err
	}
	path := s.path(session, page)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	return true, os.WriteFile(path, append(fmt.Appendf(nil, "%d\n", new), data...), 0o600)
}

func (s *fileStore) Delete(_ context.Context, session string) error {
	return os.RemoveAll(filepath.Join(s.dir, s.clean(session)))
}

func (s *fileStore) List(context.Context) (all []string, err error) {
	entries, err := os.ReadDir(s.dir)
	for _, e := range entries {
		all = append(all, e.Name())
	}
	return all, err
}

func TestCheckSessionStore(t *testing.T) {
	t.Parallel()
	wrong := func(s *wrongStore) func(*testing.T) SessionStore {
		return func(*testing.T) SessionStore { s.rows = map[[2]string]*wrongRow{}; return s }
	}
	for name, test := range map[string]struct {
		wants string // a part of the error
		store func(t *testing.T) SessionStore
	}{
		"memory": {"", func(*testing.T) SessionStore { return NewMemorySessionStore() }},
		"redis":  {"", func(t *testing.T) SessionStore { store, _ := newRedisStore(t); return store }},
		"real Redis": {"", func(t *testing.T) SessionStore {
			testutil.SkipIfNoDocker(t)
			return NewRedisSessionStore(testutil.GetTestRedisClient(t))
		}},
		"real Redis without scripts": {"", func(t *testing.T) SessionStore {
			testutil.SkipIfNoDocker(t)
			store := NewRedisSessionStore(testutil.GetTestRedisClient(t))
			store.noScripts.Store(time.Now().Add(time.Hour).UnixNano())
			return store
		}},
		"table": {"", func(*testing.T) SessionStore { return newTableStore() }},

		"no compare":                    {"with an old version, but without a record", wrong(&wrongStore{noCompare: true})},
		"keeps the slice":               {"after the caller changed the data", wrong(&wrongStore{keeps: true})},
		"a late copy":                   {"after Set", wrong(&wrongStore{lag: 5 * time.Millisecond})},
		"Delete removes 25":             {"after Delete", wrong(&wrongStore{batch: 25})},
		"Delete by a prefix":            {"Delete of one session", wrong(&wrongStore{prefix: true})},
		"the same data counts 0 rows":   {"with the same data and version again", wrong(&wrongStore{sameIsNo: true})},
		"a refused Set is an error":     {"conflict", wrong(&wrongStore{conflicts: true})},
		"ON CONFLICT DO UPDATE":         {"with an old version, but without a record", wrong(&wrongStore{upsert: true})},
		"a JSONB column":                {"after Set", wrong(&wrongStore{jsonb: true})},
		"no error after the context":    {"context that ended", wrong(&wrongStore{noContext: true})},
		"List has a line for each page": {"List has a session with two pages", wrong(&wrongStore{pages: true})},
		"upper and lower case":          {"similar name", wrong(&wrongStore{upper: true})},
		"files, the name is the path": {" ", func(t *testing.T) SessionStore {
			return &fileStore{dir: t.TempDir(), clean: func(s string) string { return s }}
		}},
		"files, only / is replaced": {" ", func(t *testing.T) SessionStore {
			return &fileStore{dir: t.TempDir(), clean: func(s string) string { return strings.ReplaceAll(s, "/", "_") }}
		}},

		// These are wrong too, and the check cannot see it, see its comment.
		"Get hides an old record": {"", wrong(&wrongStore{hides: 24 * time.Hour})},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := test.store(t)
			err := CheckSessionStore(t.Context(), store)
			if test.wants == "" && err != nil || test.wants != "" && (err == nil || !strings.Contains(err.Error(), test.wants)) {
				t.Errorf("the check says %v, want %q", err, test.wants)
			}
			if names, _ := store.List(t.Context()); test.wants == "" && len(names) != 0 {
				t.Errorf("the check leaves %q", names)
			}
		})
	}
}
