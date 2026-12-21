package parse

import (
	"fmt"
	"html/template"
	"reflect"
	"text/template/parse"
)

// Template represents a parsed template with its AST.
type Template struct {
	name string
	ast  *parse.Tree

	// eval is made once by Parse and never written after, so every BuildTree
	// shares it, also at the same time.
	eval *evaluator
}

// Parse parses a template string into an executable template structure.
//
// html/template escapes the parse tree in place, so each output action is
// escaped for its context as the first page is. Parse fails, and the caller
// serves the template another way, if it cannot get html/template's escapers
// or an output action has none.
func Parse(templateStr string, funcMap template.FuncMap) (*Template, error) {
	table, err := stdlibEscapers()
	if err != nil {
		return nil, err
	}
	tmpl := template.New("temp")
	if len(funcMap) > 0 {
		tmpl = tmpl.Funcs(funcMap)
	}
	parsed, err := tmpl.Parse(templateStr)
	if err != nil {
		return nil, fmt.Errorf("template parse error: %w", err)
	}
	if parsed.Tree == nil || parsed.Tree.Root == nil {
		return nil, fmt.Errorf("template has no parse tree")
	}
	text, err := escapeInPlace(parsed, parsed.Name())
	if err != nil {
		return nil, fmt.Errorf("template escape error: %w", err)
	}

	builtins := precomputeBuiltins(funcMap)
	builtins[evalArgs] = reflect.ValueOf(table[evalArgs])
	program := &escapedProgram{
		text:     text,
		table:    table,
		builtins: builtins,
		slots:    make(map[*parse.ActionNode]*slotEscaper),
	}
	if err := program.walkTree(parsed.Tree); err != nil {
		return nil, fmt.Errorf("template escape error: %w", err)
	}

	return &Template{
		name: parsed.Name(),
		ast:  parsed.Tree,
		eval: &evaluator{builtins: builtins, templates: program.registry, slots: program.slots},
	}, nil
}

// BuildTree constructs a tree structure from the parsed AST and data.
func BuildTree(tmpl *Template, data interface{}, ctx *Context) (*TreeNode, error) {
	if ctx == nil {
		ctx = &Context{}
	}
	tree, err := walkAST(tmpl.ast.Root, tmpl.evaluator(), data, nil, ctx)
	// A template that is only a range comes back as the range itself, and the
	// client's root can't be one: its items live in a slot.
	if err == nil && tree.HasRange() {
		tree = createWrapper(tree, ctx, WrapperNone)
	}
	return tree, err
}

func (t *Template) evaluator() *evaluator { return t.eval }
