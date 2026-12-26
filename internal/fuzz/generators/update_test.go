package generators

import (
	"fmt"
	"html/template"
	"io"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"pgregory.net/rapid"
)

// TestUpdateCaseIsValidHTML: a browser must read each page as it is written, or a test
// that compares pages finds errors of this package.
func TestUpdateCaseIsValidHTML(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		c := GenUpdateCase().Draw(rt, "case")
		tmpl := template.Must(template.New("page").Funcs(UpdateFuncs).Parse(c.Template))
		for _, state := range c.States {
			var b strings.Builder
			if err := tmpl.Execute(&b, state); err != nil {
				rt.Fatalf("%v\n%s", err, c.Template)
			}
			page := b.String()
			written, err := writtenElements(page)
			if err != nil {
				rt.Fatalf("%v\n%s\n%s", err, c.Template, page)
			}
			read, err := readElements(page)
			if err != nil {
				rt.Fatal(err)
			}
			if !slices.Equal(read, written) {
				rt.Fatalf("a browser reads\n%q\nand the page has\n%q\n%s\n%s", read, written, c.Template, page)
			}
		}
	})
}

// Text in these goes to a different place, or away.
var noText = []string{"table", "thead", "tr", "select", "optgroup"}

// writtenElements are the elements in the text of a page, each as "parent > element".
// A <tbody> is not in it, because a browser adds one to a table.
func writtenElements(page string) (all []string, err error) {
	z := html.NewTokenizer(strings.NewReader(page))
	open := []string{""}
	for {
		kind := z.Next()
		tag := z.Token().Data
		last := open[len(open)-1]
		switch {
		case kind == html.ErrorToken && z.Err() == io.EOF && len(open) == 1:
			return all, nil
		case kind == html.ErrorToken:
			return nil, fmt.Errorf("%w in <%s>", z.Err(), last)
		case tag == "tbody":
		case kind == html.StartTagToken || kind == html.SelfClosingTagToken:
			all = append(all, last+" > "+tag)
			if kind == html.StartTagToken && !slices.Contains([]string{"input", "img"}, tag) {
				open = append(open, tag)
			}
		case kind == html.EndTagToken && tag != last:
			return nil, fmt.Errorf("</%s> ends <%s>", tag, last)
		case kind == html.EndTagToken:
			open = open[:len(open)-1]
		case kind == html.TextToken && slices.Contains(noText, last) && strings.TrimSpace(tag) != "":
			return nil, fmt.Errorf("the text %q is in <%s>", tag, last)
		}
	}
}

// readElements are the elements that a parser makes from a page.
func readElements(page string) (all []string, err error) {
	var roots []*html.Node
	if strings.HasPrefix(page, "<!DOCTYPE") {
		var doc *html.Node
		doc, err = html.Parse(strings.NewReader(page))
		roots = []*html.Node{doc}
	} else {
		roots, err = html.ParseFragment(strings.NewReader(page), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	}
	var read func(n *html.Node, parent string)
	read = func(n *html.Node, parent string) {
		if n.Type == html.ElementNode && n.Data != "tbody" {
			all = append(all, parent+" > "+n.Data)
			parent = n.Data
		}
		for child := range n.ChildNodes() {
			read(child, parent)
		}
	}
	for _, n := range roots {
		read(n, "")
	}
	return all, err
}
