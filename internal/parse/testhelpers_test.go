package parse

import (
	"html/template"
	"testing"
	"text/template/parse"
)

// parseActionNode parses a template string and extracts the first ActionNode.
func parseActionNode(t *testing.T, tmplStr string, funcs template.FuncMap) *parse.ActionNode {
	t.Helper()
	tmpl := template.New("test")
	if funcs != nil {
		tmpl = tmpl.Funcs(funcs)
	}
	parsed, err := tmpl.Parse(tmplStr)
	if err != nil {
		t.Fatalf("failed to parse template %q: %v", tmplStr, err)
	}
	for _, node := range parsed.Tree.Root.Nodes {
		if action, ok := node.(*parse.ActionNode); ok {
			return action
		}
	}
	t.Fatalf("no ActionNode found in template %q", tmplStr)
	return nil
}

// parseRangeNode parses a template string and extracts the first RangeNode.
func parseRangeNode(t *testing.T, tmplStr string) *parse.RangeNode {
	t.Helper()
	parsed, err := template.New("test").Parse(tmplStr)
	if err != nil {
		t.Fatalf("failed to parse template %q: %v", tmplStr, err)
	}
	for _, node := range parsed.Tree.Root.Nodes {
		if rangeNode, ok := node.(*parse.RangeNode); ok {
			return rangeNode
		}
	}
	t.Fatalf("no RangeNode found in template %q", tmplStr)
	return nil
}

// testEval creates a test evaluator with no custom funcs.
func testEval() *evaluator {
	return newEvaluator(nil)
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
