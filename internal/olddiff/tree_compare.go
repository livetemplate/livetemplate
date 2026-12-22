package olddiff

import (
	"slices"

	"github.com/livetemplate/livetemplate/internal/build"
)

// CompareTreesAndGetChangesWithPath compares two tree structures and returns minimal changes.
// This is the main orchestrator function that coordinates the comparison process.
//
// Parameters:
//   - oldTree: The previous tree state (may be nil)
//   - newTree: The current tree state (may be nil)
//   - insideNewStructure: True if we're inside a structure the client hasn't seen
//   - currentPath: Dot-separated path to current location in tree (e.g., "field.nested")
//   - rangeMatches: Map of paths to matched range constructs (for differential operations)
//
// Returns:
//   - TreeNode containing only the changed fields (empty if no changes)
//
// The function handles:
//   - Top-level range constructs with differential operations
//   - Nil tree cases (tree removal)
//   - Deep comparison of dynamic fields
//   - Fingerprint-based optimization (strips statics when client has them cached)
func CompareTreesAndGetChangesWithPath(
	oldTree, newTree *TreeNode,
	insideNewStructure bool,
	currentPath string,
	rangeMatches map[string]string,
) *TreeNode {
	changes := &TreeNode{}

	// Handle top-level range constructs
	if handleTopLevelRange(oldTree, newTree, currentPath, rangeMatches, changes) {
		return changes
	}

	// Handle nil trees
	if newTree == nil {
		return &TreeNode{}
	}

	// Check for structural changes that involve dynamic field changes (like range↔else).
	// When the set of dynamic keys differs AND structure changed, client needs the full new tree.
	// This handles cases like:
	//   - Range→Else: old={0: range_data}, new={statics_only} (field "0" removed)
	//   - Else→Range: old={statics_only}, new={0: range_data} (field "0" added)
	//   - Conditional branch change where dynamics appear or disappear
	//
	// We only do this when:
	// 1. Structure fingerprint changed (ClientNeedsStatics)
	// 2. The dynamic field keys differ (added or removed)
	// This avoids triggering for normal range operations (where field keys are the same).
	if oldTree != nil && ClientNeedsStatics(oldTree, newTree) && hasDynamicsChanged(oldTree, newTree) {
		return newTree
	}

	// Compare dynamic segments
	compareDynamicSegments(oldTree, newTree, insideNewStructure, currentPath, rangeMatches, changes)

	return changes
}

// handleTopLevelRange handles top-level range construct comparisons.
// Returns true if this was a range case and changes were set.
func handleTopLevelRange(
	oldTree, newTree *TreeNode,
	currentPath string,
	rangeMatches map[string]string,
	changes *TreeNode,
) bool {
	if oldTree == nil || newTree == nil {
		return false
	}

	// Case 1: newTree is a range (with or without items)
	// This covers: range→range transitions and else→range transitions
	if newTree.HasRange() && newTree.HasStatics() {
		if oldTree.HasRange() && oldTree.HasStatics() {
			// Both are ranges - use differential operations if matched
			if _, isMatched := rangeMatches[currentPath]; isMatched {
				return handleMatchedRanges(oldTree, newTree, changes)
			}
		} else {
			// else→range: newTree is a range but oldTree isn't
			// Return full new tree so client can replace the else content with range items
			*changes = *newTree
			return true
		}
	}

	// Case 2: range→else transition
	// oldTree was a range (had items) but newTree is NOT a range (it's the else clause content)
	// This happens when collection becomes empty: {{range .Items}}...{{else}}No items{{end}}
	if oldTree.HasRange() && oldTree.HasStatics() && !newTree.HasRange() {
		// Return full new tree so client can replace range items with else content
		*changes = *newTree
		return true
	}

	return false
}

// handleMatchedRanges generates differential operations for matched range constructs.
// The IsStreamMode dispatch MUST run BEFORE any read of Range.Items —
// otherwise a Phase-2 retained tree (Items==nil) falls through extractRangeData
// to handleEmptyToItemsTransition, emitting a phantom ["a", items] op.
func handleMatchedRanges(oldTree, newTree *TreeNode, changes *TreeNode) bool {
	if oldTree.Range != nil && oldTree.Range.IsStreamMode() {
		return handleStreamModeRange(oldTree, newTree, changes)
	}

	// Use fingerprint comparison to determine if client has range statics cached.
	// If the structure fingerprints match, client already has the statics.
	clientHasRangeStatics := !ClientNeedsStatics(oldTree, newTree)

	// Strip statics if client already has them cached.
	// nil signals "cannot express; full-tree fallback"; empty (non-nil) means no-change.
	diffOps := GenerateRangeDifferentialOperations(oldTree, newTree, clientHasRangeStatics)

	if diffOps == nil {
		if (newTree.Range == nil || len(newTree.Range.Items) == 0) &&
			(oldTree.Range == nil || len(oldTree.Range.Items) == 0) {
			return true
		}
		*changes = *newTree
		return true
	}

	if len(diffOps) > 0 {
		changes.Range = &RangeData{Items: diffOps}
		if !clientHasRangeStatics {
			changes.Statics = newTree.Statics
		}
	}
	return true
}

// compareDynamicSegments compares all dynamic fields between old and new trees.
func compareDynamicSegments(
	oldTree, newTree *TreeNode,
	insideNewStructure bool,
	currentPath string,
	rangeMatches map[string]string,
	changes *TreeNode,
) {
	// Pre-allocate changes slice to avoid repeated growth
	changes.GrowDynamics(len(newTree.Dynamics))
	for i, newValue := range newTree.Dynamics {
		if newValue == nil {
			continue
		}

		// Build full path for this field
		posKey := build.PositionKey(i)
		fieldPath := buildFieldPath(currentPath, posKey)

		var oldValue interface{}
		var exists bool
		if oldTree != nil {
			oldValue, exists = oldTree.GetDynamic(i)
		}

		if !exists {
			// Field is NEW compared to last update
			handleNewField(i, newValue, insideNewStructure, changes)
		} else if !DeepEqual(oldValue, newValue) {
			// Field exists but changed
			handleChangedField(
				i, oldValue, newValue,
				fieldPath,
				insideNewStructure,
				rangeMatches,
				changes,
			)
		}
	}
	// Remove trailing nil entries from pre-allocated changes
	changes.TrimDynamics()
}

// buildFieldPath constructs the full path for a field.
func buildFieldPath(currentPath, k string) string {
	if currentPath != "" {
		return currentPath + "." + k
	}
	return k
}

// handleNewField processes a field that is new (not in old tree).
func handleNewField(
	k int,
	newValue interface{},
	insideNewStructure bool,
	changes *TreeNode,
) {
	// If we're inside a new structure, client has never seen this, so include statics
	if insideNewStructure {
		changes.SetDynamic(k, newValue)
		return
	}

	// Handle tree node values - send full value with statics for new fields
	if newTreeNode, ok := newValue.(*TreeNode); ok {
		changes.SetDynamic(k, handleStructureValue(newTreeNode, false))
		return
	}

	// Handle map values
	if m, ok := newValue.(map[string]interface{}); ok {
		changes.SetDynamic(k, handleStructureValue(m, false))
		return
	}

	// Primitive value
	changes.SetDynamic(k, newValue)
}

// isStrippedValueEmpty checks if a stripped value is considered empty.
// Returns true if the value is an empty map, empty string, or empty TreeNode.
//
// This function handles all possible return types from PrepareTreeForClient:
//   - map[string]interface{} (serialized form)
//   - *TreeNode (when passed a TreeNode directly)
//   - string (empty indicator)
func isStrippedValueEmpty(stripped interface{}) bool {
	// Check for empty map (most common case for serialized form)
	if strippedMap, ok := stripped.(map[string]interface{}); ok && len(strippedMap) == 0 {
		return true
	}
	// Check for empty string (explicit empty indicator)
	if strippedStr, ok := stripped.(string); ok && strippedStr == "" {
		return true
	}
	// Check for empty TreeNode (when PrepareTreeForClient returns TreeNode directly)
	if treeNode, ok := stripped.(*TreeNode); ok {
		return !treeNode.HasDynamics() && !treeNode.HasStatics()
	}
	return false
}

// handleStructureValue handles TreeNode or map values.
// This function implements the core optimization: stripping statics when the client
// already has them cached.
//
// Parameters:
//   - newValue: The structure value (TreeNode or map) to process (must not be nil)
//   - clientHasStructure: True if client has already seen this structure
//
// Returns:
//   - valueToSet: The value to send to client (stripped or full, or empty string)
//
// Behavior:
//   - If client has structure: returns stripped value (dynamics only)
//   - If client doesn't have structure: returns full value (with statics)
//   - If stripped value is empty: returns empty string to signal static-only change
//
// Preconditions:
//   - newValue must not be nil (caller's responsibility to ensure)
func handleStructureValue(
	newValue interface{},
	clientHasStructure bool,
) (valueToSet interface{}) {
	// Defensive check: newValue should never be nil, but handle gracefully
	if newValue == nil {
		return ""
	}

	// Prepare the value for client (strip statics if appropriate)
	stripped := PrepareTreeForClient(newValue, true)

	if clientHasStructure {
		// Client already has structure - use stripped version
		if isStrippedValueEmpty(stripped) {
			return ""
		}
		return stripped
	}

	// Client doesn't have structure - send full value WITH statics
	// Even if there are no dynamics (stripped is empty), we still need to
	// send the tree with statics so the client knows what to render.
	// Only return "" if the newValue itself has no content.
	if treeNode, ok := newValue.(*TreeNode); ok {
		if !treeNode.HasStatics() && !treeNode.HasDynamics() && !treeNode.HasRange() {
			return ""
		}
		return newValue
	}
	// For non-TreeNode values, fall back to stripped check
	if isStrippedValueEmpty(stripped) {
		return ""
	}
	return newValue
}

// handleChangedField processes a field that exists but changed value.
func handleChangedField(
	k int,
	oldValue, newValue interface{},
	fieldPath string,
	insideNewStructure bool,
	rangeMatches map[string]string,
	changes *TreeNode,
) {
	// Check if this field has a range construct match
	if _, isRangeMatch := rangeMatches[fieldPath]; isRangeMatch {
		handleRangeMatch(k, oldValue, newValue, changes)
		return
	}

	// Check if both old and new values are TreeNodes (nested structures)
	oldTreeNodePtr, newTreeNodePtr, bothAreTreeNodes := extractTreeNodePair(oldValue, newValue)
	if bothAreTreeNodes {
		handleNestedTreeNodes(
			k, oldTreeNodePtr, newTreeNodePtr,
			fieldPath, insideNewStructure,
			rangeMatches,
			changes,
		)
		return
	}

	// New value is a tree node but old wasn't (primitive→TreeNode transition)
	if newTreeNodePtr != nil {
		handleNewTreeNodeFromPrimitive(k, newTreeNodePtr, changes)
		return
	}

	// At least one is a primitive value or type changed - send new value as-is
	changes.SetDynamic(k, newValue)
}

// handleRangeMatch handles changes in matched range constructs.
// The IsStreamMode dispatch reaches stream mode only when the nested range
// is itself a top-level range of a different lastTree slot (the recursive case).
func handleRangeMatch(k int, oldValue, newValue interface{}, changes *TreeNode) {
	if oldNode, ok := oldValue.(*TreeNode); ok &&
		oldNode.Range != nil && oldNode.Range.IsStreamMode() {
		handleStreamModeRangeMatch(k, oldNode, newValue, changes)
		return
	}

	// Use fingerprint comparison to determine if client has range statics cached.
	clientHasRangeStatics := !clientNeedsStaticsForValue(oldValue, newValue)

	// Strip statics if client already has them cached
	diffOps := GenerateRangeDifferentialOperations(oldValue, newValue, clientHasRangeStatics)

	if len(diffOps) > 0 {
		// For nested ranges, set operations directly (not wrapped in TreeNode)
		changes.SetDynamic(k, diffOps)
	} else {
		// No diff operations generated - use fallback
		handleEmptyRangeDiff(k, oldValue, newValue, changes)
	}
}

// handleEmptyRangeDiff handles the case when no diff operations were generated.
func handleEmptyRangeDiff(k int, oldValue, newValue interface{}, changes *TreeNode) {
	// Both empty ranges means no change needed
	if IsRangeConstruct(newValue) && !HasRangeItems(newValue) &&
		IsRangeConstruct(oldValue) && !HasRangeItems(oldValue) {
		return
	}

	// Send new value so client can update (covers both items->empty and other transitions)
	changes.SetDynamic(k, newValue)
}

// extractTreeNodePair extracts TreeNode pointers from old and new values.
func extractTreeNodePair(oldValue, newValue interface{}) (*TreeNode, *TreeNode, bool) {
	oldTreeNodePtr, oldIsTree := oldValue.(*TreeNode)
	newTreeNodePtr, newIsTree := newValue.(*TreeNode)
	return oldTreeNodePtr, newTreeNodePtr, oldIsTree && newIsTree
}

// handleNestedTreeNodes handles comparison of nested TreeNode structures.
func handleNestedTreeNodes(
	k int,
	oldTreeNodePtr, newTreeNodePtr *TreeNode,
	fieldPath string,
	insideNewStructure bool,
	rangeMatches map[string]string,
	changes *TreeNode,
) {
	// Check if this is a fundamental structure change using fingerprint comparison.
	// This implements the simplified diff architecture: fingerprint comparison replaces
	// complex structure checks with O(1) fingerprint comparison.
	_, isRangeMatch := rangeMatches[fieldPath]

	// Compare this node's OWN structure, not its descendants' (see ownStructureChanged).
	structureChanged := !isRangeMatch && ownStructureChanged(oldTreeNodePtr, newTreeNodePtr)

	// structureChanged means the statics differ, so the client cannot render this
	// subtree from what it has cached — it needs the full tree, statics included.
	// That holds whether or not the subtree contains a range: the recursion below
	// strips statics, and for an UNMATCHED range it sends nothing at all (a range's
	// content lives in Range.Items, not Dynamics, and only a matched range's
	// item-diff ops carry it). Exempting ranges here silently DROPPED the update —
	// the client kept stale items until a full page load. A range whose item statics
	// are data-dependent hits this: a body slot that disappears when its nested
	// template renders nothing changes the item's statics, so signature matching
	// fails and the range is unmatched. Matched ranges never reach this branch:
	// structureChanged is gated on !isRangeMatch.
	if structureChanged {
		changes.SetDynamic(k, newTreeNodePtr)
	} else {
		// Same statics — the client can render this subtree from its cache, so the
		// diff only has to carry the changed dynamics (and a matched range's item ops).
		nestedChanges := CompareTreesAndGetChangesWithPath(
			oldTreeNodePtr, newTreeNodePtr,
			insideNewStructure,
			fieldPath,
			rangeMatches,
		)

		if nestedChanges.HasDynamics() || nestedChanges.HasRange() {
			// Use nested changes as-is (statics stripped since structure unchanged)
			changes.SetDynamic(k, nestedChanges)
		} else {
			// No dynamic changes detected, check static-only changes
			handleStaticOnlyChanges(k, oldTreeNodePtr, newTreeNodePtr, changes)
		}
	}
}

// handleStaticOnlyChanges handles cases where only statics changed.
// Uses fingerprint comparison to detect static structure changes.
func handleStaticOnlyChanges(k int, oldTreeNodePtr, newTreeNodePtr *TreeNode, changes *TreeNode) {
	oldStripped := PrepareTreeForClient(oldTreeNodePtr, true)
	newStripped := PrepareTreeForClient(newTreeNodePtr, true)
	oldIsEmpty := IsEmpty(oldStripped)
	newIsEmpty := IsEmpty(newStripped)

	// If both strip to empty (both static-only) but structures differ,
	// the statics changed - use fingerprint comparison for efficient detection.
	// The recursive check is right here: a static-only subtree has no slots for
	// the recursion to diff, so any change below means re-render the field.
	if oldIsEmpty && newIsEmpty && ClientNeedsStatics(oldTreeNodePtr, newTreeNodePtr) {
		// Structure fingerprints differ, so statics changed - send empty string
		// to indicate the field should be re-rendered with new statics
		changes.SetDynamic(k, "")
	}
}

// handleNewTreeNodeFromPrimitive handles when new value is TreeNode but old wasn't.
func handleNewTreeNodeFromPrimitive(
	k int,
	newTreeNodePtr *TreeNode,
	changes *TreeNode,
) {
	// New tree appearing where primitive was - client needs full structure with statics
	changes.SetDynamic(k, handleStructureValue(newTreeNodePtr, false))
}

// ClientNeedsStatics determines whether the client needs statics by comparing structure fingerprints.
// This implements the core optimization from the simplified diff architecture:
// - If old and new trees have the same structure fingerprint, client already has statics cached
// - If fingerprints differ (or old is nil), client needs statics sent
//
// This fingerprint-based approach replaces complex path-based registry tracking with a simple
// O(1) comparison after fingerprint calculation.
//
// Parameters:
//   - oldTree: The previous tree state (may be nil for first render)
//   - newTree: The current tree state (may be nil)
//
// Returns:
//   - true if client needs statics (first render or structure changed)
//   - false if client already has statics cached (same structure)
func ClientNeedsStatics(oldTree, newTree *TreeNode) bool {
	// First render or new structure appearing - client needs statics
	if oldTree == nil {
		return true
	}

	// Tree being removed - no statics needed
	if newTree == nil {
		return false
	}

	// Compare structure fingerprints using cached values
	// GetStructureFingerprint computes and caches the fingerprint on first call
	oldFingerprint := oldTree.GetStructureFingerprint()
	newFingerprint := newTree.GetStructureFingerprint()

	// If fingerprints match, client already has the static structure
	return oldFingerprint != newFingerprint
}

// ownStructureChanged reports whether a nested node's own static shape changed:
// its statics, or which of its slots are filled. A change further down, such as
// an {{if}} flipping inside it, is diffed by the recursion in its own slot.
// ClientNeedsStatics would compare the recursive fingerprint and resend every
// ancestor of the change.
//
// A node that holds a range keeps the recursive check, as before this change: its
// content lives in Range.Items, not Dynamics, so it stays on the path #489
// hardened instead of relying on the recursion. A slot that becomes nil also
// counts as changed, because compareDynamicSegments skips nil values and the
// client would keep the old one.
func ownStructureChanged(oldTree, newTree *TreeNode) bool {
	if oldTree.Range != nil || newTree.Range != nil {
		return ClientNeedsStatics(oldTree, newTree)
	}
	if !slices.Equal(oldTree.Statics, newTree.Statics) || len(oldTree.Dynamics) != len(newTree.Dynamics) {
		return true
	}
	for i, v := range oldTree.Dynamics {
		if (v == nil) != (newTree.Dynamics[i] == nil) {
			return true
		}
	}
	return false
}

// clientNeedsStaticsForValue determines if client needs statics for a dynamic value.
// This is used when comparing individual dynamic values that may be TreeNodes.
func clientNeedsStaticsForValue(oldValue, newValue interface{}) bool {
	oldTree, oldIsTree := oldValue.(*TreeNode)
	newTree, newIsTree := newValue.(*TreeNode)

	// If new value isn't a tree, no statics to send
	if !newIsTree {
		return false
	}

	// If old value wasn't a tree, client needs statics for this new tree
	if !oldIsTree {
		return true
	}

	// Both are trees - compare fingerprints
	return ClientNeedsStatics(oldTree, newTree)
}
