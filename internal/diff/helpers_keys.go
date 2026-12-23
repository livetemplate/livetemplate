package diff

import (
	"slices"

	"github.com/livetemplate/livetemplate/internal/keys"
)

// keyPosition returns the slot that has the key of a row, or -1.
func keyPosition(statics []string) int {
	if i, _, ok := keys.FindKeyAttr(statics); ok {
		return i
	}
	return -1
}

// rowKey returns the key of a row, whose slot keyPosition gives.
func rowKey(row *TreeNode, slot int) string {
	if row.AutoKey != "" {
		return row.AutoKey
	}
	if slot >= 0 {
		if v, ok := row.GetDynamic(slot); ok {
			if key, ok := v.(string); ok {
				// The key goes into an operation as html/template wrote it
				// (a&#34;b). Only the browser decodes it, with its own parser.
				return key
			}
			if hasNoText(v) {
				return "" // Build leaves out a whole key that is empty
			}
		}
	}
	return keys.GenerateItemHashFromSlice(row.Dynamics)
}

// hasNoText reports a nested node that writes nothing.
func hasNoText(v interface{}) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case *TreeNode:
		return !v.HasRange() && !slices.ContainsFunc(v.Statics, func(s string) bool { return s != "" }) &&
			!slices.ContainsFunc(v.Dynamics, func(d interface{}) bool { return !hasNoText(d) })
	}
	return false
}
