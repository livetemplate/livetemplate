package parse

import (
	"html/template"
	"testing"
)

// TestHandleRange_SingleVarViaBuiltTree tests single variable range through BuildTree.
func TestHandleRange_SingleVarViaBuiltTree(t *testing.T) {
	tmplStr := "{{range $v := .Items}}<div>{{$v}}</div>{{end}}"
	data := map[string]interface{}{
		"Items": []string{"value"},
	}

	tmpl, err := Parse(tmplStr, nil)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	tree, err := BuildTree(tmpl, data)
	if err != nil {
		t.Fatalf("BuildTree failed: %v", err)
	}
	tree = onlyRange(t, tree)

	if tree == nil {
		t.Fatal("Expected non-nil tree")
	}

	if !tree.HasRange() {
		t.Error("Expected range data")
	}

	if len(tree.Range.Items) != 1 {
		t.Errorf("Expected 1 item, got: %d", len(tree.Range.Items))
	}

	itemTree, ok := tree.Range.Items[0].(*TreeNode)
	if !ok {
		t.Fatal("Expected *TreeNode for range item")
	}

	if !itemTree.HasDynamics() {
		t.Error("Expected dynamics for variable")
	}
}

// TestHandleRange_TwoVarsViaBuiltTree tests index and value variables through BuildTree.
func TestHandleRange_TwoVarsViaBuiltTree(t *testing.T) {
	tmplStr := "{{range $i, $v := .Items}}<div>{{$i}}: {{$v}}</div>{{end}}"
	data := map[string]interface{}{
		"Items": []string{"a", "b"},
	}

	tmpl, err := Parse(tmplStr, nil)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	tree, err := BuildTree(tmpl, data)
	if err != nil {
		t.Fatalf("BuildTree failed: %v", err)
	}
	tree = onlyRange(t, tree)

	if tree == nil {
		t.Fatal("Expected non-nil tree")
	}

	if !tree.HasRange() {
		t.Error("Expected range data")
	}

	if len(tree.Range.Items) != 2 {
		t.Errorf("Expected 2 items, got: %d", len(tree.Range.Items))
	}

	for _, item := range tree.Range.Items {
		itemTree, ok := item.(*TreeNode)
		if !ok {
			t.Fatal("Expected *TreeNode for range item")
		}
		if !itemTree.HasDynamics() {
			t.Error("Expected dynamics for variables")
		}
	}
}

// TestHandleRange_MapVarsViaBuiltTree tests map key-value variables through BuildTree.
func TestHandleRange_MapVarsViaBuiltTree(t *testing.T) {
	tmplStr := "{{range $k, $v := .Items}}<div>{{$k}}: {{$v}}</div>{{end}}"
	data := map[string]interface{}{
		"Items": map[string]string{"key": "value"},
	}

	tmpl, err := Parse(tmplStr, nil)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	tree, err := BuildTree(tmpl, data)
	if err != nil {
		t.Fatalf("BuildTree failed: %v", err)
	}
	tree = onlyRange(t, tree)

	if tree == nil {
		t.Fatal("Expected non-nil tree")
	}

	if !tree.HasRange() {
		t.Error("Expected range data")
	}

	if len(tree.Range.Items) != 1 {
		t.Errorf("Expected 1 item, got: %d", len(tree.Range.Items))
	}

	itemTree, ok := tree.Range.Items[0].(*TreeNode)
	if !ok {
		t.Fatal("Expected *TreeNode for range item")
	}
	if !itemTree.HasDynamics() {
		t.Error("Expected dynamics for variables")
	}
}

// TestHandleRange_ViaFullBuildTree tests range processing through the full BuildTree API.
func TestHandleRange_ViaFullBuildTree(t *testing.T) {
	tmplStr := "{{range .Items}}<div>{{.}}</div>{{end}}"
	data := map[string]interface{}{
		"Items": []string{"a", "b", "c"},
	}

	tmpl, err := Parse(tmplStr, template.FuncMap{})
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	tree, err := BuildTree(tmpl, data)
	if err != nil {
		t.Fatalf("BuildTree failed: %v", err)
	}
	tree = onlyRange(t, tree)

	if tree == nil {
		t.Fatal("Expected non-nil tree")
	}

	if !tree.HasRange() {
		t.Error("Expected range data")
	}

	if len(tree.Range.Items) != 3 {
		t.Errorf("Expected 3 items, got: %d", len(tree.Range.Items))
	}
}
