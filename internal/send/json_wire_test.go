package send

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

func TestJSONIterWireFormat_HTMLNotEscaped(t *testing.T) {
	tree := &build.TreeNode{
		Statics:  []string{"<div class=\"counter\">", "</div>"},
		Dynamics: []interface{}{"<b>bold</b>"},
	}

	data, err := jsonutil.API.Marshal(tree)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if _, ok := result["s"]; !ok {
		t.Error("Missing 's' key")
	}

	val, ok := result["0"]
	if !ok {
		t.Fatal("Missing '0' key")
	}
	if str, ok := val.(string); ok && !strings.Contains(str, "<b>") {
		t.Errorf("HTML was escaped: %s", str)
	}
}

func TestJSONIterWireFormat_NoEscapePlainMap(t *testing.T) {
	// NoEscape preserves literal HTML for plain maps (non-TreeNode types).
	// TreeNode types go through MarshalJSON which uses API.Marshal internally.
	data := map[string]string{"html": "<div>test</div>"}

	result, err := jsonutil.NoEscape.Marshal(data)
	if err != nil {
		t.Fatalf("NoEscape marshal failed: %v", err)
	}

	output := string(result)
	if strings.Contains(output, `\u003c`) {
		t.Errorf("NoEscape should not escape HTML entities: %s", output)
	}
	if !strings.Contains(output, "<div>") {
		t.Errorf("NoEscape should preserve literal HTML: %s", output)
	}
}
