package inspect

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"time"
)

// Limits of what a browser can send. Each user of the app can send it.
const (
	MaxAnswer  = 8 << 20 // bytes of one answer
	maxWaiting = 10      // answers that wait for the comparison
	maxText    = 1000    // bytes of a path or a reason
	maxPlaces  = 10000   // rules, kept places or changes in one answer
	maxShown   = 3       // differences in a record
)

// answerTime is how long a record waits for its browser.
var answerTime = 5 * time.Second

// answer is what the client did with one update, in the form in which it sends
// it. Without Before, the page before is the page after of the answer Last.
type answer struct {
	Number uint64
	Page   string // a random id for each load of the page
	Last   uint64
	Before *string
	After  string
	Patch  []PatchChange
	Rules  map[string][]Decision
	Kept   []Kept
}

// PatchData is the Data of the stage patch.
type PatchData struct{ Changes []PatchChange }

// PatchChange is one change of the page, as a MutationObserver reports it.
// Target is an element, such as li[data-key=2].
type PatchChange struct {
	Type    string   `json:"type"`
	Target  string   `json:"target"`
	Attr    string   `json:"attr,omitempty"`
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
}

// waiting is a record that is not complete.
type waiting struct {
	r *Record
	// from is the only connection or session that can answer, or empty when no
	// browser can.
	from           string
	sent, answered bool
	ready          bool // the record has the browser's part, or gets none
	timer          *time.Timer
}

// SetCompare sets the function that compares the correct page with the page in
// the browser. WithInspect sets it.
func (rec *Recorder) SetCompare(fn func(correct, after string, kept []Kept) []Difference) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.compare = fn
}

// Sent says that the browser has the message. The record is then complete when
// the browser answered.
func (rec *Recorder) Sent(id uint64) {
	rec.mu.Lock()
	w, ok := rec.started[id]
	if ok {
		w.sent = true
		ok = w.ready || w.from == ""
		if !ok {
			note := fmt.Sprintf("The browser did not answer in %d seconds.", answerTime/time.Second)
			w.timer = time.AfterFunc(answerTime, func() { rec.NoAnswer(id, note) })
		}
	}
	rec.mu.Unlock()
	if ok {
		rec.Complete(id)
	}
}

// NoAnswer completes a record for which no browser answers. note says why.
func (rec *Recorder) NoAnswer(id uint64, note string) {
	rec.Change(id, func(r *Record) { r.noVerdict(note) })
	rec.Complete(id)
}

func (r *Record) noVerdict(note string) {
	r.Verdict, r.Note = Part[string]{Source: SourceCore, None: true}, note
}

// Gone says that a connection closed, so its browser sends no more answers.
func (rec *Recorder) Gone(from string) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.later(func() { rec.gone(from) }) // after the answers that came before
}

func (rec *Recorder) gone(from string) {
	rec.mu.Lock()
	var sent []uint64
	for id, w := range rec.started {
		if w.from != from || w.ready {
			continue
		}
		w.ready = true
		w.r.noVerdict("The connection closed before the browser answered.")
		if w.sent {
			sent = append(sent, id)
		}
	}
	maps.DeleteFunc(rec.pages, func(_ string, p lastPage) bool { return p.from == from })
	rec.mu.Unlock()
	slices.Sort(sent)
	for _, id := range sent {
		rec.Complete(id)
	}
}

// Answer takes the message of a browser about an update. from must be the one
// that Start got. Another goroutine reads it, so the connection does not wait
// for the comparison.
func (rec *Recorder) Answer(from string, message []byte) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if from != "" && len(message) <= MaxAnswer && len(rec.work) < maxWaiting {
		rec.later(func() { rec.readAnswer(from, message) })
	}
}

// later does the work of the browsers in one goroutine, in order. The caller
// holds the lock.
func (rec *Recorder) later(fn func()) {
	rec.work = append(rec.work, fn)
	if rec.working {
		return
	}
	rec.working = true
	go func() {
		for {
			rec.mu.Lock()
			if len(rec.work) == 0 {
				rec.working = false
				rec.mu.Unlock()
				return
			}
			next := rec.work[0]
			rec.work = rec.work[1:]
			rec.mu.Unlock()
			next()
		}
	}()
}

// readAnswer completes a record with the browser's part. Nothing in it is
// trusted: an answer with one wrong part changes no record.
func (rec *Recorder) readAnswer(from string, message []byte) {
	var m struct{ Data answer }
	if json.Unmarshal(message, &m) != nil {
		return
	}
	a := m.Data
	rules, ok := rec.patchRules(a)
	if !ok {
		return
	}
	patch, err := json.Marshal(PatchData{Changes: append([]PatchChange{}, a.Patch...)})
	if err != nil {
		return
	}

	rec.mu.Lock()
	w, ok := rec.started[a.Number]
	if !ok || w.from != from || w.answered || w.ready {
		rec.mu.Unlock()
		return
	}
	w.answered = true
	if a.Before == nil {
		if last, ok := rec.pages[a.Page]; ok && last.number == a.Last && last.from == from {
			a.Before = &last.after
		}
	}
	if _, known := rec.pages[a.Page]; !known && len(rec.pages) >= maxRecords {
		rec.forgetOldestPage()
	}
	rec.pages[a.Page] = lastPage{from, a.Number, a.After}
	r, compare := *w.r, rec.compare
	rec.mu.Unlock()

	r.verdict(a, compare)

	rec.mu.Lock()
	w, ok = rec.started[a.Number]
	if !ok { // the time was over
		rec.mu.Unlock()
		return
	}
	w.r.Verdict, w.r.Note, w.r.Differences, w.r.Kept = r.Verdict, r.Note, r.Differences, a.Kept
	w.r.After = fromClient(a.After)
	w.r.Before = Part[string]{Source: SourceClient, None: true}
	if a.Before != nil {
		w.r.Before = fromClient(*a.Before)
	}
	stages := map[string]Stage{"patch": {Data: fromClient(json.RawMessage(patch)), Rules: rules}}
	maps.Copy(stages, w.r.Stages)
	w.r.Stages = stages
	w.ready = true
	sent := w.sent
	rec.mu.Unlock()
	if sent {
		rec.Complete(a.Number)
	}
}

// lastPage is the page after the last answer from one load of the page.
type lastPage struct {
	from   string
	number uint64
	after  string
}

func (rec *Recorder) forgetOldestPage() {
	oldest, number := "", ^uint64(0)
	for id, p := range rec.pages {
		if p.number < number {
			oldest, number = id, p.number
		}
	}
	delete(rec.pages, oldest)
}

func fromClient[T any](v T) Part[T] { return Part[T]{Source: SourceClient, Value: &v} }

// verdict compares the pages.
func (r *Record) verdict(a answer, compare func(correct, after string, kept []Kept) []Difference) {
	for _, d := range a.Rules["z"] {
		if d.Rule == "z2" && d.Applied {
			r.noVerdict("The browser changes its page at a later update, because the focus is in a field with suggestions.")
			return
		}
	}
	if compare == nil || r.Correct.Value == nil {
		r.noVerdict("There is no correct page to compare with.")
		return
	}
	r.Differences = compare(*r.Correct.Value, a.After, a.Kept)
	bytes := 0
	if r.Sizes.Value != nil {
		for _, s := range *r.Sizes.Value {
			bytes += s.Bytes
		}
	}
	verdict := VerdictCorrect
	switch {
	case len(r.Differences) > 0:
		verdict = VerdictWrong
		r.Differences = r.Differences[:min(len(r.Differences), maxShown)]
	case r.Unchanged.Value != nil && *r.Unchanged.Value*2 > bytes:
		verdict = VerdictTooLarge
	}
	r.Verdict = Part[string]{Source: SourceCore, Value: &verdict}
}

var (
	slotPath = regexp.MustCompile(`^(Page|\d+(\["([^"\\]|\\.)*"\])?(\.\d+(\["([^"\\]|\\.)*"\])?)*)$`)
	pageID   = regexp.MustCompile(`^[a-z0-9]{1,32}$`)
	keptFor  = []string{"focus", "guard", "popover", "datalist", "page"}
)

// patchRules checks an answer, and gives its decisions with the code of the
// client that decided them.
func (rec *Recorder) patchRules(a answer) (map[string]Part[[]Decision], bool) {
	places := len(a.Patch) + len(a.Kept)
	for _, ds := range a.Rules {
		places += len(ds)
	}
	if places > maxPlaces || !pageID.MatchString(a.Page) {
		return nil, false
	}
	for _, k := range a.Kept {
		if len(k.Path) > maxText || len(k.Attr) > maxText || !slices.Contains(keptFor, k.Because) {
			return nil, false
		}
	}
	code := map[string]Location{} // by rule
	lists := map[string]string{}
	for _, s := range rec.info.Catalogue.Stages {
		if s.ID != "patch" {
			continue
		}
		for _, l := range s.Lists {
			for _, r := range l.Rules {
				code[r.ID], lists[r.ID] = r.Code, l.ID
			}
		}
	}
	out := map[string]Part[[]Decision]{}
	for _, list := range []string{"y", "z"} {
		ds := a.Rules[list]
		if len(ds) == 0 {
			out[list] = Part[[]Decision]{Source: SourceClient, None: true}
			continue
		}
		clean := make([]Decision, len(ds))
		for i, d := range ds {
			if lists[d.Rule] != list || len(d.At) > maxText || !slotPath.MatchString(d.At) || len(d.Because) > maxText {
				return nil, false
			}
			clean[i] = Decision{Rule: d.Rule, At: d.At, Applied: d.Applied, Because: d.Because, Code: code[d.Rule]}
		}
		out[list] = fromClient(clean)
	}
	for list := range a.Rules {
		if list != "y" && list != "z" {
			return nil, false
		}
	}
	return out, true
}
