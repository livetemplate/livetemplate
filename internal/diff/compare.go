package diff

import "slices"

// Compare returns the slots of newTree that differ from oldTree, the server
// copy. Both trees come from one template, so they have the same slots. A slot
// of the result has a new value, a part with its changed slots, or the
// operations that change a list. Without an oldTree, the result is newTree. rec
// gets the decision of each rule, and is nil when nobody reads them.
func Compare(oldTree, newTree *TreeNode, rec *Recorder) *TreeNode {
	if oldTree == nil {
		rec.noCopy()
		return newTree
	}
	if changes := compareInside(oldTree, newTree, rec); changes != nil {
		return changes
	}
	return &TreeNode{}
}

// compareInside returns the changed slots of a part, or nil without a change. A slot that did
// not change takes the value of the server copy, so that its long text needs no new sum. A
// record still shows the new value, so there it stays.
func compareInside(oldPart, newPart *TreeNode, rec *Recorder) (changes *TreeNode) {
	for i, newValue := range newPart.Dynamics {
		oldValue, _ := oldPart.GetDynamic(i)
		rec.enterSlot(i)
		if change, ok := compareSlot(oldValue, newValue, rec); ok {
			if changes == nil {
				changes = &TreeNode{}
				changes.GrowDynamics(len(newPart.Dynamics))
			}
			changes.SetDynamic(i, change)
		} else if rec == nil {
			newPart.Dynamics[i] = oldValue
		}
		rec.leave()
	}
	if changes != nil {
		changes.TrimDynamics()
	}
	return changes
}

// compareSlot returns what the client needs for one slot, and false when it
// needs nothing. The first case that fits decides.
func compareSlot(oldValue, newValue interface{}, rec *Recorder) (change interface{}, changed bool) {
	oldNode, oldIsNode := oldValue.(*TreeNode)
	newNode, newIsNode := newValue.(*TreeNode)
	// Two parts with the same HTML need no look before the look inside, which finds nothing
	// in equal ones. Only a record needs the rule.
	sameParts := oldIsNode && newIsNode && newNode.Range == nil && !ownHTMLChanged(oldNode, newNode)
	if (!sameParts || rec != nil) && DeepEqual(oldValue, newValue) {
		rec.slot(SlotEqual, oldValue, newValue)
		return nil, false
	}
	switch {
	case !newIsNode:
		rec.slot(SlotValue, oldValue, newValue)
		return newValue, true
	case !oldIsNode:
		rec.slot(SlotTextPart, oldValue, newValue)
		return newValue, true
	case oldNode.Range != nil && newNode.Range != nil:
		rec.slot(SlotLists, oldValue, newValue)
		ops, ok := compareList(oldNode, newNode, rec)
		if !ok {
			return newValue, true
		}
		return ops, len(ops) > 0
	case !sameParts:
		rec.slot(SlotHTML, oldValue, newValue)
		return newValue, true
	default:
		rec.slot(SlotInside, oldValue, newValue)
		inside := compareInside(oldNode, newNode, rec)
		return inside, inside != nil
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
