package diff

import (
	"slices"

	"github.com/livetemplate/livetemplate/internal/build"
)

// allValues encodes each value of a row for a ["u"]: "" for an empty slot, and a
// part without its HTML. The slot keySlot is left out when it is a text. known is
// a row whose HTML the client has, or nil when all rows have the same HTML. A
// part keeps its HTML where it differs from known.
func allValues(dynamics []interface{}, keySlot int, known *TreeNode) map[string]interface{} {
	payload := make(map[string]interface{}, len(dynamics))
	for i, val := range dynamics {
		if _, isNode := val.(*TreeNode); i == keySlot && !isNode {
			continue
		}
		fieldKey := build.PositionKey(i)
		switch v := val.(type) {
		case nil:
			payload[fieldKey] = ""
		case *TreeNode:
			if known == nil {
				payload[fieldKey] = withoutStatics(v)
			} else {
				knownSlot, _ := known.GetDynamic(i)
				payload[fieldKey] = prepareAgainst(v, knownSlot)
			}
		default:
			payload[fieldKey] = v
		}
	}
	return payload
}

// withoutStatics encodes a nested node whose statics the client has. The client
// merges it, so a slot that is empty now goes as "", or the old text stays.
func withoutStatics(node *TreeNode) interface{} {
	if node.HasRange() {
		return &TreeNode{AutoKey: node.AutoKey, Range: &RangeData{Items: node.Range.Items}, Metadata: node.Metadata}
	}
	out := make(map[string]interface{}, len(node.Dynamics))
	for i, v := range node.Dynamics {
		key := build.PositionKey(i)
		switch child := v.(type) {
		case nil:
			out[key] = ""
		case *TreeNode:
			out[key] = withoutStatics(child)
		default:
			out[key] = child
		}
	}
	return out
}

// prepareAgainst encodes a reshaped item's nested node for a ["u"]: where ref (the
// exemplar's matching slot) is a node with the same own statics, the client already
// has them, so they're stripped and its children compared in turn; anywhere else
// the shape is new to the client and goes with its statics.
func prepareAgainst(node *TreeNode, ref interface{}) interface{} {
	refNode, ok := ref.(*TreeNode)
	if !ok || refNode.Range != nil || node.Range != nil || !slices.Equal(refNode.Statics, node.Statics) {
		return node
	}
	out := make(map[string]interface{}, len(node.Dynamics))
	for i, v := range node.Dynamics {
		key := build.PositionKey(i)
		switch child := v.(type) {
		case nil:
			out[key] = ""
		case *TreeNode:
			refChild, _ := refNode.GetDynamic(i)
			out[key] = prepareAgainst(child, refChild)
		default:
			out[key] = child
		}
	}
	return out
}

// containsUnexplainedStatics reports statics anywhere in a ["u"] payload (an "s"
// key at any depth, including in nested range-op arrays), except those a nested
// range's ["u"] legitimately carries: inside a nested node of its payload, where
// an inner item's {{if}} flipped. An inner ["u"]'s own item-level "s", statics in
// nested inserts, and statics outside any range op still count.
func containsUnexplainedStatics(v interface{}) bool {
	switch val := v.(type) {
	case map[string]interface{}:
		if _, ok := val["s"]; ok {
			return true
		}
		for _, e := range val {
			if containsUnexplainedStatics(e) {
				return true
			}
		}
	case []interface{}:
		for _, e := range val {
			op, ok := e.([]interface{})
			if !ok || len(op) < 3 {
				if containsUnexplainedStatics(e) {
					return true
				}
				continue
			}
			// A ["u"] whose payload isn't a map is malformed; it gets the full
			// check below, so any statics in it keep the full-range replace.
			if p, ok := op[2].(map[string]interface{}); ok && op[0] == "u" {
				if nestedUpdateHasUnexplainedStatics(p) {
					return true
				}
				continue
			}
			if containsUnexplainedStatics(op) {
				return true
			}
		}
	}
	return false
}

// nestedUpdateHasUnexplainedStatics checks a nested range's ["u"] payload: its own
// item-level "s" counts; statics inside its nested nodes don't, but range ops
// nested deeper are checked again by the same rules.
func nestedUpdateHasUnexplainedStatics(payload map[string]interface{}) bool {
	if _, ok := payload["s"]; ok {
		return true
	}
	var walk func(v interface{}) bool
	walk = func(v interface{}) bool {
		switch val := v.(type) {
		case map[string]interface{}:
			for k, e := range val {
				if k != "s" && walk(e) {
					return true
				}
			}
		case []interface{}:
			// Range ops nested deeper follow the same rules. Any other list is
			// a new range's item list, part of a node whose shape is new, so its
			// statics are ones the client has never had: it is skipped on purpose.
			if isRangeOps(val) {
				return containsUnexplainedStatics(val)
			}
		}
		return false
	}
	for _, e := range payload {
		if walk(e) {
			return true
		}
	}
	return false
}

// isRangeOps reports whether v is a list of range ops (["u", …], ["i", …], …)
// rather than a range's item list: its first entry is a list led by an op code.
func isRangeOps(v []interface{}) bool {
	if len(v) == 0 {
		return false
	}
	op, ok := v[0].([]interface{})
	if !ok || len(op) == 0 {
		return false
	}
	code, _ := op[0].(string)
	return slices.Contains([]string{"r", "u", "i", "a", "p", "o"}, code)
}
