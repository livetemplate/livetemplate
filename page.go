package livetemplate

import (
	"html"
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

	copy  *treeNode // the tree that the browser shows; nil before the first update
	title *string   // the title that the browser shows; nil before the first update

	full  *treeNode      // WithInspect only: copy with all its rows
	fault *atomic.Uint64 // WithInspect only: the first update that the server sent wrong since the last full page, or 0
	ended chan struct{}  // WithInspect only: closed when the checks of the last update end
}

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
	message, err := p.update(state, optional(messages), nil, tr)
	if err != nil {
		return err
	}
	return tr.send(message, func(b []byte) error { _, err := w.Write(b); return err })
}

// update makes the message of one update. Each update of each page is made here.
// reply is what the browser learns about its action, and nil for an update that
// answers no action. tr is nil without WithInspect, and the caller finishes it.
func (p *Page) update(state any, messages map[string]string, reply *ResponseMetadata, tr *updateTrace) ([]byte, error) {
	data := p.template.data(state, messages, p.uploads, p.pending)
	built, err := p.build(data, tr)
	if tr != nil {
		tr.reads(data, p.template.program.Names())
	}
	if err != nil {
		return nil, tr.failed(err)
	}
	changes := p.diff(built, tr)
	message, err := p.encode(changes, reply, tr)
	if err != nil {
		return nil, tr.failed(err)
	}
	p.retain(built, changes, tr)
	return message, nil
}

// forget makes the next message have the full page. After it, the browser is right
// again, so an older fault says nothing about later updates.
func (p *Page) forget() {
	p.copy, p.title, p.full, p.fault = nil, nil, nil, nil
}

// data is what the template reads.
func (t *Template) data(state any, messages map[string]string, uploads uploadRegistry, pending bool) *context.Data {
	lvt := context.NewTemplateContext(messages, t.config.DevMode)
	lvt.Pending = pending
	lvt.SetUploadRegistry(uploads)
	return context.NewData(state, lvt)
}

// build runs the template and makes the new tree and the new title.
func (p *Page) build(data *context.Data, tr *updateTrace) (parse.Output, error) {
	m := p.template.metrics.Load()
	start := m.Now()
	built, err := p.template.program.Update(data, tr != nil)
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

// changes is what the browser does not show yet.
type changes struct {
	tree  *treeNode
	title *string // nil if the title is the same, or never changes
}

// diff compares the new tree and title with those that the browser shows.
func (p *Page) diff(built parse.Output, tr *updateTrace) changes {
	m := p.template.metrics.Load()
	start := m.Now()
	c := changes{tree: diff.Compare(p.copy, built.Tree, tr.recorder())}
	if m != nil && p.copy != nil {
		m.TreeDiffed(time.Since(start))
	}
	if p.template.program.Title {
		title := strings.Join(strings.Fields(html.UnescapeString(built.Title)), " ")
		if p.title == nil || title != *p.title {
			c.title = &title
		}
	}
	return c
}

// encode writes the changes as a message.
func (p *Page) encode(c changes, reply *ResponseMetadata, tr *updateTrace) ([]byte, error) {
	if reply != nil && reply.Errors == nil {
		reply.Errors = map[string]string{} // an app reads Object.keys(event.detail.errors)
	}
	message, statics, err := send.Encode(c.tree, reply, c.title, tr.number())
	if err != nil {
		return nil, err
	}
	if encodeCheck != nil {
		encodeCheck(c, reply, tr.number(), message)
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
var encodeCheck func(c changes, reply *ResponseMetadata, number uint64, message []byte)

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
		tr.checked = checked{old: p.full, new: built.Tree.WithRows(), changes: c.tree.WithRows(), title: c.title, fault: p.fault, before: p.ended, ended: make(chan struct{})}
		p.ended = tr.checked.ended
		if next != p.copy {
			p.full = tr.checked.new
		}
		tr.trees(built, c.tree, next, p.full)
	}
	if next != p.copy {
		diff.TransitionToStreamMode(next)
		p.copy = next
	}
	if c.title != nil {
		p.title = c.title
	}
}

// optional returns the only value of an optional argument, or the zero value.
func optional[T any](args []T) (value T) {
	if len(args) > 0 {
		value = args[0]
	}
	return value
}
