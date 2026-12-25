package parse

import (
	"strings"
	"testing"
)

// keyedChild is the <li data-key="…"> a range item hides one level down.
func keyedChild() *TreeNode {
	child := NewTreeNode()
	child.Statics = []string{`<li data-key="`, `">`, `</li>`}
	child.SetDynamic(0, "/a.go")
	child.SetDynamic(1, "a.go")
	return child
}

// TestWrappedItemKeyNeedsBlock has two rows that differ only in Block. The key of
// the inner tag is the key of the row only when the tag is in a block.
func TestWrappedItemKeyNeedsBlock(t *testing.T) {
	row := NewTreeNodeWithStatics(defaultFieldStatics)
	row.AddDynamic(keyedChild())
	if key, ok := new(keyAttr).wrappedItemKey(row); ok {
		t.Errorf("a row without a block has the key %q", key)
	}
	row.Block = true
	if key, ok := new(keyAttr).wrappedItemKey(row); !ok || key != "/a.go" {
		t.Errorf("a row with a block has the key %q, %v", key, ok)
	}
}

// TestKeyInsideBlock has a row whose key is inside an {{if}}. The row gets this
// key and not a hash of its content, also with space or a tag around the {{if}}.
func TestKeyInsideBlock(t *testing.T) {
	type item struct{ Name, Path string }
	data := struct{ Items []item }{Items: []item{{Name: "a.go", Path: "/a.go"}}}

	cases := []struct{ name, src string }{
		{"minified", `{{range .Items}}{{if .Name}}<li data-key="{{.Path}}">{{.Name}}</li>{{end}}{{end}}`},
		{"indented", "{{range .Items}}\n  {{if .Name}}<li data-key=\"{{.Path}}\">{{.Name}}</li>{{end}}\n{{end}}"},
		{"container wrapped", `{{range .Items}}<li>{{if .Name}}<span data-key="{{.Path}}">{{.Name}}</span>{{end}}</li>{{end}}`},
		{"text sibling", `{{range .Items}}x{{if .Name}}<li data-key="{{.Path}}">{{.Name}}</li>{{end}}{{end}}`},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tmpl, err := Parse(c.src, nil)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			tree, err := BuildTree(tmpl, data)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			tree = onlyRange(t, tree)
			if tree.Range == nil || len(tree.Range.Items) != 1 {
				t.Fatalf("expected a one-item range, got %#v", tree.Range)
			}
			itemTree, ok := tree.Range.Items[0].(*TreeNode)
			if !ok {
				t.Fatalf("range item is %T, want *TreeNode", tree.Range.Items[0])
			}
			if itemTree.AutoKey != "/a.go" {
				t.Errorf("keyed by %q, want the child's data-key %q", itemTree.AutoKey, "/a.go")
			}
		})
	}
}

// TestWrappedItemKey_DescendsNestedWrappers covers issue #505: nested constructs
// stack wrappers, so {{if}}{{if}}<li data-key=…> puts the keyed element two
// levels below the range item. Looking only one level down meant those items
// fell back to content hashing despite carrying a perfectly good explicit key —
// losing stable identity, so a change to one item made the client rebuild the
// row instead of patching it.
func TestWrappedItemKey_DescendsNestedWrappers(t *testing.T) {
	type item struct{ Name, Path string }
	data := struct{ Items []item }{Items: []item{{Name: "a.go", Path: "/a.go"}}}

	keyed := func(depth int) string {
		var b strings.Builder
		b.WriteString("{{range .Items}}")
		for i := 0; i < depth; i++ {
			b.WriteString("{{if .Name}}")
		}
		b.WriteString(`<li data-key="{{.Path}}">{{.Name}}</li>`)
		for i := 0; i < depth; i++ {
			b.WriteString("{{end}}")
		}
		b.WriteString("{{end}}")
		return b.String()
	}

	tests := []struct {
		name    string
		src     string
		wantKey string // "" means content-hash fallback
	}{
		{"one wrapper", keyed(1), "/a.go"},
		{"two wrappers", keyed(2), "/a.go"},
		{"three wrappers", keyed(3), "/a.go"},
		{"at the descent limit", keyed(maxWrapperDescent), "/a.go"},
		{
			// Bounded deliberately: allItemKeys is all-or-nothing, so an
			// item that never yields a key makes the whole range pay the full
			// descent on every render. Falling back here is correct, not a gap.
			name: "beyond the descent limit falls back", src: keyed(maxWrapperDescent + 1), wantKey: "",
		},
		{
			// Nothing to find however deep we look.
			name: "nested but unkeyed falls back",
			src:  `{{range .Items}}{{if .Name}}{{if .Path}}<li>{{.Name}}</li>{{end}}{{end}}{{end}}`, wantKey: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl, err := Parse(tt.src, nil)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			tree, err := BuildTree(tmpl, data)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			tree = onlyRange(t, tree)
			if tree.Range == nil || len(tree.Range.Items) != 1 {
				t.Fatalf("expected a one-item range, got %#v", tree.Range)
			}
			itemTree, ok := tree.Range.Items[0].(*TreeNode)
			if !ok {
				t.Fatalf("range item is %T, want *TreeNode", tree.Range.Items[0])
			}

			if tt.wantKey != "" {
				if itemTree.AutoKey != tt.wantKey {
					t.Errorf("keyed by %q, want the child's data-key %q", itemTree.AutoKey, tt.wantKey)
				}
				return
			}
			if itemTree.AutoKey == "/a.go" {
				t.Errorf("expected a content hash, got the data-key %q", itemTree.AutoKey)
			}
		})
	}
}

// TestSoleNestedChild pins the "exactly one" rule the descent relies on. A node
// holding two nested trees is real content, not a wrapper around a single
// element, so there is no one child for the item's identity to come from.
func TestSoleNestedChild(t *testing.T) {
	one := NewTreeNode()
	one.SetDynamic(0, NewTreeNode())
	if soleNestedChild(one) == nil {
		t.Error("a node with exactly one nested child must yield it")
	}

	two := NewTreeNode()
	two.SetDynamic(0, NewTreeNode())
	two.SetDynamic(1, NewTreeNode())
	if soleNestedChild(two) != nil {
		t.Error("a node with two nested children must yield none")
	}

	none := NewTreeNode()
	none.SetDynamic(0, "text")
	if soleNestedChild(none) != nil {
		t.Error("a node whose dynamics are all strings must yield none")
	}
}

// TestKeyInsideWith: a {{with}} body is one slot, like an {{if}} branch, so a keyed item inside it must still be keyed by its
// data-key, at one level (with) and two (if → with), not fall back to a content hash.
func TestKeyInsideWith(t *testing.T) {
	type file struct{ Name, Path string }
	type item struct {
		F    *file
		Show bool
	}
	data := struct{ Items []item }{Items: []item{{F: &file{Name: "a.go", Path: "/a.go"}, Show: true}}}
	for _, src := range []string{
		`{{range .Items}}{{with .F}}<li data-key="{{.Path}}">{{.Name}}</li>{{end}}{{end}}`,
		`{{range .Items}}{{if .Show}}{{with .F}}<li data-key="{{.Path}}">{{.Name}}</li>{{end}}{{end}}{{end}}`,
	} {
		tmpl, err := Parse(src, nil)
		if err != nil {
			t.Fatalf("parse %s: %v", src, err)
		}
		tree, err := BuildTree(tmpl, data)
		if err != nil {
			t.Fatalf("build %s: %v", src, err)
		}
		tree = onlyRange(t, tree)
		if tree.Range == nil || len(tree.Range.Items) != 1 {
			t.Fatalf("%s: expected a one-item range, got %#v", src, tree.Range)
		}
		if item, _ := tree.Range.Items[0].(*TreeNode); item == nil || item.AutoKey != "/a.go" {
			t.Errorf("%s: the item must be keyed by its data-key through the with, got %#v", src, tree.Range.Items[0])
		}
	}
}
