package parse

import (
	"fmt"
	"html/template"
	"strings"
	"testing"
)

// treeHTML writes a tree as the client would: statics around the slots, and
// each range item in the range's statics. Dynamics are not escaped again.
func treeHTML(n *TreeNode) string {
	var b strings.Builder
	writeTreeHTML(&b, n)
	return b.String()
}

func writeTreeHTML(b *strings.Builder, n *TreeNode) {
	if n.Range != nil {
		for _, item := range n.Range.Items {
			it := item.(*TreeNode)
			writeTreeHTML(b, &TreeNode{Statics: n.Range.Statics, Dynamics: it.Dynamics})
		}
		return
	}
	for i, s := range n.Statics {
		b.WriteString(s)
		if i >= len(n.Statics)-1 || i >= len(n.Dynamics) {
			continue
		}
		switch d := n.Dynamics[i].(type) {
		case nil:
		case string:
			b.WriteString(d)
		case *TreeNode:
			writeTreeHTML(b, d)
		default:
			fmt.Fprint(b, d)
		}
	}
}

// TestEscapeParityUserFuncs: a user func runs once per slot, before the
// escapers, and its typed result is escaped for the context.
func TestEscapeParityUserFuncs(t *testing.T) {
	calls := 0
	funcs := template.FuncMap{
		"link": func(s string) template.URL { calls++; return template.URL(s) },
		"up":   strings.ToUpper,
	}
	src := `<a href="{{link .V}}">{{link .V}}</a><p title="{{.V | up}}">{{up .V}}</p>`
	data := map[string]any{"V": "javascript:alert(1)<b>"}
	want := stdlibRender(t, src, data, funcs)
	calls = 0
	tmpl, err := Parse(src, funcs)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("Parse ran a user func %d times", calls)
	}
	tree, err := BuildTree(tmpl, data)
	if err != nil {
		t.Fatal(err)
	}
	if got := treeHTML(tree); got != want {
		t.Errorf("page:   %s\nupdate: %s", want, got)
	}
	if calls != 2 {
		t.Errorf("link ran %d times in one build, want 2", calls)
	}
}
