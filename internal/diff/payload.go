package diff

import (
	"slices"

	"github.com/livetemplate/livetemplate/internal/build"
)

// allValues encodes each value of a row for a ["u"], with "" for an empty slot.
// The slot keySlot is left out when it is a text. known is a row whose HTML the
// client has, and a part goes with its HTML only where it differs from known.
func allValues(dynamics []interface{}, keySlot int, known *TreeNode) map[string]interface{} {
	payload := make(map[string]interface{}, len(dynamics))
	for i, val := range dynamics {
		if _, isNode := val.(*TreeNode); i == keySlot && !isNode {
			continue
		}
		knownValue, _ := known.GetDynamic(i)
		payload[build.PositionKey(i)] = valueAgainst(val, knownValue)
	}
	return payload
}

// valueAgainst encodes one value. The client merges a part into the one it has,
// so a slot that is empty now goes as "", or the old text stays.
func valueAgainst(value, known interface{}) interface{} {
	node, ok := value.(*TreeNode)
	switch {
	case value == nil:
		return ""
	case !ok:
		return value
	}
	knownNode, ok := known.(*TreeNode)
	if !ok || knownNode.Range != nil || node.Range != nil || !slices.Equal(knownNode.Statics, node.Statics) {
		return node
	}
	out := make(map[string]interface{}, len(node.Dynamics))
	for i, v := range node.Dynamics {
		knownValue, _ := knownNode.GetDynamic(i)
		out[build.PositionKey(i)] = valueAgainst(v, knownValue)
	}
	return out
}

// holdsHTML reports static HTML in the changes of a row. The operations of an
// inner list are not looked at: they bring only the HTML that they may bring,
// because an inner list that must go in full is no list of operations.
func holdsHTML(changes interface{}) bool {
	m, ok := changes.(map[string]interface{})
	if !ok {
		return false
	}
	for k, v := range m {
		if k == "s" || holdsHTML(v) {
			return true
		}
	}
	return false
}
