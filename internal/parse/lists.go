package parse

import (
	"strconv"
	"strings"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/codeplace"
	"github.com/livetemplate/livetemplate/internal/keys"
)

// maxListRules is how many decisions of lists n and k a record has. A table can
// have thousands of lists in its rows.
const maxListRules = 2000

// ListRule is what a rule of list n or k said about one {{range}}. At is the path
// of its slot, with the keys of the rows: 2["3"].1.
type ListRule struct {
	Rule, At, Because string
	Code              codeplace.Place
}

// ruled keeps a decision with the node that the {{range}} gave. The path of the node
// is known only at the end, because a row gets its key after the lists in it. number
// takes the place of # in because.
func (n *notes) ruled(node *TreeNode, rule, because string, number int) {
	if n != nil {
		n.rules[node] = append(n.rules[node], ListRule{Rule: rule, Because: strings.Replace(because, "#", strconv.Itoa(number), 1), Code: codeplace.Caller(1)})
	}
}

// listRules gives the decisions in the order of the page.
func (n *notes) listRules(tree *TreeNode) (list []ListRule, leftOut int) {
	var walk func(node *TreeNode, path string)
	walk = func(node *TreeNode, path string) {
		for _, d := range n.rules[node] {
			if len(list) >= maxListRules {
				leftOut++
				continue
			}
			d.At = path
			list = append(list, d)
		}
		if node.HasRange() {
			for _, row := range node.Range.Items {
				row := row.(*TreeNode)
				walk(row, path+keys.Step(row.RowKey(node.Metadata.IDKey)))
			}
			return
		}
		for i, v := range node.Dynamics {
			if nested, ok := v.(*TreeNode); ok {
				walk(nested, keys.Slot(path, build.PositionKey(i)))
			}
		}
	}
	walk(tree, "")
	return list, leftOut
}
