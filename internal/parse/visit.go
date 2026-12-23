package parse

import "text/template/parse"

// visit calls fn for node and for each node below it, from the top down.
func visit(node parse.Node, fn func(parse.Node)) {
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return
		}
		fn(n)
		for _, child := range n.Nodes {
			visit(child, fn)
		}
	case *parse.PipeNode:
		if n == nil {
			return
		}
		fn(n)
		for _, v := range n.Decl {
			fn(v)
		}
		for _, cmd := range n.Cmds {
			fn(cmd)
			for _, arg := range cmd.Args {
				visit(arg, fn)
			}
		}
	case *parse.IfNode:
		fn(n)
		visitBranch(&n.BranchNode, fn)
	case *parse.WithNode:
		fn(n)
		visitBranch(&n.BranchNode, fn)
	case *parse.RangeNode:
		fn(n)
		visitBranch(&n.BranchNode, fn)
	case *parse.ActionNode:
		fn(n)
		visit(n.Pipe, fn)
	case *parse.TemplateNode:
		fn(n)
		visit(n.Pipe, fn)
	case *parse.ChainNode:
		fn(n)
		visit(n.Node, fn)
	default:
		fn(n)
	}
}

func visitBranch(b *parse.BranchNode, fn func(parse.Node)) {
	visit(b.Pipe, fn)
	visit(b.List, fn)
	visit(b.ElseList, fn)
}

// copyNode copies n and all below it. Copy of text/template/parse shares the
// node inside a chain, such as (index .Rows 0).Name.
func copyNode(n parse.Node) parse.Node {
	n = n.Copy()
	visit(n, func(n parse.Node) {
		if chain, ok := n.(*parse.ChainNode); ok {
			chain.Node = chain.Node.Copy()
		}
	})
	return n
}
