package livetemplate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/livetemplate/livetemplate/internal/session"
	"github.com/livetemplate/livetemplate/pubsub"
)

// Reads says that the page of ctx shows rows of set. where are pairs of a field and its
// value. A store calls it before its query. In a ctx that is of no page, it does nothing.
//
// Reads counts in Mount and in the work that Mount starts with Async. When Changed concerns
// what Mount read, core runs Mount again and sends the difference. A Mount that does not
// read a set again no longer waits for it.
//
// where must have an even number of strings, else the page reads the whole set.
// Only equal values filter. For each other filter, leave the field out.
func Reads(ctx context.Context, set string, where ...string) {
	if m, ok := ctx.Value(readerKey{}).(*reader); ok && m.mounts.Load() {
		m.of.read(newReadKey(set, where))
	}
}

// Changed says that rows of set changed. A store calls it after the commit, with each row as
// it was and as it is. Without rows, it concerns each page that reads set.
//
// A row without a filtered field concerns each page that filters by that field.
// Call Changed after the commit. A change that a Mount cannot read yet gets lost.
// With ctx of the page, an action gets an answer that has its own change.
func Changed(ctx context.Context, set string, rows ...map[string]string) {
	c := rowChange{Set: set, Depth: 1}
	if len(rows) <= maxRows {
		for _, row := range rows {
			hashed := make(map[string]string, len(row))
			for field, value := range row {
				hashed[field] = hashValue(value)
			}
			c.Rows = append(c.Rows, hashed)
		}
	}
	m, _ := ctx.Value(readerKey{}).(*reader)
	if m != nil {
		c.Depth = m.depth + 1
	}
	if c.Depth > maxRefreshes {
		slog.Warn("A change was dropped, because three refreshes in a row each changed data. Does a Mount write at each run?",
			slog.String("component", "live_handler"), slog.String("set", set))
		return
	}
	if m != nil && !m.mounts.Load() && m.of.reading(c) {
		m.wrote.Store(true)
	}
	everyRead.wake(c)
	publishChange(c)
}

// changedTopic is the topic on which the servers tell each other of changes. A broadcaster
// also sends it without a change, after it can have lost some. pubsub has the same name.
const changedTopic = "lvt:changed"

// publishChange sends c to the other servers, one time through each broadcaster. It has no
// value of a row, only its hash.
func publishChange(c rowChange) {
	var sent []pubsub.TopicActionBroadcaster
	for _, h := range thisProcess.all() {
		tab, ok := h.config.PubSubBroadcaster.(pubsub.TopicActionBroadcaster)
		if !ok || reflect.TypeOf(tab).Comparable() && slices.Contains(sent, tab) {
			continue
		}
		sent = append(sent, tab)
		text, err := json.Marshal(c)
		if err == nil {
			err = called(pubSubCall, func() error {
				return tab.PublishToTopic(changedTopic, actionChanged, map[string]interface{}{"change": string(text)})
			})
		}
		logFailed(slog.LevelError, "Failed to tell the other servers of a change, so their pages stay old", err,
			slog.String("set", c.Set))
	}
}

// changedElsewhere wakes the pages of this server for a change of a different one. Without
// a change that it can read, it wakes all of them.
func changedElsewhere(data map[string]interface{}) {
	text, _ := data["change"].(string)
	var c rowChange
	if err := json.Unmarshal([]byte(text), &c); err != nil {
		everyRead.wakeAll()
		return
	}
	everyRead.wake(c)
}

const (
	// maxRefreshes is how many changes of a Mount can wake pages one after the other.
	maxRefreshes = 3
	// With more rows, a change names no row, so each page that reads the set wakes.
	maxRows = 100
	// The pause between two refreshes is three times the last Mount, and at least this.
	minPause = 100 * time.Millisecond
	// The longest pause after errors of Mount.
	maxRetryPause = 30 * time.Second
)

// hiddenPause is the pause between two refreshes of a page that the user does not see.
var hiddenPause = 30 * time.Second // a test changes it

// isGone reports whether the error of a Mount says that the user must not see the page.
func isGone(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrTopicForbidden)
}

// rowChange is one call of Changed. The other servers get it in this form.
type rowChange struct {
	Set   string              `json:"set"`
	Rows  []map[string]string `json:"rows,omitempty"` // field to the hash of its value
	Depth int32               `json:"depth"`          // how many refreshes in a row are before it, plus one
}

// hashValue is equal in each process, so two servers find the same pages.
func hashValue(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:8])
}

type readerKey struct{}

// reader is the method that runs, for Reads and Changed. Context.Value gives it.
type reader struct {
	of     *pageReads
	mounts atomic.Bool // Mount, or the work of Mount
	depth  int32       // of the change for which Mount runs, or 0
	wrote  atomic.Bool // an action changed what its own page reads
}

// readKey is one call of Reads. fields are the filtered fields, sorted, each with a zero
// byte. values are the hashes of their values, which all have the same length.
type readKey struct{ set, fields, values string }

func newReadKey(set string, where []string) readKey {
	k := readKey{set: set}
	if len(where)%2 != 0 {
		return k
	}
	pairs := slices.Collect(slices.Chunk(where, 2))
	slices.SortFunc(pairs, slices.Compare)
	for _, p := range pairs {
		k.fields += p[0] + "\x00"
		k.values += hashValue(p[1])
	}
	return k
}

// valuesIn gives what row has in fields. known is false if row does not have each of them.
func valuesIn(row map[string]string, fields string) (values string, known bool) {
	for f := range strings.SplitSeq(fields, "\x00") {
		if f == "" { // after the last zero byte
			break
		}
		v, ok := row[f]
		if !ok {
			return "", false
		}
		values += v
	}
	return values, true
}

// pageReads is what one page reads. Over HTTP it has no connection, and the index does not
// have it.
type pageReads struct {
	conn   *session.Connection
	mu     sync.Mutex
	keys   map[readKey]bool // true: the Mount that runs, or ran last, read it
	closed bool
	dirty  atomic.Int32 // the smallest depth of a change that Mount did not see, or 0

	// Only the loop of the page uses these.
	mark  int32         // that the last Mount took, or 0
	ended time.Time     // of the last Mount
	took  time.Duration // by the last Mount
	fails int           // refreshes in a row that failed
	timer *time.Timer   // until the pause ends
}

func (r *pageReads) read(k readKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	if r.keys == nil {
		r.keys = map[readKey]bool{}
	}
	if _, has := r.keys[k]; !has && r.conn != nil {
		everyRead.add(k, r)
	}
	r.keys[k] = true
}

// reading reports whether c concerns what the page reads.
func (r *pageReads) reading(c rowChange) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k := range r.keys {
		if k.set != c.Set {
			continue
		}
		if len(c.Rows) == 0 {
			return true
		}
		for _, row := range c.Rows {
			if values, known := valuesIn(row, k.fields); !known || values == k.values {
				return true
			}
		}
	}
	return false
}

// mount runs Mount of the page. Mount reads after each change that the page has now, so
// this takes its mark. again says that the mark is why Mount runs. What the page read
// before stays until a Mount works, so no change between the two gets lost.
func (r *pageReads) mount(h *liveHandler, state any, ctx *Context, again bool) (any, error) {
	m := &ctx.shared.page
	m.of = r
	m.mounts.Store(true)
	r.mark = r.dirty.Swap(0)
	if again {
		m.depth = r.mark
	}
	r.mu.Lock()
	for k := range r.keys {
		r.keys[k] = false
	}
	r.mu.Unlock()
	start := time.Now()
	next, err := h.mount(state, ctx)
	r.ended = time.Now()
	r.took = r.ended.Sub(start)
	switch {
	case err != nil:
		if r.mark != 0 {
			r.failed(r.mark)
		}
	default:
		r.forget()
		if len(ctx.pendingAsync) == 0 { // else the work can still fail
			r.fails = 0
		}
	}
	return next, err
}

// failed keeps the mark of a refresh that did not work, so that core tries again, with a
// longer pause each time.
func (r *pageReads) failed(mark int32) {
	if r.conn == nil {
		return
	}
	r.merge(mark)
	r.fails++
	r.kick()
}

// due reports whether the loop runs Mount now for the mark. If it is too early, it sets a
// timer, so no mark waits without a kick.
func (r *pageReads) due(hidden bool) bool {
	if r.dirty.Load() == 0 {
		return false
	}
	pause := max(3*r.took, minPause)
	if r.fails > 0 {
		pause = max(pause, min(minPause<<min(r.fails, 16), maxRetryPause))
	}
	if hidden {
		pause = max(pause, hiddenPause)
	}
	wait := time.Until(r.ended.Add(pause))
	if wait <= 0 {
		return true
	}
	if r.timer == nil {
		r.timer = time.AfterFunc(wait, r.kick)
	} else {
		r.timer.Reset(wait)
	}
	return false
}

// forget removes what the last Mount did not read.
func (r *pageReads) forget() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, now := range r.keys {
		if !now {
			delete(r.keys, k)
			if r.conn != nil {
				everyRead.remove(k, r)
			}
		}
	}
}

// workContext is the parent of the work of Mount, in which Reads counts as in Mount. depth
// is that of the Mount.
func (r *pageReads) workContext(parent context.Context, depth int32) context.Context {
	m := &reader{of: r, depth: depth}
	m.mounts.Store(true)
	return context.WithValue(parent, readerKey{}, m)
}

func (r *pageReads) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k := range r.keys {
		if r.conn != nil {
			everyRead.remove(k, r)
		}
	}
	r.keys, r.closed = nil, true
	if r.timer != nil {
		r.timer.Stop()
	}
}

// signal marks the page. Only the first mark since the last Mount wakes the loop.
func (r *pageReads) signal(depth int32) {
	if r.merge(depth) {
		r.kick()
	}
}

// merge keeps the smallest depth, and reports whether the page had no mark.
func (r *pageReads) merge(depth int32) (first bool) {
	for {
		old := r.dirty.Load()
		if old != 0 && old <= depth {
			return false
		}
		if r.dirty.CompareAndSwap(old, depth) {
			return old == 0
		}
	}
}

// kick makes the loop of the page look at its mark.
func (r *pageReads) kick() {
	r.conn.EnqueueDispatchMerged(&session.DispatchRequest{Action: actionChanged})
}

// readIndex finds the pages of a change without a look at each page: by set, then by the
// filtered fields, then by their values.
type readIndex struct {
	mu   sync.RWMutex
	sets map[string]map[string]map[string]map[*pageReads]struct{}
}

// everyRead has the pages of all handlers of the process, because Changed has none.
var everyRead = readIndex{sets: map[string]map[string]map[string]map[*pageReads]struct{}{}}

func (x *readIndex) add(k readKey, r *pageReads) {
	x.mu.Lock()
	defer x.mu.Unlock()
	shapes := x.sets[k.set]
	if shapes == nil {
		shapes = map[string]map[string]map[*pageReads]struct{}{}
		x.sets[k.set] = shapes
	}
	values := shapes[k.fields]
	if values == nil {
		values = map[string]map[*pageReads]struct{}{}
		shapes[k.fields] = values
	}
	if values[k.values] == nil {
		values[k.values] = map[*pageReads]struct{}{}
	}
	values[k.values][r] = struct{}{}
}

func (x *readIndex) remove(k readKey, r *pageReads) {
	x.mu.Lock()
	defer x.mu.Unlock()
	shapes := x.sets[k.set]
	values := shapes[k.fields]
	delete(values[k.values], r)
	if len(values[k.values]) == 0 {
		delete(values, k.values)
	}
	if len(values) == 0 {
		delete(shapes, k.fields)
	}
	if len(shapes) == 0 {
		delete(x.sets, k.set)
	}
}

// wakeAll is for changes that can be lost.
func (x *readIndex) wakeAll() {
	x.mu.RLock()
	defer x.mu.RUnlock()
	for _, shapes := range x.sets {
		for _, values := range shapes {
			for _, pages := range values {
				for r := range pages {
					r.signal(1)
				}
			}
		}
	}
}

func (x *readIndex) wake(c rowChange) {
	x.mu.RLock()
	defer x.mu.RUnlock()
	signal := func(pages map[*pageReads]struct{}) {
		for r := range pages {
			r.signal(c.Depth)
		}
	}
	for fields, values := range x.sets[c.Set] {
		all := len(c.Rows) == 0
		for _, row := range c.Rows {
			key, known := valuesIn(row, fields)
			if !known {
				all = true
				break
			}
			signal(values[key])
		}
		if all {
			for _, pages := range values {
				signal(pages)
			}
		}
	}
}
