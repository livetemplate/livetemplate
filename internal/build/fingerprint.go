package build

import (
	"encoding/hex"
	"hash"
	"hash/fnv"
	"strconv"
)

// Pre-allocated byte slices to avoid repeated string→[]byte conversions in the hot path.
var (
	fpSep      = []byte("\x00")
	fpStatPfx  = []byte("s:")
	fpDynPfx   = []byte("d:")
	fpColon    = []byte(":")
	fpTreeOpen = []byte("tree{")
	fpClose    = []byte("}\x00")
	fpRngOpen  = []byte("range{")
	fpRngPfx   = []byte("rs:")
)

// CalculateStaticsFingerprint hashes only the static-template shape: outer
// Statics, nested *TreeNode Statics (recursively), and Range.Statics. It ignores
// scalar dynamic positions entirely — a position holding "x" and a position
// holding nil produce the same hash because both are content, not structure.
//
// Used by the stream-mode range-diff path to detect heterogeneous-template
// items per proposal §5b: items rendering from the same template (sharing
// outer Statics + nested-template shape) are homogeneous; conditional
// branches that swap a scalar for a TreeNode (or vice versa) are not.
//
// Invariant: always returns a non-empty string for non-nil input.
func CalculateStaticsFingerprint(tree *TreeNode) string {
	if tree == nil {
		return ""
	}

	hasher := fnv.New128a()
	hashStatics(tree, hasher)

	return hex.EncodeToString(hasher.Sum(nil))[:16]
}

// hashStatics skips scalar dynamic positions — only nested *TreeNode positions
// contribute to the hash (their statics are recursively included).
func hashStatics(tree *TreeNode, hasher hash.Hash) {
	var intBuf [20]byte

	if tree.HasStatics() {
		hasher.Write(fpStatPfx)
		hasher.Write(strconv.AppendInt(intBuf[:0], int64(len(tree.Statics)), 10))
		hasher.Write(fpColon)
		for _, s := range tree.Statics {
			hasher.Write([]byte(s))
			hasher.Write(fpSep)
		}
	}

	for i, v := range tree.Dynamics {
		nestedTree, ok := v.(*TreeNode)
		if !ok {
			continue
		}
		hasher.Write(fpDynPfx)
		hasher.Write(strconv.AppendInt(intBuf[:0], int64(i), 10))
		hasher.Write(fpColon)
		hasher.Write(fpTreeOpen)
		hashStatics(nestedTree, hasher)
		hasher.Write(fpClose)
	}

	if tree.Range != nil {
		hasher.Write(fpRngOpen)
		if len(tree.Range.Statics) > 0 {
			hasher.Write(fpRngPfx)
			hasher.Write(strconv.AppendInt(intBuf[:0], int64(len(tree.Range.Statics)), 10))
			hasher.Write(fpColon)
			for _, s := range tree.Range.Statics {
				hasher.Write([]byte(s))
				hasher.Write(fpSep)
			}
		}
		hasher.Write(fpClose)
	}
}
