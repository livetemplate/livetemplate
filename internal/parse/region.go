package parse

import (
	"bytes"
	"slices"
	"strings"
	"text/template/parse"
	"unicode"

	"golang.org/x/net/html"
)

// region is a page in three parts. Only live can change in an update.
type region struct {
	before, live, after []parse.Node
	rule                Decision // the rule that chose the cut
	lead, tail          string   // the space around live, which only the page keeps
}

// cutLive finds the live part of a page. The first rule that fits decides:
//
//	a1  the page has no doctype, <html>, <head> or <body>: all of it is live
//	a2  the page has a <body>: its content is live, up to the scripts at its end
//
// A document with no <body> is an error, because it has no place for the wrapper.
func cutLive(page *parse.ListNode, file string) (region, error) {
	// Only the text of the top list can hold the cut.
	doc := document{}
	for _, n := range page.Nodes {
		doc.add(n, false)
	}
	tags := scanBody(doc.Bytes())
	if tags.open < 0 || tags.close < 0 {
		if n := bodyInAction(page, tags.open >= 0); n != nil {
			return region{}, at(n, "the <body> tag is inside an action such as {{if}} or {{with}}: write one <body> and one </body> outside all actions")
		}
	}
	if tags.open < 0 {
		if tags.document {
			return region{}, &Error{File: file, Msg: "the page has no <body> tag: write <body> around the part that updates can change, or use WithStaticPage"}
		}
		return region{live: page.Nodes, rule: decide("a1", "The page has no doctype, <html>, <head> or <body>.")}, nil
	}

	r := region{rule: decide("a2", "The page has a <body>.")}
	starts := make([]int, len(page.Nodes))
	for i := range starts {
		starts[i] = doc.nodes[i].start
	}
	r.before, r.live, r.after = cut(page.Nodes, starts, tags.open, tags.end(doc.Len()))
	r.trim()
	return r, r.checkVariables()
}

// cut cuts a list at two positions. starts has the position of each node. An action is
// in part as a whole if a piece of it is.
func cut(list []parse.Node, starts []int, from, to int) (before, part, after []parse.Node) {
	for i, n := range list {
		start := starts[i]
		t, ok := n.(*parse.TextNode)
		switch {
		case ok:
			a := min(max(from-start, 0), len(t.Text))
			z := min(max(to-start, a), len(t.Text))
			before = addText(before, t, 0, a)
			part = addText(part, t, a, z)
			after = addText(after, t, z, len(t.Text))
		case start >= to:
			after = append(after, n)
		case i+1 < len(list) && starts[i+1] <= from:
			before = append(before, n)
		default:
			part = append(part, n)
		}
	}
	return before, part, after
}

// document is a template as a browser sees it: each action is one space and one
// letter. So nothing inside {{ }} is read as HTML, and an action ends the name of
// the tag before it.
type document struct {
	bytes.Buffer
	nodes []placed
}

type placed struct {
	parse.Node
	start int
}

// add adds a node, and also the texts below it if deep is true.
func (d *document) add(n parse.Node, deep bool) {
	if l, ok := n.(*parse.ListNode); ok {
		if l != nil {
			for _, n := range l.Nodes {
				d.add(n, deep)
			}
		}
		return
	}
	d.nodes = append(d.nodes, placed{n, d.Len()})
	if t, ok := n.(*parse.TextNode); ok {
		d.Write(t.Text)
		return
	}
	d.WriteString(" x")
	if b := branchOf(n); b != nil && deep {
		d.add(b.List, deep)
		d.add(b.ElseList, deep)
	}
}

func branchOf(n parse.Node) *parse.BranchNode {
	switch n := n.(type) {
	case *parse.IfNode:
		return &n.BranchNode
	case *parse.WithNode:
		return &n.BranchNode
	case *parse.RangeNode:
		return &n.BranchNode
	}
	return nil
}

// bodyInAction returns the text from the <body> tag on, if an action holds the
// tag. end says to look for </body>.
func bodyInAction(page *parse.ListNode, end bool) parse.Node {
	doc := document{}
	doc.add(page, true)
	tags := scanBody(doc.Bytes())
	pos := tags.start
	if end {
		pos = tags.close
	}
	for _, p := range slices.Backward(doc.nodes) {
		if t, ok := p.Node.(*parse.TextNode); ok && p.start <= pos && pos < p.start+len(t.Text) {
			if slices.Contains(page.Nodes, p.Node) {
				return nil
			}
			return addText(nil, t, pos-p.start, len(t.Text))[0]
		}
	}
	return nil
}

// addText adds the bytes from a to z of a text to a list.
func addText(list []parse.Node, t *parse.TextNode, a, z int) []parse.Node {
	if a == z {
		return list
	}
	part := *t
	part.Text = bytes.Clone(t.Text[a:z])
	part.Pos += parse.Pos(a)
	return append(list, &part)
}

// trim moves the space at the two ends of the live part out of the update.
func (r *region) trim() {
	if len(r.live) == 0 {
		return
	}
	if t, ok := r.live[0].(*parse.TextNode); ok {
		n := len(t.Text) - len(bytes.TrimLeftFunc(t.Text, unicode.IsSpace))
		r.lead = string(t.Text[:n])
		r.live = append(addText(nil, t, n, len(t.Text)), r.live[1:]...)
	}
	if len(r.live) == 0 {
		return
	}
	last := len(r.live) - 1
	if t, ok := r.live[last].(*parse.TextNode); ok {
		n := len(bytes.TrimRightFunc(t.Text, unicode.IsSpace))
		r.tail = string(t.Text[n:])
		r.live = addText(r.live[:last], t, 0, n)
	}
}

// checkVariables reports a variable that is set before <body> and used inside
// it, because an update runs only the content of <body>.
func (r *region) checkVariables() error {
	use := freeVariable(&parse.ListNode{Nodes: r.live}, nil)
	if use == nil {
		return nil
	}
	return at(use, "the variable %s is set before <body>, and an update runs only the content of <body>: set it inside <body>", strings.TrimRight(use.Ident[0], renamed))
}

// freeVariable returns the first variable of a list that neither the list nor
// known declares.
func freeVariable(list *parse.ListNode, known []string) *parse.VariableNode {
	if list == nil {
		return nil
	}
	for _, n := range list.Nodes {
		var pipe *parse.PipeNode
		branch := branchOf(n)
		switch n := n.(type) {
		case *parse.ActionNode:
			pipe = n.Pipe
		case *parse.TemplateNode:
			pipe = n.Pipe
		}
		if branch != nil {
			pipe = branch.Pipe
		}
		if pipe == nil {
			continue
		}
		// The value runs before the variable exists: {{$x := $x}} reads the $x around it.
		value, inner := *pipe, slices.Clip(known)
		if !pipe.IsAssign {
			value.Decl = nil
			for _, v := range pipe.Decl {
				inner = append(inner, v.Ident[0])
			}
		}
		var free *parse.VariableNode
		visit(&value, func(n parse.Node) {
			if v, ok := n.(*parse.VariableNode); ok && free == nil && v.Ident[0] != "$" && !slices.Contains(known, v.Ident[0]) {
				free = v
			}
		})
		if branch == nil {
			known = inner
		} else if free == nil {
			if free = freeVariable(branch.List, inner); free == nil {
				free = freeVariable(branch.ElseList, inner)
			}
		}
		if free != nil {
			return free
		}
	}
	return nil
}

// bodyTags holds byte offsets in a page. -1 means "not found".
type bodyTags struct {
	document bool // the page has a doctype, <html> or <head>
	start    int  // at <body>
	open     int  // after <body>
	close    int  // at </body>
	html     int  // at </html>
	scripts  int  // at the first of the scripts that end the body
}

func (b bodyTags) end(size int) int {
	for _, at := range []int{b.scripts, b.close, b.html} {
		if at >= 0 {
			return at
		}
	}
	return size
}

func scanBody(doc []byte) bodyTags {
	b := bodyTags{start: -1, open: -1, close: -1, html: -1, scripts: -1}
	z := html.NewTokenizer(bytes.NewReader(doc))
	pos, inScript := 0, false
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			return b
		}
		raw := z.Raw()
		inBody := b.open >= 0 && b.close < 0 && b.html < 0
		switch kind {
		case html.DoctypeToken:
			b.document = true
		case html.StartTagToken, html.SelfClosingTagToken:
			switch name, _ := z.TagName(); string(name) {
			case "html", "head":
				b.document = true
			case "body":
				if b.open < 0 {
					b.start, b.open = pos, pos+len(raw)
				}
			case "script":
				inScript = true
				if inBody && b.scripts < 0 {
					b.scripts = pos
				}
			default:
				if inBody {
					b.scripts = -1
				}
			}
		case html.EndTagToken:
			switch name, _ := z.TagName(); string(name) {
			case "body":
				if b.open >= 0 {
					b.close = pos
				}
			case "html":
				if b.open >= 0 {
					b.html = pos
				}
			case "script":
				inScript = false
			default:
				if inBody {
					b.scripts = -1
				}
			}
		case html.TextToken:
			if inBody && !inScript && len(bytes.TrimSpace(raw)) != 0 {
				b.scripts = -1
			}
		}
		pos += len(raw)
	}
}
