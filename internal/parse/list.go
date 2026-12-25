package parse

import (
	"strconv"
	"strings"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/keys"
)

// buildList makes the node of a list from its rows.
func buildList(items []*TreeNode, n *notes) *TreeNode {
	if len(items) == 0 {
		rangeTree := NewTreeNode()
		rangeTree.Statics = defaultEmptyStatics
		rangeTree.Range = NewRangeData([]interface{}{}, nil)
		return rangeTree
	}

	// A row whose whole body is one list is the list itself, so it has no
	// slots, and a row keeps only its slots (#554). Give it a slot of its own, as
	// a tag around the inner list would.
	for i := range items {
		if items[i].HasRange() {
			items[i] = createWrapper(items[i])
		}
	}

	firstStatics := items[0].Statics

	rangeTree := NewTreeNode()
	var attr keyAttr
	keyed, slot := attr.in(firstStatics), attr.slot
	idKey, hashKeys, rowKeys := build.PositionKey(slot), false, []string(nil)

	if keyed {
		if texts, ok := attr.keysByPosition(items); !ok {
			// A composite value (data-key="row-{{.A}}-{{.B}}") is not one dynamic the
			// client can read by position, so key each item by the whole value (#547).
			// One composite value is enough: with {{if .ID}}{{.ID}}{{end}} the slot
			// of a row without an ID is a string, and a node in the other rows.
			if rowKeys, ok = allItemKeys(items, attr.wholeKey); ok {
				for i, item := range items {
					item.AutoKey = rowKeys[i]
				}
				n.ruled(rangeTree, "k1", "The value of the key attribute is not only one text.", 0)
			} else {
				rowKeys, hashKeys = keyByHash(items), true
				n.ruled(rangeTree, "k4", "The key attribute has a list in it.", 0)
			}
			idKey = "_k"
		} else {
			rowKeys = texts
			n.ruled(rangeTree, "k2", "The key attribute has one value, that of slot #.", slot)
		}
	} else {
		// When every item is an invocation wrapper hiding a real <li data-key>
		// (the recursive {{template}} range shape), key by that data-key seen
		// through the wrapper. Stable per-item identity lets the diff engine
		// scope a deep edit to a nested ["u", key, …] instead of re-sending the
		// whole enclosing branch. Require ALL items to expose a key — mixing
		// stable keys with content hashes in one range breaks identity.
		// And require them to differ: the key inside can belong to something
		// the rows share, such as the author of two posts.
		var ok bool
		if rowKeys, ok = allItemKeys(items, attr.wrappedItemKey); ok && allDistinct(rowKeys) {
			for i, item := range items {
				item.AutoKey = rowKeys[i]
			}
			n.ruled(rangeTree, "k3", "Each row has its key inside one block, and the keys are different.", 0)
		} else {
			rowKeys, hashKeys = keyByHash(items), true
			n.ruled(rangeTree, "k4", "Core finds no key for each row, or two rows have the same key.", 0)
		}
		idKey = "_k"
	}

	// The list has the statics, and a row keeps its key and its slots.
	itemTrees := make([]interface{}, len(items))
	for i, item := range items {
		item.Statics, item.Block = nil, false
		itemTrees[i] = item
	}

	rangeTree.Statics = firstStatics
	rangeTree.Range = NewRangeData(itemTrees, firstStatics)
	rangeTree.Range.Keys, rangeTree.Range.HashKeys = rowKeys, hashKeys
	if keyed && strings.Contains(firstStatics[slot+1], `"`) {
		// No other slot is in the key attribute. With two slots, as in
		// data-key="{{.A}}{{.B}}", the values can change and give the same key.
		rangeTree.Range.KeySlot = slot
	}
	rangeTree.Metadata = NewTreeMetadata(idKey)
	return rangeTree
}

// keyByHash keys each item by its content. Equal items hash the same, and
// repeated keys make every update resend the whole range. The second and later
// copies get "-2", "-3"…, which no 12-hex-digit hash contains; the first keeps
// its hash, so every key that didn't repeat is unchanged (#554).
func keyByHash(items []*TreeNode) []string {
	seen, out := make(map[string]int, len(items)), make([]string, len(items))
	for i, item := range items {
		key := keys.GenerateItemHashFromSlice(item.Dynamics)
		n := seen[key] + 1
		seen[key] = n
		if n > 1 {
			key += "-" + strconv.Itoa(n)
		}
		item.AutoKey, out[i] = key, key
	}
	return out
}

// createWrapper gives a list a slot of its own.
func createWrapper(list *TreeNode) *TreeNode {
	wrapper := NewTreeNodeWithStatics(defaultFieldStatics)
	wrapper.AddDynamic(list)
	return wrapper
}

var defaultEmptyStatics = []string{""}

var defaultFieldStatics = []string{"", ""}
