package inspect

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/livetemplate/livetemplate/internal/util"
)

// Limits of what a browser can send. Each user of the app can send it.
const (
	MaxAnswer  = 8 << 20       // bytes of one answer
	maxWaiting = 4 * MaxAnswer // bytes of the answers that nobody read yet
	maxPages   = 16 << 20      // bytes of the pages for the next page before
	maxText    = 10_000        // bytes of a path or a reason
	maxPlaces  = 20_000        // rules, kept places and changes in one answer: the client sends up to 17,000
	maxShown   = 3             // differences in a record
	maxExcerpt = 80            // characters of a value in a check
)

// answerTime is how long a record waits for its browser.
var answerTime = 5 * time.Second

// answer is what the client did with one update, in the form in which it sends
// it. Without Before, the page before is the page after of the answer Last.
type answer struct {
	Number  uint64
	Page    string                           // a random id for each load of the page
	None    string                           // why the client sends no page
	Failed  *struct{ Stage, Because string } // the stage of the client that stopped with an error
	Changes json.RawMessage                  // the tree of the message, as Decode gave it
	Tree    json.RawMessage                  // the browser copy after Merge
	HTML    *string                          // what Render writes for Tree, with all rows
	// TreeBefore is the browser copy before Merge. Without it, it is the Tree of the answer Last.
	TreeBefore json.RawMessage
	Last       uint64
	Before     *string
	After      string
	Patch      few[PatchChange]
	LeftOut    int
	Rules      map[string]few[Decision]
	Kept       few[Kept]
}

// notes say why a client sends no page.
var notes = map[string]string{
	"size":    "The page in the browser is larger than 8 MiB.",
	"repair":  "The browser left out this update, because an earlier one failed. It waits for the full page.",
	"private": "The page in the browser is in an element with data-lvt-redact.",
}

// few is a list with a limit. It stops to read a longer one, which can take a
// hundred times the memory of its text.
type few[T any] []T

func (l *few[T]) UnmarshalJSON(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil || t == nil {
		return err
	} else if t != json.Delim('[') {
		return errors.New("not a list")
	}
	for d.More() {
		if len(*l) >= maxPlaces {
			return errors.New("too many places")
		}
		var v T
		if err := d.Decode(&v); err != nil {
			return err
		}
		*l = append(*l, v)
	}
	return nil
}

// PatchData is the Data of the stage patch.
type PatchData struct {
	Changes []PatchChange
	LeftOut int `json:",omitempty"` // changes that the client did not send
}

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
	from  string
	sent  bool
	ready bool // the record has the browser's part, or gets none
	// failed is the stage of the client that stopped with an error.
	failed *Cause
	timer  *time.Timer
}

// browser is the work for one connection or session. Each has its own
// goroutine while there is work, so that nobody waits for the page of another
// one.
type browser struct {
	work    []func()
	answers int // in work
	bytes   int // of the answers
}

// Compare compares the correct page with the page in the browser. It gives an
// error when it cannot read one of them.
type Compare func(correct, after string, kept []Kept) ([]Difference, error)

// SetCompare sets the function that makes the verdict. WithInspect sets it.
func (rec *Recorder) SetCompare(fn Compare) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.compare = fn
}

// SetCompareTrees sets the function that makes the check of merge. Both trees are JSON,
// and want is the new tree on the server. WithInspect sets it.
func (rec *Recorder) SetCompareTrees(fn func(got, want json.RawMessage) Check) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.compareTrees = fn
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

// NoAnswer completes a record for which no browser answers. note says why. A
// record with an answer keeps it.
func (rec *Recorder) NoAnswer(id uint64, note string) {
	rec.mu.Lock()
	if w, ok := rec.started[id]; ok && !w.ready {
		w.ready = true
		w.r.noVerdict(note)
	}
	rec.mu.Unlock()
	rec.Complete(id)
}

func (r *Record) noVerdict(note string) {
	r.Verdict, r.Note = Part[string]{Source: SourceCore, None: true}, strings.TrimSpace(note+" "+r.Note)
}

// Gone says that a connection closed, so its browser sends no more answers.
func (rec *Recorder) Gone(from string) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.later(from, 0, func() { rec.gone(from) }) // after the answers that came before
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
	rec.forgetPages(func(k pageKey) bool { return k.from == from })
	rec.mu.Unlock()
	slices.Sort(sent)
	for _, id := range sent {
		rec.Complete(id)
	}
}

// Answer takes the message of a browser about an update. from must be the one
// that Start got. Another goroutine reads it, so the connection does not wait
// for the comparison. A browser has one answer for each update that waits.
func (rec *Recorder) Answer(from string, message []byte) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	waiting := 0
	for _, w := range rec.started {
		if w.from == from && !w.ready {
			waiting++
		}
	}
	mine, all := 0, 0
	for name, b := range rec.browsers {
		all += b.bytes
		if name == from {
			mine = b.answers
		}
	}
	// One more, because an answer still counts for a moment after its record is
	// ready.
	if waiting > 0 && mine <= waiting && len(message) <= MaxAnswer && all+len(message) <= maxWaiting {
		rec.later(from, len(message), func() { rec.readAnswer(from, message) })
	}
}

// later does the work for one browser in order. size is the size of an answer,
// or 0. The caller holds the lock.
func (rec *Recorder) later(from string, size int, fn func()) {
	b, working := rec.browsers[from]
	if !working {
		b = &browser{}
		rec.browsers[from] = b
	}
	done := func() {}
	if size > 0 {
		b.answers, b.bytes = b.answers+1, b.bytes+size
		done = func() { b.answers, b.bytes = b.answers-1, b.bytes-size }
	}
	b.work = append(b.work, func() {
		fn()
		rec.mu.Lock()
		defer rec.mu.Unlock()
		done()
	})
	if working {
		return
	}
	go func() {
		for {
			rec.mu.Lock()
			if len(b.work) == 0 {
				delete(rec.browsers, from)
				rec.mu.Unlock()
				return
			}
			next := b.work[0]
			b.work = slices.Delete(b.work, 0, 1)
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
	rules, ok := rec.rulesOf(a)
	if !ok {
		return
	}
	patch, err := json.Marshal(PatchData{Changes: append([]PatchChange{}, a.Patch...), LeftOut: max(0, a.LeftOut)})
	if err != nil {
		return
	}

	rec.mu.Lock()
	w, ok := rec.started[a.Number]
	if !ok || w.from != from || w.ready {
		rec.mu.Unlock()
		return
	}
	key := pageKey{from, a.Page}
	if last, ok := rec.pages[key]; ok && a.Before == nil && last.number == a.Last {
		a.Before, a.TreeBefore = &last.after, last.tree
	}
	if a.None == "" {
		rec.keepPage(key, lastPage{a.Number, a.After, a.Tree})
	}
	r, compare, compareTrees := *w.r, rec.compare, rec.compareTrees
	rec.mu.Unlock()

	r.verdict(a, compare)
	merge := Part[Check]{Source: SourceCore, None: true}
	if built := r.Stages["build"].Data.Value; a.Tree != nil && built != nil && compareTrees != nil {
		var want BuildData
		if json.Unmarshal(*built, &want) == nil {
			c := compareTrees(a.Tree, want.Tree)
			merge.None, merge.Value = false, &c
		}
	}
	render, patched := Part[Check]{Source: SourceCore, None: true}, Part[Check]{Source: SourceCore, None: true}
	if a.HTML != nil && compare != nil {
		if correct := r.Correct.Value; correct != nil {
			render = pageCheck(compare, *correct, *a.HTML, a.Kept)
		}
		if a.None == "" {
			patched = pageCheck(compare, *a.HTML, a.After, a.Kept)
		}
	}

	rec.mu.Lock()
	w, ok = rec.started[a.Number]
	if !ok { // the time was over
		rec.mu.Unlock()
		return
	}
	w.r.Verdict, w.r.Note, w.r.Differences, w.r.Kept = r.Verdict, r.Note, r.Differences, a.Kept
	if a.Failed != nil {
		w.r.Note = strings.TrimSpace("The update failed in the browser, and the browser asked for the full page. " + w.r.Note)
		w.failed = &Cause{Stage: a.Failed.Stage, Because: a.Failed.Because}
	}
	none := Part[string]{Source: SourceClient, None: true}
	w.r.Before, w.r.After = none, none
	if a.None == "" {
		w.r.After = fromClient(a.After)
	}
	if a.Before != nil {
		w.r.Before = fromClient(*a.Before)
	}
	data := map[string]json.RawMessage{"patch": patch}
	if a.Changes != nil {
		data["decode"] = json.RawMessage(`{"Changes":` + string(a.Changes) + `}`)
	}
	if a.Tree != nil {
		before := a.TreeBefore
		if before == nil {
			before = json.RawMessage("null")
		}
		data["merge"] = json.RawMessage(`{"Before":` + string(before) + `,"After":` + string(a.Tree) + `}`)
	}
	if a.HTML != nil {
		if html, err := json.Marshal(RenderData{HTML: *a.HTML}); err == nil {
			data["render"] = html
		}
	}
	stages := map[string]Stage{}
	for id, r := range rules { // an older client sends the rules of fewer stages
		d := Part[json.RawMessage]{Source: SourceClient, None: true}
		if data[id] != nil {
			d = fromClient(data[id])
		}
		s := Stage{Data: d, Rules: r}
		switch id {
		case "merge":
			s.Check = merge
		case "render":
			s.Check = render
		case "patch":
			s.Check = patched
		}
		stages[id] = s
	}
	for id, s := range w.r.Stages {
		if mine := stages[id].Rules; mine != nil { // click and up: core has the data, and the client the rules
			maps.Copy(mine, s.Rules)
			s.Rules = mine
		}
		stages[id] = s
	}
	w.r.Stages = stages
	w.ready = true
	sent := w.sent
	rec.mu.Unlock()
	if sent {
		rec.Complete(a.Number)
	}
}

// pageCheck compares two pages for the check of a stage of the browser. It gives no
// check for a page that cannot be read.
func pageCheck(compare Compare, want, got string, kept []Kept) Part[Check] {
	differences, err := compare(want, got, kept)
	if err != nil {
		return Part[Check]{Source: SourceCore, None: true}
	}
	c := Check{OK: len(differences) == 0}
	if !c.OK {
		d := differences[0]
		show := func(s string) json.RawMessage {
			b, _ := json.Marshal(util.Excerpt(s, maxExcerpt))
			return b
		}
		c.At, c.Kind, c.Got, c.Want = d.Path, "html", show(d.Got), show(d.Want)
	}
	return Part[Check]{Source: SourceCore, Value: &c}
}

// lastPage is the page after the last answer from one load of a page.
type lastPage struct {
	number uint64
	after  string
	tree   json.RawMessage
}

type pageKey struct{ from, page string }

// keepPage keeps a page for the next answer. A browser has at most 4 pages, so
// that it does not push out the ones of the others.
func (rec *Recorder) keepPage(key pageKey, p lastPage) {
	if rec.keep == 0 { // a log does not show the page before
		return
	}
	rec.pages[key] = p
	forget := func(over func(n, bytes int) bool, of func(pageKey) bool) {
		for {
			n, bytes := 0, 0
			var oldest pageKey
			for k, q := range rec.pages {
				if !of(k) {
					continue
				}
				if n == 0 || q.number < rec.pages[oldest].number {
					oldest = k
				}
				n, bytes = n+1, bytes+len(q.after)+len(q.tree)
			}
			if n == 0 || !over(n, bytes) {
				return
			}
			delete(rec.pages, oldest)
		}
	}
	forget(func(n, _ int) bool { return n > 4 }, func(k pageKey) bool { return k.from == key.from })
	forget(func(n, bytes int) bool { return n > maxRecords || bytes > maxPages }, func(pageKey) bool { return true })
}

func (rec *Recorder) forgetPages(of func(pageKey) bool) {
	maps.DeleteFunc(rec.pages, func(k pageKey, _ lastPage) bool { return of(k) })
}

func fromClient[T any](v T) Part[T] { return Part[T]{Source: SourceClient, Value: &v} }

// verdict compares the pages.
func (r *Record) verdict(a answer, compare Compare) {
	if a.None != "" {
		r.noVerdict(notes[a.None])
		return
	}
	if compare == nil || r.Correct.Value == nil {
		r.noVerdict("There is no correct page to compare with.")
		return
	}
	differences, err := compare(*r.Correct.Value, a.After, a.Kept)
	if err != nil {
		r.noVerdict("The page cannot be compared: " + err.Error() + ".")
		return
	}
	r.Differences = differences
	size := 0
	if r.Sizes.Value != nil {
		for _, s := range *r.Sizes.Value {
			size += s.Bytes
		}
	}
	verdict := VerdictCorrect
	switch {
	case len(r.Differences) > 0:
		verdict = VerdictWrong
		r.Differences = r.Differences[:min(len(r.Differences), maxShown)]
	case r.Unchanged.Value != nil && *r.Unchanged.Value*2 > size:
		verdict = VerdictTooLarge
	}
	r.Verdict = Part[string]{Source: SourceCore, Value: &verdict}
}

var (
	slotPath = regexp.MustCompile(`^(Page|\d+(\["([^"\\]|\\.)*"\])?(\.\d+(\["([^"\\]|\\.)*"\])?)*)$`)
	element  = regexp.MustCompile(`^[a-zA-Z][\w.-]*$`)
	pageID   = regexp.MustCompile(`^[a-z0-9]{1,32}$`)
	keptFor  = []string{"focus", "guard", "page", "redact"}
)

// clientStages are the stages whose rules the client sends.
var clientStages = []string{"click", "up", "decode", "merge", "render", "patch"}

// rulesOf checks an answer, and gives its decisions by stage and list, with the
// code of the client that decided them. A list that the client did not send is
// not there.
func (rec *Recorder) rulesOf(a answer) (map[string]map[string]Part[[]Decision], bool) {
	places := len(a.Patch) + len(a.Kept)
	for _, ds := range a.Rules {
		places += len(ds)
	}
	if places > maxPlaces || !pageID.MatchString(a.Page) || a.None != "" && notes[a.None] == "" {
		return nil, false
	}
	for _, tree := range []json.RawMessage{a.Changes, a.Tree, a.TreeBefore} {
		if tree != nil && tree[0] != '{' {
			return nil, false
		}
	}
	if a.Failed != nil && (len(a.Failed.Because) > maxText || !slices.Contains([]string{"merge", "render", "patch"}, a.Failed.Stage)) {
		return nil, false
	}
	for _, k := range a.Kept {
		if len(k.Path) > maxText || len(k.Attr) > maxText || !slices.Contains(keptFor, k.Because) {
			return nil, false
		}
	}
	out, read := map[string]map[string]Part[[]Decision]{}, 0
	for _, s := range rec.info.Catalogue.Stages {
		if !slices.Contains(clientStages, s.ID) {
			continue
		}
		for _, l := range s.Lists {
			ds, sent := a.Rules[l.ID]
			if !sent {
				continue
			}
			read++
			list, ok := l.decisions(ds, s.ID == "click" || l.ID == "h")
			if !ok {
				return nil, false
			}
			if out[s.ID] == nil {
				out[s.ID] = map[string]Part[[]Decision]{}
			}
			out[s.ID][l.ID] = list
		}
	}
	return out, read == len(a.Rules) // each list of the answer is known
}

// decisions checks the decisions of a list. elements says that a decision can also name an
// element, such as form, in place of a slot.
func (l RuleList) decisions(ds []Decision, elements bool) (Part[[]Decision], bool) {
	if len(ds) == 0 {
		return Part[[]Decision]{Source: SourceClient, None: true}, true
	}
	clean := make([]Decision, len(ds))
	for i, d := range ds {
		r := slices.IndexFunc(l.Rules, func(r Rule) bool { return r.ID == d.Rule })
		known := slotPath.MatchString(d.At) || elements && element.MatchString(d.At)
		if r < 0 || len(d.At) > maxText || !known || len(d.Because) > maxText {
			return Part[[]Decision]{}, false
		}
		clean[i] = Decision{Rule: d.Rule, At: d.At, Applied: d.Applied, Because: d.Because, Code: l.Rules[r].Code}
	}
	return fromClient(clean), true
}

func (r *Record) isWrong() bool { return r.Verdict.Value != nil && *r.Verdict.Value == VerdictWrong }

// serverIsRight reports a wrong page of an update that passed each check of the server.
func (r *Record) serverIsRight() bool {
	passed := func(stage string) bool { c := r.Stages[stage].Check.Value; return c != nil && c.OK }
	return r.isWrong() && passed("diff") && passed("encode")
}

// browserStages are the stages of the browser that have a check, in their order, and
// what it says that the check failed.
var browserStages = []struct{ id, failed string }{
	{"merge", "The browser copy is not the new tree on the server"},
	{"render", "The HTML from Render is not the correct page"},
	{"patch", "The page in the browser is not the HTML from Render"},
}

// browserFault names the stage of the browser that made a wrong page, when no check of
// the server failed. If none is known, the reason is not known: the fault is in an earlier
// update.
func (r *Record) browserFault(failed *Cause) {
	r.Stages = maps.Clone(r.Stages) // the caller can have the map too
	failedCheck := func(id string) bool {
		c := r.Stages[id].Check.Value
		return c != nil && !c.OK
	}
	earlier := []string{"diff", "encode"}
	var first *Cause
	for _, stage := range browserStages {
		if s := r.Stages[stage.id]; failedCheck(stage.id) {
			check := *s.Check.Value
			if i := slices.IndexFunc(earlier, failedCheck); i >= 0 {
				check.Follows = earlier[i]
				s.Check.Value = &check
				r.Stages[stage.id] = s
			}
			if first == nil {
				first = &Cause{Stage: stage.id, Because: stage.failed + " at " + check.At + "."}
			}
		}
		earlier = append(earlier, stage.id)
	}
	switch {
	case !r.isWrong() || !r.Fault.None:
	case failed != nil:
		r.Fault = fromClient(*failed)
	case first != nil && r.Earlier == 0:
		r.Fault = Part[Cause]{Source: SourceCore, Value: first}
	default:
		r.Fault = Part[Cause]{}
	}
}
