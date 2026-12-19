package keys

import (
	"testing"
)

// TestDefaultKeyAttributes tests that defaults are sensible.
func TestDefaultKeyAttributes(t *testing.T) {
	if len(DefaultKeyAttributes) == 0 {
		t.Error("DefaultKeyAttributes should not be empty")
	}

	// Check some expected defaults exist
	expectedDefaults := []string{"id=\"", "data-key=\"", "key=\""}
	for _, expected := range expectedDefaults {
		found := false
		for _, attr := range DefaultKeyAttributes {
			if attr == expected {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected default attribute %q not found in DefaultKeyAttributes", expected)
		}
	}
}

// TestFindKeyAttr: only an attribute whose value is still open where the dynamic
// starts is a key.
func TestFindKeyAttr(t *testing.T) {
	tests := []struct {
		name    string
		statics []string
		i       int
		value   string
		ok      bool
	}{
		{"whole value", []string{`<li data-key="`, `">`}, 0, "", true},
		{"second dynamic", []string{`<li class="`, `" key="`, `">`}, 1, "", true},
		{"two keys", []string{`<li id="`, `" data-id="`, `">`}, 0, "", true},
		{"no statics", nil, 0, "", false},
		{"prefix", []string{`<li class="`, `" id="row-`, `">`}, 1, "row-", true},
		{"after a newline", []string{"<li\n\tid=\"", `">`}, 0, "", true},
		{"id with a fixed value", []string{`<li id="list">`, `</li>`}, 0, "", false},
		{"data-testid with a fixed value", []string{`<li data-testid="list">`, `</li>`}, 0, "", false},
		{"a longer name with a dynamic value", []string{`<li data-todo-id="`, `">`}, 0, "", true},
		{"data-testid before the key", []string{`<li data-testid="row" data-key="`, `">`}, 0, "", true},
		{"a fixed key attribute before the key", []string{`<li data-key="x" id="`, `">`}, 0, "", true},
		{"a fixed id before the key", []string{`<ul id="list">`, `<li data-key="`, `">`}, 1, "", true},
		{"another attribute after a fixed id", []string{`<li id="list" class="`, `">`}, 0, "", false},
		{"no attribute", []string{`<li>`, `</li>`}, 0, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			i, value, ok := FindKeyAttr(tt.statics)
			if i != tt.i || value != tt.value || ok != tt.ok {
				t.Errorf("FindKeyAttr() = %d, %q, %v, want %d, %q, %v", i, value, ok, tt.i, tt.value, tt.ok)
			}
		})
	}
}

// TestFindKeyAttr_DefaultAttributes: each of the default attributes is a key.
func TestFindKeyAttr_DefaultAttributes(t *testing.T) {
	for _, attr := range DefaultKeyAttributes {
		if _, _, ok := FindKeyAttr([]string{"<li " + attr, `">`}); !ok {
			t.Errorf("%s is not found", attr)
		}
	}
}
