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

// TestRowKey_FallbackToHash verifies that rowKey falls back to content-based
// hash generation when no key attribute is found in statics.
func TestRowKey_FallbackToHash(t *testing.T) {
	tests := []struct {
		name           string
		statics        []string
		items          []*TreeNode
		expectHashKeys bool
		description    string
	}{
		{
			name:    "no key attribute - should generate hash keys",
			statics: []string{"<li>", "</li>"},
			items: []*TreeNode{
				{Dynamics: []interface{}{"content1"}},
				{Dynamics: []interface{}{"content2"}},
			},
			expectHashKeys: true,
			description:    "Without data-key/id attributes, should use content hash",
		},
		{
			name:    "with data-key attribute - should use explicit key",
			statics: []string{`<li data-key="`, `">`, `</li>`},
			items: []*TreeNode{
				{Dynamics: []interface{}{"id1", "content1"}},
				{Dynamics: []interface{}{"id2", "content2"}},
			},
			expectHashKeys: false,
			description:    "With data-key attribute, should use position 0 value",
		},
		{
			name:    "with id attribute - should use explicit key",
			statics: []string{`<li id="`, `">`, `</li>`},
			items: []*TreeNode{
				{Dynamics: []interface{}{"item-1", "content"}},
			},
			expectHashKeys: false,
			description:    "With id attribute, should use position 0 value",
		},
		{
			name:    "empty statics - should generate hash keys",
			statics: []string{},
			items: []*TreeNode{
				{Dynamics: []interface{}{"value"}},
			},
			expectHashKeys: true,
			description:    "Empty statics should fall back to hash",
		},
		{
			name:    "nil statics - should generate hash keys",
			statics: nil,
			items: []*TreeNode{
				{Dynamics: []interface{}{"value"}},
			},
			expectHashKeys: true,
			description:    "Nil statics should fall back to hash",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i, item := range tt.items {
				key := rowKey(item, keyPosition(tt.statics))
				if key == "" {
					t.Fatalf("Item %d has no key", i)
				}

				if tt.expectHashKeys {
					// Hash keys are 12 hex characters (from hashPrefixLength)
					if len(key) != 12 {
						t.Errorf("Item %d: Expected 12-char hash key, got %d chars: %s (%s)",
							i, len(key), key, tt.description)
					}
					// Verify it's a valid hex string
					for _, c := range key {
						if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
							t.Errorf("Item %d: Hash key contains non-hex char: %s", i, key)
							break
						}
					}
				} else {
					// Should be the explicit key from position 0
					expectedKey := item.Dynamics[0].(string)
					if key != expectedKey {
						t.Errorf("Item %d: Expected explicit key %q, got %q (%s)",
							i, expectedKey, key, tt.description)
					}
				}
			}
		})
	}
}

// A key goes into an operation as html/template wrote it in the attribute. The
// client decodes it with the browser's parser when it looks for the row.
// Go decodes in a different way: 1&notes would become 1¬es.
func TestRowKey_IsAsWritten(t *testing.T) {
	statics := []string{`<li data-key="`, `">`, `</li>`}
	for _, key := range []string{`TestParseValue/&#34;hello&#34;`, `a&amp;b&lt;c&gt;`, `a&#43;b`, `1&notes`, `&amp;amp;`, "a\rb", `plain-key-1`} {
		item := &TreeNode{Dynamics: []interface{}{key, "label"}}
		if got := rowKey(item, keyPosition(statics)); got != key {
			t.Errorf("the key of %q is %q, want it as written", key, got)
		}
	}
}

// TestRowKey_SamePosition0DifferentContent verifies that items with the same
// value at position 0 but different overall content get DIFFERENT hash keys.
// This was the core bug - before the fix, all items would get the same key.
func TestRowKey_SamePosition0DifferentContent(t *testing.T) {
	// Statics without key attribute - simulates templates like:
	// {{range .Items}}<div class="{{if .Active}}active{{end}}">{{.Name}}</div>{{end}}
	statics := []string{`<div class="`, `">`, `</div>`}

	// Items with same value at position 0 (CSS class) but different content
	item1 := &TreeNode{
		Dynamics: []interface{}{"active", "Alice"},
	}
	item2 := &TreeNode{
		Dynamics: []interface{}{"active", "Bob"},
	}
	item3 := &TreeNode{
		Dynamics: []interface{}{"", "Charlie"},
	}

	key1 := rowKey(item1, keyPosition(statics))
	key2 := rowKey(item2, keyPosition(statics))
	key3 := rowKey(item3, keyPosition(statics))

	// All keys should be unique despite same value at position 0
	if key1 == key2 {
		t.Errorf("BUG: Items with same position 0 but different content got same key: %s", key1)
	}
	if key1 == key3 {
		t.Errorf("Keys should be unique: key1=%s, key3=%s", key1, key3)
	}
	if key2 == key3 {
		t.Errorf("Keys should be unique: key2=%s, key3=%s", key2, key3)
	}

	// All should be hash keys (12 hex chars)
	for i, key := range []string{key1, key2, key3} {
		if len(key) != 12 {
			t.Errorf("Key %d should be 12-char hash, got %d: %s", i+1, len(key), key)
		}
	}
}
