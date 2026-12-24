package keys

import (
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"strconv"

	"github.com/livetemplate/livetemplate/internal/build"
)

const (
	// HashPrefixLength is the number of characters to use from the generated hash
	// for compact item identifiers. 12 characters = 48 bits of entropy.
	HashPrefixLength = 12
)

// GenerateItemHashFromSlice is the key of a row without a key attribute: a hash
// of its slots. It skips a nil slot.
func GenerateItemHashFromSlice(dynamics []interface{}) string {
	buf := make([]byte, 0, 256)
	for i, val := range dynamics {
		if val == nil {
			continue
		}
		if len(buf) > 0 {
			buf = append(buf, '|')
		}
		buf = strconv.AppendInt(buf, int64(i), 10)
		buf = append(buf, ':')
		buf = appendJSONValue(buf, val)
	}
	hasher := fnv.New64a()
	hasher.Write(buf)
	return hex.EncodeToString(hasher.Sum(nil))[:HashPrefixLength]
}

// appendJSONValue appends the JSON of a slot, which has a text or a part.
//
// Other bytes change the key of each row without a key attribute, and with it the
// saved messages. TestAppendJSONValue_ByteEquivalentToJSON checks it.
func appendJSONValue(buf []byte, val any) []byte {
	if part, ok := val.(*build.TreeNode); ok {
		buf, _ = part.AppendJSON(buf) // a tree of texts always encodes
		return buf
	}
	return appendJSONString(buf, val.(string))
}

// appendJSONString writes a JSON-encoded string to buf. Fast path for ASCII
// strings with no chars that json.Marshal would escape (~99% of LargeTable
// row content); falls back to json.Marshal for anything containing `"`, `\`,
// `<`, `>`, `&`, control bytes, or non-ASCII.
func appendJSONString(buf []byte, s string) []byte {
	if needsJSONEscape(s) {
		jsonBytes, _ := json.Marshal(s)
		return append(buf, jsonBytes...)
	}
	buf = append(buf, '"')
	buf = append(buf, s...)
	buf = append(buf, '"')
	return buf
}

// needsJSONEscape reports whether s contains any byte json.Marshal would
// escape with its default HTML-safe encoder. Conservative: any non-printable,
// any HTML-special, any non-ASCII triggers the fallback.
func needsJSONEscape(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		// Control chars (< 0x20), DEL (0x7F), or any non-ASCII (>= 0x80,
		// includes  /  which json escapes); the JSON-special
		// chars `"` and `\`; and the HTML-special chars `<` `>` `&` that
		// json.Marshal's default encoder escapes to < etc.
		if c < 0x20 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' || c >= 0x7F {
			return true
		}
	}
	return false
}
