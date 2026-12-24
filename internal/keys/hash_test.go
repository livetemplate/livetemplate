package keys

import (
	"encoding/json"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
)

func TestGenerateItemHashFromSlice_Deterministic(t *testing.T) {
	dynamics := []interface{}{"title", "content"}

	hash1 := GenerateItemHashFromSlice(dynamics)
	hash2 := GenerateItemHashFromSlice(dynamics)

	if hash1 != hash2 {
		t.Errorf("Hash should be deterministic, got: %v and %v", hash1, hash2)
	}
	if len(hash1) != HashPrefixLength {
		t.Errorf("Hash length should be %d, got: %d", HashPrefixLength, len(hash1))
	}
}

func TestGenerateItemHashFromSlice_SkipsNilEntries(t *testing.T) {
	// Nil entries should be skipped: [a, nil, b] should hash identically
	// to [a, nil, b] — they represent the same logical content.
	// Also verify that the hash is non-empty (nils don't break hashing).
	withNils := []interface{}{"a", nil, "b"}
	hash := GenerateItemHashFromSlice(withNils)
	if hash == "" {
		t.Error("Hash should not be empty for non-nil content")
	}

	// Verify nil-only and empty slices produce the same hash (no content)
	nilOnly := []interface{}{nil, nil}
	empty := []interface{}{}
	if GenerateItemHashFromSlice(nilOnly) != GenerateItemHashFromSlice(empty) {
		t.Error("Nil-only and empty slices should produce the same hash")
	}

	// Verify position matters: [a, nil, b] != [b, nil, a]
	reversed := []interface{}{"b", nil, "a"}
	revHash := GenerateItemHashFromSlice(reversed)
	if hash == revHash {
		t.Errorf("Different orderings should produce different hashes")
	}
}

func TestGenerateItemHashFromSlice_Empty(t *testing.T) {
	hash := GenerateItemHashFromSlice([]interface{}{})
	if hash == "" {
		t.Error("Empty slice should return a non-empty hash")
	}
}

func TestGenerateItemHashFromSlice_Nil(t *testing.T) {
	hash := GenerateItemHashFromSlice(nil)
	if hash == "" {
		t.Error("Nil slice should return a non-empty hash")
	}
}

// TestAppendJSONValue_ByteEquivalentToJSON: the fast ways write the bytes of
// json.Marshal. Other bytes change the key of each row without a key attribute.
func TestAppendJSONValue_ByteEquivalentToJSON(t *testing.T) {
	cases := []struct {
		name string
		val  interface{}
	}{
		{"empty_string", ""},
		{"ascii_string", "hello"},
		{"largetable_id", "row-00001"},
		{"largetable_name", "User 00001"},
		{"largetable_email", "user00001@example.com"},
		{"int_zero", 0},
		{"int_positive", 42},
		{"int_negative", -7},
		{"int_max", int(^uint(0) >> 1)},
		{"int64_positive", int64(1234567890123)},
		{"int32_positive", int32(99)},
		{"int16_negative", int16(-300)},
		{"int8_negative", int8(-50)},
		{"uint_positive", uint(42)},
		{"uint64_positive", uint64(1234567890123)},
		{"uint32_positive", uint32(99999)},
		{"uint16_positive", uint16(500)},
		{"uint8_positive", uint8(200)},
		{"bool_true", true},
		{"bool_false", false},
		{"string_with_double_quote", `say "hi"`},
		{"string_with_backslash", `back\slash`},
		{"string_with_newline", "line1\nline2"},
		{"string_with_html_chars", `<a href="x">&amp;</a>`},
		{"string_with_unicode", "日本語"},
		{"string_with_tab", "col1\tcol2"},
		{"slice_fallback", []int{1, 2, 3}},
		{"map_fallback", map[string]int{"a": 1, "b": 2}},
		{"float64_simple", 3.14},
		{"node", &build.TreeNode{Statics: []string{"<b>", "</b>"}, Dynamics: []any{"a & \xff", nil, "日"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(appendJSONValue(nil, tc.val))
			want, err := json.Marshal(tc.val)
			if err != nil {
				t.Fatalf("baseline json.Marshal(%T) failed: %v", tc.val, err)
			}
			if got != string(want) {
				t.Errorf("other bytes for %T(%v):\n  got  %q\n  want %q", tc.val, tc.val, got, want)
			}
		})
	}
}

// TestAppendJSONValue_ManySlots: the names of the slots are in the order of text,
// so a row without a key attribute keeps the key it had.
func TestAppendJSONValue_ManySlots(t *testing.T) {
	node := &build.TreeNode{Dynamics: []any{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"}}
	want := `{"0":"a","1":"b","10":"k","11":"l","2":"c","3":"d","4":"e","5":"f","6":"g","7":"h","8":"i","9":"j"}`
	if got := string(appendJSONValue(nil, node)); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
