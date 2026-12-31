# Controller+State Pattern Reference

The Controller+State pattern separates concerns in LiveTemplate applications:
- **Controller**: Singleton that holds dependencies (DB, logger, clients) - never cloned
- **State**: Pure data that is cloned per session - automatically serialized

This separation ensures dependencies are shared correctly while state is isolated per user session.

## Overview

```go
// CONTROLLER: Singleton, holds dependencies, never cloned
type TodoController struct {
    DB     *sql.DB
    Logger *slog.Logger
}

// STATE: Pure data, cloned per session
type TodoState struct {
    Items  []Todo
    Filter string
}

// Mount handler (controller, state wrapper)
handler := tmpl.Handle(controller, livetemplate.AsState(&TodoState{}))
```

## Action Methods

Actions are automatically dispatched to methods matching the action name:

```go
// Template: <button name="add">  OR  lvt-on:click="add"
// Dispatches to: Add() method

func (c *TodoController) Add(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    title := ctx.GetString("title")
    state.Items = append(state.Items, Todo{Title: title})
    return state, nil
}
```

**Key features:**
- No boilerplate switch statements
- Method names are discoverable by IDE
- Type-safe action handlers
- Cached method lookups (O(1) after first call)

### Implicit Action Methods

LiveTemplate provides two conventional method names that are auto-routed without any explicit attributes:

**`Submit()`** — Called when a form submits with no explicit action routing (`button name` or `form name`):

```go
// Template: <form method="POST"><button type="submit">Save</button></form>
// Auto-routes to Submit() because no action is specified

func (c *Controller) Submit(state State, ctx *livetemplate.Context) (State, error) {
    var input struct {
        Title string `validate:"required,min=3"`
    }
    if err := ctx.BindAndValidate(&input, validate); err != nil {
        return state, err
    }
    // process...
    return state, nil
}
```

**`Change()`** — Called when the user changes a field with a `name`. A text goes out after a pause of 300 ms, and `lvt-mod:debounce` on the field sets another pause. A field with its own `lvt-on:input` or `lvt-on:change`, a password, a file and a private field do not call it. Optional:

```go
// Runs when the user changes a field with a name
func (c *Controller) Change(state State, ctx *livetemplate.Context) (State, error) {
    if ctx.Has("Name") { state.Name = ctx.GetString("Name") }
    return state, nil
}
```

### Standard HTML Action Routing

Actions can be routed using standard HTML attributes instead of `lvt-*`:

| HTML Pattern | Routed To |
|-------------|-----------|
| `<form>` (no attributes) | `Submit()` |
| `<button name="save">` | `Save()` |
| `<form name="search">` | `Search()` (JS client only; `form.name` is not sent in a non-JS POST) |
| `lvt-on:click="delete"` | `Delete()` (for non-form interactions) |

If no method has the name, the user gets the error "This action does not exist.", and the form keeps its text. The server log has the name. `Submit` and the method for the end of an upload are optional: without them, the client gets no error.

### Method Signature

All action methods follow the same signature:

```go
func (c *ControllerType) ActionName(state StateType, ctx *livetemplate.Context) (StateType, error)
```

- **Receiver**: Pointer to Controller type
- **First param**: State value (copied per session)
- **Second param**: Context with action data and HTTP utilities
- **Return**: Modified state and optional error

### Naming Conventions

| Action Name | Method Name |
|-------------|-------------|
| `increment` | `Increment()` |
| `addItem` | `AddItem()` |
| `add_item` | `AddItem()` |
| `setUserProfile` | `SetUserProfile()` |

Action names are case-insensitive and support both camelCase and snake_case.

## Lifecycle Methods

LiveTemplate provides lifecycle hooks for initialization and connection management. `Mount`, `OnConnect` and `OnDisconnect` are never actions: a client that sends the action `mount` gets "method not found", not a second Mount.

### BeforeMount

A state can have a method `BeforeMount`. It runs before each `Mount`, on the same state, so `Mount` sees what it set. It runs also if the controller has no `Mount`.

```go
func (s *ProjectState) BeforeMount(ctx *livetemplate.Context) error
```

It is for a library that an app embeds in its state: the library loads its own data, and the app writes no code for it. Its `ctx` is the one of `Mount`. Core handles its error as an error of `Mount`, and `Mount` does not run. `livetemplate.Reads` works in it. `livetemplate.Async` takes a function of the whole state type.

### Mount

Called on every HTTP request (GET and POST) and every WebSocket connect (new and reconnect):

```go
func (c *TodoController) Mount(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    // Load initial data
    items, err := c.DB.GetTodosForUser(ctx.UserID())
    if err != nil {
        return state, fmt.Errorf("failed to load todos: %w", err)
    }
    state.Items = items
    return state, nil
}
```

**Use cases:**
- Load initial data from database
- Set up computed fields
- Initialize state based on user context

**Checking a right:** if `Mount` returns an error, core refuses the request: a page load does not render, and an action over HTTP does not run. This is also so for a form with a file on an open page. This `Mount` gets the stored fields, and only its error counts: its data do not come to the page, and its `Async` does not run. A click over a WebSocket runs no `Mount`. So if a person can lose the right while the page is open, check it in [`WithActionGuard`](#checking-every-action-with-one-guard) too.

**Change the state that you get, and return it.** Core can run `Mount` again after an action, so a `Mount` that returns a new state drops the fields that only the action set.

**Slow data:** the browser waits for `Mount`, so a slow call there keeps the page empty. Put this call into [`Async`](api-reference.md#async-in-mount). The browser then shows the page at once, and the data comes as an update.

**Guarding side effects per connect kind:** Mount runs on HTTP GET, HTTP POST actions, WebSocket new-connect, and WebSocket reconnect. Use `ctx.IsInitialMount()` to limit one-time setup (e.g. starting a background goroutine) to initial page loads, and `ctx.IsReconnect()` to detect a WebSocket reconnect that restored persisted state:

```go
func (c *TodoController) Mount(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    if ctx.IsInitialMount() {
        // Only on initial HTTP GET — not POST actions, not WS connects.
        go c.warmCacheFor(ctx.UserID())
    }
    return state, nil
}
```

```go
func (c *ChatController) OnConnect(state ChatState, ctx *livetemplate.Context) (ChatState, error) {
    if ctx.IsReconnect() {
        // Network blipped — re-announce presence, skip re-fetches the prior
        // connection already completed.
        state.SystemMessages = append(state.SystemMessages, "[reconnected]")
    }
    return state, nil
}
```

**Cookies, redirects and 404 on a page load:** in Mount on a page load, the context can write the HTTP response, as in an HTTP post action. `ctx.SetCookie`, `ctx.Redirect` and an authenticator's `SignIn` work there. When Mount redirects, the page does not render. A Mount that returns an error wrapping `livetemplate.ErrNotFound` makes the page answer 404 instead of 500:

```go
func (c *ThingController) Mount(state ThingState, ctx *livetemplate.Context) (ThingState, error) {
    thing, err := c.DB.Thing(ctx.ConnectRequest().PathValue("id"))
    if errors.Is(err, sql.ErrNoRows) {
        return state, fmt.Errorf("thing: %w", livetemplate.ErrNotFound)
    }
    if err != nil {
        return state, err
    }
    state.Thing = thing
    return state, nil
}
```

The 404 is Go's plain "404 page not found". To show your own page instead, pass `WithNotFoundHandler`. It also answers an HTTP POST that `WithActionGuard` refuses with `ErrNotFound`. The response stays a 404 whatever status your handler writes. A request that asks for JSON, as the client's fetch calls do, still gets the plain 404.

Build the page with `WithStaticPage`, so it can share your layout. A page built without it carries the live wrapper, so the client connects a WebSocket for an address that does not exist and its loading bar never ends:

```go
notFoundPage := livetemplate.Must(livetemplate.New("notfound", livetemplate.WithStaticPage(),
    livetemplate.WithParseFS(pages, "layout.tmpl", "notfound.tmpl")))

h := tmpl.Handle(ctrl, livetemplate.AsState(&ThingState{}),
    livetemplate.WithNotFoundHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        _ = notFoundPage.Execute(w, nil)
    })))
```

Redirect from Mount only when something changed. For example, check with `ctx.GetCookie` that the cookie is missing, set it, and redirect. The next load carries the cookie and renders. A Mount that redirects on every load sends the browser in a loop. On a POST and on the WebSocket these methods still return `ErrNoHTTPContext`. If the `Mount` before an action over HTTP returns this error of `ctx.Redirect`, the action does not run, and the browser loads the page of the redirect.

Any site can make a browser load a page, with a link or an image. So never sign a visitor into an existing account from Mount on a page load: another site could sign them into the wrong one (login CSRF). Signing in a new anonymous visitor, or one named by a secret in the address, is safe. Changes to a signed-in user's data belong in an action, which checks the request's origin.

The older `ctx.Action() == ""` idiom still works (it returns true for GET, internal navigate POSTs, and WS connects/reconnects), but the new helpers disambiguate the four lifecycle paths and make intent obvious to readers.

### Run Mount again when data changes

An open page runs `Mount` again when the data that it shows changes. Your store tells core with two functions. It calls `Reads` before a query and `Changed` after a commit:

```go
func (s *Store) Tasks(ctx context.Context, list string) ([]Task, error) {
    livetemplate.Reads(ctx, "tasks", "list", list)
    return s.query(ctx, list)
}

func (s *Store) AddTask(ctx context.Context, list, title string) error {
    if err := s.insert(ctx, list, title); err != nil {
        return err
    }
    livetemplate.Changed(ctx, "tasks", map[string]string{"list": list})
    return nil
}
```

`Mount` passes its `ctx` to the store: `c.Store.Tasks(ctx, list)`. An action that writes passes its `ctx` too, and its answer then has the change. Each open page that read this list runs `Mount` again and gets the difference. A page of a different list does not.

**What you name:**

- The first argument is a set, for example a table. The pairs after it filter by equal values. For each other filter, leave the field out.
- `Changed` takes each row as it was and as it is. A task that moves from one list to another has two rows, one for each list.
- Without rows, or with more than 100, `Changed` concerns each page that reads the set.
- A row without a filtered field concerns each page that filters by that field.
- Call `Changed` after the commit. A change that `Mount` cannot read yet gets lost.
- `Reads` counts only in `Mount` and in the work that `Mount` starts with `Async`. A read in an action does not make the page wait for changes. `Reads` returns `true` if it counts for this `ctx`. A store that keeps something for each page that waits can use this.

**What `Mount` must do:** set each field that it owns at each run. A field that `Mount` sets only when it is empty, such as a list, stays old. A refresh also writes over text in a field that `Mount` sets, except in the field that has the cursor. During a refresh, `ctx.Action()` is empty and `IsNewConnect` answers as at the connect. So count a visit behind `IsInitialMount` or in `OnConnect`.

**When the refresh runs:**

| Situation | What core does |
| --- | --- |
| Many changes come together | One refresh. The next one starts after three times the duration of the last `Mount`, and at least 100 ms later |
| The user does not see the tab | At most one refresh each 30 s, and one when the tab shows. This needs a client of the same release |
| `Mount` of an open page returns `ErrNotFound` or a refused topic | The browser loads the page again, see below |
| `Mount` returns a different error | The page keeps its data. Core tries again, at most 30 s apart |
| The work of `Mount` fails, also on the first load | If the page read a set, core runs `Mount` again, at most 30 s apart |
| The work of `Mount` still runs | The page gets its result, and then the new work runs |
| `Mount` opens a `Stream` that runs with the same key | The running one stays |

**A page that the user must not see.** Return `ErrNotFound` or a refused topic from `Mount`. The `apply` of its work can return them too. Core then loads the open page again, so the browser shows the 404 or the 403.

This is so after a `Changed`, a link, a `Remount` and a tab sync, also in an app without `Reads`. The `Mount` of a new connection and its work never load the page again, also after a break. The new page could get the same error, without end.

A check of `TopicACL` that fails with an error of its own is no refusal. An action over HTTP answers 403 for a refused topic, and 500 for `ErrNotFound`.

A `Mount` that writes can wake itself or a different page. After three such refreshes in a row, core drops the change and logs a warning.

With several servers, `Changed` needs a broadcaster, see [PubSub](pubsub.md#changed-on-several-servers).

### OnConnect

Called when a WebSocket connection is established:

```go
func (c *TodoController) OnConnect(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    c.Logger.Info("WebSocket connected", "user", ctx.UserID())

    // Store session for server-initiated updates
    session := ctx.Session()
    if session != nil {
        go c.sendWelcomeMessage(session)
    }

    return state, nil
}
```

**Use cases:**
- Store session reference for server-initiated updates
- Start background jobs
- Subscribe to real-time data feeds

**Heads-up — `ctx.IsReconnect()` on the first WS:** When a browser does the normal flow (HTTP GET → server-renders → WebSocket connects), the framework persists state at the end of the HTTP-path Mount, then *restores* that state when the WebSocket opens. The WS-path `OnConnect` therefore sees `ctx.IsReconnect() == true` even though no prior WebSocket connection ever existed. If your `OnConnect` needs to distinguish "brand-new session" from "WS resumed after a blip", pair `IsReconnect()` with `IsNewConnect()` or gate on per-session state. See the `IsReconnect` godoc for the full semantics.

### OnDisconnect

Called when a WebSocket connection is closed:

```go
func (c *TodoController) OnDisconnect() {
    c.Logger.Info("WebSocket disconnected")
}
```

**Use cases:**
- Clean up session references
- Cancel background jobs
- Unsubscribe from data feeds

## State methods in templates

A template can call an exported method of your State type, with or without arguments:

```go
type BoardState struct {
    Rows     []Row
    Selected map[string]bool
}

func (s BoardState) Count() int { return len(s.Rows) }

func (s BoardState) Class(id string) string {
    if s.Selected[id] {
        return "row selected"
    }
    return "row"
}
```

```html
<h2>{{.Count}} rows</h2>
{{range .Rows}}
  <div data-key="{{.ID}}" class="{{$.Class .ID}}">{{.Label}}</div>
{{end}}
```

- A method without arguments runs one time in an update, when the first part of the page needs it. In an `{{if}}` that is false, it does not run.
- A method with arguments runs at each place.
- If a method returns an error, the page load or the update stops, and the browser keeps the last correct page.
- A method must only read the state. Do slow work, such as a database query, in an action.

## Context API

For the complete Context API (data extraction, HTTP operations, struct binding), see [API Reference — Context](api-reference.md#context).

### Request context

`*livetemplate.Context` **embeds `context.Context`** — it carries the request/connection
context (cancellation, deadline, request-scoped values). So `ctx` *is* a `context.Context`:
pass it directly to any context-aware call (database queries, outbound HTTP, tracing) instead
of `context.Background()`.

```go
func (c *TodoController) Add(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    // ✅ ctx is a context.Context: it has the values of the request, and ends with it
    if err := c.DB.InsertTodo(ctx, todo); err != nil {
        return state, err
    }
    return state, nil
}
```

Over HTTP, the context ends when the browser goes away. Over a WebSocket, it ends after the
connection, but not while `Mount`, `OnConnect` or an action still runs. So give a slow call its
own time limit there, such as `context.WithTimeout(ctx, 5*time.Second)`.

Reaching for `context.Background()` inside an action instead silently discards that
cancellation and any deadline or trace attached to the request:

```go
// ❌ throws away request-scoped cancellation, deadline, and tracing
if err := c.DB.InsertTodo(context.Background(), todo); err != nil { ... }
```

Use `context.Background()` only for work that must deliberately **outlive** the request (e.g.
a fire-and-forget goroutine you start from the action) — not for the action's own calls.

## Error Handling

For validation errors, field errors, and template error display, see [Error Handling Reference](error-handling.md).

## Common Patterns

### Counter with Dependencies

```go
type CounterState struct {
    Count int
}

type CounterController struct {
    Logger *slog.Logger
}

func (c *CounterController) Increment(state CounterState, ctx *livetemplate.Context) (CounterState, error) {
    state.Count++
    c.Logger.Info("counter incremented", slog.Int("count", state.Count))
    return state, nil
}

func (c *CounterController) Decrement(state CounterState, ctx *livetemplate.Context) (CounterState, error) {
    if state.Count > 0 {
        state.Count--
    }
    return state, nil
}
```

### CRUD with Database

```go
type TodoState struct {
    Items []Todo
}

type Todo struct {
    ID        string
    Title     string
    Completed bool
}

type TodoController struct {
    DB *sql.DB
}

func (c *TodoController) Mount(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    // Pass ctx (a context.Context) so the query is cancelled if the request ends.
    items, err := c.DB.GetTodos(ctx)
    if err != nil {
        return state, fmt.Errorf("failed to load todos: %w", err)
    }
    state.Items = items
    return state, nil
}

func (c *TodoController) Add(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    title := strings.TrimSpace(ctx.GetString("title"))
    if title == "" {
        return state, livetemplate.NewFieldError("title", errors.New("title required"))
    }

    todo := Todo{
        ID:    uuid.New().String(),
        Title: title,
    }

    if err := c.DB.InsertTodo(ctx, todo); err != nil {
        return state, fmt.Errorf("database error")
    }

    state.Items = append(state.Items, todo)
    return state, nil
}

func (c *TodoController) Toggle(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    id := ctx.GetString("id")

    for i := range state.Items {
        if state.Items[i].ID == id {
            state.Items[i].Completed = !state.Items[i].Completed
            return state, c.DB.UpdateTodo(state.Items[i])
        }
    }

    return state, fmt.Errorf("todo not found")
}

func (c *TodoController) Delete(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    id := ctx.GetString("id")

    for i, todo := range state.Items {
        if todo.ID == id {
            if err := c.DB.DeleteTodo(id); err != nil {
                return state, fmt.Errorf("database error")
            }
            state.Items = append(state.Items[:i], state.Items[i+1:]...)
            return state, nil
        }
    }

    return state, fmt.Errorf("todo not found")
}
```

### Clearing What the User Typed

Call `ctx.ResetField` when a field must show the value of the server again. Without it, text that the user did not send stays in the field when the value on the server did not change. Here the draft is empty on the server, and a button outside the form empties the field:

```go
func (c *NoteController) ClearDraft(state NoteState, ctx *livetemplate.Context) (NoteState, error) {
    if err := c.DB.DeleteDraft(ctx, ctx.UserID()); err != nil {
        return state, err // the text of the user stays
    }
    state.Draft = ""
    ctx.ResetField("draft")
    return state, nil
}
```

```html
<textarea name="draft">{{.Draft}}</textarea>
<button name="clearDraft">Clear</button>
```

- **Call it after the save.** The names go out also if the action returns an error. So a call before a save that fails removes text that nobody stored. For a refused login this is useful: `ctx.ResetField("password")` empties the password.
- **It removes text in each tab that runs the action.** With `Publish`, these can be the tabs of other users. They lose the text that they did not send.
- **A name can fit more than one field.** All fields with this name reset. For one row of a list, give the field an `id`, and use this `id`.
- **Do not call it in a goroutine**, or in the `work` function of `Async`. Call it in the action, or in the `apply` function of `Async` or `Stream`.
- **It does nothing in `Mount` and `OnConnect`**, and the log has a warning. `Mount` also runs after a change in another tab, and this must not remove text.
- **Give a form that changes its record a `data-key`.** With `<form data-key="{{.Note.ID}}">`, a link to a different note makes a new form, so no command is necessary.

A form that the server accepted resets its fields without this command.

### Server-Initiated Updates

```go
type NotificationState struct {
    Messages []string
}

type NotificationController struct {
    sessions sync.Map // userID -> Session
}

func (c *NotificationController) OnConnect(state NotificationState, ctx *livetemplate.Context) (NotificationState, error) {
    if session := ctx.Session(); session != nil {
        c.sessions.Store(ctx.UserID(), session)
    }
    return state, nil
}

func (c *NotificationController) OnDisconnect() {
    // Session cleanup handled by LiveTemplate
}

// Call from anywhere in your application
func (c *NotificationController) NotifyUser(userID, message string) {
    if session, ok := c.sessions.Load(userID); ok {
        session.(livetemplate.Session).TriggerAction("addMessage", map[string]interface{}{
            "message": message,
        })
    }
}

func (c *NotificationController) AddMessage(state NotificationState, ctx *livetemplate.Context) (NotificationState, error) {
    message := ctx.GetString("message")
    state.Messages = append(state.Messages, message)
    return state, nil
}
```

> `TriggerAction` is the mechanism *behind* server-owned loading, but you rarely write it by hand for that: [`Async`](api-reference.md#async) collapses the set-`Loading`/spawn/trigger-a-second-action dance into one method. Reach for `TriggerAction` directly when the work starts somewhere `Async` cannot run (`OnUpload`, an action of the server) or reports progress repeatedly rather than completing once. See [Loading States §7.3](../guides/progressive-complexity.md#73-server-owned-loading-tier-1) in the Progressive Complexity Guide.

### Cross-Tab Updates with Subscribe + Publish

A `lvt:"persist,sync"` field follows the session's other tabs with no code: see [Sync Fields Follow the Session's Other Tabs](session.md#sync-fields-follow-the-sessions-other-tabs). Any other peer fan-out is opt-in. Each connection that wants to receive peer updates subscribes to a topic in `Mount`; actions that mutate shared state publish to that topic, and every subscribed peer dispatches the named action with its own state.

The canonical "broadcast to my own session" pattern uses `ctx.SelfTopic()` — a reserved-namespace topic (`lvt:session:<groupID>`) that resolves to this session's own connections. `SelfTopic()` is ACL-exempt by construction; you can always `Subscribe(SelfTopic())` without a `WithTopicACL` rule.

```go
func (c *ChatController) Mount(state ChatState, ctx *livetemplate.Context) (ChatState, error) {
    // Opt this connection in to peer fan-out for the session.
    // SelfTopic() is ACL-exempt, idempotent across re-Mounts.
    _ = ctx.Subscribe(ctx.SelfTopic())
    return state, nil
}

func (c *ChatController) Send(state ChatState, ctx *livetemplate.Context) (ChatState, error) {
    c.mu.Lock()
    c.messages = append(c.messages, Message{User: state.CurrentUser, Text: ctx.GetString("message")})
    c.mu.Unlock()
    state.Messages = c.copyMessages()
    ctx.Publish(ctx.SelfTopic(), "RefreshMessages", nil) // fans out to subscribed peers
    return state, nil
}

func (c *ChatController) RefreshMessages(state ChatState, ctx *livetemplate.Context) (ChatState, error) {
    state.Messages = c.copyMessages() // each connection's CurrentUser is preserved
    return state, nil
}
```

**The published action reloads data only — it is not a re-Mount.** Notice `RefreshMessages` re-reads the messages and nothing else. Reach for the tempting shortcut and it bites you:

```go
// ❌ Don't do this. A fan-out tick is neither a page load nor a connect.
func (c *ChatController) RefreshMessages(state ChatState, ctx *livetemplate.Context) (ChatState, error) {
    return c.Mount(state, ctx)
}
```

`Mount` does **connect-time** work on top of loading: it `Subscribe`s to topics and runs any `IsInitialMount()`/`IsReconnect()`/`IsNewConnect()`-guarded setup (analytics, background goroutines, presence). A fan-out dispatch is an *action* — its connect-kind is `ConnectKindAction`, so all three of those helpers return `false`. Delegating the action to `Mount` therefore means any connect-kind-guarded setup **silently never runs**, and the unguarded `Subscribe` re-runs on every single broadcast — a cheap no-op for `ctx.SelfTopic()` (ACL-exempt and idempotent, as here), but a real per-tick ACL re-check for a developer topic like `Subscribe("room/" + id)`. Keep the two jobs separate:

- **`Mount`** — subscribe + load. Runs on HTTP GET/POST, WS connect, WS reconnect.
- **The published action** (`RefreshMessages`) — load only. Runs on every fan-out tick.

The shortcut *appears* to work when `Mount` is a pure data-load with no `Subscribe` or guarded setup (its fields just get re-set to the same values) — which is exactly why it's a trap: it breaks silently the day `Mount` grows a connect-time concern. So split them unconditionally, even while `Mount` is still a plain load; don't wait for the break. The runnable [`live-dashboard`](https://github.com/livetemplate/docs/tree/main/examples/live-dashboard) example follows the split from the start: `Mount` subscribes then snapshots; its `Refresh` action snapshots only.

**Ordering.** `Publish` queues onto a per-action drain. Call it **after** every `ctx.With*()` shallow-copy mutation; publishes queued before a `With*()` are stranded on the pre-copy Context and won't propagate.

**Cap.** A single action can enqueue at most `MaxPublishesPerAction` (declared in `topic_context.go`) `Publish` calls before subsequent calls become hard errors.

### Subscribing to ACL-Gated Developer Topics

Beyond `SelfTopic()`, controllers can subscribe to developer-defined topics (e.g. `"room/lobby"`). Developer topics are **deny-by-default** — every `Subscribe(developerTopic)` runs the `WithTopicACL(fn)` hook, and a denied call returns `*TopicForbiddenError`. These rules matter for controllers:

**(1) Ask for the topic first, and return its error.** `TopicACL` is then the access control of the page. A person without the right gets the status 403 with the text "Forbidden", for a page load, a form and an action over HTTP:

```go
func (c *RoomController) Mount(state RoomState, ctx *livetemplate.Context) (RoomState, error) {
    _ = ctx.Subscribe(ctx.SelfTopic()) // no ACL
    if err := ctx.Subscribe("room/" + state.RoomID); err != nil {
        return state, err
    }
    var err error
    state.Messages, err = c.DB.Messages(state.RoomID)
    return state, err
}
```

If the ACL function returns an error, for example without its database, the status is 500. An error that wraps `ErrTopicForbidden` is a refusal with a reason, and the status stays 403.

Do not put `if !ctx.IsInitialMount()` around `Subscribe`. The page load then skips the check, so its HTML can show the data to a person without the right.

After a link to a different room, the same call asks for the new room, and the page leaves the old one. See [How Long a Page Has a Topic](pubsub.md#how-long-a-page-has-a-topic).

If the page must also open without the news of the topic, handle the error in `Mount`:

```go
err := ctx.Subscribe("room/" + state.RoomID)
if err != nil && !errors.Is(err, livetemplate.ErrTopicForbidden) {
    return state, err
}
state.IsMember = err == nil
```

**(2) Propagate the error to surface `lvt:error`.** When a controller propagates a `*TopicForbiddenError` from `Mount` on the WS-connect path, the server emits a `{"type":"error","code":"topic_forbidden","topic":<denied>}` envelope, logs a structured warning, and **keeps the connection open** — adopting the controller's returned state and continuing the normal mount lifecycle (`saveFields`, `OnConnect`, initial-tree send). The client dispatches a `lvt:error` `CustomEvent` on the `[data-lvt-id]` wrapper element. See the [Client Error Envelope section in the PubSub reference](pubsub.md#client-error-envelope-lvterror) for the wire-level contract.

**(3) Don't swallow the error if you want it surfaced.** A controller that swallows the denied Subscribe — `_ = ctx.Subscribe("denied"); return s, nil` — emits **no envelope**. The Phase 4 contract is on the propagated-error scenario only; if you want the client to see `lvt:error`, return the error. Returning `nil` is a quiet allow-and-continue.

**(4) Don't mutate `s` before a may-deny `Subscribe`.** Because keep-open adopts the controller's returned `newState`, a partial mutation before a denied Subscribe persists silently (it isn't rolled back). The rule of thumb:

> To surface the envelope, propagate the error (`return s, err`). To keep state clean, don't mutate `s` before a `Subscribe` that may be denied.

## Registration

```go
// Create controller with dependencies
controller := &TodoController{
    DB:     db,
    Logger: logger,
}

// Create initial state
initialState := &TodoState{
    Items: []Todo{},
}

// Create template
tmpl := livetemplate.New("todos")

// Register handler
handler := tmpl.Handle(controller, livetemplate.AsState(initialState))

// Mount to HTTP server
http.Handle("/", handler)
```

### Checking every action with one guard

`WithActionGuard` runs a function before each action a client sends: a WebSocket action, an HTTP POST action, and an upload's start and completion. A multipart POST passes it before any file part is staged. There the guard sees the action name `upload`, since the real name is not read yet. When the client starts an upload, with or without a WebSocket, the guard sees `upload_start`. Over HTTP, `ctx.GetString` reads the query of the page at `upload_start`. A refused `upload_start` gives the browser one refused entry, with the text of your error as its `error`. Over the WebSocket, `.lvt.UploadError` shows this text too. Over HTTP, the status is 200, because the client shows a reason only then. For `upload`, `ErrNotFound` answers 404, and each other refusal answers 403. The action the POST names then passes the guard again by its own name, so a guard that decides by action name sees it. Use it for a rule that must hold for every action of the page, such as "this visitor may still use this page". Then no action can forget the rule:

```go
handler := tmpl.Handle(controller, livetemplate.AsState(initialState),
    livetemplate.WithActionGuard(func(ctx *livetemplate.Context) error {
        if !mayUse(ctx.UserID(), ctx.ConnectRequest()) {
            return livetemplate.ErrNotFound
        }
        return nil
    }))
```

An error refuses the action: the method does not run and the state stays as it was. `ErrNotFound` answers an HTTP POST with 404, but not the start of an upload. Any other error, and every refusal on a WebSocket, shows as the `_general` error, and the socket stays open. The refused start of an upload is an error of this upload and not of the page. The guard runs only for an action the controller has, so a made-up action name never runs it. `Mount`, navigation and actions the server triggers (`TriggerAction`, a publish to a topic) are not guarded.

The guard checks when the action arrives. A change that lands between the guard's check and the action's own writes still lets that one action through.

### Serving static assets alongside the app

The handler returned by `Handle` is mounted at `/`, where Go's `ServeMux` treats it as a **catch-all**: every request that doesn't match a more specific pattern falls through to it (including the WebSocket upgrade). To serve static files — images, CSS, downloads — next to your app, register them under a **more specific prefix** on the same mux. Longest-prefix-match routes those requests to the file server and everything else to the app:

```go
handler := tmpl.Handle(controller, livetemplate.AsState(initialState))

// Files under /assets/… are served from ./assets. http.Dir already rejects
// "../" traversal, so http.FileServer needs no extra guard.
http.Handle("/assets/", http.StripPrefix("/assets/", http.FileServer(http.Dir("assets"))))

// The app owns everything else.
http.Handle("/", handler)
```

The prefix just has to be distinct from your app's own routes — `ServeMux` does the rest. This composition is plain `net/http`; the framework adds nothing here on purpose.

**When a prefix isn't enough.** If your app renders content that references assets at **arbitrary top-level paths** — e.g. user-authored HTML with `<img src="diagram.png">` resolving to `/diagram.png` — those paths can collide with app routes, and `ServeMux` can't disambiguate them by prefix. That case needs a fall-through wrapper: *serve the file if it exists under a safe root, otherwise defer to the app handler.* Keep it a small wrapper in your own `main` rather than reaching for a framework primitive — the security-relevant policy (which extensions to serve, embedded vs. disk, symlink resolution) is app-specific, and `http.Dir` / `http.FileServer` already supply the traversal-safe file access it builds on.

## Upload Access

For file upload configuration and handling, see [Upload Reference](uploads.md).

## Testing

Use `AssertPureState[T]()` as a sanity check to catch common dependency types accidentally added to state structs (this is a heuristic, not a comprehensive serializability check):

```go
func TestState(t *testing.T) {
    // Fails if TodoState contains *sql.DB, *slog.Logger, etc.
    livetemplate.AssertPureState[TodoState](t)
}
```

## See Also

- [Server Actions Reference](server-actions.md) - Server-initiated updates with TriggerAction
- [Session Reference](session.md) - State safety, session stores, and connection management
- [Error Handling Reference](error-handling.md) - Detailed error handling patterns
- [Authentication Reference](authentication.md) - User identification and session grouping
- [Upload Reference](uploads.md) - File upload configuration and handling
