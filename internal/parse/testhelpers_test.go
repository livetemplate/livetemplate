package parse

import (
	"html/template"
	"testing"
	"text/template/parse"
)

// parseEscaped parses a template with Parse, so its output actions have the
// escapers html/template chose for them.
func parseEscaped(t *testing.T, tmplStr string, funcs template.FuncMap) *Template {
	t.Helper()
	tmpl, err := Parse(tmplStr, funcs)
	if err != nil {
		t.Fatalf("failed to parse template %q: %v", tmplStr, err)
	}
	return tmpl
}

// parseActionNode parses a template string and extracts the first ActionNode,
// with an evaluator that has its escaper.
func parseActionNode(t *testing.T, tmplStr string, funcs template.FuncMap) (*parse.ActionNode, *evaluator) {
	t.Helper()
	tmpl := parseEscaped(t, tmplStr, funcs)
	for _, node := range tmpl.ast.Root.Nodes {
		if action, ok := node.(*parse.ActionNode); ok {
			return action, tmpl.evaluator()
		}
	}
	t.Fatalf("no ActionNode found in template %q", tmplStr)
	return nil, nil
}

// parseRangeNode parses a template string and extracts the first RangeNode,
// with an evaluator that has the escapers of its actions.
func parseRangeNode(t *testing.T, tmplStr string) (*parse.RangeNode, *evaluator) {
	t.Helper()
	tmpl := parseEscaped(t, tmplStr, nil)
	for _, node := range tmpl.ast.Root.Nodes {
		if rangeNode, ok := node.(*parse.RangeNode); ok {
			return rangeNode, tmpl.evaluator()
		}
	}
	t.Fatalf("no RangeNode found in template %q", tmplStr)
	return nil, nil
}

// onlyRange returns the range of a template that is nothing but a range, which
// BuildTree puts in a slot of its own.
func onlyRange(t *testing.T, tree *TreeNode) *TreeNode {
	t.Helper()
	if len(tree.Dynamics) != 1 {
		t.Fatalf("expected the range in one slot, got %d", len(tree.Dynamics))
	}
	node, ok := tree.Dynamics[0].(*TreeNode)
	if !ok || !node.HasRange() {
		t.Fatalf("expected a range in slot 0, got %#v", tree.Dynamics[0])
	}
	return node
}
