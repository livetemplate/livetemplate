package parse

import (
	"fmt"
	"html/template"
	"reflect"
	"testing"
)

// TestParse_WithFuncMap tests parsing with function map.
func TestParse_WithFuncMap(t *testing.T) {
	funcMap := template.FuncMap{
		"upper": func(s string) string { return s },
	}

	tmpl, err := Parse("{{.Name | upper}}", funcMap)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	if tmpl == nil {
		t.Fatal("Expected non-nil template")
	}
}

// TestParse_InvalidSyntax tests parsing with syntax errors.
func TestParse_InvalidSyntax(t *testing.T) {
	_, err := Parse("{{.Name", nil)
	if err == nil {
		t.Error("Expected error for invalid syntax")
	}
}

// TestParse_EmptyTemplate tests parsing an empty template.
func TestParse_EmptyTemplate(t *testing.T) {
	tmpl, err := Parse("", nil)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	if tmpl == nil {
		t.Fatal("Expected non-nil template for empty string")
	}
}

// TestBuildTree_SimpleField tests building tree from simple field.
func TestBuildTree_SimpleField(t *testing.T) {
	tmpl, err := Parse("{{.Name}}", nil)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	data := map[string]interface{}{"Name": "John"}

	tree, err := BuildTree(tmpl, data)
	if err != nil {
		t.Fatalf("BuildTree failed: %v", err)
	}

	if tree.Dynamics[0] != "John" {
		t.Errorf("Expected dynamics['0'] = 'John', got: %v", tree.Dynamics[0])
	}
}

// TestBuildTree_NestedFields tests building tree with nested data.
func TestBuildTree_NestedFields(t *testing.T) {
	tmpl, err := Parse("{{.User.Name}}", nil)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	data := map[string]interface{}{
		"User": map[string]interface{}{
			"Name": "John",
		},
	}

	tree, err := BuildTree(tmpl, data)
	if err != nil {
		t.Fatalf("BuildTree failed: %v", err)
	}

	if tree.Dynamics[0] != "John" {
		t.Errorf("Expected dynamics['0'] = 'John', got: %v", tree.Dynamics[0])
	}
}

// TestPipe_Simple tests simple dot access via BuildTree.
func TestPipe_Simple(t *testing.T) {
	tmpl, err := Parse("{{.Name}}", nil)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	data := map[string]interface{}{"Name": "John"}

	tree, err := BuildTree(tmpl, data)
	if err != nil {
		t.Fatalf("BuildTree failed: %v", err)
	}

	if tree.Dynamics[0] != "John" {
		t.Errorf("Expected 'John', got: %v", tree.Dynamics[0])
	}
}

// TestPipe_Complex tests complex pipeline via BuildTree.
func TestPipe_Complex(t *testing.T) {
	funcMap := template.FuncMap{
		"len": func(s interface{}) int {
			return reflect.ValueOf(s).Len()
		},
	}
	tmpl, err := Parse("{{len .Items}}", funcMap)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	data := map[string]interface{}{
		"Items": []string{"a", "b", "c"},
	}

	tree, err := BuildTree(tmpl, data)
	if err != nil {
		t.Fatalf("BuildTree failed: %v", err)
	}

	// The dynamic should contain the result of len(.Items) = 3
	val := tree.Dynamics[0]
	if val == nil {
		t.Fatal("Expected non-nil dynamic at position 0")
	}
	if fmt.Sprint(val) != "3" {
		t.Errorf("Expected len result '3', got: %v", val)
	}
}

// TestPipe_WithFuncs tests pipeline with functions via BuildTree.
func TestPipe_WithFuncs(t *testing.T) {
	funcMap := template.FuncMap{
		"upper": func(s string) string { return s + "_UPPER" },
	}

	tmpl, err := Parse("{{.Name | upper}}", funcMap)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	data := map[string]interface{}{"Name": "John"}

	tree, err := BuildTree(tmpl, data)
	if err != nil {
		t.Fatalf("BuildTree failed: %v", err)
	}

	if tree.Dynamics[0] != "John_UPPER" {
		t.Errorf("Expected 'John_UPPER', got: %v", tree.Dynamics[0])
	}
}
