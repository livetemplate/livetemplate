package build

import (
	"testing"
)

// Benchmark helpers

func createTestTree(depth, breadth int) *TreeNode {
	if depth == 0 {
		return NewTreeNodeWithStatics([]string{"<span>", "</span>"})
	}

	statics := make([]string, breadth+1)
	statics[0] = "<div>"
	for i := 1; i < breadth; i++ {
		statics[i] = ""
	}
	statics[breadth] = "</div>"

	node := NewTreeNodeWithStatics(statics)
	for i := 0; i < breadth; i++ {
		node.SetDynamic(i, createTestTree(depth-1, breadth))
	}

	return node
}

// TreeNode operations

func BenchmarkTreeNodeCreation(b *testing.B) {
	tests := []struct {
		name    string
		depth   int
		breadth int
	}{
		{"flat", 1, 5},
		{"nested-small", 3, 3},
		{"nested-medium", 4, 3},
		{"nested-large", 5, 3},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = createTestTree(tt.depth, tt.breadth)
			}
		})
	}
}

func BenchmarkTreeNodeMarshalJSON(b *testing.B) {
	tests := []struct {
		name    string
		depth   int
		breadth int
	}{
		{"flat", 1, 5},
		{"nested-small", 3, 3},
		{"nested-medium", 4, 3},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			tree := createTestTree(tt.depth, tt.breadth)
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_, err := tree.MarshalJSON()
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Additional TreeNode operations

func BenchmarkTreeNodeClone(b *testing.B) {
	tests := []struct {
		name    string
		depth   int
		breadth int
	}{
		{"flat", 1, 5},
		{"nested-small", 3, 3},
		{"nested-medium", 4, 3},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			tree := createTestTree(tt.depth, tt.breadth)
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = tree.Clone()
			}
		})
	}
}

func BenchmarkTreeNodeToMap(b *testing.B) {
	tests := []struct {
		name    string
		depth   int
		breadth int
	}{
		{"flat", 1, 5},
		{"nested-small", 3, 3},
		{"nested-medium", 4, 3},
	}

	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			tree := createTestTree(tt.depth, tt.breadth)
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = tree.ToMap()
			}
		})
	}
}

func BenchmarkGenerateRandomID(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = GenerateRandomID()
	}
}
