package parse

import (
	"fmt"
	"html/template"
	"strings"
	"testing"
)

// TestStdlibParity_SimpleFields tests that simple field access produces identical output.
func TestStdlibParity_SimpleFields(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "string field",
			tmpl: "<span>{{.Name}}</span>",
			data: map[string]interface{}{"Name": "John"},
		},
		{
			name: "integer field",
			tmpl: "<span>{{.Count}}</span>",
			data: map[string]interface{}{"Count": 42},
		},
		{
			name: "empty string field",
			tmpl: "<span>{{.Name}}</span>",
			data: map[string]interface{}{"Name": ""},
		},
		{
			name: "multiple fields",
			tmpl: "<div>{{.First}} {{.Last}}</div>",
			data: map[string]interface{}{"First": "Jane", "Last": "Doe"},
		},
		{
			name: "nested html",
			tmpl: "<div class=\"test\">{{.Value}}</div>",
			data: map[string]interface{}{"Value": "hello"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdlib := stdlibRender(t, tt.tmpl, tt.data, nil)
			lvt := lvtRender(t, tt.tmpl, tt.data, nil)

			if stdlib != lvt {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvt)
			}
		})
	}
}

// TestStdlibParity_Conditionals tests if/else branch selection matches.
func TestStdlibParity_Conditionals(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "true condition",
			tmpl: "<div>{{if .Show}}visible{{end}}</div>",
			data: map[string]interface{}{"Show": true},
		},
		{
			name: "false condition",
			tmpl: "<div>{{if .Show}}visible{{end}}</div>",
			data: map[string]interface{}{"Show": false},
		},
		{
			name: "if-else true",
			tmpl: "<div>{{if .Show}}yes{{else}}no{{end}}</div>",
			data: map[string]interface{}{"Show": true},
		},
		{
			name: "if-else false",
			tmpl: "<div>{{if .Show}}yes{{else}}no{{end}}</div>",
			data: map[string]interface{}{"Show": false},
		},
		{
			name: "truthy string",
			tmpl: "{{if .Name}}has name{{else}}no name{{end}}",
			data: map[string]interface{}{"Name": "John"},
		},
		{
			name: "falsy empty string",
			tmpl: "{{if .Name}}has name{{else}}no name{{end}}",
			data: map[string]interface{}{"Name": ""},
		},
		{
			name: "truthy slice",
			tmpl: "{{if .Items}}has items{{else}}empty{{end}}",
			data: map[string]interface{}{"Items": []string{"a"}},
		},
		{
			name: "falsy nil slice",
			tmpl: "{{if .Items}}has items{{else}}empty{{end}}",
			data: map[string]interface{}{"Items": []string(nil)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdlib := stdlibRender(t, tt.tmpl, tt.data, nil)
			lvt := lvtRender(t, tt.tmpl, tt.data, nil)

			if stdlib != lvt {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvt)
			}
		})
	}
}

// TestStdlibParity_Pipelines tests pipeline expressions.
func TestStdlibParity_Pipelines(t *testing.T) {
	funcs := template.FuncMap{
		"upper": strings.ToUpper,
		"add":   func(a, b int) int { return a + b },
	}

	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "simple pipe",
			tmpl: "{{.Name | upper}}",
			data: map[string]interface{}{"Name": "john"},
		},
		{
			name: "printf pipe",
			tmpl: `{{printf "%s %s" .First .Last}}`,
			data: map[string]interface{}{"First": "Jane", "Last": "Doe"},
		},
		{
			name: "len function",
			tmpl: "{{len .Items}}",
			data: map[string]interface{}{"Items": []string{"a", "b", "c"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdlib := stdlibRender(t, tt.tmpl, tt.data, funcs)
			lvt := lvtRender(t, tt.tmpl, tt.data, funcs)

			if stdlib != lvt {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvt)
			}
		})
	}
}

// TestStdlibParity_SliceThreeIndex verifies the slice builtin's 3-index form
// (slice x i j k → x[i:j:k]) matches text/template, including capacity behavior.
func TestStdlibParity_SliceThreeIndex(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "three-index slice elements",
			tmpl: "{{slice .S 1 3 5}}",
			data: map[string]interface{}{"S": []int{0, 1, 2, 3, 4, 5}},
		},
		{
			name: "three-index then len",
			tmpl: "{{len (slice .S 1 4 6)}}",
			data: map[string]interface{}{"S": []int{0, 1, 2, 3, 4, 5}},
		},
		{
			// slice .S 0 2 5 → len 2, cap 5; re-slicing to len 4 only succeeds if
			// the capacity bound was applied, so this exercises 3-index semantics.
			name: "three-index capacity allows re-slice",
			tmpl: "{{slice (slice .S 0 2 5) 0 4}}",
			data: map[string]interface{}{"S": []int{0, 1, 2, 3, 4, 5}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdlib := stdlibRender(t, tt.tmpl, tt.data, nil)
			lvt := lvtRender(t, tt.tmpl, tt.data, nil)
			if stdlib != lvt {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvt)
			}
		})
	}
}

// TestStdlibParity_WithBlocks tests with block behavior.
func TestStdlibParity_WithBlocks(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "with non-nil",
			tmpl: "<div>{{with .Item}}{{.Name}}{{end}}</div>",
			data: map[string]interface{}{
				"Item": map[string]interface{}{"Name": "found"},
			},
		},
		{
			name: "with root access via $",
			tmpl: "{{with .Item}}{{.Name}} from {{$.Title}}{{end}}",
			data: map[string]interface{}{
				"Title": "root",
				"Item":  map[string]interface{}{"Name": "child"},
			},
		},
		{
			name: "with root access standalone $",
			tmpl: `{{with .Item}}{{$.Title}}{{end}}`,
			data: map[string]interface{}{
				"Title": "hello",
				"Item":  map[string]interface{}{"Name": "child"},
			},
		},
		{
			name: "with nil value",
			tmpl: "<div>{{with .Item}}{{.Name}}{{end}}</div>",
			data: map[string]interface{}{"Item": nil},
		},
		{
			name: "with nil and else",
			tmpl: "{{with .Item}}{{.Name}}{{else}}nothing{{end}}",
			data: map[string]interface{}{"Item": nil},
		},
		{
			name: "with empty string",
			tmpl: "{{with .Val}}got {{.}}{{else}}empty{{end}}",
			data: map[string]interface{}{"Val": ""},
		},
		{
			name: "with empty non-nil slice",
			tmpl: "{{with .Items}}has items{{else}}empty{{end}}",
			data: map[string]interface{}{"Items": []string{}},
		},
		{
			name: "with non-empty slice",
			tmpl: "{{with .Items}}has {{len .}} items{{else}}empty{{end}}",
			data: map[string]interface{}{"Items": []string{"a", "b"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdlib := stdlibRender(t, tt.tmpl, tt.data, nil)
			lvt := lvtRender(t, tt.tmpl, tt.data, nil)

			if stdlib != lvt {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvt)
			}
		})
	}
}

// TestStdlibParity_ConditionWithFields tests conditions that access dot fields,
// verifying the same branch is selected.
func TestStdlibParity_ConditionWithFields(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "eq comparison true",
			tmpl: `{{if eq .Status "active"}}active{{else}}inactive{{end}}`,
			data: map[string]interface{}{"Status": "active"},
		},
		{
			name: "eq comparison false",
			tmpl: `{{if eq .Status "active"}}active{{else}}inactive{{end}}`,
			data: map[string]interface{}{"Status": "disabled"},
		},
		{
			name: "not condition",
			tmpl: `{{if not .Hidden}}visible{{else}}hidden{{end}}`,
			data: map[string]interface{}{"Hidden": false},
		},
		{
			name: "and condition",
			tmpl: `{{if and .A .B}}both{{else}}not both{{end}}`,
			data: map[string]interface{}{"A": true, "B": true},
		},
		{
			name: "or condition",
			tmpl: `{{if or .A .B}}some{{else}}none{{end}}`,
			data: map[string]interface{}{"A": false, "B": true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdlib := stdlibRender(t, tt.tmpl, tt.data, nil)
			lvt := lvtRender(t, tt.tmpl, tt.data, nil)

			if stdlib != lvt {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvt)
			}
		})
	}
}

// TestStdlibParity_RangeVarWithDotField tests that range bodies accessing both
// declared variables ($index) and dot fields (.Name) produce the same output as
// the standard library. This is the primary regression scenario from the PR:
// $index was not being resolved in pipe expressions.
// Uses BuildTree + direct dynamic inspection because flatTreeToHTML does not handle RangeData.
func TestStdlibParity_RangeVarWithDotField(t *testing.T) {
	type Item struct {
		Name string
	}

	tests := []struct {
		name    string
		tmpl    string
		data    interface{}
		wantStd string
	}{
		{
			name: "index with printf and dot field",
			tmpl: `{{range $i, $v := .Items}}#{{$i}}:{{$v.Name}} {{end}}`,
			data: map[string]interface{}{
				"Items": []Item{{Name: "a"}, {Name: "b"}},
			},
			wantStd: "#0:a #1:b ",
		},
		{
			name: "index piped to printf",
			tmpl: `{{range $i, $v := .Items}}{{$i | printf "#%d"}}={{.Name}} {{end}}`,
			data: map[string]interface{}{
				"Items": []Item{{Name: "x"}, {Name: "y"}, {Name: "z"}},
			},
			wantStd: "#0=x #1=y #2=z ",
		},
		{
			name: "var and dot field in same expression",
			tmpl: `{{range $i, $v := .Items}}{{printf "%d-%s" $i .Name}} {{end}}`,
			data: map[string]interface{}{
				"Items": []Item{{Name: "foo"}, {Name: "bar"}},
			},
			wantStd: "0-foo 1-bar ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Verify stdlib produces expected output
			stdlib := stdlibRender(t, tt.tmpl, tt.data, nil)
			if stdlib != tt.wantStd {
				t.Fatalf("stdlib output %q does not match expected %q", stdlib, tt.wantStd)
			}

			// Build LVT tree and extract range item dynamics to reconstruct output
			tmpl, err := Parse(tt.tmpl, nil)
			if err != nil {
				t.Fatalf("parse failed: %v", err)
			}
			tree, err := BuildTree(tmpl, tt.data)
			if err != nil {
				t.Fatalf("BuildTree failed: %v", err)
			}
			tree = onlyRange(t, tree)

			lvtOutput := treeHTML(tree)

			if lvtOutput != stdlib {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvtOutput)
			}
		})
	}
}

// TestStdlibParity_SafeTypes: a typed value (template.HTML, URL, JS, CSS,
// HTMLAttr) is trusted only in the context its type names, as html/template
// does. In any other context it is escaped or rejected.
func TestStdlibParity_SafeTypes(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "template.HTML in text",
			tmpl: "<div>{{.Content}}</div>",
			data: map[string]interface{}{"Content": template.HTML("<b>bold</b>")},
		},
		{
			name: "template.HTML in an attribute loses its tags",
			tmpl: `<div title="{{.Content}}">x</div>`,
			data: map[string]interface{}{"Content": template.HTML("<b>bold</b>")},
		},
		{
			name: "template.URL in href",
			tmpl: `<a href="{{.Link}}">link</a>`,
			data: map[string]interface{}{"Link": template.URL("https://example.com/path?q=hello&r=1")},
		},
		{
			name: "template.URL in text is escaped",
			tmpl: `<p>{{.Link}}</p>`,
			data: map[string]interface{}{"Link": template.URL("<img src=x onerror=alert(1)>")},
		},
		{
			name: "template.JS in a script",
			tmpl: "<script>{{.Code}}</script>",
			data: map[string]interface{}{"Code": template.JS("alert('hello')")},
		},
		{
			name: "template.JS in text is escaped",
			tmpl: "<p>{{.Code}}</p>",
			data: map[string]interface{}{"Code": template.JS("<script>alert(1)</script>")},
		},
		{
			name: "template.CSS in a style element",
			tmpl: `<style>p { {{.Style}} }</style>`,
			data: map[string]interface{}{"Style": template.CSS("color: red; font-size: 12px")},
		},
		{
			name: "template.CSS in href is rejected",
			tmpl: `<a href="{{.Style}}">x</a>`,
			data: map[string]interface{}{"Style": template.CSS("javascript:alert(1)")},
		},
		{
			name: "template.HTMLAttr as attributes",
			tmpl: `<div {{.Attr}}>content</div>`,
			data: map[string]interface{}{"Attr": template.HTMLAttr(`class="test" data-x="1"`)},
		},
		{
			name: "safe type mixed with regular string",
			tmpl: "<div>{{.Safe}} and {{.Unsafe}}</div>",
			data: map[string]interface{}{
				"Safe":   template.HTML("<em>safe</em>"),
				"Unsafe": "<em>escaped</em>",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdlib := stdlibRender(t, tt.tmpl, tt.data, nil)
			lvt := lvtRender(t, tt.tmpl, tt.data, nil)

			if stdlib != lvt {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvt)
			}
		})
	}
}

// TestStdlibDivergence_URLWithAmpersand: a template.URL in an attribute keeps
// its URL but has its & escaped for the attribute, in the tree as on the page.
func TestStdlibDivergence_URLWithAmpersand(t *testing.T) {
	tmplStr := `<a href="{{.Link}}">link</a>`
	data := map[string]interface{}{"Link": template.URL("https://example.com?a=1&b=2")}

	want := `<a href="https://example.com?a=1&amp;b=2">link</a>`
	if stdlib := stdlibRender(t, tmplStr, data, nil); stdlib != want {
		t.Fatalf("stdlib output %q, want %q", stdlib, want)
	}
	if lvt := lvtRender(t, tmplStr, data, nil); lvt != want {
		t.Fatalf("lvt output %q, want %q", lvt, want)
	}
}

// TestStdlibParity_NestedIfInsideRange tests that nested {{if}} inside {{range}} produces
// the same output as stdlib. This exercises a path that flatTreeToHTML doesn't cover,
// so we use the range-aware pattern from TestStdlibParity_RangeVarWithDotField.
func TestStdlibParity_NestedIfInsideRange(t *testing.T) {
	type Item struct {
		Name   string
		Active bool
	}

	tests := []struct {
		name    string
		tmpl    string
		data    interface{}
		wantStd string
	}{
		{
			name: "if true inside range",
			tmpl: `{{range .Items}}<div>{{if .Active}}[ON]{{else}}[OFF]{{end}} {{.Name}}</div>{{end}}`,
			data: map[string]interface{}{
				"Items": []Item{
					{Name: "a", Active: true},
					{Name: "b", Active: false},
					{Name: "c", Active: true},
				},
			},
			wantStd: "<div>[ON] a</div><div>[OFF] b</div><div>[ON] c</div>",
		},
		{
			name: "if with field comparison inside range",
			tmpl: `{{range .Items}}{{if eq .Name "special"}}*{{.Name}}*{{else}}{{.Name}}{{end}} {{end}}`,
			data: map[string]interface{}{
				"Items": []Item{
					{Name: "normal"},
					{Name: "special"},
					{Name: "other"},
				},
			},
			wantStd: "normal *special* other ",
		},
		{
			name: "nested if with index var inside range",
			tmpl: `{{range $i, $v := .Items}}{{if $v.Active}}#{{$i}}={{$v.Name}} {{end}}{{end}}`,
			data: map[string]interface{}{
				"Items": []Item{
					{Name: "a", Active: false},
					{Name: "b", Active: true},
					{Name: "c", Active: true},
				},
			},
			wantStd: "#1=b #2=c ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdlib := stdlibRender(t, tt.tmpl, tt.data, nil)
			if stdlib != tt.wantStd {
				t.Fatalf("stdlib output %q does not match expected %q", stdlib, tt.wantStd)
			}

			tmpl, err := Parse(tt.tmpl, nil)
			if err != nil {
				t.Fatalf("parse failed: %v", err)
			}
			tree, err := BuildTree(tmpl, tt.data)
			if err != nil {
				t.Fatalf("BuildTree failed: %v", err)
			}
			tree = onlyRange(t, tree)

			lvtOutput := treeHTML(tree)

			if lvtOutput != stdlib {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvtOutput)
			}
		})
	}
}

// TestStdlibParity_HTMLEscaping tests that HTML-sensitive characters are handled.
func TestStdlibParity_HTMLEscaping(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "ampersand",
			tmpl: "{{.Val}}",
			data: map[string]interface{}{"Val": "a&b"},
		},
		{
			name: "angle brackets",
			tmpl: "{{.Val}}",
			data: map[string]interface{}{"Val": "<script>"},
		},
		{
			name: "quotes",
			tmpl: "{{.Val}}",
			data: map[string]interface{}{"Val": `he said "hi"`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdlib := stdlibRender(t, tt.tmpl, tt.data, nil)
			lvt := lvtRender(t, tt.tmpl, tt.data, nil)

			if stdlib != lvt {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvt)
			}
		})
	}
}

// testMapHelper mirrors how *TemplateContext is stored under the "lvt" key.
type testMapHelper struct {
	data map[string]string
}

func (h *testMapHelper) Get(key string) string {
	if h.data == nil {
		return ""
	}
	return h.data[key]
}

func (h *testMapHelper) Has(key string) bool {
	if h.data == nil {
		return false
	}
	_, ok := h.data[key]
	return ok
}

// Validates the pattern used by .lvt.Flash, .lvt.HasFlash, etc.
func TestStdlibParity_MethodCallOnMapValue(t *testing.T) {
	helper := &testMapHelper{data: map[string]string{
		"success": "Item added",
		"error":   "Something failed",
	}}
	emptyHelper := &testMapHelper{}

	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "method with arg returns value",
			tmpl: `<span>{{.ctx.Get "success"}}</span>`,
			data: map[string]interface{}{"ctx": helper},
		},
		{
			name: "method with arg returns empty",
			tmpl: `<span>{{.ctx.Get "missing"}}</span>`,
			data: map[string]interface{}{"ctx": helper},
		},
		{
			name: "conditional on method with arg (true)",
			tmpl: `{{if .ctx.Has "success"}}found{{else}}empty{{end}}`,
			data: map[string]interface{}{"ctx": helper},
		},
		{
			name: "conditional on method with arg (false)",
			tmpl: `{{if .ctx.Has "missing"}}found{{else}}empty{{end}}`,
			data: map[string]interface{}{"ctx": helper},
		},
		{
			name: "nil data method call",
			tmpl: `<span>{{.ctx.Get "success"}}</span>`,
			data: map[string]interface{}{"ctx": emptyHelper},
		},
		{
			name: "method in if-else with output",
			tmpl: `{{if .ctx.Has "success"}}<p>{{.ctx.Get "success"}}</p>{{end}}`,
			data: map[string]interface{}{"ctx": helper},
		},
		{
			name: "method in if-else with no match",
			tmpl: `{{if .ctx.Has "success"}}<p>{{.ctx.Get "success"}}</p>{{end}}`,
			data: map[string]interface{}{"ctx": emptyHelper},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdlib := stdlibRender(t, tt.tmpl, tt.data, nil)
			lvt := lvtRender(t, tt.tmpl, tt.data, nil)

			if stdlib != lvt {
				t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", stdlib, lvt)
			}
		})
	}
}

// methodArgHelper exercises the three method-arity shapes for bare-reference
// parity: a zero-arg method, an argument-requiring method, and a variadic method.
type methodArgHelper struct{}

func (methodArgHelper) Name() string             { return "zero-arg" }
func (methodArgHelper) Get(k string) string      { return "got:" + k }
func (methodArgHelper) Tags(xs ...string) string { return "tags:" + strings.Join(xs, ",") }

// Log mixes a fixed leading arg with a variadic tail, so a bare reference must
// report "want at least 1" (not "want 2"), matching text/template.
func (methodArgHelper) Log(level string, args ...interface{}) string {
	return level + ":" + fmt.Sprint(args...)
}

// TestStdlibParity_BareMethodArgs locks the fix for #203/#459: a bare reference
// to an argument-requiring method must error like text/template rather than
// stringifying the uncalled method as a func value, while a bare variadic method
// is called with no args and the with-args method-call path is unaffected.
func TestStdlibParity_BareMethodArgs(t *testing.T) {
	h := methodArgHelper{}
	nested := map[string]interface{}{"ctx": h}

	t.Run("output parity", func(t *testing.T) {
		cases := []struct {
			name string
			tmpl string
			data interface{}
		}{
			{"zero-arg method is called", `<span>{{.Name}}</span>`, h},
			{"bare variadic method calls empty", `<span>{{.Tags}}</span>`, h},
			{"variadic method with args", `<span>{{.Tags "a" "b"}}</span>`, h},
			{"arg method with arg", `<span>{{.Get "key"}}</span>`, h},
			{"nested arg method with arg", `<span>{{.ctx.Get "key"}}</span>`, nested},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				std := stdlibRender(t, tc.tmpl, tc.data, nil)
				lvt := lvtRender(t, tc.tmpl, tc.data, nil)
				if std != lvt {
					t.Errorf("output mismatch:\n  stdlib: %q\n  lvt:    %q", std, lvt)
				}
			})
		}
	})

	t.Run("error parity", func(t *testing.T) {
		cases := []struct {
			name string
			tmpl string
			data interface{}
		}{
			{"bare arg-requiring method", `{{.Get}}`, h},
			{"bare arg-requiring method as function arg", `{{printf "%s" .Get}}`, h},
			{"bare arg-requiring method in conditional", `{{if .Get}}x{{end}}`, h},
			{"nested bare arg-requiring method", `{{.ctx.Get}}`, nested},
			{"bare mixed fixed+variadic method", `{{.Log}}`, h},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, stdErr := stdlibRenderErr(tc.tmpl, tc.data, nil)
				if stdErr == nil {
					t.Fatalf("precondition: stdlib should error on %q but did not", tc.tmpl)
				}
				_, lvtErr := lvtRenderErr(tc.tmpl, tc.data, nil)
				if lvtErr == nil {
					t.Fatalf("livetemplate did not error on %q (stdlib error: %v)", tc.tmpl, stdErr)
				}
				// Assert message parity on the "wrong number of args..." core,
				// which stdlib wraps in positional prefixes lvt does not emit.
				core := stdErr.Error()
				if i := strings.Index(core, "wrong number of args"); i >= 0 {
					core = core[i:]
				}
				if !strings.Contains(lvtErr.Error(), core) {
					t.Errorf("error message parity mismatch:\n  stdlib core: %q\n  lvt:         %q", core, lvtErr.Error())
				}
			})
		}
	})
}

// TestStdlibParity_RangeItemsMixWith: range items share one statics array (the
// client rebuilds every item from it), so each item must have the same slot shape
// whatever its {{with}} evaluates to. A {{with}} that returned its body unwrapped when
// set, and no slot at all when empty, gave items different shapes: rebuilt from the
// first item's statics, a later item's values shifted one slot right and the with's
// own markup vanished (prereview's Checks page: a judge's description rendered in
// its summary cell). {{if}} always yields one wrapped slot; {{with}} must too.
func TestStdlibParity_RangeItemsMixWith(t *testing.T) {
	type Item struct{ D, S string }
	tests := []struct {
		name string
		tmpl string
	}{
		{"with, no else", `{{range .Items}}<li>{{with .D}}<i>{{.}}</i>{{end}}<b>{{.S}}</b></li>{{end}}`},
		{"with + else", `{{range .Items}}<li>{{with .D}}<i>{{.}}</i>{{else}}<u>none</u>{{end}}<b>{{.S}}</b></li>{{end}}`},
		{"if then with", `{{range .Items}}<li>{{if .S}}<em>{{.S}}</em>{{end}}{{with .D}}<i>{{.}}</i>{{end}}<b>{{.S}}</b></li>{{end}}`},
		{"with inside with", `{{range .Items}}<li>{{with .S}}<s>{{with $.Flag}}<i>{{.}}</i>{{end}}</s>{{end}}{{with .D}}<i>{{.}}</i>{{end}}<b>{{.S}}</b></li>{{end}}`},
	}
	// Empty first, then set: the first item fixes the shared statics.
	data := map[string]interface{}{"Flag": "on", "Items": []Item{{S: "a"}, {D: "x", S: "b"}, {S: "c"}}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := stdlibRender(t, tt.tmpl, data, nil)
			tmpl, err := Parse(tt.tmpl, nil)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			tree, err := BuildTree(tmpl, data)
			if err != nil {
				t.Fatalf("BuildTree: %v", err)
			}
			tree = onlyRange(t, tree)
			if got := treeHTML(tree); got != want {
				t.Errorf("range items rebuilt from shared statics differ from a full render:\n  stdlib: %q\n  lvt:    %q", want, got)
			}
		})
	}
}
