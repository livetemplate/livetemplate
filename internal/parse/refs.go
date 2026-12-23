package parse

import (
	"strings"
	"text/template/parse"
)

// addNames adds each name to set that a list could read from the state: the
// parts of every field, chain and variable, and every string, because a string
// can be the key in {{index . "Method"}}. A name too many costs one call of a
// method. A name too few makes the method an empty value.
func addNames(list *parse.ListNode, set map[string]struct{}) {
	visit(list, func(n parse.Node) {
		var names []string
		switch n := n.(type) {
		case *parse.FieldNode:
			names = n.Ident
		case *parse.ChainNode:
			names = n.Field
		case *parse.VariableNode:
			names = n.Ident
		case *parse.StringNode:
			names = []string{n.Text}
		}
		for _, name := range names {
			if name != "" && !strings.HasPrefix(name, "$") {
				set[name] = struct{}{}
			}
		}
	})
}
