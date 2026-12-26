package livetemplate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/go-playground/validator/v10"
)

func TestToSnakeCase(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Increment", "increment"},
		{"AddItem", "add_item"},
		{"UpdateUserProfile", "update_user_profile"},
		{"HTTPHandler", "h_t_t_p_handler"}, // edge case - consecutive caps
		{"", ""},
		{"a", "a"},
		{"A", "a"},
		{"PasswordConfirmation", "password_confirmation"},
		{"PhoneNumber", "phone_number"},
	}

	for _, tt := range tests {
		result := toSnakeCase(tt.input)
		if result != tt.expected {
			t.Errorf("toSnakeCase(%q) = %q, expected %q", tt.input, result, tt.expected)
		}
	}
}

func TestFormatFieldName(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"", ""},
		{"Title", "Title"},
		{"Email", "Email"},
		{"PhoneNumber", "Phone Number"},
		{"PasswordConfirmation", "Password Confirmation"},
		{"URLField", "URL Field"},
		{"A", "A"},
	}

	for _, tt := range tests {
		result := formatFieldName(tt.input)
		if result != tt.expected {
			t.Errorf("formatFieldName(%q) = %q, expected %q", tt.input, result, tt.expected)
		}
	}
}

func TestValidationToMultiError(t *testing.T) {
	validate := validator.New()

	type TestInput struct {
		Email                string `validate:"required,email"`
		Website              string `validate:"required,url"`
		PasswordConfirmation string `validate:"required,eqfield=Password"`
		Password             string `validate:"required,min=8"`
	}

	input := TestInput{
		Email:                "not-an-email",
		Website:              "not-a-url",
		PasswordConfirmation: "short",
		Password:             "short",
	}

	err := validate.Struct(input)
	if err == nil {
		t.Fatal("expected validation error")
	}

	multiErr := ValidationToMultiError(err)

	// Check that we got field errors
	if len(multiErr) == 0 {
		t.Fatal("expected at least one field error")
	}

	// Verify field names are snake_case
	fieldMap := make(map[string]string)
	for _, fe := range multiErr {
		fieldMap[fe.Field] = fe.Message
	}

	// email field should use snake_case
	if msg, ok := fieldMap["email"]; ok {
		if msg != "Email must be a valid email address" {
			t.Errorf("email message = %q, want %q", msg, "Email must be a valid email address")
		}
	}

	// website field should use snake_case
	if msg, ok := fieldMap["website"]; ok {
		if msg != "Website must be a valid URL" {
			t.Errorf("website message = %q, want %q", msg, "Website must be a valid URL")
		}
	}

	// password_confirmation should use snake_case (multi-word)
	if msg, ok := fieldMap["password_confirmation"]; ok {
		if msg != "Password Confirmation must match Password" {
			t.Errorf("password_confirmation message = %q, want %q", msg, "Password Confirmation must match Password")
		}
	}

	// password should use snake_case and have min message
	if msg, ok := fieldMap["password"]; ok {
		if msg != "Password must be at least 8 characters" {
			t.Errorf("password message = %q, want %q", msg, "Password must be at least 8 characters")
		}
	}
}

func TestMethodNameToActions(t *testing.T) {
	tests := []struct {
		methodName string
		expected   []string
	}{
		{"Increment", []string{"increment", "Increment"}},
		{"AddItem", []string{"addItem", "add_item", "add-item", "AddItem"}},
		{"SaveDraft", []string{"saveDraft", "save_draft", "save-draft", "SaveDraft"}},
	}

	for _, tt := range tests {
		result := methodNameToActions(tt.methodName)
		if len(result) != len(tt.expected) {
			t.Errorf("methodNameToActions(%q) = %v, expected %v", tt.methodName, result, tt.expected)
			continue
		}
		for i, exp := range tt.expected {
			found := false
			for _, r := range result {
				if r == exp {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("methodNameToActions(%q)[%d] missing %q, got %v", tt.methodName, i, exp, result)
			}
		}
	}
}

// ============================================================================
// Controller+State Pattern Tests
// ============================================================================

// Test state for dispatch pattern
type testCounterState struct {
	Count int
}

// Test controller for dispatch pattern
type testCounterController struct {
	IncrementCalled bool
	AddCalled       bool
}

// Method signature: (state, ctx) -> (state, error)
func (c *testCounterController) Increment(state testCounterState, ctx *Context) (testCounterState, error) {
	c.IncrementCalled = true
	state.Count++
	return state, nil
}

func (c *testCounterController) Add(state testCounterState, ctx *Context) (testCounterState, error) {
	c.AddCalled = true
	amount := ctx.GetInt("amount")
	if amount == 0 {
		amount = 1
	}
	state.Count += amount
	return state, nil
}

func (c *testCounterController) FailingAction(state testCounterState, ctx *Context) (testCounterState, error) {
	return state, errors.New("action failed")
}

// Invalid signature - should be ignored
func (c *testCounterController) WrongSig(state testCounterState) (testCounterState, error) {
	return state, nil
}

func TestDispatchWithState_Increment(t *testing.T) {
	ctrl := &testCounterController{}
	state := testCounterState{Count: 5}
	ctx := NewContext(context.TODO(), "increment", nil)

	newState, err := DispatchWithState(ctrl, state, ctx)
	if err != nil {
		t.Fatalf("DispatchWithState failed: %v", err)
	}

	result, ok := newState.(testCounterState)
	if !ok {
		t.Fatalf("Expected testCounterState, got %T", newState)
	}

	if result.Count != 6 {
		t.Errorf("Count = %d, want 6", result.Count)
	}

	if !ctrl.IncrementCalled {
		t.Error("Increment was not called on controller")
	}
}

func TestDispatchWithState_WithData(t *testing.T) {
	ctrl := &testCounterController{}
	state := testCounterState{Count: 10}
	data := map[string]interface{}{"amount": float64(5)} // JSON numbers are float64
	ctx := NewContext(context.TODO(), "add", data)

	newState, err := DispatchWithState(ctrl, state, ctx)
	if err != nil {
		t.Fatalf("DispatchWithState failed: %v", err)
	}

	result := newState.(testCounterState)
	if result.Count != 15 {
		t.Errorf("Count = %d, want 15", result.Count)
	}
}

func TestDispatchWithState_MethodNotFound(t *testing.T) {
	ctrl := &testCounterController{}
	state := testCounterState{}
	ctx := NewContext(context.TODO(), "nonexistent", nil)

	_, err := DispatchWithState(ctrl, state, ctx)
	if !errors.Is(err, ErrMethodNotFound) {
		t.Errorf("Expected ErrMethodNotFound, got %v", err)
	}
}

func TestDispatchWithState_EmptyAction(t *testing.T) {
	ctrl := &testCounterController{}
	state := testCounterState{}
	ctx := NewContext(context.TODO(), "", nil)

	_, err := DispatchWithState(ctrl, state, ctx)
	if !errors.Is(err, ErrMethodNotFound) {
		t.Errorf("Expected ErrMethodNotFound for empty action, got %v", err)
	}
}

func TestDispatchWithState_NilContext(t *testing.T) {
	ctrl := &testCounterController{}
	state := testCounterState{}

	_, err := DispatchWithState(ctrl, state, nil)
	if !errors.Is(err, ErrMethodNotFound) {
		t.Errorf("Expected ErrMethodNotFound for nil context, got %v", err)
	}
}

func TestDispatchWithState_MethodReturnsError(t *testing.T) {
	ctrl := &testCounterController{}
	state := testCounterState{}
	ctx := NewContext(context.TODO(), "failingAction", nil)

	_, err := DispatchWithState(ctrl, state, ctx)
	if err == nil {
		t.Fatal("Expected error from method")
	}
	if err.Error() != "action failed" {
		t.Errorf("Expected 'action failed', got %q", err.Error())
	}
}

func TestDispatchWithState_SnakeCase(t *testing.T) {
	ctrl := &testCounterController{}
	state := testCounterState{Count: 0}
	ctx := NewContext(context.TODO(), "failing_action", nil)

	_, err := DispatchWithState(ctrl, state, ctx)
	if err == nil || err.Error() != "action failed" {
		t.Errorf("Expected snake_case action to work, got %v", err)
	}
}

func TestDispatchWithState_StateUnchangedOnError(t *testing.T) {
	ctrl := &testCounterController{}
	state := testCounterState{Count: 100}
	ctx := NewContext(context.TODO(), "failingAction", nil)

	newState, err := DispatchWithState(ctrl, state, ctx)
	if err == nil {
		t.Fatal("Expected error")
	}

	// State should be returned as-is even on error
	result := newState.(testCounterState)
	if result.Count != 100 {
		t.Errorf("State should be unchanged, Count = %d", result.Count)
	}
}

// ============================================================================
// Progressive Complexity: Default Action & Standard HTML Routing Tests
// ============================================================================

type testFormState struct {
	Title  string
	Filter string
}

type testFormController struct {
	SubmitCalled bool
	DeleteCalled bool
	FilterCalled bool
}

func (c *testFormController) Submit(state testFormState, ctx *Context) (testFormState, error) {
	c.SubmitCalled = true
	state.Title = ctx.GetString("Title")
	return state, nil
}

func (c *testFormController) Delete(state testFormState, ctx *Context) (testFormState, error) {
	c.DeleteCalled = true
	return state, nil
}

func (c *testFormController) Filter(state testFormState, ctx *Context) (testFormState, error) {
	c.FilterCalled = true
	state.Filter = ctx.GetString("filter")
	return state, nil
}

func TestDispatchWithState_DefaultSubmitAction(t *testing.T) {
	ctrl := &testFormController{}
	state := testFormState{}
	data := map[string]interface{}{"Title": "Buy milk"}
	ctx := NewContext(context.TODO(), "submit", data)

	newState, err := DispatchWithState(ctrl, state, ctx)
	if err != nil {
		t.Fatalf("DispatchWithState failed: %v", err)
	}

	result := newState.(testFormState)
	if result.Title != "Buy milk" {
		t.Errorf("Title = %q, want %q", result.Title, "Buy milk")
	}
	if !ctrl.SubmitCalled {
		t.Error("Submit was not called")
	}
}

func TestDispatchWithState_ButtonNameActionRouting(t *testing.T) {
	ctrl := &testFormController{}
	state := testFormState{}
	data := map[string]interface{}{"id": "123"}
	ctx := NewContext(context.TODO(), "delete", data)

	_, err := DispatchWithState(ctrl, state, ctx)
	if err != nil {
		t.Fatalf("DispatchWithState failed: %v", err)
	}
	if !ctrl.DeleteCalled {
		t.Error("Delete was not called via button name='action' value='delete'")
	}
}

func TestDispatchWithState_FormNameRouting(t *testing.T) {
	ctrl := &testFormController{}
	state := testFormState{}
	data := map[string]interface{}{"filter": "active"}
	ctx := NewContext(context.TODO(), "filter", data)

	newState, err := DispatchWithState(ctrl, state, ctx)
	if err != nil {
		t.Fatalf("DispatchWithState failed: %v", err)
	}

	result := newState.(testFormState)
	if result.Filter != "active" {
		t.Errorf("Filter = %q, want %q", result.Filter, "active")
	}
	if !ctrl.FilterCalled {
		t.Error("Filter was not called via form name routing")
	}
}

func TestDispatchWithState_NoSubmitMethodReturnsError(t *testing.T) {
	ctrl := &testCounterController{} // has no Submit() method
	state := testCounterState{}
	ctx := NewContext(context.TODO(), "submit", map[string]interface{}{"Title": "test"})

	_, err := DispatchWithState(ctrl, state, ctx)
	if !errors.Is(err, ErrMethodNotFound) {
		t.Errorf("Expected ErrMethodNotFound for controller without Submit(), got %v", err)
	}
}

type unknownApp struct {
	guarded []string
	data    map[string]any
}

func (a *unknownApp) Mount(s notesState, ctx *Context) (notesState, error) {
	return s, ctx.Subscribe("page")
}

// Gone is a method, and its own error says that something else has no method.
func (a *unknownApp) Gone(s notesState, _ *Context) (notesState, error) {
	return s, fmt.Errorf("the archive: %w", ErrMethodNotFound)
}

type notesState struct{ Text string }

const unknownPage = `<form><input name="note"><input name='plain'><input name="row-{{.Text}}"><button name="ghost">Go</button></form><p>{{.Text}}</p>`

// A name that the page did not choose needs no method. Each other name without a method is
// an error, which the user and the log see.
func TestUnknownAction(t *testing.T) {
	const refused = `{} error _general: ` + unknownActionText
	app := &unknownApp{}
	guard := func(ctx *Context) error { app.guarded = append(app.guarded, ctx.Action()); return nil }
	bubble(t, app, AsState(&notesState{}), unknownPage, func(b *causeBrowser) {
		b.open("this")
		b.sockets["this"].take()
		for _, c := range []struct{ name, want, log string }{
			{"submit", `{}`, ""},
			{"upload_photo_complete", `{}`, ""},
			{"upload_other_complete", refused, "upload_other_complete"},
			{"load_more", refused, "load_more"},
			{"mount", refused, "mount"},
			{"", refused, ""},
			{strings.Repeat("a", 5000), refused, strings.Repeat("a", 100)},
			{"gone", `{} error _general: the archive: method not found for action`, ""},
		} {
			b.app.forget()
			b.send("this", action(c.name))
			b.gets("the action "+c.name[:min(30, len(c.name))], c.want)
			var log []string
			if c.want == refused {
				log = []string{logUnknownAction + c.log}
			}
			if !slices.Equal(b.app.logged, log) {
				t.Errorf("the action %.30q: the log has %.200q, want %.200q", c.name, b.app.logged, log)
			}
		}
		b.app.forget()
		if err := b.handler.Publish("page", "nosuch", nil); err != nil {
			t.Fatal(err)
		}
		b.gets("a push without a method")
		if len(b.app.logged) > 0 {
			t.Errorf("after a push without a method, the log has %q", b.app.logged)
		}
		if !slices.Equal(app.guarded, []string{"gone"}) {
			t.Errorf("the guard ran for %q, want only for an action with a method", app.guarded)
		}
	}, WithUpload("photo", UploadConfig{}), WithActionGuard(guard))
}

type saverApp struct{ unknownApp }

func (a *saverApp) Submit(s notesState, ctx *Context) (notesState, error) {
	a.data = ctx.data.Raw()
	return s, nil
}

// Without JavaScript, a button arrives as a field without a value, as an empty input does.
// If the only one of them is an input of the page, the form has no named button.
func TestFormWithOneEmptyField(t *testing.T) {
	app := &saverApp{}
	bubble(t, app, AsState(&notesState{}), unknownPage, func(b *causeBrowser) {
		for _, c := range []struct {
			form   string
			saves  bool
			status int
		}{
			{"note=", true, 303},
			{"note=&title=a", true, 303},
			{"note=&title=", true, 303},
			{"title=a", true, 303},
			{"note=&lvt-submitter=note", false, 200},
			{"note=&lvt-action=nosuch", false, 200},
			{"plain=", true, 303},
			{"row-7=", true, 303},
			{"ghost=", false, 200}, // a button of the page
			{"ghost=&note=a", false, 200},
			{"dynamic=", false, 200}, // core cannot know what it is, so nothing is saved
			{"gone=", false, 200},
		} {
			app.data = nil
			w := b.request(http.MethodPost, c.form, "Content-Type", "application/x-www-form-urlencoded", "Accept", "text/html")
			_, hasNote := app.data["note"]
			if (app.data != nil) != c.saves || w.Code != c.status || c.saves && hasNote != strings.Contains(c.form, "note") {
				t.Errorf("the form %q: status %d, Submit got %v", c.form, w.Code, app.data)
			}
		}
	})
}

// A name can have any form in the HTML, and an action of the template in it. A button with
// the same name counts first, because Submit must not save what the user cancelled.
func TestNamesOfFormFields(t *testing.T) {
	for _, c := range []struct {
		page           string
		inputs, others string // names, with a space between them
	}{
		{`<input name="a"><textarea name='b'></textarea><select name=c></select><x-date name="d"></x-date>`, "a b c d", "e"},
		{`<INPUT NAME = "a" title="1 > 0"><input type=submit name="b"><input type="image" name="c">`, "a", "b c"},
		{`<input name="user[&quot;a&quot;]">`, `user["a"]`, "user"},
		{`<input {{if gt .N 1}}disabled{{end}} name="item-{{.ID}}-text"><button name="item-{{.ID}}-gone">`, "item-7-text", "item-7-gone item-7"},
		{`<input name="{{index .Names "a"}}">`, "a b", ""},
		{`<input name="{{.Name}}"><button name="cancel">`, "a", "cancel"},
		{`<input name="note"><button name="{{.Name}}">`, "note", "a"},
		{`<input name="row-{{.ID}}"><button name="row-{{.ID}}">`, "", "row-1"},
		{`<input name="a"><button name="a">`, "", "a"},
		{`<!-- <input name="a"> --><script>'<input name="b">'</script><p name="c">`, "", "a b c"},
	} {
		names := extractControlNames(c.page)
		for _, name := range strings.Fields(c.inputs) {
			if !names.isInput(name) {
				t.Errorf("%s: %q is no field", c.page, name)
			}
		}
		for _, name := range strings.Fields(c.others) {
			if names.isInput(name) {
				t.Errorf("%s: %q is a field", c.page, name)
			}
		}
	}
}

func BenchmarkDispatchWithState_Cached(b *testing.B) {
	ctrl := &testCounterController{}
	state := testCounterState{Count: 0}
	ctx := NewContext(context.TODO(), "increment", nil)

	// Warm up cache
	_, _ = DispatchWithState(ctrl, state, ctx)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = DispatchWithState(ctrl, state, ctx)
	}
}

// ============================================================================
// HasActionMethod Tests
// ============================================================================

type changeController struct{}

func (c *changeController) Change(state testCounterState, ctx *Context) (testCounterState, error) {
	return state, nil
}

type noChangeController struct{}

func (c *noChangeController) Submit(state testCounterState, ctx *Context) (testCounterState, error) {
	return state, nil
}

type wrongSigChangeController struct{}

func (c *wrongSigChangeController) Change(state testCounterState) testCounterState {
	return state
}

func TestHasActionMethod_WithChange(t *testing.T) {
	ctrl := &changeController{}
	state := testCounterState{}

	if !HasActionMethod(ctrl, state, "change") {
		t.Error("expected HasActionMethod to return true for controller with Change()")
	}
}

func TestHasActionMethod_WithoutChange(t *testing.T) {
	ctrl := &noChangeController{}
	state := testCounterState{}

	if HasActionMethod(ctrl, state, "change") {
		t.Error("expected HasActionMethod to return false for controller without Change()")
	}
}

func TestHasActionMethod_WrongSignature(t *testing.T) {
	ctrl := &wrongSigChangeController{}
	state := testCounterState{}

	if HasActionMethod(ctrl, state, "change") {
		t.Error("expected HasActionMethod to return false for controller with wrong Change() signature")
	}
}

func TestHasActionMethod_OtherMethods(t *testing.T) {
	ctrl := &noChangeController{}
	state := testCounterState{}

	if !HasActionMethod(ctrl, state, "submit") {
		t.Error("expected HasActionMethod to return true for controller with Submit()")
	}
}

func TestHasActionMethod_PascalCaseAction(t *testing.T) {
	ctrl := &changeController{}
	state := testCounterState{}

	if !HasActionMethod(ctrl, state, "Change") {
		t.Error("expected HasActionMethod to return true for PascalCase action name")
	}
}
