package parse

import (
	"strings"
	"testing"
)

// A string has no slice with three indexes.
func TestSliceThreeIndexString_ErrorsViaTemplate(t *testing.T) {
	tmpl, err := Parse("{{slice .S 1 3 4}}", nil)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	_, err = BuildTree(tmpl, map[string]interface{}{"S": "hello"})
	if err == nil {
		t.Fatal("expected error when 3-indexing a string via template")
	}
	if !strings.Contains(err.Error(), "cannot 3-index slice a string") {
		t.Errorf("unexpected error: %v", err)
	}
}
