package parse

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"text/template/parse"

	"github.com/livetemplate/livetemplate/internal/context"
)

// checkNames returns an error for each name in the page that the type of the
// state does not have. It reports only what Go refuses when that part of the page
// runs, also in a part that is hidden now. A type that Compile cannot know, such as
// any interface, is nil here, and each name of it passes.
func (p *Program) checkNames(state reflect.Type) error {
	c := &nameCheck{composer: p.composer, funcs: p.opts.Funcs, done: map[calledWith]bool{}}
	c.template(p.root, state, state)
	return errors.Join(c.errs...)
}

type nameCheck struct {
	*composer
	funcs    map[string]any
	done     map[calledWith]bool
	assigned map[string]bool // the variables that change, so their type can change too
	errs     []error
}

type calledWith struct {
	name string
	dot  reflect.Type
}

// types has the type of each variable.
type types map[string]reflect.Type

// template examines one template. Its variables are its own.
func (c *nameCheck) template(d define, dot, state reflect.Type) {
	around := c.assigned
	c.assigned = assigned(d.Root)
	c.list(d.Root, dot, types{"$": state})
	c.assigned = around
}

func (c *nameCheck) list(l *parse.ListNode, dot reflect.Type, vars types) {
	if l == nil {
		return
	}
	vars = maps.Clone(vars)
	for _, n := range l.Nodes {
		switch n := n.(type) {
		case *parse.ActionNode:
			c.declare(vars, n.Pipe, c.pipe(n.Pipe, dot, vars))
		case *parse.IfNode:
			in := maps.Clone(vars)
			c.declare(in, n.Pipe, c.pipe(n.Pipe, dot, vars))
			c.list(n.List, dot, in)
			c.list(n.ElseList, dot, in)
		case *parse.WithNode:
			in := maps.Clone(vars)
			value := c.pipe(n.Pipe, dot, vars)
			c.declare(in, n.Pipe, value)
			c.list(n.List, value, in)
			c.list(n.ElseList, dot, in)
		case *parse.RangeNode:
			in := maps.Clone(vars)
			key, row := rows(c.pipe(n.Pipe, dot, vars))
			if decl := n.Pipe.Decl; len(decl) == 1 {
				in[decl[0].Ident[0]] = c.fixed(decl[0], row)
			} else if len(decl) == 2 {
				in[decl[0].Ident[0]], in[decl[1].Ident[0]] = c.fixed(decl[0], key), c.fixed(decl[1], row)
			}
			c.list(n.List, row, in)
			c.list(n.ElseList, dot, in)
		case *parse.TemplateNode:
			with := calledWith{name: n.Name, dot: dot}
			if n.Pipe != nil || c.cycles[n.Name] {
				with.dot = c.pipe(n.Pipe, dot, vars)
			}
			if !c.done[with] {
				c.done[with] = true
				c.template(c.defs[n.Name], with.dot, vars["$"])
			}
		}
	}
}

func (c *nameCheck) declare(vars types, p *parse.PipeNode, t reflect.Type) {
	for _, v := range p.Decl {
		vars[v.Ident[0]] = c.fixed(v, t)
	}
}

func (c *nameCheck) fixed(v *parse.VariableNode, t reflect.Type) reflect.Type {
	if c.assigned[v.Ident[0]] {
		return nil
	}
	return t
}

// direct returns the type that has the names of t. It is nil for an interface,
// because only the value in it has the names.
func direct(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() == reflect.Interface || t == reflect.TypeFor[reflect.Value]() {
		return nil
	}
	return t
}

// rows returns the types of the key and of the row of a {{range}}.
func rows(t reflect.Type) (key, row reflect.Type) {
	if t = direct(t); t == nil {
		return nil, nil
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return reflect.TypeFor[int](), t.Elem()
	case reflect.Map:
		return t.Key(), t.Elem()
	}
	return nil, nil
}

// pipe examines the names in a pipe, and returns the type of its value.
func (c *nameCheck) pipe(p *parse.PipeNode, dot reflect.Type, vars types) (t reflect.Type) {
	if p == nil {
		return nil
	}
	for i, cmd := range p.Cmds {
		args := make([]reflect.Type, len(cmd.Args))
		for i, arg := range cmd.Args {
			args[i] = c.arg(arg, dot, vars)
		}
		if i > 0 {
			args = append(args, t) // the value before the | is the last argument
		}
		t = args[0]
		if f, ok := cmd.Args[0].(*parse.IdentifierNode); ok {
			t = c.result(f.Ident, args[1:])
		}
	}
	return t
}

// result returns the type that a function gives.
func (c *nameCheck) result(name string, args []reflect.Type) reflect.Type {
	if f, ok := c.funcs[name]; ok {
		return reflect.TypeOf(f).Out(0)
	}
	if name != "index" || len(args) == 0 {
		return nil
	}
	t := args[0]
	for range args[1:] {
		_, t = rows(t)
	}
	return t
}

func (c *nameCheck) arg(n parse.Node, dot reflect.Type, vars types) reflect.Type {
	switch n := n.(type) {
	case *parse.DotNode:
		return dot
	case *parse.PipeNode:
		return c.pipe(n, dot, vars)
	case *parse.ChainNode:
		if n.Field[0] == lvtName && bare(n.Node) != nil {
			return c.names(n, reflect.TypeFor[*context.TemplateContext](), n.Field[1:])
		}
		return c.names(n, c.arg(n.Node, dot, vars), n.Field)
	case *parse.FieldNode:
		if n.Ident[0] == lvtName {
			return c.names(n, reflect.TypeFor[*context.TemplateContext](), n.Ident[1:])
		}
		return c.names(n, dot, n.Ident)
	case *parse.VariableNode:
		if len(n.Ident) > 1 && n.Ident[1] == lvtName {
			return c.names(n, reflect.TypeFor[*context.TemplateContext](), n.Ident[2:])
		}
		return c.names(n, vars[n.Ident[0]], n.Ident[1:])
	case *parse.IdentifierNode: // a function without arguments
		return c.result(n.Ident, nil)
	}
	return nil
}

// names follows names from a type, and returns the type of the last one.
func (c *nameCheck) names(n parse.Node, t reflect.Type, names []string) reflect.Type {
	for _, name := range names {
		next, why := member(t, name)
		if why != "" {
			err := at(n, "{{%s}}: %s", n, why)
			if !slices.ContainsFunc(c.errs, func(e error) bool { return e.Error() == err.Error() }) {
				c.errs = append(c.errs, err)
			}
			return nil
		}
		t = next
	}
	return t
}

// member returns the type that a name of t gives, or why t does not have it. It
// follows evalField of text/template.
func member(t reflect.Type, name string) (member reflect.Type, why string) {
	base := direct(t)
	if base == nil {
		return nil, ""
	}
	if m, ok := reflect.PointerTo(base).MethodByName(name); ok {
		switch out := m.Type.NumOut(); {
		case out == 0:
			return nil, fmt.Sprintf("the method %s of %s gives no value", name, base)
		case out > 2 || out == 2 && m.Type.Out(1) != reflect.TypeFor[error]():
			return nil, fmt.Sprintf("the method %s of %s gives %d values. A template can use one value, or one value and an error", name, base, out)
		}
		return m.Type.Out(0), ""
	}
	switch base.Kind() {
	case reflect.Map:
		if reflect.TypeFor[string]().AssignableTo(base.Key()) {
			return base.Elem(), ""
		}
	case reflect.Struct:
		f, ok := base.FieldByName(name)
		if ok && f.IsExported() {
			return f.Type, ""
		}
		if ok {
			return nil, fmt.Sprintf("the field %s of %s is not exported", name, base)
		}
		for _, f := range reflect.VisibleFields(base) {
			if tag, _, _ := strings.Cut(f.Tag.Get("json"), ","); tag == name && f.IsExported() {
				return nil, fmt.Sprintf("%s has no field or method %s. A template reads the name in Go, which is %s", base, name, f.Name)
			}
		}
	}
	return nil, fmt.Sprintf("%s has no field or method %s", base, name)
}
