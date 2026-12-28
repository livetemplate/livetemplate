package inspect

import (
	"cmp"
	"encoding/json"
	"maps"
	"net/http"
	"regexp"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// A Recorder keeps the last maxRecords records, and at most about maxBytes. A
// record holds whole pages, and an app can run for weeks.
const (
	maxRecords = 100
	maxBytes   = 64 << 20
)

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

	mu           sync.RWMutex
	started      map[uint64]*waiting // the records that are not complete
	records      []*Record           // oldest first
	saved        map[string]Saved
	template     map[string]Template
	keep         int // the number of records in the list
	bytes        int // of the records in the list
	log          func(Record)
	watch        []func(Record)
	compare      Compare
	compareTrees func(got, want json.RawMessage) Check
	browsers     map[string]*browser // those whose answers nobody read yet
	pages        map[pageKey]lastPage
	app          app // the actions and the Mounts of the handlers

	watching sync.Mutex // one call of a function in watch at a time
}

// NewRecorder makes a Recorder. inspect.Info{} is enough: the page then has
// the stages of core, and shows no commits. status can be nil. It is called for each
// GET /updates, so its line can change while the app runs.
func NewRecorder(info Info, status func() string) *Recorder {
	if len(info.Catalogue.Stages) == 0 {
		info.Catalogue.Stages = Stages()
	}
	if info.Catalogue.Compile.ID == "" {
		info.Catalogue.Compile = Compile()
	}
	rec := &Recorder{info: info, status: status, keep: maxRecords, start: time.Now().Format(time.RFC3339Nano), saved: map[string]Saved{}, template: map[string]Template{}, started: map[uint64]*waiting{}, pages: map[pageKey]lastPage{}, browsers: map[string]*browser{}, mux: http.NewServeMux()}
	rec.routes()
	return rec
}

// NextID gives the id of a record that comes later. The message to the browser
// has it as its number, so the message needs it before the record exists.
func (rec *Recorder) NextID() uint64 { return lastID.Add(1) }

// Add keeps a complete record under a new id, and returns the id. The caller
// must not change r after that.
func (rec *Recorder) Add(r Record) uint64 {
	r.ID = rec.NextID()
	rec.Start(r, "")
	rec.Complete(r.ID)
	return r.ID
}

// Start keeps a record that is not complete. Its id comes from NextID. from
// names the connection or the session whose browser can answer, or is empty.
// Change adds the rest. Sent, Gone or Complete ends the record, and nobody sees
// it before that.
func (rec *Recorder) Start(r Record, from string) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	r.Version = Version
	rec.started[r.ID] = &waiting{r: &r, from: from}
}

// Change changes a record between Start and Complete, and reports whether there
// is one. fn must not change what r.Stages has. It can put a new map in its
// place.
func (rec *Recorder) Change(id uint64, fn func(r *Record)) bool {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	w, ok := rec.started[id]
	if ok {
		fn(w.r)
	}
	return ok
}

// Complete puts a record into the list, and calls the functions of OnRecord
// with it.
func (rec *Recorder) Complete(id uint64) {
	rec.mu.Lock()
	w, ok := rec.started[id]
	if !ok {
		rec.mu.Unlock()
		return
	}
	delete(rec.started, id)
	if w.timer != nil {
		w.timer.Stop()
	}
	r := w.r
	r.browserFault(w.failed)
	// An update that waits for its browser can end after a later one.
	at, _ := slices.BinarySearchFunc(rec.records, id, func(r *Record, id uint64) int { return cmp.Compare(r.ID, id) })
	if rec.keep > 0 {
		rec.records = slices.Insert(rec.records, at, r)
		rec.bytes += r.weight()
	}
	old := 0
	for len(rec.records)-old > 1 && (len(rec.records)-old > rec.keep || rec.bytes > maxBytes) {
		rec.bytes -= rec.records[old].weight()
		old++
	}
	rec.records = slices.Delete(rec.records, 0, old)
	done, watch := *r, rec.watch
	if rec.log != nil {
		watch = append(slices.Clip(watch), rec.log)
	}
	rec.mu.Unlock()

	if len(watch) == 0 {
		return
	}
	rec.watching.Lock()
	defer rec.watching.Unlock()
	for _, fn := range watch {
		fn(done)
	}
}

// weight is about the number of bytes that a record holds.
func (r *Record) weight() int {
	n := 0
	for _, k := range r.Kept {
		n += 50 + len(k.Path) + len(k.Attr)
	}
	for _, d := range r.Differences {
		n += 50 + len(d.Path) + len(d.Got) + len(d.Want)
	}
	for _, p := range []Part[string]{r.Before, r.After, r.Correct} {
		if p.Value != nil {
			n += len(*p.Value)
		}
	}
	if r.Slots.Value != nil {
		for _, s := range *r.Slots.Value {
			n += 100 + len(s.ID) + len(s.Source) + len(s.Place.File)
		}
	}
	for _, s := range r.Stages {
		if s.Data.Value != nil {
			n += len(*s.Data.Value)
		}
		for _, l := range s.Rules {
			if l.Value != nil {
				for _, d := range *l.Value {
					n += 200 + len(d.At) + len(d.Because)
				}
			}
		}
	}
	return n
}

// OnRecord adds a function that gets each complete record, one at a time. It
// runs in the goroutine that completes the record, so it must be fast, and it
// must not change the record.
func (rec *Recorder) OnRecord(fn func(Record)) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.watch = append(slices.Clip(rec.watch), fn)
}

// Records returns the complete records that the Recorder keeps, oldest first.
// A test reads them here.
func (rec *Recorder) Records() []Record {
	rec.mu.RLock()
	defer rec.mu.RUnlock()
	out := make([]Record, len(rec.records))
	for i, r := range rec.records {
		out[i] = *r
	}
	return out
}

// SetTemplate keeps what Compile did with a template, for GET /templates/{name}. A
// template with the same name takes the place of the one before.
func (rec *Recorder) SetTemplate(t Template) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.keep > 0 {
		rec.template[t.Name] = t
	}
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

// get returns a copy of a record. Nothing changes a value that a copy shares,
// so the caller can use the copy without the lock.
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
