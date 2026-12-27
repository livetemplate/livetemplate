package livetemplate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// CheckSessionStore uses a store as core does, and says which rule it breaks. It is for a
// test of the app, with the real database. It cannot find a lock that only this process sees,
// a Get that is late only now and then, and a Get that hides old records.
func CheckSessionStore(ctx context.Context, s SessionStore) error {
	id := fmt.Sprintf("check-lvt-%016x", rand.Uint64())
	defer func() { _ = s.Delete(context.WithoutCancel(ctx), id) }()
	v := newVersion(0)
	one, two := []byte(`{"A":"1 é 🙂 \u003c"}`), []byte(`{ "B":2,"A":null }`)

	three := []byte(`{"C":3}`)
	large := fmt.Appendf(nil, "{\"A\":%q}", strings.Repeat("0123456789abcdef", 100<<10/16))
	others := []string{id + "x", strings.ToUpper(id), strings.Replace(id, "-", "_", 1), id + strings.Repeat("y", 200-len(id)),
		id + "/../" + id, id + ":%2F é", id + "/z", id + "_z", id + ".z"}
	defer func() {
		for _, session := range others {
			_ = s.Delete(context.WithoutCancel(ctx), session)
		}
	}()
	// Sessions with similar names must not see the session, and must stay after its Delete.
	other := func(page string, data []byte, old, new int64) error {
		for _, session := range others {
			if saved, err := s.Set(ctx, session, page, data, old, new); err != nil || !saved {
				return fmt.Errorf("Set in a session with a similar name, %q: saved is %t, error %v", session, saved, err)
			}
		}
		return nil
	}
	otherStays := func() error {
		for _, session := range others {
			if _, version, err := s.Get(ctx, session, "p"); err != nil || version != v+5 {
				return fmt.Errorf("Delete of one session: a session with a similar name has version %d, want %d, error %v", version, v+5, err)
			}
		}
		return nil
	}

	want := func(page string, data []byte, version int64, when string) error {
		got, gotVersion, err := s.Get(ctx, id, page)
		if err != nil {
			return fmt.Errorf("Get %s: %w", when, err)
		}
		if gotVersion != version {
			return fmt.Errorf("Get %s: version %d, want %d", when, gotVersion, version)
		}
		if version != 0 && !bytes.Equal(got, data) {
			return fmt.Errorf("Get %s: %q, want %q", when, got, data)
		}
		return nil
	}
	set := func(page string, data []byte, old, new int64, saved bool, when string) error {
		got, err := s.Set(ctx, id, page, data, old, new)
		if err != nil {
			return fmt.Errorf("Set %s: %w", when, err)
		}
		if got != saved {
			return fmt.Errorf("Set %s: saved is %t, want %t", when, got, saved)
		}
		return nil
	}
	for _, step := range []func() error{
		func() error { return want("p", nil, 0, "before the first Set") },
		func() error { return set("p", one, v, v+1, false, "with an old version, but without a record") },
		func() error { return want("p", nil, 0, "after a refused Set") },
		func() error { return set("p", one, 0, v+1, true, "of a new record") },
		func() error { return want("p", one, v+1, "after Set") },
		func() error { return set("p", two, 0, v+2, false, "of a new record that is there already") },
		func() error { return set("p", two, v, v+2, false, "with a wrong old version") },
		func() error { return want("p", one, v+1, "after a refused Set") },
		func() error { return set("p", two, v+1, v+2, true, "with the right old version") },
		func() error { return set("p", three, v+2, v+2, true, "with an equal old and new version") },
		func() error { return want("p", three, v+2, "after Set with an equal old and new version") },
		func() error { return set("p", two, v+2, v+2, true, "with an equal old and new version") },
		func() error { return set("large", large, 0, v+1, true, "of 100 KB") },
		func() error { return want("large", large, v+1, "after Set of 100 KB") },
		func() error { return other("p", one, 0, v+5) },
		func() error { return set("P", one, 0, v+3, true, "of a page with a similar name") },
		func() error { return want("p", two, v+2, "after Set of a page with a similar name") },
		func() error {
			all, err := s.List(ctx)
			if err != nil {
				return fmt.Errorf("List: %w", err)
			}
			n := 0
			for _, one := range all {
				if one == id {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("List has a session with two pages %d times, want 1", n)
			}
			return nil
		},
		func() error { return set("p", two, v+2, v+2, true, "with the same data and version again") },
		func() error { // core uses its memory again
			mine := bytes.Clone(one)
			if err := set("memory", mine, 0, v+1, true, "of a new record"); err != nil {
				return err
			}
			clear(mine)
			if err := want("memory", one, v+1, "after the caller changed the data that it gave to Set"); err != nil {
				return err
			}
			got, _, _ := s.Get(ctx, id, "memory")
			clear(got)
			return want("memory", one, v+1, "after the caller changed the data that Get gave")
		},
		func() error { return sameMoment(ctx, s, id, v+2) },
		func() error { // a Delete can work in parts
			for i := range 60 {
				if err := set(fmt.Sprint("page", i), one, 0, v+1, true, "of one of 60 pages"); err != nil {
					return err
				}
			}
			return nil
		},
		func() error {
			ctx, cancel := context.WithCancel(ctx)
			cancel()
			if _, version, err := s.Get(ctx, id, "p"); err == nil && version == 0 {
				return errors.New("Get with a context that ended says that a record is not there, and gives no error")
			}
			return nil
		},
		func() error { return s.Delete(ctx, id) },
		func() error { return want("p", nil, 0, "after Delete") },
		func() error { return want("P", nil, 0, "of the other page after Delete") },
		func() error {
			for i := range 60 {
				if err := want(fmt.Sprint("page", i), nil, 0, "of one of 60 pages after Delete"); err != nil {
					return err
				}
			}
			return nil
		},
		otherStays,
		func() error { return set("p", one, v+2, v+4, false, "after Delete") },
		func() error { return want("p", nil, 0, "after Delete and a refused Set") },
		func() error {
			all, err := s.List(ctx)
			if err == nil && slices.Contains(all, id) {
				err = errors.New("List has a session after its Delete")
			}
			return err
		},
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// sameMoment writes one record many times at one moment. Only one Set may win each round.
func sameMoment(ctx context.Context, s SessionStore, id string, version int64) error {
	for range 20 {
		var saves atomic.Int32
		var winner atomic.Int64
		var failed atomic.Pointer[error]
		var wg sync.WaitGroup
		for i := range int64(8) {
			wg.Go(func() {
				saved, err := s.Set(ctx, id, "p", fmt.Appendf(nil, "%d", version+i+1), version, version+i+1)
				if err != nil {
					failed.Store(&err)
				} else if saved {
					saves.Add(1)
					winner.Store(version + i + 1)
				}
			})
		}
		wg.Wait()
		if err := failed.Load(); err != nil {
			return fmt.Errorf("Set at the same moment: %w", *err)
		}
		_, now, err := s.Get(ctx, id, "p")
		if err != nil {
			return err
		}
		if saves.Load() != 1 || now != winner.Load() {
			return fmt.Errorf("8 times Set at the same moment with one old version: %d of them saved, want 1", saves.Load())
		}
		version = now
	}
	return nil
}
