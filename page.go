package livetemplate

import (
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/diff"
	"github.com/livetemplate/livetemplate/internal/parse"
	"github.com/livetemplate/livetemplate/internal/send"
)

type treeNode = build.TreeNode

// Page is one open page in one browser. It keeps what the browser shows, so that
// an update has only the changes. [Template.Handle] makes a Page for each
// browser. Only an app with a connection of its own needs [Template.NewPage].
type Page struct {
	template *Template
	uploads  uploadRegistry
	pending  bool // an Async call still runs, see .lvt.Pending
	behind   bool // the app has data that the browser does not show

	// Only for the page of a WebSocket.
	working int // how many Async calls run, without those of Mount
	mount   mountWork
	shown   any  // the state of the last update
	told    bool // the browser knows that the template has an error, see deliver

	watch func(changes, send.Cause) // sees each message, only for an action that came over HTTP

	copy  *treeNode // the tree that the browser shows; nil before the first update
	title *string   // the title that the browser shows; nil if it never changes
	tags  pageTags  // the attributes of <html> and <body> that the server gave

	full  *treeNode      // WithInspect only: copy with all its rows
	fault *atomic.Uint64 // WithInspect only: the first update that the server sent wrong since the last full page, or 0
	ended chan struct{}  // WithInspect only: closed when the checks of the last update end
}

// isLoading is .lvt.Pending.
func (p *Page) isLoading() bool { return p.working > 0 || p.mount.waited }

// NewPage makes the Page of one more browser. All pages of a template share its
// compiled files.
func (t *Template) NewPage() *Page { return &Page{template: t} }

// Update writes the message that brings the browser to state. The first message
// has the full page, and each later one has only the changes. messages can have
// field errors, and flash messages with the prefix "_flash:".
//
// If the template returns an error, Update writes nothing and the next message
// has all changes. If w returns an error, the browser missed a message: make a
// new Page.
//
// Only one goroutine at a time can call Update, and the messages must go to the
// browser in the same sequence. A template cannot call Update of its own page.
func (p *Page) Update(w io.Writer, state any, messages ...map[string]string) error {
	tr := newTrace(p.template, "", "Update")
	defer tr.finish()
	message, err := p.update(state, optional(messages), send.Cause{}, tr)
	if err != nil {
		return err
	}
	return tr.send(message, func(b []byte) (string, error) { _, err := w.Write(b); return "", err })
}

// update makes the message of one update. Each update of each page is made here.
// reply is what the browser learns about its action, and nil for an update that
// answers no action. tr is nil without WithInspect, and the caller finishes it.
func (p *Page) update(state any, messages map[string]string, cause send.Cause, tr *updateTrace) ([]byte, error) {
	data := p.template.data(state, messages, p.uploads, p.pending)
	built, err := p.build(data, tr)
	if tr != nil {
		tr.reads(data, p.template.program.Names())
	}
	if err != nil {
		return nil, tr.failed(err)
	}
	changes := p.diff(built, tr)
	message, err := p.encode(changes, cause, tr)
	if err != nil {
		return nil, tr.failed(err)
	}
	p.retain(built, changes, tr)
	return message, nil
}

// forget makes the next message have the full page. After it, the browser is right
// again, so an older fault says nothing about later updates.
func (p *Page) forget() {
	p.copy, p.title, p.tags, p.full, p.fault, p.behind = nil, nil, nil, nil, nil, true
}

// data is what the template reads.
func (t *Template) data(state any, messages map[string]string, uploads uploadRegistry, pending bool) *context.Data {
	lvt := context.NewTemplateContext(messages, t.config.DevMode)
	lvt.Pending = pending
	lvt.SetUploadRegistry(uploads)
	return context.NewData(state, lvt)
}

// build runs the template and makes the new tree, title and tags.
func (p *Page) build(data *context.Data, tr *updateTrace) (parse.Output, error) {
	m := p.template.metrics.Load()
	start := m.Now()
	shown := p.copy
	if tr != nil {
		shown = nil // a record has each text
	}
	built, err := p.template.program.Update(data, shown, tr != nil)
	if err != nil {
		m.ErrorEncountered()
		return built, err
	}
	if m != nil {
		m.TemplateExecuted(time.Since(start))
		m.TreeBuilt()
	}
	return built, nil
}

// viewOf makes a page that no browser shows, to see how the page changes. This reads only what
// the template reads. If the template returns an error, the first change is a full page.
func (t *Template) viewOf(state any) *Page {
	p := t.NewPage()
	if built, err := p.build(t.data(state, nil, nil, false), nil); err == nil {
		p.retain(built, changes{tree: built.Tree}, nil)
	}
	return p
}

// viewChange is an update that no browser gets. If the template returned an error, it is empty.
type viewChange struct {
	message []byte
	places  []string // see changedPlaces; nil is the whole page
}

// changeTo gives the update for state. The page stays as it is.
func (p *Page) changeTo(state any) (change viewChange) {
	built, err := p.build(p.template.data(state, nil, nil, false), nil)
	if err != nil {
		return change
	}
	c := p.diff(built, nil)
	if change.message, _, err = send.Encode(c.tree, send.Cause{}, c.Outside, 0); err == nil {
		change.places, _ = changedPlaces(c, send.Cause{})
	}
	return change
}

// overlaps reports whether two updates change the same place.
func (c viewChange) overlaps(other viewChange) bool {
	if c.places == nil || other.places == nil {
		return true
	}
	for _, a := range c.places {
		for _, b := range other.places {
			if strings.HasPrefix(a+".", b+".") || strings.HasPrefix(b+".", a+".") {
				return true
			}
		}
	}
	return false
}

// changes is what the browser does not show yet.
type changes struct {
	tree *treeNode
	send.Outside
}

// diff compares the new page with the one that the browser shows.
func (p *Page) diff(built parse.Output, tr *updateTrace) changes {
	m := p.template.metrics.Load()
	start := m.Now()
	c := changes{tree: diff.Compare(p.copy, built.Tree, tr.recorder())}
	if m != nil && p.copy != nil {
		m.TreeDiffed(time.Since(start))
	}
	if built.Title != nil && (p.title == nil || *built.Title != *p.title) {
		c.Title = built.Title
	}
	c.Tags = p.tags.diff(built.Tags)
	return c
}

// pageTags has the attributes of <html> and <body>, by tag.
type pageTags map[string]map[string]string

// diff returns the attributes that changed, and all of them for a new page. nil says
// that an attribute goes away.
func (old pageTags) diff(tags pageTags) send.Tags {
	var changed send.Tags
	for tag, attributes := range tags {
		was := old[tag]
		c := map[string]*string{}
		for name, value := range attributes {
			if v, ok := was[name]; !ok || v != value {
				c[name] = &value
			}
		}
		for name := range was {
			if _, ok := attributes[name]; !ok {
				c[name] = nil
			}
		}
		if old == nil || len(c) > 0 {
			if changed == nil {
				changed = send.Tags{}
			}
			changed[tag] = c
		}
	}
	return changed
}

// encode writes the changes as a message.
func (p *Page) encode(c changes, cause send.Cause, tr *updateTrace) ([]byte, error) {
	if reply := cause.Reply; reply != nil && reply.Errors == nil {
		reply.Errors = map[string]string{} // an app reads Object.keys(event.detail.errors)
	}
	message, statics, err := send.Encode(c.tree, cause, c.Outside, tr.number())
	if err != nil {
		return nil, err
	}
	if p.watch != nil {
		p.watch(c, cause)
	}
	if encodeCheck != nil {
		encodeCheck(c, cause, tr.number(), message)
	}
	tr.wrote(statics)
	if m := p.template.metrics.Load(); m != nil {
		if statics.Parts > 0 {
			m.FullTreeSent()
		} else {
			m.DynamicsOnlySent()
		}
		m.UpdatePayloadSent(len(message))
	}
	return message, nil
}

// encodeCheck is set only by tests.
var encodeCheck func(c changes, cause send.Cause, number uint64, message []byte)

// retain keeps what the browser shows after this message. It runs last, because
// the message and the new tree share their rows, and most lists of the copy keep
// only keys and hashes of the rows.
func (p *Page) retain(built parse.Output, c changes, tr *updateTrace) {
	next := built.Tree
	switch {
	case p.copy == nil:
		tr.keeps("p2")
	case c.tree.HasDynamics():
		tr.keeps("p4")
	default:
		tr.keeps("p3")
		next = p.copy
	}
	if tr != nil {
		if p.fault == nil {
			p.fault = new(atomic.Uint64)
		}
		tr.checked = checked{old: p.full, new: built.Tree.WithRows(), changes: c.tree.WithRows(), outside: c.Outside, fault: p.fault, before: p.ended, ended: make(chan struct{})}
		p.ended = tr.checked.ended
		if next != p.copy {
			p.full = tr.checked.new
		}
		tr.trees(built, c.tree, next, p.full)
	}
	if next != p.copy {
		p.copy = diff.Retain(next)
	}
	p.title, p.tags, p.behind = built.Title, built.Tags, false
}

// optional returns the only value of an optional argument, or the zero value.
func optional[T any](args []T) (value T) {
	if len(args) > 0 {
		value = args[0]
	}
	return value
}
