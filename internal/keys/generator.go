// Package keys finds the key of a row, and makes one for a row without it.
package keys

import (
	"slices"
	"strings"
)

// Attributes are the attributes that can hold the key of a row, the best one
// first. The client has the same list: testdata/key-attributes.json.
var Attributes = []string{"data-key", "id"}

// FindKeyAttr returns the static that ends inside the value of the key attribute
// of a row, so the slot after it is (the start of) the key, and the part of the
// value that is already in the static. The attribute is on the first tag of the
// row, because that element is the row in the browser. An attribute with a fixed
// value (id="list") names no row, so it is not a key.
func FindKeyAttr(statics []string) (i int, value string, ok bool) {
	best := len(Attributes)
	eachSlotAttr(statics, true, func(a slotAttr) bool {
		if rank := slices.Index(Attributes, a.name); a.quote == '"' && rank >= 0 && rank < best {
			best, i, value, ok = rank, a.static, a.value, true
		}
		return best > 0
	})
	return i, value, ok
}

// NoKeyAttr returns an attribute of a row that looks like its key but is not one:
// it has another name, it is not on the first tag, its value is not in double
// quotes, or it comes after a quote that closes in a block. An older core took most of these for a key.
func NoKeyAttr(statics []string) (name string) {
	eachSlotAttr(statics, false, func(a slotAttr) bool {
		if (strings.HasSuffix(a.name, "id") || strings.HasSuffix(a.name, "key")) && !strings.HasPrefix(a.name, "aria-") {
			name = a.name
		}
		return name == ""
	})
	if name != "" || len(statics) == 0 {
		return name
	}
	// A quote that only closes in an {{if}}, as in class="a{{if .B}} b"{{else}}"{{end}},
	// hides the attributes after it.
	for _, text := range statics[:len(statics)-1] {
		for _, a := range Attributes {
			if strings.HasSuffix(text, " "+a+`="`) {
				return a
			}
		}
	}
	return ""
}

// slotAttr is an attribute with a slot in its value.
type slotAttr struct {
	name   string // in lower case
	static int    // the static before the slot
	value  string // the text of the value before the slot
	quote  byte   // 0 for a value without quotes
}

// eachSlotAttr calls yield for each slot in an attribute, until it returns false.
// firstTag looks only at the first tag.
func eachSlotAttr(statics []string, firstTag bool, yield func(slotAttr) bool) {
	inTag, name, quote := false, "", byte(0)
	for i, text := range statics {
		for {
			if !inTag {
				start := tagStart(text)
				if start < 0 {
					break
				}
				inTag, text = true, text[start:]
			}
			if quote != 0 {
				end := strings.IndexByte(text, quote)
				if end < 0 {
					if i+1 < len(statics) && !yield(slotAttr{name, i, text, quote}) {
						return
					}
					break
				}
				quote, text = 0, text[end+1:]
			}
			end := strings.IndexAny(text, `"'>`)
			if end < 0 {
				if name = attrName(text); name != "" && i+1 < len(statics) && !yield(slotAttr{name: name, static: i}) {
					return
				}
				break
			}
			if text[end] == '>' {
				if firstTag {
					return
				}
				inTag, text = false, text[end+1:]
				continue
			}
			name, quote, text = attrName(text[:end]), text[end], text[end+1:]
		}
	}
}

// tagStart returns the position of the first start tag, or -1.
func tagStart(text string) int {
	for i := 0; i+1 < len(text); i++ {
		if c := text[i+1] | 0x20; text[i] == '<' && c >= 'a' && c <= 'z' {
			return i
		}
	}
	return -1
}

// attrName returns the name in a text such as `<li class id=`, or "" if the text
// does not end with one.
func attrName(text string) string {
	const space = " \t\r\n\f"
	text, ok := strings.CutSuffix(strings.TrimRight(text, space), "=")
	if !ok {
		return ""
	}
	text = strings.TrimRight(text, space)
	return strings.ToLower(text[strings.LastIndexAny(text, space+"/")+1:])
}
