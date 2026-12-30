package parse

import (
	"bytes"
	"html/template"
	"testing"

	"github.com/livetemplate/livetemplate/internal/context"
)

// Parse compiles a text as a page.
func Parse(text string, funcs template.FuncMap) (*Program, error) {
	return Compile("temp", nil, []Source{{Name: "temp", Text: text}}, Options{Funcs: funcs})
}

// dataOf is the data of a page without messages.
func dataOf(state any) *context.Data { return context.NewData(state, nil) }

// BuildTree makes the tree of a page.
func BuildTree(p *Program, data any) (*TreeNode, error) {
	out, err := p.Update(dataOf(data), nil, false)
	return out.Tree, err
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

// stdlibRender is the page of html/template alone.
func stdlibRender(t *testing.T, text string, data any, funcs template.FuncMap) string {
	t.Helper()
	page, err := stdlibRenderErr(text, data, funcs)
	if err != nil {
		t.Fatalf("html/template: %v", err)
	}
	return page
}

func stdlibRenderErr(text string, data any, funcs template.FuncMap) (string, error) {
	tmpl, err := template.New("temp").Funcs(funcs).Parse(text)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	err = tmpl.Execute(&buf, data)
	return buf.String(), err
}

// lvtRender is the HTML of the tree of a page.
func lvtRender(t *testing.T, text string, data any, funcs template.FuncMap) string {
	t.Helper()
	page, err := lvtRenderErr(text, data, funcs)
	if err != nil {
		t.Fatalf("livetemplate: %v", err)
	}
	return page
}

func lvtRenderErr(text string, data any, funcs template.FuncMap) (string, error) {
	p, err := Parse(text, funcs)
	if err != nil {
		return "", err
	}
	tree, err := BuildTree(p, data)
	if err != nil {
		return "", err
	}
	return treeHTML(tree), nil
}
