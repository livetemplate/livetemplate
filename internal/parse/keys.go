package parse

import (
	"fmt"
	"strings"

	"github.com/livetemplate/livetemplate/internal/keys"
)

// keyAttr is where the key attribute is in some static HTML. Rows of one body have
// the same HTML, so it is searched once for them and not for each row.
type keyAttr struct {
	statics []string
	slot    int    // the first slot in the value
	value   string // the text of the value before this slot
	ok      bool
}

func (a *keyAttr) in(statics []string) bool {
	if len(a.statics) == 0 || len(a.statics) != len(statics) || &a.statics[0] != &statics[0] {
		a.statics = statics
		a.slot, a.value, a.ok = keys.FindKeyAttr(statics)
	}
	return a.ok
}

// keysByPosition returns the key of each item, if it is a lone string in the same
// slot, so that the client can read it there.
func (a *keyAttr) keysByPosition(items []*TreeNode) ([]string, bool) {
	if a.value != "" || !strings.HasPrefix(a.statics[a.slot+1], `"`) {
		return nil, false
	}
	return allItemKeys(items, func(item *TreeNode) (string, bool) {
		v, _ := item.GetDynamic(a.slot)
		key, ok := v.(string)
		return key, ok
	})
}

// wholeKey returns the text of the key attribute, or false if there is none or
// a range is in it.
func (a *keyAttr) wholeKey(node *TreeNode) (string, bool) {
	if !a.in(node.Statics) {
		return "", false
	}
	var b strings.Builder
	b.WriteString(a.value)
	for j := a.slot; j < len(node.Dynamics) && j+1 < len(node.Statics); j++ {
		if !writeKeyPart(&b, node.Dynamics[j]) {
			return "", false
		}
		next := node.Statics[j+1]
		if q := strings.IndexByte(next, '"'); q >= 0 {
			b.WriteString(next[:q])
			return b.String(), true
		}
		b.WriteString(next)
	}
	return "", false
}

// writeKeyPart appends a dynamic's text to a key; false for a nested range.
func writeKeyPart(b *strings.Builder, v interface{}) bool {
	switch d := v.(type) {
	case nil:
	case string:
		b.WriteString(d)
	case *TreeNode:
		if d.HasRange() {
			return false
		}
		for k, s := range d.Statics {
			b.WriteString(s)
			if k < len(d.Dynamics) && !writeKeyPart(b, d.Dynamics[k]) {
				return false
			}
		}
	default:
		fmt.Fprint(b, d)
	}
	return true
}

// wrappedItemKey returns the key of a row whose tag with the key is inside an
// {{if}}, a {{with}} or a template that calls itself. The row then keeps its key
// when something deep in it changes, and a hash of its content would not.
//
// It returns false when the row has more than one block, or when no key is found
// after maxWrapperDescent blocks.
func (a *keyAttr) wrappedItemKey(item *TreeNode) (string, bool) {
	node := item
	for depth := 0; depth < maxWrapperDescent && node.Block; depth++ {
		if node = soleNestedChild(node); node == nil {
			return "", false
		}
		if a.in(node.Statics) {
			key, ok := a.wholeKey(node)
			return key, ok && key != ""
		}
	}
	return "", false
}

// maxWrapperDescent bounds the search above. Every level costs a lookup per item
// per render, and allItemKeys is all-or-nothing, so an item that never
// yields a key makes the whole range pay the full descent each time. Four is
// well past what real templates stack — {{if}}{{if}} is already unusual — while
// keeping the miss cost flat.
const maxWrapperDescent = 4

// soleNestedChild returns the one nested *TreeNode among node's dynamics, or nil
// if there is none or more than one. More than one means the node holds real
// content rather than just wrapping a child, so there is no single element for
// the item's identity to come from.
func soleNestedChild(node *TreeNode) *TreeNode {
	var child *TreeNode
	for _, d := range node.Dynamics {
		c, ok := d.(*TreeNode)
		if !ok {
			continue
		}
		if child != nil {
			return nil
		}
		child = c
	}
	return child
}

// allItemKeys returns keyOf for every item, or (nil, false) if any item has
// none. It is all-or-nothing so a range never mixes key kinds. It probes the
// first item before allocating: most ranges fail there, so they don't pay for an
// N-length slice thrown away on every render.
func allItemKeys(items []*TreeNode, keyOf func(*TreeNode) (string, bool)) ([]string, bool) {
	if len(items) == 0 {
		return nil, false
	}
	first, ok := keyOf(items[0])
	if !ok {
		return nil, false
	}
	out := make([]string, len(items))
	out[0] = first
	for i := 1; i < len(items); i++ {
		key, ok := keyOf(items[i])
		if !ok {
			return nil, false
		}
		out[i] = key
	}
	return out, true
}

func allDistinct(itemKeys []string) bool {
	seen := make(map[string]struct{}, len(itemKeys))
	for _, k := range itemKeys {
		seen[k] = struct{}{}
	}
	return len(seen) == len(itemKeys)
}
