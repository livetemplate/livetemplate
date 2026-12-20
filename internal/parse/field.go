package parse

import (
	"text/template/parse"
)

// Shared sentinel — assign to tree.Statics only; never mutate elements directly.
var defaultFieldStatics = []string{"", ""}

// createSingleDynamicTree creates a tree node with a single dynamic value at position 0.
func createSingleDynamicTree(value string, ctx *Context) *TreeNode {
	tree := NewTreeNode()
	if ctx.ShouldIncludeStatics() {
		tree.Statics = defaultFieldStatics
	}
	tree.SetDynamic(0, value)
	return tree
}

// handleAction processes {{.Field}}, {{.Method}}, {{$var}}, and function calls.
// It runs the user's commands, then gives the value, with its type, to the
// escaper chain that html/template chose for the action's context.
func handleAction(node *parse.ActionNode, eval *evaluator, data interface{}, varCtx *varContext, ctx *Context) (*TreeNode, error) {
	slot, ok := eval.slots[node]
	if !ok {
		return nil, &ParseError{Phase: "eval", NodeType: "action", Expr: node.String(), Msg: "action has no escaper"}
	}
	val, err := eval.evalCmds(slot.cmds, dot(data, varCtx), varCtx)
	if err != nil {
		return nil, &ParseError{
			Phase: "eval", NodeType: "action",
			Expr: node.String(),
			Err:  err,
		}
	}
	return createSingleDynamicTree(slot.escape(val), ctx), nil
}
