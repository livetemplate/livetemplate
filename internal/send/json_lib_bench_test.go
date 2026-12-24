//go:build jsonbench

package send

import (
	stdjson "encoding/json"
	"testing"

	jsonv2 "github.com/go-json-experiment/json"
	gojson "github.com/goccy/go-json"
	jsoniter "github.com/json-iterator/go"
	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/jsonutil"
)

// jsoniterAPI uses the production singleton for accurate benchmarking.
var jsoniterAPI = jsonutil.API

// jsoniterDirect is a separate instance for comparing config overhead.
var jsoniterDirect = jsoniter.ConfigCompatibleWithStandardLibrary

// Test data builders

func simpleTree() *build.TreeNode {
	tn := &build.TreeNode{
		Statics:  []string{"<div class=\"counter\">", "</div>"},
		Dynamics: []interface{}{"42"},
	}
	return tn
}

func nestedTree() *build.TreeNode {
	child := &build.TreeNode{
		Statics:  []string{"<span>", "</span>"},
		Dynamics: []interface{}{"nested value"},
	}
	return &build.TreeNode{
		Statics:  []string{"<div>", "<p>", "</p>", "</div>"},
		Dynamics: []interface{}{child, "static text", "another value"},
	}
}

func rangeTree() *build.TreeNode {
	items := make([]interface{}, 10)
	for i := range items {
		items[i] = &build.TreeNode{
			Dynamics: []interface{}{"item-" + string(rune('0'+i)), "Item Name"},
			AutoKey:  "key-" + string(rune('0'+i)),
		}
	}
	return &build.TreeNode{
		Statics: []string{"<ul>", "</ul>"},
		Range: &build.RangeData{
			Items:   items,
			Statics: []string{`<li data-key="`, `">`, `</li>`},
		},
		Metadata: &build.TreeMetadata{IDKey: "0"},
	}
}

func actionJSON() []byte {
	return []byte(`{"action":"addTodo","data":{"title":"Buy groceries","priority":"high","tags":["food","urgent"]}}`)
}

// =============================================================================
// Unmarshal benchmarks
// =============================================================================

func BenchmarkJSONUnmarshal_TreeNode(b *testing.B) {
	trees := map[string]*build.TreeNode{
		"simple": simpleTree(),
		"nested": nestedTree(),
	}

	for name, tree := range trees {
		data, _ := stdjson.Marshal(tree)

		b.Run(name+"/stdlib", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var tn build.TreeNode
				if err := stdjson.Unmarshal(data, &tn); err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(name+"/jsoniter", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var tn build.TreeNode
				if err := jsoniterAPI.Unmarshal(data, &tn); err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(name+"/gojson", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var tn build.TreeNode
				if err := gojson.Unmarshal(data, &tn); err != nil {
					b.Fatal(err)
				}
			}
		})

		b.Run(name+"/jsonv2", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var tn build.TreeNode
				if err := jsonv2.Unmarshal(data, &tn); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// =============================================================================
// ActionMessage unmarshal (client → server)
// =============================================================================

func BenchmarkJSONUnmarshal_ActionMessage(b *testing.B) {
	data := actionJSON()

	b.Run("stdlib", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			var msg ActionMessage
			if err := stdjson.Unmarshal(data, &msg); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("jsoniter", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			var msg ActionMessage
			if err := jsoniterAPI.Unmarshal(data, &msg); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("gojson", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			var msg ActionMessage
			if err := gojson.Unmarshal(data, &msg); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("jsonv2", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			var msg ActionMessage
			if err := jsonv2.Unmarshal(data, &msg); err != nil {
				b.Fatal(err)
			}
		}
	})
}
