package keys

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// TestAttributes compares the list with the saved one, which the client compares
// with its own list.
func TestAttributes(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/key-attributes.json")
	if err != nil {
		t.Fatal(err)
	}
	var saved []string
	if err := json.Unmarshal(raw, &saved); err != nil || !slices.Equal(saved, Attributes) {
		t.Errorf("the key attributes are %q, and testdata/key-attributes.json has %q (%v). The client needs the same list", Attributes, saved, err)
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
		{"second dynamic", []string{`<li class="`, `" id="`, `">`}, 1, "", true},
		{"data-key wins over id", []string{`<li id="`, `" data-key="`, `">`}, 1, "", true},
		{"id after data-key", []string{`<li data-key="`, `" id="`, `">`}, 0, "", true},
		{"no statics", nil, 0, "", false},
		{"prefix", []string{`<li class="`, `" id="row-`, `">`}, 1, "row-", true},
		{"after a newline", []string{"<li\n\tid=\"", `">`}, 0, "", true},
		{"id with a fixed value", []string{`<li id="list">`, `</li>`}, 0, "", false},
		{"data-testid with a fixed value", []string{`<li data-testid="list">`, `</li>`}, 0, "", false},
		{"a longer name", []string{`<li data-todo-id="`, `">`}, 0, "", false},
		{"data-testid with a value before the key", []string{`<li data-testid="`, `" data-key="`, `">`}, 1, "", true},
		{"capital letters", []string{`<LI ID="`, `">`}, 0, "", true},
		{"spaces around the equals sign", []string{`<li id = "`, `">`}, 0, "", true},
		{"a value in single quotes before the key", []string{`<li title='a "b" c' data-key="`, `">`}, 0, "", true},
		{"a tag in a value before the key", []string{`<li title="a > b" data-key="`, `">`}, 0, "", true},
		{"a value without quotes before the key", []string{`<li class=`, ` data-key="`, `">`}, 1, "", true},
		{"single quotes", []string{`<li data-key='`, `'>`}, 0, "", false},
		{"no quotes", []string{`<li data-key=`, `>`}, 0, "", false},
		{"two slots", []string{`<li data-key="a`, `b`, `">`}, 0, "a", true},
		{"text before the row", []string{`1 < 2, `, ` <li data-key="`, `">`}, 1, "", true},
		{"the end of the last row", []string{`</tr><tr data-key="`, `">`}, 0, "", true},
		{"on an inner element", []string{`<li><b data-key="`, `">`}, 0, "", false},
		{"data-testid before the key", []string{`<li data-testid="row" data-key="`, `">`}, 0, "", true},
		{"a fixed key attribute before the key", []string{`<li data-key="x" id="`, `">`}, 0, "", true},
		{"a fixed id before the key", []string{`<li id="row" data-key="`, `">`}, 0, "", true},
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

// TestNoKeyAttr: a list without a key can have an attribute that looks like one.
func TestNoKeyAttr(t *testing.T) {
	for _, tt := range []struct {
		statics []string
		want    string
	}{
		{[]string{`<li data-user-id="`, `">`}, "data-user-id"},
		{[]string{`<li><button data-id="`, `">`}, "data-id"},
		{[]string{`<li class="a"><b data-key="`, `">`}, "data-key"},
		{[]string{`<li data-key='`, `'>`}, "data-key"},
		{[]string{`<li data-key=`, `>`}, "data-key"},
		{[]string{`<li aria-invalid="`, `">`}, ""},
		{[]string{`<li id="list" class="`, `">`}, ""},
		{[]string{`<li>id="`, `"</li>`}, ""},
		{[]string{`<li>`, `</li>`}, ""},
	} {
		if got := NoKeyAttr(tt.statics); got != tt.want {
			t.Errorf("NoKeyAttr(%q) = %q, want %q", tt.statics, got, tt.want)
		}
	}
}
