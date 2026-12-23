package parse

import (
	"reflect"
	"slices"
	"strconv"
	"text/template/parse"
)

// lvtName is the one name that a template cannot read from the state.
const lvtName = "lvt"

// dotVar has the dot of a template that calls itself. So each part of the template
// reads a variable and does not call Data.Dot.
const dotVar = "$" + renamed

// binder changes a page so that it reads a context.Data:
//
//	.lvt.X, $.lvt.X     ->  $.Lvt.X
//	.X, $.X             ->  .State.X and $.State.X, or ($.Call "X") for a method
//	{{template "t" .X}} ->  {{template "t" ($.With .X)}}
//
// Thus $ is the state in each template, and lvt works in each place. In a range or
// a with, . and .X stay as they are, because these set the dot. In a template that
// calls itself, .X is a name of the variable dotVar.
type binder struct {
	calls    *composed
	state    reflect.Type    // the type of the state, or nil if it is not known
	dot      string          // what the dot is: "State" or "$" for the state, dotVar, or "" after a range or a with
	same     map[string]bool // the variables that are the state, as after {{$x := .}}
	assigned map[string]bool // the variables that change
	file     *file           // the file of the nodes
}

// bind changes a page, or a template that calls itself.
func bind(list *parse.ListNode, calls *composed, state reflect.Type, dot string) {
	(&binder{calls: calls, state: state, assigned: assigned(list)}).list(list, dot)
}

func (b *binder) list(l *parse.ListNode, dot string) {
	if l == nil {
		return
	}
	defer func(around map[string]bool) { b.same = around }(b.same)
	for _, n := range l.Nodes {
		if f := b.calls.files[n]; f != nil {
			b.file = f
		}
		b.dot = dot
		around := b.same
		switch n := n.(type) {
		case *parse.ActionNode:
			b.pipe(n.Pipe)
			continue // its variable is for the nodes after it too
		case *parse.IfNode:
			b.pipe(n.Pipe)
			b.list(n.List, dot)
			b.list(n.ElseList, dot)
		case *parse.RangeNode:
			b.pipe(n.Pipe)
			b.declare(n.Pipe, false) // it is a row
			b.list(n.List, "")
			b.list(n.ElseList, dot)
		case *parse.WithNode:
			in := ""
			if b.calls.page[n] {
				// A call with $: the pipe stays $, the Data. So the body runs also
				// when the state is an empty map.
				in = "State"
			} else {
				if b.pipe(n.Pipe) {
					in = "$"
				}
			}
			b.list(n.List, in)
			b.list(n.ElseList, dot)
		case *parse.TemplateNode:
			b.pipe(n.Pipe)
			var with parse.Node = &parse.NilNode{NodeType: parse.NodeNil, Pos: n.Pos}
			if n.Pipe != nil {
				with = n.Pipe
			}
			n.Pipe = b.file.call(n.Pos, "With", with)
			n.Pipe.Line = n.Line
		}
		b.same = around
	}
}

// isState says that n is the state of the page, and not a part of it.
func (b *binder) isState(n parse.Node) bool {
	switch n := bare(n).(type) {
	case *parse.DotNode:
		return b.dot == "State" || b.dot == "$"
	case *parse.VariableNode:
		return n.Ident[0] == "$" || b.same[n.Ident[0]]
	}
	return false
}

// bare returns the dot or the variable that n is, also in brackets, or nil.
func bare(n parse.Node) parse.Node {
	switch n := n.(type) {
	case *parse.DotNode:
		return n
	case *parse.VariableNode:
		if len(n.Ident) == 1 {
			return n
		}
	case *parse.PipeNode:
		if n != nil && len(n.Decl) == 0 && len(n.Cmds) == 1 && len(n.Cmds[0].Args) == 1 {
			return bare(n.Cmds[0].Args[0])
		}
	}
	return nil
}

// assigned returns the variables that an action changes, as in {{$x = 1}}.
func assigned(l *parse.ListNode) map[string]bool {
	names := map[string]bool{}
	visit(l, func(n parse.Node) {
		if pipe, ok := n.(*parse.PipeNode); ok && pipe.IsAssign {
			for _, v := range pipe.Decl {
				names[v.Ident[0]] = true
			}
		}
	})
	return names
}

// pipe changes a pipe. It says if the value is the state.
func (b *binder) pipe(p *parse.PipeNode) (isState bool) {
	if p == nil {
		return false
	}
	if len(p.Cmds) == 1 && len(p.Cmds[0].Args) == 1 {
		isState = b.isState(p.Cmds[0].Args[0])
	}
	for ci, c := range p.Cmds {
		for i, a := range c.Args {
			c.Args[i] = b.arg(a, i == 0 && (len(c.Args) > 1 || ci > 0))
		}
	}
	b.declare(p, isState)
	return isState
}

// declare notes if the variables of a pipe are the state. The map does not change,
// because the nodes around this one still use it.
func (b *binder) declare(p *parse.PipeNode, isState bool) {
	for _, v := range p.Decl {
		name := v.Ident[0]
		if is := isState && !b.assigned[name]; is != b.same[name] {
			same := map[string]bool{name: is}
			for other, is := range b.same {
				if other != name {
					same[other] = is
				}
			}
			b.same = same
		}
	}
}

// arg changes one word of a command. args says that it gets arguments.
func (b *binder) arg(n parse.Node, args bool) parse.Node {
	switch n := n.(type) {
	case *parse.PipeNode:
		b.pipe(n)
	case *parse.ChainNode:
		if value := bare(n.Node); b.isState(value) || value != nil && n.Field[0] == lvtName { // ($).X
			return b.arg(b.file.variable(n.Pos, slices.Concat([]string{"$"}, n.Field)), args)
		}
		n.Node = b.arg(n.Node, false)
	case *parse.DotNode:
		switch b.dot {
		case dotVar:
			return b.file.variable(n.Pos, []string{dotVar})
		case "State":
			b.whole()
			return b.file.field(n.Pos, "State")
		}
	case *parse.FieldNode:
		switch {
		case b.dot == "$" || n.Ident[0] == lvtName:
			return b.arg(b.file.variable(n.Pos, slices.Concat([]string{"$"}, n.Ident)), args)
		case b.dot == "":
		case b.dot == dotVar:
			return b.file.variable(n.Pos, slices.Concat([]string{dotVar}, n.Ident))
		case b.once(n.Ident, args):
			return b.call(n.Pos, n.Ident)
		default:
			n.Ident = slices.Concat([]string{"State"}, n.Ident)
		}
	case *parse.VariableNode:
		switch {
		case len(n.Ident) > 1 && n.Ident[1] == lvtName:
			n.Ident = slices.Concat([]string{"$", "Lvt"}, n.Ident[2:])
		case n.Ident[0] != "$" && (len(n.Ident) == 1 || !b.same[n.Ident[0]]):
		case b.once(n.Ident[1:], args):
			return b.call(n.Pos, n.Ident[1:])
		default:
			if len(n.Ident) == 1 {
				b.whole()
			}
			n.Ident = slices.Concat([]string{"$", "State"}, n.Ident[1:])
		}
	}
	return n
}

// whole notes that the page reads the state as one value.
func (b *binder) whole() {
	if b.state == nil {
		b.calls.names["."] = true
	}
}

// once says that a name of the state is a method that Data.Call can run.
func (b *binder) once(ident []string, args bool) bool {
	if len(ident) == 0 || args && len(ident) == 1 {
		return false
	}
	if b.state == nil {
		b.calls.names[ident[0]] = true
		return false
	}
	return callable(b.state, ident[0])
}

// callable says that name is a method of state that Data.Call can run.
func callable(state reflect.Type, name string) bool {
	m, ok := state.MethodByName(name)
	if !ok || m.Type.NumIn() != 1 {
		return false
	}
	// This is the rule of Go for a method. It reports the others.
	out := m.Type.NumOut()
	return out == 1 || out == 2 && m.Type.Out(1) == reflect.TypeFor[error]()
}

// call returns ($.Call "X").Y for .X.Y. Go gives an error for a name of a nil value,
// but not after a call. So a method that can give nil without a type gets CallFor.
func (b *binder) call(pos parse.Pos, ident []string) parse.Node {
	text := func(s string) parse.Node {
		n := b.file.donors.text
		n.Pos, n.Text, n.Quoted = pos, s, strconv.Quote(s)
		return &n
	}
	if len(ident) == 1 {
		return b.file.call(pos, "Call", text(ident[0]))
	}
	chain := b.file.donors.chain
	chain.Pos, chain.Field = pos, ident[1:]
	if m, _ := b.state.MethodByName(ident[0]); m.Type.Out(0) == reflect.TypeFor[any]() {
		chain.Node = b.file.call(pos, "CallFor", text(ident[0]), text(ident[1]))
	} else {
		chain.Node = b.file.call(pos, "Call", text(ident[0]))
	}
	return &chain
}
