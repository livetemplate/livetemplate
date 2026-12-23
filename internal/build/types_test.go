package build

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestNewTreeNode tests TreeNode constructor.
func TestNewTreeNode(t *testing.T) {
	node := NewTreeNode()

	if node == nil {
		t.Fatal("NewTreeNode() should not return nil")
	}

	if node.Dynamics != nil {
		t.Error("Dynamics slice should be nil (lazy-initialized)")
	}

	if len(node.Statics) != 0 {
		t.Error("Statics should be empty")
	}

	// Verify SetDynamic lazy-inits the slice
	node.SetDynamic(0, "value")
	if node.Dynamics == nil {
		t.Error("Dynamics slice should be initialized after SetDynamic")
	}
}

// TestNewTreeNodeWithStatics tests TreeNode constructor with statics.
func TestNewTreeNodeWithStatics(t *testing.T) {
	statics := []string{"<div>", "</div>"}
	node := NewTreeNodeWithStatics(statics)

	if node == nil {
		t.Fatal("NewTreeNodeWithStatics() should not return nil")
	}

	if !reflect.DeepEqual(node.Statics, statics) {
		t.Errorf("Statics = %v, want %v", node.Statics, statics)
	}

	if node.Dynamics != nil {
		t.Error("Dynamics slice should be nil (lazy-initialized)")
	}

	// Verify SetDynamic lazy-inits the slice
	node.SetDynamic(0, "value")
	if node.Dynamics == nil {
		t.Error("Dynamics slice should be initialized after SetDynamic")
	}
}

// TestTreeNode_SetDynamic tests setting dynamic values.
func TestTreeNode_SetDynamic(t *testing.T) {
	node := NewTreeNode()
	node.SetDynamic(0, "value1")
	node.SetDynamic(1, "value2")

	if node.Dynamics[0] != "value1" {
		t.Errorf("Dynamics[0] = %v, want 'value1'", node.Dynamics[0])
	}

	if node.Dynamics[1] != "value2" {
		t.Errorf("Dynamics[1] = %v, want 'value2'", node.Dynamics[1])
	}
}

// TestTreeNode_GetDynamic tests getting dynamic values.
func TestTreeNode_GetDynamic(t *testing.T) {
	node := NewTreeNode()
	node.SetDynamic(0, "test-value")

	val, ok := node.GetDynamic(0)
	if !ok {
		t.Error("GetDynamic(0) should return ok=true")
	}
	if val != "test-value" {
		t.Errorf("GetDynamic(0) = %v, want 'test-value'", val)
	}

	_, ok = node.GetDynamic(999)
	if ok {
		t.Error("GetDynamic(999) should return ok=false for non-existent index")
	}
}

// TestTreeNode_HasStatics tests static detection.
func TestTreeNode_HasStatics(t *testing.T) {
	node := NewTreeNode()
	if node.HasStatics() {
		t.Error("Empty node should not have statics")
	}

	node.Statics = []string{"<div>", "</div>"}
	if !node.HasStatics() {
		t.Error("Node with statics should return true")
	}
}

// TestTreeNode_HasDynamics tests dynamic detection.
func TestTreeNode_HasDynamics(t *testing.T) {
	node := NewTreeNode()
	if node.HasDynamics() {
		t.Error("Empty node should not have dynamics")
	}

	node.SetDynamic(0, "value")
	if !node.HasDynamics() {
		t.Error("Node with dynamics should return true")
	}
}

// TestTreeNode_HasRange tests range detection.
func TestTreeNode_HasRange(t *testing.T) {
	node := NewTreeNode()
	if node.HasRange() {
		t.Error("Empty node should not have range")
	}

	node.Range = &RangeData{Items: []interface{}{}}
	if !node.HasRange() {
		t.Error("Node with range should return true")
	}
}

// TestTreeNode_MarshalJSON tests JSON marshaling.
func TestTreeNode_MarshalJSON(t *testing.T) {
	node := &TreeNode{
		Statics:  []string{"<div>", "</div>"},
		Dynamics: []interface{}{"Hello"},
	}
	node.dynamicCount = 1

	data, err := json.Marshal(node)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	// Check expected keys
	if _, hasS := result["s"]; !hasS {
		t.Error("Marshaled JSON should have 's' key")
	}
	if _, has0 := result["0"]; !has0 {
		t.Error("Marshaled JSON should have '0' key")
	}
}

// TestTreeNode_ToMap tests conversion to map.
func TestTreeNode_ToMap(t *testing.T) {
	node := &TreeNode{
		Statics:  []string{"<div>", "</div>"},
		Dynamics: []interface{}{"value"},
	}
	node.dynamicCount = 1

	m := node.ToMap()

	if m["s"] == nil {
		t.Error("Map should have 's' key")
	}
	if m["0"] != "value" {
		t.Errorf("Map['0'] = %v, want 'value'", m["0"])
	}
}

// TestRangeData_Creation tests RangeData constructor.
func TestRangeData_Creation(t *testing.T) {
	items := []interface{}{"item1", "item2"}
	statics := []string{"<li>", "</li>"}

	rd := NewRangeData(items, statics)

	if rd == nil {
		t.Fatal("NewRangeData should not return nil")
	}

	if len(rd.Items) != 2 {
		t.Errorf("Items length = %d, want 2", len(rd.Items))
	}

	if !reflect.DeepEqual(rd.Statics, statics) {
		t.Errorf("Statics = %v, want %v", rd.Statics, statics)
	}
}

// TestTreeMetadata_Creation tests TreeMetadata constructor.
func TestTreeMetadata_Creation(t *testing.T) {
	meta := NewTreeMetadata("id")

	if meta == nil {
		t.Fatal("NewTreeMetadata should not return nil")
	}

	if meta.IDKey != "id" {
		t.Errorf("IDKey = %v, want 'id'", meta.IDKey)
	}
}

// Items==nil && StreamState!=nil emits {} not {"d": null}.
func TestTreeNode_MarshalJSON_OmitsD_StreamMode(t *testing.T) {
	node := &TreeNode{
		Range: &RangeData{
			Items: nil,
			StreamState: &RangeStreamState{
				Keys:        []string{"k1"},
				Hashes:      []uint64{0x1},
				Fingerprint: "fp",
			},
		},
	}

	data, err := json.Marshal(node)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if _, hasD := result["d"]; hasD {
		t.Errorf("Stream-mode tree should NOT have 'd' key, got %v", result)
	}
}

func TestTreeNode_MarshalJSON_EmitsD_RowsMode(t *testing.T) {
	node := &TreeNode{
		Range: &RangeData{
			Items: []interface{}{"item1"},
		},
	}

	data, err := json.Marshal(node)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if _, hasD := result["d"]; !hasD {
		t.Errorf("Rows-mode tree should have 'd' key, got %v", result)
	}
}

// TestTreeNode_ToMap_OmitsD_StreamMode mirrors MarshalJSON_OmitsD_StreamMode for ToMap.
func TestTreeNode_ToMap_OmitsD_StreamMode(t *testing.T) {
	node := &TreeNode{
		Range: &RangeData{
			Items: nil,
			StreamState: &RangeStreamState{
				Keys: []string{"k1"},
			},
		},
	}

	m := node.ToMap()

	if _, hasD := m["d"]; hasD {
		t.Errorf("Stream-mode tree's ToMap() should NOT have 'd' key, got %v", m)
	}
}

// TestTreeNode_ToMap_EmitsD_RowsMode mirrors MarshalJSON_EmitsD_RowsMode for ToMap.
func TestTreeNode_ToMap_EmitsD_RowsMode(t *testing.T) {
	node := &TreeNode{
		Range: &RangeData{
			Items: []interface{}{"item1"},
		},
	}

	m := node.ToMap()

	if _, hasD := m["d"]; !hasD {
		t.Errorf("Rows-mode tree's ToMap() should have 'd' key, got %v", m)
	}
}

// TestTreeNode_MarshalJSON_PreservesStatics_StreamMode guards against tying
// "s" emission to "d" emission: stream-mode trees omit "d" but must still
// emit "s" so the client can render items from cached statics.
func TestTreeNode_MarshalJSON_PreservesStatics_StreamMode(t *testing.T) {
	node := &TreeNode{
		Range: &RangeData{
			Items:   nil,
			Statics: []string{"<li>", "</li>"},
			StreamState: &RangeStreamState{
				Keys: []string{"k1"},
			},
		},
	}

	data, err := json.Marshal(node)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if _, hasD := result["d"]; hasD {
		t.Errorf("Stream-mode tree should NOT have 'd' key, got %v", result)
	}
	if _, hasS := result["s"]; !hasS {
		t.Errorf("Stream-mode tree SHOULD have 's' key for cached client statics, got %v", result)
	}
}

// Boundary case: Items==nil && StreamState==nil (rows-empty) — the omit
// guard must NOT fire here; pre-Phase-1 wire output emitted "d": null and
// that behaviour is preserved.
func TestTreeNode_MarshalJSON_EmitsNullD_RowsEmptyMode(t *testing.T) {
	node := &TreeNode{
		Range: &RangeData{Items: nil},
	}

	data, err := json.Marshal(node)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	v, hasD := result["d"]
	if !hasD {
		t.Errorf("Rows-empty tree should still have 'd' key (preserves prior behaviour), got %v", result)
	}
	if v != nil {
		t.Errorf("Rows-empty 'd' should be null, got %v (%T)", v, v)
	}
}

// IsStreamMode covers the 2x2 grid of (Items present/nil) x (StreamState
// present/nil); only Items==nil && StreamState!=nil counts as stream mode.
func TestRangeData_IsStreamMode(t *testing.T) {
	tests := []struct {
		name string
		rd   *RangeData
		want bool
	}{
		{"nil receiver", nil, false},
		{"rows non-empty", &RangeData{Items: []interface{}{"x"}}, false},
		{"rows empty", &RangeData{Items: nil}, false},
		{"stream mode", &RangeData{Items: nil, StreamState: &RangeStreamState{Keys: []string{"k"}}}, true},
		{"transitional both set (illegal but defensive)", &RangeData{Items: []interface{}{"x"}, StreamState: &RangeStreamState{}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.rd.IsStreamMode(); got != tt.want {
				t.Errorf("IsStreamMode() = %v, want %v", got, tt.want)
			}
		})
	}
}

// ToMap parallel of EmitsNullD_RowsEmptyMode. ToMap pre-Phase-1 emits
// "d": [] (not "d": null) because of the convertedItems := make(...) deep-
// convert path — that pre-existing shape is preserved by the omit guard.
func TestTreeNode_ToMap_EmitsEmptyD_RowsEmptyMode(t *testing.T) {
	node := &TreeNode{
		Range: &RangeData{Items: nil},
	}

	m := node.ToMap()

	v, hasD := m["d"]
	if !hasD {
		t.Errorf("Rows-empty ToMap should still have 'd' key, got %v", m)
	}
	items, ok := v.([]interface{})
	if !ok {
		t.Fatalf("Rows-empty ToMap 'd' should be []interface{}, got %T (%v)", v, v)
	}
	if len(items) != 0 {
		t.Errorf("Rows-empty ToMap 'd' should be empty slice, got len=%d", len(items))
	}
}
