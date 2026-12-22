package inspect

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// maxRecords is the number of records that a Recorder keeps. A record holds
// whole pages, and an app can run for weeks.
const maxRecords = 100

// lastID is one count for the process, so two recorders never give two
// updates the same id.
var lastID atomic.Uint64

// Recorder keeps the last records of an app, and serves them with the page
// that shows them. An app mounts it on its own mux, for example at /inspect/
// with http.StripPrefix.
//
// It refuses a request to a host name that is not in Info.Hosts, which stops
// a website that points its own name at this address (DNS rebinding). It does
// not ask who the client is, and the API has no authentication. So serve it
// only on an address that you alone can reach. Do not serve it to the users of an app: a
// record holds the data of their pages.
type Recorder struct {
	info   Info
	status func() string
	start  string
	mux    *http.ServeMux

	mu      sync.RWMutex
	records []*Record // oldest first
	saved   map[string]Saved
}

// NewRecorder makes a Recorder. inspect.Info{} is enough: the page then has
// the stages of core, and shows no commits. status can be nil. It is called for each
// GET /updates, so its line can change while the app runs.
func NewRecorder(info Info, status func() string) *Recorder {
	if len(info.Catalogue.Stages) == 0 {
		info.Catalogue.Stages = Stages()
	}
	rec := &Recorder{info: info, status: status, start: time.Now().Format(time.RFC3339Nano), saved: map[string]Saved{}, mux: http.NewServeMux()}
	rec.routes()
	return rec
}

// Add keeps r under a new id, and returns the id. The caller must not change
// r after that.
func (rec *Recorder) Add(r Record) uint64 {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	r.Version, r.ID = Version, lastID.Add(1)
	if len(rec.records) == maxRecords {
		rec.records = slices.Delete(rec.records, 0, 1)
	}
	rec.records = append(rec.records, &r)
	return r.ID
}

// Save keeps a set of records under a name, for GET /saved/{name}.
func (rec *Recorder) Save(name string, s Saved) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.saved[name] = s
}

func (rec *Recorder) find(id uint64) *Record {
	for _, r := range rec.records {
		if r.ID == id {
			return r
		}
	}
	return nil
}

// get returns a copy of a record. addBrowser never changes a value that a
// copy shares, so the caller can use the copy without the lock.
func (rec *Recorder) get(id uint64) (Record, bool) {
	rec.mu.RLock()
	defer rec.mu.RUnlock()
	if r := rec.find(id); r != nil {
		return *r, true
	}
	return Record{}, false
}

func (rec *Recorder) updates() Updates {
	u := Updates{Start: rec.start, List: []Summary{}}
	if rec.status != nil {
		u.Status = rec.status()
	}
	rec.mu.RLock()
	defer rec.mu.RUnlock()
	for _, r := range rec.records {
		u.List = append(u.List, Summary{ID: r.ID, Title: r.Title})
	}
	return u
}

func (rec *Recorder) contract() Contract {
	c := Contract{Version: Version, Lines: Lines(), Release: release, Info: rec.info}
	rec.mu.RLock()
	defer rec.mu.RUnlock()
	c.Saved = slices.Sorted(maps.Keys(rec.saved))
	return c
}

var release = func() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return releaseOf(info)
}()

var tag = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

// releaseOf returns the release of core that a program has in it. It is empty
// for a local copy of core, whose code is not at a public address.
func releaseOf(info *debug.BuildInfo) string {
	for _, dep := range info.Deps {
		if dep.Path == "github.com/livetemplate/livetemplate" && dep.Replace == nil && tag.MatchString(dep.Version) {
			return dep.Version
		}
	}
	return ""
}

var linePaths = func() map[string]bool {
	paths := map[string]bool{}
	for _, l := range Lines() {
		paths[l.Path] = true
	}
	return paths
}()

var (
	errConflict = errors.New("the server recorded this part")
	errNoLine   = errors.New("no line of the contract has this part")
)

// addBrowser puts the parts of b that have a value into the record, with the
// source client. The browser can write its own part again, but not a part
// from another source. If one part is refused, the record does not change.
func (rec *Recorder) addBrowser(id uint64, b Record) (found bool, err error) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	old := rec.find(id)
	if old == nil {
		return false, nil
	}
	r := *old
	r.Stages = maps.Clone(old.Stages)
	if r.Stages == nil {
		r.Stages = map[string]Stage{}
	}
	err = cmp.Or(
		fill("Number", &r.Number, b.Number), fill("Slots", &r.Slots, b.Slots), fill("Sizes", &r.Sizes, b.Sizes),
		fill("Unchanged", &r.Unchanged, b.Unchanged), fill("Before", &r.Before, b.Before), fill("After", &r.After, b.After),
		fill("Correct", &r.Correct, b.Correct), fill("Verdict", &r.Verdict, b.Verdict), fill("Fault", &r.Fault, b.Fault),
		fill("Extra", &r.Extra, b.Extra),
	)
	for id, bs := range b.Stages {
		path := "Stages." + id
		s := r.Stages[id]
		s.Rules = maps.Clone(s.Rules)
		if s.Rules == nil {
			s.Rules = map[string]Part[[]Decision]{}
		}
		err = cmp.Or(err, fill(path+".Data", &s.Data, bs.Data), fill(path+".Check", &s.Check, bs.Check))
		for list, ds := range bs.Rules {
			l := s.Rules[list]
			err = cmp.Or(err, fill(path+".Rules."+list, &l, ds))
			if l.Source != "" {
				s.Rules[list] = l
			}
		}
		if s.Data.Source != "" || s.Check.Source != "" || len(s.Rules) > 0 {
			r.Stages[id] = s
		}
		if err != nil {
			break
		}
	}
	if err == nil {
		*old = r
	}
	return true, err
}

// fill puts src into dst, which is the part at path.
func fill[T any](path string, dst *Part[T], src Part[T]) error {
	if src.Value == nil && !src.None {
		return nil
	}
	if !linePaths[path] {
		return fmt.Errorf("%s: %w", path, errNoLine)
	}
	if dst.Source != "" && dst.Source != SourceClient {
		return fmt.Errorf("%s: %w", path, errConflict)
	}
	*dst = src
	dst.Source = SourceClient
	return nil
}
