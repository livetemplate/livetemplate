package inspect

import (
	"cmp"
	"maps"
	"slices"
	"time"
)

// SlowMount is the time from which a Mount without Async has a mark.
const SlowMount = 100 * time.Millisecond

// Action is one action method of a handler, which a browser can send.
type Action struct {
	Template, Controller, Name string
	Guard                      bool // the handler has WithActionGuard
	Runs, NotOffered           int  // NotOffered counts the runs from a page without the action
}

// Mount is the Mount of one handler.
type Mount struct {
	Template, Controller string
	Runs                 int
	Last, Slowest        time.Duration
	Async                bool // the last run called Async
	Slow                 bool // a run took longer than SlowMount and called no Async
}

// App is what GET /app gives.
type App struct {
	Actions []Action
	Mounts  []Mount
}

// Handler names one handler of an app.
type Handler struct{ Template, Controller string }

type app struct {
	actions map[Handler]map[string]*Action
	mounts  map[Handler]*Mount
	offered map[string]map[string]bool // by browser: the actions of its page
}

// maxBrowsers bounds the pages that a Recorder knows the actions of.
const maxBrowsers = 256

// SetActions keeps the action methods of a handler.
func (rec *Recorder) SetActions(h Handler, names []string, guard bool) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.keep == 0 {
		return
	}
	actions := map[string]*Action{}
	for _, name := range names {
		actions[name] = &Action{Template: h.Template, Controller: h.Controller, Name: name, Guard: guard}
	}
	if rec.app.actions == nil {
		rec.app.actions = map[Handler]map[string]*Action{}
	}
	rec.app.actions[h] = actions
}

// Offers keeps which actions the page of a browser offers now.
func (rec *Recorder) Offers(browser string, names map[string]bool) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.keep == 0 || browser == "" {
		return
	}
	if rec.app.offered == nil || rec.app.offered[browser] == nil && len(rec.app.offered) >= maxBrowsers {
		rec.app.offered = map[string]map[string]bool{}
	}
	rec.app.offered[browser] = names
}

// Ran counts an action that a browser sent to a template. If the Recorder does
// not know the page of the browser, it counts the run and says nothing about the
// page.
func (rec *Recorder) Ran(browser, template, name string) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	names, knows := rec.app.offered[browser]
	for h, actions := range rec.app.actions {
		if a := actions[name]; a != nil && h.Template == template {
			a.Runs++
			if knows && !names[name] {
				a.NotOffered++
			}
		}
	}
}

// Mounted keeps the time of one Mount.
func (rec *Recorder) Mounted(h Handler, took time.Duration, async bool) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.keep == 0 {
		return
	}
	if rec.app.mounts == nil {
		rec.app.mounts = map[Handler]*Mount{}
	}
	m := rec.app.mounts[h]
	if m == nil {
		m = &Mount{Template: h.Template, Controller: h.Controller}
		rec.app.mounts[h] = m
	}
	m.Runs++
	m.Last, m.Slowest, m.Async = took, max(m.Slowest, took), async
	m.Slow = m.Slow || took > SlowMount && !async
}

// appNow gives a copy, sorted.
func (rec *Recorder) appNow() App {
	rec.mu.RLock()
	defer rec.mu.RUnlock()
	out := App{Actions: []Action{}, Mounts: []Mount{}}
	for _, actions := range rec.app.actions {
		for _, a := range actions {
			out.Actions = append(out.Actions, *a)
		}
	}
	for m := range maps.Values(rec.app.mounts) {
		out.Mounts = append(out.Mounts, *m)
	}
	slices.SortFunc(out.Actions, func(a, b Action) int {
		return cmp.Or(cmp.Compare(a.Template, b.Template), cmp.Compare(a.Controller, b.Controller), cmp.Compare(a.Name, b.Name))
	})
	slices.SortFunc(out.Mounts, func(a, b Mount) int {
		return cmp.Or(cmp.Compare(a.Template, b.Template), cmp.Compare(a.Controller, b.Controller))
	})
	return out
}
