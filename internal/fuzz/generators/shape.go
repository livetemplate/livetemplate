package generators

import (
	"html/template"
	"maps"
	"math/rand"
	"slices"
	"text/template/parse"
)

// Shape is what a template reads of a value: its fields, the rows of a list or
// the values of a map, and the constants that the template compares it with.
// Make gives a value that fits it. So a template file needs no Go type to run.
type Shape struct {
	fields      map[string]*Shape
	rows        *Shape
	same        *Shape // the data of a template that calls itself
	list, keyed bool
	keys        []string // of the values that the template reads by name
	compared    bool     // with a value that is not a constant
	constants   []any
}

// ShapeOf is the shape of the data of set, without .lvt, which core adds.
func ShapeOf(set *template.Template) *Shape {
	r := shapeReader{set: set, open: map[string]*Shape{}}
	root := &Shape{}
	r.list(set.Tree.Root, root, map[string]*Shape{"$": root})
	delete(root.fields, "lvt")
	return root
}

func (s *Shape) at(path []string) *Shape {
	for _, name := range path {
		if s.fields == nil {
			s.fields = map[string]*Shape{}
		}
		if s.fields[name] == nil {
			s.fields[name] = &Shape{}
		}
		s = s.fields[name]
	}
	return s
}

func (s *Shape) row() *Shape {
	if s.rows == nil {
		s.rows = &Shape{}
	}
	return s.rows
}

type shapeReader struct {
	set  *template.Template
	open map[string]*Shape // the data of each open call
}

func (r *shapeReader) list(list *parse.ListNode, dot *Shape, vars map[string]*Shape) {
	if list == nil {
		return
	}
	for _, n := range list.Nodes {
		switch n := n.(type) {
		case *parse.ActionNode:
			r.pipe(n.Pipe, dot, vars)
		case *parse.IfNode:
			r.branch(&n.BranchNode, dot, vars)
		case *parse.WithNode:
			r.branch(&n.BranchNode, dot, vars)
		case *parse.RangeNode:
			r.branch(&n.BranchNode, dot, vars)
		case *parse.TemplateNode:
			arg := &Shape{}
			if n.Pipe != nil {
				arg = r.pipe(n.Pipe, dot, vars)
			}
			if first := r.open[n.Name]; first != nil {
				if arg != first {
					arg.same = first
				}
			} else if called := r.set.Lookup(n.Name); called != nil && called.Tree != nil {
				r.open[n.Name] = arg
				r.list(called.Tree.Root, arg, map[string]*Shape{"$": arg})
				delete(r.open, n.Name)
			}
		}
	}
}

func (r *shapeReader) branch(n *parse.BranchNode, dot *Shape, vars map[string]*Shape) {
	vars = maps.Clone(vars)
	value := r.pipe(n.Pipe, dot, vars)
	inside := dot
	switch n.NodeType {
	case parse.NodeWith:
		inside = value
	case parse.NodeRange:
		value.list = !value.keyed
		inside = value.row()
		if decl := n.Pipe.Decl; len(decl) > 0 {
			vars[decl[0].Ident[0]] = &Shape{}
			vars[decl[len(decl)-1].Ident[0]] = inside
		}
	}
	r.list(n.List, inside, maps.Clone(vars))
	r.list(n.ElseList, dot, maps.Clone(vars))
}

func (r *shapeReader) pipe(p *parse.PipeNode, dot *Shape, vars map[string]*Shape) *Shape {
	value := &Shape{}
	for _, cmd := range p.Cmds {
		value = r.command(cmd, dot, vars)
	}
	for _, v := range p.Decl {
		if !p.IsAssign {
			vars[v.Ident[0]] = value
		}
	}
	return value
}

func (r *shapeReader) command(cmd *parse.CommandNode, dot *Shape, vars map[string]*Shape) *Shape {
	fn, isFunc := cmd.Args[0].(*parse.IdentifierNode)
	if !isFunc {
		for _, arg := range cmd.Args[1:] {
			r.arg(arg, dot, vars)
		}
		return r.arg(cmd.Args[0], dot, vars)
	}
	var args []*Shape
	var constants []any
	for _, arg := range cmd.Args[1:] {
		args = append(args, r.arg(arg, dot, vars))
		switch arg := arg.(type) {
		case *parse.StringNode:
			constants = append(constants, arg.Text)
		case *parse.BoolNode:
			constants = append(constants, arg.True)
		case *parse.NumberNode:
			if arg.IsInt {
				constants = append(constants, int(arg.Int64))
			}
		case *parse.PipeNode:
			if fn, ok := arg.Cmds[0].Args[0].(*parse.IdentifierNode); ok && fn.Ident == "len" {
				constants = append(constants, 0, 2, 3)
			}
		}
	}
	switch fn.Ident {
	case "len":
		args[0].list = !args[0].keyed
	case "index":
		if len(constants) > 0 {
			_, args[0].list = constants[0].(int)
			if key, ok := constants[0].(string); ok {
				args[0].keys = append(args[0].keys, key)
			}
		}
		args[0].keyed = !args[0].list
		return args[0].row()
	case "eq", "ne", "lt", "le", "gt", "ge":
		if len(constants) == 0 && fn.Ident != "eq" && fn.Ident != "ne" {
			constants = []any{1, 2}
		}
		for _, arg := range args {
			arg.compared = true
			arg.constants = append(arg.constants, constants...)
		}
	case "and", "or":
		return args[len(args)-1]
	}
	return &Shape{}
}

func (r *shapeReader) arg(n parse.Node, dot *Shape, vars map[string]*Shape) *Shape {
	switch n := n.(type) {
	case *parse.DotNode:
		return dot
	case *parse.FieldNode:
		return dot.at(n.Ident)
	case *parse.VariableNode:
		if v := vars[n.Ident[0]]; v != nil {
			return v.at(n.Ident[1:])
		}
	case *parse.ChainNode:
		return r.arg(n.Node, dot, vars).at(n.Field)
	case *parse.PipeNode:
		return r.pipe(n, dot, vars)
	}
	return &Shape{}
}

// Make makes a value of the shape. With full, no list or text is empty, so each
// {{if}} and {{range}} shows its first branch, except those that compare.
func (s *Shape) Make(r *rand.Rand, full bool) map[string]any {
	value, _ := s.make(r, full, 0).(map[string]any)
	return value
}

func (s *Shape) make(r *rand.Rand, full bool, depth int) any {
	if s.same != nil {
		s = s.same
	}
	switch {
	case depth > 12:
		return nil
	case s.list:
		n := 2
		if !full {
			n = r.Intn(4)
		}
		if depth > 6 {
			n = 0
		}
		rows := make([]any, n)
		for i := range rows {
			rows[i] = s.row().make(r, full, depth+1)
		}
		return rows
	case s.keyed:
		values := map[string]any{}
		for _, key := range append([]string{"", "1", "a", "b"}, s.keys...) {
			if full || r.Intn(2) == 0 {
				values[key] = s.row().make(r, full, depth+1)
			}
		}
		return values
	case len(s.fields) > 0:
		value := map[string]any{}
		for _, name := range slices.Sorted(maps.Keys(s.fields)) {
			value[name] = s.fields[name].make(r, full, depth+1)
		}
		return value
	case s.compared:
		constants := s.constants
		if len(constants) == 0 {
			constants = []any{"a", "b"}
		}
		c := constants[r.Intn(len(constants))]
		if full || r.Intn(2) == 0 {
			return c
		}
		switch c := c.(type) {
		case int:
			return c + r.Intn(3) - 1
		case bool:
			return !c
		}
		return "other"
	case !full && r.Intn(3) == 0:
		return []any{"", nil, false}[r.Intn(3)]
	}
	return []any{"a", `b&<c>'"+`, "1"}[r.Intn(3)]
}
