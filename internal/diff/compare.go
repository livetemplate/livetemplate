package diff

import "slices"

// Compare returns the slots of newTree that differ from oldTree, the server
// copy. Both trees come from one template, so they have the same slots. A slot
// of the result has a new value, a part with its changed slots, or the
// operations that change a list.
func Compare(oldTree, newTree *TreeNode) *TreeNode {
	changes := &TreeNode{}
	changes.GrowDynamics(len(newTree.Dynamics))
	for i, newValue := range newTree.Dynamics {
		oldValue, _ := oldTree.GetDynamic(i)
		if change, ok := compareSlot(oldValue, newValue); ok {
			changes.SetDynamic(i, change)
		}
	}
	changes.TrimDynamics()
	return changes
}

// compareSlot returns what the client needs for one slot, and false when it
// needs nothing. The first case that fits decides.
func compareSlot(oldValue, newValue interface{}) (change interface{}, changed bool) {
	if DeepEqual(oldValue, newValue) {
		return nil, false
	}
	oldNode, oldIsNode := oldValue.(*TreeNode)
	newNode, newIsNode := newValue.(*TreeNode)
	switch {
	case !oldIsNode || !newIsNode:
		return newValue, true
	case oldNode.Range != nil && newNode.Range != nil:
		ops, ok := compareList(oldNode, newNode)
		if !ok {
			return newValue, true
		}
		return ops, len(ops) > 0
	case ownHTMLChanged(oldNode, newNode):
		return newValue, true
	default:
		inside := Compare(oldNode, newNode)
		return inside, inside.HasDynamics()
	}
}

// ownHTMLChanged compares the HTML around the slots of two parts. The client
// has the HTML of a part that it shows, so the part goes again only when this
// HTML changed. A change further down is found in its own slot.
func ownHTMLChanged(oldNode, newNode *TreeNode) bool {
	return (oldNode.Range == nil) != (newNode.Range == nil) ||
		len(oldNode.Dynamics) != len(newNode.Dynamics) ||
		!slices.Equal(oldNode.Statics, newNode.Statics)
}

// HTMLChanged reports whether static HTML of the page changed, at any depth but
// not inside the rows of a list.
func HTMLChanged(oldTree, newTree *TreeNode) bool {
	return oldTree.GetStructureFingerprint() != newTree.GetStructureFingerprint()
}
