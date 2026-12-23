// Package generators provides random data generation for fuzz testing.
package generators

import (
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
)

// FieldType represents the type of a state field.
type FieldType int

const (
	FieldString FieldType = iota
	FieldInt
	FieldBool
	FieldFloat
	FieldPointer
	FieldMap
)

// SliceShape describes the expected shape of a slice field.
type SliceShape struct {
	ItemShape *StateShape
	MinLen    int
	MaxLen    int
}

// StateShape describes the expected structure of state data.
type StateShape struct {
	Fields map[string]FieldType
	Slices map[string]SliceShape
	Nested map[string]*StateShape
}

// DefaultStateShape returns a common state shape for todo-like applications.
func DefaultStateShape() *StateShape {
	return &StateShape{
		Fields: map[string]FieldType{
			"Title":    FieldString,
			"Count":    FieldInt,
			"ShowMenu": FieldBool,
			"Status":   FieldString,
		},
		Slices: map[string]SliceShape{
			"Items": {
				ItemShape: &StateShape{
					Fields: map[string]FieldType{
						"ID":       FieldString,
						"Text":     FieldString,
						"Complete": FieldBool,
						"Priority": FieldString,
					},
				},
				MinLen: 0,
				MaxLen: 10,
			},
		},
		Nested: map[string]*StateShape{
			"User": {
				Fields: map[string]FieldType{
					"Name":   FieldString,
					"Email":  FieldString,
					"Active": FieldBool,
				},
			},
		},
	}
}

// RangeHeavyStateShape returns a state shape optimized for testing range operations.
// MinLen is 0 to test empty↔items transitions (oracle hardened to support this).
func RangeHeavyStateShape() *StateShape {
	return &StateShape{
		Fields: map[string]FieldType{
			"Title": FieldString,
		},
		Slices: map[string]SliceShape{
			"Items": {
				ItemShape: &StateShape{
					Fields: map[string]FieldType{
						"ID":   FieldString,
						"Text": FieldString,
					},
				},
				MinLen: 0, // ENABLED: tests empty→items transitions
				MaxLen: 20,
			},
			"Tags": {
				ItemShape: &StateShape{
					Fields: map[string]FieldType{
						"ID":    FieldString,
						"Label": FieldString,
						"Color": FieldString,
					},
				},
				MinLen: 0, // ENABLED: tests empty→items transitions
				MaxLen: 10,
			},
		},
	}
}

// sorted gives the names in a fixed order. Rapid can repeat and shorten a
// failure only when each run draws the values in the same order.
func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// GenStateSimple generates state using standard library rand (not rapid).
// Useful for non-property-based tests.
func GenStateSimple(rng *rand.Rand, shape *StateShape) map[string]any {
	return genStateSimple(rng, shape, 0)
}

func genStateSimple(rng *rand.Rand, shape *StateShape, depth int) map[string]any {
	state := make(map[string]any)

	// Generate fields
	for _, name := range sorted(shape.Fields) {
		state[name] = genFieldValueSimple(rng, shape.Fields[name], name)
	}

	// Generate slices
	for _, name := range sorted(shape.Slices) {
		sshape := shape.Slices[name]
		length := sshape.MinLen + rng.Intn(sshape.MaxLen-sshape.MinLen+1)
		items := make([]map[string]any, length)
		for i := 0; i < length; i++ {
			items[i] = genStateSimple(rng, sshape.ItemShape, depth+1)
			// Ensure unique ID
			items[i]["ID"] = fmt.Sprintf("item-%d-%d", depth, i)
		}
		state[name] = items
	}

	// Generate nested
	for _, name := range sorted(shape.Nested) {
		state[name] = genStateSimple(rng, shape.Nested[name], depth+1)
	}

	return state
}

func genFieldValueSimple(rng *rand.Rand, ftype FieldType, name string) any {
	switch ftype {
	case FieldString:
		return genStringValueSimple(rng, name)
	case FieldInt:
		return rng.Intn(100)
	case FieldBool:
		return rng.Float32() > 0.5
	case FieldFloat:
		return rng.Float64() * 100
	case FieldPointer:
		if rng.Float32() > 0.5 {
			return nil
		}
		return genStringValueSimple(rng, name)
	default:
		return nil
	}
}

// genStringValueSimple is the standard-rand counterpart of genStringValue.
// Both must produce values from the same domain shapes so property-based
// (rapid) and example-based (rand) tests exercise the same string variety.
func genStringValueSimple(rng *rand.Rand, name string) string {
	switch name {
	case "ID":
		const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
		b := make([]byte, 4)
		for i := range b {
			b[i] = alphabet[rng.Intn(len(alphabet))]
		}
		return "item-" + string(b)
	case "Title", "Name", "Text", "Label":
		words := []string{"todo", "task", "item", "work", "project", "feature", "bug", "test"}
		n := 1 + rng.Intn(3)
		parts := make([]string, n)
		for i := 0; i < n; i++ {
			parts[i] = words[rng.Intn(len(words))]
		}
		return strings.Join(parts, " ")
	case "Email":
		const lower = "abcdefghijklmnopqrstuvwxyz"
		b := make([]byte, 6)
		for i := range b {
			b[i] = lower[rng.Intn(len(lower))]
		}
		return string(b) + "@example.com"
	case "Status":
		opts := []string{"active", "inactive", "pending", "complete"}
		return opts[rng.Intn(len(opts))]
	case "Priority":
		opts := []string{"low", "medium", "high"}
		return opts[rng.Intn(len(opts))]
	case "Color":
		opts := []string{"red", "green", "blue", "yellow", "purple"}
		return opts[rng.Intn(len(opts))]
	default:
		words := []string{"todo", "task", "item", "work", "project"}
		return words[rng.Intn(len(words))]
	}
}

// GenItemSimple generates a single item using standard rand.
func GenItemSimple(rng *rand.Rand, shape *StateShape) map[string]any {
	item := genStateSimple(rng, shape, 0)
	item["ID"] = fmt.Sprintf("item-%d", rng.Intn(10000))
	return item
}

// GenPermutationSimple generates a permutation using standard rand.
func GenPermutationSimple(rng *rand.Rand, length int) []int {
	perm := make([]int, length)
	for i := range perm {
		perm[i] = i
	}
	rng.Shuffle(length, func(i, j int) {
		perm[i], perm[j] = perm[j], perm[i]
	})
	return perm
}
