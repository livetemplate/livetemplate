package livetemplate

import (
	"bytes"
	"encoding/json"
	"html/template"

	lvtcontext "github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/parse"
)

// treeOf compiles a template and makes its tree.
func treeOf(text string, data any, funcs ...template.FuncMap) (*treeNode, error) {
	var opts parse.Options
	if len(funcs) > 0 {
		opts.Funcs = funcs[0]
	}
	p, err := parse.Compile("test", nil, []parse.Source{{Name: "test", Text: text}}, opts)
	if err != nil {
		return nil, err
	}
	out, err := p.Update(lvtcontext.NewData(data, nil), false)
	return out.Tree, err
}

// sent is a message as the browser reads it.
type sent struct {
	Tree  json.RawMessage
	Title *string
}

// sendTo makes the message of an update, as the live handler does.
func sendTo(page *Page, state any) (sent, error) {
	message, err := page.update(state, nil, &ResponseMetadata{Success: true}, nil)
	if err != nil {
		return sent{}, err
	}
	var s sent
	return s, json.Unmarshal(message, &s)
}

// wireTo is the tree of the message, with its table of repeated static HTML.
func wireTo(page *Page, state any) (map[string]any, error) {
	s, err := sendTo(page, state)
	if err != nil {
		return nil, err
	}
	var tree map[string]any
	return tree, json.Unmarshal(s.Tree, &tree)
}

// changesTo is the tree that an app with its own connection sends. Each part has
// its static HTML in place.
func changesTo(page *Page, state any) (map[string]any, error) {
	var b bytes.Buffer
	if err := page.Update(&b, state); err != nil {
		return nil, err
	}
	var tree map[string]any
	return tree, json.Unmarshal(b.Bytes(), &tree)
}

// htmlOf is the HTML of a full tree that is a map.
func htmlOf(tree map[string]any) (string, error) {
	b, err := json.Marshal(tree)
	if err != nil {
		return "", err
	}
	return treeHTML(b)
}
