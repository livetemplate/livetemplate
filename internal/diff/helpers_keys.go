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

// GetItemKey extracts the key from a range item using the statics structure.
func GetItemKey(item interface{}, statics []string) (string, bool) {
	return getItemKeyWithPos(item, keyPosition(statics))
}

// getItemKeyWithPos extracts the key using pre-computed key position.
func getItemKeyWithPos(item interface{}, keyPos int) (string, bool) {
	itemNode, ok := item.(*TreeNode)
	if !ok {
		return "", false
	}

	if itemNode.AutoKey != "" {
		return itemNode.AutoKey, true
	}

	if keyPos >= 0 {
		if key, exists := itemNode.GetDynamic(keyPos); exists {
			if keyStr, ok := key.(string); ok {
				// The key goes into an operation as html/template wrote it
				// (a&#34;b). Only the browser decodes it, with its own parser.
				return keyStr, true
			}
			if hasNoText(key) {
				return "", true // Build leaves out a whole key that is empty
			}
		}
	}

	return keys.GenerateItemHashFromSlice(itemNode.Dynamics), true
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
