package parse

import (
	"html/template"
	"maps"
	"slices"
	"strconv"
	"strings"
	texttemplate "text/template"
	"text/template/parse"
)

// Source is one template file. Errors show its Name.
type Source struct{ Name, Text string }

// file is a source, and a {{with}} of it. A node knows its file only through a
// private field, which a copy of the node keeps. So a copy of with can stand
// at each position of the file.
type file struct {
	Source
	with *parse.WithNode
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
}

// compose reads the files and returns the page with its calls written out. page
// is the files of the page, and parts are other files, with {{define}} blocks
// that page can call or replace.
func compose(name string, parts, page []Source, funcs template.FuncMap) (*composer, define, error) {
	c := &composer{defs: map[string]define{}, cycles: map[string]bool{}}
	var root, first, firstMain define
	for i, src := range slices.Concat(parts, page) {
		text, err := stripComments(src)
		if err != nil {
			return nil, define{}, err
		}
		src.Text = expandBrackets(text)
		f := &file{Source: src}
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
	if len(c.defs) == 1 && firstMain.Tree != nil && len(calls(root.Root)) == 0 {
		root, c.defs[name] = firstMain, firstMain // no file has a {{define}}
	} else if root.Tree == nil && first.Tree != nil {
		root = c.defs[first.Name]
	} else if root.Tree == nil {
		root = c.defs[name] // an empty page
	}
	c.findCycles()
	return c, root, nil
}

// inline returns a copy of the text of d with each call replaced by the text of
// the template that it calls. A call that can come back to itself stays.
func (c *composer) inline(d define) (*parse.ListNode, error) {
	list := copyNode(d.Root).(*parse.ListNode)
	own := variables(list)
	var err error
	visit(list, func(n parse.Node) {
		l, ok := n.(*parse.ListNode)
		if !ok || err != nil {
			return
		}
		nodes := l.Nodes
		l.Nodes = nil
		for _, n := range nodes {
			if t, ok := n.(*parse.TemplateNode); !ok {
				addNode(l, n)
			} else if err = c.call(l, t, d, own); err != nil {
				return
			}
		}
	})
	return list, err
}

func (c *composer) call(out *parse.ListNode, n *parse.TemplateNode, in define, own map[string]bool) error {
	def, ok := c.defs[n.Name]
	if !ok {
		return at(n, "no template has the name %q", n.Name)
	}
	if n.Pipe != nil && len(n.Pipe.Decl) > 0 {
		return at(n, "{{template}} cannot set a variable: set it in an action before the call")
	}
	if c.cycles[n.Name] {
		addNode(out, copyNode(n))
		return nil
	}
	body, err := c.inline(def)
	if err != nil {
		return err
	}
	rename(body, own)
	if n.Pipe == nil || n.Pipe.String() == "." {
		for _, b := range body.Nodes {
			addNode(out, b)
		}
		return nil
	}
	with, err := in.file.withAt(n)
	if err != nil {
		return err
	}
	with.List = body
	addNode(out, with)
	return nil
}

// withAt returns {{with}} at the position of the call n, with its value.
func (f *file) withAt(n *parse.TemplateNode) (*parse.WithNode, error) {
	if f.with == nil {
		t := parse.New(f.Name)
		t.Mode = parse.SkipFuncCheck
		if _, err := t.Parse(f.Text+" {{with .}}{{end}}", "", "", map[string]*parse.Tree{}); err != nil {
			return nil, fileError(err, f.Name)
		}
		f.with = t.Root.Nodes[len(t.Root.Nodes)-1].(*parse.WithNode)
	}
	with := *f.with
	with.Pos, with.Line, with.Pipe = n.Pos, n.Line, copyNode(n.Pipe).(*parse.PipeNode)
	return &with, nil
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
func (c *composer) called(list *parse.ListNode) (map[string]*parse.ListNode, error) {
	bodies := map[string]*parse.ListNode{}
	for next := calls(list); len(next) > 0; {
		name := next[len(next)-1]
		next = next[:len(next)-1]
		if bodies[name] != nil {
			continue
		}
		body, err := c.inline(c.defs[name])
		if err != nil {
			return nil, err
		}
		bodies[name] = body
		next = append(next, calls(body)...)
	}
	return bodies, nil
}

// composedText writes a composed page as one template text.
func composedText(page *parse.ListNode, called map[string]*parse.ListNode) string {
	var b strings.Builder
	b.WriteString(page.String())
	for _, name := range slices.Sorted(maps.Keys(called)) {
		b.WriteString("{{define " + strconv.Quote(name) + "}}" + called[name].String() + "{{end}}")
	}
	return b.String()
}
