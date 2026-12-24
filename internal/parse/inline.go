package parse

import (
	"cmp"
	"html/template"
	"maps"
	"slices"
	"strconv"
	"strings"
	texttemplate "text/template"
	"text/template/parse"
)

// Source is one template file. Errors show its Name.
type Source struct {
	Name, Text string
	Shown      string // the name in a Place, or empty for Name
}

// file is a source, and nodes of it to copy. A node knows its file only through a
// private field, which a copy of the node keeps. So a copy can stand at each
// position of the file, and an error in it shows the correct line.
type file struct {
	Source
	donors donors
}

func (f *file) shown() string { return cmp.Or(f.Shown, f.Name) }

// donors has one node of each kind that Compile adds to a file.
type donors struct {
	with     parse.WithNode
	pipe     parse.PipeNode
	command  parse.CommandNode
	chain    parse.ChainNode
	variable parse.VariableNode
	text     parse.StringNode
	field    parse.FieldNode
	action   parse.ActionNode
}

// The delimiters of the nodes to copy.
const left, right = "\x00lvt{", "}lvt\x00"

// newFile makes the nodes to copy. With these delimiters the parser reads the text
// of the file as one text, and only the {{with}} after it as an action.
func newFile(src Source) *file {
	t := parse.New(src.Name)
	if _, err := t.Parse(src.Text+left+`with ($.A "B").C`+right+left+".D"+right+left+"end"+right, left, right, map[string]*parse.Tree{}); err != nil {
		panic(err)
	}
	with := t.Root.Nodes[len(t.Root.Nodes)-1].(*parse.WithNode)
	chain := with.Pipe.Cmds[0].Args[0].(*parse.ChainNode)
	pipe := chain.Node.(*parse.PipeNode)
	t.Root = nil
	return &file{src, donors{
		with: *with, pipe: *pipe, command: *pipe.Cmds[0], chain: *chain,
		variable: *pipe.Cmds[0].Args[0].(*parse.VariableNode),
		text:     *pipe.Cmds[0].Args[1].(*parse.StringNode),
		action:   *with.List.Nodes[0].(*parse.ActionNode),
		field:    *with.List.Nodes[0].(*parse.ActionNode).Pipe.Cmds[0].Args[0].(*parse.FieldNode),
	}}
}

// withAt returns {{with}} at the position of the call n, with its value.
func (f *file) withAt(n *parse.TemplateNode) *parse.WithNode {
	with := f.donors.with
	with.Pos, with.Line, with.Pipe = n.Pos, n.Line, copyNode(n.Pipe).(*parse.PipeNode)
	return &with
}

func (f *file) variable(pos parse.Pos, ident []string) *parse.VariableNode {
	v := f.donors.variable
	v.Pos, v.Ident = pos, ident
	return &v
}

func (f *file) field(pos parse.Pos, name string) *parse.FieldNode {
	n := f.donors.field
	n.Pos, n.Ident = pos, []string{name}
	return &n
}

// set returns {{name := $.field}}, for a field or a method of context.Data.
func (f *file) set(name, field string) *parse.ActionNode {
	action, command, pipe := f.donors.action, f.donors.command, f.donors.pipe
	command.Args = []parse.Node{f.variable(0, []string{"$", field})}
	pipe.Decl, pipe.Cmds = []*parse.VariableNode{f.variable(0, []string{name})}, []*parse.CommandNode{&command}
	action.Pipe = &pipe
	return &action
}

// call returns ($.name args), a call of a method of context.Data.
func (f *file) call(pos parse.Pos, name string, args ...parse.Node) *parse.PipeNode {
	d := &f.donors
	command, pipe := d.command, d.pipe
	command.Pos, command.Args = pos, slices.Concat([]parse.Node{f.variable(pos, []string{"$", name})}, args)
	pipe.Pos, pipe.Cmds = pos, []*parse.CommandNode{&command}
	return &pipe
}

// define is a template: a file, or a {{define}} in it.
type define struct {
	*parse.Tree
	file *file
}

// composer writes each called template in place of its call.
type composer struct {
	defs   map[string]define
	cycles map[string]bool // the templates that can call themselves
	chose  Decision        // the rule that chose the page
}

// compose reads the files and returns the page with its calls written out. page
// is the files of the page, and parts are other files, with {{define}} blocks
// that page can call or replace.
func compose(name string, parts, page []Source, funcs template.FuncMap) (*composer, define, error) {
	c := &composer{defs: map[string]define{}, cycles: map[string]bool{}}
	var root, first, firstMain define
	defines := false // a page file has a {{define}}
	for i, src := range slices.Concat(parts, page) {
		text, err := stripComments(src)
		if err != nil {
			return nil, define{}, err
		}
		src.Text = expandBrackets(text)
		f := newFile(src)
		set, err := texttemplate.New(src.Name).Funcs(texttemplate.FuncMap(funcs)).Parse(src.Text)
		if err != nil {
			return nil, define{}, fileError(err, src.Name)
		}
		var firstHere define
		for _, t := range set.Templates() {
			d, defName := define{t.Tree, f}, t.Name()
			main := defName == src.Name || defName == name
			if main {
				defName = name
			}
			defines = defines || i >= len(parts) && !main
			empty := parse.IsEmptyTree(d.Root)
			if old, ok := c.defs[defName]; ok && empty {
				continue
			} else if ok && old.file == f && !parse.IsEmptyTree(old.Root) {
				return nil, define{}, at(d.Root, "multiple definition of template %q", defName)
			}
			c.defs[defName] = d
			if i < len(parts) || empty {
				continue
			}
			if main {
				if root = d; firstMain.Tree == nil {
					firstMain = d
				}
			} else if firstHere.Tree == nil || d.Root.Pos < firstHere.Root.Pos {
				firstHere = d
			}
		}
		if first.Tree == nil {
			first = firstHere
		}
	}
	isFile := func(called string) bool { return called == name || c.defs[called].Tree == nil }
	if !defines && firstMain.Tree != nil && !slices.ContainsFunc(calls(root.Root), isFile) {
		root, c.defs[name] = firstMain, firstMain
		c.chose = decide("f0", "No page file has a {{define}}.")
	} else if root.Tree == nil && first.Tree != nil {
		root = c.defs[first.Name]
		c.chose = decide("f2", "No page file has text outside {{define}}, and %q is the first {{define}}.", first.Name)
	} else {
		if root.Tree == nil {
			root = c.defs[name] // an empty page
		}
		c.chose = decide("f1", "It is the last page file with text outside {{define}}.")
	}
	c.chose.At = Place{File: root.file.shown(), Line: 1}
	c.findCycles()
	return c, root, nil
}

// inline returns a copy of the text of d with each call replaced by the text of
// the template that it calls. A call that can come back to itself stays.
func (c *composer) inline(d define, made *composed, calls []Place) (*parse.ListNode, error) {
	list := copyNode(d.Root).(*parse.ListNode)
	own := variables(list)
	var err error
	visit(list, func(n parse.Node) {
		if pipe, ok := n.(*parse.PipeNode); ok && err == nil && slices.ContainsFunc(pipe.Decl, func(v *parse.VariableNode) bool { return v.Ident[0] == "$" }) {
			err = at(n, "$ is the state of the page: give the variable a name, such as $x")
		}
		l, ok := n.(*parse.ListNode)
		if !ok || err != nil {
			return
		}
		nodes := l.Nodes
		l.Nodes = nil
		for _, n := range nodes {
			if n.Type() != parse.NodeText && made.files[n] == nil {
				made.files[n] = d.file // the nodes of a called template have their file already
				made.note(n, d.file, calls)
			}
			if t, ok := n.(*parse.TemplateNode); !ok {
				addNode(l, n)
			} else if err = c.call(l, t, d, own, made); err != nil {
				return
			}
		}
	})
	return list, err
}

func (c *composer) call(out *parse.ListNode, n *parse.TemplateNode, in define, own map[string]bool, made *composed) error {
	def, ok := c.defs[n.Name]
	if !ok {
		return at(n, "no template has the name %q", n.Name)
	}
	if n.Pipe != nil && len(n.Pipe.Decl) > 0 {
		return at(n, "{{template}} cannot set a variable: set it in an action before the call")
	}
	if c.cycles[n.Name] {
		made.decided(n, decide("b1", "The template %q can call itself.", n.Name))
		addNode(out, n)
		return nil
	}
	body, err := c.inline(def, made, made.callsTo(n))
	if err != nil {
		return err
	}
	rename(body, own)
	if n.Pipe == nil || n.Pipe.String() == "." {
		made.decided(n, decide("b3", "The template %q gets the value around the call.", n.Name))
		for _, b := range body.Nodes {
			addNode(out, b)
		}
		return nil
	}
	page := n.Pipe.String() == "$"
	if page {
		made.decided(n, decide("b3", "The template %q gets the state of the page.", n.Name))
	} else {
		made.decided(n, decide("b2", "The template %q gets %s.", n.Name, n.Pipe))
	}
	with := in.file.withAt(n)
	with.List = body
	made.files[with], made.page[with] = in.file, page
	if made.origins != nil {
		made.origins[with] = made.origins[n]
	}
	addNode(out, with)
	return nil
}

// addNode adds n to a list. It joins two texts that meet, so that the texts and
// the slots of the page do not show where a call was.
func addNode(l *parse.ListNode, n parse.Node) {
	if t, ok := n.(*parse.TextNode); ok && len(l.Nodes) > 0 {
		if last, ok := l.Nodes[len(l.Nodes)-1].(*parse.TextNode); ok {
			last.Text = slices.Concat(last.Text, t.Text)
			return
		}
	}
	l.Nodes = append(l.Nodes, n)
}

// variables returns the names of the variables in a template.
func variables(l *parse.ListNode) map[string]bool {
	names := map[string]bool{}
	visit(l, func(n parse.Node) {
		if v, ok := n.(*parse.VariableNode); ok && v.Ident[0] != "$" {
			names[v.Ident[0]] = true
		}
	})
	return names
}

// renamed is a letter that Compile puts at the end of a variable. Nobody types it.
const renamed = "\u02b9"

// rename gives each variable of body that is also in the template around it a
// new name. A template has its own variables, also when it is written in place
// of its call.
func rename(body *parse.ListNode, around map[string]bool) {
	names, fresh := variables(body), map[string]string{}
	for name := range names {
		if !around[name] {
			continue
		}
		to := name + renamed
		for names[to] || around[to] {
			to += renamed
		}
		fresh[name] = to
	}
	if len(fresh) == 0 {
		return
	}
	visit(body, func(n parse.Node) {
		if v, ok := n.(*parse.VariableNode); ok && fresh[v.Ident[0]] != "" {
			v.Ident[0] = fresh[v.Ident[0]]
		}
	})
}

// calls returns the names of the templates that a list calls.
func calls(l *parse.ListNode) (names []string) {
	visit(l, func(n parse.Node) {
		if t, ok := n.(*parse.TemplateNode); ok {
			names = append(names, t.Name)
		}
	})
	return names
}

func (c *composer) findCycles() {
	graph := map[string][]string{}
	for name, d := range c.defs {
		graph[name] = calls(d.Root)
	}
	for name := range graph {
		if reaches(name, name, graph, map[string]bool{}) {
			c.cycles[name] = true
		}
	}
}

func reaches(from, to string, graph map[string][]string, seen map[string]bool) bool {
	for _, next := range graph[from] {
		if next == to {
			return true
		}
		if !seen[next] {
			seen[next] = true
			if reaches(next, to, graph, seen) {
				return true
			}
		}
	}
	return false
}

// called returns the templates that list still calls, directly or through each
// other, with their own calls written out.
func (c *composer) called(list *parse.ListNode, made *composed) (map[string]*parse.ListNode, error) {
	bodies := map[string]*parse.ListNode{}
	for next := calls(list); len(next) > 0; {
		name := next[len(next)-1]
		next = next[:len(next)-1]
		if bodies[name] != nil {
			continue
		}
		body, err := c.inline(c.defs[name], made, nil)
		if err != nil {
			return nil, err
		}
		bodies[name] = body
		next = append(next, calls(body)...)
	}
	return bodies, nil
}

// composedText writes a composed page as one template text. Since Go 1.27 a node
// prints the delimiters of its own parse, and those of a copied node are not {{ }}.
func composedText(page *parse.ListNode, called map[string]*parse.ListNode) string {
	var b strings.Builder
	b.WriteString(page.String())
	for _, name := range slices.Sorted(maps.Keys(called)) {
		b.WriteString("{{define " + strconv.Quote(name) + "}}" + called[name].String() + "{{end}}")
	}
	return strings.NewReplacer(left, "{{", right, "}}").Replace(b.String())
}
