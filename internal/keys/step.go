package keys

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Slot is the path of a slot in the part at path, as in 2.1. The page has the path "".
func Slot(path, slot string) string {
	if path == "" {
		return slot
	}
	return path + "." + slot
}

// Step is a row in the path of a slot: its key in brackets, as in 2["a"].1.
func Step(key string) string { return "[" + Quote(key) + "]" }

// Quote writes a key as a JSON string, and leaves & and < readable.
func Quote(key string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(InMessage(key)) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}

// InMessage gives a text as a browser gets it: in JSON, each byte that is not UTF-8
// is the character U+FFFD.
func InMessage(text string) string {
	if utf8.ValidString(text) {
		return text
	}
	return string([]rune(text))
}
