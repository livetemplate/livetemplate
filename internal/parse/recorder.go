package parse

import (
	"encoding/json"
	"errors"
	"fmt"
	stdhtml "html"
	"io"
	"reflect"
	"runtime/debug"
	"strings"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/context"
	"golang.org/x/net/html"
)

// Output is what one run of a page gives.
type Output struct {
	Tree *TreeNode

	// These are for the page around the live part, and only if the tag has an action.
	Title *string                      // the text of the <title>
	Tags  map[string]map[string]string // the attributes of <html> and <body>

	// These are for a record.
	HTML  string // what html/template wrote for the live part
	Slots []Slot // the slots that the run filled, with Options.Record
	// Lists are the decisions of lists n and k, and ListsLeftOut counts those over
	// the limit.
	Lists        []ListRule
	ListsLeftOut int
}

// first writes the whole page to w, and also makes its tree.
func (p *Program) first(w io.Writer, data *context.Data) (Output, error) {
	return p.run(data, &recorder{out: w})
}

// Write writes the whole page to w and makes no tree. name goes into the start tag of the
// wrapper, if it is not empty. It has only letters, digits, - and _.
func (p *Program) Write(w io.Writer, data *context.Data, name string) error {
	_, err := p.run(data, &recorder{out: w, noTree: true, name: name})
	return err
}

// Update runs the tags outside the live part, and the live part. shown is the server copy, or
// nil: the new tree has the sum of a long text that did not change, and not the text. record
// says that the caller wants the parts of Output for a record.
func (p *Program) Update(data *context.Data, shown *TreeNode, record bool) (Output, error) {
	r := &recorder{shown: shown}
	if record {
		r.notes = &notes{bodies: map[*TreeNode]*shape{}, lists: map[*TreeNode]*Origin{}, rules: map[*TreeNode][]ListRule{}}
	}
	return p.run(data, r)
}

// run returns an error for a panic too. Go makes one of a panic in a method that the
// template calls, but not of one in an iterator.
func (p *Program) run(data *context.Data, r *recorder) (out Output, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = Output{}, fmt.Errorf("the template stopped with a panic: %v\n%s", r, debug.Stack())
		}
	}()
	state := reflect.TypeOf(data.State)
	page, err := p.of(state).page()
	if err != nil {
		return Output{}, err
	}
	r.page = page
	part := page.whole
	if r.out == nil {
		part = page.update
	}
	if err := part.Execute(r, data); err != nil {
		return Output{}, p.runError(err, state)
	}
	if r.noTree {
		return Output{}, nil
	}
	return r.output()
}

func (r *recorder) output() (Output, error) {
	if r.tree == nil {
		return Output{}, errors.New("internal: the page has no live part")
	}
	out := Output{Tree: r.tree, Title: r.title, Tags: r.tags}
	if r.notes != nil {
		out.HTML, out.Slots = r.notes.html.String(), r.notes.slots(r.tree)
		out.Lists, out.ListsLeftOut = r.notes.listRules(r.tree)
	}
	return out, nil
}

// recorder makes the tree of the live part from what html/template writes: a
// text of the template, or else the value of a slot.
type recorder struct {
	page   *page
	out    io.Writer // for the page, or nil
	tree   *TreeNode
	shown  *TreeNode // the server copy, or nil
	open   []frame
	depth  int
	text   *strings.Builder // of the open tag outside the live part, or of the open call in an attribute
	nested int              // the calls in an attribute that are open inside text
	title  *string
	tags   map[string]map[string]string
	noTree bool
	name   string // of the page
	notes  *notes // for a record, or nil
}

// frame is a body or a list that has started.
type frame struct {
	node  *TreeNode // the body, or the {{else}} of a list
	shown *TreeNode // the same body in the server copy, or nil
	body  *shape    // of the body
	row   *shape    // of the rows, or nil for a body
	block bool      // the body is of an {{if}}, {{with}} or {{else}}, or a template that calls itself
	rows  []*TreeNode
}

func (r *recorder) Write(b []byte) (int, error) {
	var t *text
	if len(b) > 0 {
		t = r.page.texts[&b[0]]
	}
	if t == nil || t.mark == static {
		if len(r.open) > 0 {
			if r.text == nil && t == nil {
				if err := r.fillText(b); err != nil {
					return 0, err
				}
			}
			if r.notes != nil && r.top().row == nil {
				r.notes.html.Write(b)
			}
		}
		if r.text != nil {
			r.text.Write(b)
		}
		if r.out != nil {
			return r.out.Write(b)
		}
		return len(b), nil
	}
	return len(b), r.marked(t)
}

func (r *recorder) marked(t *text) error {
	// The first page has no frames, but the same limit as an update.
	switch t.mark {
	case openCall:
		if r.depth++; r.depth > r.page.maxDepth {
			return fmt.Errorf("recursive template exceeded the maximum invocation depth of %d (possible infinite recursion in the data; raise the limit with WithMaxTemplateDepth if the nesting is legitimately deeper)", r.page.maxDepth)
		}
	case closeCall:
		r.depth--
	}
	if r.text != nil {
		return r.markedInText(t)
	}
	switch t.mark {
	case openOutside:
		r.text = &strings.Builder{}
		return nil
	case wrapperTags:
		return r.writeWrapper()
	case openLive:
		if !r.noTree {
			r.start(t.body, false)
		}
		return nil
	}
	if len(r.open) == 0 {
		return nil
	}
	switch t.mark {
	case openBody:
		r.start(t.body, true)
	case openCall:
		r.start(t.body, true)
	case openText:
		r.text = &strings.Builder{}
	case closeBody, closeCall:
		return r.end(false)
	case noBody:
		return r.fill("")
	case openList:
		r.open = append(r.open, frame{row: t.body})
	case closeRow:
		return r.endRow(t.body)
	case openRow:
		if err := r.endRow(t.body); err != nil {
			return err
		}
		if r.notes != nil {
			r.notes.html.WriteString(t.body.before)
		}
		r.start(t.body, false)
	case closeList:
		if err := r.endRow(t.body); err != nil {
			return err
		}
		return r.endList()
	}
	return nil
}

// markedInText reads a mark while a text is open. A template in the text can call
// one that also has marks, and what that one writes is a part of the text.
func (r *recorder) markedInText(t *text) error {
	switch k := t.mark; {
	case k == openText:
		r.nested++
	case k == closeText && r.nested > 0:
		r.nested--
	case k == closeText:
		text := r.text.String()
		r.text = nil
		return r.fill(text)
	case k == closeOutside:
		for _, tag := range t.tags {
			r.outside(tag, r.text.String())
		}
		r.text = nil
	}
	return nil
}

// outside keeps what the page has for a tag outside the live part.
func (r *recorder) outside(tag, page string) {
	if tag == "title" && r.noTree {
		return // the first page does not need it
	}
	if tag == "title" {
		text, ok := plainTitle(page)
		if !ok {
			_, _, _, text = findTag(page, tag)
		}
		title := strings.Join(strings.Fields(text), " ")
		r.title = &title
		return
	}
	from, _, attributes, _ := findTag(page, tag)
	if from < 0 {
		return
	}
	all := make(map[string]string, len(attributes))
	for _, a := range attributes {
		if _, ok := all[a.Key]; !ok { // a browser takes the first of two
			all[a.Key] = a.Val
		}
	}
	if r.tags == nil {
		r.tags = map[string]map[string]string{}
	}
	r.tags[tag] = all
}

// plainTitle gives the text of a <title> without attributes and markup, which is the usual
// one. It does what findTag does, without the buffer of 4 KB that the tokenizer makes for
// each page and update. ok is false for each other form.
func plainTitle(page string) (text string, ok bool) {
	s, start := strings.CutPrefix(page, "<title>")
	s, end := strings.CutSuffix(s, "</title>")
	if !start || !end || strings.ContainsAny(s, "<\x00") {
		return "", false
	}
	return stdhtml.UnescapeString(s), true
}

// writeWrapper writes the name of the page into the start tag of the wrapper, and the
// attributes of <html> and <body>.
func (r *recorder) writeWrapper() error {
	if r.out == nil {
		return nil
	}
	if r.name != "" {
		if _, err := fmt.Fprintf(r.out, ` data-lvt-page="%s"`, r.name); err != nil {
			return err
		}
	}
	if len(r.tags) == 0 {
		return nil
	}
	tags, err := json.Marshal(r.tags)
	if err == nil {
		_, err = fmt.Fprintf(r.out, ` data-lvt-tags="%s"`, html.EscapeString(string(tags)))
	}
	return err
}

func (r *recorder) start(s *shape, block bool) {
	n := NewTreeNodeWithStatics(s.statics)
	if s.slots() > 0 {
		n.Dynamics = make([]any, 0, s.slots())
	}
	if r.notes != nil {
		r.notes.bodies[n] = s
	}
	r.open = append(r.open, frame{node: n, shown: r.shownBody(s), body: s, block: block})
}

// shownBody gives the body in the server copy for the next slot, if it has the same HTML at
// each depth above. The update then never sends this body in full, so it needs no text that
// did not change.
func (r *recorder) shownBody(s *shape) *TreeNode {
	n := r.shown
	if len(r.open) > 0 {
		n, _ = r.shownSlot().(*TreeNode)
	}
	if n == nil || n.Range != nil || len(n.Statics) != len(s.statics) || &n.Statics[0] != &s.statics[0] {
		return nil
	}
	return n
}

// shownSlot gives the value of the next slot in the server copy, or nil.
func (r *recorder) shownSlot() any {
	f := r.top()
	if f.shown == nil {
		return nil
	}
	v, _ := f.shown.GetDynamic(len(f.node.Dynamics))
	return v
}

// fillText puts a text into the next slot, or its sum if the browser shows this text there.
func (r *recorder) fillText(b []byte) error {
	if len(b) > build.LongText {
		if sum, ok := r.shownSlot().(build.TextSum); ok && sum.IsOfBytes(b) {
			return r.fill(sum)
		}
	}
	return r.fill(string(b))
}

func (r *recorder) top() *frame { return &r.open[len(r.open)-1] }

// fill puts a value into the next slot.
func (r *recorder) fill(v any) error {
	f := r.top()
	if f.body == nil || f.node.HasRange() || len(f.node.Dynamics) == f.body.slots() {
		return errors.New("internal: html/template wrote a value that has no slot")
	}
	f.node.AddDynamic(v)
	return nil
}

// end ends a body, and puts it into its slot. cut says that a {{break}} or
// {{continue}} can have ended it.
func (r *recorder) end(cut bool) error {
	f := *r.top()
	r.open = r.open[:len(r.open)-1]
	n := f.node
	for !n.HasRange() && len(n.Dynamics) < f.body.slots() {
		if !cut || !f.body.stops {
			return errors.New("internal: html/template wrote no value for a slot")
		}
		n.AddDynamic("") // a {{break}} or {{continue}} came before this slot
	}
	if len(r.open) == 0 {
		if n.HasRange() {
			n = createWrapper(n)
		}
		r.tree = n
		return nil
	}
	up := r.top()
	switch {
	case up.row != nil && !f.block:
		up.rows = append(up.rows, n)
	case up.row != nil:
		up.node = n // the {{else}} of a list
	default:
		return r.put(n)
	}
	return nil
}

// put puts the body of a block into the next slot of the body around it.
func (r *recorder) put(n *TreeNode) error {
	if err := r.fill(n); err != nil {
		return err
	}
	r.top().node.Block = true
	return nil
}

// endRow ends the open row of a list, and what a {{break}} or {{continue}} left
// open in it.
func (r *recorder) endRow(row *shape) error {
	for r.top().row != row {
		if r.top().row == nil {
			if err := r.end(true); err != nil {
				return err
			}
		} else if err := r.endList(); err != nil {
			return err
		}
	}
	return nil
}

func (r *recorder) endList() error {
	f := *r.top()
	r.open = r.open[:len(r.open)-1]
	if f.node != nil {
		r.notes.ruled(f.node, "n1", "The list has no rows.", 0)
		return r.put(f.node)
	}
	list, up := buildList(f.rows, r.notes), r.top()
	if len(f.rows) == 0 {
		r.notes.ruled(list, "n1", "The list has no rows.", 0)
	} else {
		r.notes.ruled(list, "n2", "The list has # rows.", len(f.rows))
	}
	if r.notes != nil {
		r.notes.lists[list] = up.body.from[len(up.node.Dynamics)]
	}
	if up.body.list {
		up.node = list
		return nil
	}
	return r.fill(list)
}
