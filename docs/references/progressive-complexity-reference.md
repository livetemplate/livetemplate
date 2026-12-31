# Progressive Complexity Reference

Quick-reference for how standard HTML maps to LiveTemplate behavior. For the learning walkthrough, see the [Progressive Complexity Guide](../guides/progressive-complexity.md). For `lvt-*` attributes, see the [Client Attributes Reference](client-attributes.md).

---

## Form Routing

| HTML Pattern | Framework Behavior | Go Method |
|---|---|---|
| `<form method="POST">` | Auto-intercepted, routes to default action | `Submit()` |
| `<button name="save">` | Button name becomes action | `Save()` |
| `<button name="saveDraft">` | camelCase names converted to PascalCase | `SaveDraft()` |
| `<button name="delete" value="{{.ID}}">` | Value passed as data | `ctx.GetString("value")` |
| `<form name="search">` | Form name becomes action (JS client only) | `Search()` |
| `<input type="hidden" name="id" value="{{.ID}}">` | Included in form data | `ctx.GetString("id")` |
| `<button name="increment">` | Standalone button outside any form (JS client only) | `Increment()` |

## Action Resolution Order (Tier 1)

When a standard HTML form is submitted, the action is resolved in this order (first match wins):

1. Clicked button's `name` attribute
2. Form's `name` attribute
3. Default: `"submit"` → `Submit()`

For the full resolution order, see [Client Attributes Reference — Action Resolution Order](client-attributes.md#action-resolution-order).

## Live Updates (Change Convention)

| Pattern | Behavior |
|---|---|
| Controller has a method `Change()` | Each field with a `name` sends its value after a pause of 300 ms. A checkbox, a radio button and a select send it at once |
| `lvt-on:input` or `lvt-on:change` on the field | The field runs only this action, and not `Change()` |
| A password, a file, or a field with `data-lvt-redact` | The value does not go to `Change()` |
| `autocomplete` with `current-password`, `one-time-code` or a name for card data, for example `cc-number` | The value does not go to `Change()` |
| A field inside `lvt-ignore` | The value does not go to `Change()` |
| A text field with a secret that nothing marks, for example `password_text`, a card number, a PIN or a token | The value goes to `Change()`. Mark the field, as below |
| `lvt-form:no-intercept` on the form | Its fields do not go to `Change()` |
| `lvt-mod:debounce="500"` on input | Overrides default 300ms debounce |
| No `Change()` method | The fields go out only with their form |

Mark each field with a secret:

| Your action | Mark the field with |
|---|---|
| needs the value at the submit | `type="password"`, or one of the `autocomplete` names above |
| must never get the value | `data-lvt-redact`. The submit then sends a placeholder too |

## Validation Inference

HTML validation attributes are extracted by `ctx.ValidateForm()`:

| HTML Attribute | Server Validation |
|---|---|
| `required` | Field must not be empty. Only spaces are empty too |
| `type="email"` | Must be valid email format |
| `type="url"` | Must be valid URL |
| `type="number"` | Must be a number, if the field has `min` or `max` |
| `minlength="N"` | Minimum N characters |
| `maxlength="N"` | Maximum N characters |
| `min="N"` | Numeric minimum |
| `max="N"` | Numeric maximum |
| `pattern="regex"` | Must match regex |
| `formnovalidate` on a named submit button | `ctx.ValidateForm()` skips validation when that button is the submitter (all tiers; no-JS needs an empty-value button) |

## Dialog Routing

| HTML Pattern | Framework Behavior |
|---|---|
| `command="show-modal" commandfor="id"` | Opens `<dialog>` via `.showModal()` (polyfilled by client for cross-browser support) |
| `command="close" commandfor="id"` | Closes `<dialog>` via `.close()` (polyfilled by client) |
| `<form>` inside `<dialog>` | Routes action to server; dialog auto-closes on success |

> **Browser support:** The [Invoker Commands API](https://developer.mozilla.org/en-US/docs/Web/HTML/Reference/Attributes/command) (`command`/`commandfor`) is natively supported in Chrome 135+. The LiveTemplate client includes a lightweight polyfill for Firefox and Safari, using feature detection (`commandForElement`) to become a no-op when native support lands.

## Navigation Interception

All `<a href>` links inside the LiveTemplate wrapper are auto-intercepted for SPA navigation.

| Pattern | Intercepted? |
|---|---|
| `<a href="/path">` | Yes — fetched via `fetch()`, DOM patched, `pushState` updated |
| `<a href="/path" download>` | No — `download` attribute skips interception |
| `<a href="https://external.com">` | No — different origin skips interception |
| `<a href="/path" lvt-nav:no-intercept>` | No — explicit opt-out for links (`lvt-form:no-intercept` for forms) |

## Loading States (Automatic)

During form submission, the framework automatically manages loading indicators:

| HTML Pattern | Automatic Behavior |
|---|---|
| `<form>` during submit | `aria-busy="true"` set on form |
| `<fieldset>` inside submitting form | `disabled` attribute set |
| Server responds | Both `aria-busy` and `disabled` cleared |

## Transport Compatibility

| Feature | No JS | JS + HTTP | JS + WebSocket |
|---|---|---|---|
| Form submit | POST + page reload | `fetch()` + DOM patch | WS message + DOM patch |
| `button name` routing | Native POST | Client extracts | Client extracts |
| Standalone button (no form) | N/A (use form) | Client detects | Client detects |
| `form name` routing | N/A (use button name) | Client reads `form.name` | Client reads `form.name` |
| Hidden inputs | Native POST | In FormData | In FormData |
| `Change()` auto-binding | N/A | Works | Works |
| `lvt-*` attributes | N/A | Works | Works |
| Server push (broadcast) | N/A | N/A | Works |

> **Security note:** When using no-JS POST mode, implement CSRF protection (e.g., [`gorilla/csrf`](https://github.com/gorilla/csrf) or equivalent CSRF middleware). The JS transport modes send the `Origin` header that the server validates on WebSocket upgrade and fetch; plain HTML form POST does not carry the same protection.

## Tier 2: `lvt-*` Attributes

For behaviors that standard HTML cannot express — timing control, reactive DOM, keyboard shortcuts, scroll management — use `lvt-*` attributes. The attribute prefixes are:

| Prefix | Purpose | Example |
|---|---|---|
| `lvt-on:` | Event bindings | `lvt-on:click="save"`, `lvt-on:window:keydown="close"` |
| `lvt-el:` | Reactive DOM manipulation | `lvt-el:addClass:on:pending="loading"` |
| `lvt-fx:` | Visual directives | `lvt-fx:scroll="bottom"`, `lvt-fx:highlight="flash"` |
| `lvt-mod:` | Event modifiers | `lvt-mod:debounce="300"`, `lvt-mod:throttle="100"` |
| `lvt-form:` | Form behavior | `lvt-form:preserve`, `lvt-form:disable-with="Saving..."` |

Some `lvt-*` attributes are standalone (not prefixed):

| Attribute | Purpose | Example |
|---|---|---|
| `lvt-scroll-sentinel` | Infinite scroll trigger | `<div lvt-scroll-sentinel data-key="sentinel">Loading…</div>` |

See the [Client Attributes Reference](client-attributes.md) for the complete listing.

### Recipe: Chat with Infinite Scroll

Compose multiple `lvt-*` attributes for a chat UI with upward infinite scroll and auto-scroll on new messages — all without custom JavaScript:

```html
<div class="chat-scroll-wrap">
  <!-- threshold 80: scroll more eagerly than the default 100 -->
  <div class="chat-log" id="chat-log" lvt-fx:scroll="bottom-sticky"
       style="--lvt-scroll-threshold: 80" data-key="chat-{{.SessionID}}">
    {{if .HasMore}}
    <div lvt-scroll-sentinel data-key="sentinel">
      <small aria-busy="true">Loading older messages…</small>
    </div>
    {{end}}
    {{range .Messages}}
    <div class="chat-row {{.Role}}" data-key="{{.Key}}">
      <div class="chat-bubble">{{.Text}}</div>
    </div>
    {{end}}
  </div>
</div>
```

How the attributes compose:

| Attribute | Role |
|-----------|------|
| `lvt-fx:scroll="bottom-sticky"` | Auto-scrolls on new messages if user is near bottom; scrolls to bottom on first load |
| `lvt-scroll-sentinel` | IntersectionObserver triggers `LoadMore()` when sentinel enters viewport |
| `data-key` on rows | Differential DOM updates — only new/changed rows are sent over the wire |
| `data-key` on chat-log | Session switches replace the element, resetting the sticky scroll marker |

Backend: `LoadMore()` increments a page counter; the handler returns the most recent `page × N` messages from the full log (growing the visible window upward). `lvt-scroll-sentinel` is conditionally rendered with `{{if .HasMore}}` to stop loading when all messages are shown.
