package diff

import (
	"slices"

	"github.com/livetemplate/livetemplate/internal/build"
)

// DeepEqual compares a slot of the server copy, or of any other tree, with a slot of a new
// tree. A slot has a text or a part, and the server copy can have the sum of a text.
func DeepEqual(a, b any) bool {
	switch text := a.(type) {
	case string:
		other, ok := b.(string)
		return ok && text == other
	case build.TextSum:
		other, ok := b.(string)
		return a == b || ok && text.IsOf(other)
	}
	part, isPart := a.(*TreeNode)
	other, isOther := b.(*TreeNode)
	return isPart && isOther && TreeNodeEqual(part, other)
}

// TreeNodeEqual compares what two nodes give to the browser. It does not compare
// Block, HashKeys and Next: they follow from the rows, or are not in a message.
// Pointer identity is checked first to handle shared references and prevent
// infinite recursion on cyclic graphs.
func TreeNodeEqual(a, b *TreeNode) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	if !slices.Equal(a.Statics, b.Statics) {
		return false
	}

	if len(a.Dynamics) != len(b.Dynamics) {
		return false
	}

	for i, aVal := range a.Dynamics {
		bVal := b.Dynamics[i]
		if (aVal == nil) != (bVal == nil) {
			return false
		}
		if aVal != nil && !DeepEqual(aVal, bVal) {
			return false
		}
	}
	if a.AutoKey != b.AutoKey {
		return false
	}

	if (a.Range == nil) != (b.Range == nil) {
		return false
	}
	if a.Range != nil {
		// A small list has no rows here, and is not equal to an empty list.
		if a.Range.StreamState != b.Range.StreamState {
			return false
		}
		if !rangeItemsEqual(a.Range.Items, b.Range.Items) {
			return false
		}
		if !slices.Equal(a.Range.Statics, b.Range.Statics) {
			return false
		}
	}

	if (a.Metadata == nil) != (b.Metadata == nil) {
		return false
	}
	if a.Metadata != nil && a.Metadata.IDKey != b.Metadata.IDKey {
		return false
	}

	return true
}

func rangeItemsEqual(a, b []interface{}) bool {
	if len(a) != len(b) {
		return false
	}
	for i, av := range a {
		if !DeepEqual(av, b[i]) {
			return false
		}
	}
	return true
}
