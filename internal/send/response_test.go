package send

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
)

// TestResponseMetadata_JSONMarshaling tests metadata JSON structure.
func TestResponseMetadata_JSONMarshaling(t *testing.T) {
	meta := &ResponseMetadata{
		Success: true,
		Errors: map[string]string{
			"email": "Invalid format",
		},
		Action: "submit",
	}

	bytes, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal(bytes, &decoded); err != nil {
		t.Fatalf("Expected valid JSON, got error: %v", err)
	}

	if decoded["success"] != true {
		t.Error("Expected success field")
	}

	if decoded["errors"] == nil {
		t.Error("Expected errors field")
	}

	if decoded["action"] != "submit" {
		t.Error("Expected action field")
	}
}

// TestResponseMetadata_OmitEmpty tests that empty action is omitted.
func TestResponseMetadata_OmitEmpty(t *testing.T) {
	meta := &ResponseMetadata{
		Success: false,
		Errors:  map[string]string{"field": "error"},
		Action:  "", // Empty action
	}

	bytes, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	jsonStr := string(bytes)
	if strings.Contains(jsonStr, `"action"`) {
		t.Error("Expected empty action to be omitted from JSON")
	}
}

// TestUpdateResponse_JSONStructure tests the complete response structure.
func TestUpdateResponse_JSONStructure(t *testing.T) {
	tree := &build.TreeNode{Statics: []string{"<div>", "</div>"}, Dynamics: []any{"value"}}
	meta := &ResponseMetadata{Success: true, Errors: map[string]string{}, Action: "test"}
	title := "A title"
	bytes, _, err := Encode(tree, Cause{Reply: meta, Answers: 3, Reset: []string{"note"}, Push: &[]PushedEvent{{To: "a", Event: "b", Data: 1}}, Read: []string{"name"}, Uploads: true, Order: 9, Page: "p", Place: 3, Address: "/a"}, Outside{Title: &title, Tags: Tags{"html": {"lang": &title, "dir": nil}}}, 7)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	// Verify JSON structure has both tree and meta at top level
	var decoded map[string]interface{}
	if err := json.Unmarshal(bytes, &decoded); err != nil {
		t.Fatalf("Expected valid JSON, got error: %v", err)
	}

	if decoded["tree"] == nil {
		t.Error("Expected 'tree' at top level")
	}

	if decoded["meta"] == nil {
		t.Error("Expected 'meta' at top level")
	}

	// Encode writes each field of UpdateResponse, and no other field.
	fields := reflect.TypeFor[UpdateResponse]()
	for i := range fields.NumField() {
		name, _, _ := strings.Cut(fields.Field(i).Tag.Get("json"), ",")
		if decoded[name] == nil {
			t.Errorf("the message has no field %q: %s", name, bytes)
		}
	}
	if len(decoded) != fields.NumField() {
		t.Errorf("the message has other fields: %s", bytes)
	}
}

func TestResponseMetadata_CapabilitiesOmittedWhenNil(t *testing.T) {
	meta := &ResponseMetadata{
		Success: true,
		Errors:  map[string]string{},
	}

	bytes, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	jsonStr := string(bytes)
	if strings.Contains(jsonStr, `"capabilities"`) {
		t.Error("Expected nil capabilities to be omitted from JSON")
	}
}

func TestResponseMetadata_CapabilitiesIncludedWhenSet(t *testing.T) {
	meta := &ResponseMetadata{
		Success:      true,
		Errors:       map[string]string{},
		Capabilities: []string{"change"},
	}

	bytes, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal(bytes, &decoded); err != nil {
		t.Fatalf("Expected valid JSON, got error: %v", err)
	}

	caps, ok := decoded["capabilities"].([]interface{})
	if !ok {
		t.Fatal("Expected capabilities to be an array")
	}

	if len(caps) != 1 || caps[0] != "change" {
		t.Errorf("Expected capabilities=[\"change\"], got %v", caps)
	}
}

func TestResponseMetadata_AttributesOmittedWhenNil(t *testing.T) {
	meta := &ResponseMetadata{
		Success: true,
		Errors:  map[string]string{},
	}

	bytes, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	if strings.Contains(string(bytes), `"attributes"`) {
		t.Error("Expected nil attributes to be omitted from JSON")
	}
}

// Attributes is additive: a metadata object carrying it must still decode the
// same for every existing field, so an older client that ignores the key is
// unaffected.
func TestResponseMetadata_AttributesIncludedWhenSet(t *testing.T) {
	meta := &ResponseMetadata{
		Success:      true,
		Errors:       map[string]string{},
		Capabilities: []string{"change"},
		Attributes:   []string{"lvt-fx:scroll", "lvt-on:click"},
	}

	bytes, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal(bytes, &decoded); err != nil {
		t.Fatalf("Expected valid JSON, got error: %v", err)
	}

	attrs, ok := decoded["attributes"].([]interface{})
	if !ok {
		t.Fatal("Expected attributes to be an array")
	}
	if len(attrs) != 2 || attrs[0] != "lvt-fx:scroll" || attrs[1] != "lvt-on:click" {
		t.Errorf("Expected attributes=[\"lvt-fx:scroll\",\"lvt-on:click\"], got %v", attrs)
	}

	caps, ok := decoded["capabilities"].([]interface{})
	if !ok || len(caps) != 1 || caps[0] != "change" {
		t.Errorf("Expected capabilities to be unchanged by the new field, got %v", decoded["capabilities"])
	}
}
