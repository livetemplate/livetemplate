package build

import (
	"errors"
	"hash/maphash"
	"slices"
)

// The server copy has a sum in place of each long text, because core needs an old text only
// to compare it. No sum leaves the process.

// LongText is the length above which a text gets a sum. A short one is cheaper to keep.
const LongText = 128

// TextSum is the length of a text and 128 bits of hash. The seeds are new in each process and
// nobody sees a sum, so nobody can prepare two texts with one sum.
type TextSum struct {
	length        int
	first, second uint64
}

// Seed is for the first half of a sum, and for the hashes of a small list.
var Seed, secondSeed = maphash.MakeSeed(), maphash.MakeSeed()

// SumOf gives the sum of a text.
func SumOf(text string) TextSum {
	return TextSum{len(text), maphash.String(Seed, text), maphash.String(secondSeed, text)}
}

// IsOf reports whether s is the sum of text. Most changes of a text need no hash, or one.
func (s TextSum) IsOf(text string) bool {
	return s.length == len(text) && s.first == maphash.String(Seed, text) && s.second == maphash.String(secondSeed, text)
}

// IsOfBytes is IsOf without a copy of the text.
func (s TextSum) IsOfBytes(text []byte) bool {
	return s.length == len(text) && s.first == maphash.Bytes(Seed, text) && s.second == maphash.Bytes(secondSeed, text)
}

// Hash gives the hash of the text with Seed.
func (s TextSum) Hash() uint64 { return s.first }

// MarshalJSON fails, because a message with a sum would show a wrong text.
func (s TextSum) MarshalJSON() ([]byte, error) {
	return nil, errors.New("internal: a message has the sum of a text")
}

// WithSums gives the tree with sums. It copies only the nodes around a long text, because the
// message and a record of the update can still use the tree.
func (tn *TreeNode) WithSums() *TreeNode {
	kept, _ := withSums(tn)
	return kept.(*TreeNode)
}

// withSums returns false if value has no long text.
func withSums(value any) (kept any, changed bool) {
	switch v := value.(type) {
	case string:
		if len(v) > LongText {
			return SumOf(v), true
		}
	case *TreeNode:
		dynamics, inSlots := allWithSums(v.Dynamics)
		list := v.Range
		var inRows bool
		if list != nil {
			var items []any
			if items, inRows = allWithSums(list.Items); inRows {
				copied := *list
				copied.Items = items
				list = &copied
			}
		}
		if inSlots || inRows { // most nodes have no long text, and get no copy
			out := *v
			out.Dynamics, out.Range = dynamics, list
			return &out, true
		}
	}
	return value, false
}

func allWithSums(values []any) (kept []any, changed bool) {
	kept = values
	for i, value := range values {
		if v, ok := withSums(value); ok {
			if !changed {
				kept, changed = slices.Clone(values), true
			}
			kept[i] = v
		}
	}
	return kept, changed
}
