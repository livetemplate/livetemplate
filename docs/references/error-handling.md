# Error Handling Reference

Complete guide to error handling in LiveTemplate applications.

## Table of Contents

- [Overview](#overview)
- [Server-Side Errors](#server-side-errors)
- [Validation Errors](#validation-errors)
- [Template Error Display](#template-error-display)
- [Client-Side Error Handling](#client-side-error-handling)
- [Error Types](#error-types)
- [Flash Messages](#flash-messages)
- [Best Practices](#best-practices)
- [Examples](#examples)

---

## Overview

Return an error from an action and it travels to the client and renders in the template. You write no serialization code for it.

### Error Flow

```
User submits form
    ↓
Server: Action method processes request
    ↓
Validation error occurs
    ↓
Error returned from action method
    ↓
LiveTemplate wraps error with metadata
    ↓
Error sent to client in response
    ↓
Template re-renders with error data
    ↓
User sees error messages
```

---

## Server-Side Errors

Errors in LiveTemplate are returned from action methods on your controller.

### Basic Error Return

```go
func (c *TodoController) Delete(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    id := ctx.GetString("id")
    if id == "" {
        return state, fmt.Errorf("ID is required")
    }

    if err := c.DB.DeleteTodo(id); err != nil {
        return state, fmt.Errorf("failed to delete todo: %w", err)
    }

    // Remove from state
    state.Items = removeItem(state.Items, id)
    return state, nil
}
```

**When an action method returns an error:**
- The error is automatically sent to the client
- Template re-renders with error data available
- Form lifecycle events fire (`lvt:error`)
- Core drops the state that the method returned, and saves nothing
- Nothing that the method asked for happens: no `Publish`, no `Async` and no `Stream`. A stream that already runs goes on
- `ctx.SetFlash`, `ctx.ResetField`, `ctx.Push`, `ctx.Subscribe` and `Session.TriggerAction` still work

A map or a slice that the method changed in place stays changed, because the old state has the same map. The page shows this change, and the next action that works saves it. So if the method can still fail, copy the map first (`maps.Clone`, `slices.Clone`), or change it last.

An error stays on the page until the next action of this page. An update from a different tab, `Publish` or `TriggerAction` keeps it, because it does not correct the text of the user.

So do not return an error for a state of your app that ends later without an action, such as "an import is running". Use a field of the state or `ctx.SetFlash`, because a later update can remove these.

### Errors from Async and Stream

If `apply` of an [`Async`](api-reference.md#async) returns an error, the user sees it as the error of an action. A `FieldError` shows at its field:

```go
livetemplate.Async(ctx, c.importFile, func(s State, rows int, err error) (State, error) {
    if err != nil {
        return s, livetemplate.NewFieldError("file", errors.New("the import failed"))
    }
    s.Rows = rows
    return s, nil
})
```

The server log also has the error. An error of an event of a `Stream` is only in the log, because no action of the user caused it. If the user must know it, put a text in the state.

### Unknown actions

```html
<button name="svae">Save</button>
```

If the controller has no method `Svae`, the user gets the error "This action does not exist." under `_general`. The form keeps its text, and the server log has the name.

Three names give no error, because the page did not choose them: `submit` for a form without a name, `upload_<field>_complete` after an upload, and the action of a `Publish` or a `TriggerAction`.

A button that needs no method must have no `name`, because the browser sends the name as the action:

```html
<button type="button" command="close" commandfor="edit-dialog">Cancel</button>
<button type="button" onclick="copyLink()">Copy</button>
```

There is one exception. A browser never sends a `<form method="dialog">`, so its named buttons need no method:

```html
<form method="dialog">
  <button name="cancel">Cancel</button>
  <button name="delete">Delete</button>
</form>
```

If the controller has only a method `Delete`, both buttons close the dialog, and the second one also runs `Delete`. After `Cancel`, this form is empty again, and the rest of the page stays as it is.

A wrong name in such a form gives no error either. Only the console of the browser names the button, so look there if an action does not run.

If a method calls `DispatchWithState` and the other controller has no method for the action, the user gets the same text. The server log has the name of the type.

### Panics

If the code of your app panics, core treats the call as one that returned an error. The user sees "An error occurred. Please try again.", and the page keeps working. The server log has one line, `Recovered from a panic`, with the name of the call, the value of the panic and the stack.

- This is true for each call to your app, such as an action, `Mount`, `OnUpload` and the guard. It is also true for a `SessionStore` or a broadcaster of your own.
- A panic in the template is an error of the page, and the user sees "An error occurred rendering the page. Please try again.".
- After a panic in `Mount`, a new WebSocket closes. A panic in `OnConnect` or `OnDisconnect` is only in the log. After a panic of the guard, the action does not run.
- An app that sends a form without JavaScript gets the page with the status 500.
- A slice or a map that the action changed in place stays changed, as after an error.
- Middleware that reports panics does not see them. Read the server log instead.
- In an HTTP request, `panic(http.ErrAbortHandler)` still ends the request without an answer. On a WebSocket, it is a panic like all others.

### Errors from Mount

An error from `Mount` on a page load answers 500, and the page does not render. Before an action over HTTP, the answer is the same, and the action does not run. To answer 404, for example for an address that names no record, return an error that wraps `livetemplate.ErrNotFound`:

```go
return state, fmt.Errorf("record %q: %w", id, livetemplate.ErrNotFound)
```

After a link, a `Remount`, a tab sync or a `Changed`, `ErrNotFound` from `Mount` loads the page again. The browser then shows the 404. A refused topic does the same, see [Run Mount again when data changes](controller-pattern.md#run-mount-again-when-data-changes).

### Error Types

LiveTemplate recognizes different error types:

1. **Simple errors** - `fmt.Errorf()`, `errors.New()`
2. **Field errors** - `livetemplate.FieldError`
3. **Multiple field errors** - `livetemplate.MultiError`
4. **Validation errors** - From `go-playground/validator`

---

## Validation Errors

LiveTemplate integrates with `go-playground/validator` for field-level validation.

### Using go-playground/validator

```go
import "github.com/go-playground/validator/v10"

var validate = validator.New()

type TodoInput struct {
    Title       string `json:"title" validate:"required,min=3,max=100"`
    Description string `json:"description" validate:"max=500"`
    Priority    int    `json:"priority" validate:"min=1,max=5"`
}

func (c *TodoController) Add(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    var input TodoInput

    // BindAndValidate automatically handles validation errors
    if err := ctx.BindAndValidate(&input, validate); err != nil {
        return state, err // Errors sent to client with field names
    }

    // Input is valid, proceed
    state.Todos = append(state.Todos, Todo{
        Title:       input.Title,
        Description: input.Description,
        Priority:    input.Priority,
    })
    return state, nil
}
```

### Validation Tags

Common validation tags:

| Tag | Description | Example |
|-----|-------------|---------|
| `required` | Field must not be empty. In `BindAndValidate`, only spaces are empty too | `validate:"required"` |
| `min` | Minimum value/length | `validate:"min=3"` |
| `max` | Maximum value/length | `validate:"max=100"` |
| `email` | Valid email format | `validate:"email"` |
| `url` | Valid URL format | `validate:"url"` |
| `alpha` | Alphabetic characters only | `validate:"alpha"` |
| `numeric` | Numeric characters only | `validate:"numeric"` |
| `alphanum` | Alphanumeric characters | `validate:"alphanum"` |
| `oneof` | Value must be one of | `validate:"oneof=red green blue"` |

See [validator documentation](https://pkg.go.dev/github.com/go-playground/validator/v10) for complete list.

### Manual Field Errors

Create field-specific errors manually:

```go
func (c *Controller) Register(state State, ctx *livetemplate.Context) (State, error) {
    username := ctx.GetString("username")

    // Check if username already exists
    if c.usernameExists(username) {
        return state, livetemplate.NewFieldError("username",
            errors.New("username already taken"))
    }

    state.Username = username
    return state, nil
}
```

### Multiple Field Errors

Return multiple field errors at once:

```go
func (c *Controller) Register(state State, ctx *livetemplate.Context) (State, error) {
    var errs livetemplate.MultiError

    email := ctx.GetString("email")
    if !isValidEmail(email) {
        errs = append(errs,
            livetemplate.NewFieldError("email",
                errors.New("invalid email format")))
    }

    password := ctx.GetString("password")
    if len(password) < 8 {
        errs = append(errs,
            livetemplate.NewFieldError("password",
                errors.New("password must be at least 8 characters")))
    }

    if len(errs) > 0 {
        return state, errs
    }

    return state, c.createUser(email, password)
}
```

### Errors from validation libraries

An action error whose type is a map from field name to error becomes field errors too, one per entry, sorted by field name. This applies to action methods; an error from `Mount` is handled as before. Validation libraries return this shape, for example ozzo-validation's `validation.Errors`, which PocketBase's `app.Save` returns. Each entry's message is its `Error()` text, so a nested map becomes one message for its top-level field. The field errors replace the whole error: a wrapping message such as `save task:` goes to the debug log, not the page. In an `errors.Join`, the first map found is used. It works through `%w` wrapping and `errors.Join`:

```go
func (c *Controller) Save(state State, ctx *livetemplate.Context) (State, error) {
    rec.Set("title", ctx.GetString("title"))
    if err := c.app.Save(rec); err != nil {
        return state, fmt.Errorf("save task: %w", err) // each field error shows beside its field
    }
    return state, nil
}
```

---

## Template Error Display

LiveTemplate provides template helpers for displaying errors.

### Error Helpers

| Helper | Description | Returns |
|--------|-------------|---------|
| `.lvt.HasError "field"` | Check if field has error | `bool` |
| `.lvt.Error "field"` | Get error message for field | `string` |
| `.lvt.ErrorTag "field"` | Get error in `<small>` tag (or empty) | `template.HTML` |
| `.lvt.AriaInvalid "field"` | Get `aria-invalid="true"` if error (or empty) | `template.HTMLAttr` |
| `.lvt.AriaDisabled "field" ...` | Get `aria-disabled="true"` if any field has error (or empty) | `template.HTMLAttr` |
| `.lvt.Errors` | Get all errors | `map[string]string` |

### Basic Error Display (Recommended)

```html
<form method="POST">
    <label for="email">Email
        <input type="email" id="email" name="email" {{.lvt.AriaInvalid "email"}}>
        {{.lvt.ErrorTag "email"}}
    </label>

    <button type="submit">Save</button>
</form>
```

`AriaInvalid` outputs `aria-invalid="true"` when the field has an error, or nothing when it doesn't. `ErrorTag` renders `<small>error message</small>` or nothing. Together they replace the verbose `{{if .lvt.HasError}}...{{end}}` pattern.

**Always use `AriaInvalid` in your templates.** LiveTemplate does not add `aria-invalid` to a page by itself.

`AriaDisabled` is for related UI elements that should appear disabled *because* errors exist — not for the errored field itself. A field with a validation error is still interactive (the user must fix it), so applying `aria-disabled` to it would incorrectly signal that the element cannot be used. It accepts multiple field names and returns `aria-disabled="true"` if any of them have errors:

```html
<form method="POST">
    <input type="email" name="email" {{.lvt.AriaInvalid "email"}}>
    {{.lvt.ErrorTag "email"}}

    <input type="text" name="name" {{.lvt.AriaInvalid "name"}}>
    {{.lvt.ErrorTag "name"}}

    <button type="submit" {{.lvt.AriaDisabled "email" "name"}}>Save</button>
</form>
```

**Important:** `aria-disabled` signals a disabled state to assistive technology but does **not** prevent interaction. To actually block form submission, pair it with the HTML `disabled` attribute or use JavaScript. LiveTemplate's built-in loading states already handle `<fieldset disabled>` during submission.

### Explicit Error Display

For custom error elements or styling, use the explicit pattern:

```html
<form method="POST">
    <div>
        <label for="email">Email</label>
        <input
            type="email"
            id="email"
            name="email"
            {{if .lvt.HasError "email"}}aria-invalid="true"{{end}}>

        {{if .lvt.HasError "email"}}
            <small class="error">{{.lvt.Error "email"}}</small>
        {{end}}
    </div>

    <button type="submit">Save</button>
</form>
```

### Styling Invalid Fields

```html
<input
    type="text"
    name="username"
    class="{{if .lvt.HasError "username"}}input-error{{end}}">
```

With CSS:
```css
.input-error {
    border-color: #ef4444;
    background-color: #fef2f2;
}
```

### Displaying All Errors

```html
{{if .lvt.Errors}}
    <div class="error-summary">
        <h4>Please fix the following errors:</h4>
        <ul>
            {{range $field, $message := .lvt.Errors}}
                <li><strong>{{$field}}:</strong> {{$message}}</li>
            {{end}}
        </ul>
    </div>
{{end}}
```

### Error Summary at Top

```html
<form method="POST">
    {{if .lvt.Errors}}
        <div class="alert alert-error">
            {{range .lvt.Errors}}
                <p>{{.}}</p>
            {{end}}
        </div>
    {{end}}

    <!-- Form fields -->
    <button name="create" type="submit">Create</button>
</form>
```

---

## Client-Side Error Handling

Handle errors in JavaScript using form lifecycle events.

### Form Error Event

```javascript
const form = document.querySelector('form');

form.addEventListener('lvt:error', (e) => {
    console.log('Validation failed');
    console.log('Errors:', e.detail.errors);

    // e.detail contains:
    // {
    //   action: "save",
    //   errors: {
    //     "email": "invalid email format",
    //     "password": "password too short"
    //   },
    //   meta: {
    //     success: false
    //   }
    // }
});
```

### Show Custom Error Notification

```javascript
form.addEventListener('lvt:error', (e) => {
    const errorCount = Object.keys(e.detail.errors).length;
    showNotification(`Please fix ${errorCount} error(s)`, 'error');
});
```

### Error in an Update from the Server

If the template has an error in an update that answers no action, the page stays as it is. The element with `data-lvt-id` then gets `lvt:error` with the code `render`:

```javascript
document.querySelector('[data-lvt-id]').addEventListener('lvt:error', (e) => {
    if (e.detail.code === 'render') showNotification(e.detail.message, 'error');
});
```

If the update has the result of an `Async`, the page also shows its last data again, without `{{.lvt.Pending}}`. `{{.lvt.Error "_general"}}` then has the same message. If the bad value is in a map or a slice that `apply` changed in place, core has no older value. The page then stays as it is, also with `{{.lvt.Pending}}`. For the events of a `Stream`, `lvt:error` fires one time, until an update works again.

### Focus First Invalid Field

```javascript
form.addEventListener('lvt:error', (e) => {
    const firstErrorField = Object.keys(e.detail.errors)[0];
    const input = form.querySelector(`[name="${firstErrorField}"]`);
    if (input) {
        input.focus();
    }
});
```

### Clear Errors on Input

```javascript
document.querySelectorAll('input').forEach(input => {
    input.addEventListener('input', () => {
        // Clear error styling when user starts typing
        input.classList.remove('input-error');
        const errorMsg = input.parentElement.querySelector('.error');
        if (errorMsg) {
            errorMsg.style.display = 'none';
        }
    });
});
```

---

## Error Types

LiveTemplate provides specific error types for different scenarios.

### FieldError

Represents an error for a specific form field.

```go
type FieldError struct {
    Field   string
    Message string
}

func (e FieldError) Error() string {
    return fmt.Sprintf("%s: %s", e.Field, e.Message)
}
```

**Usage:**
```go
return livetemplate.NewFieldError("email", errors.New("email already exists"))
```

### MultiError

Collection of field errors.

```go
type MultiError []FieldError

func (m MultiError) Error() string {
    // Returns concatenated error messages
}
```

**Usage:**
```go
var errs livetemplate.MultiError
errs = append(errs, livetemplate.NewFieldError("email", errors.New("invalid")))
errs = append(errs, livetemplate.NewFieldError("password", errors.New("too short")))
return errs
```

### ValidationError

Automatically created by `BindAndValidate()` when using `go-playground/validator`.

```go
// Automatically converts validator errors to MultiError
if err := ctx.BindAndValidate(&input, validate); err != nil {
    return err // Returns MultiError with field names
}
```

---

## Flash Messages

Flash messages are page-level notifications that don't affect form success/failure. Unlike field errors, flash messages are used for success confirmations, warnings, and informational messages.

### Errors vs Flash Messages

| Aspect | Field Errors | Flash Messages |
|--------|--------------|----------------|
| **Purpose** | Validation failures | User notifications |
| **Source** | Action method errors | Manual `ctx.SetFlash()` |
| **Affects Success** | Yes | No |
| **Example** | "Email is invalid" | "Profile updated!" |

### Setting Flash Messages

Use `ctx.SetFlash(key, message)` in your action methods. By default, flash messages persist on a WebSocket connection until you call `ctx.ClearFlash(key)` — see [Flash Message Lifecycle](#flash-message-lifecycle) below.

```go
func (c *ProfileController) Update(state ProfileState, ctx *livetemplate.Context) (ProfileState, error) {
    var input ProfileInput
    if err := ctx.BindAndValidate(&input, validate); err != nil {
        return state, err
    }

    if err := c.DB.UpdateProfile(input); err != nil {
        return state, fmt.Errorf("failed to update profile: %w", err)
    }

    // persists until ctx.ClearFlash("success") is called
    ctx.SetFlash("success", "Profile updated successfully!")

    state.Profile = input.ToProfile()
    return state, nil
}
```

### Auto-Expiring Flash with `FlashExpiry`

Pass `livetemplate.FlashExpiry(d)` for transient feedback that should disappear on its own:

```go
ctx.SetFlash("success", "Saved!", livetemplate.FlashExpiry(5*time.Second))
```

The message is pruned on the next render that walks flash state after the duration elapses — there is no background timer, so the user must trigger a render (action, peer-fan-out publish, or scan-loop refresh) to see it disappear. A duration of `0` or less disables auto-expiry, behaving as if `FlashExpiry` were not provided.

`FlashExpiry` has no observable effect on HTTP connections — HTTP flash is already one-shot per request.

### Clearing Flash Explicitly

Call `ctx.ClearFlash(key)` when the user has acknowledged the message (e.g., after a follow-up action or navigation):

```go
func (c *MyController) Acknowledge(state MyState, ctx *livetemplate.Context) (MyState, error) {
    ctx.ClearFlash("error")
    return state, nil
}
```

### Flash with Errors

You can set flash messages alongside validation errors:

```go
func (c *TodoController) BulkDelete(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    var input struct {
        IDs []string `json:"ids"`
    }
    if err := ctx.Bind(&input); err != nil {
        return state, err
    }

    var errs livetemplate.MultiError
    deleted := 0

    for _, id := range input.IDs {
        if err := c.DB.DeleteTodo(id); err != nil {
            errs = append(errs, livetemplate.NewFieldError(id, err.Error()))
        } else {
            deleted++
        }
    }

    // Report partial success via flash
    if deleted > 0 {
        ctx.SetFlash("info", fmt.Sprintf("Deleted %d items", deleted))
    }

    if len(errs) > 0 {
        return state, errs
    }

    return state, nil
}
```

### Flash Helpers

| Helper | Description | Returns |
|--------|-------------|---------|
| `.lvt.HasFlash "key"` | Check if flash exists | `bool` |
| `.lvt.Flash "key"` | Get flash message | `string` |
| `.lvt.HasAnyFlash` | Check if any flash exists | `bool` |
| `.lvt.AllFlash` | Get all flash messages | `map[string]string` |
| `.lvt.FlashTag "key"` | Get flash in `<output>` tag with ARIA role (or empty) | `template.HTML` |

### Template Examples

**Concise flash rendering with FlashTag:**
```html
<!-- Instead of verbose {{if .lvt.HasFlash}}...{{end}} blocks: -->
{{.lvt.FlashTag "success"}}
{{.lvt.FlashTag "error"}}
{{.lvt.FlashTag "warning"}}
{{.lvt.FlashTag "info"}}
```

`FlashTag` renders an `<output>` element with `role="status"` for all keys except `"error"` which uses `role="alert"`. The `data-flash` attribute identifies the flash type for CSS styling. Returns empty when no flash message exists for the key.

**Success notification:**
```html
{{if .lvt.HasFlash "success"}}
    <div class="alert alert-success">
        {{.lvt.Flash "success"}}
    </div>
{{end}}
```

**Multiple flash types:**
```html
{{if .lvt.HasFlash "success"}}
    <div class="alert alert-success">{{.lvt.Flash "success"}}</div>
{{end}}

{{if .lvt.HasFlash "error"}}
    <div class="alert alert-danger">{{.lvt.Flash "error"}}</div>
{{end}}

{{if .lvt.HasFlash "warning"}}
    <div class="alert alert-warning">{{.lvt.Flash "warning"}}</div>
{{end}}

{{if .lvt.HasFlash "info"}}
    <div class="alert alert-info">{{.lvt.Flash "info"}}</div>
{{end}}
```

**Display all flash messages:**
```html
{{range $key, $msg := .lvt.AllFlash}}
    <div class="alert alert-{{$key}}">{{$msg}}</div>
{{end}}
```

### Common Flash Keys

| Key | Purpose | Example |
|-----|---------|---------|
| `success` | Operation completed | "Profile saved!" |
| `error` | Non-field error | "Connection failed" |
| `warning` | Caution message | "Session expiring soon" |
| `info` | Informational | "New features available" |

### Flash Message Lifecycle

Flash follows a **persist-until-cleared** lifecycle. On a WebSocket connection, a flash message remains visible across re-renders until you remove it explicitly with `ctx.ClearFlash(key)` or attach an expiry with `livetemplate.FlashExpiry(d)`. This matches the Phoenix LiveView model where flash is a separate namespace from assigns: background updates (`TriggerAction`, scan-loop refreshes) that change state fields do not touch flash messages.

| Step | Action |
|------|--------|
| **Set** | Action handler calls `ctx.SetFlash("success", "Saved!")` |
| **Render** | Template displays flash via `{{.lvt.Flash "success"}}` |
| **Persist** | Flash survives subsequent re-renders (no auto-clear) |
| **Clear** | `ctx.ClearFlash("success")` or `FlashExpiry` removes it |

**Key behaviors:**
- Flash messages are **per-connection**, not shared across browser tabs
- Flash **persists** across re-renders until explicitly cleared (or expired)
- Flash does **NOT** survive page refresh or WebSocket reconnects (not persisted to session — a fresh connection starts with empty flash)
- On HTTP connections (form submissions with progressive enhancement) flash is inherently one-shot regardless of `ClearFlash`, because the per-request connection state is GC'd after the handler returns
- A flash set before or after `ctx.Redirect()` shows on the page that opens. From a WebSocket, only a flash of the same method goes along, and not an older one that is still on the page. `FlashExpiry` keeps the time that is left
- Flash messages don't affect `ResponseMetadata.Success` (only field errors do)

**Multi-tab behavior:**
If a user has multiple tabs open (same session group):
- Tab 1 triggers action → sets flash → Tab 1 sees flash
- Tab 2 does NOT see Tab 1's flash (flash is per-connection)
- State changes ARE published to Tab 2 when the connection has subscribed via `ctx.Subscribe(ctx.SelfTopic())` (state is shared)

#### Migration: v0.8 → v0.9 (PR #344)

In earlier releases, flash was automatically cleared after each render (one-shot). Flash now **persists** on WebSocket connections until `ClearFlash` is explicitly called or `FlashExpiry` elapses. Existing handlers that relied on auto-clear and don't call `ClearFlash` will accumulate flash across re-renders.

To avoid accumulation when migrating from v0.8, choose one of:

```go
// Option A: persist and clear explicitly in the follow-up handler
ctx.SetFlash("success", "Saved!")
// ...later, in the action that acknowledges the message:
ctx.ClearFlash("success")

// Option B: auto-expire after a fixed duration
ctx.SetFlash("success", "Saved!", livetemplate.FlashExpiry(5*time.Second))

// Option C: dismiss client-side (e.g., on click); the dismiss handler
// calls ctx.ClearFlash("success") — same effect as Option A, triggered
// by user gesture instead of a follow-up server action
```

---

## Best Practices

### 1. Use Specific Error Messages

❌ **Bad:**
```go
return errors.New("invalid input")
```

✅ **Good:**
```go
return livetemplate.NewFieldError("email",
    errors.New("email must be a valid email address"))
```

### 2. Validate Early

```go
func (c *Controller) Add(state State, ctx *livetemplate.Context) (State, error) {
    // Validate input first
    var input TodoInput
    if err := ctx.BindAndValidate(&input, validate); err != nil {
        return state, err
    }

    // Then perform business logic
    if err := c.saveTodo(input); err != nil {
        return state, fmt.Errorf("failed to save: %w", err)
    }

    state.Todos = append(state.Todos, input.ToTodo())
    return state, nil
}
```

### 3. Show Errors Near Fields

✅ **Good UX:**
```html
<input name="email">
{{if .lvt.HasError "email"}}
    <small class="error">{{.lvt.Error "email"}}</small>
{{end}}
```

### 4. Use Accessible Error Attributes

```html
<input
    name="email"
    {{if .lvt.HasError "email"}}
        aria-invalid="true"
        aria-describedby="email-error"
    {{end}}>

{{if .lvt.HasError "email"}}
    <span id="email-error" role="alert">
        {{.lvt.Error "email"}}
    </span>
{{end}}
```

### 5. Preserve User Input on Error

LiveTemplate automatically preserves form data on error. No special handling needed.

### 6. Handle Non-Field Errors

For errors that don't belong to a specific field:

```go
// Return general error
return errors.New("database connection failed")
```

Display in template:
```html
{{if .lvt.Errors}}
    {{if .lvt.HasError "_general"}}
        <div class="alert alert-error">
            {{.lvt.Error "_general"}}
        </div>
    {{end}}
{{end}}
```

---

## Examples

### Complete Form with Error Handling

**Server:**
```go
type SignupInput struct {
    Username string `json:"username" validate:"required,min=3,max=20,alphanum"`
    Email    string `json:"email" validate:"required,email"`
    Password string `json:"password" validate:"required,min=8"`
}

type AuthController struct {
    DB *sql.DB
}

func (c *AuthController) Signup(state AuthState, ctx *livetemplate.Context) (AuthState, error) {
    var input SignupInput

    // Validate input
    if err := ctx.BindAndValidate(&input, validate); err != nil {
        return state, err
    }

    // Check if username exists
    if c.usernameExists(input.Username) {
        return state, livetemplate.NewFieldError("username",
            errors.New("username already taken"))
    }

    // Check if email exists
    if c.emailExists(input.Email) {
        return state, livetemplate.NewFieldError("email",
            errors.New("email already registered"))
    }

    // Create user
    if err := c.createUser(input); err != nil {
        return state, fmt.Errorf("failed to create account: %w", err)
    }

    state.IsSignedUp = true
    return state, nil
}
```

**Template:**
```html
<form method="POST">
    <h2>Sign Up</h2>

    {{if .lvt.Errors}}
        <div class="alert alert-error">
            <p>Please fix the errors below</p>
        </div>
    {{end}}

    <div class="form-group">
        <label for="username">Username</label>
        <input
            type="text"
            id="username"
            name="username"
            class="{{if .lvt.HasError "username"}}input-error{{end}}"
            {{if .lvt.HasError "username"}}aria-invalid="true"{{end}}>
        {{if .lvt.HasError "username"}}
            <small class="error">{{.lvt.Error "username"}}</small>
        {{end}}
    </div>

    <div class="form-group">
        <label for="email">Email</label>
        <input
            type="email"
            id="email"
            name="email"
            class="{{if .lvt.HasError "email"}}input-error{{end}}"
            {{if .lvt.HasError "email"}}aria-invalid="true"{{end}}>
        {{if .lvt.HasError "email"}}
            <small class="error">{{.lvt.Error "email"}}</small>
        {{end}}
    </div>

    <div class="form-group">
        <label for="password">Password</label>
        <input
            type="password"
            id="password"
            name="password"
            class="{{if .lvt.HasError "password"}}input-error{{end}}"
            {{if .lvt.HasError "password"}}aria-invalid="true"{{end}}>
        {{if .lvt.HasError "password"}}
            <small class="error">{{.lvt.Error "password"}}</small>
        {{end}}
        <small class="help">Must be at least 8 characters</small>
    </div>

    <button name="signup" type="submit" class="btn-primary">Sign Up</button>
</form>
```

**JavaScript:**
```javascript
const form = document.querySelector('form');

form.addEventListener('lvt:error', (e) => {
    // Focus first invalid field
    const firstField = Object.keys(e.detail.errors)[0];
    const input = form.querySelector(`[name="${firstField}"]`);
    if (input) {
        input.focus();
    }

    // Show notification
    showNotification('Please fix the errors in the form', 'error');
});

form.addEventListener('lvt:success', (e) => {
    showNotification('Account created successfully!', 'success');
    // Redirect or clear form
});
```

---

## Related Documentation

- **[Client Attributes Reference](client-attributes.md)** - Form lifecycle events
- **[Go API Reference](https://pkg.go.dev/github.com/livetemplate/livetemplate)** - Error types API
- **[go-playground/validator](https://pkg.go.dev/github.com/go-playground/validator/v10)** - Validation tags
- **[Template Support Matrix](template-support-matrix.md)** - Template syntax
