package diff

import (
	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/keys"
)

// Retain gives the server copy of a new tree. It has hashes in place of most rows and of the
// long texts.
func Retain(tree *build.TreeNode) *build.TreeNode {
	TransitionToStreamMode(tree)
	return tree.WithSums()
}

// TransitionToStreamMode makes each list that keepRule allows small. It visits
// the lists of the page, and never the rows, so a list inside a row that stays
// keeps its rows.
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

// keepRule is list q: can the server copy keep only keys and hashes of the rows?
// It returns the id of the rule that applies, and the row that says no.
func keepRule(rd *build.RangeData) (id string, row int) {
	if rd.StreamState != nil || len(rd.Items) == 0 {
		return "q1", 0
	}
	if rd.HashKeys {
		return "q6", 0
	}
	first := rd.Items[0].(*build.TreeNode)
	for i, item := range rd.Items {
		node := item.(*build.TreeNode)
		// A list whose rows have lists keeps its full rows. Without them, a
		// change of one inner row would send the whole outer row again.
		switch {
		case i > 0 && sameHTML(first, node):
		case hasList(node):
			return "q3", i
		case i > 0:
			return "q4", i
		}
	}
	return "q5", 0
}

// KeptList is how the server copy keeps a list until the next update.
type KeptList struct {
	At            string // the path of its slot
	Rule, Because string // the rule of list q that applies
	Small         bool   // only keys and hashes of the rows
}

// KeptLists returns the lists that TransitionToStreamMode reaches.
func KeptLists(tree *build.TreeNode) (lists []KeptList) {
	var walk func(n *build.TreeNode, at string)
	walk = func(n *build.TreeNode, at string) {
		if rd := n.Range; rd != nil {
			id, row := keepRule(rd)
			l := KeptList{At: at, Rule: id, Small: id == "q5" || id == "q6" || rd.StreamState != nil}
			name := func() string { return "Row " + some(rd.Keys[row:row+1]) }
			switch {
			case l.Rule == "q6":
				l.Because = "The key of each row is a hash of its content."
			case l.Rule == "q5":
				l.Because = "All rows have the same HTML."
			case l.Rule == "q4":
				l.Because = name() + " has other HTML than the first row."
			case l.Rule == "q3":
				l.Because = name() + " has a list."
			case l.Small:
				l.Because = "The copy has only keys and hashes already."
			default:
				l.Because = "The list is empty."
			}
			lists = append(lists, l)
		}
		for i, v := range n.Dynamics {
			if child, ok := v.(*build.TreeNode); ok {
				walk(child, keys.Slot(at, build.PositionKey(i)))
			}
		}
	}
	walk(tree, "")
	return lists
}

// keepSmall replaces the rows of a list by keys and hashes, when keepRule says
// yes. Diff made them already for most lists.
func keepSmall(rd *build.RangeData) {
	next := rd.Next
	if next == nil {
		if id, _ := keepRule(rd); id != "q5" && id != "q6" {
			return
		}
		next = small(rd)
	}
	rd.StreamState, rd.Items, rd.Keys, rd.Next = next, nil, nil, nil
}

// exemplarShape copies the shape of a row: its statics, and the shape of the
// parts in its slots. The slot of a text is empty.
func exemplarShape(node *build.TreeNode) *build.TreeNode {
	out := &build.TreeNode{Statics: node.Statics}
	if len(node.Dynamics) > 0 {
		out.Dynamics = make([]interface{}, len(node.Dynamics))
		for i, v := range node.Dynamics {
			if part, ok := v.(*build.TreeNode); ok {
				out.Dynamics[i] = exemplarShape(part)
			}
		}
	}
	return out
}

// hasList reports a list in a row, at each depth.
func hasList(node *TreeNode) bool {
	if node.Range != nil {
		return true
	}
	for _, v := range node.Dynamics {
		if part, ok := v.(*TreeNode); ok && hasList(part) {
			return true
		}
	}
	return false
}
