# Server Actions Reference

Server actions let you push updates from server-side code to connected clients. Use them for timers, webhooks, background job notifications, real-time data feeds, and any scenario where the server initiates a UI update.

## Overview

LiveTemplate supports three types of updates:

| Type | Trigger | Scope | Use Case |
|------|---------|-------|----------|
| **Client Action** | User interaction (click, submit) | Same session group | Form submissions, button clicks |
| **Server Action** | Server-side code | Same session group | Timers, webhooks, background jobs |
| **Topic Fan-out** | Server-side code | Many sessions across groups | Refreshing every viewer of a shared dashboard |

Server actions use the `Session` interface to trigger updates for **one session
group**:

```go
// From any goroutine - timer, webhook handler, background job
session.TriggerAction("notification", map[string]interface{}{
    "message": "Your export is ready!",
})
```

To reach **many sessions at once** from a background goroutine — every tab of a
user, or every viewer of a shared dashboard — without stashing a registry of
`Session` handles, use out-of-band topic fan-out instead. See
[Fanning out to many sessions](#fanning-out-to-many-sessions-without-a-handle-registry).

## Session Interface

```go
type Session interface {
    // TriggerAction dispatches the action to the controller,
    // then sends the updated template to ALL connections for this user.
    TriggerAction(action string, data map[string]interface{}) error
}
```

**Key Points:**
- `TriggerAction()` calls your action method just like client-initiated actions
- Updates are sent to ALL connections in the current session group
  (typically all tabs of the browser session; for authenticated flows
  the group mapping depends on the `Authenticator` — see [API Reference](api-reference.md#session))
- Scoped to a session group only — cannot target other groups or other users
- Thread-safe - can be called from any goroutine

## Getting the Session Reference

Access the Session through the `OnConnect` lifecycle method on your controller:

```go
type TimerController struct {
    session livetemplate.Session
    mu      sync.Mutex
}

func (c *TimerController) OnConnect(state TimerState, ctx *livetemplate.Context) (TimerState, error) {
    c.mu.Lock()
    c.session = ctx.Session()
    c.mu.Unlock()

    // Start background timer
    go c.runTimer(ctx)
    return state, nil
}

func (c *TimerController) OnDisconnect() {
    c.mu.Lock()
    c.session = nil
    c.mu.Unlock()
}
```

**Lifecycle:**

```
1. WebSocket connection established
   └─► OnConnect(state, ctx) called
       └─► Store ctx.Session() for later use

2. Connection active
   └─► Use session.TriggerAction() from background goroutines

3. WebSocket connection closed
   └─► OnDisconnect() called
       └─► Clean up session reference
```

**Context (`ctx`):**
- Ends after the WebSocket connection. A background goroutine reads `ctx.Done()` to know when to stop
- Does not end while `Mount`, `OnConnect` or an action still runs, also if the browser is gone. Give a slow call its own time limit, such as `context.WithTimeout(ctx, 5*time.Second)`

### Complete Timer Example

```go
type TimerState struct {
    Seconds int
}

type TimerController struct {
    session livetemplate.Session
    mu      sync.Mutex
}

func (c *TimerController) OnConnect(state TimerState, ctx *livetemplate.Context) (TimerState, error) {
    c.mu.Lock()
    c.session = ctx.Session()
    c.mu.Unlock()

    // Start background timer
    go c.runTimer(ctx)
    return state, nil
}

func (c *TimerController) OnDisconnect() {
    c.mu.Lock()
    c.session = nil
    c.mu.Unlock()
}

func (c *TimerController) runTimer(ctx context.Context) {
    ticker := time.NewTicker(time.Second)
    defer ticker.Stop()

    for {
        select {
        case <-ctx.Done():
            return // Connection closed
        case <-ticker.C:
            c.mu.Lock()
            session := c.session
            c.mu.Unlock()

            if session != nil {
                session.TriggerAction("tick", nil)
            }
        }
    }
}

func (c *TimerController) Tick(state TimerState, ctx *livetemplate.Context) (TimerState, error) {
    state.Seconds++
    return state, nil
}

func (c *TimerController) Reset(state TimerState, ctx *livetemplate.Context) (TimerState, error) {
    state.Seconds = 0
    return state, nil
}
```

### When a Server Action Fails

```go
func (c *TimerController) Tick(state TimerState, ctx *livetemplate.Context) (TimerState, error) {
    price, err := c.readPrice()
    if err != nil {
        state.Warning = "The price is old."
        return state, nil // the user sees the warning
    }
    state.Price, state.Warning = price, ""
    return state, nil
}
```

An error that the method returns is only in the server log, because no action of this user caused it. The state and the page stay as they were. So if the user must know it, put a text in the state.

- An error that the page already shows stays, because a server action does not correct the text of the user.
- If the controller has no method with the name, nothing happens.
- If the template has an error with the new state, the page gets [`lvt:error` with the code `render`](error-handling.md#error-in-an-update-from-the-server).

## Common Patterns

### Timer/Tick Updates

Periodic updates (dashboards, live data, countdowns):

```go
func (c *Controller) OnConnect(state State, ctx *livetemplate.Context) (State, error) {
    c.session = ctx.Session()
    go c.runTicker(ctx)
    return state, nil
}

func (c *Controller) runTicker(ctx context.Context) {
    ticker := time.NewTicker(5 * time.Second)
    defer ticker.Stop()

    for {
        select {
        case <-ctx.Done():
            return
        case <-ticker.C:
            if c.session != nil {
                c.session.TriggerAction("refresh", nil)
            }
        }
    }
}

func (c *Controller) Refresh(state State, ctx *livetemplate.Context) (State, error) {
    state.Data = c.fetchLatestData()
    return state, nil
}
```

### Webhook-Triggered Updates

External events pushing updates to users:

```go
// HTTP handler receives webhook from external service
func handleWebhook(w http.ResponseWriter, r *http.Request) {
    var payload WebhookPayload
    json.NewDecoder(r.Body).Decode(&payload)

    // Get session for target user (stored during OnConnect)
    if session := getUserSession(payload.UserID); session != nil {
        session.TriggerAction("notification", map[string]interface{}{
            "message": payload.Message,
            "type":    "webhook",
        })
    }

    w.WriteHeader(http.StatusOK)
}
```

### Welcome Message After Connect

Greet users after page loads:

```go
func (c *AuthController) OnConnect(state AuthState, ctx *livetemplate.Context) (AuthState, error) {
    c.session = ctx.Session()

    if state.IsLoggedIn {
        // Send welcome after short delay (let page render first)
        go func() {
            time.Sleep(500 * time.Millisecond)
            if c.session != nil {
                c.session.TriggerAction("serverWelcome", map[string]interface{}{
                    "message": fmt.Sprintf("Welcome back, %s!", state.Username),
                })
            }
        }()
    }

    return state, nil
}

func (c *AuthController) ServerWelcome(state AuthState, ctx *livetemplate.Context) (AuthState, error) {
    state.WelcomeMessage = ctx.GetString("message")
    return state, nil
}
```

### Background Job Completion

A job kicked off by a user action — an export, a report, a slow upstream call — should use [`Async`](api-reference.md#async) rather than a hand-rolled goroutine. `Async` runs the work off the event loop and re-enters the loop to apply the result:

```go
type ExportState struct {
    ExportStatus string
    DownloadURL  string
}

type ExportController struct{}

func (c *ExportController) StartExport(state ExportState, ctx *livetemplate.Context) (ExportState, error) {
    livetemplate.Async(ctx,
        func(jobCtx context.Context) (ExportResult, error) {
            return performLongRunningExport(jobCtx) // jobCtx is cancelled on disconnect
        },
        func(s ExportState, result ExportResult, err error) (ExportState, error) {
            if err != nil {
                s.ExportStatus = "Failed: " + err.Error()
                return s, nil
            }
            s.ExportStatus = "Complete"
            s.DownloadURL = result.URL
            return s, nil
        },
    )

    state.ExportStatus = "Processing..."
    return state, nil // render #1; the completion render follows automatically
}
```

That is the whole controller. `Async` supplies what the manual version had to build by hand:

| Hand-rolled | Supplied by `Async` |
|---|---|
| `context.WithCancel` + a `cancelExport` field + `OnDisconnect` cleanup | `work` receives a context already bound to the connection's lifetime |
| A `select` on `jobCtx.Done()` before notifying | If the connection closed, `apply` never runs |
| A `session` field, an `OnConnect` to capture it, and a `sync.Mutex` guarding both | `apply` runs on the event loop against the current state |
| `exportComplete` / `exportFailed` actions and their two handler methods | The `err` parameter of `apply` |

**When you still need the manual pattern.** `Async` is one-shot — one `work`, one `apply`. Keep a goroutine plus `TriggerAction` when the job:

- **reports progress repeatedly** (a percentage, a streaming log) rather than completing once;
- **must outlive the connection** — `Async` cancels its work on disconnect, so a job that has to finish server-side regardless needs its own lifetime and should notify through a topic;
- **must go on after a reconnect** with what the last connection stored. See [Recovery contract](#recovery-contract-idempotent-handlers--onconnect-re-spawn).

In those cases capture the session in `OnConnect` under a mutex, cancel from `OnDisconnect`, and check `jobCtx.Done()` before notifying — the shape the table above replaces.

### Following an outside event source with `Stream`

`livetemplate.Stream` feeds events from outside livetemplate into one connection for as long as it stays open: a database change feed, a broker, a file watcher. Call it from `Mount` or an action. This complete app has a `Feed` that any code in the app publishes prices to, and a page that shows them live.

```go
type Price struct {
    Symbol string
    Value  float64
}

// Feed sends each price to every open page. Code outside livetemplate calls
// Publish: a ticker, a webhook, a database change feed.
type Feed struct {
    mu   sync.Mutex
    subs map[chan Price]struct{}
}

func NewFeed() *Feed { return &Feed{subs: map[chan Price]struct{}{}} }

// Subscribe gives one page its own channel and removes it when the page
// closes, which ends ctx.
func (f *Feed) Subscribe(ctx context.Context) (<-chan Price, error) {
    ch := make(chan Price, 16)
    f.mu.Lock()
    f.subs[ch] = struct{}{}
    f.mu.Unlock()
    go func() {
        <-ctx.Done()
        f.mu.Lock()
        delete(f.subs, ch)
        f.mu.Unlock()
    }()
    return ch, nil
}

// Publish sends p to every page. A page whose channel is full misses p
// instead of slowing the others down.
func (f *Feed) Publish(p Price) {
    f.mu.Lock()
    defer f.mu.Unlock()
    for ch := range f.subs {
        select {
        case ch <- p:
        default:
        }
    }
}

type PricesState struct {
    Prices map[string]float64
}

type PricesController struct {
    feed *Feed
}

func (c *PricesController) Mount(s PricesState, ctx *livetemplate.Context) (PricesState, error) {
    livetemplate.Stream(ctx, "prices", c.feed.Subscribe, func(s PricesState, p Price) (PricesState, error) {
        s.Prices[p.Symbol] = p.Value
        return s, nil
    })
    return s, nil
}

func main() {
    tmpl, err := livetemplate.New("prices", livetemplate.WithParseText(
        `<ul>{{range $sym, $v := .Prices}}<li>{{$sym}}: {{$v}}</li>{{end}}</ul>`))
    if err != nil {
        log.Fatal(err)
    }

    feed := NewFeed()
    h := tmpl.Handle(&PricesController{feed: feed},
        livetemplate.AsState(&PricesState{Prices: map[string]float64{}}))
    http.Handle("/prices", h)

    // Anywhere in the app: every open /prices page re-renders.
    go feed.Publish(Price{Symbol: "ACME", Value: 12.5})

    log.Fatal(http.ListenAndServe(":8080", nil))
}
```

`Stream` takes any `func(context.Context) (<-chan E, error)` as its source. Its context ends when the page closes, so the source must unsubscribe and stop sending then, as `Feed.Subscribe` does.

- `subscribe` runs in its own goroutine after the render that called `Stream` reaches the client. livetemplate reads the channel until the connection closes or the channel closes.
- `apply` runs on the connection's event loop for each event, against the current state, and the connection re-renders.
- livetemplate reads the next event only when the event loop has room, so a running stream never drops an event. A slow page slows its own source.
- Starting a key that is already running cancels the old one first. A `Mount` that runs again, on navigate or `handler.Remount`, restarts its stream instead of adding a second one. Events read but not yet applied are discarded, so a source without replay can miss changes during the restart. Load the current data in `Mount` as well.
- On a plain HTTP request there is no connection, so `Stream` does nothing.

### Real-time Notifications (legacy `sync.Map` pattern)

Push notifications from any part of your application.

> **Prefer topic fan-out for this.** The hand-rolled `sync.Map` of `Session`
> handles below predates the topic API and is kept only for the case where you
> genuinely need a specific per-session handle (e.g. to cancel a per-session
> goroutine). To notify a user's connections by ID, subscribe to the user's
> topic in `Mount` and call `handler.Publish(livetemplate.UserTopic(userID), …)`
> — no registry, no `OnConnect`/`OnDisconnect` bookkeeping, no pruning of dead
> handles. See [Fanning out to many sessions](#fanning-out-to-many-sessions-without-a-handle-registry).

```go
// Global session registry (thread-safe)
var userSessions = sync.Map{}

func (c *Controller) OnConnect(state State, ctx *livetemplate.Context) (State, error) {
    c.session = ctx.Session()
    userSessions.Store(ctx.UserID(), c.session)
    return state, nil
}

func (c *Controller) OnDisconnect() {
    userSessions.Delete(c.userID)
    c.session = nil
}

// Call from anywhere in your application
func NotifyUser(userID string, message string) {
    if session, ok := userSessions.Load(userID); ok {
        session.(livetemplate.Session).TriggerAction("notification", map[string]interface{}{
            "message": message,
        })
    }
}
```

### Fanning out to many sessions (without a handle registry)

`Session.TriggerAction` targets **one** session group, so refreshing many
connections at once tempts you to keep a registry of `Session` handles and
iterate it (the pattern above) — which then needs `OnConnect`/`OnDisconnect`
bookkeeping and dead-handle pruning. You don't need any of that. Two calls
compose into a registry-free fan-out:

1. **Join in `Mount`** with `ctx.Subscribe(topic)`. Because it runs in `Mount`,
   the subscription is re-established automatically on reconnect, and it
   [follows a link](pubsub.md#how-long-a-page-has-a-topic) to a different topic.
2. **Fan out from anywhere** with the `LiveHandler.Publish(topic, action, data)`
   returned by `Handle()` — out-of-band (no `Context`), safe from any goroutine.
   Every subscriber re-runs `action` against its own state, exactly like
   `TriggerAction`, and re-renders.

The `action` you publish is a normal controller method — typically a `Refresh`
that reloads shared data into state:

```go
func (c *DashboardController) Refresh(s State, ctx *livetemplate.Context) (State, error) {
    s.Stats = c.store.Snapshot() // re-read the shared source
    return s, nil
}
```

**Per-user (all of one user's tabs) — no configuration:**

```go
func (c *DashboardController) Mount(s State, ctx *livetemplate.Context) (State, error) {
    // ctx.SelfTopic() is the ACL-exempt self-identity topic. For an
    // authenticated user it is livetemplate.UserTopic(ctx.UserID()).
    if err := ctx.Subscribe(ctx.SelfTopic()); err != nil {
        return s, err
    }
    s.Stats = c.store.Snapshot()
    return s, nil
}

// Background goroutine — refresh every tab of one user:
handler.Publish(livetemplate.UserTopic("alice"), "Refresh", nil)
```

**Shared across all viewers (a developer topic) — requires an ACL.** Developer
topics are **deny-all by default**: a connection may only subscribe if you
configure [`WithTopicACL`](pubsub.md#topic-subscribe--publish-api) (or
`WithOpenTopics` in trusted single-tenant tools). This is deliberate — a
developer topic is cross-user, so its ACL is the only boundary.

```go
tmpl := livetemplate.New("dash",
    livetemplate.WithTopicACL(func(topic, userID string, r *http.Request) (bool, error) {
        return topic == "dashboard", nil // authorize the shared topic
    }),
)

func (c *DashboardController) Mount(s State, ctx *livetemplate.Context) (State, error) {
    if err := ctx.Subscribe("dashboard"); err != nil {
        return s, err // surfaces an lvt:error envelope to the client if denied
    }
    s.Stats = c.store.Snapshot()
    return s, nil
}

// Background goroutine — refresh every viewer, in every group:
handler.Publish("dashboard", "Refresh", nil)
```

**Notes:**

- The out-of-band dispatch response is a pure state update: the client receives
  the re-rendered tree with no `meta.action` echo (unlike a client-initiated
  action).
- `Publish` is scoped to one `LiveHandler`'s subscribers. If a shared group
  spans two separate handlers (e.g. a `/home` and a `/board` page backed by
  different controllers), publish on each handler.
- For horizontally scaled (multi-instance) deployments, configure
  [`WithPubSubBroadcaster`](pubsub.md#setup) so topic fan-out crosses instances.

## Thread Safety

Session methods are thread-safe and can be called from any goroutine:

```go
// Safe: Multiple goroutines using session concurrently
go func() { session.TriggerAction("update1", nil) }()
go func() { session.TriggerAction("update2", nil) }()
```

However, you must protect access to the session field itself:

```go
type Controller struct {
    session livetemplate.Session
    mu      sync.Mutex
}

func (c *Controller) OnConnect(state State, ctx *livetemplate.Context) (State, error) {
    c.mu.Lock()
    c.session = ctx.Session()
    c.mu.Unlock()
    return state, nil
}

func (c *Controller) OnDisconnect() {
    c.mu.Lock()
    c.session = nil
    c.mu.Unlock()
}

func (c *Controller) triggerFromBackground() {
    c.mu.Lock()
    session := c.session
    c.mu.Unlock()

    if session != nil {
        session.TriggerAction("update", nil)
    }
}
```

## Security Model

**Session is scoped to the current user only:**

- `TriggerAction()` affects ALL connections for THIS user
- There is no way to target other users
- Prevents unauthorized cross-user actions
- Safe to expose to controller logic

**Why this design?**

- Simpler mental model - "push to myself"
- No accidental cross-user data leaks
- No authorization checks needed in controller code

For cross-user broadcasts (admin announcements, a shared dashboard), use a
developer topic with [`WithTopicACL`](#fanning-out-to-many-sessions-without-a-handle-registry)
— the ACL is the explicit authorization boundary `TriggerAction` deliberately
lacks.

## Multi-Tab/Multi-Device Behavior

When a user has multiple tabs or devices connected:

**Client Action (from Tab 1):**
```
User clicks button in Tab 1
    └─► Tab 1's action method called
        └─► action may call ctx.Publish(ctx.SelfTopic(), "RefreshTodos", nil)
        └─► Tab 1 receives update
        └─► Tab 2, Tab 3 receive the explicit peer action — but only if they Subscribed to ctx.SelfTopic() in Mount
```

> A field tagged [`lvt:"persist,sync"`](session.md#sync-fields-follow-the-sessions-other-tabs) follows the session's other tabs with no code. Every other cross-tab update is explicit and takes two steps: subscribe to `ctx.SelfTopic()` in `Mount` (the ACL-exempt self-identity topic), then call `ctx.Publish(ctx.SelfTopic(), "ActionName", nil)` from the action that changed shared state. A connection that did not subscribe receives no publish.

**Server Action (TriggerAction):**
```
Background job completes
    └─► session.TriggerAction("jobComplete", data)
        └─► ALL tabs receive the action via action method
        └─► ALL tabs are updated simultaneously
```

## Disconnect & Reconnect Contract

`TriggerAction` is **best-effort, not durable.** When a background goroutine
calls `TriggerAction` during a brief WebSocket disconnect (network blip, tab
throttling, cellular handoff), the payload is lost — the framework does not
buffer or replay it. The cookie-bound `groupID` is stable across reconnects,
so the *next* `TriggerAction` after the WebSocket comes back will reach the
user, but the dispatch that fired during the gap is gone.

This is a deliberate design — see the [TriggerAction reconnect-buffering proposal](../proposals/triggeraction-reconnect-buffering.md).

### Detecting the gap

In **single-instance** mode, `TriggerAction` returns the typed sentinel
`ErrSessionDisconnected` when the session has no local connections *and*
the configured broadcaster (if any) does not implement
`pubsub.GroupActionBroadcaster`. A plain `pubsub.Broadcaster` that lacks
the `GroupActionBroadcaster` capability still triggers this sentinel —
the type-assertion gate, not the presence of a broadcaster, is what
matters:

```go
go func() {
    for {
        time.Sleep(tickRate)
        if err := session.TriggerAction("tick", payload); err != nil {
            if errors.Is(err, livetemplate.ErrSessionDisconnected) {
                return // Clean shutdown — session is gone.
            }
            slog.Warn("TriggerAction transient failure", "err", err)
            // continue or return depending on caller policy
        }
    }
}()
```

In **multi-instance** mode (with a broadcaster that implements
`pubsub.GroupActionBroadcaster`), `TriggerAction` returns `nil` even
with zero local connections — the broadcaster may deliver the dispatch
to another instance. A persistent PubSub outage logs publish-failure
warnings but `TriggerAction` keeps returning `nil`, so the error return
is **not** a reliable stop signal under multi-instance deployments.
Goroutines must therefore impose their own lifetime bound.

The simplest pattern is a **self-bounded** goroutine — finite
iterations, no controller state, no `OnDisconnect` coordination
required. The sketch below uses stand-in names (`tickRate`, `payload`);
substitute your concrete tick interval and action data:

```go
func (c *Ctrl) OnConnect(state State, ctx *livetemplate.Context) (State, error) {
    session := ctx.Session() // always non-nil in lifecycle methods; see socket.mount in connection.go
    go func() {
        const maxTicks = 60 // pick a horizon appropriate to the job
        for i := 0; i < maxTicks; i++ {
            time.Sleep(tickRate)
            // In multi-instance mode the error return is not a stop signal
            // (TriggerAction returns nil with zero local connections), but
            // it IS an observability hook for transient pubsub failures.
            // Log at warn level rather than discarding. Single-instance
            // callers MUST check for ErrSessionDisconnected and exit on
            // it — see the example earlier in this section.
            if err := session.TriggerAction("tick", payload); err != nil {
                slog.Warn("TriggerAction failed", "err", err)
            }
        }
    }()
    return state, nil
}
```

For unbounded or externally-cancellable work, the goroutine needs a
`context.CancelFunc` — but **do not** store that cancel on the
controller as a single field. Controllers are singletons (one
`*Controller` serves every session — see
[controller-pattern.md](controller-pattern.md)), so a single `stopWork`
slot is overwritten by the next user's `OnConnect`, and `OnDisconnect()`
has no parameter to identify which session is disconnecting. Cancel
funcs must be keyed by `groupID` (or similar per-session identifier) in
a `sync.Map`, mirroring the `NotificationController` pattern in
[controller-pattern.md](controller-pattern.md). Do **not** pass
`*livetemplate.Context` to the goroutine — that context lives only for
the duration of one action call.

### Recovery contract: idempotent handlers + `OnConnect` re-spawn

Two rules cover the gap:

1. **Push handlers must be idempotent.** A handler that runs once must
   produce the same final state as one that runs twice. The
   [reconnect-during-loading double-fire race documented under Implementation Notes in `patterns.md`](../proposals/patterns.md#implementation-notes-accumulated-from-completed-sessions)
   makes this concrete: if the client disconnects and reconnects while a
   goroutine is still sleeping, two goroutines may race to dispatch — both
   land successfully on the new connection. Idempotent handlers absorb
   this; non-idempotent ones (counter increments, list appends, side
   effects) corrupt state.

2. **Reconnect recovery lives in `OnConnect`.** Persisted state (any field
   tagged `lvt:"persist"`) is restored before `OnConnect` runs on the new
   connection. Use that state to detect "work was in flight when the prior
   connection dropped" and re-spawn.

   **Load-bearing requirement:** the field backing the predicate below
   (`state.InProgress()` in the sketch) **must** carry the `lvt:"persist"`
   tag. Unpersisted fields reset to their zero value on reconnect, so the
   re-spawn guard would never fire — a silent footgun that makes the
   recovery pattern look like it's working in single-render tests but
   silently fail in production.

   ```go
   // Sketch with stand-in names — substitute your concrete state type
   // and predicate (InProgress, runWork, JobID).

   type State struct {
       JobID   string `lvt:"persist"` // identifies the in-flight job
       Loading bool   `lvt:"persist"` // backing field for the predicate below
       // ... other fields ...
   }

   // Both fields above MUST carry lvt:"persist" or this method returns
   // false on every reconnect (Loading would reset to its zero value)
   // and the re-spawn guard never fires.
   func (s State) InProgress() bool { return s.Loading }

   func (c *Ctrl) OnConnect(state State, ctx *livetemplate.Context) (State, error) {
       // Re-spawn whenever state shows in-flight work. On a fresh new-connect,
       // InProgress() is the zero value (false), so this is a no-op. On
       // reconnect, restored persisted state reflects whatever the prior
       // connection committed.
       if !state.InProgress() {
           return state, nil
       }
       // Local capture — the goroutine holds this reference for the duration
       // of the work. No need to store on the controller like the timer
       // examples above; this re-spawn is one-shot per OnConnect call.
       session := ctx.Session()
       // runWork must (a) be idempotent across multiple OnConnect re-spawns
       // (the same JobID may be respawned if the client reconnects mid-flight)
       // and (b) terminate cleanly — either by exiting on
       // ErrSessionDisconnected (single-instance) or by bounding its
       // iteration count (multi-instance). See the canonical goroutine
       // patterns earlier in this section.
       go runWork(session, state.JobID)
       return state, nil
   }
   ```

**Prefer the `state.InProgress()` check in the recipe above over
`ctx.IsReconnect()`.** The state-predicate check covers both fresh
connects and reconnects without needing to disambiguate them, and
sidesteps the subtle helper semantics described below.

`ctx.IsReconnect()` has non-obvious semantics worth knowing if you do
reach for it directly: it returns `true` whenever any persisted state
was restored, **including the normal initial-HTTP-GET → WS flow** — not
only post-blip reconnects. (The framework persists state at the end of
the HTTP-path `Mount` and restores it when the WS opens, so the first
WS `OnConnect` after a fresh page load also sees `IsReconnect() == true`.)
This behavior requires at least one `lvt:"persist"` field on the state
struct; states with no persist fields always produce
`IsReconnect()==false` because there is nothing to restore. Pairing with
`ctx.IsNewConnect()` only distinguishes "brand-new WS session with no
persisted history at all" from "any persisted state was restored" — it
does **not** separate "first WS after page load" from "WS resumed after
a blip," since both have persisted state and so both produce
`IsReconnect()==true, IsNewConnect()==false`. See the [Controller
Pattern reference](controller-pattern.md) for the full semantics.

### When the contract is not enough

If you have a push that genuinely *cannot* be made idempotent (strict
once-only audit log, paid-API result stream, etc.) the implicit contract
is not enough. Open a new issue referencing
[#342](https://github.com/livetemplate/livetemplate/issues/342) and
describing the exact non-idempotency. The
[buffering proposal](../proposals/triggeraction-reconnect-buffering.md)
captures the design sketch for the durable variant that would solve it,
gated on a real use case.

## Distributed Deployments

In multi-instance deployments, `TriggerAction()` automatically publishes to Redis so all instances can update their local connections. See the [PubSub Reference](pubsub.md) for setup, channel schema, and subscription lifecycle.

## See Also

- [Controller+State Pattern](controller-pattern.md) - Core architecture pattern
- [Session Reference](session.md) - Session stores and connection management
- [Authentication Reference](authentication.md) - User identification and custom authenticators
- [PubSub Reference](pubsub.md#topic-subscribe--publish-api) - Topic grammar, ACL, and out-of-band `handler.Publish`
- [Scaling Guide](../guides/SCALING.md) - Horizontal scaling with Redis
