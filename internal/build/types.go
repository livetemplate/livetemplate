// Package build handles tree building from parsed templates and data.
// It contains the core tree data structures and tree construction logic.
package build

import (
	"strconv"
	"sync/atomic"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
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
// MarshalJSON writes it in the form of a message.
//
// TreeNode should not be value-copied after first use of GetStructureFingerprint,
// as it contains an atomic.Value for fingerprint caching. Always use *TreeNode.
type TreeNode struct {
	// Statics are the static HTML parts of the template (key: "s")
	Statics []string

	// Dynamics is a slice of dynamic content indexed by position (keys: "0", "1", "2", etc.)
	// Values can be: string, TreeNode, RangeData, or any JSON-serializable type.
	// nil entries represent unset positions (gaps are allowed).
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
	// It is not in a message and not in a fingerprint.
	Block bool

	// dynamicCount tracks the number of non-nil entries in Dynamics for fast HasDynamics.
	dynamicCount int

	// cachedStructureFingerprint stores the computed structure fingerprint.
	// Uses atomic.Value for thread-safe lazy caching without sync.Once
	// (sync.Once contains a mutex which triggers copylocks when TreeNode is copied).
	cachedStructureFingerprint atomic.Value // stores string
}

// GetStructureFingerprint returns the structure fingerprint, computing and caching if needed.
// The structure fingerprint is based only on static structure, not dynamic values.
// A metric counts the updates that change it. It does not decide what is sent.
// Safe for concurrent use.
func (t *TreeNode) GetStructureFingerprint() string {
	if t == nil {
		return ""
	}
	if v := t.cachedStructureFingerprint.Load(); v != nil {
		if s := v.(string); s != "" {
			return s
		}
	}
	fp := CalculateStructureFingerprint(t)
	t.cachedStructureFingerprint.Store(fp)
	return fp
}

// InvalidateStructureFingerprint clears the cached fingerprint.
// Call this if the tree structure is modified after creation.
func (t *TreeNode) InvalidateStructureFingerprint() {
	if t != nil {
		t.cachedStructureFingerprint.Store("")
	}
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
}

// IsStreamMode reports whether this RangeData is in stream mode: Items has
// been dropped from the retained tree and StreamState carries the per-range
// snapshot.
func (rd *RangeData) IsStreamMode() bool {
	return rd != nil && rd.Items == nil && rd.StreamState != nil
}

// RangeStreamState holds the per-range snapshot used by stream-mode range
// diffing in place of full per-item TreeNodes: the item keys in render order,
// the per-item content hashes parallel to those keys, and the shape that all
// rows had.
type RangeStreamState struct {
	// Keys holds the item keys in render order; parallel to Hashes.
	Keys []string

	// Hashes is the per-item FNV-1a 64-bit content hash; parallel to Keys.
	Hashes []uint64

	// Fingerprint is the shape that all rows had. A row with another shape gets
	// the HTML of its changed parts, found with Exemplar.
	Fingerprint string

	// Exemplar is the shape of one item (statics and nested structure, no values)
	// from when the range went to stream mode. Every item had
	// its shape then, so a later item whose nested shape differs (an {{if}} inside
	// flipped) is diffed against it to send statics only for the slots that changed.
	// Only its structure is read, never its values, and nothing mutates
	// it. The client holds exactly this shape for every item while
	// the range stays in stream mode: any reshape makes the retained items
	// heterogeneous, so the next render leaves stream mode.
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
	tn.dynamicCount++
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

	old := tn.Dynamics[index]

	// If dynamicCount is stale (0 but slice has non-nil entries, e.g. from struct
	// literal construction), recompute it before updating to maintain the invariant.
	if tn.dynamicCount == 0 && old != nil {
		for _, v := range tn.Dynamics {
			if v != nil {
				tn.dynamicCount++
			}
		}
	}

	tn.Dynamics[index] = value

	// Update count
	if old == nil && value != nil {
		tn.dynamicCount++
	} else if old != nil && value == nil {
		tn.dynamicCount--
	}
}

// GetDynamic retrieves a dynamic value at the given index.
func (tn *TreeNode) GetDynamic(index int) (interface{}, bool) {
	if index < 0 || index >= len(tn.Dynamics) {
		return nil, false
	}
	v := tn.Dynamics[index]
	return v, v != nil
}

// GetDynamics returns the dynamics as a map[string]interface{} for backward compatibility.
// This implements the DynamicsGetter interface from internal/keys package.
// The map is constructed lazily on each call.
func (tn *TreeNode) GetDynamics() map[string]interface{} {
	if tn.dynamicCount == 0 && len(tn.Dynamics) == 0 && tn.AutoKey == "" {
		return nil
	}
	capacity := tn.dynamicCount
	if capacity == 0 {
		capacity = len(tn.Dynamics)
	}
	m := make(map[string]interface{}, capacity+1)
	for i, v := range tn.Dynamics {
		if v != nil {
			m[PositionKey(i)] = v
		}
	}
	if tn.AutoKey != "" {
		m["_k"] = tn.AutoKey
	}
	return m
}

// DynamicLen returns the number of non-nil dynamic entries.
func (tn *TreeNode) DynamicLen() int {
	if tn.dynamicCount > 0 {
		return tn.dynamicCount
	}
	// Fallback: count directly for struct-literal constructed nodes
	count := 0
	for _, v := range tn.Dynamics {
		if v != nil {
			count++
		}
	}
	return count
}

// HasStatics returns true if the node has static parts.
func (tn *TreeNode) HasStatics() bool {
	return len(tn.Statics) > 0
}

// HasDynamics returns true if the node has dynamic content.
func (tn *TreeNode) HasDynamics() bool {
	return tn.DynamicLen() > 0
}

// HasRange returns true if the node represents a range.
func (tn *TreeNode) HasRange() bool {
	return tn.Range != nil
}

// MarshalJSON implements custom JSON marshaling to maintain wire format compatibility.
// The TreeNode is marshaled as a map[string]interface{} with keys:
//   - "s": statics array
//   - "0", "1", "2", etc.: dynamic values at positions
//   - "_k": auto-generated key for range items
//   - "d": range data
//   - "m": metadata
//
// This ensures that the typed TreeNode serializes to the same JSON format as the
// original map[string]interface{} representation.
func (tn *TreeNode) MarshalJSON() ([]byte, error) {
	result := make(map[string]interface{})

	// Add statics if present
	if len(tn.Statics) > 0 {
		result["s"] = tn.Statics
	}

	// Add dynamics — iterate by index, skip nil entries
	for i, v := range tn.Dynamics {
		if v != nil {
			result[PositionKey(i)] = v
		}
	}

	// Add auto-generated key if present
	if tn.AutoKey != "" {
		result["_k"] = tn.AutoKey
	}

	// Add range data if present
	if tn.Range != nil {
		// Omit "d" in stream mode; see RangeStreamState.
		if !tn.Range.IsStreamMode() {
			result["d"] = tn.Range.Items
		}
		// Include statics for range items
		if len(tn.Range.Statics) > 0 {
			result["s"] = tn.Range.Statics
		}
	}

	// Add metadata if present
	if tn.Metadata != nil {
		result["m"] = map[string]interface{}{
			"idKey": tn.Metadata.IDKey,
		}
	}

	return jsonutil.API.Marshal(result)
}

// ToMap converts the TreeNode back to map[string]interface{} format.
// This is useful for gradual migration and interop with existing code.
func (tn *TreeNode) ToMap() map[string]interface{} {
	result := make(map[string]interface{})

	// Add statics
	if len(tn.Statics) > 0 {
		result["s"] = tn.Statics
	}

	// Add dynamics — iterate by index
	for i, v := range tn.Dynamics {
		if v == nil {
			continue
		}
		key := PositionKey(i)
		// Recursively convert nested TreeNodes
		if nestedNode, ok := v.(*TreeNode); ok {
			result[key] = nestedNode.ToMap()
		} else {
			result[key] = v
		}
	}

	// Add auto-generated key
	if tn.AutoKey != "" {
		result["_k"] = tn.AutoKey
	}

	// Add range data
	if tn.Range != nil {
		// Omit "d" in stream mode; see RangeStreamState.
		if !tn.Range.IsStreamMode() {
			// Recursively convert any nested TreeNodes in range items
			convertedItems := make([]interface{}, len(tn.Range.Items))
			for i, item := range tn.Range.Items {
				convertedItems[i] = convertValueToMap(item)
			}
			result["d"] = convertedItems
		}
	}

	// Add metadata
	if tn.Metadata != nil {
		result["m"] = map[string]interface{}{
			"idKey": tn.Metadata.IDKey,
		}
	}

	return result
}

// convertValueToMap recursively converts any *TreeNode pointers in a value to maps.
// This is used to ensure complete conversion in ToMap() for nested structures.
func convertValueToMap(value interface{}) interface{} {
	switch v := value.(type) {
	case *TreeNode:
		// Convert TreeNode to map
		return v.ToMap()
	case map[string]interface{}:
		// Recursively convert any TreeNodes in the map
		result := make(map[string]interface{}, len(v))
		for key, val := range v {
			result[key] = convertValueToMap(val)
		}
		return result
	case []interface{}:
		// Recursively convert any TreeNodes in slices
		result := make([]interface{}, len(v))
		for i, val := range v {
			result[i] = convertValueToMap(val)
		}
		return result
	default:
		// Return other types as-is
		return value
	}
}
