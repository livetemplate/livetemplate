package parse

import (
	"strings"

	"github.com/livetemplate/livetemplate/internal/build"
	"github.com/livetemplate/livetemplate/internal/keys"
	"github.com/livetemplate/livetemplate/internal/util"
)

// Difference is where the HTML of a tree stops to be the page of html/template.
type Difference struct {
	Slot      string // the slot before that place, or the one that holds it; empty for the start of the page
	Got, Want string // the HTML from there on
}

// Check compares the HTML of the tree with what html/template wrote in the same
// run. It returns nil if they are equal.
func (o Output) Check() *Difference {
	c := &check{rest: o.HTML}
	d := c.node(o.Tree, o.Tree.Statics, "")
	if d == nil && c.rest != "" {
		d = &Difference{Slot: c.last, Want: excerpt(c.rest)}
	}
	return d
}

type check struct {
	rest string // what the tree must still write
	last string // the slot that wrote last
}

// text takes a text of the tree from the page.
func (c *check) text(s, slot string) *Difference {
	rest, ok := strings.CutPrefix(c.rest, s)
	if !ok {
		same := 0
		for same < len(c.rest) && c.rest[same] == s[same] {
			same++
		}
		return &Difference{Slot: slot, Got: excerpt(s[same:]), Want: excerpt(c.rest[same:])}
	}
	c.rest = rest
	return nil
}

// node takes a node from the page. A row has the statics of its list.
func (c *check) node(n *TreeNode, statics []string, path string) *Difference {
	if n.HasRange() {
		for _, row := range n.Range.Items {
			row := row.(*TreeNode)
			own := row.Statics
			if own == nil {
				own = n.Statics
			}
			if d := c.node(row, own, path+"[]"); d != nil {
				return d
			}
		}
		return nil
	}
	before := path
	for i, static := range statics {
		if d := c.text(static, before); d != nil {
			return d
		}
		if i >= len(n.Dynamics) {
			break
		}
		before = keys.Slot(path, build.PositionKey(i))
		c.last = before
		var d *Difference
		if nested, ok := n.Dynamics[i].(*TreeNode); ok {
			d = c.node(nested, nested.Statics, before)
		} else {
			text, _ := n.Dynamics[i].(string)
			d = c.text(text, before)
		}
		if d != nil {
			return d
		}
	}
	return nil
}

func excerpt(s string) string { return util.Excerpt(s, 80) }
