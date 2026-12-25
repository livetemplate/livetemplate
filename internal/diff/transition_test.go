package diff

import (
	"strconv"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
)

// homoItemRangeTree builds a top-level tree containing one Range with
// `count` homogeneous items. Each item has Dynamics [keyStr, "label-N"]
// and Statics [`<li data-key="`, `">`, `</li>`].
func homoItemRangeTree(count int) *build.TreeNode {
	itemStatics := []string{`<li data-key="`, `">`, `</li>`}
	items := make([]interface{}, count)
	for i := 0; i < count; i++ {
		items[i] = &build.TreeNode{
			Statics:  itemStatics,
			Dynamics: []interface{}{keyForIdx(i), "label-" + keyForIdx(i)},
		}
	}
	return &build.TreeNode{
		Statics: []string{"<ul>", "</ul>"},
		Dynamics: []interface{}{
			&build.TreeNode{
				Statics: []string{"<ul>", "</ul>"},
				Range:   keyedRange(itemStatics, items...),
			},
		},
	}
}

// keyedRange is a list as Build makes it for rows with their key in slot 0.
func keyedRange(statics []string, items ...interface{}) *build.RangeData {
	list := build.NewRangeData(items, statics)
	list.KeySlot = 0
	for _, item := range items {
		list.Keys = append(list.Keys, item.(*build.TreeNode).Dynamics[0].(string))
	}
	return list
}

func keyForIdx(i int) string {
	return strconv.Itoa(i)
}

func TestTransitionToStreamMode_HomogeneousFires(t *testing.T) {
	tree := homoItemRangeTree(3)
	rangeNode := tree.Dynamics[0].(*build.TreeNode)
	originalItems := rangeNode.Range.Items

	TransitionToStreamMode(tree)

	if rangeNode.Range.Items != nil {
		t.Errorf("Items should be nil post-transition, got %v", rangeNode.Range.Items)
	}
	if rangeNode.Range.StreamState == nil {
		t.Fatalf("StreamState should be populated post-transition")
	}
	ss := rangeNode.Range.StreamState
	if len(ss.Keys) != 3 || len(ss.Hashes) != 3 {
		t.Errorf("StreamState should have 3 keys and 3 hashes, got Keys=%v Hashes=%v", ss.Keys, ss.Hashes)
	}
	// The key has no hash, and each other text has one.
	for i, item := range originalItems {
		if want := textHash(item.(*build.TreeNode).Dynamics[1]); ss.Hashes[i] != want {
			t.Errorf("Hashes[%d] = %d, want %d", i, ss.Hashes[i], want)
		}
	}
}

func TestTransitionToStreamMode_HeterogeneousDefers(t *testing.T) {
	tree := homoItemRangeTree(2)
	rangeNode := tree.Dynamics[0].(*build.TreeNode)
	// Make the second item structurally different by adding a nested *TreeNode
	// at a new dynamic position — this changes its statics fingerprint.
	item2 := rangeNode.Range.Items[1].(*build.TreeNode)
	item2.Statics = []string{`<li data-key="`, `">`, `<span>`, `</span></li>`}
	item2.Dynamics = append(item2.Dynamics, &build.TreeNode{Statics: []string{"badge"}})

	TransitionToStreamMode(tree)

	if rangeNode.Range.StreamState != nil {
		t.Errorf("StreamState should be nil for heterogeneous range (deferred to legacy)")
	}
	if rangeNode.Range.Items == nil {
		t.Errorf("Items should remain populated for het-deferred range")
	}
}

func TestTransitionToStreamMode_EmptyDefers(t *testing.T) {
	tree := homoItemRangeTree(0) // zero items
	rangeNode := tree.Dynamics[0].(*build.TreeNode)

	TransitionToStreamMode(tree)

	if rangeNode.Range.StreamState != nil {
		t.Errorf("StreamState should be nil for empty range (deferred per §5a empty-range edge case)")
	}
	if rangeNode.Range.Items == nil {
		t.Errorf("Items should remain non-nil (empty slice) for empty-deferred range")
	}
}

func TestTransitionToStreamMode_SingleItemFires(t *testing.T) {
	tree := homoItemRangeTree(1)
	rangeNode := tree.Dynamics[0].(*build.TreeNode)

	TransitionToStreamMode(tree)

	if rangeNode.Range.StreamState == nil {
		t.Errorf("Single-item range is trivially homogeneous and should transition")
	}
	if len(rangeNode.Range.StreamState.Keys) != 1 {
		t.Errorf("StreamState should have 1 key, got %d", len(rangeNode.Range.StreamState.Keys))
	}
}

func TestTransitionToStreamMode_Idempotent(t *testing.T) {
	tree := homoItemRangeTree(3)
	rangeNode := tree.Dynamics[0].(*build.TreeNode)

	TransitionToStreamMode(tree)
	firstSS := rangeNode.Range.StreamState
	if firstSS == nil {
		t.Fatalf("Expected first transition to fire")
	}

	// Second invocation should be a no-op (StreamState already set).
	TransitionToStreamMode(tree)
	if rangeNode.Range.StreamState != firstSS {
		t.Errorf("Idempotent: re-invocation should not replace StreamState pointer")
	}
}

func TestTransitionToStreamMode_NestedRangesNotTransitioned(t *testing.T) {
	// Outer range with one item; that item itself contains a nested range.
	innerStatics := []string{`<sub data-key="`, `">`, `</sub>`}
	innerItems := []interface{}{
		&build.TreeNode{Statics: innerStatics, Dynamics: []interface{}{"x", "X"}},
		&build.TreeNode{Statics: innerStatics, Dynamics: []interface{}{"y", "Y"}},
	}
	innerRangeNode := &build.TreeNode{
		Statics: []string{"<div>", "</div>"},
		Range:   keyedRange(innerStatics, innerItems...),
	}

	outerItemStatics := []string{`<li data-key="`, `">`, `</li>`}
	outerItem := &build.TreeNode{
		Statics:  outerItemStatics,
		Dynamics: []interface{}{"a", innerRangeNode},
	}

	tree := &build.TreeNode{
		Statics: []string{"<ul>", "</ul>"},
		Dynamics: []interface{}{
			&build.TreeNode{
				Statics: []string{"<ul>", "</ul>"},
				Range:   keyedRange(outerItemStatics, outerItem),
			},
		},
	}

	TransitionToStreamMode(tree)

	// A range whose items contain nested ranges must stay off the stream transition:
	// stream mode discards the old item trees the recursive per-item diff needs, so
	// keeping it on the differential path is what lets a deep edit scope to a nested
	// ["u", key, …] instead of re-sending the whole enclosing branch.
	outerRange := tree.Dynamics[0].(*build.TreeNode).Range
	if outerRange.StreamState != nil {
		t.Errorf("Outer range whose items contain nested ranges MUST NOT transition to stream")
	}
	if outerRange.Items == nil {
		t.Errorf("Outer range Items must remain populated for the differential per-item diff")
	}
	if innerRangeNode.Range.StreamState != nil {
		t.Errorf("Nested range MUST NOT transition (proposal §5a top-level only)")
	}
	if innerRangeNode.Range.Items == nil {
		t.Errorf("Nested range Items must remain populated for legacy serialization")
	}
}

func TestTransitionToStreamMode_NilTreeSafe(t *testing.T) {
	// Must not panic on nil input.
	TransitionToStreamMode(nil)
}

// Range nested under a conditional must transition — without recursive
// descent into Dynamics, the wrapped range never reached the homogeneity
// check.
func TestTransitionToStreamMode_RangeWrappedInConditionalFires(t *testing.T) {
	itemStatics := []string{`<li data-key="`, `">`, `</li>`}
	rangeNode := &build.TreeNode{
		Statics: []string{"<ul>", "</ul>"},
		Range: keyedRange(itemStatics,
			&build.TreeNode{Statics: itemStatics, Dynamics: []interface{}{"a", "alpha"}},
			&build.TreeNode{Statics: itemStatics, Dynamics: []interface{}{"b", "beta"}},
		),
	}
	conditionalBranch := &build.TreeNode{
		Statics:  []string{"<div>", "</div>"},
		Dynamics: []interface{}{rangeNode},
	}
	tree := &build.TreeNode{
		Statics:  []string{"<article>", "</article>"},
		Dynamics: []interface{}{conditionalBranch},
	}

	TransitionToStreamMode(tree)

	if rangeNode.Range.StreamState == nil {
		t.Fatalf("Range nested under a conditional MUST transition (regression: silent fallback to legacy path)")
	}
	if rangeNode.Range.Items != nil {
		t.Errorf("Items should be nil post-transition, got %v", rangeNode.Range.Items)
	}
	ss := rangeNode.Range.StreamState
	if len(ss.Keys) != 2 || ss.Keys[0] != "a" || ss.Keys[1] != "b" {
		t.Errorf("Expected keys [a, b], got %v", ss.Keys)
	}
}

// TestTransitionToStreamMode_RootRangeFires covers the case where the root
// tree itself is a Range (template `{{range .Items}}<x/>{{end}}` with no
// wrapper element). The root range counts as top-level per spec §5a and must
// transition. Without this case, wrapper-less templates silently fall through
// to the legacy diff path even when their range is homogeneous.
func TestTransitionToStreamMode_RootRangeFires(t *testing.T) {
	itemStatics := []string{`<li data-key="`, `">`, `</li>`}
	tree := &build.TreeNode{
		Statics: itemStatics,
		Range: keyedRange(itemStatics,
			&build.TreeNode{Statics: itemStatics, Dynamics: []interface{}{"a", "alpha"}},
			&build.TreeNode{Statics: itemStatics, Dynamics: []interface{}{"b", "beta"}},
		),
	}

	TransitionToStreamMode(tree)

	if tree.Range.Items != nil {
		t.Errorf("Items should be nil after root-range transition, got %v", tree.Range.Items)
	}
	if tree.Range.StreamState == nil {
		t.Fatalf("StreamState should be populated for root-range transition")
	}
	ss := tree.Range.StreamState
	if len(ss.Keys) != 2 || ss.Keys[0] != "a" || ss.Keys[1] != "b" {
		t.Errorf("Expected keys [a, b], got %v", ss.Keys)
	}
}

// exemplarShape keeps the structure and drops the values.
func TestExemplarShape(t *testing.T) {
	in := &TreeNode{Statics: []string{"<p>", "|", "</p>"}, Dynamics: []interface{}{
		"secret value", &TreeNode{Statics: []string{"<b>", "</b>"}, Dynamics: []interface{}{"inner value"}}, nil,
	}}
	out := exemplarShape(in)
	inner, ok := out.Dynamics[1].(*TreeNode)
	if out.Dynamics[0] != nil || !ok || inner.Dynamics[0] != nil || out.Dynamics[2] != nil || len(inner.Statics) != 2 {
		t.Errorf("want the statics and the parts, without a value: %#v", out)
	}
}
