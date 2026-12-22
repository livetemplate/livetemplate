package diff

import (
	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/keys"
)

// TransitionToStreamMode replaces Range.Items with a RangeStreamState
// snapshot for every homogeneous range reachable through the static tree
// (root plus any TreeNode in Dynamics, including conditional and with
// branches). Never descends into Range.Items, keeping nested-range-in-item
// on the legacy path (spec §5a). Caller must hold the lock that protects
// tree. Uses CalculateStaticsFingerprint (not GetStructureFingerprint) —
// the latter falsely classifies [id, "x"] vs [id, nil] as heterogeneous.
func TransitionToStreamMode(tree *build.TreeNode) {
	if tree == nil {
		return
	}
	if tree.HasRange() {
		transitionRangeIfHomogeneous(tree.Range)
	}
	for _, value := range tree.Dynamics {
		node, ok := value.(*build.TreeNode)
		if !ok {
			continue
		}
		TransitionToStreamMode(node)
	}
}

// transitionRangeIfHomogeneous applies the spec §5a homogeneity check to a
// single RangeData and, if all items share a statics fingerprint, swaps Items
// for a RangeStreamState snapshot. No-op for nil/empty/already-transitioned
// ranges.
func transitionRangeIfHomogeneous(rd *build.RangeData) {
	if rd == nil || rd.StreamState != nil || len(rd.Items) == 0 {
		return
	}
	firstItem, ok := rd.Items[0].(*build.TreeNode)
	if !ok {
		return
	}
	// Ranges whose items contain nested ranges stay on the differential path,
	// which retains the old item trees stream mode discards. Only that path can
	// recursively diff a kept-but-changed item into a nested ["u", key, …]
	// (see GenerateRangeDifferentialOperations); transitioning to stream would
	// force the whole enclosing branch to re-send on any deep edit. The check
	// rides the homogeneity loop below, which already walks every item.
	if nodeContainsNestedRange(firstItem) {
		return
	}
	ref := build.CalculateStaticsFingerprint(firstItem)
	for _, item := range rd.Items[1:] {
		itemNode, ok := item.(*build.TreeNode)
		if !ok || build.CalculateStaticsFingerprint(itemNode) != ref || nodeContainsNestedRange(itemNode) {
			return
		}
	}

	keyPos := FindKeyPositionFromStatics(rd.Statics)
	keysList := make([]string, len(rd.Items))
	hashes := make([]uint64, len(rd.Items))
	for i, item := range rd.Items {
		itemNode, ok := item.(*build.TreeNode)
		if !ok {
			continue
		}
		if keyStr, ok := getItemKeyWithPos(itemNode, keyPos); ok {
			keysList[i] = keyStr
		}
		hashes[i] = keys.ItemHashUint64(itemNode.Dynamics)
	}
	rd.StreamState = &build.RangeStreamState{
		Keys:        keysList,
		Hashes:      hashes,
		Fingerprint: ref,
		Exemplar:    exemplarShape(firstItem),
	}
	rd.Items = nil
}

// exemplarShape copies only what prepareAgainst reads from an item: its statics,
// whether each slot is empty, text or a nested node, and nested nodes' shapes.
// Values are dropped, so the stream state keeps one item's structure, not its
// content.
func exemplarShape(node *build.TreeNode) *build.TreeNode {
	out := &build.TreeNode{Statics: node.Statics}
	if node.Range != nil {
		out.Range = &build.RangeData{Statics: node.Range.Statics}
	}
	if len(node.Dynamics) > 0 {
		out.Dynamics = make([]interface{}, len(node.Dynamics))
		for i, v := range node.Dynamics {
			switch child := v.(type) {
			case nil:
			case *build.TreeNode:
				out.Dynamics[i] = exemplarShape(child)
			default:
				out.Dynamics[i] = ""
			}
		}
	}
	return out
}

// nodeContainsNestedRange reports whether any TreeNode reachable through node's
// dynamics is a range construct. A range whose items contain nested ranges is
// kept off the stream-mode transition and diffed item-by-item, so a deep edit
// scopes to a nested ["u", key, …] instead of re-sending the branch.
func nodeContainsNestedRange(node *TreeNode) bool {
	if node == nil {
		return false
	}
	for _, d := range node.Dynamics {
		child, ok := d.(*TreeNode)
		if !ok {
			continue
		}
		if child.HasRange() || nodeContainsNestedRange(child) {
			return true
		}
	}
	return false
}
