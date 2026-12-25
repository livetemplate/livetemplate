package parse

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	texttemplate "text/template"
	"text/template/parse"

	"github.com/livetemplate/livetemplate/internal/context"
	"golang.org/x/net/html"
)

// Program is a compiled page. html/template runs it, and a recorder watches
// what html/template writes. So the page and the tree come from one run.
// All sessions share it, and it never changes.
type Program struct {
	Text  string     // the page as one template, with its calls written out
	Title bool       // updates can change the <title>
	Rules []Decision // the rules of Compile, with Options.Record

	Keyless []Keyless // the lists whose rows only seem to have a key

	name     string
	root     define
	plain    *page    // the page for a state without a method that it names
	names    []string // the names of the state in the page, sorted
	composer *composer
	opts     Options
	types    sync.Map // reflect.Type of a state -> *typed
}

// typed is the page for one type of state. Each function works one time.
type typed struct {
	page  func() (*page, error)
	names func() error
}

// page is a page that html/template can run.
type page struct {
	whole    *template.Template // the whole page
	update   *template.Template // the title and the live part
	title    bool
	texts    map[*byte]*text // each text of the live part, by the address of its bytes
	maxDepth int
	rule     Decision // the rule that chose the live part
	keyless  []Keyless
}

// Options are what Compile needs besides the files.
type Options struct {
	Funcs    template.FuncMap
	Wrapper  string // the start tag of the <div> around the live part
	Static   bool   // the page has no live part
	MaxDepth int    // how deep a template can call itself; 0 is the default
	Record   bool   // keep the rules and the origin of each slot, for Update with record
}

const (
	defaultMaxDepth = 128
	updateName      = "lvt:update" // the template that an update runs
)

// text is what the recorder knows about one text that html/template writes. A
// mark is a text that Compile puts into the page and that no one sees.
type text struct {
	mark mark
	body *shape
}

type mark uint8

const (
	static     mark = iota // HTML of the page
	openLive               // the live part starts
	openBody               // the body of an {{if}}, {{with}} or {{else}} starts
	openCall               // a template that calls itself starts
	closeBody              // a body ends
	closeCall              // a template that calls itself ends
	noBody                 // the {{if}} or {{with}} has no body to show
	openList               // a {{range}} starts
	closeRow               // the row before ends, and the guards of the next one start
	openRow                // a row starts
	closeList              // the {{range}} ends
	openText               // a call in an attribute, a script or a title starts: it gives one text
	closeText              // it ends, and fills one slot
	openTitle              // the part of the head with the <title> starts
	closeTitle             // it ends
)

// shape is the static HTML of one body, with one more text than slots.
type shape struct {
	statics []string
	before  string    // what a row writes before its guards let it start
	list    bool      // the body is one {{range}} and nothing else
	stops   bool      // a {{break}} or {{continue}} in it can end the row
	from    []*Origin // of each slot; nil ones without Options.Record
	nodes   []nodeSlot
}

// nodeSlot is a slot with a node in it. It holds one of the bodies, or the list
// of a {{range}} if there are none.
type nodeSlot struct{ bodies []*shape }

func (s *shape) slots() int { return len(s.statics) - 1 }

// slot ends the static HTML before a slot, which an action fills.
func (s *shape) slot(from *Origin) {
	s.statics, s.from = append(s.statics, ""), append(s.from, from)
}

// Compile makes the program of a page. The page is the last file of page that
// has text outside {{define}}, or else the first {{define}}. If no file of page
// has a {{define}}, it is the first one with text. parts are files with {{define}}
// blocks that the page can call.
func Compile(name string, parts, page []Source, opts Options) (*Program, error) {
	if err := probe(); err != nil {
		return nil, err
	}
	return compile(name, parts, page, opts)
}

func compile(name string, parts, files []Source, opts Options) (*Program, error) {
	c, root, err := compose(name, parts, files, opts.Funcs)
	if err != nil {
		return nil, err
	}
	if opts.MaxDepth <= 0 {
		opts.MaxDepth = defaultMaxDepth
	}
	p := &Program{name: name, root: root, composer: c, opts: opts}
	text, err := p.compose()
	if err != nil {
		return nil, err
	}
	p.Text = composedText(text.list, text.called)
	page, err := p.compileFor(nil, text)
	if err != nil {
		return nil, err
	}
	p.plain, p.names, p.Title, p.Keyless = page, slices.Sorted(maps.Keys(text.names)), page.title, page.keyless
	if opts.Record {
		p.Rules = append([]Decision{c.chose, page.rule}, text.calls...)
	}
	return p, nil
}

// composed is a copy of the page with its calls written out.
type composed struct {
	list   *parse.ListNode
	called map[string]*parse.ListNode // the templates that call themselves
	files  map[parse.Node]*file       // the file of each node in a list, but not of a text
	page   map[parse.Node]bool        // the {{with}} nodes of a call that passes $
	names  map[string]bool            // the names that bind reads from a state of an unknown type

	origins map[parse.Node]*Origin // of each action, or nil without Options.Record
	calls   []Decision             // the rules b
}

func (p *Program) compose() (*composed, error) {
	c := &composed{files: map[parse.Node]*file{}, page: map[parse.Node]bool{}, names: map[string]bool{}}
	if p.opts.Record {
		c.origins = map[parse.Node]*Origin{}
	}
	var err error
	if c.list, err = p.composer.inline(p.root, c, nil); err != nil {
		return nil, err
	}
	c.called, err = p.composer.called(c.list, c)
	return c, err
}

// of returns the page for a type of state, or for a type that is not known. The
// type changes only how a page calls a method of the state.
func (p *Program) of(state reflect.Type) *typed {
	if t, ok := p.types.Load(state); ok {
		return t.(*typed)
	}
	t, _ := p.types.LoadOrStore(state, &typed{
		page: sync.OnceValues(func() (*page, error) {
			for _, name := range p.names {
				if state != nil && callable(state, name) {
					text, err := p.compose()
					if err != nil {
						return nil, err
					}
					return p.compileFor(state, text)
				}
			}
			return p.plain, nil
		}),
		names: sync.OnceValue(func() error { return p.checkNames(state) }),
	})
	return t.(*typed)
}

// Prepare compiles the page for the type of the state in data.
// Its error has each name in the page that this type does not have.
func (p *Program) Prepare(data *context.Data) error {
	t := p.of(reflect.TypeOf(data.State))
	if err := t.names(); err != nil {
		return err
	}
	_, err := t.page()
	return err
}

func (p *Program) compileFor(state reflect.Type, composed *composed) (*page, error) {
	list, called := composed.list, composed.called
	pg := &page{texts: map[*byte]*text{}, maxDepth: p.opts.MaxDepth}
	bind(list, composed, state, "State")
	for name, body := range called {
		bind(body, composed, state, dotVar)
		body.Nodes = slices.Insert(body.Nodes, 0, parse.Node(p.composer.defs[name].file.set(dotVar, "Dot")))
	}

	// The parts of the page are lists in the page, so the update can run them alone.
	live, head := *list, *list
	if !p.opts.Static {
		cut, err := cutLive(list, p.root.file.Name)
		if err != nil {
			return nil, err
		}
		head.Nodes, live.Nodes, pg.rule = cut.before, cut.live, cut.rule
		wrapped := *list
		wrapped.Nodes = slices.Concat([]parse.Node{&head, newText(p.opts.Wrapper + cut.lead), &live, newText(cut.tail + "</div>")}, cut.after)
		list = &wrapped
	}

	pageName := p.name
	for called[pageName] != nil {
		pageName += renamed
	}
	add := func(set *template.Template, name string, from *parse.Tree, list *parse.ListNode) (*template.Template, error) {
		tree := *from
		tree.Name, tree.Root = name, list
		return set.AddParseTree(name, &tree)
	}
	var err error
	if pg.whole, err = add(template.New(pageName).Funcs(p.opts.Funcs), pageName, p.root.Tree, list); err != nil {
		return nil, err
	}
	for name, body := range called {
		if _, err := add(pg.whole, name, p.composer.defs[name].Tree, body); err != nil {
			return nil, err
		}
	}
	if err := pg.escape(p.root.Tree); err != nil {
		return nil, fileError(err, p.root.file.Name)
	}
	if p.opts.Static {
		pg.rule = decide("a0", "The template has the option WithStaticPage.")
		return pg, nil
	}
	m := &marker{page: pg, called: called, files: composed.files, origins: composed.origins, templates: map[string]*shape{}}
	title := m.title(&head)
	if _, err := m.body(&live, openLive); err != nil {
		return nil, err
	}
	pg.title = len(title) > 0
	pg.update.Tree.Root.Nodes = append(title, &live)
	pg.keyless = m.keyless()
	return pg, nil
}

// Names returns the names of the state that the page reads, sorted. The name "."
// is the state as one value.
func (p *Program) Names() []string { return p.names }

func newText(s string) *parse.TextNode {
	return &parse.TextNode{NodeType: parse.NodeText, Text: []byte(s)}
}

// escape makes html/template escape the page and run nothing of it. The escaper
// changes the nodes in place, so the update can then use the same nodes.
func (p *page) escape(root *parse.Tree) error {
	set, err := texttemplate.New(updateName).Parse(fmt.Sprintf("{{if false}}{{template %q .}}{{end}}", p.whole.Name()))
	if err != nil {
		return err
	}
	tree := *root
	tree.Name, tree.Root = updateName, set.Root
	if p.update, err = p.whole.AddParseTree(updateName, &tree); err != nil {
		return err
	}
	if err = p.update.Execute(io.Discard, nil); err == nil {
		return nil
	}
	if fileError(err, "").File == updateName {
		// The {{if}} above has two ends, because the page does not end in text.
		return errors.New("the page ends inside a tag, an attribute, a script or a style")
	}
	return err
}

// probe makes sure that this version of Go works as the recorder needs it. Go
// promises none of this:
//   - text/template writes the bytes of a text itself and not a copy, because the
//     recorder knows a text by its address.
//   - Each value is one write, also an empty one.
//   - The escaper of html/template changes the nodes in place, and only once. If
//     not, an update has values that nothing escaped.
var probe = sync.OnceValue(func() error {
	const page = `{{define "r"}}<u>{{.V}}</u>{{with .N}}{{template "r" .}}{{end}}{{end}}` +
		`<p title="{{.V}}">{{.V}}{{.E}}</p>{{if .E}}{{else}}a{{end}}{{range .L}}<i>{{.}}</i>{{end}}{{template "r" .}}`
	const want = `<p title="&lt;&#34;">&lt;&#34;</p>a<i>&lt;</i><i></i><u>&lt;&#34;</u><u>n</u>`
	const values = `[&lt;&#34; &lt;&#34;  [] [[&lt;] []] [&lt;&#34; [[n ]]]]`
	data := map[string]any{"V": `<"`, "E": "", "L": []string{"<", ""}, "N": map[string]any{"V": "n", "N": nil}}
	p, err := compile("probe", nil, []Source{{Name: "probe", Text: page}}, Options{Wrapper: "<div>"})
	var first, update Output
	var out strings.Builder
	if err == nil {
		first, err = p.first(&out, context.NewData(data, nil))
	}
	if err == nil {
		update, err = p.Update(context.NewData(data, nil), true)
	}
	if err == nil && (out.String() != "<div>"+want+"</div>" || update.HTML != want || valuesOf(first.Tree) != values || valuesOf(update.Tree) != values) {
		err = fmt.Errorf("a test page gives %q and %q", update.HTML, valuesOf(update.Tree))
	}
	if err != nil {
		return fmt.Errorf("livetemplate does not work with this version of Go: %w", err)
	}
	return nil
})

// valuesOf writes the slots of a tree, with [] around each node.
func valuesOf(n *TreeNode) string {
	slots := n.Dynamics
	if n.HasRange() {
		slots = n.Range.Items
	}
	out := make([]string, len(slots))
	for i, v := range slots {
		if out[i], _ = v.(string); v != out[i] {
			out[i] = valuesOf(v.(*TreeNode))
		}
	}
	return "[" + strings.Join(out, " ") + "]"
}

// marker puts the marks into an escaped page.
type marker struct {
	page      *page
	called    map[string]*parse.ListNode // the templates that call themselves
	templates map[string]*shape          // those that have marks
	files     map[parse.Node]*file
	origins   map[parse.Node]*Origin
	lists     []listOf
}

// listOf is a {{range}} and the shape of its rows.
type listOf struct {
	at  *parse.RangeNode
	row *shape
}

func (m *marker) mark(k mark, body *shape) *parse.TextNode {
	n := newText("!")
	m.page.texts[&n.Text[0]] = &text{mark: k, body: body}
	return n
}

var titleStart, titleEnd = regexp.MustCompile(`(?i)<title`), regexp.MustCompile(`(?i)</title[^>]*>?`)

// title puts marks around the part of the head that holds each <title>, if it
// has an action. It returns the nodes that an update runs to get the title: that
// part, and the nodes before it that set a variable.
func (m *marker) title(head *parse.ListNode) []parse.Node {
	start, end := -1, -1
	for i, n := range head.Nodes {
		if start < 0 && textMatches(n, titleStart) {
			start = i
		}
		if textMatches(n, titleEnd) {
			end = i + 1
		}
	}
	if start < 0 || end <= start || !slices.ContainsFunc(head.Nodes[start:end], isAction) {
		return nil
	}
	before, title, after := head.Nodes[:start], slices.Clone(head.Nodes[start:end]), head.Nodes[end:]
	if t, ok := title[len(title)-1].(*parse.TextNode); ok {
		all := titleEnd.FindAllIndex(t.Text, -1)
		stop := all[len(all)-1][1]
		title = addText(title[:len(title)-1], t, 0, stop)
		after = append(addText(nil, t, stop, len(t.Text)), after...)
	}
	if t, ok := title[0].(*parse.TextNode); ok {
		if at, _ := findTitle(string(t.Text)); at > 0 {
			before = addText(slices.Clone(before), t, 0, at)
			title = append(addText(nil, t, at, len(t.Text)), title[1:]...)
		}
	}
	title = slices.Concat([]parse.Node{m.mark(openTitle, nil)}, title, []parse.Node{m.mark(closeTitle, nil)})
	head.Nodes = slices.Concat(before, title, after)

	var update []parse.Node
	for _, n := range before {
		if setsVariable(n) {
			update = append(update, n)
		}
	}
	return append(update, title...)
}

func isAction(n parse.Node) bool { return n.Type() != parse.NodeText }

// textMatches says that a text in n matches re.
func textMatches(n parse.Node, re *regexp.Regexp) (found bool) {
	visit(n, func(n parse.Node) {
		if t, ok := n.(*parse.TextNode); ok {
			found = found || re.Match(t.Text)
		}
	})
	return found
}

// findTitle returns the position of the first <title> of an HTML text, or -1, and
// the text in it with its entities.
func findTitle(page string) (int, string) {
	z := html.NewTokenizer(strings.NewReader(page))
	for pos := 0; ; pos += len(z.Raw()) {
		switch z.Next() {
		case html.ErrorToken:
			return -1, ""
		case html.StartTagToken:
			size := len(z.Raw())
			if name, _ := z.TagName(); string(name) != "title" {
				continue
			}
			if z.Next() != html.TextToken {
				return pos, ""
			}
			return pos, page[pos+size : pos+size+len(z.Raw())]
		}
	}
}

// setsVariable says that a node before the <title> can change a variable that
// the title reads.
func setsVariable(n parse.Node) (sets bool) {
	if a, ok := n.(*parse.ActionNode); ok {
		return len(a.Pipe.Decl) > 0
	}
	visit(n, func(n parse.Node) {
		if p, ok := n.(*parse.PipeNode); ok && p.IsAssign {
			sets = true
		}
	})
	return sets
}

// template puts marks into a template that calls itself.
func (m *marker) template(name string) (*shape, error) {
	if s := m.templates[name]; s != nil {
		return s, nil
	}
	s := &shape{}
	m.templates[name] = s
	return s, m.fill(s, m.page.whole.Lookup(name).Tree.Root, openCall)
}

// static makes a text of the page known to the recorder.
func (m *marker) static(t *parse.TextNode) {
	m.page.texts[&t.Text[0]] = &text{}
}

// guards counts the nodes at the start of a row that decide if the row starts,
// and returns the space that they write in a row that goes on.
func guards(list []parse.Node) (n int, before string) {
	var space string
	for i, node := range list {
		switch node := node.(type) {
		case *parse.TextNode:
			if len(bytes.TrimSpace(node.Text)) > 0 {
				return n, before
			}
			space += string(node.Text)
		case *parse.ActionNode:
			if len(node.Pipe.Decl) == 0 {
				return n, before
			}
		case *parse.IfNode:
			if node.ElseList != nil || !onlyStops(node.List) {
				return n, before
			}
			n, before = i+1, space
		default:
			return n, before
		}
	}
	return n, before
}

// onlyStops says that a body is one {{continue}} or {{break}}, with space.
func onlyStops(list *parse.ListNode) bool {
	stops := false
	for _, n := range list.Nodes {
		switch n := n.(type) {
		case *parse.TextNode:
			if len(bytes.TrimSpace(n.Text)) > 0 {
				return false
			}
		case *parse.BreakNode, *parse.ContinueNode:
			stops = true
		default:
			return false
		}
	}
	return stops
}

// body puts the marks around and into one body, and returns its shape.
func (m *marker) body(list *parse.ListNode, open mark) (*shape, error) {
	s := &shape{}
	return s, m.fill(s, list, open)
}

// fill is body for a shape that others can already know.
func (m *marker) fill(s *shape, list *parse.ListNode, open mark) error {
	in := slices.DeleteFunc(slices.Clone(list.Nodes), func(n parse.Node) bool {
		t, ok := n.(*parse.TextNode)
		return ok && len(t.Text) == 0
	})
	var out []parse.Node
	if open == openCall { // {{$ʹ := $.Dot}} is not a part of the body
		out, in = in[:1:1], in[1:]
	}
	s.statics, s.list = []string{""}, len(in) == 1 && in[0].Type() == parse.NodeRange
	if open == openRow {
		if n, before := guards(in); n > 0 {
			for _, g := range in[:n] {
				visit(g, func(n parse.Node) {
					if t, ok := n.(*parse.TextNode); ok && len(t.Text) > 0 {
						m.static(t)
					}
				})
			}
			out = append(append(out, m.mark(closeRow, s)), in[:n]...)
			in = in[n:]
			s.before, s.statics[0], s.list = before, before, false
		}
	}
	out = append(out, m.mark(open, s))
	for i, n := range in {
		if t, ok := n.(*parse.TextNode); ok {
			m.static(t)
			s.statics[len(s.statics)-1] += string(t.Text)
			out = append(out, n)
			continue
		}
		var err error
		slot := true
		switch n := n.(type) {
		case *parse.ActionNode:
			slot = len(n.Pipe.Decl) == 0
			out = append(out, n)
		case *parse.IfNode:
			err = m.branch(s, &n.BranchNode)
			out = append(out, n)
		case *parse.WithNode:
			err = m.branch(s, &n.BranchNode)
			out = append(out, n)
		case *parse.RangeNode:
			var row *shape
			if row, err = m.body(n.List, openRow); err == nil && n.ElseList != nil {
				_, err = m.body(n.ElseList, openBody)
			}
			m.lists = append(m.lists, listOf{n, row})
			s.nodes = append(s.nodes, nodeSlot{})
			out = append(out, m.mark(openList, row), n, m.mark(closeList, row))
		case *parse.TemplateNode:
			if m.called[n.Name] != nil {
				var called *shape
				called, err = m.template(n.Name)
				s.nodes = append(s.nodes, nodeSlot{[]*shape{called}})
				out = append(out, n)
			} else {
				// html/template made a copy of the template for an attribute, a
				// script or a title, and gives no access to it.
				out = append(out, m.mark(openText, nil), n, m.mark(closeText, nil))
			}
		case *parse.BreakNode, *parse.ContinueNode:
			list.Nodes, s.stops = append(out, n), true
			return nil
		default:
			err = at(n, "a page cannot have %s", n)
		}
		if err != nil {
			return err
		}
		if slot {
			s.slot(m.origins[n])
		}
		// Nothing after a {{break}} or {{continue}} runs, so what follows is one
		// slot, and such a row leaves it empty.
		if !stops(n) {
			continue
		}
		s.stops = true
		if rest := in[i+1:]; len(rest) > 0 {
			after := &parse.ListNode{NodeType: parse.NodeList, Nodes: rest}
			body, err := m.body(after, openBody)
			if err != nil {
				return err
			}
			s.nodes = append(s.nodes, nodeSlot{[]*shape{body}})
			out = append(out, after)
			s.slot(m.origins[n].after())
			break
		}
	}
	switch open {
	case openRow: // the next row or the end of the list ends it
	case openCall:
		out = append(out, m.mark(closeCall, nil))
	default:
		out = append(out, m.mark(closeBody, nil))
	}
	list.Nodes = out
	return nil
}

// branch puts the marks into an {{if}} or a {{with}} of the body of s.
func (m *marker) branch(s *shape, b *parse.BranchNode) error {
	then, err := m.body(b.List, openBody)
	if err != nil {
		return err
	}
	bodies := []*shape{then}
	if b.ElseList == nil {
		b.ElseList = &parse.ListNode{NodeType: parse.NodeList, Nodes: []parse.Node{m.mark(noBody, nil)}}
	} else {
		other, err := m.body(b.ElseList, openBody)
		if err != nil {
			return err
		}
		bodies = append(bodies, other)
	}
	s.nodes = append(s.nodes, nodeSlot{bodies})
	return nil
}

// stops says that n can end the row that it is in.
func stops(n parse.Node) bool {
	switch n := n.(type) {
	case *parse.BreakNode, *parse.ContinueNode:
		return true
	case *parse.IfNode:
		return stops(n.List) || stops(n.ElseList)
	case *parse.WithNode:
		return stops(n.List) || stops(n.ElseList)
	case *parse.RangeNode: // only its {{else}} is in the row around it
		return stops(n.ElseList)
	case *parse.ListNode:
		return n != nil && slices.ContainsFunc(n.Nodes, stops)
	}
	return false
}
