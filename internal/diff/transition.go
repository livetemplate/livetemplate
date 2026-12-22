package diff

import (
	"strconv"
	"strings"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/keys"
)

// TransitionToStreamMode replaces Range.Items with a RangeStreamState
// snapshot for every homogeneous range reachable through the static tree
// (root plus any TreeNode in Dynamics, including conditional and with
// branches). Never descends into Range.Items, keeping nested-range-in-item
// on the legacy path (spec §5a). Caller must hold the lock that protects
// tree. Uses CalculateStaticsFingerprint (not GetStructureFingerprint) —
// the latter falsely classifies [id, "x"] vs [id, nil] as heterogeneous.
func TransitionToStreamMode(tree *build.TreeNode) {
	if tree == nil {
		return
	}
	if tree.HasRange() {
		keepSmall(tree.Range)
	}
	for _, value := range tree.Dynamics {
		node, ok := value.(*build.TreeNode)
		if !ok {
			continue
		}
		TransitionToStreamMode(node)
	}
}

// keepRule is list q: can the server copy keep only a key and a hash of each
// row? It returns the id of the rule that applies, the row that says no, and
// the shape of all rows when the answer is yes.
func keepRule(rd *build.RangeData) (id string, row int, shape string) {
	if rd.StreamState != nil || len(rd.Items) == 0 {
		return "q1", 0, ""
	}
	for i, item := range rd.Items {
		node := item.(*build.TreeNode)
		// A list whose rows have lists keeps its full rows. Without them, a
		// change of one inner row would send the whole outer row again.
		if nodeContainsNestedRange(node) {
			return "q3", i, ""
		}
		switch fp := build.CalculateStaticsFingerprint(node); {
		case i == 0:
			shape = fp
		case fp != shape:
			return "q4", i, ""
		}
	}
	return "q5", 0, shape
}

// KeptList is how the server copy keeps a list until the next update.
type KeptList struct {
	At            string // the path of its slot
	Rule, Because string // the rule of list q that applies
	Small         bool   // only a key and a hash of each row
}

// KeptLists returns the lists that TransitionToStreamMode reaches.
func KeptLists(tree *build.TreeNode) (lists []KeptList) {
	var walk func(n *build.TreeNode, at string)
	walk = func(n *build.TreeNode, at string) {
		if rd := n.Range; rd != nil {
			id, row, _ := keepRule(rd)
			l := KeptList{At: at, Rule: id, Small: id == "q5" || rd.StreamState != nil}
			name := func() string { return "Row " + some(rowKeys(rd.Items[row:row+1], keyPosition(rd.Statics))) }
			switch {
			case l.Rule == "q5":
				l.Because = "All rows have the same HTML."
			case l.Rule == "q4":
				l.Because = name() + " has other HTML than the first row."
			case l.Rule == "q3":
				l.Because = name() + " has a list."
			case l.Small:
				l.Because = "The copy has only a key and a hash of each row already."
			default:
				l.Because = "The list is empty."
			}
			lists = append(lists, l)
		}
		for i, v := range n.Dynamics {
			if child, ok := v.(*build.TreeNode); ok {
				walk(child, strings.TrimPrefix(at+"."+strconv.Itoa(i), "."))
			}
		}
	}
	walk(tree, "")
	return lists
}

// keepSmall replaces the rows of a list by a key and a hash of each, when
// keepRule says yes.
func keepSmall(rd *build.RangeData) {
	id, _, shape := keepRule(rd)
	if id != "q5" {
		return
	}
	hashes := make([]uint64, len(rd.Items))
	for i, item := range rd.Items {
		hashes[i] = keys.ItemHashUint64(item.(*build.TreeNode).Dynamics)
	}
	rd.StreamState = &build.RangeStreamState{
		Keys:        rowKeys(rd.Items, keyPosition(rd.Statics)),
		Hashes:      hashes,
		Fingerprint: shape,
		Exemplar:    exemplarShape(rd.Items[0].(*build.TreeNode)),
	}
	rd.Items = nil
}

// exemplarShape copies only what prepareAgainst reads from an item: its statics,
// whether each slot is empty, text or a nested node, and nested nodes' shapes.
// Values are dropped, so the stream state keeps one item's structure, not its
// content.
func exemplarShape(node *build.TreeNode) *build.TreeNode {
	out := &build.TreeNode{Statics: node.Statics}
	if node.Range != nil {
		out.Range = &build.RangeData{Statics: node.Range.Statics}
	}
	if len(node.Dynamics) > 0 {
		out.Dynamics = make([]interface{}, len(node.Dynamics))
		for i, v := range node.Dynamics {
			switch child := v.(type) {
			case nil:
			case *build.TreeNode:
				out.Dynamics[i] = exemplarShape(child)
			default:
				out.Dynamics[i] = ""
			}
		}
	}
	return out
}

// nodeContainsNestedRange reports whether any TreeNode reachable through node's
// dynamics is a range construct. A range whose items contain nested ranges is
// kept off the stream-mode transition and diffed item-by-item, so a deep edit
// scopes to a nested ["u", key, …] instead of re-sending the branch.
func nodeContainsNestedRange(node *TreeNode) bool {
	if node == nil {
		return false
	}
	for _, d := range node.Dynamics {
		child, ok := d.(*TreeNode)
		if !ok {
			continue
		}
		if child.HasRange() || nodeContainsNestedRange(child) {
			return true
		}
	}
	return false
}
