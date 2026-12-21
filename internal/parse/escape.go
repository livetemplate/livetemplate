package parse

import (
	"errors"
	"fmt"
	"html/template"
	"io"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	texttemplate "text/template"
	"text/template/parse"
	"unsafe"

	"github.com/livetemplate/livetemplate/internal/keys"
)

// escaperNames are the funcs that html/template puts into an escaped tree: its
// 16 context escapers, and _eval_args_, which it puts at the head of a pipe such
// as {{html .V}}.
var escaperNames = []string{
	"_html_template_attrescaper",
	"_html_template_commentescaper",
	"_html_template_cssescaper",
	"_html_template_cssvaluefilter",
	"_html_template_htmlnamefilter",
	"_html_template_htmlescaper",
	"_html_template_jsregexpescaper",
	"_html_template_jsstrescaper",
	"_html_template_jstmpllitescaper",
	"_html_template_jsvalescaper",
	"_html_template_nospaceescaper",
	"_html_template_rcdataescaper",
	"_html_template_srcsetescaper",
	"_html_template_urlescaper",
	"_html_template_urlfilter",
	"_html_template_urlnormalizer",
	"_eval_args_",
}

const (
	evalArgs       = "_eval_args_"
	escaperPrefix  = "_html_template_"
	escapeRootName = "__lvt_escape"
)

type escaperTable map[string]func(...any) string

var (
	escapersOnce sync.Once
	escapersErr  error
	escapers     atomic.Pointer[escaperTable]
)

// stdlibEscapers returns html/template's own escaper funcs, read once per
// process from the text/template that an escaped template commits them to.
// They are unexported, so they are read with reflect and unsafe; an error means
// this Go version stores them differently.
func stdlibEscapers() (escaperTable, error) {
	escapersOnce.Do(func() {
		table, err := loadEscapers()
		if err != nil {
			escapersErr = fmt.Errorf("reading the html/template escapers: %w", err)
			return
		}
		escapers.Store(&table)
	})
	if escapersErr != nil {
		return nil, escapersErr
	}
	return *escapers.Load(), nil
}

// WithoutEscaper removes one escaper from the table until restore is called,
// so a test can check that a template which needs it is served by the
// HTML fallback.
func WithoutEscaper(name string) (restore func(), err error) {
	table, err := stdlibEscapers()
	if err != nil {
		return nil, err
	}
	reduced := make(escaperTable, len(table))
	for k, v := range table {
		if k != name {
			reduced[k] = v
		}
	}
	escapers.Store(&reduced)
	return func() { escapers.Store(&table) }, nil
}

func loadEscapers() (table escaperTable, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	t := template.Must(template.New("escapers").Parse(`{{.}}`))
	if err := t.Execute(io.Discard, ""); err != nil {
		return nil, err
	}
	tt, err := textOf(t)
	if err != nil {
		return nil, err
	}
	funcs, err := execFuncs(tt)
	if err != nil {
		return nil, err
	}
	table = make(escaperTable, len(escaperNames))
	for name, fn := range funcs {
		if name != evalArgs && !strings.HasPrefix(name, escaperPrefix) {
			continue
		}
		f, ok := fn.Interface().(func(...any) string)
		if !ok {
			return nil, fmt.Errorf("%s is a %s, not a func(...any) string", name, fn.Type())
		}
		table[name] = f
	}
	for _, name := range escaperNames {
		if table[name] == nil {
			return nil, fmt.Errorf("%s is missing", name)
		}
	}
	return table, nil
}

// textOf returns the text/template under an html/template: the unexported
// field text.
func textOf(t *template.Template) (*texttemplate.Template, error) {
	f := reflect.ValueOf(t).Elem().FieldByName("text")
	if !f.IsValid() || f.Type() != reflect.TypeOf((*texttemplate.Template)(nil)) {
		return nil, errors.New("html/template.Template has no field text of type *text/template.Template")
	}
	return (*texttemplate.Template)(f.UnsafePointer()), nil
}

// execFuncs returns the funcs a text/template executes with: the unexported
// field common.execFuncs.
func execFuncs(tt *texttemplate.Template) (map[string]reflect.Value, error) {
	c := reflect.ValueOf(tt).Elem().FieldByName("common")
	if !c.IsValid() || c.Kind() != reflect.Pointer || c.IsNil() {
		return nil, errors.New("text/template.Template has no field common")
	}
	f := c.Elem().FieldByName("execFuncs")
	if !f.IsValid() || f.Type() != reflect.TypeOf(map[string]reflect.Value(nil)) {
		return nil, errors.New("text/template common has no field execFuncs of type map[string]reflect.Value")
	}
	return reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Interface().(map[string]reflect.Value), nil
}

// escapeInPlace makes html/template escape the template name of tmpl's set, as
// a page that calls it in HTML text would. A root that calls it only under
// {{if false}} is executed, so no template code runs. html/template edits the
// same parse nodes: each output action gets its escaper chain appended, and a
// call in another context gets a derived copy of the callee, which only the
// underlying text/template lists.
func escapeInPlace(tmpl *template.Template, name string) (*texttemplate.Template, error) {
	tree, err := escapeRootTree(name)
	if err != nil {
		return nil, err
	}
	root, err := tmpl.AddParseTree(escapeRootName, tree.Copy())
	if err != nil {
		return nil, err
	}
	if err := root.Execute(io.Discard, nil); err != nil {
		return nil, err
	}
	return textOf(tmpl)
}

var escapeRoots sync.Map // template name -> *parse.Tree

// escapeRootTree returns the parse tree of the root that escapeInPlace runs,
// parsed once for each name. html/template edits the tree it escapes, so the
// caller adds a copy.
func escapeRootTree(name string) (*parse.Tree, error) {
	if t, ok := escapeRoots.Load(name); ok {
		return t.(*parse.Tree), nil
	}
	root, err := texttemplate.New(escapeRootName).Parse(`{{if false}}{{template "` + name + `" .}}{{end}}`)
	if err != nil {
		return nil, err
	}
	t, _ := escapeRoots.LoadOrStore(name, root.Tree)
	return t.(*parse.Tree), nil
}

// slotEscaper is an output action split at Parse time: the user's commands,
// then the escaper chain html/template chose for the action's context.
type slotEscaper struct {
	cmds  []*parse.CommandNode
	chain []func(...any) string
	// plain is core's own copy of a one-func chain for a plain string, which
	// gives the same bytes without allocating. Nil when there is none. Such a
	// chain leaves the text of an int, an int64 or a bool as it is. A float is
	// written as fmt writes it, then escaped, because its text can hold '+'.
	// html/template writes nil as the empty string.
	plain func(string) string
	// key keeps '+' as it is in a row key, as the HTML-text escaping did.
	key bool
	// html is set when the chain is htmlescaper alone, which writes a
	// template.HTML as it is.
	html bool
}

func (s *slotEscaper) escape(v any) string {
	if s.plain != nil {
		switch v := v.(type) {
		case nil:
			return s.plain("")
		case string:
			return s.plain(v)
		case int:
			return strconv.Itoa(v)
		case int64:
			return strconv.FormatInt(v, 10)
		case bool:
			return strconv.FormatBool(v)
		case float64:
			return s.plain(strconv.FormatFloat(v, 'g', -1, 64))
		case float32:
			return s.plain(strconv.FormatFloat(float64(v), 'g', -1, 32))
		case template.HTML:
			if s.html {
				return string(v)
			}
		}
	}
	out := s.chain[0](v)
	for _, f := range s.chain[1:] {
		out = f(out)
	}
	if s.key {
		return strings.ReplaceAll(out, "&#43;", "+")
	}
	return out
}

// plainEscapers are the fast copies of the one-func chains, for a plain string.
var plainEscapers = map[string]func(string) string{
	"_html_template_htmlescaper":    escapeHTML,
	"_html_template_attrescaper":    escapeHTML,
	"_html_template_nospaceescaper": escapeNospace,
}

// escapedProgram walks the trees that html/template reaches from the main tree
// after escaping, and collects the recursion registry and the escaper of each
// output action. Only those trees are used: the original of a define that is
// called only in an attribute stays unescaped, and its derived copy runs in
// its place.
type escapedProgram struct {
	text     *texttemplate.Template
	table    escaperTable
	builtins map[string]reflect.Value
	registry map[string]*parse.Tree
	slots    map[*parse.ActionNode]*slotEscaper
}

func (p *escapedProgram) walkTree(tree *parse.Tree) error {
	_, err := p.walk(tree.Root, false)
	return err
}

// walk returns whether the text after n is inside a key attribute's value.
func (p *escapedProgram) walk(n parse.Node, inKey bool) (bool, error) {
	var err error
	switch n := n.(type) {
	case *parse.ListNode:
		if n == nil {
			return inKey, nil
		}
		for _, c := range n.Nodes {
			if inKey, err = p.walk(c, inKey); err != nil {
				return inKey, err
			}
		}
	case *parse.TextNode:
		text := string(n.Text)
		if !inKey || strings.Contains(text, `"`) {
			_, _, inKey = keys.FindKeyAttr([]string{text})
		}
	case *parse.ActionNode:
		if len(n.Pipe.Decl) == 0 {
			err = p.addSlot(n, inKey)
		}
	case *parse.IfNode:
		inKey, err = p.walkBranch(&n.BranchNode, inKey)
	case *parse.RangeNode:
		inKey, err = p.walkBranch(&n.BranchNode, inKey)
	case *parse.WithNode:
		inKey, err = p.walkBranch(&n.BranchNode, inKey)
	case *parse.TemplateNode:
		err = p.addTemplate(n.Name)
	}
	return inKey, err
}

func (p *escapedProgram) walkBranch(b *parse.BranchNode, inKey bool) (bool, error) {
	if _, err := p.walk(b.ElseList, inKey); err != nil {
		return inKey, err
	}
	return p.walk(b.List, inKey)
}

func (p *escapedProgram) addTemplate(name string) error {
	if _, seen := p.registry[name]; seen {
		return nil
	}
	t := p.text.Lookup(name)
	if t == nil || t.Tree == nil || t.Root == nil {
		return fmt.Errorf("template %q is called but not defined after escaping", name)
	}
	if p.registry == nil {
		p.registry = make(map[string]*parse.Tree)
	}
	p.registry[name] = t.Tree
	return p.walkTree(t.Tree)
}

// addSlot splits an output action into the user's commands and the trailing
// escaper chain. html/template merges a trailing html or urlquery of the user's
// into that chain, so they count as escapers too.
func (p *escapedProgram) addSlot(n *parse.ActionNode, inKey bool) error {
	cmds := n.Pipe.Cmds
	split := len(cmds)
	for split > 1 && escaperIdent(cmds[split-1]) != "" {
		split--
	}
	if split == len(cmds) {
		return fmt.Errorf("action %s has no escaper after escaping", n)
	}
	s := &slotEscaper{cmds: cmds[:split]}
	for _, cmd := range cmds[split:] {
		f, err := p.escaperFunc(escaperIdent(cmd))
		if err != nil {
			return fmt.Errorf("action %s: %w", n, err)
		}
		s.chain = append(s.chain, f)
	}
	if len(s.chain) == 1 {
		name := escaperIdent(cmds[split])
		s.plain = plainEscapers[name]
		s.html = name == "_html_template_htmlescaper"
		if inKey && name == "_html_template_attrescaper" {
			s.plain, s.key = escapeHTMLKeepPlus, true
		}
	}
	p.slots[n] = s
	return nil
}

func (p *escapedProgram) escaperFunc(name string) (func(...any) string, error) {
	if f := p.table[name]; f != nil {
		return f, nil
	}
	if strings.HasPrefix(name, escaperPrefix) {
		return nil, fmt.Errorf("escaper %s is missing", name)
	}
	if fn := p.builtins[name]; fn.IsValid() {
		if f, ok := fn.Interface().(func(...any) string); ok {
			return f, nil
		}
	}
	return nil, fmt.Errorf("%s is not a func(...any) string, so it cannot escape", name)
}

// escaperIdent returns the name of a command that is only an escaper, or "".
func escaperIdent(cmd *parse.CommandNode) string {
	if len(cmd.Args) != 1 {
		return ""
	}
	id, ok := cmd.Args[0].(*parse.IdentifierNode)
	if !ok {
		return ""
	}
	if strings.HasPrefix(id.Ident, escaperPrefix) || id.Ident == "html" || id.Ident == "urlquery" {
		return id.Ident
	}
	return ""
}
