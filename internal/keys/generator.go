// Package keys provides key-attribute detection for LiveTemplate range items.
//
// Auto-keys for range items are content hashes computed from item dynamics
// (see hash.go); explicit keys come from `data-key`, `id`, etc. attributes
// in the range body's static HTML — FindKeyAttr scans the statics array to
// find which dynamic position holds the key attribute's value.
package keys

import "strings"

// DefaultKeyAttributes are the HTML attributes that can hold an item's key.
var DefaultKeyAttributes = []string{
	"id=\"",
	"data-key=\"",
	"key=\"",
	"data-lvt-key=\"",
	"lvt-key=\"",
	"data-id=\"",
	"x-key=\"", // Alpine.js compatibility
	"v-key=\"", // Vue.js compatibility
}

// FindKeyAttr returns the first static that ends inside a key attribute's
// value, so the dynamic at the same index is (the start of) the item's key, and
// the part of the value already in that static. An attribute with a fixed value
// (id="list") names no item, so it is not a key.
//
// A longer name that ends in a key attribute counts too: data-todo-id="{{.ID}}"
// keys its items.
func FindKeyAttr(statics []string) (i int, value string, ok bool) {
	for i, static := range statics {
		value := static[strings.LastIndex(static, `="`)+1:]
		if !strings.HasPrefix(value, `"`) || strings.Contains(value[1:], `"`) {
			continue
		}
		value = value[1:]
		name := strings.TrimSuffix(static, value)
		for _, attr := range DefaultKeyAttributes {
			if strings.HasSuffix(name, attr) {
				return i, value, true
			}
		}
	}
	return 0, "", false
}
