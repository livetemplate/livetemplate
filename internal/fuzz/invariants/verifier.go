package invariants

import (
	"encoding/json"
	"fmt"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/fuzz/mutations"
	"github.com/livetemplate/livetemplate/internal/keys"
)

// Violation records a failed invariant check with context for debugging.
type Violation struct {
	Invariant   string               // Name of the violated invariant
	Description string               // Human-readable description
	OldState    any                  // State before mutation
	NewState    any                  // State after mutation
	OldTree     *build.TreeNode      // Tree before render
	NewTree     *build.TreeNode      // Tree after render
	Message     map[string]any       // What the client gets
	Mutations   []mutations.Mutation // Mutation sequence that led to failure
	Seed        int64                // Random seed for reproduction
}

func (v *Violation) Error() string {
	return fmt.Sprintf("Invariant %q violated: %s (seed=%d, mutations=%d)",
		v.Invariant, v.Description, v.Seed, len(v.Mutations))
}

// Verifier checks LiveTemplate's core invariants.
//
// Note: Diff correctness is validated by TypeScript oracle tests (fuzz_ts_oracle_test.go).
// This verifier focuses on structural invariants that don't require diff application.
type Verifier struct {
	seed      int64
	mutations []mutations.Mutation
}

// NewVerifier creates a new invariant verifier.
func NewVerifier(seed int64) *Verifier {
	return &Verifier{seed: seed}
}

// RecordMutation tracks a mutation for debugging context.
func (v *Verifier) RecordMutation(m mutations.Mutation) {
	v.mutations = append(v.mutations, m)
}

// VerifyAll checks one message.
//
// oldTree and newTree are the full trees before and after it. With no oldTree,
// VerifyAll does not compare the keys. first is true for the first message of a
// page, which must have the static HTML.
func (v *Verifier) VerifyAll(oldTree, newTree *build.TreeNode, message map[string]any, newState any, first bool) error {
	if first && len(message) > 0 && message["s"] == nil {
		return v.report(&Violation{Invariant: "UpdateMinimality", Description: "First message has no static HTML", Message: message})
	}
	if !first && hasRowStatics(message) {
		return v.report(&Violation{Invariant: "UpdateMinimality", Description: "Message has the static HTML of a row that the client has", Message: message})
	}
	if err := v.VerifyKeyStability(oldTree, newTree); err != nil {
		return err
	}
	if err := v.VerifyTreeStructure(newTree); err != nil {
		return err
	}
	return v.VerifyNoDataLoss(newState)
}

func (v *Verifier) report(violation *Violation) error {
	violation.Mutations, violation.Seed = copyMutations(v.mutations), v.seed
	return violation
}

// VerifyKeyStability checks that the same list item keeps the same key across renders.
//
// Invariant: If an item's ID is unchanged, its key must be unchanged.
func (v *Verifier) VerifyKeyStability(oldTree, newTree *build.TreeNode) error {
	if oldTree == nil || newTree == nil {
		return nil
	}

	// Extract all ranges from both trees
	oldRanges := extractAllRanges(oldTree, "")
	newRanges := extractAllRanges(newTree, "")

	for path, oldRange := range oldRanges {
		newRange, exists := newRanges[path]
		if !exists {
			continue // Range no longer exists
		}

		// Build ID-to-key maps
		oldIDKeys := buildIDKeyMap(oldRange)
		newIDKeys := buildIDKeyMap(newRange)

		// For items that exist in both, keys must match
		for id, oldKey := range oldIDKeys {
			if newKey, exists := newIDKeys[id]; exists {
				if oldKey != newKey {
					violation := &Violation{
						Invariant:   "KeyStability",
						Description: fmt.Sprintf("Item %q at %s changed key from %q to %q", id, path, oldKey, newKey),
						OldTree:     oldTree,
						NewTree:     newTree,
						Mutations:   copyMutations(v.mutations),
						Seed:        v.seed,
					}
					return violation
				}
			}
		}
	}

	return nil
}

// VerifyTreeStructure checks that the tree maintains structural invariants.
//
// Invariant: len(statics) == len(dynamics) + 1 for non-range nodes
func (v *Verifier) VerifyTreeStructure(tree *build.TreeNode) error {
	return verifyTreeStructureRecursive(tree, "root", v)
}

func verifyTreeStructureRecursive(tree *build.TreeNode, path string, v *Verifier) error {
	if tree == nil {
		return nil
	}

	// Only check if this is a full tree (not a diff-only update)
	if !tree.HasStatics() {
		return nil // Diff-only, no structure check needed
	}

	// Check statics/dynamics ratio for non-range nodes
	if !tree.HasRange() {
		staticsLen := len(tree.Statics)
		dynamicsLen := len(tree.GetDynamics())

		if staticsLen != dynamicsLen+1 {
			violation := &Violation{
				Invariant: "TreeStructure",
				Description: fmt.Sprintf("at %s: len(statics)=%d, len(dynamics)=%d, expected len(statics)=len(dynamics)+1",
					path, staticsLen, dynamicsLen),
				NewTree:   tree,
				Mutations: copyMutations(v.mutations),
				Seed:      v.seed,
			}
			return violation
		}
	}

	// Check nested structures
	for k, value := range tree.GetDynamics() {
		if nested, ok := value.(*build.TreeNode); ok {
			if err := verifyTreeStructureRecursive(nested, path+"."+k, v); err != nil {
				return err
			}
		}
	}

	// Check range items. Stream-mode ranges have nil Items, so the loop is a no-op.
	if tree.HasRange() && tree.Range != nil {
		for i, item := range tree.Range.Items {
			if itemTree, ok := item.(*build.TreeNode); ok {
				itemPath := fmt.Sprintf("%s.d[%d]", path, i)
				if err := verifyTreeStructureRecursive(itemTree, itemPath, v); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

// VerifyNoDataLoss checks that state survives JSON roundtrip.
func (v *Verifier) VerifyNoDataLoss(state any) error {
	if state == nil {
		return nil
	}

	// Serialize
	data, err := json.Marshal(state)
	if err != nil {
		violation := &Violation{
			Invariant:   "NoDataLoss",
			Description: fmt.Sprintf("JSON marshal failed: %v", err),
			NewState:    state,
			Mutations:   copyMutations(v.mutations),
			Seed:        v.seed,
		}
		return violation
	}

	// Deserialize
	var roundtripped any
	if err := json.Unmarshal(data, &roundtripped); err != nil {
		violation := &Violation{
			Invariant:   "NoDataLoss",
			Description: fmt.Sprintf("JSON unmarshal failed: %v", err),
			NewState:    state,
			Mutations:   copyMutations(v.mutations),
			Seed:        v.seed,
		}
		return violation
	}

	// Note: We can't do deep equality check here because JSON normalizes types
	// (int becomes float64, etc.). This is acceptable for state verification.

	return nil
}

// Helper functions

// hasRowStatics reports static HTML in the update of a row, in lists of each
// depth. The client has the template of a row, so an update never repeats it. A
// part inside the row can be new, and a new row can bring its own HTML.
func hasRowStatics(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			if key != "S" && hasRowStatics(value) { // S has the strings that repeat
				return true
			}
		}
	case []any:
		for _, e := range v {
			op, ok := e.([]any)
			if !ok || len(op) < 3 || op[0] != "u" {
				continue
			}
			if changes, ok := op[2].(map[string]any); ok && (changes["s"] != nil || hasRowStatics(changes)) {
				return true
			}
		}
	}
	return false
}

// extractAllRanges extracts all range constructs from a tree.
func extractAllRanges(tree *build.TreeNode, path string) map[string]*build.RangeData {
	ranges := make(map[string]*build.RangeData)

	if tree == nil {
		return ranges
	}

	if tree.HasRange() && tree.Range != nil {
		ranges[path] = tree.Range
	}

	for k, value := range tree.GetDynamics() {
		childPath := path
		if path != "" {
			childPath += "."
		}
		childPath += k

		if nested, ok := value.(*build.TreeNode); ok {
			for p, r := range extractAllRanges(nested, childPath) {
				ranges[p] = r
			}
		}
	}

	return ranges
}

// buildIDKeyMap builds a map from item IDs to their keys. For stream-mode
// trees, the key column IS the identifier, so id and key collapse.
func buildIDKeyMap(rangeData *build.RangeData) map[string]string {
	idToKey := make(map[string]string)

	if rangeData == nil {
		return idToKey
	}

	if rangeData.IsStreamMode() {
		for _, k := range rangeData.StreamState.Keys {
			if k != "" {
				idToKey[k] = k
			}
		}
		return idToKey
	}

	for _, item := range rangeData.Items {
		id := extractItemID(item)
		key := extractKey(item, rangeData.Statics)
		if id != "" && key != "" {
			idToKey[id] = key
		}
	}

	return idToKey
}

// extractItemID extracts the semantic ID from an item (typically the "ID" field).
// For TreeNode items, the ID is usually at dynamic position "0".
// For map items, look for the "ID" key.
func extractItemID(item any) string {
	switch v := item.(type) {
	case *build.TreeNode:
		// ID is typically at position "0" (first dynamic in the template)
		if val, exists := v.GetDynamic(0); exists {
			if s, ok := val.(string); ok {
				return s
			}
		}
	case map[string]any:
		// Try explicit "ID" field first
		if id, exists := v["ID"]; exists {
			if s, ok := id.(string); ok {
				return s
			}
		}
		// Fall back to "0" for tree-format maps
		if id, exists := v["0"]; exists {
			if s, ok := id.(string); ok {
				return s
			}
		}
	}
	return ""
}

// extractKey returns the key of a row: the key that Build made, the value of the
// key attribute, or a hash of the values.
func extractKey(item any, statics []string) string {
	row, ok := item.(*build.TreeNode)
	if !ok {
		return ""
	}
	if row.AutoKey != "" {
		return row.AutoKey
	}
	if slot, _, ok := keys.FindKeyAttr(statics); ok {
		if key, ok := row.Dynamics[slot].(string); ok {
			return key
		}
	}
	return keys.GenerateItemHashFromSlice(row.Dynamics)
}

func copyMutations(ms []mutations.Mutation) []mutations.Mutation {
	if ms == nil {
		return nil
	}
	result := make([]mutations.Mutation, len(ms))
	copy(result, ms)
	return result
}
