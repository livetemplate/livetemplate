// Package build handles tree building from parsed templates and data.
// It contains the core tree data structures and tree construction logic.
package build

import (
	"slices"
	"strconv"
)

var positionKeys [100]string

func init() {
	for i := range positionKeys {
		positionKeys[i] = strconv.Itoa(i)
	}
}

// PositionKey returns a cached string for common integer positions (0-99).
// For positions >= 100, it falls back to strconv.Itoa.
func PositionKey(index int) string {
	if index >= 0 && index < len(positionKeys) {
		return positionKeys[index]
	}
	return strconv.Itoa(index)
}

// TreeNode represents a node in the template tree structure with type safety.
// encode.go writes it in the form of a message.
type TreeNode struct {
	// Statics are the static HTML parts of the template (key: "s")
	Statics []string

	// Dynamics is a slice of dynamic content indexed by position (keys: "0", "1", "2", etc.)
	// Build puts a string or a *TreeNode in each slot. In the changes of Diff, a slot
	// can also have the operations of a list, and nil is a slot that did not change.
	Dynamics []interface{}

	// AutoKey holds the auto-generated key for range items.
	// Non-empty only for TreeNodes that represent items inside a range.
	AutoKey string

	// Range contains range operation data if this node represents a range (key: "d")
	Range *RangeData

	// Metadata contains additional information like ID key mappings (key: "m")
	Metadata *TreeMetadata

	// Block says that a slot holds the body of an {{if}} or {{with}}, or a
	// template that calls itself. The statics and the slots do not show it (#497).
	// It is not in a message.
	Block bool
}

// RangeData represents data for range operations in templates.
// It contains the items being iterated and the static HTML template parts.
type RangeData struct {
	// Items are the rows, or the range operations of a change.
	Items []interface{}

	// Statics are the static HTML parts for rendering range items.
	// All items share the same statics (homogeneous ranges).
	// Other statics than those of the old list send the full list.
	Statics []string

	// StreamState, when non-nil, indicates this RangeData is in stream mode:
	// Items is nil (the retained tree no longer holds per-item dynamics) and
	// stream-mode diffing uses StreamState.Hashes to detect content changes.
	// Without it, Items has the rows.
	StreamState *RangeStreamState

	// Keys are the keys of the rows, as html/template wrote them (a&#34;b). Only
	// the browser decodes them. A small list has them in StreamState.
	Keys []string

	// KeySlot is the slot that has only the key of its row, or -1. A row that
	// keeps its key then keeps this slot.
	KeySlot int

	// HashKeys says that the key of each row is a hash of its content.
	HashKeys bool

	// Next is the StreamState of these rows, when Diff made it for Retain.
	Next *RangeStreamState
}

// IsStreamMode reports whether this RangeData is in stream mode: Items has
// been dropped from the retained tree and StreamState carries the per-range
// snapshot.
func (rd *RangeData) IsStreamMode() bool {
	return rd != nil && rd.Items == nil && rd.StreamState != nil
}

// RangeStreamState holds the per-range snapshot used by stream-mode range
// diffing in place of full per-item TreeNodes. internal/diff/small.go makes it.
type RangeStreamState struct {
	// Keys holds the item keys in render order.
	Keys []string

	// Hashes has the hashes of the rows, one row after the other. A row has one
	// hash for each text in it, in the order of the page, without the text that is
	// its key. When Exemplar is nil, it has one hash of all its content.
	Hashes []uint64

	// Exemplar is the shape that each row has in the browser: its HTML and its
	// parts, without a value. It is nil when the keys are hashes of the rows
	// (HashKeys). A row with another shape gets the HTML of only the parts that
	// differ.
	Exemplar *TreeNode
}

// TreeMetadata contains metadata about the tree node.
type TreeMetadata struct {
	// IDKey is the field name used as the unique identifier for range items
	IDKey string
}

// NewTreeNode creates a new TreeNode.
// The Dynamics slice is lazily allocated on first SetDynamic call.
func NewTreeNode() *TreeNode {
	return &TreeNode{}
}

// NewTreeNodeWithStatics creates a new TreeNode with the given static parts.
// The Dynamics slice is lazily allocated on first SetDynamic call.
func NewTreeNodeWithStatics(statics []string) *TreeNode {
	return &TreeNode{
		Statics: statics,
	}
}

// NewRangeData creates a new RangeData with the given items and statics.
func NewRangeData(items []interface{}, statics []string) *RangeData {
	return &RangeData{
		Items:   items,
		Statics: statics,
		KeySlot: -1,
	}
}

// NewTreeMetadata creates a new TreeMetadata with the given ID key.
func NewTreeMetadata(idKey string) *TreeMetadata {
	return &TreeMetadata{
		IDKey: idKey,
	}
}

// TrimDynamics removes trailing nil entries from the Dynamics slice.
// Only trailing nils are removed — internal gaps (e.g., [val, nil, val]) are preserved
// since position indices carry meaning in the wire format.
func (tn *TreeNode) TrimDynamics() {
	i := len(tn.Dynamics)
	for i > 0 && tn.Dynamics[i-1] == nil {
		i--
	}
	tn.Dynamics = tn.Dynamics[:i]
}

// GrowDynamics ensures the Dynamics slice has at least the given capacity.
// Call this before a sequence of SetDynamic calls with known indices to avoid
// repeated slice reallocation.
func (tn *TreeNode) GrowDynamics(size int) {
	if size > len(tn.Dynamics) {
		newDyn := make([]interface{}, size)
		copy(newDyn, tn.Dynamics)
		tn.Dynamics = newDyn
	}
}

// AddDynamic puts a text or a node into the slot after the last one.
func (tn *TreeNode) AddDynamic(v any) {
	tn.Dynamics = append(tn.Dynamics, v)
}

// SetDynamic sets a dynamic value at the given index.
// The Dynamics slice auto-grows to accommodate the index. Negative indices are ignored.
func (tn *TreeNode) SetDynamic(index int, value interface{}) {
	if index < 0 {
		return
	}
	if index >= len(tn.Dynamics) {
		newDyn := make([]interface{}, index+1)
		copy(newDyn, tn.Dynamics)
		tn.Dynamics = newDyn
	}
	tn.Dynamics[index] = value
}

// WithRows copies the nodes outside the rows of a list, so that the copy keeps its
// rows when Retain takes them out of tn. The rows are the same ones.
func (tn *TreeNode) WithRows() *TreeNode {
	if tn == nil {
		return nil
	}
	out := *tn
	if tn.Range != nil {
		list := *tn.Range
		list.Next = nil
		out.Range = &list
	}
	out.Dynamics = make([]interface{}, len(tn.Dynamics))
	for i, v := range tn.Dynamics {
		if n, ok := v.(*TreeNode); ok {
			v = n.WithRows()
		}
		out.Dynamics[i] = v
	}
	return &out
}

// GetDynamic retrieves a dynamic value at the given index.
func (tn *TreeNode) GetDynamic(index int) (interface{}, bool) {
	if index < 0 || index >= len(tn.Dynamics) {
		return nil, false
	}
	v := tn.Dynamics[index]
	return v, v != nil
}

// HasDynamics returns true if the node has dynamic content.
func (tn *TreeNode) HasDynamics() bool {
	return slices.ContainsFunc(tn.Dynamics, func(v any) bool { return v != nil })
}

// HasRange returns true if the node represents a range.
func (tn *TreeNode) HasRange() bool {
	return tn.Range != nil
}

// RowKey returns the key of a row, whose list has the key in the slot idKey.
func (tn *TreeNode) RowKey(idKey string) string {
	if tn.AutoKey != "" {
		return tn.AutoKey
	}
	for i, v := range tn.Dynamics {
		if PositionKey(i) == idKey {
			key, _ := v.(string)
			return key
		}
	}
	return ""
}
