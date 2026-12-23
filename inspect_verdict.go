package livetemplate

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/livetemplate/livetemplate/inspect"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// samePage compares the page in the browser with the correct page, and gives
// the places that differ. Both are HTML text that one parser reads, because a
// browser writes an attribute or a line break in another way than a template.
//
// It does not compare the places that the client keeps on purpose: those in
// kept, and those that the page itself shows, see clientOwns.
func samePage(correct, after string, kept []inspect.Kept) ([]inspect.Difference, error) {
	if err := writtenByBrowser(after); err != nil {
		return nil, err
	}
	got, err := pageNode(after)
	if err != nil {
		return nil, err
	}
	want, err := pageNode(correct)
	if err != nil {
		return nil, err
	}
	c := pageComparison{kept: map[string]bool{}}
	for _, k := range kept {
		c.kept[k.Path+"@"+k.Attr] = true
	}
	c.children(got, want, "", "")
	return c.found, nil
}

// maxDifferences is where the comparison stops. A record shows three.
const maxDifferences = 3

type pageComparison struct {
	kept  map[string]bool // path@attribute, or path@ for the element
	found []inspect.Difference
}

// pageNode parses the live part. It reads the content of <noscript> as elements,
// because the client does this too for a page with a script.
func pageNode(page string) (*html.Node, error) {
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragmentWithOptions(strings.NewReader(strings.TrimSpace(page)), root, html.ParseOptionEnableScripting(false))
	if err != nil {
		return nil, err // more than 512 elements in each other
	}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	return root, nil
}

// writtenByBrowser refuses HTML that a browser does not write for an element of
// its page. A user can send anything, and the parser needs minutes for some of
// it: the time for many <html> tags, or for end tags without an element, grows
// with the square of their number.
func writtenByBrowser(page string) error {
	const maxTags = 500_000
	open := map[string]int{}
	z := html.NewTokenizer(strings.NewReader(page))
	for tags := 0; ; tags++ {
		kind := z.Next()
		if kind == html.ErrorToken {
			return nil
		}
		if tags > maxTags {
			return fmt.Errorf("it has more than %d tags and texts", maxTags)
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken && kind != html.EndTagToken {
			continue
		}
		b, _ := z.TagName()
		tag := string(b)
		switch {
		case tag == "html" || tag == "head" || tag == "body" || tag == "frameset":
			return fmt.Errorf("it has a tag <%s>", tag)
		case kind == html.StartTagToken:
			open[tag]++
		case kind == html.EndTagToken:
			if open[tag]--; open[tag] < 0 {
				return fmt.Errorf("it has an end tag </%.40q> without an element", tag)
			}
		}
	}
}

// child is a node with the name that pairs it with one of the other page.
type child struct {
	*html.Node
	name       string // unique under its parent
	path, show string // for kept places, and for a reader
	text       string
}

// childrenOf gives the elements and texts of n. Comments go, and the texts
// around one become one text. path is the path of n for the client, and show is
// the one for a reader.
func childrenOf(n *html.Node, path, show string) (out []child) {
	tags, seen, names := map[string]int{}, map[string]int{}, map[string]int{}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			tags[c.Data]++
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		k := child{Node: c, name: "text", show: show}
		switch c.Type {
		case html.TextNode:
			k.text = sameText(c.Data)
			if n.Data == "pre" || n.Data == "textarea" || n.Data == "listing" {
				// The page as text loses one line break here each time that it is
				// read.
				if len(out) == 0 {
					k.text = strings.TrimPrefix(k.text, "\n")
				}
			}
			if last := len(out) - 1; last >= 0 && out[last].Type == html.TextNode {
				out[last].text += k.text
				continue
			}
			if k.text == "" {
				continue
			}
		case html.ElementNode:
			seen[c.Data]++
			k.name, k.path, k.show = c.Data, c.Data, c.Data
			if tags[c.Data] > 1 {
				k.path += fmt.Sprintf("[%d]", seen[c.Data])
			}
			key, id := keyOfNode(c)
			k.name += key + id
			if key != "" {
				k.show += key
			} else if tags[c.Data] > 1 { // an id can be a value of the app, so it is not shown
				k.show += fmt.Sprintf(":nth-of-type(%d)", seen[c.Data])
			}
			if path != "" {
				k.path = path + "/" + k.path
			}
			if show != "" {
				k.show = show + " > " + k.show
			}
		default:
			continue
		}
		names[k.name]++
		k.name = fmt.Sprintf("%s %d", k.name, names[k.name])
		out = append(out, k)
	}
	return out
}

// keyOfNode gives the key of a row, or else the id of an element.
func keyOfNode(n *html.Node) (key, id string) {
	attrs := attrsOf(n)
	for _, name := range []string{"data-key", "data-lvt-key"} {
		if v := attrs[name]; v != "" {
			return fmt.Sprintf("[%s=%q]", name, v), ""
		}
	}
	if v := attrs["id"]; v != "" {
		return "", "#" + v
	}
	return "", ""
}

// sameText gives the text as a browser has it: a line break is one LF, and
// bytes that are no UTF-8 are one U+FFFD.
func sameText(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.ToValidUTF8(s, "\ufffd")
	for strings.Contains(s, "\ufffd\ufffd") {
		s = strings.ReplaceAll(s, "\ufffd\ufffd", "\ufffd")
	}
	return s
}

func attrsOf(n *html.Node) map[string]string {
	attrs := make(map[string]string, len(n.Attr))
	for _, a := range n.Attr {
		name := a.Key
		if a.Namespace != "" {
			name = a.Namespace + ":" + name
		}
		if _, twice := attrs[name]; !twice { // a browser takes the first
			attrs[name] = sameText(a.Val)
		}
	}
	return attrs
}

func (c *pageComparison) add(path, kind, got, want string) {
	const most = 300
	short := func(s string) string {
		if len(s) > most {
			return strings.ToValidUTF8(s[:most], "") + "…"
		}
		return s
	}
	if len(path) > most {
		path = "…" + strings.ToValidUTF8(path[len(path)-most:], "")
	}
	if len(c.found) < maxDifferences {
		c.found = append(c.found, inspect.Difference{Path: path, Kind: kind, Got: short(got), Want: short(want)})
	}
}

// stays says that the client leaves this element of the page alone. The server
// can give it another key or id, so its place pairs it.
func (c *pageComparison) stays(k child) bool {
	_, ignored := attrsOf(k.Node)["lvt-ignore"]
	return ignored || c.kept[k.path+"@"]
}

func (c *pageComparison) children(got, want *html.Node, path, show string) {
	gs, ws := childrenOf(got, path, show), childrenOf(want, path, show)
	places := map[string]bool{}
	for i, g := range gs {
		if g.Type == html.ElementNode && c.stays(g) {
			places[g.path] = true
			gs[i].name = "stays " + g.path
		}
	}
	for i, w := range ws {
		if places[w.path] {
			ws[i].name = "stays " + w.path
		}
	}
	at := make(map[string]int, len(gs))
	for i, g := range gs {
		at[g.name] = i
	}
	inWant := make(map[string]bool, len(ws))
	var order []int // the places of the common children on the page, in the correct order
	var common []child
	for _, w := range ws {
		inWant[w.name] = true
		if i, ok := at[w.name]; ok {
			order, common = append(order, i), append(common, w)
		} else if w.Type == html.TextNode {
			c.text(show, "", w.text)
		} else {
			c.add(w.show, "missing", "", nodeText(w.Node))
		}
	}
	for _, g := range gs {
		if inWant[g.name] || places[g.path] {
			continue
		}
		if g.Type == html.TextNode {
			c.text(show, g.text, "")
		} else {
			c.add(g.show, "extra", nodeText(g.Node), "")
		}
	}
	for i, inPlace := range longestRise(order) {
		if len(c.found) >= maxDifferences {
			return
		}
		g, w := gs[order[i]], common[i]
		if g.Type == html.TextNode {
			if !inPlace && strings.TrimSpace(g.text) != "" {
				c.add(cmp.Or(show, "the page"), "place", "", "")
			}
			if g.text != w.text {
				c.text(show, g.text, w.text)
			}
			continue
		}
		if !inPlace {
			c.add(g.show, "place", "", "")
		}
		c.element(g, w)
	}
}

func (c *pageComparison) text(show, got, want string) {
	c.add(cmp.Or(show, "the page"), "text", got, want)
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	_ = html.Render(&b, n)
	return b.String()
}

func (c *pageComparison) element(g, w child) {
	if c.stays(g) {
		return
	}
	got, want := attrsOf(g.Node), attrsOf(w.Node)
	_, redacted := want["data-lvt-redact"]
	names := maps.Clone(got)
	maps.Copy(names, want)
	for _, name := range slices.Sorted(maps.Keys(names)) {
		gv, inGot := got[name]
		wv, inWant := want[name]
		if gv == wv && inGot == inWant || c.kept[g.path+"@"+name] || redacted && name == "value" || clientOwns(g.Node, name, got, inGot, inWant) {
			continue
		}
		show := func(v string, in bool) string {
			if !in {
				return ""
			}
			return fmt.Sprintf("%s=%q", name, v)
		}
		c.add(g.show+"["+name+"]", "attribute", show(gv, inGot), show(wv, inWant))
	}
	if !redacted {
		c.children(g.Node, w.Node, g.path, g.show)
	}
}

// clientOwns says that the client changes this attribute by its own rules, which
// the element itself shows.
func clientOwns(n *html.Node, name string, got map[string]string, inGot, inWant bool) bool {
	has := func(attr string) bool { _, ok := got[attr]; return ok }
	switch {
	case name == "data-lvt-force-update": // the client uses it one time, and removes it
		return !inGot
	case strings.HasPrefix(name, "data-lvt-"): // a mark of the client
		return !inWant
	case name == "src":
		return has("data-lvt-upload-preview") // a file on the device
	case name == "open": // the user opens and closes them
		return n.Data == "dialog" || n.Data == "details"
	}
	return has("lvt-ignore-attrs") && !inWant
}

// longestRise says which numbers belong to the longest list of numbers that
// only rise. The others are the fewest that moved. Of two such lists, it takes
// the one that starts first.
func longestRise(numbers []int) []bool {
	var starts []int // the first place of the best list of each length, so far
	next := make([]int, len(numbers))
	for i := len(numbers) - 1; i >= 0; i-- {
		at, _ := slices.BinarySearchFunc(starts, numbers[i], func(s, n int) int { return n - numbers[s] })
		next[i] = -1
		if at > 0 {
			next[i] = starts[at-1]
		}
		if at == len(starts) {
			starts = append(starts, i)
		} else {
			starts[at] = i
		}
	}
	in := make([]bool, len(numbers))
	if len(starts) > 0 {
		for i := starts[len(starts)-1]; i >= 0; i = next[i] {
			in[i] = true
		}
	}
	return in
}
