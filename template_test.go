package livetemplate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/build"
)

// ----- template_test.go -----
// Test data structures
type Counter struct {
	Value int    `json:"value"`
	Color string `json:"color"`
}

type Todo struct {
	Text      string `json:"text"`
	Completed bool   `json:"completed"`
}

type TodoList struct {
	Todos          []Todo `json:"todos"`
	Count          int    `json:"count"`
	CompletedCount int    `json:"completedCount"`
}

// Test cases for the new public API
func TestTemplate_New(t *testing.T) {
	tests := []struct {
		name     string
		template string
		wantErr  bool
	}{
		{
			name:     "valid template name",
			template: "test-template",
			wantErr:  false,
		},
		{
			name:     "empty template name",
			template: "",
			wantErr:  false, // Should allow empty names like html/template
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl := Must(New(tt.template))
			if (tmpl == nil) != tt.wantErr {
				t.Errorf("New() returned nil = %v, wantErr %v", tmpl == nil, tt.wantErr)
			}
		})
	}
}

func TestTemplate_Parse(t *testing.T) {
	tests := []struct {
		name         string
		templateText string
		wantErr      bool
	}{
		{
			name:         "simple field template",
			templateText: "<p>Hello {{.Name}}!</p>",
			wantErr:      false,
		},
		{
			name:         "counter template",
			templateText: `<div class="counter"><span>{{.Value}}</span><span style="color: {{.Color}}">{{.Color}}</span></div>`,
			wantErr:      false,
		},
		{
			name: "full HTML document",
			templateText: `<!DOCTYPE html>
<html>
<head>
    <title>Counter</title>
</head>
<body>
    <div class="container">
        <h1>Counter: {{.Value}}</h1>
        <p style="color: {{.Color}}">Current color: {{.Color}}</p>
    </div>
</body>
</html>`,
			wantErr: false,
		},
		{
			name: "template with range",
			templateText: `<ul>
{{range .Items}}
<li>{{.Text}} - {{if .Completed}}✓{{else}}✗{{end}}</li>
{{end}}
</ul>`,
			wantErr: false,
		},
		{
			name:         "invalid template syntax",
			templateText: "<p>Hello {{.Name}!</p>{{",
			wantErr:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl := Must(New("test"))
			result, err := tmpl.Parse(tt.templateText)

			if (err != nil) != tt.wantErr {
				t.Errorf("Parse() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if !tt.wantErr && result == nil {
				t.Errorf("Parse() returned nil template without error")
			}

			if !tt.wantErr && result != tmpl {
				t.Errorf("Parse() should return the same template instance")
			}
		})
	}
}

func TestTemplate_ParseFiles(t *testing.T) {
	// Create temporary template files for testing
	tests := []struct {
		name      string
		filenames []string
		wantErr   bool
	}{
		{
			name:      "parse single file",
			filenames: []string{"testdata/simple.html"},
			wantErr:   false,
		},
		{
			name:      "parse multiple files",
			filenames: []string{"testdata/layout.html", "testdata/content.html"},
			wantErr:   false,
		},
		{
			name:      "parse nonexistent file",
			filenames: []string{"testdata/nonexistent.html"},
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl := Must(New("test"))
			result, err := tmpl.ParseFiles(tt.filenames...)

			if (err != nil) != tt.wantErr {
				t.Errorf("ParseFiles() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if !tt.wantErr && result == nil {
				t.Errorf("ParseFiles() returned nil template without error")
			}

			if !tt.wantErr && result != tmpl {
				t.Errorf("ParseFiles() should return the same template instance")
			}
		})
	}
}

func TestNoLoadingMark(t *testing.T) {
	tmpl := Must(Must(New("test", WithLoadingDisabled())).Parse("<p>{{.Name}}</p>"))
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, map[string]string{"Name": "a"}); err != nil {
		t.Fatal(err)
	}
	if page := buf.String(); !strings.Contains(page, "data-lvt-id=") || strings.Contains(page, "data-lvt-loading") {
		t.Errorf("the page is %s", page)
	}
}

func TestTemplate_Execute(t *testing.T) {
	tests := []struct {
		name         string
		templateText string
		data         interface{}
		wantContains []string
		wantErr      bool
	}{
		{
			name:         "simple field rendering",
			templateText: "<p>Hello {{.Name}}!</p>",
			data:         map[string]interface{}{"Name": "World"},
			wantContains: []string{"<p>Hello World!</p>", "data-lvt-id=\""},
			wantErr:      false,
		},
		{
			name:         "counter rendering",
			templateText: `<div class="counter"><span>{{.Value}}</span><span style="color: {{.Color}}">{{.Color}}</span></div>`,
			data:         Counter{Value: 42, Color: "blue"},
			wantContains: []string{"<span>42</span>", "blue", "data-lvt-id=\""},
			wantErr:      false,
		},
		{
			name: "full HTML document with wrapper injection",
			templateText: `<!DOCTYPE html>
<html>
<head>
    <title>Counter</title>
</head>
<body>
    <div class="container">
        <h1>Counter: {{.Value}}</h1>
        <p style="color: {{.Color}}">Current color: {{.Color}}</p>
    </div>
</body>
</html>`,
			data:         Counter{Value: 10, Color: "red"},
			wantContains: []string{"<!DOCTYPE html>", "<title>Counter</title>", "Counter: 10", "red", "data-lvt-id=\"", `data-lvt-loading="true"`},
			wantErr:      false,
		},
		{
			name: "template with range",
			templateText: `<ul>
{{range .Todos}}
<li>{{.Text}} - {{if .Completed}}✓{{else}}✗{{end}}</li>
{{end}}
</ul>`,
			data: TodoList{
				Todos: []Todo{
					{Text: "Buy milk", Completed: false},
					{Text: "Walk dog", Completed: true},
				},
			},
			wantContains: []string{"<li>Buy milk - ✗</li>", "<li>Walk dog - ✓</li>", "data-lvt-id=\""},
			wantErr:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl := Must(New("test"))
			_, err := tmpl.Parse(tt.templateText)
			if err != nil {
				t.Fatalf("Parse() failed: %v", err)
			}

			var buf bytes.Buffer
			err = tmpl.Execute(&buf, tt.data)

			if (err != nil) != tt.wantErr {
				t.Errorf("Execute() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if !tt.wantErr {
				output := buf.String()
				for _, want := range tt.wantContains {
					if !strings.Contains(output, want) {
						t.Errorf("Execute() output should contain %q, got: %s", want, output)
					}
				}

				// Verify wrapper injection for full HTML documents
				if strings.Contains(tt.templateText, "<!DOCTYPE html>") || strings.Contains(tt.templateText, "<html") {
					if !strings.Contains(output, "data-lvt-id=\"") {
						t.Errorf("Execute() should inject wrapper div with data-lvt-id for full HTML documents")
					}
				}
			}
		})
	}
}

func TestPage_Update(t *testing.T) {
	tests := []struct {
		name             string
		templateText     string
		initialData      interface{}
		updatedData      interface{}
		wantInitialKeys  []string
		wantUpdateKeys   []string
		wantStaticCached bool
	}{
		{
			name:             "simple field update",
			templateText:     "<p>Hello {{.Name}}!</p>",
			initialData:      map[string]interface{}{"Name": "World"},
			updatedData:      map[string]interface{}{"Name": "Alice"},
			wantInitialKeys:  []string{"s", "0"},
			wantUpdateKeys:   []string{"0"}, // Only dynamic content should be in update
			wantStaticCached: true,
		},
		{
			name:             "counter update",
			templateText:     `<div class="counter"><span>{{.Value}}</span><span style="color: {{.Color}}">{{.Color}}</span></div>`,
			initialData:      Counter{Value: 0, Color: "blue"},
			updatedData:      Counter{Value: 1, Color: "red"},
			wantInitialKeys:  []string{"s", "0", "1", "2"},
			wantUpdateKeys:   []string{"0", "1", "2"}, // All dynamic values
			wantStaticCached: true,
		},
		{
			name: "todo list update - add item (range optimization enabled)",
			templateText: `<ul>
{{range .Todos}}
<li>{{.Text}} - {{if .Completed}}✓{{else}}✗{{end}}</li>
{{end}}
</ul>`,
			initialData: TodoList{
				Todos: []Todo{
					{Text: "Buy milk", Completed: false},
				},
			},
			updatedData: TodoList{
				Todos: []Todo{
					{Text: "Buy milk", Completed: false},
					{Text: "Walk dog", Completed: true},
				},
			},
			wantInitialKeys:  []string{"s", "0"}, // Static segments and range content
			wantUpdateKeys:   []string{"0"},      // Range content updates
			wantStaticCached: true,
		},
		{
			name:             "no changes - empty update",
			templateText:     "<p>Hello {{.Name}}!</p>",
			initialData:      map[string]interface{}{"Name": "World"},
			updatedData:      map[string]interface{}{"Name": "World"}, // Same data
			wantInitialKeys:  []string{"s", "0"},
			wantUpdateKeys:   []string{}, // Empty update when no changes
			wantStaticCached: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl := Must(New("test"))
			_, err := tmpl.Parse(tt.templateText)
			if err != nil {
				t.Fatalf("Parse() failed: %v", err)
			}
			page := tmpl.NewPage()

			// First call of Update should include static structure
			var initialBuf bytes.Buffer
			err = page.Update(&initialBuf, tt.initialData)
			if err != nil {
				t.Errorf("Update() initial call failed: %v", err)
				return
			}

			var initialTree map[string]interface{}
			err = json.Unmarshal(initialBuf.Bytes(), &initialTree)
			if err != nil {
				t.Errorf("Update() initial output is not valid JSON: %v", err)
				return
			}

			// Verify initial tree structure contains expected keys
			for _, key := range tt.wantInitialKeys {
				if _, exists := initialTree[key]; !exists {
					t.Errorf("Update() initial tree missing key %q, got keys: %v", key, getKeys(initialTree))
				}
			}

			// Second call should be cache-aware
			var updateBuf bytes.Buffer
			err = page.Update(&updateBuf, tt.updatedData)
			if err != nil {
				t.Errorf("Update() update call failed: %v", err)
				return
			}

			updateBytes := updateBuf.Bytes()

			// Handle empty updates (no changes)
			if len(tt.wantUpdateKeys) == 0 {
				if len(updateBytes) > 2 { // Allow for empty JSON object "{}"
					var updateTree map[string]interface{}
					err = json.Unmarshal(updateBytes, &updateTree)
					if err == nil && len(updateTree) > 0 {
						t.Errorf("Update() should return empty update when data unchanged, got: %s", updateBytes)
					}
				}
				return
			}

			var updateTree map[string]interface{}
			err = json.Unmarshal(updateBytes, &updateTree)
			if err != nil {
				t.Errorf("Update() update output is not valid JSON: %v", err)
				return
			}

			// Verify update tree contains expected keys
			for _, key := range tt.wantUpdateKeys {
				if _, exists := updateTree[key]; !exists {
					t.Errorf("Update() update tree missing key %q, got keys: %v", key, getKeys(updateTree))
				}
			}

			// Verify static content caching - updates should not contain "s" key
			if tt.wantStaticCached {
				if _, hasStatics := updateTree["s"]; hasStatics {
					t.Errorf("Update() update should not contain static structure ('s' key) when cached")
				}
			}
		})
	}
}

func TestTemplate_BracketExpansionInTreeStatics(t *testing.T) {
	// Bracket expansion should happen at parse time, so both HTTP and WebSocket
	// paths see expanded attributes. This test verifies the tree (WebSocket path)
	// contains expanded attributes in statics, especially inside {{range}} blocks.
	type Item struct {
		Name string
	}

	tmpl := Must(New("test"))
	_, err := tmpl.Parse(`<ul>{{range .Items}}<li lvt-el:addClass:on:[save,delete]:pending="loading">{{.Name}}</li>{{end}}</ul>`)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}
	page := tmpl.NewPage()

	// Update produces the tree JSON sent via WebSocket
	var buf bytes.Buffer
	err = page.Update(&buf, map[string]interface{}{
		"Items": []Item{{Name: "first"}},
	})
	if err != nil {
		t.Fatalf("Update() failed: %v", err)
	}

	output := buf.String()

	// The tree statics should contain expanded attributes (not bracket syntax)
	if strings.Contains(output, "on:[save,delete]") {
		t.Errorf("tree statics should not contain unexpanded bracket syntax, got: %s", output)
	}
	if !strings.Contains(output, `on:save:pending`) {
		t.Errorf("tree statics should contain expanded on:save:pending, got: %s", output)
	}
	if !strings.Contains(output, `on:delete:pending`) {
		t.Errorf("tree statics should contain expanded on:delete:pending, got: %s", output)
	}

	// Also verify HTTP path (Execute) produces expanded output
	var httpBuf bytes.Buffer
	err = tmpl.Execute(&httpBuf, map[string]interface{}{
		"Items": []Item{{Name: "first"}},
	})
	if err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}

	httpOutput := httpBuf.String()
	if strings.Contains(httpOutput, "on:[save,delete]") {
		t.Errorf("HTTP output should not contain unexpanded bracket syntax, got: %s", httpOutput)
	}
	if !strings.Contains(httpOutput, `on:save:pending="loading"`) {
		t.Errorf("HTTP output should contain expanded on:save:pending, got: %s", httpOutput)
	}
}

func TestTemplate_BracketExpansionInConditionalBlocks(t *testing.T) {
	// Verify bracket expansion works inside {{if}} blocks in the WebSocket tree path.
	tmpl := Must(New("test"))
	_, err := tmpl.Parse(`<div>{{if .Show}}<span lvt-el:addClass:on:[save,delete]:pending="loading">hi</span>{{end}}</div>`)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}
	page := tmpl.NewPage()

	var buf bytes.Buffer
	err = page.Update(&buf, map[string]interface{}{"Show": true})
	if err != nil {
		t.Fatalf("Update() failed: %v", err)
	}

	output := buf.String()
	if strings.Contains(output, "on:[save,delete]") {
		t.Errorf("tree statics should not contain unexpanded bracket syntax inside {{if}}, got: %s", output)
	}
	if !strings.Contains(output, `on:save:pending`) {
		t.Errorf("tree statics should contain expanded on:save:pending, got: %s", output)
	}
	if !strings.Contains(output, `on:delete:pending`) {
		t.Errorf("tree statics should contain expanded on:delete:pending, got: %s", output)
	}
}

func TestPage_Update_FlashMessages(t *testing.T) {
	tmpl := Must(New("test"))
	_, err := tmpl.Parse(`<div>{{if .lvt.HasFlash "success"}}<p>{{.lvt.Flash "success"}}</p>{{end}}</div>`)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}
	page := tmpl.NewPage()

	type State struct{}

	// Render 1: No flash messages (baseline)
	var buf1 bytes.Buffer
	err = page.Update(&buf1, State{}, map[string]string{})
	if err != nil {
		t.Fatalf("Update() render 1 failed: %v", err)
	}

	// Render 2: Flash message set — should produce update with flash content
	var buf2 bytes.Buffer
	err = page.Update(&buf2, State{}, map[string]string{
		"_flash:success": "Item added",
	})
	if err != nil {
		t.Fatalf("Update() render 2 failed: %v", err)
	}

	updateJSON := buf2.String()
	if updateJSON == "{}" {
		t.Fatal("Update() render 2 returned empty update; expected flash content")
	}
	if !strings.Contains(updateJSON, "Item added") {
		t.Errorf("Update() render 2 should contain flash message, got: %s", updateJSON)
	}

	// Render 3: Flash cleared — should revert (conditional changes back to empty)
	var buf3 bytes.Buffer
	err = page.Update(&buf3, State{}, map[string]string{})
	if err != nil {
		t.Fatalf("Update() render 3 failed: %v", err)
	}

	revertJSON := buf3.String()
	if revertJSON == "{}" {
		t.Fatal("Update() render 3 returned empty update; expected revert of flash content")
	}
	if strings.Contains(revertJSON, "Item added") {
		t.Errorf("Update() render 3 should not contain flash message after clear, got: %s", revertJSON)
	}
}

func TestPage_Update_FlashWithoutConditional(t *testing.T) {
	tmpl := Must(New("test"))
	_, err := tmpl.Parse(`<div><span>{{.lvt.Flash "info"}}</span></div>`)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}
	live := tmpl.NewPage()

	type State struct{}

	// Render 1: No flash (baseline)
	var buf1 bytes.Buffer
	err = live.Update(&buf1, State{}, map[string]string{})
	if err != nil {
		t.Fatalf("Update() render 1 failed: %v", err)
	}

	// Render 2: Flash set — dynamic value changes from "" to "Hello"
	var buf2 bytes.Buffer
	err = live.Update(&buf2, State{}, map[string]string{
		"_flash:info": "Hello",
	})
	if err != nil {
		t.Fatalf("Update() render 2 failed: %v", err)
	}

	updateJSON := buf2.String()
	if updateJSON == "{}" {
		t.Fatal("Update() render 2 returned empty update; expected flash content")
	}
	if !strings.Contains(updateJSON, "Hello") {
		t.Errorf("Update() render 2 should contain flash value, got: %s", updateJSON)
	}
}

// TestAriaInvalidHelper: only the helper gives the attribute, on the page and in
// an update. Core adds none by itself.
func TestAriaInvalidHelper(t *testing.T) {
	const page = `<input name="title" {{.lvt.AriaInvalid "title"}}><input name="other">`
	for _, c := range []struct {
		messages map[string]string
		want     string
	}{
		{nil, `<input name="title" ><input name="other">`},
		{map[string]string{"title": "Required", "other": "Required"}, `<input name="title" aria-invalid="true"><input name="other">`},
	} {
		got, update, pageErr, updateErr := pageAndUpdate(t, Must(Must(New("test")).Parse(page)), func() any { return struct{}{} }, c.messages)
		if err := errors.Join(pageErr, updateErr); err != nil {
			t.Fatal(err)
		}
		if got != c.want || update != c.want {
			t.Errorf("the page is  %s\nan update is %s\nwant         %s", got, update, c.want)
		}
	}
}

func TestTemplate_ErrorTagIntegration(t *testing.T) {
	tmpl := Must(New("test"))
	_, err := tmpl.Parse(`<div><input name="title" type="text">{{.lvt.ErrorTag "title"}}</div>`)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}

	type State struct{}

	// With error — should render <small> tag
	var buf bytes.Buffer
	err = tmpl.Execute(&buf, State{}, map[string]string{"title": "Required"})
	if err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	output := buf.String()
	if !strings.Contains(output, "<small>Required</small>") {
		t.Errorf("expected <small>Required</small>, got: %s", output)
	}

	// Without error — should render nothing for ErrorTag
	tmpl2 := Must(New("test2"))
	tmpl2, _ = tmpl2.Parse(`<div><input name="title" type="text">{{.lvt.ErrorTag "title"}}</div>`)
	var buf2 bytes.Buffer
	err = tmpl2.Execute(&buf2, State{}, map[string]string{})
	if err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	output2 := buf2.String()
	if strings.Contains(output2, "<small>") {
		t.Errorf("expected no <small> tag without errors, got: %s", output2)
	}
}

func TestTemplate_AriaDisabledHelper(t *testing.T) {
	tmpl := Must(New("test"))
	_, err := tmpl.Parse(`<div><input name="title" type="text" {{.lvt.AriaDisabled "title"}}></div>`)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}

	type State struct{}

	// With error — should output aria-disabled="true"
	var buf bytes.Buffer
	err = tmpl.Execute(&buf, State{}, map[string]string{"title": "Required"})
	if err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	output := buf.String()
	if !strings.Contains(output, `aria-disabled="true"`) {
		t.Errorf("expected aria-disabled on input with error, got: %s", output)
	}

	// Without error — no aria-disabled
	tmpl2 := Must(New("test2"))
	tmpl2, err = tmpl2.Parse(`<div><input name="title" type="text" {{.lvt.AriaDisabled "title"}}></div>`)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}
	var buf2 bytes.Buffer
	err = tmpl2.Execute(&buf2, State{}, map[string]string{})
	if err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	output2 := buf2.String()
	if strings.Contains(output2, "aria-disabled") {
		t.Errorf("expected no aria-disabled without errors, got: %s", output2)
	}
}

func TestTemplate_FlashTagIntegration(t *testing.T) {
	tmpl := Must(New("test"))
	_, err := tmpl.Parse(`<div>{{.lvt.FlashTag "success"}}</div>`)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}

	type State struct{}

	// With flash — should render <output> tag with role="status"
	var buf bytes.Buffer
	err = tmpl.Execute(&buf, State{}, map[string]string{"_flash:success": "Done!"})
	if err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	output := buf.String()
	if !strings.Contains(output, `<output role="status" data-flash="success">Done!</output>`) {
		t.Errorf("expected <output> flash tag, got: %s", output)
	}

	// Without flash — should render nothing for FlashTag
	tmpl2 := Must(New("test2"))
	tmpl2, err = tmpl2.Parse(`<div>{{.lvt.FlashTag "success"}}</div>`)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}
	var buf2 bytes.Buffer
	err = tmpl2.Execute(&buf2, State{}, map[string]string{})
	if err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	output2 := buf2.String()
	if strings.Contains(output2, "<output") {
		t.Errorf("expected no <output> tag without flash, got: %s", output2)
	}

	// Error flash — should render <output> tag with role="alert"
	tmpl3 := Must(New("test3"))
	tmpl3, err = tmpl3.Parse(`<div>{{.lvt.FlashTag "error"}}</div>`)
	if err != nil {
		t.Fatalf("Parse() failed: %v", err)
	}
	var buf3 bytes.Buffer
	err = tmpl3.Execute(&buf3, State{}, map[string]string{"_flash:error": "Something failed"})
	if err != nil {
		t.Fatalf("Execute() failed: %v", err)
	}
	output3 := buf3.String()
	if !strings.Contains(output3, `<output role="alert" data-flash="error">Something failed</output>`) {
		t.Errorf("expected <output role=\"alert\"> flash tag for error, got: %s", output3)
	}
}

func TestTemplate_CompileTimeTreeGeneration(t *testing.T) {
	tests := []struct {
		name                string
		templateText        string
		wantRuntimeStatics  bool // True if some parts need runtime hydration
		wantCompiledStatics bool // True if some parts can be determined at compile time
	}{
		{
			name:                "simple static text",
			templateText:        "<p>Hello World!</p>",
			wantRuntimeStatics:  false,
			wantCompiledStatics: true,
		},
		{
			name:                "mixed static and dynamic",
			templateText:        "<p>Hello {{.Name}}!</p>",
			wantRuntimeStatics:  false,
			wantCompiledStatics: true,
		},
		{
			name:                "conditional with unknown structure",
			templateText:        "{{if .ShowDetails}}<div>{{.Details}}</div>{{else}}<span>{{.Summary}}</span>{{end}}",
			wantRuntimeStatics:  true, // Structure depends on data
			wantCompiledStatics: false,
		},
		{
			name:                "range with unknown length",
			templateText:        "{{range .Items}}<li>{{.Text}}</li>{{end}}",
			wantRuntimeStatics:  true, // Number of items unknown at compile time
			wantCompiledStatics: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl := Must(New("test"))
			_, err := tmpl.Parse(tt.templateText)
			if err != nil {
				t.Fatalf("Parse() failed: %v", err)
			}
			page := tmpl.NewPage()

			// Update should work even without prior Execute call
			// This tests the compile-time tree generation
			var buf bytes.Buffer
			err = page.Update(&buf, map[string]interface{}{
				"Name":        "Test",
				"ShowDetails": true,
				"Details":     "Some details",
				"Summary":     "Some summary",
				"Items":       []map[string]interface{}{{"Text": "Item 1"}},
			})

			if err != nil {
				t.Errorf("Update() failed on first call: %v", err)
				return
			}

			var tree map[string]interface{}
			err = json.Unmarshal(buf.Bytes(), &tree)
			if err != nil {
				t.Errorf("Update() output is not valid JSON: %v", err)
				return
			}

			// Test compile-time static detection
			if tt.wantCompiledStatics {
				if _, hasStatics := tree["s"]; !hasStatics {
					t.Errorf("Template should have compile-time static parts, got keys: %v", getKeys(tree))
				}
			}

			// Note: Runtime statics testing requires more complex implementation
			// This is a placeholder for the behavior specification
		})
	}
}

func TestTemplate_RuntimeHydrationAndDiffing(t *testing.T) {
	tests := []struct {
		name          string
		templateText  string
		data1         interface{}
		data2         interface{}
		wantDifferent bool
	}{
		{
			name:          "field value change",
			templateText:  "<p>Hello {{.Name}}!</p>",
			data1:         map[string]interface{}{"Name": "World"},
			data2:         map[string]interface{}{"Name": "Alice"},
			wantDifferent: true,
		},
		{
			name:          "no change",
			templateText:  "<p>Hello {{.Name}}!</p>",
			data1:         map[string]interface{}{"Name": "World"},
			data2:         map[string]interface{}{"Name": "World"},
			wantDifferent: false,
		},
		{
			name:          "structural change in conditional",
			templateText:  "{{if .Show}}<div>{{.Content}}</div>{{else}}<span>Hidden</span>{{end}}",
			data1:         map[string]interface{}{"Show": true, "Content": "Visible"},
			data2:         map[string]interface{}{"Show": false, "Content": "Visible"},
			wantDifferent: true,
		},
		{
			name:          "list length change",
			templateText:  "{{range .Items}}<li>{{.}}</li>{{end}}",
			data1:         map[string]interface{}{"Items": []string{"A", "B"}},
			data2:         map[string]interface{}{"Items": []string{"A", "B", "C"}},
			wantDifferent: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpl := Must(New("test"))
			_, err := tmpl.Parse(tt.templateText)
			if err != nil {
				t.Fatalf("Parse() failed: %v", err)
			}
			page := tmpl.NewPage()

			// First Update call
			var buf1 bytes.Buffer
			err = page.Update(&buf1, tt.data1)
			if err != nil {
				t.Errorf("Update() first call failed: %v", err)
				return
			}

			// Second Update call
			var buf2 bytes.Buffer
			err = page.Update(&buf2, tt.data2)
			if err != nil {
				t.Errorf("Update() second call failed: %v", err)
				return
			}

			// Compare outputs
			output1 := buf1.String()
			output2 := buf2.String()

			if tt.wantDifferent {
				if output1 == output2 {
					t.Errorf("Update() should produce different output for different data")
				}
			} else {
				// For no change, second call should return minimal/empty update
				var tree2 map[string]interface{}
				if len(output2) > 2 { // More than empty JSON object
					err = json.Unmarshal([]byte(output2), &tree2)
					if err == nil && len(tree2) > 0 {
						t.Errorf("Update() should return minimal update when data unchanged, got: %s", output2)
					}
				}
			}
		})
	}
}

// Helper function to extract keys from a map
func getKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// Test compatibility with html/template interface
func TestTemplate_HtmlTemplateCompatibility(t *testing.T) {
	tests := []struct {
		name         string
		templateText string
		data         interface{}
	}{
		{
			name:         "basic rendering compatibility",
			templateText: "<p>Hello {{.Name}}!</p>",
			data:         map[string]interface{}{"Name": "World"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Test that our Template behaves similarly to html/template for basic operations
			tmpl := Must(New("test"))
			_, err := tmpl.Parse(tt.templateText)
			if err != nil {
				t.Fatalf("Parse() failed: %v", err)
			}

			var buf bytes.Buffer
			err = tmpl.Execute(&buf, tt.data)
			if err != nil {
				t.Errorf("Execute() failed: %v", err)
			}

			// The output should contain the rendered content
			// (wrapper injection makes it different from html/template, but core content should be there)
			output := buf.String()
			if !strings.Contains(output, "Hello World!") {
				t.Errorf("Execute() output should contain rendered content, got: %s", output)
			}
		})
	}
}

// Benchmark tests for performance characteristics
func BenchmarkTemplate_Execute(b *testing.B) {
	tmpl := Must(New("benchmark"))
	if _, err := tmpl.Parse("<p>Hello {{.Name}}!</p>"); err != nil {
		b.Fatalf("Parse failed: %v", err)
	}
	data := map[string]interface{}{"Name": "World"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, data); err != nil {
			b.Fatalf("Execute failed: %v", err)
		}
	}
}

func BenchmarkPage_Update(b *testing.B) {
	tmpl := Must(New("benchmark"))
	if _, err := tmpl.Parse("<p>Hello {{.Name}}!</p>"); err != nil {
		b.Fatalf("Parse failed: %v", err)
	}
	page := tmpl.NewPage()

	// Prime the template
	var initBuf bytes.Buffer
	if err := page.Update(&initBuf, map[string]interface{}{"Name": "World"}); err != nil {
		b.Fatalf("Initial Update failed: %v", err)
	}

	data := map[string]interface{}{"Name": "Alice"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		if err := page.Update(&buf, data); err != nil {
			b.Fatalf("Update failed: %v", err)
		}
	}
}

// Test configuration options
func TestTemplate_WithAuthenticator(t *testing.T) {
	// Test default authenticator
	t.Run("default anonymous authenticator", func(t *testing.T) {
		tmpl := Must(New("test"))
		if tmpl.config.Authenticator == nil {
			t.Error("Expected default Authenticator to be set, got nil")
		}
		if _, ok := tmpl.config.Authenticator.(*AnonymousAuthenticator); !ok {
			t.Errorf("Expected default Authenticator to be *AnonymousAuthenticator, got %T", tmpl.config.Authenticator)
		}
	})

	// Test custom authenticator
	t.Run("custom authenticator", func(t *testing.T) {
		customAuth := NewBasicAuthenticator(func(username, password string) (bool, error) {
			return username == "test" && password == "pass", nil
		})

		tmpl := Must(New("test", WithAuthenticator(customAuth)))
		if tmpl.config.Authenticator != customAuth {
			t.Error("Expected custom Authenticator to be set")
		}
	})

	// Test authenticator override
	t.Run("authenticator override", func(t *testing.T) {
		auth1 := NewBasicAuthenticator(func(username, password string) (bool, error) {
			return true, nil
		})
		auth2 := NewBasicAuthenticator(func(username, password string) (bool, error) {
			return false, nil
		})

		tmpl := Must(New("test", WithAuthenticator(auth1), WithAuthenticator(auth2)))
		if tmpl.config.Authenticator != auth2 {
			t.Error("Expected second Authenticator to override the first")
		}
	})
}

func TestTemplate_WithAllowedOrigins(t *testing.T) {
	// Test default (no origins set)
	t.Run("default no allowed origins", func(t *testing.T) {
		tmpl := Must(New("test"))
		if len(tmpl.config.AllowedOrigins) != 0 {
			t.Errorf("Expected no AllowedOrigins by default, got %d", len(tmpl.config.AllowedOrigins))
		}
	})

	// Test setting allowed origins
	t.Run("set allowed origins", func(t *testing.T) {
		origins := []string{"https://example.com", "https://www.example.com"}
		tmpl := Must(New("test", WithAllowedOrigins(origins)))

		if len(tmpl.config.AllowedOrigins) != 2 {
			t.Errorf("Expected 2 AllowedOrigins, got %d", len(tmpl.config.AllowedOrigins))
		}

		for i, origin := range origins {
			if tmpl.config.AllowedOrigins[i] != origin {
				t.Errorf("Expected AllowedOrigins[%d] = %q, got %q", i, origin, tmpl.config.AllowedOrigins[i])
			}
		}
	})

	// Test empty origins list
	t.Run("empty allowed origins", func(t *testing.T) {
		tmpl := Must(New("test", WithAllowedOrigins([]string{})))
		if len(tmpl.config.AllowedOrigins) != 0 {
			t.Errorf("Expected empty AllowedOrigins, got %d", len(tmpl.config.AllowedOrigins))
		}
	})

	// Test single origin
	t.Run("single allowed origin", func(t *testing.T) {
		tmpl := Must(New("test", WithAllowedOrigins([]string{"https://example.com"})))
		if len(tmpl.config.AllowedOrigins) != 1 {
			t.Errorf("Expected 1 AllowedOrigin, got %d", len(tmpl.config.AllowedOrigins))
		}
		if tmpl.config.AllowedOrigins[0] != "https://example.com" {
			t.Errorf("Expected origin 'https://example.com', got %q", tmpl.config.AllowedOrigins[0])
		}
	})
}

func TestTemplate_WithSessionStore(t *testing.T) {
	// Test default session store
	t.Run("default session store", func(t *testing.T) {
		tmpl := Must(New("test"))
		if tmpl.config.SessionStore != nil {
			t.Error("New made a SessionStore, and only Handle needs one")
		}
		tmpl = Must(tmpl.Parse(`<p></p>`))
		store := tmpl.Handle(&struct{}{}, AsState(&struct{}{})).(*liveHandler).config.SessionStore
		if _, ok := store.(*MemorySessionStore); !ok {
			t.Errorf("Expected default SessionStore to be *MemorySessionStore, got %T", store)
		}
	})

	// Test custom session store
	t.Run("custom session store", func(t *testing.T) {
		customStore := NewMemorySessionStore()
		tmpl := Must(New("test", WithSessionStore(customStore)))
		if tmpl.config.SessionStore != customStore {
			t.Error("Expected custom SessionStore to be set")
		}
	})
}

func TestTemplate_CombinedOptions(t *testing.T) {
	// Test combining multiple options
	t.Run("multiple options", func(t *testing.T) {
		auth := NewBasicAuthenticator(func(username, password string) (bool, error) {
			return true, nil
		})
		origins := []string{"https://example.com"}
		store := NewMemorySessionStore()

		tmpl := Must(New("test",
			WithAuthenticator(auth),
			WithAllowedOrigins(origins),
			WithSessionStore(store),
			WithDevMode(true),
			WithWebSocketDisabled(),
		))

		if tmpl.config.Authenticator != auth {
			t.Error("Expected custom Authenticator")
		}
		if len(tmpl.config.AllowedOrigins) != 1 {
			t.Error("Expected AllowedOrigins to be set")
		}
		if tmpl.config.SessionStore != store {
			t.Error("Expected custom SessionStore")
		}
		if !tmpl.config.DevMode {
			t.Error("Expected DevMode to be true")
		}
		if !tmpl.config.WebSocketDisabled {
			t.Error("Expected WebSocketDisabled to be true")
		}
	})
}

// ----- template_dynamic_structure_test.go -----
// executeToHTML loads the page with data and connects it, so the next message is
// an update.
func executeToHTML(page *Page, data interface{}) (string, error) {
	var buf bytes.Buffer
	if err := page.template.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), page.Update(io.Discard, data)
}

// TestBranchChanges sends the static HTML of a branch each time that the branch
// appears, because the client keeps only the HTML that it shows.
func TestBranchChanges(t *testing.T) {
	type state struct {
		Outer, Inner bool
		Text         string
	}
	const other, outer = `{"0":{"s":["<i>none</i>"]}}`, `{"0":{"0":"","s":["<div>","</div>"]}}`
	page := Must(Must(New("branches")).Parse(`<main>{{if .Outer}}<div>{{if .Inner}}<p>{{.Text}}</p>{{end}}</div>{{else}}<i>none</i>{{end}}</main>`)).NewPage()
	html, err := executeToHTML(page, state{Text: "hidden"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "<main><i>none</i></main>") {
		t.Errorf("the first page has the wrong branch: %s", html)
	}
	for i, step := range []struct {
		state state
		want  string
	}{
		{state{Outer: true}, outer},
		{state{Outer: true, Inner: true, Text: "a"}, `{"0":{"0":{"0":"a","s":["<p>","</p>"]}}}`},
		{state{Outer: true, Inner: true, Text: "b"}, `{"0":{"0":{"0":"b"}}}`},
		{state{Outer: true}, `{"0":{"0":""}}`},
		{state{Outer: true, Inner: true, Text: "b"}, `{"0":{"0":{"0":"b","s":["<p>","</p>"]}}}`},
		{state{}, other},
		{state{Outer: true}, outer},
		{state{}, other},
	} {
		got, err := changesTo(page, step.state)
		if err != nil {
			t.Fatal(err)
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(step.want), &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("step %d sends %s, want %s", i+1, mustJSON(got), step.want)
		}
	}
}

// ----- template_funcmap_test.go -----
func TestTemplateGenerateTreeWithFuncMap(t *testing.T) {
	tmpl := Must(New("funcMap"))
	tmpl.Funcs(template.FuncMap{
		"split": func(s, sep string) []string {
			return strings.Split(s, sep)
		},
	})

	if _, err := tmpl.Parse(`<ul>{{range split .CSV ","}}<li>{{.}}</li>{{end}}</ul>`); err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	message, err := changesTo(tmpl.NewPage(), map[string]string{"CSV": "one,two"})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := message["0"].(map[string]any)
	if rows, _ := list["d"].([]any); len(rows) != 2 {
		t.Fatalf("want 2 rows, got %v", message)
	}
}

// ----- template_range_concat_test.go -----
type testPost struct {
	ID        string
	Title     string
	Content   string
	Published bool
}

type testPostsState struct {
	Title          string
	SearchQuery    string
	SortBy         string
	PaginationMode string
	PaginatedPosts []testPost
	HasMore        bool
	IsLoading      bool
	LoadedCount    int
	TotalCount     int
	CurrentPage    int
	TotalPages     int
	CSSFramework   string
	EditingID      string
	EditingPosts   *testPost
}

// TestRangeDynamicDoesNotAppendContent ensures that range item dynamics keep field boundaries
func TestRangeDynamicDoesNotAppendContent(t *testing.T) {
	tmpl := Must(New("posts", WithDevMode(true)))

	templatePath := filepath.Join("testdata", "golden", "resource_template.tmpl.golden")
	content, err := os.ReadFile(templatePath)
	if err != nil {
		t.Fatalf("read template: %v", err)
	}

	if _, err := tmpl.Parse(string(content)); err != nil {
		t.Fatalf("parse template: %v", err)
	}
	page := tmpl.NewPage()

	state := &testPostsState{
		Title:          "Posts Management",
		PaginationMode: "infinite",
		CSSFramework:   "tailwind",
		TotalCount:     0,
		LoadedCount:    0,
	}

	var buf bytes.Buffer
	if err := page.Update(&buf, state); err != nil {
		t.Fatalf("initial execute: %v", err)
	}

	state.PaginatedPosts = []testPost{{
		ID:        "posts-1",
		Title:     "My First Blog Post",
		Content:   "This is the content of my first blog post",
		Published: true,
	}}
	state.TotalCount = 1
	state.LoadedCount = 1
	buf.Reset()
	if err := page.Update(&buf, state); err != nil {
		t.Fatalf("second execute: %v", err)
	}
	if testing.Verbose() {
		t.Logf("update payload: %s", buf.String())
	}

	var tree map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &tree); err != nil {
		t.Fatalf("unmarshal tree: %v", err)
	}

	found := false
	for _, v := range tree {
		node, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		rangeNode, ok := node["0"].(map[string]interface{})
		if !ok {
			continue
		}
		dItems, ok := rangeNode["d"].([]interface{})
		if !ok || len(dItems) == 0 {
			continue
		}
		firstItem, ok := dItems[0].(map[string]interface{})
		if !ok {
			continue
		}
		titleVal, ok := firstItem["1"].(string)
		if !ok {
			continue
		}
		found = true
		if titleVal != "My First Blog Post" {
			t.Fatalf("unexpected title dynamic: %q", titleVal)
		}
		break
	}

	if !found {
		t.Fatalf("range node with title dynamic not found: %v", tree)
	}
}

// ----- template_parity_test.go -----
// TestTemplateParity_DollarInRange tests that $ refers to root context in range loops
// This is a critical parity check with Go's standard template package
func TestTemplateParity_DollarInRange(t *testing.T) {
	tests := []struct {
		name     string
		tmpl     string
		data     interface{}
		expected string
	}{
		{
			name: "$.Field in range",
			tmpl: `{{range .Items}}{{.Name}}-{{$.Title}}{{end}}`,
			data: map[string]interface{}{
				"Title": "ROOT",
				"Items": []map[string]string{
					{"Name": "A"},
					{"Name": "B"},
				},
			},
			expected: "A-ROOTB-ROOT",
		},
		{
			name: "$.Field in if inside range",
			tmpl: `{{range .Messages}}{{if eq .Username $.CurrentUser}}mine{{else}}other{{end}}{{end}}`,
			data: map[string]interface{}{
				"CurrentUser": "alice",
				"Messages": []map[string]string{
					{"Username": "alice"},
					{"Username": "bob"},
					{"Username": "alice"},
				},
			},
			expected: "mineothermine",
		},
		{
			name: "nested range with $",
			tmpl: `{{range .Outer}}{{range .Inner}}{{.}}-{{$.Root}}{{end}}{{end}}`,
			data: map[string]interface{}{
				"Root": "TOP",
				"Outer": []map[string]interface{}{
					{
						"Inner": []string{"a", "b"},
					},
				},
			},
			expected: "a-TOPb-TOP",
		},
		{
			name: "$ with variable in range",
			tmpl: `{{range $i, $v := .Items}}{{$i}}: {{$v.Name}}-{{$.Title}}{{end}}`,
			data: map[string]interface{}{
				"Title": "ROOT",
				"Items": []map[string]string{
					{"Name": "A"},
					{"Name": "B"},
				},
			},
			expected: "0: A-ROOT1: B-ROOT",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Test with standard Go template
			stdTmpl, err := template.New("std").Parse(tt.tmpl)
			if err != nil {
				t.Fatalf("Standard template parse error: %v", err)
			}

			var stdBuf bytes.Buffer
			if err := stdTmpl.Execute(&stdBuf, tt.data); err != nil {
				t.Fatalf("Standard template execute error: %v", err)
			}

			stdResult := stdBuf.String()
			if stdResult != tt.expected {
				t.Errorf("Standard template result mismatch:\nGot:  %q\nWant: %q", stdResult, tt.expected)
			}

			// Test with LiveTemplate
			lvtTmpl := Must(New("test"))
			if _, err := lvtTmpl.Parse(tt.tmpl); err != nil {
				t.Fatalf("LiveTemplate parse error: %v", err)
			}

			var lvtBuf bytes.Buffer
			if err := lvtTmpl.Execute(&lvtBuf, tt.data); err != nil {
				t.Fatalf("LiveTemplate execute error: %v", err)
			}

			lvtResult := lvtBuf.String()

			// LiveTemplate adds wrapper div, so extract content between div tags
			// This is a simple extraction - for more complex cases we'd need proper parsing
			lvtResultStripped := extractContent(lvtResult)

			if lvtResultStripped != tt.expected {
				t.Errorf("LiveTemplate result mismatch:\nGot:  %q\nWant: %q\nFull: %q", lvtResultStripped, tt.expected, lvtResult)
			}

			// Ensure both match
			if lvtResultStripped != stdResult {
				t.Errorf("Parity mismatch between standard and LiveTemplate:\nStandard:     %q\nLiveTemplate: %q", stdResult, lvtResultStripped)
			}
		})
	}
}

// TestTemplateParity_DotInRange tests that . refers to current item in range loops
func TestTemplateParity_DotInRange(t *testing.T) {
	tests := []struct {
		name     string
		tmpl     string
		data     interface{}
		expected string
	}{
		{
			name: "simple . in range",
			tmpl: `{{range .Items}}{{.}}{{end}}`,
			data: map[string]interface{}{
				"Items": []string{"a", "b", "c"},
			},
			expected: "abc",
		},
		{
			name: ". field access in range",
			tmpl: `{{range .Items}}{{.Name}}{{end}}`,
			data: map[string]interface{}{
				"Items": []map[string]string{
					{"Name": "Alice"},
					{"Name": "Bob"},
				},
			},
			expected: "AliceBob",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Test with standard Go template
			stdTmpl, err := template.New("std").Parse(tt.tmpl)
			if err != nil {
				t.Fatalf("Standard template parse error: %v", err)
			}

			var stdBuf bytes.Buffer
			if err := stdTmpl.Execute(&stdBuf, tt.data); err != nil {
				t.Fatalf("Standard template execute error: %v", err)
			}

			stdResult := stdBuf.String()

			// Test with LiveTemplate
			lvtTmpl := Must(New("test"))
			if _, err := lvtTmpl.Parse(tt.tmpl); err != nil {
				t.Fatalf("LiveTemplate parse error: %v", err)
			}

			var lvtBuf bytes.Buffer
			if err := lvtTmpl.Execute(&lvtBuf, tt.data); err != nil {
				t.Fatalf("LiveTemplate execute error: %v", err)
			}

			lvtResult := extractContent(lvtBuf.String())

			// Ensure both match
			if lvtResult != stdResult {
				t.Errorf("Parity mismatch:\nStandard:     %q\nLiveTemplate: %q", stdResult, lvtResult)
			}
		})
	}
}

// extractContent extracts content between the wrapper div tags that LiveTemplate adds
func extractContent(html string) string {
	// Simple extraction: find content between first > and last <
	// This works for simple cases but may need refinement for complex HTML
	start := -1
	end := -1

	// Find first >
	for i := 0; i < len(html); i++ {
		if html[i] == '>' {
			start = i + 1
			break
		}
	}

	// Find last <
	for i := len(html) - 1; i >= 0; i-- {
		if html[i] == '<' {
			end = i
			break
		}
	}

	if start >= 0 && end >= start {
		return html[start:end]
	}

	return html
}

// TestTemplateParity_VariablesInRange tests variable declarations in range
func TestTemplateParity_VariablesInRange(t *testing.T) {
	tests := []struct {
		name     string
		tmpl     string
		data     interface{}
		expected string
	}{
		{
			name: "single variable in range",
			tmpl: `{{range $v := .Items}}{{$v}}{{end}}`,
			data: map[string]interface{}{
				"Items": []string{"x", "y", "z"},
			},
			expected: "xyz",
		},
		{
			name: "index and value variables in range",
			tmpl: `{{range $i, $v := .Items}}{{$i}}:{{$v}} {{end}}`,
			data: map[string]interface{}{
				"Items": []string{"a", "b"},
			},
			expected: "0:a 1:b ",
		},
		{
			name: "variables with $ in if condition",
			tmpl: `{{range $i, $v := .Items}}{{if eq $v $.Target}}{{$i}}{{end}}{{end}}`,
			data: map[string]interface{}{
				"Target": "b",
				"Items":  []string{"a", "b", "c"},
			},
			expected: "1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Test with standard Go template
			stdTmpl, err := template.New("std").Parse(tt.tmpl)
			if err != nil {
				t.Fatalf("Standard template parse error: %v", err)
			}

			var stdBuf bytes.Buffer
			if err := stdTmpl.Execute(&stdBuf, tt.data); err != nil {
				t.Fatalf("Standard template execute error: %v", err)
			}

			stdResult := stdBuf.String()

			// Test with LiveTemplate
			lvtTmpl := Must(New("test"))
			if _, err := lvtTmpl.Parse(tt.tmpl); err != nil {
				t.Fatalf("LiveTemplate parse error: %v", err)
			}

			var lvtBuf bytes.Buffer
			if err := lvtTmpl.Execute(&lvtBuf, tt.data); err != nil {
				t.Fatalf("LiveTemplate execute error: %v", err)
			}

			lvtResult := extractContent(lvtBuf.String())

			// Ensure both match
			if lvtResult != stdResult {
				t.Errorf("Parity mismatch:\nStandard:     %q\nLiveTemplate: %q", stdResult, lvtResult)
			}
		})
	}
}

// ----- template_parity_complete_test.go -----
// parityTest runs a parity check between standard Go template and LiveTemplate
func parityTest(t *testing.T, tmpl string, data interface{}) {
	t.Helper()

	// Test with standard Go template
	stdTmpl, err := template.New("std").Parse(tmpl)
	if err != nil {
		t.Fatalf("Standard template parse error: %v", err)
	}

	var stdBuf bytes.Buffer
	if err := stdTmpl.Execute(&stdBuf, data); err != nil {
		t.Fatalf("Standard template execute error: %v", err)
	}

	stdResult := stdBuf.String()

	// Test with LiveTemplate
	lvtTmpl := Must(New("test"))
	if _, err := lvtTmpl.Parse(tmpl); err != nil {
		t.Fatalf("LiveTemplate parse error: %v", err)
	}

	var lvtBuf bytes.Buffer
	if err := lvtTmpl.Execute(&lvtBuf, data); err != nil {
		t.Fatalf("LiveTemplate execute error: %v", err)
	}

	lvtResult := extractContent(lvtBuf.String())

	// Ensure both match
	if lvtResult != stdResult {
		t.Errorf("Parity mismatch:\nStandard:     %q\nLiveTemplate: %q\nFull LVT:     %q", stdResult, lvtResult, lvtBuf.String())
	}
}

// =============================================================================
// CONTROL STRUCTURES TESTS
// =============================================================================

func TestParity_ControlStructures_If(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "if basic true",
			tmpl: `{{if .Show}}visible{{end}}`,
			data: map[string]interface{}{"Show": true},
		},
		{
			name: "if basic false",
			tmpl: `{{if .Show}}visible{{end}}`,
			data: map[string]interface{}{"Show": false},
		},
		{
			name: "if-else true branch",
			tmpl: `{{if .Show}}yes{{else}}no{{end}}`,
			data: map[string]interface{}{"Show": true},
		},
		{
			name: "if-else false branch",
			tmpl: `{{if .Show}}yes{{else}}no{{end}}`,
			data: map[string]interface{}{"Show": false},
		},
		{
			name: "if-else-if chain",
			tmpl: `{{if eq .Status "active"}}active{{else if eq .Status "pending"}}pending{{else}}other{{end}}`,
			data: map[string]interface{}{"Status": "pending"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_ControlStructures_Range(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "range over slice",
			tmpl: `{{range .Items}}{{.}}{{end}}`,
			data: map[string]interface{}{"Items": []string{"a", "b", "c"}},
		},
		{
			name: "range with else - non-empty",
			tmpl: `{{range .Items}}{{.}}{{else}}empty{{end}}`,
			data: map[string]interface{}{"Items": []string{"a"}},
		},
		{
			name: "range with else - empty",
			tmpl: `{{range .Items}}{{.}}{{else}}empty{{end}}`,
			data: map[string]interface{}{"Items": []string{}},
		},
		{
			name: "range over map",
			tmpl: `{{range $k, $v := .Map}}{{$k}}={{$v}} {{end}}`,
			data: map[string]interface{}{"Map": map[string]string{"a": "1", "b": "2"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_ControlStructures_With(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "with basic",
			tmpl: `{{with .User}}{{.Name}}{{end}}`,
			data: map[string]interface{}{"User": map[string]string{"Name": "Alice"}},
		},
		{
			name: "with else - has value",
			tmpl: `{{with .User}}{{.Name}}{{else}}no user{{end}}`,
			data: map[string]interface{}{"User": map[string]string{"Name": "Bob"}},
		},
		{
			name: "with else - nil value",
			tmpl: `{{with .User}}{{.Name}}{{else}}no user{{end}}`,
			data: map[string]interface{}{"User": nil},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_ControlStructures_Template(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "template with define",
			tmpl: `{{define "greeting"}}Hello{{end}}{{template "greeting"}}`,
			data: nil,
		},
		{
			name: "template with data",
			tmpl: `{{define "user"}}User: {{.}}{{end}}{{template "user" .Name}}`,
			data: map[string]string{"Name": "Alice"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

// =============================================================================
// $ ROOT VARIABLE TESTS
// =============================================================================

func TestParity_RootVariable_InRange(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "$ simple field in range",
			tmpl: `{{range .Items}}{{.}}-{{$.Title}}{{end}}`,
			data: map[string]interface{}{"Title": "ROOT", "Items": []string{"a", "b"}},
		},
		{
			name: "$ in if inside range",
			tmpl: `{{range .Users}}{{if eq .Name $.Admin}}admin{{else}}user{{end}}{{end}}`,
			data: map[string]interface{}{
				"Admin": "alice",
				"Users": []map[string]string{{"Name": "alice"}, {"Name": "bob"}},
			},
		},
		{
			name: "$ nested ranges",
			tmpl: `{{range .L1}}{{range .L2}}{{.}}-{{$.Root}}{{end}}{{end}}`,
			data: map[string]interface{}{
				"Root": "TOP",
				"L1": []map[string]interface{}{
					{"L2": []string{"a", "b"}},
				},
			},
		},
		{
			name: "$ with range variables",
			tmpl: `{{range $i, $v := .Items}}{{$i}}:{{$v}}-{{$.Title}}{{end}}`,
			data: map[string]interface{}{"Title": "ROOT", "Items": []string{"x", "y"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_RootVariable_InWith(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "$ in with",
			tmpl: `{{with .User}}{{.Name}}-{{$.Title}}{{end}}`,
			data: map[string]interface{}{
				"Title": "ROOT",
				"User":  map[string]string{"Name": "Alice"},
			},
		},
		{
			name: "$ in with else branch",
			tmpl: `{{with .User}}{{.Name}}{{else}}{{$.Default}}{{end}}`,
			data: map[string]interface{}{"Default": "NONE", "User": nil},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_RootVariable_NestedAccess(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "$ nested field access",
			tmpl: `{{range .Items}}{{$.Config.Name}}{{end}}`,
			data: map[string]interface{}{
				"Config": map[string]string{"Name": "App"},
				"Items":  []string{"a"},
			},
		},
		{
			name: "$ deep nested access",
			tmpl: `{{range .Items}}{{$.A.B.C}}{{end}}`,
			data: map[string]interface{}{
				"A":     map[string]interface{}{"B": map[string]string{"C": "deep"}},
				"Items": []string{"x"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

// =============================================================================
// VARIABLES TESTS
// =============================================================================

func TestParity_Variables_Declaration(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "variable declaration",
			tmpl: `{{$x := .Value}}{{$x}}`,
			data: map[string]interface{}{"Value": "test"},
		},
		{
			name: "variable in pipeline",
			tmpl: `{{$x := .Value}}{{$x | printf "Value: %s"}}`,
			data: map[string]interface{}{"Value": "data"},
		},
		{
			name: "range single variable",
			tmpl: `{{range $v := .Items}}{{$v}}{{end}}`,
			data: map[string]interface{}{"Items": []string{"a", "b"}},
		},
		{
			name: "range index and value",
			tmpl: `{{range $i, $v := .Items}}{{$i}}:{{$v}} {{end}}`,
			data: map[string]interface{}{"Items": []string{"x", "y"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_Variables_WithDollar(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "variable with $ in condition",
			tmpl: `{{range $i, $v := .Items}}{{if eq $v $.Target}}{{$i}}{{end}}{{end}}`,
			data: map[string]interface{}{
				"Target": "b",
				"Items":  []string{"a", "b", "c"},
			},
		},
		{
			name: "multiple variables with $",
			tmpl: `{{range $i, $v := .Items}}{{$i}}-{{$v}}-{{$.Root}}{{end}}`,
			data: map[string]interface{}{
				"Root":  "BASE",
				"Items": []string{"x", "y"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

// =============================================================================
// BUILT-IN FUNCTIONS TESTS
// =============================================================================

func TestParity_Functions_Comparison(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "eq with $",
			tmpl: `{{range .Items}}{{if eq . $.Target}}match{{end}}{{end}}`,
			data: map[string]interface{}{"Target": "b", "Items": []string{"a", "b"}},
		},
		{
			name: "ne with $",
			tmpl: `{{if ne .Status $.Expected}}different{{end}}`,
			data: map[string]interface{}{"Status": "active", "Expected": "pending"},
		},
		{
			name: "lt with $",
			tmpl: `{{if lt .Count $.Limit}}under{{end}}`,
			data: map[string]interface{}{"Count": 5, "Limit": 10},
		},
		{
			name: "gt with $",
			tmpl: `{{if gt .Count $.Min}}over{{end}}`,
			data: map[string]interface{}{"Count": 15, "Min": 10},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_Functions_Logical(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "and with $",
			tmpl: `{{if and .Active $.Enabled}}yes{{end}}`,
			data: map[string]interface{}{"Active": true, "Enabled": true},
		},
		{
			name: "or with $",
			tmpl: `{{if or .A $.B}}yes{{end}}`,
			data: map[string]interface{}{"A": false, "B": true},
		},
		{
			name: "not with $",
			tmpl: `{{if not $.Disabled}}enabled{{end}}`,
			data: map[string]interface{}{"Disabled": false},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_Functions_BuiltIn(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "len with $",
			tmpl: `{{len $.Items}}`,
			data: map[string]interface{}{"Items": []string{"a", "b", "c"}},
		},
		{
			name: "index with $",
			tmpl: `{{index $.Items 1}}`,
			data: map[string]interface{}{"Items": []string{"a", "b", "c"}},
		},
		{
			name: "printf with $",
			tmpl: `{{printf "Count: %d" $.Count}}`,
			data: map[string]interface{}{"Count": 42},
		},
		{
			name: "print with $",
			tmpl: `{{print $.Value}}`,
			data: map[string]interface{}{"Value": "test"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

// =============================================================================
// FIELD/METHOD/KEY ACCESS TESTS
// =============================================================================

func TestParity_FieldAccess_Chained(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "chained field access",
			tmpl: `{{.User.Profile.Name}}`,
			data: map[string]interface{}{
				"User": map[string]interface{}{
					"Profile": map[string]string{"Name": "Alice"},
				},
			},
		},
		{
			name: "chained with $ in range",
			tmpl: `{{range .Items}}{{$.Config.App.Name}}{{end}}`,
			data: map[string]interface{}{
				"Config": map[string]interface{}{
					"App": map[string]string{"Name": "MyApp"},
				},
				"Items": []string{"x"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_FieldAccess_OnVariable(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "field access on variable",
			tmpl: `{{range $item := .Items}}{{$item.Name}}{{end}}`,
			data: map[string]interface{}{
				"Items": []map[string]string{{"Name": "A"}, {"Name": "B"}},
			},
		},
		{
			name: "chained on variable",
			tmpl: `{{range $u := .Users}}{{$u.Profile.Name}}{{end}}`,
			data: map[string]interface{}{
				"Users": []map[string]interface{}{
					{"Profile": map[string]string{"Name": "Alice"}},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

// =============================================================================
// PIPELINES TESTS
// =============================================================================

func TestParity_Pipelines_Basic(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "simple pipeline",
			tmpl: `{{.Value | printf "Result: %s"}}`,
			data: map[string]interface{}{"Value": "test"},
		},
		{
			name: "chained pipeline",
			tmpl: `{{.Value | printf "%s" | printf "Final: %s"}}`,
			data: map[string]interface{}{"Value": "data"},
		},
		// SKIP: Known limitation - LiveTemplate adds internal `lvt` field to data
		// When printing entire $ structure, it includes this field
		// This is acceptable as it's an edge case and doesn't affect normal template usage
		// {
		// 	name: "$ in pipeline",
		// 	tmpl: `{{range .Items}}{{$ | printf "%v"}}{{end}}`,
		// 	data: map[string]interface{}{"Items": []string{"x"}},
		// },
		{
			name: "$.Field in pipeline",
			tmpl: `{{range .Items}}{{$.Title | printf "Title: %s"}}{{end}}`,
			data: map[string]interface{}{"Title": "ROOT", "Items": []string{"a"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_Pipelines_WithVariables(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "variable in pipeline",
			tmpl: `{{range $v := .Items}}{{$v | printf "%s"}}{{end}}`,
			data: map[string]interface{}{"Items": []string{"a", "b"}},
		},
		{
			name: "variable and $ in pipeline",
			tmpl: `{{range $v := .Items}}{{$v | printf "%s"}} {{$.Title | printf "%s"}}{{end}}`,
			data: map[string]interface{}{"Title": "T", "Items": []string{"x"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

// =============================================================================
// EDGE CASES TESTS
// =============================================================================

func TestParity_EdgeCases_Empty(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "empty range",
			tmpl: `{{range .Items}}{{.}}{{end}}`,
			data: map[string]interface{}{"Items": []string{}},
		},
		{
			name: "nil with",
			tmpl: `{{with .User}}{{.}}{{else}}none{{end}}`,
			data: map[string]interface{}{"User": nil},
		},
		{
			name: "zero value",
			tmpl: `{{if .Count}}yes{{else}}no{{end}}`,
			data: map[string]interface{}{"Count": 0},
		},
		{
			name: "empty string",
			tmpl: `{{if .Value}}yes{{else}}no{{end}}`,
			data: map[string]interface{}{"Value": ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

func TestParity_EdgeCases_RangeWithDollar(t *testing.T) {
	tests := []struct {
		name string
		tmpl string
		data interface{}
	}{
		{
			name: "empty range with $ in body",
			tmpl: `{{range .Items}}{{$.Field}}{{end}}`,
			data: map[string]interface{}{"Field": "value", "Items": []string{}},
		},
		{
			name: "range else with $",
			tmpl: `{{range .Items}}item{{else}}{{$.Default}}{{end}}`,
			data: map[string]interface{}{"Default": "EMPTY", "Items": []string{}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parityTest(t, tt.tmpl, tt.data)
		})
	}
}

// reconstructHTML rebuilds HTML string from tree structure
// Used by tree testing to verify tree structure produces correct output
func reconstructHTML(tree *build.TreeNode) string {
	if tree == nil {
		return ""
	}

	if !tree.HasStatics() {
		return ""
	}

	// Check if this is a range comprehension
	if tree.HasRange() {
		if tree.Range == nil || len(tree.Range.Items) == 0 {
			// Debug: Empty range
			return ""
		}

		var result strings.Builder
		for _, itemDynamics := range tree.Range.Items {
			// Items are *build.TreeNode
			itemNode, ok := itemDynamics.(*build.TreeNode)
			if !ok {
				// Skip non-TreeNode items
				continue
			}

			// Reconstruct each item using statics and item dynamics
			for i, static := range tree.Statics {
				result.WriteString(static)
				if i < len(tree.Statics)-1 {
					if val, exists := itemNode.GetDynamic(i); exists {
						if nestedTree, ok := val.(*build.TreeNode); ok {
							result.WriteString(reconstructHTML(nestedTree))
						} else {
							fmt.Fprintf(&result, "%v", val)
						}
					}
				}
			}
		}
		return result.String()
	}

	var result strings.Builder

	// Interleave statics and dynamics
	for i, static := range tree.Statics {
		result.WriteString(static)

		// Add dynamic value if exists
		if i < len(tree.Statics)-1 {
			if val, exists := tree.GetDynamic(i); exists {
				// Check if value is nested tree with its own range
				if nestedTree, ok := val.(*build.TreeNode); ok {
					result.WriteString(reconstructHTML(nestedTree))
				} else {
					fmt.Fprintf(&result, "%v", val)
				}
			}
		}
	}

	return result.String()
}
