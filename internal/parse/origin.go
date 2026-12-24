package parse

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"text/template/parse"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/codeplace"
)

// Place is a line of a template file.
type Place struct {
	File string
	Line int
}

func (p Place) String() string { return fmt.Sprintf("%s:%d", p.File, p.Line) }

// Origin is the action that fills a slot, as the developer wrote it. Compile
// notes it before bind and html/template change the node.
type Origin struct {
	Source string  // without the body: {{range .Todos}}
	Place  Place   // in the file that has the action
	Calls  []Place // the calls that brought the action into the page, outermost first
}

// Slot is a place of the tree and the action that filled it.
type Slot struct {
	ID string // the path, with [] for each row: 2[].1
	Origin
}

// Decision is what a rule of Compile said about a page, or about one call.
type Decision struct {
	Rule    string
	At      Place // the call of a rule b, the file of a rule f, or nothing
	Because string
	Code    codeplace.Place
}

func decide(rule, because string, args ...any) Decision {
	return Decision{Rule: rule, Because: fmt.Sprintf(because, args...), Code: codeplace.Caller(1)}
}

// note keeps the origin of an action, if the page needs origins.
func (c *composed) note(n parse.Node, f *file, calls []Place) {
	if c.origins == nil {
		return
	}
	o := &Origin{Calls: calls, Place: Place{File: f.shown()}}
	switch n := n.(type) {
	case *parse.ActionNode:
		o.Source, o.Place.Line = n.String(), n.Line
	case *parse.TemplateNode:
		o.Source, o.Place.Line = n.String(), n.Line
	default:
		b := branchOf(n)
		if b == nil {
			return // it fills no slot
		}
		head := *b
		head.List, head.ElseList = &parse.ListNode{}, nil
		o.Source, o.Place.Line = strings.TrimSuffix(head.String(), "{{end}}"), b.Line
	}
	c.origins[n] = o
}

// after is the origin of the slot for all that follows an action that can end
// the row.
func (o *Origin) after() *Origin {
	if o == nil {
		return nil
	}
	rest := *o
	rest.Source = "after " + o.Source
	return &rest
}

// callsTo returns the calls for the actions of a template that n calls.
func (c *composed) callsTo(n *parse.TemplateNode) []Place {
	o := c.origins[n]
	if o == nil {
		return nil
	}
	return append(slices.Clip(o.Calls), o.Place)
}

// decided keeps a decision about a call. A template can be in the page more than
// once, and its calls then have the same place.
func (c *composed) decided(n *parse.TemplateNode, d Decision) {
	o := c.origins[n]
	if o == nil {
		return
	}
	d.At = o.Place
	if !slices.Contains(c.calls, d) {
		c.calls = append(c.calls, d)
	}
}

// slotID is the path of a slot in the body at path.
func slotID(path string, i int) string {
	if path == "" {
		return build.PositionKey(i)
	}
	return path + "." + build.PositionKey(i)
}

// notes is what the recorder keeps for a record: the page, and what names the slots
// of the finished tree.
type notes struct {
	html   strings.Builder       // what html/template wrote for the live part
	bodies map[*TreeNode]*shape  // of each body
	lists  map[*TreeNode]*Origin // of each list
	rules  map[*TreeNode][]ListRule
}

// slots returns the slots of the tree in the order of the page. Two actions can
// fill one slot: those of two rows with different branches.
func (n *notes) slots(tree *TreeNode) []Slot {
	type key struct {
		id string
		*Origin
	}
	var list []Slot
	seen := map[key]bool{}
	var walk func(node *TreeNode, path string)
	walk = func(node *TreeNode, path string) {
		if node.HasRange() {
			for _, row := range node.Range.Items {
				walk(row.(*TreeNode), path+"[]")
			}
			return
		}
		for i, v := range node.Dynamics {
			id, from := slotID(path, i), (*Origin)(nil)
			if body := n.bodies[node]; body != nil {
				from = body.from[i]
			}
			nested, _ := v.(*TreeNode)
			if nested != nil && nested.HasRange() {
				from = n.lists[nested] // it can take the place of a block around it
			}
			if k := (key{id, from}); from != nil && !seen[k] {
				seen[k] = true
				list = append(list, Slot{id, *from})
			}
			if nested != nil {
				walk(nested, id)
			}
		}
	}
	walk(tree, "")
	slices.SortStableFunc(list, func(a, b Slot) int {
		return cmp.Or(comparePaths(a.ID, b.ID), cmp.Compare(a.Place.File, b.Place.File), cmp.Compare(a.Place.Line, b.Place.Line))
	})
	return list
}

func comparePaths(a, b string) int {
	number := func(s string) int { n, _ := strconv.Atoi(strings.TrimSuffix(s, "[]")); return n }
	return slices.CompareFunc(strings.Split(a, "."), strings.Split(b, "."), func(a, b string) int {
		return cmp.Or(cmp.Compare(number(a), number(b)), cmp.Compare(len(a), len(b)))
	})
}
