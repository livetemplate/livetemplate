# Client Attributes Reference

Complete reference for LiveTemplate form handling and `lvt-*` HTML attributes.

**For server-side Go API:** See [pkg.go.dev/github.com/livetemplate/livetemplate](https://pkg.go.dev/github.com/livetemplate/livetemplate)

**To add an attribute of your own:** see [Custom attributes](../guides/custom-attributes.md).

## Table of Contents

- [Standard HTML Form Routing](#standard-html-form-routing)
- [Event Bindings](#event-bindings)
- [Data Passing](#data-passing)
- [Form Lifecycle Events](#form-lifecycle-events)
- [Reactive Attributes](#reactive-attributes)
- [Validation](#validation)
- [Rate Limiting](#rate-limiting)
- [Directives](#directives)
- [Modals](#modals)
- [Automatic Client-Side State Preservation](#automatic-client-side-state-preservation)
- [File Uploads](#file-uploads)
- [Form Behavior](#form-behavior)
- [Attribute Reference](#attribute-reference)
- [Attribute Census (`meta.attributes`)](#attribute-census-metaattributes)

---

## Standard HTML Form Routing

LiveTemplate follows a **progressive complexity** model. Standard HTML forms work without any `lvt-*` attributes. Use `lvt-*` only for behaviors HTML cannot express (debounce, loading states, reactive DOM, etc.).

### Auto-Submit (Zero Attributes)

All `<form>` elements within a LiveTemplate-managed region are automatically intercepted. Forms without explicit action routing default to the `Submit()` method on the controller:

```html
<!-- No lvt-* needed — auto-routes to Submit() -->
<form method="POST">
    <input type="text" name="title" placeholder="New todo...">
    <button type="submit">Add</button>
</form>
```

```go
func (c *Controller) Submit(state State, ctx *livetemplate.Context) (State, error) {
    title := ctx.GetString("title")
    // ...
    return state, nil
}
```

### Action Routing via Button Name

The button's `name` IS the action. Button `value` carries optional data:

```html
<form method="POST">
    <input type="text" name="Title" value="{{.Title}}">
    <button name="save">Save</button>
    <button name="save-draft" formnovalidate>Save Draft</button>
</form>
```

`<button name="save">` routes to `Save()`. `<button name="save-draft">` routes to `SaveDraft()`.

### Action Routing via Form Name

Use the `name` attribute on the form itself:

```html
<form name="search" method="POST">
    <input name="query" value="{{.Query}}">
    <button type="submit">Search</button>
</form>
```

Routes to `Search()` on the controller **when using the JS client**, which reads `form.name`. A plain HTML POST does not include the form's `name` attribute, so for no-JS compatibility use `<button name="search">` instead.

### Data Passing

Data can be passed via hidden inputs, button `value`, or `data-*` attributes:

```html
{{range .Items}}
<form method="POST" data-key="{{.ID}}">
    <input type="hidden" name="id" value="{{.ID}}">
    <button name="toggle">{{if .Done}}Undo{{else}}Done{{end}}</button>
    <button name="delete" value="{{.ID}}">Delete</button>
</form>
{{end}}
```

- Hidden inputs: `ctx.GetString("id")`
- Button value: `ctx.GetString("value")`
- `data-*` on button: `ctx.GetString("key")`

The value of a form field reaches the handler as text, as the user typed it. Checkboxes are different: when the client sends a form, one checkbox is a bool, and several checkboxes with the same name are a list of the ticked values. The [API reference](api-reference.md#data-extraction) shows how to read a checkbox.

For a number, use `GetInt`, `GetFloat` or `Bind`. They remove the spaces around it, and read `1e3` as 1000.

The value of a button and of a `data-*` attribute is text too.

### Action Resolution Order

The client resolves the action name in this order (first match wins):

1. The submit button's own `lvt-on:click="X"` → action is `X`, and the form does not go out
2. `lvt-on:submit="X"` on the form → action is `X`
3. Clicked button's `name` attribute → action is the button name
4. `form name="X"` → action is `X`
5. None of the above → defaults to `"submit"` → routes to `Submit()`

Prefer the `name` of a button or of the form, because both work as standard HTML. See [Action Resolution Order for Tier 1](progressive-complexity-reference.md#action-resolution-order-tier-1).

> **Note:** The form field name `action` is **not** reserved. A form field `<input name="action" value="approve">` flows through to `ActionData` as normal data. Use the `name` of the submit button or of the `<form>` for routing.

> **Note:** Do not give a form the name of a property of `document`, for example `createElement`, `querySelector` or `addEventListener`. The browser then gives the form in place of the property, so the client stops. The name `title` works.

### Opt-Out

Forms that should NOT be auto-intercepted (external URLs, downloads):

```html
<form action="/api/export" method="POST" lvt-form:no-intercept>
    <button type="submit">Export CSV</button>
</form>
```

A link that changes only the query updates the page over the open WebSocket. The browser loads every other link, and can fetch its page when the mouse button goes down. See [Navigate Action Reference](navigate.md#when-the-client-emits-it) for the rules.

With `lvt-nav:no-intercept`, the browser loads the page also if only the query changes, and it does not fetch the page before the click:

```html
<a href="?format=print" lvt-nav:no-intercept>Print view</a>
```

> **Note:** Use `lvt-form:no-intercept` on `<form>` elements and `lvt-nav:no-intercept` on `<a>` elements. These are semantically distinct: form interception vs. link/navigation interception.

### Transport Compatibility

| Mechanism | No JS | JS + HTTP | JS + WebSocket |
|-----------|-------|-----------|----------------|
| `button name="action"` | Native POST | Client extracts | Client extracts |
| `form name` | N/A (use button) | Client reads | Client reads |
| Hidden inputs | Native POST | In FormData | In FormData |

---

## Event Bindings

LiveTemplate uses `lvt-*` attributes to bind DOM events to server-side actions. These are for interactions that standard HTML forms cannot express. `lvt-on:` works with each event name, for example `dblclick`, `focus` or an event of your own script.

### One Click Runs One Action

```html
<li data-key="{{.ID}}" lvt-on:click="open" data-id="{{.ID}}">
    {{.Name}}
    <form><button name="delete" value="{{.ID}}">Delete</button></form>
</li>
```

The element nearest to the click wins. A click on Delete runs only `Delete()`, and a click on the name runs `Open()`.

- A submit button with its own `lvt-on:click` runs this action, and the form does not go out. Enter in a field still sends the form, if the form or the button has a name for its action. If not, Enter runs the action of the button.
- A click on a label runs the action of its checkbox one time.
- A link with `lvt-on:click` runs the action and opens its page. If the link goes to the address of the page itself, only the action runs.

Give each row that has a form or an action a `data-key`, and also a form that shows one record. An action can wait, for example for the pause of `lvt-mod:debounce`. Without the key, an update can show another record in the same element in the meantime. The action then has the id of that record. The key must not change when a new record gets its id.

### Basic Events

```html
<!-- Click events -->
<button lvt-on:click="submit">Submit</button>
<button lvt-on:click="delete" data-id="{{.ID}}">Delete</button>

<!-- Form submission -->
<form>
    <input type="text" name="title" required>
    <button name="save">Save</button>
</form>

<!-- Input events -->
<input lvt-on:change="validate" name="email">
<input lvt-on:input="search" name="query">
```

### Mouse Events

```html
<!-- Hover events -->
<div lvt-on:mouseenter="showTooltip" lvt-on:mouseleave="hideTooltip">
    Hover for tooltip
</div>

<!-- Click events -->
<button lvt-on:click="handleClick">Click me</button>
```

### Keyboard Events

```html
<!-- Keydown events -->
<input lvt-on:keydown="handleKey" name="search">

<!-- With key filtering -->
<input lvt-on:keydown="submit" lvt-key="Enter" name="query">
<div lvt-on:window:keydown="closeModal" lvt-key="Escape">
    Modal content
</div>
```

### Window Events

```html
<!-- Global keyboard events -->
<div lvt-on:window:keydown="handleShortcut" lvt-key="Escape">

<!-- Scroll events -->
<div lvt-on:window:scroll="loadMore" lvt-mod:throttle="100">

<!-- A click anywhere closes the menu -->
<button name="open">Menu</button>
{{if .IsOpen}}<ul lvt-on:window:click="close"><li>...</li></ul>{{end}}
```

Put `lvt-on:window:click` inside the `{{if}}` that shows the menu. If it is always in the page, the click that opens the menu also closes it.

---

## Data Passing

Pass data to Tier 2 event handlers using `data-*` attributes. In a form, a hidden input or the `value` of the button does the same. See [Standard HTML — Data Passing](#data-passing-1) above.

### Simple Data

```html
<button lvt-on:click="delete" data-id="{{.ID}}">
    Delete
</button>
```

### Multiple Data Attributes

```html
<button lvt-on:click="update"
    data-id="{{.ID}}"
    data-status="{{.Status}}"
    data-priority="{{.Priority}}">
    Update Item
</button>
```

### Accessing Data in Go

```go
// Action "delete" with data-id
func (c *Controller) Delete(state State, ctx *livetemplate.Context) (State, error) {
    id := ctx.GetString("id")
    // Delete item with id
    return state, nil
}

// Action "update" with multiple data-* attributes
func (c *Controller) Update(state State, ctx *livetemplate.Context) (State, error) {
    id := ctx.GetString("id")
    status := ctx.GetString("status")
    priority := ctx.GetInt("priority")
    // Update item
    return state, nil
}
```

**Available methods:**
- `ctx.GetString(key string) string`
- `ctx.GetInt(key string) int`
- `ctx.GetFloat(key string) float64`
- `ctx.GetBool(key string) bool`
- `ctx.Has(key string) bool`

---

## Form Lifecycle Events

Forms emit JavaScript events during the action lifecycle that you can listen to.

### Event Types

```javascript
const form = document.querySelector('form');

// Fires when action starts
form.addEventListener('lvt:pending', (e) => {
    console.log('Submitting...');
    // Show loading spinner
});

// Fires on validation errors
form.addEventListener('lvt:error', (e) => {
    console.log('Errors:', e.detail.errors);
    // Display error messages
});

// Fires on successful action (no errors)
form.addEventListener('lvt:success', (e) => {
    console.log('Saved!');
    // Show success message, redirect, etc.
});

// Always fires when action completes (success or error)
form.addEventListener('lvt:done', (e) => {
    console.log('Completed');
    // Hide loading spinner
});
```

### Document-Level Events

Lifecycle events also bubble to the document level:

```javascript
// Listen for any action lifecycle events
document.addEventListener('lvt:pending', (e) => {
    console.log('Action starting:', e.detail.action);
});

document.addEventListener('lvt:success', (e) => {
    console.log('Action succeeded:', e.detail.action);
});
```

### Event Detail

```javascript
form.addEventListener('lvt:success', (e) => {
    console.log(e.detail);
    // { action: "save", success: true, errors: {} }
});
```

A form also gets `lvt:done` and `lvt:error` when no action ran. The form then opens and keeps the typed text. `errors` has one of these names:

| Name | Cause |
|---|---|
| `_general` | The request failed, or the page has an error in its template. The server log has the error. |
| `_rate_limit` | The browser sent more messages than `WithMessageRateLimit` allows. |

An update that another user, `Async` or `Stream` causes fires none of these events.

If the client cannot apply an update, it asks the server for the full page one time, and the page is then right. If this fails too, `lvt:error` fires on the element with `data-lvt-id`, and `detail.code` is `update_failed`. The page can then show old values until the next action of the user.

If the template has an error in an update that answers no action, `lvt:error` fires on the same element with the code `render`. See [Error in an Update from the Server](error-handling.md#error-in-an-update-from-the-server).

---

## Reactive Attributes

Reactive attributes allow declarative DOM manipulation in response to action lifecycle events or native DOM events, without writing JavaScript.

### Pattern

```
lvt-el:{method}:on:{trigger}="param"
lvt-el:{method}:on:{action}:{trigger}="param"
```

Where `{trigger}` is a lifecycle state **or** any native DOM event (see below).

### Lifecycle Events

| Event | Description |
|-------|-------------|
| `pending` | Action started, waiting for server response |
| `success` | Action completed successfully (no validation errors) |
| `error` | Action completed with validation errors |
| `done` | Action completed (regardless of success/error) |

### Interaction Triggers

In addition to lifecycle states, `lvt-el:` supports native DOM events as triggers.
These execute client-side with no server round-trip.

| Trigger | DOM Event | Use case |
|---------|-----------|----------|
| `click` | `click` | Toggle visibility on click |
| `focusin` | `focusin` | Open panel when focus enters (bubbles) |
| `focusout` | `focusout` | Close panel when focus leaves (bubbles) |
| `mouseenter` | `mouseenter` | Show on hover |
| `mouseleave` | `mouseleave` | Hide on hover end |
| `click-away` | (synthetic) | Close when clicking outside element |
| Any other | Corresponding DOM event | Custom behavior |

To change a different element, name it with `data-lvt-target`. It takes `#id`, or `closest:selector` for the nearest element around this one.

### Available Methods

| Method | Description | Param |
|--------|-------------|-------|
| `reset` | Resets the form. On `success`, `done` or `error`, it keeps what the user typed after the send | None |
| `addClass` | Adds CSS class(es) | Space-separated classes |
| `removeClass` | Removes CSS class(es) | Space-separated classes |
| `toggleClass` | Toggles CSS class(es) | Space-separated classes |
| `setAttr` | Sets an attribute | `name:value` format |
| `toggleAttr` | Toggles a boolean attribute | Attribute name |

### Event Scope

**Global** - Reacts to any action:

```html
<!-- Reset form on any successful action -->
<form name="save" method="POST" lvt-el:reset:on:success>
    <input name="title">
    <button type="submit">Save</button>
</form>
```

**Action-Specific** - Reacts only to a specific action:

```html
<!-- Reset form only when 'create-todo' succeeds -->
<form name="create-todo" method="POST" lvt-el:reset:on:create-todo:success>
    <input name="title">
    <button type="submit">Add Todo</button>
</form>
```

### Examples

**Loading States:**

```html
<button name="save"
    lvt-el:toggleAttr:on:pending="disabled"
    lvt-el:addClass:on:pending="opacity-50 cursor-wait"
    lvt-el:toggleAttr:on:done="disabled"
    lvt-el:removeClass:on:done="opacity-50 cursor-wait">
    Save
</button>
```

> For choosing between client-owned pending (`lvt-el:*:on:pending`) and server-owned loading (`{{if .Loading}}`), see [Loading States](../guides/progressive-complexity.md#7-loading-states) in the Progressive Complexity Guide.

**Form Reset on Success:**

```html
<form name="create-todo" method="POST" lvt-el:reset:on:success>
    <input type="text" name="title" placeholder="New todo">
    <button type="submit">Add</button>
</form>
```

**Accessibility States:**

```html
<button name="submit"
    lvt-el:setAttr:on:pending="aria-busy:true"
    lvt-el:setAttr:on:done="aria-busy:false">
    Submit
</button>
```

**Error Indicators:**

```html
<!-- Visual feedback on form-level errors -->
<!-- Note: For field-specific validation errors, use .lvt.HasError and .lvt.Error helpers -->
<div
    lvt-el:addClass:on:error="border-red-500"
    lvt-el:removeClass:on:success="border-red-500">
    <form name="save" method="POST">
        <input name="email">
        <button type="submit">Save</button>
    </form>
</div>
```

**Input Validation State:**

```html
<!-- For form inputs with validation errors -->
<input
    type="email"
    name="email"
    lvt-el:setAttr:on:error="aria-invalid:true"
    lvt-el:setAttr:on:success="aria-invalid:false">
```

**Multiple Actions on Same Element:**

```html
<button name="save"
    lvt-el:toggleAttr:on:pending="disabled"
    lvt-el:toggleAttr:on:done="disabled"
    lvt-el:addClass:on:pending="loading"
    lvt-el:removeClass:on:done="loading"
    lvt-el:addClass:on:success="success"
    lvt-el:addClass:on:error="error">
    Save
</button>
```

**Note:** When multiple reactive attributes target the same lifecycle event, all matching methods execute in DOM order. For example, `lvt-el:addClass:on:pending="loading"` and `lvt-el:addClass:on:pending="disabled"` will both add their respective classes.

### DOM Event Trigger Examples

```html
<!-- Toggle dropdown visibility on click -->
<div lvt-el:toggleClass:on:click="open"
     lvt-el:removeClass:on:click-away="open">
  ...
</div>

<!-- Show tooltip on hover -->
<div lvt-el:addClass:on:mouseenter="visible"
     lvt-el:removeClass:on:mouseleave="visible">
  ...
</div>

<!-- Open suggestions on focus, close on blur -->
<div lvt-el:addClass:on:focusin="open"
     lvt-el:removeClass:on:focusout="open"
     lvt-el:removeClass:on:click-away="open">
  <input type="text" ...>
  <ul data-suggestions>...</ul>
</div>
```

### Bracket Expansion (Multi-Action Shorthand)

When the same reactive attribute applies to multiple actions, use bracket syntax to avoid repetition:

```html
<!-- Shorthand: bracket syntax -->
<button
    lvt-on:click="save"
    lvt-el:addClass:on:[save,delete]:pending="opacity-50"
    lvt-el:toggleAttr:on:[save,delete]:pending="disabled">
    Save
</button>

<!-- Equivalent expanded form -->
<button
    lvt-on:click="save"
    lvt-el:addClass:on:save:pending="opacity-50"
    lvt-el:addClass:on:delete:pending="opacity-50"
    lvt-el:toggleAttr:on:save:pending="disabled"
    lvt-el:toggleAttr:on:delete:pending="disabled">
    Save
</button>
```

Bracket expansion works for **any** `lvt-<namespace>:` prefix — the built-in `lvt-el:*` and `lvt-form:*`, and app-defined ones such as `lvt-x:tooltip:on:[save,delete]:pending` — including boolean attributes (no `="value"`). Bracket syntax works everywhere in templates, including inside `{{range}}` and `{{if}}` blocks.

> **Note:** Attribute values must be quoted (`="..."` or `='...'`). Unquoted values like `lvt-el:addClass:on:[a,b]:pending=loading` will produce incorrect output. Bracket expansion operates on raw template source, so patterns inside `<script>` or `<style>` blocks would also be expanded if they match — though the full `lvt-<ns>:<method>:on:[…]:<state>` shape makes false matches unlikely in practice.

---

## Validation

LiveTemplate provides server-side validation with automatic error display.

### Server-Side Validation

```go
import "github.com/go-playground/validator/v10"

var validate = validator.New()

type TodoInput struct {
    Title string `json:"title" validate:"required,min=3,max=100"`
    Tags  string `json:"tags" validate:"required"`
}

func (c *TodoController) Add(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    var input TodoInput
    if err := ctx.BindAndValidate(&input, validate); err != nil {
        return state, err // Errors automatically sent to client
    }
    // Input is valid, proceed
    state.Todos = append(state.Todos, Todo{Title: input.Title})
    return state, nil
}
```

### Template Error Display

```html
<form name="add" method="POST">
    <div>
        <label for="title">Title</label>
        <input
            type="text"
            name="title"
            id="title"
            {{if .lvt.HasError "title"}}aria-invalid="true"{{end}}>

        {{if .lvt.HasError "title"}}
            <small class="error">{{.lvt.Error "title"}}</small>
        {{end}}
    </div>

    <button type="submit">Add Todo</button>
</form>
```

### Error Helpers

**In templates:**
- `{{.lvt.HasError "field"}}` - Check if field has error
- `{{.lvt.Error "field"}}` - Get error message for field
- `{{.lvt.Errors}}` - Get all errors map

---

## Rate Limiting

Control how often events are processed using debounce and throttle.

### Debounce

Wait for user to stop typing before triggering action.

```html
<!-- Wait 300ms after user stops typing -->
<input
    lvt-on:input="search"
    lvt-mod:debounce="300"
    name="query"
    placeholder="Search...">
```

**Use for:** Search inputs, auto-save, validation

### Throttle

Limit event frequency to at most once per interval.

```html
<!-- Fire at most once every 100ms -->
<div lvt-on:window:scroll="loadMore" lvt-mod:throttle="100">
```

**Use for:** Scroll events, resize events, mouse tracking

---

## Directives

Directives provide declarative behavior for common UI patterns.

### Scroll Directives

Control scroll behavior after DOM updates.

```html
<!-- Scroll to bottom -->
<div lvt-fx:scroll="bottom" class="chat-messages">
    {{range .Messages}}
        <div>{{.Text}}</div>
    {{end}}
</div>

<!-- Sticky scroll (only if user is near bottom) -->
<div lvt-fx:scroll="bottom-sticky" style="--lvt-scroll-threshold: 100">
    {{range .Logs}}
        <div>{{.}}</div>
    {{end}}
</div>

<!-- Scroll to top -->
<div lvt-fx:scroll="top">...</div>

<!-- Preserve scroll position -->
<div lvt-fx:scroll="preserve">...</div>
```

| Attribute | Description |
|-----------|-------------|
| `lvt-fx:scroll` | Scroll mode: `bottom`, `bottom-sticky`, `top`, `preserve` |
| `--lvt-scroll-behavior` | CSS custom property: `auto` (default), `smooth` |
| `--lvt-scroll-threshold` | CSS custom property: pixel threshold for sticky scroll (default: `100`). Parsed as an integer; `px` suffix is accepted but optional |

**`bottom-sticky` first-run behavior:** On the first encounter (fresh element), `bottom-sticky` scrolls to bottom unconditionally using `scrollTo()` with `behavior: "instant"` (a [valid Web API value](https://developer.mozilla.org/en-US/docs/Web/API/Element/scrollTo) that jumps without animation). Subsequent updates only scroll if the user is within the threshold. Use `data-key` on the scrollable element to reset this when content changes (e.g., switching chat sessions).

### Highlight Directives

An element flashes if an update changed something in it, or if the element is new.

```html
<!-- Highlight updated item -->
<div lvt-fx:highlight="flash" style="--lvt-highlight-color: #ffc107; --lvt-highlight-duration: 500ms">
    {{.UpdatedContent}}
</div>
```

| Attribute | Description |
|-----------|-------------|
| `lvt-fx:highlight` | Highlight mode: `flash` |
| `--lvt-highlight-color` | CSS custom property: background color (default: `#ffc107`) |
| `--lvt-highlight-duration` | CSS custom property: duration (default: 500ms) |

### Animation Directives

Apply entrance animations to elements.

```html
<!-- Fade in -->
<div lvt-fx:animate="fade">New content</div>

<!-- Slide in -->
<div lvt-fx:animate="slide" style="--lvt-animate-duration: 300ms">Slide content</div>

<!-- Scale in -->
<div lvt-fx:animate="scale">Pop content</div>
```

| Attribute | Description |
|-----------|-------------|
| `lvt-fx:animate` | Animation type: `fade`, `slide`, `scale` |
| `--lvt-animate-duration` | CSS custom property: duration (default: 300ms) |

The directives run after every DOM content update. To change the look of an element on a DOM event or on a state of an action, use a class with [`lvt-el:`](#reactive-attributes).

### Scroll Sentinel (Infinite Scroll)

Triggers a `load_more` action when the element scrolls into view, enabling infinite scroll without custom JavaScript. Uses an IntersectionObserver internally.

```html
{{if .HasMore}}
<div lvt-scroll-sentinel data-key="sentinel">
  <small aria-busy="true">Loading older messages…</small>
</div>
{{end}}
```

| Attribute | Description |
|-----------|-------------|
| `lvt-scroll-sentinel` | Marks the element as an infinite-scroll trigger. When it enters the viewport, the client sends a `load_more` action to the server |

The action name `load_more` is hardcoded and not configurable. It maps to a `LoadMore()` handler on the server via livetemplate's standard snake_case-to-PascalCase action routing. The handler increments a page counter and returns more items. Conditionally render the sentinel with `{{if .HasMore}}` so it disappears when all items are loaded. The observer automatically cascades — if the sentinel is still visible after new items load, it fires again.

The `data-key="sentinel"` ensures stable identity across re-renders so it stays the same element when the content around it changes. One sentinel per page is the expected use case — the action name is not configurable.

---

## Modals

Use the native `<dialog>` element with `command`/`commandfor` for modal dialogs. No `lvt-*` attributes needed — this is a Tier 1 pattern.

The client polyfills the [Invoker Commands API](https://developer.mozilla.org/en-US/docs/Web/HTML/Reference/Attributes/command) for browsers that don't support it natively (Firefox, Safari as of April 2026). The polyfill calls `.showModal()` / `.close()` on the target `<dialog>`, providing backdrop, focus trapping, and Escape key handling across all browsers. Feature detection via `commandForElement` makes the polyfill a no-op when native support lands.

### Supported commands

| Button Attribute | Target | Effect |
|---|---|---|
| `command="show-modal" commandfor="dialog-id"` | `<dialog id="dialog-id">` | Calls `.showModal()` |
| `command="close" commandfor="dialog-id"` | `<dialog id="dialog-id">` | Calls `.close()` |

### Auto-close on success

Any form inside a `<dialog>` that completes successfully will have its parent dialog closed automatically. This means the dialog stays open for validation errors but closes on success — no extra attributes needed.

A `<form method="dialog">` inside a `<dialog>` closes the dialog immediately on submit (before the server responds). Use this only when you don't need server-side validation feedback inside the dialog. A named button in such a form needs no Go method. See [Unknown actions](error-handling.md#unknown-actions).

See [Progressive Complexity Guide — Dialogs](../guides/progressive-complexity.md#5-dialogs) for the full walkthrough.

### Server-managed modals

For modals whose visibility is controlled by server state (e.g., confirmation dialogs triggered by a server action), use the `lvt/components/modal` package. See the [todos example](https://github.com/livetemplate/examples/tree/main/todos).

---

## Automatic Client-Side State Preservation

An update keeps what the user typed, ticked, chose or opened. This needs no attribute.

### Text, Checkboxes, Radio Groups and Selects

A field keeps the change of the user until the server has it. Until then, a push of a different person does not replace it, also after the user left the field.

```html
<!-- A push does not change the text that the user types here -->
<input type="text" name="title" value="{{.Title}}">
```

A field shows the new value of the server in these cases:

- The user did not change the field.
- The server accepted an action with this text, and later changes the value.
- The user started an action after the change, and its answer changes the value. Examples are a submit whose text the app cleans, and a button that loads a template. For an automatic save (`Change()` or `lvt-on:input`), the field shows the new value when the user leaves it.
- The app calls [`ctx.ResetField`](controller-pattern.md#clearing-what-the-user-typed).

An automatic save is not enough for the second case while the user is in the field. `Change()` can check a text and not store it, or keep it only in the state. So the client compares three values:

- The server sends the value from before the edit again, for example because the app loaded the record again. Nobody wrote something new, so the text of the user stays. But if the page had a different value after the user left the field, for example the saved text itself, the value shows. So an undo works.
- The server sends the text of the user. Nothing changes.
- The server sends a different value. If `Change()` read the field, the user sees it at the first update after they left the field.

A second button of a form, such as "Add tag", also sends the other fields. If its action does not read a field, the text in this field counts as not saved.

The other attributes of the field, such as `class`, change at once. Two rules apply to a text field or a select while the user is in it:

- `disabled`, `readonly`, `hidden` and `inert` wait for the first update after the user left it. So a click on Save still sends the text.
- The client writes only the attributes that the server changed. The height that a script gave to a `<textarea>`, or a password that the user made readable, stays. After the user left the field, the next update removes such a change.

The user can take a change back before `Change()` starts. This is no edit, so a new value of the server shows at once, and `Change()` does not get the older value.

If the server changes a text field while the user is in it, the caret stays with its words, and marked words stay marked. A browser gives no caret for `type="number"` and `type="email"`. While the user is in such a field, it shows only a new value that answers an action of the user. Any other new value shows when the user leaves the field.

If the server refuses an action, the text of the user stays, so the user can correct it. This is also so if `Change()` stores the text, returns an error, and the page then brings an older text of the user. If the server did not change the value, the text stays too. An app that wants its own value back uses `ctx.ResetField`.

A radio group counts as one choice, and so does a `<select>`. If the option that the user chose goes away, the field shows the choice of the server.

If the connection fails before the answer to a save of `Change()`, the client sends the field again one time after the next update. It does not do so if a different person changed the field in the meantime. The field then still shows the text of the user, which is not sent. After a new connection, a text that the server did not accept stays in the field. A text that the server accepted also stays, if the server lost its state and again has the value from before the change.

**A checkbox or a radio button with `lvt-on:click` shows the state of the server after each answer.** If the server refuses the click or does not store it, the tick goes back:

```html
<!-- The answer of the server decides about the tick -->
<input type="checkbox" {{if .Done}}checked{{end}} lvt-on:click="Toggle" data-id="{{.ID}}">
```

If the template never writes `checked`, the tick stays, except after an action that the server refused.

With `lvt-on:change`, a refused tick stays. Use it if the click only tells something to the server.

### The Field with the Focus

The caret and the selection stay with their words when an update changes the text. The scroll position stays too. An open list of suggestions (`<datalist>`), an open `<select>` and an open date picker stay open when the rest of the page changes.

While the user is in a date or a time field, `value`, `min`, `max` and `step` wait, because the browser removes a part of a date at such a change. They arrive when the user leaves the field.

After the user sends a form, the text field or select in which he was last gets the focus back. So the user of a chat can go on typing. This occurs one time, with the next update that changes the page. It is the same if a `<div>`, a custom element or a script sends the form, also from outside of it.

Many apps store something and answer with the same page, and the change comes a moment later. Examples are `lt.Async`, a push with `Publish`, and the live lists of lvtpb. The focus then waits for the next update that changes the page. This update can also come from a different person.

The focus stays where the user put it in these cases:

- The user pressed or clicked something else after the form was sent.
- The user pressed a key such as Tab, an arrow, Escape, Enter or the space bar.
- The user is in a different field. If the form saves itself with `lvt-on:change`, a click on the next field leaves the user there.

A letter that the user types before the update goes to the page, for example to a shortcut.

If the change brings the next step of a form, the old text field is gone, locked or hidden. The new element with `autofocus` then gets the focus:

```html
<form name="next">
  {{if eq .Step 1}}<input name="email">{{else}}<input name="code" autofocus>{{end}}
  <button>Next</button>
</form>
```

After a button with `lvt-on:click` that sends no form, a new element with `autofocus` also gets the focus. Otherwise the focus stays on the button.

If an update removes or hides a list of suggestions that has the focus, the text field from which the user came gets it.

If the server or the client locks or hides the element with the focus for some time, the element gets the focus back when it opens. This applies to `disabled`, `hidden`, a locked `<fieldset>` and `lvt-form:disable-with`. If the user went to a different element, the focus stays there.

A field in a locked `<fieldset>` takes no letters. If the user must be able to type while the form is sent, do not put the field in a `<fieldset>`.

### Open Details, Dialogs and Popovers

A `<details>`, a `<dialog>` or a popover that the user opened or closed stays so, and an update changes its content. If the server changes the attribute `open`, the server wins. A successful form in a dialog also closes it.

A `<details>` without `open` in the template also closes after a choice in it. A choice is a button, a link or a radio button that starts an action, also through a script. The menu closes with the next update that changes the page, in the same way as the focus goes back.

The menu stays open in these cases:

- The answer to the action has an error.
- The user did something else since the choice, for example a click on a different element.
- The user is in a text field or a select in the menu, for example in a form that adds one entry after another.
- The action is an automatic save, or its button is in the `<summary>`.

If the menu must always stay open, add `lvt-ignore-attrs`.

```html
<!-- Stays open when the count changes -->
<details>
  <summary>{{.Count}} files</summary>
</details>
```

If the user closes a dialog that the server opened, the server still renders `open`. A second click on the button of the app then changes nothing. Call `ctx.ResetField` with the `id` of the dialog in the action that opens it. The same call closes a popover, which has no attribute for its state.

### Client-Applied Classes and Attributes (`lvt-el:`)

Classes and attributes applied by the five state-mutating [`lvt-el:` actions](#reactive-attributes) — `addClass`, `removeClass`, `toggleClass`, `setAttr`, `toggleAttr` — are **client-owned**. The client records what it applied, and an update does not remove it.

```html
<!-- Stays open across an unrelated server re-render -->
<div lvt-el:toggleClass:on:click="open" class="menu">…</div>
```

The rules:

- **The change of the client stays while the server renders the same value as before.** A class that `removeClass` took away also stays away, and this makes click-away dismissal work.
- **If the server changes an attribute that `setAttr` or `toggleAttr` set, the server wins.** A class from `addClass`, `removeClass` or `toggleClass` stays when the server changes other classes of the element.
- **`toggleAttr` with `open` follows the rule for [open elements](#open-details-dialogs-and-popovers).**
- **The element does not need the attribute itself.** With `data-lvt-target`, the change lands on an element without an `lvt-el:*` attribute, and it stays too.
- **Element identity is required.** The `replaceWith` / `replaceChildren` paths destroy the node, so client-owned state legitimately dies with it.

You do **not** need `lvt-ignore-attrs` here — see the note under [Manual Preservation](#manual-preservation-with-lvt-ignore) for why it never worked for this case.

**Requires `@livetemplate/client` v0.18.1 or newer.**

### When the server's value wins

| What the user or the client changed | The server's value wins |
|-----------|-------------|
| Text, tick or choice | When the server changes the value after it accepted the change, or in the answer to a later action of the user |
| Checkbox or radio button with `lvt-on:click` | At each answer to its click |
| Open state of `<details>`, dialogs and popovers | When the server changes `open` |
| Attributes from `setAttr` and `toggleAttr` | When the server changes the attribute |
| Classes from `addClass`, `removeClass` and `toggleClass` | When the server renders the same change |
| Any field or open state | When the app calls `ctx.ResetField` with its `name` or `id` |

### What a Script of the Page Changed

An update takes back what a script changed on the page. For example, a button that a script set to "Adding..." shows its old text again. A script that formats a price after each update always gets the text of the server.

A row can stay as the script left it. This is so if all of these are true:

- The list is directly in the template of the page, and not in an `{{if}}` or in another list.
- The rows have a `data-key`, and no `id` with a different value before it.
- No list is in a row, and no text is between the rows.
- The update changes only rows of lists, and not this row.

So a row that the browser translated stays when a new row comes. Do not build on it: the next update of something else brings the text of the server back. To keep a change, use one of the attributes of the next section.

A custom element that draws itself from its attributes keeps its content. This is an element with `observedAttributes` and an `attributeChangedCallback` that writes its text, its children or its own attributes. An update runs the element on the new HTML first, and then compares the page with the result. So a new object of the class can be made at an update, and its constructor must not send a request or add a listener to `window`. Do this in `connectedCallback`.

An element that counts or reads the rows of a list beside it can show old content after an update. Draw such a count with the template.

Put `lvt-ignore` on an element that draws itself only in `connectedCallback`, or later, such as a chart that waits for its data. The next update takes away what it drew.

A table that a script sorted stays sorted while only values change. The order of the server comes back when the server adds, removes or moves a row. A list in a row, for example the cards in the columns of a board, gets the order of the server at each update.

### A Drag That Your App Refuses

A script can move a row and then send an action, as a drag does. If your app refuses the action, the list that the row left and the list that it came to get the order of the server. You need no code for this.

- A refusal is each answer with an error: an error of the action method, of `WithActionGuard` or of the rate limit. Over HTTP, a status of 4xx counts too.
- Your app has to store the new order when it accepts a drag. Without this, a later refusal shows the old order in these lists.
- A row counts as dragged if the script moves an element that the user pressed, or one around it. For a key, this is the element with the focus.
- The action takes these lists only if it goes out before the next click or key of the user. So send the action when the drag ends.
- A drag without such an action stays, also when a later action is refused. The server's order still comes back when a row of the list comes, goes or moves.
- While the pointer is down, an update does not move the row that the user drags.
- A save during the typing takes no list with it.
- A button that moves the row beside its own row does not count. Write "Move down" so that it moves its own row.

Give the rows that the user can drag a `data-key`.

A row that a script takes out of the page and puts back shows the content of the server at the next update.

### Rows Without a Key

Give the rows a `data-key` if they have fields. The key must come from the record, and not from the number of rows, such as `data-key="form-{{len .Items}}"`. With a new key, the element is a new one, and a click that the user does at this moment is lost.

Without a key, the client finds a row again by its content and its place. If one blank line gets a text, the text of the user in the other lines stays. But if equal rows come or go, nobody can know which of them it was.

A row that is saved while the user types often gets its id with the first save. The client then keeps the row, its text and the focus, if the new row shows the text that the page sent. Put the id in a hidden field with the name `id`, so that a row that comes or goes does not take the text of the user to a different record.

### Manual Preservation with `lvt-ignore`

For cases where automatic preservation doesn't cover your needs, three attributes provide explicit control:

- **`lvt-ignore`** — An update skips the element and everything in it. Use this for third-party widgets (maps, rich-text editors) whose DOM is managed by external JavaScript. Checked on the live DOM element, so it can be set from templates or client JS. Equivalent to Phoenix LiveView's `phx-update="ignore"`.

  `Change()` gets no field from this element, because it belongs to your script. A field in it still goes with its form.

- **`lvt-ignore-attrs`** — Skips attribute diffing but still diffs children. Use this when a script of the page sets attributes that an update must not remove, and the content still comes from the server.

  > **Not the tool for `lvt-el:` state.** `lvt-ignore-attrs` only copies attributes the incoming element *lacks*, and any element using `toggleClass` already carries a server-emitted base `class` — so `class` was always skipped and the client's token was lost anyway. Classes and attributes applied by `lvt-el:` are preserved automatically; see [Client-Applied Classes and Attributes](#client-applied-classes-and-attributes-lvt-el).

- **`lvt-guard`** — Asks the page before each update of the element. Use this for an editor that has text the server does not know yet. The element gets the event `lvt:before-update`. If a listener calls `preventDefault()`, the element and everything in it stay as they are. The next update after the listener permits it brings the new content.

  ```html
  <div id="editor" lvt-guard>{{.Text}}</div>
  <script>
    let unsaved = false; // your editor sets this
    document.addEventListener("lvt:before-update", (event) => {
      if (event.target.id === "editor" && unsaved) event.preventDefault();
    });
  </script>
  ```

  - Look at `event.target` first. The event bubbles, so a listener hears it for each element with `lvt-guard`.
  - **The listener must not change the page.** The client asks while it plans the update. If the listener removes a row, the text that the user typed there can go away. A text that it writes can stay.
  - `event.detail.to` is the new element. What the listener writes there comes in the page with the update.
  - To change the page after an update, listen for `lvt:updated`.

The client reads `lvt-ignore` and `lvt-ignore-attrs` on the live element. When the server stops sending one of them, the live element keeps it. A script must remove it, or the element needs another `data-key`.

---

## File Uploads

Handle file uploads with progress tracking.

### Basic Upload

```html
<form method="POST">
    <input type="file" lvt-upload="avatar" name="avatar">
    <button name="save-profile" type="submit">Save</button>
</form>
```

### Multiple Files

```html
<input type="file" lvt-upload="documents" name="docs" multiple>
```

### Upload Attributes

| Attribute | Description |
|-----------|-------------|
| `lvt-upload` | Upload identifier for tracking |
| `lvt-upload-with` | Send this field along with an upload fired from the same form. Opt-in — unmarked fields never reach the upload endpoint |

Uploads fire on file selection, not on form submit, and progress events are
emitted as the bytes move. Because there is no submit for the user to review,
nothing else in the form travels with the upload unless it is marked
`lvt-upload-with` — see [Sending form fields with an upload](uploads.md#sending-form-fields-with-an-upload).

---

## Form Behavior

### Preserve Form Data

By default, forms reset after successful submission. Use `lvt-form:preserve` to keep form values:

```html
<form name="search" method="POST" lvt-form:preserve>
    <input name="query">
    <button type="submit">Search</button>
</form>
```

### Disable Button During Submit

Show loading state on submit buttons:

```html
<form method="POST">
    <input name="title">
    <button name="save" type="submit" lvt-form:disable-with="Saving...">Save</button>
</form>
```

### Ask Before an Action

`data-confirm` asks the user with the `confirm` dialog of the browser. After No, nothing goes to the server:

```html
<button name="delete" data-id="{{.ID}}" data-confirm="Delete this item?">Delete</button>
```

It works on a link, on an element that sends an action with a click, and on a button with `command`, such as the one that closes a dialog. For a form, write it on the form, or on one of its buttons:

```html
<form method="POST">
    <input name="title" value="{{.Title}}">
    <button name="save">Save</button>
    <button name="delete" data-confirm="Delete this item?">Delete</button>
</form>
```

Here only Delete asks. If the form and the button both have a text, the client uses the text of the button. An empty `data-confirm=""` on a button asks nothing.

- No also stops the browser. It does not post the form, not even one with `lvt-form:no-intercept`. It does not follow the link or run the `command` of the button.
- The question comes at the click, before the wait of `lvt-mod:debounce`, and also before the client is connected.
- `lvt-mod:throttle` still counts. A click in the time after an action asks, but sends nothing if the user answers before that time is over.
- Other events, such as `lvt-on:keydown` and `lvt-on:change`, do not ask.
- Classes and attributes of `lvt-el:…:on:click` change also after No.
- The text does not go to the server as data.

**Without JavaScript there is no question.** The form goes to the server at once. If a mistake would be costly, show a page or a step of your own that asks.

#### Cancel a click with a script

If a script of the page cancels a `click` or a `submit`, the client sends nothing, follows no link and opens no dialog. So `onclick="return confirm('Delete?')"` and `onsubmit="return confirm('Delete?')"` work too, if your Content-Security-Policy allows inline scripts.

For a dialog of your own, cancel the submit, and submit the form again after Yes:

```html
<form method="POST" id="delete-form">
    <button name="delete">Delete</button>
</form>
<dialog id="sure">
    Delete this item?
    <button id="yes">Yes</button>
</dialog>
<script>
  const form = document.getElementById("delete-form");
  const dialog = document.getElementById("sure");
  let sure = false;
  form.addEventListener("submit", (event) => {
    if (sure) {
      sure = false;
      return;
    }
    event.preventDefault();
    dialog.showModal();
  });
  document.getElementById("yes").onclick = () => {
    dialog.close();
    sure = true;
    form.requestSubmit(form.querySelector("[name=delete]"));
  };
</script>
```

Your script must cancel the event on the element, on one of its parents, or on `document`. On `window`, use the capture phase.

To see that the client took a click on a link or a submit, read `event.defaultPrevented` in a listener on `window`. A listener on `document` runs before the client.

---

## Attribute Reference

Complete reference of all `lvt-*` and `data-*` template attributes.

### Event Attributes (`lvt-on:`)

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-on:click` | Click event | `<button lvt-on:click="save">` |
| `lvt-on:change` | Input change event | `<select lvt-on:change="sort">` |
| `lvt-on:input` | Input event (every keystroke) | `<input lvt-on:input="search">` |
| `lvt-on:keydown` | Keydown event | `<input lvt-on:keydown="submit">` |
| `lvt-on:keyup` | Keyup event | `<input lvt-on:keyup="handle">` |
| `lvt-on:focus` | Focus event | `<input lvt-on:focus="highlight">` |
| `lvt-on:blur` | Blur event | `<input lvt-on:blur="validate">` |
| `lvt-on:mouseenter` | Mouse enter event | `<div lvt-on:mouseenter="show">` |
| `lvt-on:mouseleave` | Mouse leave event | `<div lvt-on:mouseleave="hide">` |
| `lvt-on:click-away` | Click outside element | `<div lvt-on:click-away="close">` |
| `lvt-on:window:keydown` | Global keydown | `<div lvt-on:window:keydown="close">` |
| `lvt-on:window:keyup` | Global keyup | `<div lvt-on:window:keyup="handle">` |
| `lvt-on:window:scroll` | Window scroll | `<div lvt-on:window:scroll="load">` |
| `lvt-on:window:resize` | Window resize | `<div lvt-on:window:resize="adjust">` |
| `lvt-on:window:focus` | Window focus | `<div lvt-on:window:focus="refresh">` |
| `lvt-on:window:blur` | Window blur | `<div lvt-on:window:blur="pause">` |

### Data Attributes

| Attribute | Description | Example |
|-----------|-------------|---------|
| `data-<key>` | Pass data to action | `data-id="{{.ID}}"` |

**Note:** The method reads `data-*` attributes via `ctx.GetString()`, `ctx.GetInt()`, etc.

### Reactive Attributes (`lvt-el:`)

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-el:reset:on:{trigger}` | Reset form on trigger | `lvt-el:reset:on:success` |
| `lvt-el:addClass:on:{trigger}` | Add class(es) on trigger | `lvt-el:addClass:on:pending="loading"` |
| `lvt-el:removeClass:on:{trigger}` | Remove class(es) on trigger | `lvt-el:removeClass:on:done="loading"` |
| `lvt-el:toggleClass:on:{trigger}` | Toggle class(es) on trigger | `lvt-el:toggleClass:on:click="active"` |
| `lvt-el:setAttr:on:{trigger}` | Set attribute on trigger | `lvt-el:setAttr:on:pending="aria-busy:true"` |
| `lvt-el:toggleAttr:on:{trigger}` | Toggle boolean attr on trigger | `lvt-el:toggleAttr:on:pending="disabled"` |

**Note:** `{trigger}` can be a lifecycle state (`pending`, `success`, `error`, `done`), any native DOM event (`click`, `focusin`, `focusout`, `mouseenter`, `mouseleave`, etc.), or the synthetic `click-away`. For action-specific: `lvt-el:reset:on:create-todo:success`.

A reset on `success`, `done` or `error` keeps the text that the user typed after the send, as a successful form does. This is also so for a second form that the attribute resets. A reset on a click or on a different DOM event removes all text.

### Modifier Attributes (`lvt-mod:`)

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-key` | Filter keyboard events by key | `lvt-key="Enter"` |
| `lvt-mod:debounce` | Debounce delay in milliseconds | `lvt-mod:debounce="300"` |
| `lvt-mod:throttle` | Throttle interval in milliseconds | `lvt-mod:throttle="100"` |

### Form Attributes (`lvt-form:`, `lvt-nav:`)

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-form:preserve` | Keep form values after submit | `<form lvt-form:preserve>` |
| `lvt-form:disable-with` | Button text during submit | `lvt-form:disable-with="Saving..."` |
| `lvt-form:no-intercept` | Opt-out of form interception | `<form lvt-form:no-intercept>` |
| `lvt-nav:no-intercept` | The browser follows the link, also if only the query changes. It does not fetch the page before the click | `<a lvt-nav:no-intercept>` |
| `data-confirm` | Ask with the `confirm` dialog of the browser before a click or a submit. After No, nothing is sent | `<button name="delete" data-confirm="Delete this item?">` |

### Directive Attributes (`lvt-fx:`)

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-fx:scroll` | Scroll behavior | `lvt-fx:scroll="bottom"` |
| `lvt-fx:highlight` | Highlight effect | `lvt-fx:highlight="flash"` |
| `lvt-fx:animate` | Entrance animation | `lvt-fx:animate="fade"` |

Directives use CSS custom properties for configuration: `--lvt-scroll-behavior`, `--lvt-scroll-threshold`, `--lvt-highlight-color`, `--lvt-highlight-duration`, `--lvt-animate-duration`.

### Standalone Directive Attributes

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-scroll-sentinel` | Infinite-scroll trigger (IntersectionObserver sends hardcoded `load_more` action) | `<div lvt-scroll-sentinel>` |

### Upload Attributes

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-upload` | File upload identifier | `lvt-upload="avatar"` |
| `lvt-upload-with` | Send this field along with an upload fired from the same form. Opt-in — unmarked fields never reach the upload endpoint. Multipart path only; see [Upload Reference](uploads.md) | `<input type="hidden" name="id" lvt-upload-with>` |

### Preservation Attributes

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-ignore` | An update skips the element and everything in it. Checked on the live DOM (`fromEl`), usable from both templates and client JS. Equivalent to Phoenix LiveView's `phx-update="ignore"` | `<div lvt-ignore class="map-widget">` |
| `lvt-ignore-attrs` | Skip attribute diffing but still diff children. Keeps attributes that a script of the page set, and the content still comes from the server. Not needed for `lvt-el:`-applied classes/attrs, which are preserved automatically | `<div lvt-ignore-attrs>` |
| `lvt-guard` | Asks the page with the event `lvt:before-update` before each update of the element. A listener that calls `preventDefault()` keeps the element as it is. The listener must not change the page | `<div id="editor" lvt-guard>` |

### Identity Attributes

| Attribute | Description | Example |
|-----------|-------------|---------|
| `data-key` | Stable identity of an element, for core and the client. In `{{range}}` templates, controls which items are updated in-place vs. removed/inserted. On a single element, it helps the client find the same element after an update. Hardcoded keys are valid for singletons; use template expressions (`{{.ID}}`) in lists | `<dialog data-key="settings-dialog">` |

### Infinite Scroll

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-scroll-sentinel` | Marks an element as the infinite scroll sentinel. The client's `IntersectionObserver` watches this element; when it enters the viewport (default 200px rootMargin; see observer module in `livetemplate/client`), the client dispatches `load_more` automatically. Only the first matching element per wrapper is observed. Wrap in `{{if .HasMore}}...{{end}}` to prevent infinite empty-load loops | `<div lvt-scroll-sentinel>Loading more...</div>` |

### Valid Key Values

**For `lvt-key` attribute** (not `data-key`):

- Letter keys: `"a"`, `"b"`, `"c"`, etc.
- Special keys: `"Enter"`, `"Escape"`, `"Space"`, `"Tab"`, `"Backspace"`, `"Delete"`
- Arrow keys: `"ArrowUp"`, `"ArrowDown"`, `"ArrowLeft"`, `"ArrowRight"`
- Function keys: `"F1"`, `"F2"`, etc.
- Modifiers: Check `e.ctrlKey`, `e.shiftKey`, `e.altKey`, `e.metaKey` in event listeners

---

## Best Practices

### 1. Use Reactive Attributes for Loading States

Prefer declarative reactive attributes over JavaScript for common UI patterns:

```html
<!-- Good: Declarative loading state -->
<button name="save"
    lvt-el:toggleAttr:on:pending="disabled"
    lvt-el:addClass:on:pending="opacity-50"
    lvt-el:toggleAttr:on:done="disabled"
    lvt-el:removeClass:on:done="opacity-50">
    Save
</button>

<!-- Avoid: JavaScript for simple loading state -->
```

### 2. Use Debounce for Search

```html
<input
    lvt-on:input="search"
    lvt-mod:debounce="300"
    name="query">
```

### 3. Use Throttle for Scroll

```html
<div lvt-on:window:scroll="loadMore" lvt-mod:throttle="100">
```

### 4. Show Validation Errors

```html
<input
    type="email"
    name="email"
    {{if .lvt.HasError "email"}}aria-invalid="true"{{end}}>
{{if .lvt.HasError "email"}}
    <span class="error">{{.lvt.Error "email"}}</span>
{{end}}
```

### 5. Reset Forms on Success

Use reactive attributes for automatic form reset:

```html
<form name="create-todo" method="POST" lvt-el:reset:on:success>
    <input name="title" placeholder="New todo">
    <button type="submit">Add</button>
</form>
```

### 6. Accessibility with Reactive Attributes

```html
<button name="save"
    lvt-el:setAttr:on:pending="aria-busy:true"
    lvt-el:setAttr:on:done="aria-busy:false"
    lvt-el:setAttr:on:error="aria-invalid:true">
    Save
</button>
```

---

## Attribute Census (`meta.attributes`)

On the **initial render only** — over both the WebSocket and the HTTP-JSON transport — the server includes the sorted list of `lvt-*` attribute names it found in your template:

```json
{
  "tree": { "...": "..." },
  "meta": {
    "success": true,
    "capabilities": ["change"],
    "attributes": ["lvt-fx:scroll", "lvt-mod:debounce", "lvt-on:click"]
  }
}
```

The client diffs this against the attributes it actually has handlers for and warns for any it does not, so an attribute that would otherwise sit silently inert — a typo, or a handler bundle the page forgot to load — is loud on the first render instead of never.

**This is a diagnostic, not behavior.** The server does not interpret `lvt-*` attributes: it collects names, and nothing downstream branches on the result. Your template renders byte-identically whether or not a client reads the field. `meta.attributes` is `omitempty`, so a template using no `lvt-*` attributes omits it entirely, and a client that ignores the key is unaffected.

**Why the server rather than a DOM scan.** A client-side scan only sees attributes that have already rendered, so an `lvt-fx:*` attribute inside an untaken `{{if}}` branch would stay invisible until a user reached it. The server sees the whole template — including unrendered branches — so the warning fires immediately.

**Associated templates are covered.** An attribute inside a `{{define}}` block is censused at its `{{template "x" .}}` call site, whether the block lives in the same template string or in a separate file loaded via `ParseFiles`/`ParseFS`.

**What is reported.** Attribute names in attribute position, reduced to the part before `:on:` — `lvt-el:addClass:on:save:pending` and `lvt-el:addClass:on:delete:pending` both report as `lvt-el:addClass`, so the census names handlers rather than growing with your action list. A name with `lvt-fx:` stays whole, because `lvt-fx:` takes no `:on:`. The client then warns about it. Case is preserved (`lvt-el:addClass`, not `lvt-el:addclass`).

**What is not reported, so an absent warning is never proof of correctness:**

| Not censused | Why |
| --- | --- |
| Dynamic names — `lvt-fx:{{.Kind}}` | The name does not exist until render; it collapses to a bare namespace and is discarded |
| Attributes added only by client-side JavaScript | The census reads template source, not the live DOM |
| `data-lvt-*` markers | Framework-internal output (`data-lvt-id`, `data-lvt-loading`, …), not authored extension points |
| `lvt-*` used as a CSS class or an ID value | Not in attribute position — `class="lvt-fade-in"` is a class, not an attribute |

---

## Advanced Usage

### Custom Event Handling

```javascript
document.addEventListener('lvt:connected', () => {
    console.log('WebSocket connected');
});

document.addEventListener('lvt:disconnected', () => {
    console.log('WebSocket disconnected');
});
```

### Accessing Form Data

```javascript
form.addEventListener('lvt:pending', (e) => {
    const formData = new FormData(e.target);
    console.log('Submitting:', Object.fromEntries(formData));
});
```

---

## Related Documentation

- **[Go API Reference](https://pkg.go.dev/github.com/livetemplate/livetemplate)** - Server-side API
- **[Error Handling Reference](error-handling.md)** - Validation, error display, client-side handling
- **[Template Support Matrix](template-support-matrix.md)** - Supported Go template features
- **[Architecture](../design/ARCHITECTURE.md)** - System architecture
- **[Contributing Guide](../../CONTRIBUTING.md)** - How to contribute
