package parse

import (
	"strings"
	"text/template/parse"
)

// varContext holds variable bindings for template execution.
type varContext struct {
	parent interface{} // Original root data (for $ access)
	vars   orderedVars // Variable bindings ($index, $value, etc.)
	dot    interface{} // Current dot context
	// outer is the scope this one copied its variables from, and declared
	// the names this scope declared itself. An assignment ({{$x = ...}})
	// writes through to the scope that declared $x, as text/template does,
	// so a value set inside a range or with is seen after it.
	outer    *varContext
	declared map[string]bool
}

// declare binds name in this scope only ({{$x := ...}}, range variables).
func (vc *varContext) declare(name string, value interface{}) {
	vc.vars.Set(name, value)
	if vc.declared == nil {
		vc.declared = make(map[string]bool, 1)
	}
	vc.declared[name] = true
}

// assign sets name in this scope and in each outer one, up to the scope
// that declared it ({{$x = ...}}).
func (vc *varContext) assign(name string, value interface{}) {
	for c := vc; c != nil; c = c.outer {
		c.vars.Set(name, value)
		if c.declared[name] {
			return
		}
	}
}

// varPair represents a single variable binding.
type varPair struct {
	key   string
	value interface{}
}

// orderedVars is a deterministic ordered map that preserves insertion order.
type orderedVars struct {
	pairs []varPair
	index map[string]int
}

const defaultVarCapacity = 2

func newOrderedVars() orderedVars {
	return orderedVars{
		pairs: make([]varPair, 0, defaultVarCapacity),
		index: make(map[string]int, defaultVarCapacity),
	}
}

func (ov *orderedVars) Set(key string, value interface{}) {
	if key == "" {
		return
	}
	if pos, exists := ov.index[key]; exists {
		ov.pairs[pos].value = value
		return
	}
	pos := len(ov.pairs)
	ov.pairs = append(ov.pairs, varPair{key: key, value: value})
	ov.index[key] = pos
}

func (ov orderedVars) Get(key string) (interface{}, bool) {
	pos, exists := ov.index[key]
	if !exists {
		return nil, false
	}
	return ov.pairs[pos].value, true
}

func (ov orderedVars) Len() int {
	return len(ov.pairs)
}

func (ov orderedVars) Range(fn func(key string, value interface{})) {
	for _, pair := range ov.pairs {
		fn(pair.key, pair.value)
	}
}

// registerVarDeclaration evaluates a variable declaration and registers it in varCtx.
func registerVarDeclaration(eval *evaluator, actionNode *parse.ActionNode, varCtx *varContext) error {
	if len(actionNode.Pipe.Cmds) == 0 {
		return &ParseError{
			Phase: "eval", NodeType: "var",
			Msg: "variable declaration has no right-hand side expression",
		}
	}

	// Evaluate the RHS pipe once (not per declaration variable)
	value, err := eval.evalPipe(actionNode.Pipe, varCtx.dot, varCtx)
	if err != nil {
		return &ParseError{Phase: "eval", NodeType: "var", Err: err}
	}

	for _, decl := range actionNode.Pipe.Decl {
		varName := strings.TrimPrefix(decl.Ident[0], "$")
		if actionNode.Pipe.IsAssign {
			varCtx.assign(varName, value)
		} else {
			varCtx.declare(varName, value)
		}
	}
	return nil
}

// assignsVars reports whether a template body assigns a variable
// ({{$x = ...}}) anywhere inside it. Such a range must build its items in
// order, because an assignment in one item is seen by the next.
func assignsVars(node parse.Node) bool {
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return false
		}
		for _, c := range n.Nodes {
			if assignsVars(c) {
				return true
			}
		}
	case *parse.ActionNode:
		return n.Pipe != nil && n.Pipe.IsAssign
	case *parse.IfNode:
		return pipeAssigns(n.Pipe) || assignsVars(n.List) || assignsVars(n.ElseList)
	case *parse.RangeNode:
		return pipeAssigns(n.Pipe) || assignsVars(n.List) || assignsVars(n.ElseList)
	case *parse.WithNode:
		return pipeAssigns(n.Pipe) || assignsVars(n.List) || assignsVars(n.ElseList)
	}
	return false
}

func pipeAssigns(p *parse.PipeNode) bool { return p != nil && p.IsAssign }
