package build

import (
	"strings"
	"testing"
)

// TestGenerateRandomID_Uniqueness tests that generated IDs are unique.
func TestGenerateRandomID_Uniqueness(t *testing.T) {
	// Generate many IDs and check for duplicates
	generated := make(map[string]bool)
	count := 1000

	for i := 0; i < count; i++ {
		id := GenerateRandomID()
		if generated[id] {
			t.Fatalf("Duplicate ID generated: %q at iteration %d", id, i)
		}
		generated[id] = true
	}

	if len(generated) != count {
		t.Errorf("Expected %d unique IDs, got: %d", count, len(generated))
	}
}

// TestGenerateRandomID_Format tests ID format is lvt-[random].
func TestGenerateRandomID_Format(t *testing.T) {
	id := GenerateRandomID()

	if !strings.HasPrefix(id, "lvt-") {
		t.Errorf("Expected ID to start with 'lvt-', got: %q", id)
	}

	// Check length (lvt- is 4 chars, 8 bytes hex = 16 chars)
	expectedLength := 4 + 16
	if len(id) != expectedLength {
		t.Errorf("Expected ID length %d, got: %d", expectedLength, len(id))
	}

	// Check hex portion
	hexPart := id[4:]
	for _, c := range hexPart {
		isDigit := c >= '0' && c <= '9'
		isHexLetter := c >= 'a' && c <= 'f'
		if !isDigit && !isHexLetter {
			t.Errorf("Expected hex characters, found: %c in %q", c, id)
			break
		}
	}
}
