package diff

import "testing"

// TestDeepEqual tests deep equality for various types.
func TestDeepEqual(t *testing.T) {
	tests := []struct {
		name string
		a    interface{}
		b    interface{}
		want bool
	}{
		{"identical strings", "hello", "hello", true},
		{"different strings", "hello", "world", false},
		{"text and part", "hello", &TreeNode{Statics: []string{"hello"}}, false},
		{"part and text", &TreeNode{Statics: []string{"hello"}}, "hello", false},
		{"equal parts", &TreeNode{Statics: []string{"<b>", "</b>"}, Dynamics: []any{"a"}}, &TreeNode{Statics: []string{"<b>", "</b>"}, Dynamics: []any{"a"}}, true},
		{"parts with another text", &TreeNode{Statics: []string{"<b>", "</b>"}, Dynamics: []any{"a"}}, &TreeNode{Statics: []string{"<b>", "</b>"}, Dynamics: []any{"b"}}, false},
		{"one nil", nil, "value", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DeepEqual(tt.a, tt.b)
			if got != tt.want {
				t.Errorf("DeepEqual(%v, %v) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
		})
	}
}
