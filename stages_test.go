package livetemplate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"

	lvtcontext "github.com/livetemplate/livetemplate/internal/context"
	"github.com/livetemplate/livetemplate/internal/parse"
	"github.com/livetemplate/livetemplate/internal/send"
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
	out, err := p.Update(lvtcontext.NewData(data, nil), nil, false)
	return out.Tree, err
}

// sent is a message as the browser reads it.
type sent struct {
	Tree  json.RawMessage
	Title *string
	Tags  map[string]map[string]*string
}

// sendTo makes the message of an update, as the live handler does.
func sendTo(page *Page, state any) (sent, error) {
	message, err := page.update(state, nil, send.Cause{Reply: &ResponseMetadata{Success: true}}, nil)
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

// readTree reads the tree of a message, and puts the static HTML of the table S
// back in its places.
func readTree(message []byte, tree *map[string]any) error {
	var m struct{ Tree map[string]any }
	if err := json.Unmarshal(message, &m); err != nil {
		return err
	}
	if m.Tree == nil {
		return fmt.Errorf("the message has no tree: %s", message)
	}
	table, _ := m.Tree["S"].([]any)
	delete(m.Tree, "S")
	var fill func(v any)
	fill = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for name, value := range v {
				if i, ok := value.(float64); ok && name == "s" {
					v[name] = table[int(i)]
				}
				fill(value)
			}
		case []any:
			for _, item := range v {
				fill(item)
			}
		}
	}
	fill(m.Tree)
	*tree = m.Tree
	return nil
}

// changesTo is the tree of the next message of a page.
func changesTo(page *Page, state any) (map[string]any, error) {
	var b bytes.Buffer
	if err := page.Update(&b, state); err != nil {
		return nil, err
	}
	var tree map[string]any
	return tree, readTree(b.Bytes(), &tree)
}

// htmlOf is the HTML of a full tree that is a map.
func htmlOf(tree map[string]any) (string, error) {
	b, err := json.Marshal(map[string]any{"tree": tree})
	if err != nil {
		return "", err
	}
	return treeHTML(b)
}
