package livetemplate

import (
	"runtime"
	"slices"
	"sync"

	"github.com/livetemplate/livetemplate/internal/session"
)

// pageTopics is what the methods of one page subscribed to. If the same call of Subscribe
// runs again in a later Mount, only its new topics stay. So after a link from room 1 to
// room 2, the page no longer has room 1. A call that does not run changes nothing, because
// core cannot see why, and an app can subscribe one time only:
//
//	if !s.Joined { ... }
//
// A topic of OnConnect, of an action or of an Async that ends after Mount stays until
// Unsubscribe.
type pageTopics struct {
	conn *session.Connection // nil over HTTP, where a page has no topics
	mu   sync.Mutex
	run  uint32 // a new number for each start and each end of Mount
	next int    // where to look first, because each Mount usually asks in the same order
	asks []topicAsk
}

// topicAsk is one topic of one call.
type topicAsk struct {
	topic string // "" says only that the call ran
	call  uint64 // of Subscribe in Mount, or 0
	depth uint8  // how many places call has
	since uint32 // the first Mount that asked
	last  uint32 // the last Mount that asked
	left  bool   // the Mount that runs called Unsubscribe
}

// begin is for the start of a Mount. It returns the number of its run.
func (t *pageTopics) begin() uint32 {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.run++
	t.next = 0
	return t.run
}

// endMount is for the end of a Mount, with its work if that ran inside. After an error, the
// page keeps the topics that it had before. New topics came at once and old ones go here, so
// a topic that stays has no gap.
func (h *liveHandler) endMount(t *pageTopics, worked bool) {
	t.mu.Lock()
	var off []string
	if worked {
		off = h.dropTopics(t, func(a topicAsk) bool {
			return a.left || a.call != 0 && a.last != t.run &&
				slices.ContainsFunc(t.asks, func(b topicAsk) bool { return b.call == a.call && b.last == t.run })
		})
	} else {
		off = h.dropTopics(t, func(a topicAsk) bool { return a.call != 0 && a.since == t.run })
		for i := range t.asks {
			t.asks[i].left = false
		}
	}
	t.run++
	t.mu.Unlock()
	h.relayTopicsOff(off)
}

// dropTopics takes asks away. It returns the topics that the connection then left. The caller
// has t.mu, and gives them to relayTopicsOff without it.
func (h *liveHandler) dropTopics(t *pageTopics, isOver func(topicAsk) bool) (off []string) {
	if !slices.ContainsFunc(t.asks, isOver) { // as after most Mounts
		return nil
	}
	var over []string
	kept := make([]topicAsk, 0, len(t.asks)) // isOver looks at t.asks, so they stay until the end
	for _, a := range t.asks {
		if isOver(a) {
			over = append(over, a.topic)
		} else {
			kept = append(kept, a)
		}
	}
	t.asks = kept
	for _, topic := range over {
		if topic != "" && !slices.ContainsFunc(t.asks, func(a topicAsk) bool { return a.topic == topic }) &&
			h.registry.UnsubscribeConnectionFromTopic(t.conn, topic) {
			off = append(off, topic)
		}
	}
	return off
}

// find gives the place of an ask, or -1.
func (t *pageTopics) find(topic string, call uint64) int {
	for n := range t.asks {
		i := (t.next + n) % len(t.asks)
		if a := &t.asks[i]; a.call == call && a.topic == topic {
			t.next = i + 1
			return i
		}
	}
	return -1
}

// has reports whether the page has topic, itself or by a pattern.
func (t *pageTopics) has(topic string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.ContainsFunc(t.asks, func(a topicAsk) bool {
		return a.topic == topic || isPatternTopic(a.topic) && segmentMatch(a.topic, topic)
	})
}

// mountFrame is where Context.called calls a method of the app.
var mountFrame = func() uintptr {
	var pc [1]uintptr
	_ = new(Context).called("", func() error { runtime.Callers(2, pc[:]); return nil })
	return pc[0]
}()

// mountEntry is what comes before mountFrame if core calls Mount of a controller.
var mountEntry = func() []uintptr {
	var probe mountProbe
	_, _ = callMount(&probe, 0, new(Context))
	return probe.stack[:max(slices.Index(probe.stack[:], mountFrame), 0)]
}()

type mountProbe struct{ stack [16]uintptr }

func (p *mountProbe) Mount(s int, _ *Context) (int, error) {
	runtime.Callers(2, p.stack[:])
	return s, nil
}

// subscribeCall names the call of Subscribe by its place in the code, and by the places of
// its callers up to Mount. So two calls of a helper of the app are two calls. depth is the
// number of these places. The caller has t.mu.
//
// Each place costs time, and most of it is for the code of core below Mount. So it first
// reads only as many places as the known calls have.
func (t *pageTopics) subscribeCall() (call uint64, depth uint8) {
	const caller = 4 // of Subscribe, for runtime.Callers
	var stack [32]uintptr
	for _, a := range t.asks {
		depth = max(depth, a.depth)
	}
	if depth > 0 {
		places := stack[:runtime.Callers(caller, stack[:depth])]
		for n := range t.asks {
			a := &t.asks[(t.next+n)%len(t.asks)]
			if a.call != 0 && int(a.depth) <= len(places) && callOf(places[:a.depth]) == a.call {
				return a.call, a.depth
			}
		}
	}
	places := stack[:runtime.Callers(caller, stack[:])]
	if end := slices.Index(places, mountFrame); end >= 0 {
		places = places[:end]
		if app := end - len(mountEntry); app > 0 && slices.Equal(places[app:], mountEntry) {
			places = places[:app]
		}
	}
	return callOf(places), uint8(len(places))
}

func callOf(places []uintptr) uint64 {
	var call uint64
	for _, pc := range places {
		call = (call ^ uint64(pc)) * 1099511628211 // as FNV-1a
	}
	return max(call, 1)
}
