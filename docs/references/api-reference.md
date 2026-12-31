# Go Library API Reference

> **Scope:** This reference documents the **`livetemplate` Go library** (`github.com/livetemplate/livetemplate`). For the CLI tool, see the [lvt repository](https://github.com/livetemplate/lvt).

## Quick Start

```go
package main

import (
    "log"
    "net/http"

    "github.com/livetemplate/livetemplate"
)

type AppController struct {
    // Dependencies (singleton, never cloned)
}

type AppState struct {
    Count int
}

func (c *AppController) Increment(state AppState, ctx *livetemplate.Context) (AppState, error) {
    state.Count++
    return state, nil
}

func main() {
    tmpl, err := livetemplate.New("app",
        livetemplate.WithParseText(`<h1>Count: {{.Count}}</h1><button name="increment">+</button>`))
    if err != nil {
        log.Fatal(err)
    }

    handler := tmpl.Handle(&AppController{}, livetemplate.AsState(&AppState{}))
    http.Handle("/", handler)
    log.Fatal(http.ListenAndServe(":8080", nil))
}
```

---

## Template

A `Template` is the compiled files of a page. `New` makes it, and nothing changes it after that.

### Creating Templates

```go
func New(name string, opts ...Option) (*Template, error)
```

`New` finds the template files in the directory of the caller, or takes the page from one of the options `WithParseFiles`, `WithParseFS` and `WithParseText`. It compiles the page one time. If a template has an error, `New` returns it with the file and the line.

```go
tmpl, err := livetemplate.New("todos",
    livetemplate.WithDevMode(true),
    livetemplate.WithSessionStore(redisStore),
)
```

```go
//go:embed templates
var files embed.FS

tmpl, err := livetemplate.New("shop",
    livetemplate.WithParseFS(files, "templates/shop.tmpl", "templates/row.tmpl"),
    livetemplate.WithFuncs(template.FuncMap{"money": money}))
```

With more than one file, the first file is the page, and the others give `{{define}}` blocks that it can call. If one of these files has `{{define}}` blocks and more than one has text outside them, the page is the last file with such text. The files of a component library do not count.

A function of `WithFuncs` replaces one with the same name that comes with the framework, for example `lvtClientScriptURL`, or with a component.

### Mounting

```go
func (t *Template) Handle(controller interface{}, state State, opts ...HandleOption) LiveHandler
```

Creates an HTTP/WebSocket handler from a controller and initial state. The controller is a singleton holding dependencies; state is cloned per session. `Handle` panics if the page reads a name that the type of the state does not have, because an update cannot show it.

```go
handler := tmpl.Handle(&TodoController{DB: db}, livetemplate.AsState(&TodoState{}))
```

**HandleOption:**

| Option | Description |
|--------|-------------|
| `WithEphemeralSweepTTL(ttl time.Duration)` | How long the server keeps the copy of an idle page without a WebSocket (default 30m). Without the copy, the next answer has the full page. For a state with `lvt:"persist"` fields, the copy goes with the session in the `SessionStore` |

> The session store is set at construction via `WithSessionStore` (a `New` option), not per-handler.

### A connection of your own

```go
func (t *Template) NewPage() *Page
func (p *Page) Update(w io.Writer, state any, messages ...map[string]string) error
```

An app that does not use `Handle` makes one `Page` for each open page of a browser. The first message of `Update` has the full page, and each later one has only the changes. It is the message that `Handle` sends for a push: an object with `tree`, and `title` when the title of the page changed. The client reads it as it is.

```go
page := tmpl.NewPage()
if err := page.Update(conn, state); err != nil {
    return err // the browser missed a message: make a new Page
}
```

---

## Validate

```go
func Validate(templateText string, opts ...ValidateOption) ([]Diagnostic, error)
```

Compiles `templateText` as `New` does, with the functions of the framework and the options that you give, and returns the problems. An empty slice means that `New` accepts the template.

Use `Validate` in a tool that edits or stores templates, so that it can refuse a bad one and show the line. `New` returns the same errors, but as a Go error and not as data.

```go
type Diagnostic struct {
    Line     int      // 1-based line in the supplied text; 0 if the parser reported none
    Severity Severity // SeverityError today; SeverityWarning is reserved
    Message  string
}
```

| Severity | Meaning |
|---|---|
| `SeverityError` | A problem that prevents the template from being served: `New` returns an error for it. |
| `SeverityWarning` | Reserved for problems that degrade a template rather than break it — the home for the data-dependent checks a future sample-data mode would surface. Not emitted today. |

**Diagnostics are not errors.** The returned `error` is reserved for infrastructure failures — a component set that itself fails to parse, or an internal fault. A template that does not parse is *always* reported as a `Diagnostic`, never as an `error`. This mirrors the shape of a linter: problems in the input are data, not errors.

```go
diags, err := livetemplate.Validate(text)
if err != nil {
    return fmt.Errorf("validation could not run: %w", err) // infrastructure fault
}
for _, d := range diags {
    fmt.Printf("%s:%d: %s: %s\n", path, d.Line, d.Severity, d.Message)
}
if len(diags) > 0 {
    return errors.New("template rejected")
}
```

**What it checks:** the syntax and composition layer — unclosed or malformed actions (`{{range}}`, `{{if}}`, `{{with}}`), unknown functions (checked against the framework's own builtins, which a downstream caller cannot enumerate, so this check cannot be reproduced outside the module), and unresolved component or composition templates.

**What it does not check:** data-dependent problems that only surface when the template is executed against a value. Those are out of scope until a sample-data mode is added.

**At most one diagnostic per call today.** The underlying parser stops at the first error rather than recovering, so the slice has length 0 or 1. The slice shape anticipates the multi-error reporting a recovering pass could add.

### Validating templates that use functions or components

Give `Validate` the same functions and component sets as `New`. Without them, it reports each one that the template uses as an error. `ValidateOption` is the type `Option`, and `WithValidateComponents` is a second name of `WithComponentTemplates`.

```go
diags, err := livetemplate.Validate(text,
    livetemplate.WithComponentTemplates(uiKit),
    livetemplate.WithFuncs(template.FuncMap{"money": money}),
)
```

Each call re-parses the supplied component sets from their `fs.FS`. That suits pre-serve and dev-time validation rather than per-keystroke use against a large component library.

---

## Controller+State Pattern

For patterns, examples, and usage guide, see [Controller+State Pattern](controller-pattern.md).

### State Interface

```go
type State interface {
    encoding.BinaryMarshaler
    encoding.BinaryUnmarshaler
    Inner() any
}
```

State represents serializable session data. Use `AsState[T]()` instead of implementing directly.

### AsState

```go
func AsState[T any](s *T) State
```

Wraps a plain struct pointer to satisfy the `State` interface using JSON serialization.

### Lifecycle Methods

Controllers may implement these optional lifecycle methods:

```go
// Called on every HTTP request (GET and POST) and every WebSocket connect (new and reconnect)
func (c *Controller) Mount(state S, ctx *livetemplate.Context) (S, error)

// Called on each WebSocket connect (including reconnects)
func (c *Controller) OnConnect(state S, ctx *livetemplate.Context) (S, error)

// Called when a WebSocket disconnects
func (c *Controller) OnDisconnect()
```

### Action Methods

Action methods handle user interactions. They receive the current state and return the modified state:

```go
func (c *Controller) ActionName(state S, ctx *livetemplate.Context) (S, error)
```

Action dispatch is automatic: `<button name="addItem">` dispatches to `AddItem()`.

### Struct Tags

| Tag | Description |
|-----|-------------|
| `lvt:"persist"` | Field is persisted to SessionStore, survives page refresh. Fields without this tag are ephemeral. |
| `lvt:"persist,sync"` | The same, and the field [follows the session's other open tabs](session.md#sync-fields-follow-the-sessions-other-tabs). |

### Testing

```go
func AssertPureState[T any](t *testing.T)
```

Validates that a state type contains only serializable data (no `*sql.DB`, `*slog.Logger`, etc.).

---

## Context

`Context` is the unified context for all lifecycle and action methods. It embeds `context.Context`.

### Constructor

```go
func NewContext(ctx context.Context, action string, data map[string]interface{}) *Context
```

Primarily useful in tests. In production, Context is created internally and passed to controller methods.

### Action and Identity

| Method | Signature | Description |
|--------|-----------|-------------|
| `Action` | `() string` | Returns the action name that triggered this context |
| `UserID` | `() string` | Returns the authenticated user's ID |
| `Session` | `() Session` | Returns the Session for server-initiated actions |
| `EndSession` | `() error` | Ends the session of this browser, for a sign-out: removes the `lvt:"persist"` fields of all paths, and the other tabs load again. Works in an action and in `Mount`. See [The end of a session](session.md#the-end-of-a-session) |
| `IsHTTP` | `() bool` | Whether ctx can write the HTTP response: in an HTTP post action, and in Mount on a page load. If the page has no WebSocket, also in the result of an `Async` of this action |
| `Request` | `() *http.Request` | The HTTP request of an action that arrived as an HTTP post, or of a page load in Mount. `nil` in any other Mount and over the WebSocket |
| `ConnectRequest` | `() *http.Request` | The request that opened the page: the page GET, the HTTP post, or the WebSocket upgrade for Mount on connect, actions, remounts and peer actions on that connection. Read-only, with an empty body and no form values (use `ctx.GetString`); over the WebSocket its cookies are as of connect time |
| `SelfTopic` | `() string` | Returns the reserved-namespace topic (`lvt:session:<groupID>`) that identifies this session's own connections. ACL-exempt — always subscribable. |
| `Subscribe` | `(topic string) error` | Subscribes the calling connection to a topic. `SelfTopic()` bypasses the ACL; developer topics run `WithTopicACL`. Returns `*TopicForbiddenError` when the ACL denies. If `Mount` returns this error over HTTP, the status is 403. An error of the ACL function itself gives 500. |
| `Unsubscribe` | `(topic string) error` | Removes the calling connection's subscription. |
| `Publish` | `(topic, action string, data map[string]interface{})` | Queues a named action dispatch to every connection subscribed to the topic. Fan-out is opt-in — only Subscribers receive it. Deferred until the current action completes successfully. |

### Data Extraction

| Method | Signature | Description |
|--------|-----------|-------------|
| `GetString` | `(key string) string` | Get a string value from action data |
| `GetInt` | `(key string) int` | Get an integer value |
| `GetFloat` | `(key string) float64` | Get a float value |
| `GetBool` | `(key string) bool` | Get a boolean value — this is the accessor for checkbox state (see below) |
| `Has` | `(key string) bool` | Check if a key exists in action data |
| `Get` | `(key string) interface{}` | Get a raw value |
| `Bind` | `(v interface{}) error` | Unmarshal action data into a struct, converting each scalar to its field's type: `"9.50"` into a `float64`, `90210` into a `string` |
| `BindAndValidate` | `(v interface{}, validate *validator.Validate) error` | Bind and validate in one step |

**Reading a checkbox.** Use `GetBool` or `Bind`, not `GetString` or `Get`:

```go
enabled := ctx.GetBool("notifications")
```

The handler gets a different type from each way of sending the form. The client sends a bool. A form without JavaScript sends the `value` attribute as a text, or `on` if there is none. For a box without a tick, it sends nothing. `GetBool` and `Bind` read all of these.

A text is false if it is empty, `false`, `0`, `off` or `no`, in any case and with spaces around it. Each other text is true, for example `gold` or `2`. So do not give a checkbox the value `0` if you read it as a bool.

**Reading several checkboxes.** Use a list in `Bind`:

```html
<input type="checkbox" name="tags" value="red">
<input type="checkbox" name="tags" value="blue">
```

```go
var input struct {
    Tags []string `json:"tags"`
}
err := ctx.Bind(&input) // one tick gives a list of one
```

Without a tick, the list is empty, and it can be `nil`. Check it with `len`.

`Bind` reads `false` as a checkbox without a tick. So `false` gives an empty text, 0, an empty list or a nil pointer. A `*bool` points to false.

A checkbox can also have the id of a row as its value. If the Go type of the id has `UnmarshalText`, such as most types for a UUID, a box without a tick leaves the field as it is. A pointer to such a type is nil.

### HTTP Operations

`Redirect` and `RedirectExternal` work in every method, with and without a WebSocket. The other methods work in an action that arrived as an HTTP post and in `Mount` on a page load (`ctx.IsInitialMount()`). Elsewhere, as on the WebSocket, they return `ErrNoHTTPContext`.

| Method | Signature | Description |
|--------|-----------|-------------|
| `SetCookie` | `(cookie *http.Cookie) error` | Set an HTTP cookie |
| `DeleteCookie` | `(name string) error` | Delete an HTTP cookie |
| `GetCookie` | `(name string) (*http.Cookie, error)` | Get an HTTP cookie |
| `Redirect` | `(url string, code int) error` | Open a different page of the app. `code` is a 3xx status. See [Open a Different Page](#open-a-different-page) |
| `RedirectExternal` | `(url string) error` | Open a page of a different site |
| `Request` | `() *http.Request` | The request of an HTTP POST action, with its body consumed, or of a page load in `Mount`; nil on a WebSocket action and in any other `Mount` |

### Open a Different Page

```go
func (c *ProductController) Delete(state ProductState, ctx *livetemplate.Context) (ProductState, error) {
    if err := c.DB.Delete(ctx.GetString("id")); err != nil {
        return state, err
    }
    ctx.SetFlash("success", "Deleted")
    return state, ctx.Redirect("/products", http.StatusSeeOther)
}
```

The browser opens the page after the method ends, and the page shows the flash. The method can set the flash and a cookie before or after the call. If it calls `Redirect` two times, the last call wins.

| Where the method calls it | What happens |
|---|---|
| An action, a link, the end of an upload, the result of an `Async` | The page opens, also if the method returns an error |
| A push, an event of a `Stream`, `Mount` after a `Remount` or a tab sync | The page opens. If the method returns an error, no page opens |
| `Mount` on a page load, `Mount` or `OnConnect` on a new connection | The page of this `Mount` never shows. With JavaScript, Back does not open it again |
| `Mount` before an action over HTTP | `Redirect` returns `ErrNoHTTPContext`. If `Mount` returns this error, the action does not run, and the page opens. If not, the action runs |
| `WithActionGuard` | The page opens. To stop the action, the guard must also return an error |
| `OnUpload` | The page opens after the action, if the action opens no other page |

`code` counts only for a page load and for a form without JavaScript. The state that the method returns is saved, but not after an error. An `Async` or a `Stream` of the method does not start, because no page is there to show the result.

If the address has the path of the same page, a page with a WebSocket stays open. Core runs `Mount` as for a new page load, and the browser shows the new data and the new address, for example `/notes?sort=name#note-7`. The scripts of the page do not run again. The browser loads the page if a cookie or the user changes, if `Mount` returns an error, after `EndSession`, and if the controller has `OnConnect`.

The address must be on the same site. `Redirect` returns `ErrInvalidRedirectURL` for any other address, so an app can take it from a form. See [Redirect Operations](authentication.md#redirect-operations).

To open a different site, for example to pay, call `RedirectExternal`:

```go
return state, ctx.RedirectExternal(checkout.URL)
```

It takes only `http` and `https`, and the flash does not go along. Never give it an address from a form or from a link without a check. Otherwise a link to your app can open any site.

### Send an Event to a Script

`Push` sends an event with data to one element of the page, one time. Use it for data that a script needs and the page does not show, such as new points for a chart:

```go
func (c *SalesController) Refresh(state SalesState, ctx *livetemplate.Context) (SalesState, error) {
    ctx.Push("sales", "points", c.DB.NewPoints())
    return state, nil
}
```

```html
<canvas id="sales"></canvas>
<script>
  document.getElementById("sales").addEventListener("points", (e) => addPoints(e.detail));
</script>
```

An event needs no script. `<p id="sales" lvt-el:addClass:on:points="hot">` adds a class when it arrives.

- **Where it works:** in an action, the end of an upload, an action of `Publish` or `TriggerAction`, and the result of an `Async` or a `Stream`. In `Mount`, `OnConnect` and `OnUpload`, the log has a warning and no event goes out.
- **Who gets it:** only the tab whose method ran. For other tabs, call `Publish`, and each tab runs its own method.
- **When:** in the update of the method, after the page changed. So the element can be new in this update. An action that returns an error sends its events too. Beside a redirect to a different page, the log has a warning and no event goes out.
- **One time:** core keeps no event. If the connection breaks, the event is lost. Data that the page needs after a reload belongs in the state.
- **The name:** use small letters, without a colon or a space, and no name of a browser event such as `click`.
- **The data:** core makes JSON of it in the call. If this fails, the log has an error and no event goes out.

### Upload Access

| Method | Signature | Description |
|--------|-----------|-------------|
| `HasUploads` | `(name string) bool` | Check if uploads exist for a field |
| `GetCompletedUploads` | `(name string) []*UploadEntry` | Get completed upload entries |

### Flash Messages

```go
func (c *Context) SetFlash(key, message string, opts ...FlashOption)
func (c *Context) ClearFlash(key string)
func FlashExpiry(d time.Duration) FlashOption
func SetFlashCookie(w http.ResponseWriter, messages map[string]string)
```

Manages flash messages available in templates via `.lvt.Flash(key)`. Common keys: `"success"`, `"error"`, `"info"`, `"warning"`.

Flash **persists until explicitly cleared** with `ClearFlash` (or until `FlashExpiry` elapses). Background updates such as `TriggerAction` or scan-loop refreshes do not touch flash. See [Flash Message Lifecycle](error-handling.md#flash-message-lifecycle) for the full lifecycle, multi-tab behavior, and v0.8 → v0.9 migration guidance.

A plain `http.Handler` that redirects to a page has no `Context`. It calls `SetFlashCookie` before the redirect, and the page shows the messages on its next load. A sign-in with another site uses this: its return route is a plain handler.

### Resetting a Field

`ResetField` makes a field in the browser show the value of the server again, also if this value did not change:

```go
func (c *Context) ResetField(names ...string)
```

A name is the `name` of a field or the `id` of an element. A `<details>`, a dialog or a popover gets the open state of the template. See [Clearing What the User Typed](controller-pattern.md#clearing-what-the-user-typed) for an example and the rules.

| Where you call it | What happens |
|-------------------|--------------|
| An action | The reply has the names, also if the action returns an error |
| An action from `Publish` or `TriggerAction` | The update of each tab that runs the action has the names. If the action returns an error, no update goes out |
| `apply` of [`Async`](#async) or `Stream` | The update after `apply` has the names. Call it on the `ctx` of the method that started the work |
| `Mount` and `OnConnect` | Nothing, and the log has a warning |
| An HTTP post without JavaScript | Nothing, because the browser loads the page again |

If the template returns an error, the names are lost.

### Context Builders

| Method | Signature | Description |
|--------|-----------|-------------|
| `WithUserID` | `(userID string) *Context` | Returns new Context with user ID |
| `WithSession` | `(session Session) *Context` | Returns new Context with session |
| `WithHTTP` | `(w http.ResponseWriter, r *http.Request) *Context` | Returns new Context with HTTP |
| `WithAction` | `(action string) *Context` | Returns new Context with action name |
| `WithData` | `(data map[string]interface{}) *Context` | Returns new Context with data |
| `WithUploads` | `(uploads UploadAccessor) *Context` | Returns new Context with uploads |
| `WithFlashSetter` | `(setter FlashSetter) *Context` | Returns new Context with flash setter |

---

## Session

```go
type Session interface {
    TriggerAction(action string, data map[string]interface{}) error
}
```

Enables server-initiated actions for every connection in the current
session group. Use cases: timers, background job notifications,
webhook-triggered updates.

**Scope** — `Session.TriggerAction` targets a session group (groupID),
not a user identity (userID). For the typical anonymous flow where each
browser session maps to one group via cookie, this is equivalent to
"all tabs of this browser". For authenticated flows the mapping depends
on how the `Authenticator` assigns groupIDs:

- If `GetSessionGroup` returns a stable groupID keyed on userID, all of
  a user's devices share one group and `TriggerAction` fans out to all
  of them.
- If `GetSessionGroup` returns a per-session groupID, each device has
  its own group and `TriggerAction` only fans out within a single
  device's tabs.

Accessed via `ctx.Session()` inside your controller's `OnConnect(state, ctx)`
lifecycle method (or any action method). The returned `Session` handle
can be captured and used from background goroutines. See
[Server Actions](server-actions.md) for examples.

---

## Async

```go
func Async[S any, R any](
    ctx *Context,
    work  func(context.Context) (R, error),
    apply func(s S, result R, err error) (S, error),
)
```

Runs `work` off the connection event loop, then re-enters the loop to apply
its result to the **current** session state and re-render the originating
connection. Reduces the [manual two-action loading pattern](../guides/progressive-complexity.md#73-server-owned-loading-tier-1)
from ~15 lines / 2 methods to ~7 lines / 1 method.

- **`work`** runs in a supervised goroutine. It receives a `context.Context`
  tied to the connection's lifetime (cancelled on disconnect). It must not
  touch session state — only its own inputs.
- **`apply`** runs **on the event loop** against the latest state at
  completion time, not a snapshot from when `work` started. Any state
  changes from other actions during the async window are visible. Mutate
  only the fields you own.
- If the connection closes before `work` completes, the goroutine is
  cancelled and `apply` never runs.
- Render scope is **per-connection** — only the connection that called
  `Async` gets the completion render. For group-wide fan-out, capture
  `session := ctx.Session()` before defining `apply`, then call
  `session.TriggerAction()` from within the `apply` closure.
- **`apply` receives only `(state, result, err)`** — there is no `*Context`,
  so over a WebSocket the completion render cannot set a flash, write a cookie, or navigate.
  Only [`ResetField`](#resetting-a-field) works there, on the `ctx` of the action.
  Anything else that needs `ctx` on the *second* render has to arrive as a real
  action: keep the manual two-action pattern, or capture the session and
  `TriggerAction` from inside `apply`. State changes are unaffected — those
  are what `apply` returns.

**Example:**

```go
func (c *Controller) Greet(state State, ctx *livetemplate.Context) (State, error) {
    state.Loading = true
    name := strings.TrimSpace(ctx.GetString("name"))
    livetemplate.Async(ctx,
        func(ctx context.Context) (string, error) {
            time.Sleep(700 * time.Millisecond) // simulate slow work
            return name, nil
        },
        func(s State, name string, err error) (State, error) {
            s.Name = name
            s.Loading = false
            return s, nil
        },
    )
    return state, nil // render #1: Loading=true (spinner on)
    // render #2 happens automatically when work completes: Loading=false
}
```

**Where it works:** in an action, in the method for the end of an upload
(`UploadPhotoComplete`), in [`Mount`](#async-in-mount) and in `OnConnect`. In `OnUpload`,
in an action of the server or of another tab, and in the result of another `Async`, core
writes a warning to the log and does not start the work. If the method returns an error,
the work does not start either.

**Without a WebSocket**, the answer to the action brings the result:

- The request does the work after the method, and then runs `apply`. So the user sees no
  "Loading" of the server. The button of the form shows that the action runs, as for each
  action.
- `apply` gets the state that the method returned. It can also call `ctx.Redirect`,
  `ctx.SetCookie` and `ctx.SetFlash` with the `ctx` of the action.
- If the method already called `ctx.Redirect`, the work does not start, and the log has a
  warning.
- The `WriteTimeout` of the server does not count while the work runs. If your middleware
  wraps the `http.ResponseWriter`, give the wrapper the method
  `Unwrap() http.ResponseWriter`. Without it, the page loses the result of longer work, and the
  log has a warning. `http.TimeoutHandler` has no such method.
- The work ends if no browser waits for the answer for 5 seconds. It also ends with the
  session, and at `Shutdown`. At `Shutdown`, `apply` gets the error of the work.

**`{{.lvt.Pending}}`:** A template variable that is `true` while at least one
`Async` of this page runs. Another action, a push or a second `Async` does not
end it early. It becomes `false` with the last result, also if the work or
`apply` returns an error or panics. If different parts of the page wait for
different work, use a field of your own for each one:

```html
<button name="greet" {{if .lvt.Pending}}disabled{{end}}>
    {{if .lvt.Pending}}Loading...{{else}}Greet{{end}}
</button>
```

See [Loading States §7.3](../guides/progressive-complexity.md#73-server-owned-loading-tier-1)
for the full comparison of loading approaches.

### Async in Mount

A page can load slow data after it opens. The browser shows the page at once, and the
result comes as an update:

```go
func (c *ReportController) Mount(state ReportState, ctx *livetemplate.Context) (ReportState, error) {
    // Mount also runs again after an action of this page. So take the month from the address
    // only if the address changed. A month that an action picked then stays.
    if asked := ctx.GetString("month"); asked != state.Address {
        state.Address, state.Month = asked, asked
    }
    // Never show the report of one month under a different one.
    if state.Loaded != state.Month {
        state.Report = Report{}
    }
    month := state.Month
    livetemplate.Async(ctx,
        func(ctx context.Context) (Report, error) { return c.DB.Report(ctx, month) },
        func(s ReportState, report Report, err error) (ReportState, error) {
            if err == nil {
                s.Report, s.Loaded = report, month
            }
            return s, err
        },
    )
    return state, nil
}
```

```html
{{if .lvt.Pending}}<p>Loading</p>{{else}}{{template "report" .Report}}{{end}}
```

`Mount` runs for the page load and again for the connection. The work runs one time, because
the page load of a browser does not start it. Apart from the limits at the end of this part, a page
with `Async` in `Mount` is never worse than the same page with the slow call directly in `Mount`.
A browser with a connection shows the page first, and gets the data later. In each other request,
the work is a part of `Mount`:

| Who asks | What it gets |
|---|---|
| A browser, on `https` or on `localhost` | The page with "Loading". The connection starts the work. If the app has no WebSocket, the JSON request of the client runs the work and brings the result |
| A browser without JavaScript | The page with "Loading", which loads itself again. This second page has the result. A frame can forbid the reload, so the page has a link too |
| A robot, `curl`, or a browser on plain `http` | The page with the result. In a browser, the connection then runs `Mount` and the work again. The page keeps its data until then |
| A browser that loads the same address again from a link or a form of the page itself | The same as a browser on plain `http` |
| An action over HTTP | `Mount` runs with its work, and then the action. So the action has the data |

In a request where the work is a part of `Mount`, several `Async` run at the same time. An error of
`apply` is an error of `Mount`. So the status is 500, or 404 for `ErrNotFound` on a page load. The
work gets the `context.Context` of the request.

**No guard is necessary.** `Mount` runs again after a link, a `Remount`, a tab sync and a
[`Changed`](controller-pattern.md#run-mount-again-when-data-changes). Call
`Async` each time that the page needs the data. On a connection, the last `Mount` decides:

- After a break, the work is a part of `Mount`, as in a request without a connection. So
  "Loading" does not come over the data of the page.
- After a link, the work of the page before ends, and `.lvt.Pending` is true until the new result.
- After a `Remount`, a tab sync or a `Changed`, the page keeps its old data until the new result comes.
  `.lvt.Pending` stays false.
- If `Mount` leaves the state as it was, the work goes on, and its result shows. The newest work
  starts after it. So the page also gets results if such `Remount`s come faster than the work ends.
- If `Mount` returns an error of your own, its older work goes on, and its result shows. A
  sign-out with `ctx.EndSession()` ends the work, and so does a `Mount` that does not call `Async`.
- `ErrNotFound` and a refused topic
  [load the page again](controller-pattern.md#run-mount-again-when-data-changes). So if a user loses
  a right, return one of them, sign out, or do not call `Async`.

**A result shows only if the state is the one from which the work started.** While the work runs,
an action, a push or an upload makes it too old. So does a result of a different `Async`, an event
of a `Stream`, and a `Mount` that changes the state. Core then drops all results of this work. It runs
`Mount` one more time with the work inside, as without `Async`. Clicks wait during this second run,
so the data comes after at most two runs.

- A method counts also if it changes nothing, because core cannot see a change inside a map or a
  slice.
- So `Mount` runs again after an action. It must load for the values in the state, and it must not
  put back an older value from the address. The example above does this.
- A `Mount` that changes the state does the work itself, so `Mount` does not run one more time.

**To load the data only one time,** call `Async` only if `state.Loaded != month`. `apply` sets
`Loaded` together with the data. Do not set it in `Mount` itself. A `Remount` during the work then
does not call `Async`, so the work ends, and the page never gets its result.

**To show a failure with "Try again",** keep it in a field and return `nil`. If `apply` returns the
error, a robot and a browser without JavaScript get the status 500, as from a slow call directly in
`Mount`:

```go
func(s ReportState, report Report, err error) (ReportState, error) {
    s.Report, s.Failed = report, err != nil
    return s, nil
}
```

```html
{{else if .Failed}}
<p role="alert">The report did not load.</p>
<a href="?month={{.Month}}&amp;try={{.NextTry}}">Try again</a>
```

`Mount` puts the value `try` of the address into the state, and `NextTry` is one more. A link runs
`Mount` again, so no second method loads the report. The number makes the address new, because the
client does nothing after a click on a link to the address that it shows.

**Code and users can be faster than the data.** While `.lvt.Pending` is true, hide or disable each
button and form that needs the data. `OnConnect` and an action cannot expect it. If `Mount` calls
`Async` two times, do not let one `apply` read what the other one sets.

**Put a one-time effect into an action.** `Mount` can run more than one time for one visit. So do
not use up a one-time link there, and do not count a visit there. A flash of a page with "Loading"
can also show on the next page, until the connection of the first page comes. On a connection, a
`ctx.Publish` in `apply` of this work is dropped, and the log has a line.

`OnConnect` runs one time for a connection. So its work goes on when `Mount` runs again, as the
work of an action does. It also runs if the topic check refuses `Mount`, so check the right there too. On a page load, `OnConnect` does not run, so no request waits for its work.

**A slow page has limits:**

- Decide in `Mount` itself about the status 404, a redirect, a cookie and the title. The page with
  "Loading" is already out when the result comes.
- Use the `context.Context` of `work` for each call, and give the call a time limit. Core
  stops the work when the browser leaves, but it sets no limit of its own. Work that never ends
  also keeps the next work from its start.
- If the connection breaks, the new connection runs `Mount` and the work again, and the page keeps
  its data until then. If the page says "Loading" and the work needs more time than a connection
  lives, "Loading" stays. Load such data outside of the page, and let `Mount` read what is ready.
- If `Mount` changes the state each time, each `Remount` during the work does the work inside
  `Mount`, and clicks wait as without `Async`. Do not put a counter or the time into the state.
- Core compares the state before and after `Mount`. It does not see a change inside the same map or
  slice, so put a new one into the state.
- A tab with work that runs again holds its clicks. A tab sync keeps the last write, so such a
  click can overwrite a click in a different tab. A slow call directly in `Mount` does the same.
- If the second run fails, "Loading" ends, the page shows the error, and it keeps its old data.
  The next `Mount` loads again.
- If `Mount` has an error only on the connection, a page with "Loading" stays as it is. A page with
  the slow call directly in `Mount` keeps its data then, but its clicks do not work either.
- Do not call `Async` only if `ctx.IsInitialMount()` is true. A browser never runs this work.
- The page needs the client script. Without it, a browser with JavaScript stays at "Loading".
- If `apply` returns an error on a connection, the page shows it, as after an action.
- On a connection, the result is saved, but a change of a `lvt:"persist,sync"` field does not go to
  the other tabs. They run `Mount` and load it themselves.

Core knows a browser by the request header `Sec-Fetch-Dest`. A page load that comes from the same
address runs the work, because something on the way can remove `lvt-wait=1` from the address of the
second page. So the answer with "Loading" has `Vary: Sec-Fetch-Dest, Referer, X-Lvt-Page`. A cache
that ignores `Vary` can give a robot the page with "Loading".

---

## LiveHandler

```go
type LiveHandler interface {
    http.Handler
    Shutdown(ctx context.Context) error
    MetricsHandler() http.Handler
    Publish(topic, action string, data map[string]interface{}) error
    Func() http.HandlerFunc
}
```

Returned by `Template.Handle()`. Serves both HTTP and WebSocket requests.

| Method | Description |
|--------|-------------|
| `ServeHTTP` | Handles HTTP requests and WebSocket upgrades |
| `Shutdown` | Closes the open pages and waits for actions that run. With a PubSub broadcaster, it closes 100 or more in groups. Call it before `Shutdown` of the `http.Server` ([details](CONFIGURATION.md#graceful-shutdown)) |
| `MetricsHandler` | Returns Prometheus metrics endpoint handler |
| `Publish` | Fans a topic action out to subscribers from outside an action handler ([PubSub](pubsub.md)) |
| `Func` | Returns `ServeHTTP` as an `http.HandlerFunc` |

### Standard library integration

A `LiveHandler` is an ordinary `net/http` handler — one `ServeHTTP` serves the
initial GET render, form-action POSTs, and the WebSocket upgrade. It composes
with `net/http` routing directly, and `Func()` covers the entry points that take
a function instead of an `http.Handler`:

```go
handler := tmpl.Handle(&CounterController{}, livetemplate.AsState(&CounterState{}))

http.Handle("/counter", handler)                  // http.Handler
mux.Handle("/counter", handler)                   // ServeMux
http.HandleFunc("/counter", handler.Func())       // http.HandlerFunc
mux.HandleFunc("GET /counter", handler.Func())    // Go 1.22+ method patterns
mux.HandleFunc("POST /counter", handler.Func())   // form actions still dispatch
```

`Func()` is exactly `handler.ServeHTTP` — neither form is preferred, and taking
it does not give up `Shutdown`, `Publish` or `MetricsHandler`, which stay on the
`LiveHandler` it came from.

Mounting under a subtree with `http.StripPrefix` is supported; the handler reads
the request path as rewritten.

**Middleware must forward `http.Hijacker`.** A WebSocket upgrade takes over the
raw connection, so it needs the `http.ResponseWriter` to implement
`http.Hijacker`. Middleware that only observes the request is fine; middleware
that *wraps* the writer (logging, gzip, status capture) hides `Hijack` unless it
forwards the method:

```go
// Breaks the upgrade: embedding promotes Write/Header/WriteHeader, not Hijack.
type wrapped struct{ http.ResponseWriter }
```

The failure is partial and easy to miss — GET and POST keep rendering, only the
upgrade is refused with a 500 — so a failed upgrade logs a `hint` naming
middleware whenever the writer is not hijackable. To keep such middleware,
either forward `Hijack` to the underlying writer, or leave the writer unwrapped
when `livetemplate.WSIsUpgrade(r)` is true.

The hint is attached on the writer's own defect, which need not be what the
accompanying `error` reports — an upgrader can reject a handshake earlier (a
disallowed `Origin`, say) and never reach the hijack. Read it as a second
failure the upgrade would have hit regardless, not as the reported cause.

---

## Authentication

### Authenticator Interface

```go
type Authenticator interface {
    Identify(r *http.Request) (userID string, err error)
    GetSessionGroup(r *http.Request, userID string) (groupID string, err error)
}
```

Maps HTTP requests to user IDs and session groups.

### Built-in Authenticators

**AnonymousAuthenticator** (default): Browser-based session grouping via persistent cookie. All tabs in the same browser share state. No configuration needed.

**BasicAuthenticator**: HTTP Basic Auth with user-provided validation.

> **Security:** Always use HTTPS. No built-in rate limiting or account lockout -- enforce brute-force protection externally.

```go
func NewBasicAuthenticator(validateFunc func(username, password string) (bool, error)) *BasicAuthenticator
```

**CookieAuthenticator**: Identifies users by a token cookie. `SignIn` sets the cookie and `SignOut` removes it, so the cookie name is written once. See the [authentication reference](authentication.md#cookieauthenticator).

```go
type CookieAuthOption func(*CookieAuthenticator)

func WithAuthCookieMaxAge(d time.Duration) CookieAuthOption

func NewCookieAuthenticator(cookieName string,
    lookup func(ctx context.Context, token string) (string, error),
    opts ...CookieAuthOption) *CookieAuthenticator

func (a *CookieAuthenticator) SignIn(ctx *Context, token string) error
func (a *CookieAuthenticator) SignOut(ctx *Context) error
```

---

## Session Stores

### SessionStore Interface

```go
type SessionStore interface {
    Get(ctx context.Context, session, page string) (data []byte, version int64, err error)
    Set(ctx context.Context, session, page string, data []byte, old, new int64) (saved bool, err error)
    Delete(ctx context.Context, session string) error
    List(ctx context.Context) ([]string, error)
}

// CheckSessionStore says which rule a store of your own breaks. It is for a test.
func CheckSessionStore(ctx context.Context, s SessionStore) error
```

[A store of your own](session.md#a-store-of-your-own) has the rules.

### MemorySessionStore

In-memory store with automatic cleanup. Suitable for single-instance deployments.

```go
func NewMemorySessionStore(opts ...SessionStoreOption) *MemorySessionStore
```

| Option | Default | Description |
|--------|---------|-------------|
| `WithCleanupTTL(ttl)` | 24h | TTL for inactive session groups |
| `WithCleanupInterval(interval)` | 1h | Cleanup goroutine interval |

### RedisSessionStore

Redis-backed store for distributed deployments. Supports Redis, Redis Cluster, Ring, and Sentinel.

```go
func NewRedisSessionStore(client redis.UniversalClient, opts ...RedisSessionStoreOption) *RedisSessionStore
```

| Option | Default | Description |
|--------|---------|-------------|
| `WithSessionTTL(ttl)` | 24h | Session expiry in Redis |
| `WithMaxRetries(n)` | 3 | Retry attempts with exponential backoff |
| `WithRetryDelay(delay)` | 100ms | Base delay between retries |

---

## Configuration

### Environment Variables

```go
func LoadEnvConfig() (*EnvConfig, error)
```

Load configuration from environment variables with `LVT_` prefix. Call `config.ToOptions()...` to convert to template options.

| Variable | Type | Default | Description |
|----------|------|---------|-------------|
| `LVT_MAX_CONNECTIONS` | int64 | 0 (unlimited) | Max concurrent WebSocket connections |
| `LVT_MAX_CONNECTIONS_PER_GROUP` | int64 | 0 (unlimited) | Max connections per session group |
| `LVT_ALLOWED_ORIGINS` | string | "" | Comma-separated allowed WebSocket origins |
| `LVT_DEV_MODE` | bool | false | Enable development mode |
| `LVT_WEBSOCKET_DISABLED` | bool | false | HTTP-only mode |
| `LVT_LOADING_DISABLED` | bool | false | Disable automatic loading indicator |
| `LVT_TEMPLATE_BASE_DIR` | string | "" | Base directory for template discovery |
| `LVT_PROGRESSIVE_ENHANCEMENT` | bool | true | Enable non-JS form submission |
| `LVT_WS_BUFFER_SIZE` | int | 50 | WebSocket send buffer size per connection |
| `LVT_LOG_LEVEL` | string | info | Log level for the app to apply with `config.SlogLevel()`; the library does not apply it |
| `LVT_SHUTDOWN_TIMEOUT` | duration | 0 | Longest `Shutdown` waits for connections to close (0 = no cap) |
| `LVT_INSPECT` | string | "" | `log` or `json`: write a record of each update to stderr. For development only |
| `LVT_METRICS_ENABLED` | bool | true | Record metrics and serve them from `MetricsHandler()` |

### Template Option Functions

Options passed to `New()`:

| Option | Signature | Description |
|--------|-----------|-------------|
| `WithDevMode` | `(enabled bool)` | Enable dev mode: allows all WS origins, sets `{{.lvt.DevMode}}` |
| `WithSessionStore` | `(store SessionStore)` | Set session store |
| `WithAuthenticator` | `(auth Authenticator)` | Set authenticator |
| `WithAllowedOrigins` | `(origins []string)` | Allowed WebSocket origins |
| `WithPermissiveOriginCheck` | `()` | Bypass origin check without dev mode (`WithDevMode` already relaxes origins) |
| `WithMaxConnections` | `(max int64)` | Max WebSocket connections |
| `WithMaxConnectionsPerGroup` | `(max int64)` | Max connections per group |
| `WithWebSocketDisabled` | `()` | HTTP-only mode |
| `WithWebSocketBufferSize` | `(size int)` | WebSocket send buffer size |
| `WithLoadingDisabled` | `()` | Disable loading indicator |
| `WithMessageRateLimit` | `(messagesPerSecond float64, burstCapacity int)` | WebSocket rate limiting |
| `WithMaxMessageSize` | `(bytes int64)` | Largest message of a browser, over the WebSocket or as JSON over HTTP (default 1 MiB, 0 = unlimited) |
| `WithCookieMaxAge` | `(maxAge time.Duration)` | Session cookie max age |
| `WithUpgrader` | `(upgrader *websocket.Upgrader)` | Custom WebSocket upgrader |
| `WithParseFiles` | `(files ...string)` | Explicit template files |
| `WithParseFS` | `(fsys fs.FS, patterns ...string)` | Templates from an `fs.FS` (e.g. `embed.FS`). An error together with `WithParseFiles` |
| `WithParseText` | `(text string)` | The page as text. Not together with `WithParseFiles` or `WithParseFS` |
| `WithFuncs` | `(funcs template.FuncMap)` | Functions that the templates can call. More than one `WithFuncs` adds up |
| `WithTemplateBaseDir` | `(dir string)` | Template discovery base dir |
| `WithIgnoreTemplateDirs` | `(dirs ...string)` | Skip directories during discovery |
| `WithUpload` | `(name string, config UploadConfig)` | Configure upload field |
| `WithPubSubBroadcaster` | `(broadcaster pubsub.Broadcaster)` | Enable cross-instance peer fan-out via Redis Pub/Sub |
| `WithComponentTemplates` | `(sets ...*TemplateSet)` | Register component templates |
| `WithProgressiveEnhancement` | `(enabled bool)` | Non-JS form submission support |
| `WithShutdownTimeout` | `(timeout time.Duration)` | Longest `Shutdown` waits for connections to close; an earlier context deadline still wins (default: no cap) |
| `WithMetricsDisabled` | `()` | Record no metrics; `MetricsHandler()` answers 404 |
| `WithInspect` | `(rec *inspect.Recorder)` | For development: record each update (WebSocket, HTTP and `Page.Update`), and show it on the page that `rec` serves. Each message to the browser then has its number. The records hold user data, also the full state before and after each action. The page also lists each action that a browser can send, with its guard and with what the page offered, and the time of `Mount`. The page has no authentication. With this option, `New` also writes a warning to the log for each form and row that shows a record and has no `data-key` |

---

## Uploads

### UploadConfig

```go
type UploadConfig struct {
    Accept      []string  // Allowed MIME types or extensions
    MaxEntries  int       // Max concurrent files (0 = unlimited)
    MaxFileSize int64     // Max file size in bytes (0 = unlimited)
    AutoUpload  bool      // Start upload on file selection
    ChunkSize   int       // WebSocket chunk size in bytes, sent to the client (0 = client default, 256KB)
    External    Presigner // Optional presigner for direct-to-storage uploads
}
```

### UploadEntry

```go
type UploadEntry struct {
    ID          string
    ClientName  string    // Original filename
    ClientType  string    // MIME type
    ClientSize  int64     // File size in bytes
    Progress    int       // 0-100
    Done        bool      // Upload completed
    Error       string    // Error message
    TempPath    string    // Server-side temp file (server uploads)
    ExternalRef string    // Storage reference (external uploads)
}
```

### Presigner

```go
type Presigner interface {
    Presign(entry *UploadEntry) (UploadMeta, error)
}

type UploadMeta struct {
    Uploader string            // Provider name (e.g., "s3")
    URL      string            // Presigned upload URL
    Fields   map[string]string // Form fields for multipart POST
    Headers  map[string]string // HTTP headers for PUT
}
```

For complete upload documentation including S3 configuration, see [Upload Reference](uploads.md).

---

## Health Checks

### HealthHandler

```go
func NewHealthHandler(timeout time.Duration) *HealthHandler
```

Provides Kubernetes-ready `/health/live` and `/health/ready` endpoints. Register checkers via `health.RegisterChecker(name, checker)`.

### HealthChecker Interface

```go
type HealthChecker interface {
    Check(ctx context.Context) error
}
```

Built-in: `NewSessionStoreHealthChecker(store)`, `NewRedisHealthChecker(store)`. `NewSessionStoreHealthChecker` writes, reads back and deletes a record in a session of its own, and works with `MemorySessionStore`, `RedisSessionStore` and custom stores.

---

## PubSub (Cross-Instance Peer Fan-Out)

Package `pubsub` provides cross-instance messaging for horizontally scaled deployments. See the [PubSub Reference](pubsub.md) for the complete API including `Broadcaster`, `DynamicSubscriber`, the Redis channels, and subscription lifecycle.

---

## Error Types

### Sentinel Errors

| Error | Description |
|-------|-------------|
| `ErrNoHTTPContext` | A cookie method or a sign-in without an HTTP response, as on the WebSocket |
| `ErrEmptyAuthToken` | `SignIn` called with an empty token |
| `ErrInvalidRedirectCode` | Redirect status code is not 3xx |
| `ErrInvalidRedirectURL` | Redirect URL is not a valid relative path |
| `ErrMethodNotFound` | `DispatchWithState` found no controller method for the action name |
| `ErrNotFound` | When `Mount` on a page load or before an action over HTTP returns it, wrapped or not, the answer is 404 instead of 500. From a later `Mount` of an open page, or from the `apply` of its work, the browser loads the page again. This is not so for the `Mount` of a new connection. Elsewhere it is an ordinary error. Wrap this value: your own `ErrNotFound` does not match it |

### FieldError

```go
type FieldError struct {
    Field   string
    Message string
}

func NewFieldError(field string, err error) FieldError
```

### MultiError

```go
type MultiError []FieldError
```

A collection of field errors. Implements the `error` interface. Return from action methods to display per-field validation errors in templates.

### ValidationToMultiError

```go
func ValidationToMultiError(err error) MultiError
```

Converts `go-playground/validator` errors to `MultiError`.

---

## See Also

- [Controller+State Pattern](controller-pattern.md) - Architecture guide
- [Upload Reference](uploads.md) - File upload system
- [Configuration](CONFIGURATION.md) - Environment and option configuration
- [Authentication](authentication.md) - Auth setup
- [Session Management](session.md) - Session stores and persistence
- [Server Actions](server-actions.md) - Peer fan-out and server-initiated updates
- [Error Handling](error-handling.md) - Validation and error display
- [Client Attributes](client-attributes.md) - Template attribute reference
