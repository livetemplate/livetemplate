package livetemplate

import (
	"encoding/json"
	"html/template"
	"testing"

	lvtcontext "github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/parse"
)

// treeOf compiles a template and makes its tree.
func treeOf(text string, data any, funcs ...template.FuncMap) (*treeNode, error) {
	var opts parse.Options
	if len(funcs) > 0 {
		opts.Funcs = funcs[0]
	}
	p, err := parse.Compile("test", nil, []parse.Source{{Name: "test", Text: text}}, opts)
	if err != nil {
		return nil, err
	}
	out, err := p.Update(lvtcontext.NewData(data, nil), false)
	return out.Tree, err
}

// firstTree makes the first tree of a page, and keeps it as the server copy.
func firstTree(t testing.TB, tmpl *Template, data any) *treeNode {
	t.Helper()
	out, err := tmpl.program.Update(lvtcontext.NewData(data, nil), false)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.lastTree = out.Tree
	return out.Tree
}

// buildTree returns the changes since the last render.
func buildTree(tmpl *Template, data any) (*treeNode, error) {
	tree, _, err := tmpl.buildTreeAndTitle(data, nil, nil)
	return tree, err
}

// htmlOf is the HTML of a full tree that is a map.
func htmlOf(tree map[string]any) (string, error) {
	b, err := json.Marshal(tree)
	if err != nil {
		return "", err
	}
	return treeHTML(b)
}
