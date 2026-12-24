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
<form method="POST">
    <input type="hidden" name="id" value="{{.ID}}">
    <button name="toggle">{{if .Done}}Undo{{else}}Done{{end}}</button>
    <button name="delete" value="{{.ID}}">Delete</button>
</form>
{{end}}
```

- Hidden inputs: `ctx.GetString("id")`
- Button value: `ctx.GetString("value")`
- `data-*` on button: `ctx.GetString("key")`

### Action Resolution Order

The client resolves the action name in this order (first match wins):

1. `lvt-form:action="X"` on the form → action is `X` (explicit routing, highest precedence)
2. `lvt-submit="X"` on the form → action is `X` (**legacy** — see note below)
3. Clicked button's `name` attribute → action is the button name
4. `form name="X"` → action is `X`
5. None of the above → defaults to `"submit"` → routes to `Submit()`

> **Legacy attribute:** `lvt-submit` is kept for backward compatibility but should be avoided in new code. Prefer button `name` (e.g., `<button name="save">`) or form `name` (e.g., `<form name="search">`) — these work natively without JavaScript. See [Progressive Complexity Reference — Action Resolution Order](progressive-complexity-reference.md#action-resolution-order-tier-1) for the Tier 1 (standard HTML) routing rules.

> **Note:** The form field name `action` is **not** reserved. A form field `<input name="action" value="approve">` flows through to `ActionData` as normal data. Use `lvt-form:action` on the `<form>` element for routing.

### Opt-Out

Forms that should NOT be auto-intercepted (external URLs, downloads):

```html
<form action="/api/export" method="POST" lvt-form:no-intercept>
    <button type="submit">Export CSV</button>
</form>
```

Links that should NOT be auto-intercepted (external pages, legacy routes):

```html
<a href="/legacy-page" lvt-nav:no-intercept>Legacy Page</a>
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

LiveTemplate uses `lvt-*` attributes to bind DOM events to server-side actions. These are for interactions that standard HTML forms cannot express.

### Basic Events

```html
<!-- Click events -->
<button lvt-on:click="submit">Submit</button>
<button lvt-on:click="delete" lvt-data-id="{{.ID}}">Delete</button>

<!-- Form submission -->
<form lvt-form:action="save">
    <input type="text" name="title" required>
    <button type="submit">Save</button>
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
```

---

## Data Passing

Pass data to Tier 2 event handlers using `lvt-data-*` attributes. For Tier 1 forms, use standard HTML instead: hidden inputs (`<input type="hidden" name="id" value="{{.ID}}">`), button `value`, or `data-*` attributes on buttons. See [Standard HTML — Data Passing](#data-passing-1) above.

### Simple Data

```html
<button lvt-on:click="delete" lvt-data-id="{{.ID}}">
    Delete
</button>
```

### Multiple Data Attributes

```html
<button lvt-on:click="update"
    lvt-data-id="{{.ID}}"
    lvt-data-status="{{.Status}}"
    lvt-data-priority="{{.Priority}}">
    Update Item
</button>
```

### Accessing Data in Go

```go
// Action "delete" with lvt-data-id
func (c *Controller) Delete(state State, ctx *livetemplate.Context) (State, error) {
    id := ctx.GetString("id")
    // Delete item with id
    return state, nil
}

// Action "update" with multiple lvt-data-* attributes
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

### Available Methods

| Method | Description | Param |
|--------|-------------|-------|
| `reset` | Calls `form.reset()` | None |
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

Bracket expansion works for **any** `lvt-<namespace>:` prefix — the built-in `lvt-el:*`, `lvt-fx:*` and `lvt-form:*`, and app-defined ones such as `lvt-x:tooltip:on:[save,delete]:pending` — including boolean attributes (no `="value"`). Bracket syntax works everywhere in templates, including inside `{{range}}` and `{{if}}` blocks.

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

> `data-lvt-target` resolution for scroll effects triggered by DOM events is described in [Target Resolution](#target-resolution).

### Highlight Directives

Temporarily highlight elements after updates.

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

### Trigger Types

`lvt-fx:` attributes support three trigger modes:

**Implicit (no `:on:`)** -- fires on every DOM content update:

```html
<div lvt-fx:scroll="bottom-sticky">...</div>
<div lvt-fx:highlight="flash">...</div>
```

**Lifecycle (`:on:{state}`)** -- fires on action lifecycle state:

```html
<div lvt-fx:highlight:on:success="flash">Saved!</div>
<div lvt-fx:highlight:on:save:success="flash">Save confirmed</div>
```

**DOM Event (`:on:{event}`)** -- fires on any native DOM event:

```html
<div lvt-fx:highlight:on:click="flash">Click to highlight</div>
<div lvt-fx:highlight:on:mouseenter="flash">Hover to highlight</div>
<div lvt-fx:animate:on:click="fade">Click to animate</div>
```

#### Target Resolution

DOM event triggers resolve `data-lvt-target` before applying the effect. This lets a button control a different element:

```html
<button lvt-fx:scroll:on:click="bottom"
        data-lvt-target="#chat-log"
        aria-label="Scroll to bottom">↓</button>
```

The button scrolls `#chat-log` to the bottom on click. Without `data-lvt-target`, the effect applies to the trigger element itself. `data-lvt-target` supports `#id` resolution and `closest:selector` (walks up the DOM from the trigger element, equivalent to `element.closest(selector)`).

`data-lvt-target` is also used by [`lvt-scroll-away`](#scroll-away-visibility) to identify which scrollable container to observe.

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

The `data-key="sentinel"` ensures stable identity across re-renders so morphdom patches correctly when surrounding content changes. One sentinel per page is the expected use case — the action name is not configurable.

### Scroll-Away Visibility

Show or hide an element based on scroll position of a target container. When the user scrolls away from the specified edge beyond a threshold, the element gains a `visible` class; when they return, it's removed.

```html
<button class="scroll-bottom-btn"
        lvt-scroll-away="bottom"
        data-lvt-target="#chat-log"
        style="--lvt-scroll-threshold: 200"
        aria-label="Scroll to bottom">↓</button>
```

| Attribute | Description |
|-----------|-------------|
| `lvt-scroll-away` | Edge to watch: `bottom` |
| `data-lvt-target` | Scrollable container to observe (required). See [Target Resolution](#target-resolution) |
| `--lvt-scroll-threshold` | CSS custom property: pixel distance from edge to toggle visibility (default: `200`). The CSS property is read independently by each directive — `lvt-fx:scroll` defaults to `100` and `lvt-scroll-away` defaults to `200` when the property is absent. Parsed as an integer; `px` suffix is accepted but optional |

The directive toggles a `visible` class on the element — your CSS controls the actual show/hide:

```css
.scroll-bottom-btn { display: none; }
.scroll-bottom-btn.visible { display: flex; }
```

Pairs naturally with `lvt-fx:scroll:on:click="bottom"` on the same element:

```html
<button lvt-fx:scroll:on:click="bottom"
        lvt-scroll-away="bottom"
        data-lvt-target="#chat-log">↓</button>
```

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

A `<form method="dialog">` inside a `<dialog>` closes the dialog immediately on submit (before the server responds). Use this only when you don't need server-side validation feedback inside the dialog.

See [Progressive Complexity Guide — Dialogs](../guides/progressive-complexity.md#5-dialogs) for the full walkthrough.

### Server-managed modals

For modals whose visibility is controlled by server state (e.g., confirmation dialogs triggered by a server action), use the `lvt/components/modal` package. See the [todos example](https://github.com/livetemplate/examples/tree/main/todos).

---

## Automatic Client-Side State Preservation

The client automatically preserves certain client-side state across server-pushed DOM updates. These behaviors require no attributes — they are built into the morphdom diffing pass.

### Checkbox and Radio Buttons

A checkbox or radio that the user changed keeps the user's choice across DOM updates, because the server does not know the choice yet.

One that the user did not change follows the server. When the server renders it ticked and did not before, for example because another tab saved, it becomes ticked on the open page. A radio group counts as one choice: once the user picks a radio, the whole group keeps that pick.

```html
<!-- User checks this box; a server-pushed update won't uncheck it -->
<label><input type="checkbox" name="select" value="item-1"> Item 1</label>
```

**Exception — `lvt-on:click` controls are server-authoritative.** A checkbox or radio with an `lvt-on:click` handler routes its own toggle to the server, which echoes back the authoritative `checked` state in its re-render. There is no pending local-only selection to protect, so the server's rendered value wins automatically — without needing `data-lvt-force-update`. This is what makes a server-driven toggle (e.g. a todo checkbox) reflect correctly.

```html
<!-- Server owns the checked state; clicking routes the toggle to the server -->
<input type="checkbox" {{if .Done}}checked{{end}} lvt-on:click="Toggle" data-id="{{.ID}}">
```

If instead you want the user's selection to win for a checkbox that *also* sends a click to the server (e.g. a click handler that only logs a side effect), use `lvt-on:change` — only `lvt-on:click` opts into server authority.

**Radio group caveat:** Browser mutual exclusion fires synchronously during the morphdom pass. If you need to force-reset a radio group from the server, make the server send the authoritative state (via `lvt-on:click` or `data-lvt-force-update`) on *all* radios in the group, not just the one being checked.

### Dialog Open State

When a `<dialog>` is opened via `showModal()`, the browser adds it to the top layer — a special rendering context above all other content. The `open` attribute alone doesn't preserve this state; morphdom's attribute sync and child reconciliation can disrupt the top-layer positioning even when `open` is retained. The client prevents this by skipping the entire dialog element and its subtree while `open` is present. The server continues sending updates while the dialog is open, but the client skips the dialog subtree during morphdom (the rest of the page still updates normally). After the dialog closes, the next server update reconciles the dialog's DOM with the current server state.

Adding `data-lvt-force-update` to the `<dialog>` overrides this skip: the client applies morphdom to the dialog's content while it remains open, allowing the server to update dialog contents in real time (e.g., live validation feedback inside a modal form).

```html
<!-- Dialog stays open across server refreshes -->
<dialog id="settings">
  <form method="POST" name="SaveSettings">
    <input name="theme">
    <button type="submit">Save</button>
  </form>
</dialog>
```

### Datalist Dropdown

Native `<datalist>` dropdowns are fragile — ANY DOM mutation on the page (not just to the datalist itself) dismisses the popup, and unlike checkbox state, dropdown-open has no DOM representation. The client defers the entire morphdom pass while `document.activeElement` is an `<input>` connected to a `<datalist>` via the `list` attribute.

```html
<input type="text" list="suggestions" name="query">
<datalist id="suggestions">
  <option value="alpha">
  <option value="beta">
</datalist>
```

When the user blurs the input, the deferred morphdom pass runs, applying all pending changes (not just to the datalist, but to the entire page). Adding `data-lvt-force-update` to the connected `<input>` overrides this deferral, allowing the morphdom pass to proceed immediately even while the datalist dropdown is open.

### Focused Input Elements

Any form element that currently has focus is skipped during morphdom updates, preserving in-progress user input. Once the element loses focus, the next server update reconciles its value with the current server state.

```html
<!-- User typing here won't be interrupted by server updates -->
<input type="text" name="search" value="{{.Query}}">
```

To override this for a specific input — e.g., when a server-controlled value must always win — add `data-lvt-force-update` to the element.

### Client-Applied Classes and Attributes (`lvt-el:`)

Classes and attributes applied by the five state-mutating [`lvt-el:` actions](#reactive-attributes) — `addClass`, `removeClass`, `toggleClass`, `setAttr`, `toggleAttr` — are **client-owned**. The client records what it applied and re-applies that record onto the incoming element before morphdom compares them, so a server re-render does not wipe it.

```html
<!-- Stays open across an unrelated server re-render -->
<div lvt-el:toggleClass:on:click="open" class="menu">…</div>
```

The rules:

- **The client overlay wins on conflict.** A `removeClass` of a class the server still emits also survives — which is what makes click-away dismissal work.
- **The server re-owns on agreement.** Once the server's own output matches what the client applied, the record self-cleans. Toggling back likewise retires the entry.
- **It is not gated on the directive still being present.** This is persistent state, not a one-shot latch — a `data-lvt-target`-ed binding lands on an element carrying no `lvt-el:*` attribute at all, and its state is still preserved.
- **Element identity is required.** The `replaceWith` / `replaceChildren` paths destroy the node, so client-owned state legitimately dies with it.

You do **not** need `lvt-ignore-attrs` here — see the note under [Manual Preservation](#manual-preservation-with-lvt-ignore) for why it never worked for this case.

**Requires `@livetemplate/client` v0.18.1 or newer.**

### Overriding with `data-lvt-force-update`

All automatic preservation behaviors can be overridden by adding `data-lvt-force-update` to the element in the server template. When present, the server's value wins over the client-side state. The client strips the attribute from the live DOM after applying the update; because it lives in the server template, the server re-sends it on every render, so it continuously forces the server value.

```html
<!-- Server always controls this checkbox -->
<input type="checkbox" name="locked" data-lvt-force-update {{if .Locked}}checked{{end}}>
```

| Preserved State | Mechanism | Override |
|-----------|-------------|---------|
| Checkbox/radio `checked` that the user changed | Property copied to virtual DOM | `data-lvt-force-update` on the input, or an `lvt-on:click` handler (auto server-authoritative) |
| Dialog `open` | morphdom update skipped while dialog is open | `data-lvt-force-update` on the dialog |
| Datalist dropdown | Entire morphdom pass deferred while datalist input focused | `data-lvt-force-update` on the connected `<input>` (overrides deferral for the entire pass) |
| Focused input elements | morphdom update skipped | `data-lvt-force-update` on the input |
| Client-applied `lvt-el:` classes/attrs | Overlay record re-applied to the incoming element before morphdom | Server re-owns automatically once its output agrees; the record self-cleans |

### Manual Preservation with `lvt-ignore`

For cases where automatic preservation doesn't cover your needs, two attributes provide explicit control:

- **`lvt-ignore`** — Skips the element and its entire subtree during morphdom diff. Use this for third-party widgets (maps, rich-text editors) whose DOM is managed by external JavaScript. Checked on the live DOM element, so it can be set from templates or client JS. Equivalent to Phoenix LiveView's `phx-update="ignore"`.

- **`lvt-ignore-attrs`** — Skips attribute diffing but still diffs children. Use this when client-set attributes (e.g., `open` on `<details>`) need to survive server updates while child content remains server-managed.

  > **Not the tool for `lvt-el:` state.** `lvt-ignore-attrs` only copies attributes the incoming element *lacks*, and any element using `toggleClass` already carries a server-emitted base `class` — so `class` was always skipped and the client's token was lost anyway. Classes and attributes applied by `lvt-el:` are preserved automatically; see [Client-Applied Classes and Attributes](#client-applied-classes-and-attributes-lvt-el).

Both can be overridden by `data-lvt-force-update` when the server needs to take control — adding it to an `lvt-ignore` element re-enables morphdom for that subtree for the current update.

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

### Confirm Delete

Use standard `onsubmit` for confirmation dialogs:

```html
<form method="POST" onsubmit="return confirm('Are you sure?')">
    <button name="delete">Delete</button>
</form>
```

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
| `lvt-data-<key>` | Pass data to action | `lvt-data-id="{{.ID}}"` |
| `lvt-value-<key>` | Pass value to action | `lvt-value-count="{{.Count}}"` |

**Note:** Both `lvt-data-*` and `lvt-value-*` attributes are accessible via `ctx.GetString()`, `ctx.GetInt()`, etc.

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

### Modifier Attributes (`lvt-mod:`)

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-key` | Filter keyboard events by key | `lvt-key="Enter"` |
| `lvt-mod:debounce` | Debounce delay in milliseconds | `lvt-mod:debounce="300"` |
| `lvt-mod:throttle` | Throttle interval in milliseconds | `lvt-mod:throttle="100"` |

### Form Attributes (`lvt-form:`, `lvt-nav:`)

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-form:action` | Explicit action routing on form | `<form lvt-form:action="checkout">` |
| `lvt-form:preserve` | Keep form values after submit | `<form lvt-form:preserve>` |
| `lvt-form:disable-with` | Button text during submit | `lvt-form:disable-with="Saving..."` |
| `lvt-form:no-intercept` | Opt-out of form interception | `<form lvt-form:no-intercept>` |
| `lvt-nav:no-intercept` | Opt-out of link interception | `<a lvt-nav:no-intercept>` |

### Directive Attributes (`lvt-fx:`)

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-fx:scroll` | Scroll behavior | `lvt-fx:scroll="bottom"` |
| `lvt-fx:highlight` | Highlight effect | `lvt-fx:highlight="flash"` |
| `lvt-fx:animate` | Entrance animation | `lvt-fx:animate="fade"` |

Directives use CSS custom properties for configuration: `--lvt-scroll-behavior`, `--lvt-scroll-threshold`, `--lvt-highlight-color`, `--lvt-highlight-duration`, `--lvt-animate-duration`. DOM event triggers resolve `data-lvt-target` to apply effects to a different element.

### Standalone Directive Attributes

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-scroll-sentinel` | Infinite-scroll trigger (IntersectionObserver sends hardcoded `load_more` action) | `<div lvt-scroll-sentinel>` |
| `lvt-scroll-away` | Show/hide based on scroll position | `lvt-scroll-away="bottom"` |

### Upload Attributes

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-upload` | File upload identifier | `lvt-upload="avatar"` |
| `lvt-upload-with` | Send this field along with an upload fired from the same form. Opt-in — unmarked fields never reach the upload endpoint. Multipart path only; see [Upload Reference](uploads.md) | `<input type="hidden" name="id" lvt-upload-with>` |

### Preservation Attributes

| Attribute | Description | Example |
|-----------|-------------|---------|
| `lvt-ignore` | Skip this element and its entire subtree during morphdom diff. Checked on the live DOM (`fromEl`), usable from both templates and client JS. Equivalent to Phoenix LiveView's `phx-update="ignore"` | `<div lvt-ignore class="map-widget">` |
| `lvt-ignore-attrs` | Skip attribute diffing but still diff children. Preserves client-set attributes (e.g. `open` on `<details>`) while keeping child content server-managed. Not needed for `lvt-el:`-applied classes/attrs, which are preserved automatically | `<details lvt-ignore-attrs>` |
| `data-lvt-force-update` | Override all preservation (automatic, `lvt-ignore`, and `lvt-ignore-attrs`); server value wins. Client strips it after processing; server re-sends it each render | `<input type="checkbox" data-lvt-force-update>` |

### Identity Attributes

| Attribute | Description | Example |
|-----------|-------------|---------|
| `data-key` | Stable element identity for the diff engine and morphdom matching. In `{{range}}` templates, controls which items are updated in-place vs. removed/inserted. On singleton elements, helps morphdom match nodes across updates. Hardcoded keys are valid for singletons; use template expressions (`{{.ID}}`) in lists | `<dialog data-key="settings-dialog">` |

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

**What is reported.** Attribute names in attribute position, reduced to the part before `:on:` — `lvt-fx:animate:on:save:pending` and `lvt-fx:animate:on:delete:pending` both report as `lvt-fx:animate`, so the census names handlers rather than growing with your action list. Case is preserved (`lvt-el:addClass`, not `lvt-el:addclass`).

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
