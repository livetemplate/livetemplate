package parse

import (
	"fmt"
	"strings"

	"github.com/livetemplate/livetemplate/internal/keys"
)

// loneKeySlot returns the slot of the key attribute, and whether that slot is
// the attribute's whole value.
func loneKeySlot(statics []string) (int, bool) {
	i, rest, ok := keys.FindKeyAttr(statics)
	return i, ok && rest == "" && i+1 < len(statics) && strings.HasPrefix(statics[i+1], `"`)
}

// keysByPosition reports whether each item's key is a lone string in the same
// slot, so that the client can read it there.
func keysByPosition(items []*TreeNode) bool {
	i, lone := loneKeySlot(items[0].Statics)
	if !lone {
		return false
	}
	for _, item := range items {
		if v, ok := item.GetDynamic(i); !ok {
			return false
		} else if _, isString := v.(string); !isString {
			return false
		}
	}
	return true
}

// wholeKey returns the text of the key attribute, or false if there is none or
// a range is in it.
func wholeKey(node *TreeNode) (string, bool) {
	i, rest, ok := keys.FindKeyAttr(node.Statics)
	if !ok || i >= len(node.Dynamics) || i+1 >= len(node.Statics) {
		return "", false
	}
	var b strings.Builder
	b.WriteString(rest)
	for j := i; j < len(node.Dynamics) && j+1 < len(node.Statics); j++ {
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
// It returns false when the row has a key attribute itself, when it has more
// than one block, or when no key is found after maxWrapperDescent blocks.
func wrappedItemKey(item *TreeNode) (string, bool) {
	if _, _, ok := keys.FindKeyAttr(item.Statics); ok {
		return "", false
	}
	node := item
	for depth := 0; depth < maxWrapperDescent && node.Block; depth++ {
		if node = soleNestedChild(node); node == nil {
			return "", false
		}
		if _, _, ok := keys.FindKeyAttr(node.Statics); ok {
			key, ok := wholeKey(node)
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
