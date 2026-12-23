package context

import (
	"html/template"
	"reflect"
	"strings"
	"testing"
)

func TestNewTemplateContext(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		devMode  bool
	}{
		{
			name:     "nil messages",
			messages: nil,
			devMode:  false,
		},
		{
			name:     "empty messages",
			messages: map[string]string{},
			devMode:  true,
		},
		{
			name: "with errors",
			messages: map[string]string{
				"email": "Invalid email",
				"name":  "Required",
			},
			devMode: false,
		},
		{
			name: "with flash messages",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
				"_flash:error":   "Something went wrong",
			},
			devMode: true,
		},
		{
			name: "with mixed errors and flash",
			messages: map[string]string{
				"email":          "Invalid email",
				"_flash:success": "Partial save completed",
			},
			devMode: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, tt.devMode)
			if ctx == nil {
				t.Fatal("NewTemplateContext returned nil")
			}
			if ctx.DevMode != tt.devMode {
				t.Errorf("DevMode = %v, want %v", ctx.DevMode, tt.devMode)
			}
		})
	}
}

func TestTemplateContext_Error(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		field    string
		want     string
	}{
		{
			name:     "nil messages map",
			messages: nil,
			field:    "email",
			want:     "",
		},
		{
			name:     "empty messages map",
			messages: map[string]string{},
			field:    "email",
			want:     "",
		},
		{
			name: "field exists",
			messages: map[string]string{
				"email": "Invalid email",
			},
			field: "email",
			want:  "Invalid email",
		},
		{
			name: "field does not exist",
			messages: map[string]string{
				"email": "Invalid email",
			},
			field: "name",
			want:  "",
		},
		{
			name: "flash message not returned as error",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
			},
			field: "success",
			want:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.Error(tt.field)
			if got != tt.want {
				t.Errorf("Error(%q) = %q, want %q", tt.field, got, tt.want)
			}
		})
	}
}

func TestTemplateContext_HasError(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		field    string
		want     bool
	}{
		{
			name:     "nil messages map",
			messages: nil,
			field:    "email",
			want:     false,
		},
		{
			name:     "empty messages map",
			messages: map[string]string{},
			field:    "email",
			want:     false,
		},
		{
			name: "field exists",
			messages: map[string]string{
				"email": "Invalid email",
			},
			field: "email",
			want:  true,
		},
		{
			name: "field does not exist",
			messages: map[string]string{
				"email": "Invalid email",
			},
			field: "name",
			want:  false,
		},
		{
			name: "field exists with empty value",
			messages: map[string]string{
				"email": "",
			},
			field: "email",
			want:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.HasError(tt.field)
			if got != tt.want {
				t.Errorf("HasError(%q) = %v, want %v", tt.field, got, tt.want)
			}
		})
	}
}

func TestTemplateContext_ErrorTag(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		field    string
		want     template.HTML
	}{
		{
			name:     "nil messages map",
			messages: nil,
			field:    "email",
			want:     "",
		},
		{
			name:     "field not in map",
			messages: map[string]string{},
			field:    "email",
			want:     "",
		},
		{
			name: "field exists",
			messages: map[string]string{
				"email": "Invalid email",
			},
			field: "email",
			want:  "<small>Invalid email</small>",
		},
		{
			name: "field does not exist",
			messages: map[string]string{
				"email": "Invalid email",
			},
			field: "name",
			want:  "",
		},
		{
			name: "HTML chars in message are escaped",
			messages: map[string]string{
				"count": "must be <10 & >0",
			},
			field: "count",
			want:  "<small>must be &lt;10 &amp; &gt;0</small>",
		},
		{
			name: "flash message key returns empty",
			messages: map[string]string{
				"_flash:success": "Saved!",
			},
			field: "_flash:success",
			want:  "",
		},
		{
			name: "empty error message returns empty",
			messages: map[string]string{
				"email": "",
			},
			field: "email",
			want:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.ErrorTag(tt.field)
			if got != tt.want {
				t.Errorf("ErrorTag(%q) = %q, want %q", tt.field, got, tt.want)
			}
		})
	}
}

func TestTemplateContext_Redact(t *testing.T) {
	tests := []struct {
		name  string
		field string
		want  template.HTML
	}{
		{
			name:  "simple field",
			field: "passport",
			want:  `<span data-lvt-redact="passport"></span>`,
		},
		{
			name:  "snake_case field",
			field: "tax_id",
			want:  `<span data-lvt-redact="tax_id"></span>`,
		},
		{
			name:  "empty field name",
			field: "",
			want:  `<span data-lvt-redact=""></span>`,
		},
		{
			name:  "HTML-special chars in name are escaped",
			field: `x"><script>alert(1)</script>`,
			want:  `<span data-lvt-redact="x&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;"></span>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(nil, false)
			got := ctx.Redact(tt.field)
			if got != tt.want {
				t.Errorf("Redact(%q) = %q, want %q", tt.field, got, tt.want)
			}
		})
	}
}

// TestTemplateContext_Redact_RendersAsElement guards that Redact emits a live
// element in content context (not escaped to text), so the client can find it
// by attribute. The name stays escaped inside the attribute.
func TestTemplateContext_Redact_RendersAsElement(t *testing.T) {
	ctx := NewTemplateContext(nil, false)
	data := map[string]any{"lvt": ctx}
	tmpl := template.Must(template.New("c").Parse(`<p>{{.lvt.Redact "passport"}}</p>`))
	var buf strings.Builder
	if err := tmpl.Execute(&buf, data); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got, want := buf.String(), `<p><span data-lvt-redact="passport"></span></p>`; got != want {
		t.Errorf("got %q, want %q — Redact must render as a live element in content", got, want)
	}
}

func TestTemplateContext_AriaInvalid(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		field    string
		want     template.HTMLAttr
	}{
		{
			name:     "nil messages",
			messages: nil,
			field:    "email",
			want:     "",
		},
		{
			name:     "no error for field",
			messages: map[string]string{"title": "Required"},
			field:    "email",
			want:     "",
		},
		{
			name:     "error exists",
			messages: map[string]string{"email": "Invalid"},
			field:    "email",
			want:     `aria-invalid="true"`,
		},
		{
			name:     "flash key returns empty",
			messages: map[string]string{"_flash:success": "OK"},
			field:    "_flash:success",
			want:     "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.AriaInvalid(tt.field)
			if got != tt.want {
				t.Errorf("AriaInvalid(%q) = %q, want %q", tt.field, got, tt.want)
			}
		})
	}
}

func TestTemplateContext_HasAnyError(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		want     bool
	}{
		{
			name:     "nil messages map",
			messages: nil,
			want:     false,
		},
		{
			name:     "empty messages map",
			messages: map[string]string{},
			want:     false,
		},
		{
			name: "one error",
			messages: map[string]string{
				"email": "Invalid email",
			},
			want: true,
		},
		{
			name: "multiple errors",
			messages: map[string]string{
				"email": "Invalid email",
				"name":  "Required",
			},
			want: true,
		},
		{
			name: "only flash messages - no errors",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
				"_flash:info":    "Welcome back",
			},
			want: false,
		},
		{
			name: "mixed errors and flash",
			messages: map[string]string{
				"email":          "Invalid email",
				"_flash:success": "Partial save",
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.HasAnyError()
			if got != tt.want {
				t.Errorf("HasAnyError() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTemplateContext_AllErrors(t *testing.T) {
	tests := []struct {
		name       string
		messages   map[string]string
		wantErrors map[string]string
	}{
		{
			name:       "nil messages map",
			messages:   nil,
			wantErrors: map[string]string{},
		},
		{
			name:       "empty messages map",
			messages:   map[string]string{},
			wantErrors: map[string]string{},
		},
		{
			name: "with errors only",
			messages: map[string]string{
				"email": "Invalid email",
				"name":  "Required",
			},
			wantErrors: map[string]string{
				"email": "Invalid email",
				"name":  "Required",
			},
		},
		{
			name: "flash messages excluded",
			messages: map[string]string{
				"email":          "Invalid email",
				"_flash:success": "Changes saved!",
				"_flash:info":    "Welcome",
			},
			wantErrors: map[string]string{
				"email": "Invalid email",
			},
		},
		{
			name: "only flash messages",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
			},
			wantErrors: map[string]string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.AllErrors()

			if got == nil {
				t.Error("AllErrors() returned nil, want non-nil map")
			}

			if !reflect.DeepEqual(got, tt.wantErrors) {
				t.Errorf("AllErrors() = %v, want %v", got, tt.wantErrors)
			}

			got["test_mutation"] = "should not affect internal state"
			got2 := ctx.AllErrors()
			if _, exists := got2["test_mutation"]; exists {
				t.Error("Mutation of AllErrors() return value affected internal state")
			}
		})
	}
}

// Flash message tests

func TestTemplateContext_Flash(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		key      string
		want     string
	}{
		{
			name:     "nil messages map",
			messages: nil,
			key:      "success",
			want:     "",
		},
		{
			name:     "empty messages map",
			messages: map[string]string{},
			key:      "success",
			want:     "",
		},
		{
			name: "flash key exists",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
			},
			key:  "success",
			want: "Changes saved!",
		},
		{
			name: "flash key does not exist",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
			},
			key:  "error",
			want: "",
		},
		{
			name: "error not returned as flash",
			messages: map[string]string{
				"email": "Invalid email",
			},
			key:  "email",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.Flash(tt.key)
			if got != tt.want {
				t.Errorf("Flash(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

func TestTemplateContext_HasFlash(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		key      string
		want     bool
	}{
		{
			name:     "nil messages map",
			messages: nil,
			key:      "success",
			want:     false,
		},
		{
			name:     "empty messages map",
			messages: map[string]string{},
			key:      "success",
			want:     false,
		},
		{
			name: "flash key exists",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
			},
			key:  "success",
			want: true,
		},
		{
			name: "flash key does not exist",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
			},
			key:  "error",
			want: false,
		},
		{
			name: "flash key exists with empty value",
			messages: map[string]string{
				"_flash:warning": "",
			},
			key:  "warning",
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.HasFlash(tt.key)
			if got != tt.want {
				t.Errorf("HasFlash(%q) = %v, want %v", tt.key, got, tt.want)
			}
		})
	}
}

func TestTemplateContext_HasAnyFlash(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		want     bool
	}{
		{
			name:     "nil messages map",
			messages: nil,
			want:     false,
		},
		{
			name:     "empty messages map",
			messages: map[string]string{},
			want:     false,
		},
		{
			name: "one flash message",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
			},
			want: true,
		},
		{
			name: "multiple flash messages",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
				"_flash:info":    "Welcome back",
			},
			want: true,
		},
		{
			name: "only errors - no flash",
			messages: map[string]string{
				"email": "Invalid email",
				"name":  "Required",
			},
			want: false,
		},
		{
			name: "mixed errors and flash",
			messages: map[string]string{
				"email":          "Invalid email",
				"_flash:success": "Partial save",
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.HasAnyFlash()
			if got != tt.want {
				t.Errorf("HasAnyFlash() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTemplateContext_AllFlash(t *testing.T) {
	tests := []struct {
		name      string
		messages  map[string]string
		wantFlash map[string]string
	}{
		{
			name:      "nil messages map",
			messages:  nil,
			wantFlash: map[string]string{},
		},
		{
			name:      "empty messages map",
			messages:  map[string]string{},
			wantFlash: map[string]string{},
		},
		{
			name: "with flash only",
			messages: map[string]string{
				"_flash:success": "Changes saved!",
				"_flash:info":    "Welcome",
			},
			wantFlash: map[string]string{
				"success": "Changes saved!",
				"info":    "Welcome",
			},
		},
		{
			name: "errors excluded from flash",
			messages: map[string]string{
				"email":          "Invalid email",
				"_flash:success": "Changes saved!",
			},
			wantFlash: map[string]string{
				"success": "Changes saved!",
			},
		},
		{
			name: "only errors",
			messages: map[string]string{
				"email": "Invalid email",
			},
			wantFlash: map[string]string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.AllFlash()

			if got == nil {
				t.Error("AllFlash() returned nil, want non-nil map")
			}

			if !reflect.DeepEqual(got, tt.wantFlash) {
				t.Errorf("AllFlash() = %v, want %v", got, tt.wantFlash)
			}

			got["test_mutation"] = "should not affect internal state"
			got2 := ctx.AllFlash()
			if _, exists := got2["test_mutation"]; exists {
				t.Error("Mutation of AllFlash() return value affected internal state")
			}
		})
	}
}

func TestTemplateContext_AriaDisabled(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		fields   []string
		want     template.HTMLAttr
	}{
		{
			name:     "nil messages",
			messages: nil,
			fields:   []string{"email"},
			want:     "",
		},
		{
			name:     "empty messages",
			messages: map[string]string{},
			fields:   []string{"email"},
			want:     "",
		},
		{
			name:     "no error for field",
			messages: map[string]string{"title": "Required"},
			fields:   []string{"email"},
			want:     "",
		},
		{
			name:     "error exists",
			messages: map[string]string{"email": "Invalid"},
			fields:   []string{"email"},
			want:     `aria-disabled="true"`,
		},
		{
			name:     "flash key returns empty",
			messages: map[string]string{"_flash:success": "OK"},
			fields:   []string{"_flash:success"},
			want:     "",
		},
		{
			name:     "multiple fields none with error",
			messages: map[string]string{},
			fields:   []string{"email", "name", "phone"},
			want:     "",
		},
		{
			name:     "multiple fields one with error",
			messages: map[string]string{"name": "Required"},
			fields:   []string{"email", "name", "phone"},
			want:     `aria-disabled="true"`,
		},
		{
			name:     "multiple fields all with errors",
			messages: map[string]string{"email": "Invalid", "name": "Required"},
			fields:   []string{"email", "name"},
			want:     `aria-disabled="true"`,
		},
		{
			name:     "no fields provided",
			messages: map[string]string{"email": "Invalid"},
			fields:   []string{},
			want:     "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.AriaDisabled(tt.fields...)
			if got != tt.want {
				t.Errorf("AriaDisabled(%v) = %q, want %q", tt.fields, got, tt.want)
			}
		})
	}
}

func TestTemplateContext_FlashTag(t *testing.T) {
	tests := []struct {
		name     string
		messages map[string]string
		key      string
		want     template.HTML
	}{
		{
			name:     "nil messages",
			messages: nil,
			key:      "success",
			want:     "",
		},
		{
			name:     "key not in map",
			messages: map[string]string{},
			key:      "success",
			want:     "",
		},
		{
			name:     "success flash uses output with status role",
			messages: map[string]string{"_flash:success": "Saved!"},
			key:      "success",
			want:     `<output role="status" data-flash="success">Saved!</output>`,
		},
		{
			name:     "error flash uses output with alert role",
			messages: map[string]string{"_flash:error": "Failed"},
			key:      "error",
			want:     `<output role="alert" data-flash="error">Failed</output>`,
		},
		{
			name:     "warning flash uses output with status role",
			messages: map[string]string{"_flash:warning": "Watch out"},
			key:      "warning",
			want:     `<output role="status" data-flash="warning">Watch out</output>`,
		},
		{
			name:     "info flash uses output with status role",
			messages: map[string]string{"_flash:info": "FYI"},
			key:      "info",
			want:     `<output role="status" data-flash="info">FYI</output>`,
		},
		{
			name:     "HTML chars escaped in message",
			messages: map[string]string{"_flash:success": "<script>alert(1)</script>"},
			key:      "success",
			want:     `<output role="status" data-flash="success">&lt;script&gt;alert(1)&lt;/script&gt;</output>`,
		},
		{
			name:     "empty flash message returns empty",
			messages: map[string]string{"_flash:success": ""},
			key:      "success",
			want:     "",
		},
		{
			name:     "custom key uses output with status role",
			messages: map[string]string{"_flash:custom": "Hello"},
			key:      "custom",
			want:     `<output role="status" data-flash="custom">Hello</output>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := NewTemplateContext(tt.messages, false)
			got := ctx.FlashTag(tt.key)
			if got != tt.want {
				t.Errorf("FlashTag(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

func ExampleNewTemplateContext() {
	errors := map[string]string{
		"email": "Invalid email format",
		"name":  "Name is required",
	}
	ctx := NewTemplateContext(errors, true)

	if ctx.HasError("email") {
		println(ctx.Error("email"))
	}
}

// the benchmark can show the cost of eagerly precomputing methods a template does not
// reference.
// behavior) against a referenced-only set. nil == the "before"; a set that omits the
// unreferenced methods == the "after". The all_referenced case guards against the
// allow-set map lookup itself being a regression.
func TestTemplateContext_ConcurrentReads(t *testing.T) {
	errors := map[string]string{
		"field1": "error1",
		"field2": "error2",
	}
	ctx := NewTemplateContext(errors, false)

	done := make(chan bool)
	for i := 0; i < 10; i++ {
		go func() {
			for j := 0; j < 100; j++ {
				_ = ctx.Error("field1")
				_ = ctx.HasError("field2")
				_ = ctx.HasAnyError()
				_ = ctx.AllErrors()
			}
			done <- true
		}()
	}

	for i := 0; i < 10; i++ {
		<-done
	}
}

// Test lvt field collision in struct
// Test lvt JSON tag collision in struct
// Test lvt key collision in map
// Test nil pointer handling
// Test comma-only JSON tag
