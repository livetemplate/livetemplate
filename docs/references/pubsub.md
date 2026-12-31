# PubSub Reference

Cross-instance messaging for horizontally scaled deployments.

For server-initiated actions, see [Server Actions](server-actions.md). For scaling tiers and Redis configuration, see [Scaling Guide](../guides/SCALING.md).

## Overview

In a single-instance deployment, all WebSocket connections live in the same process. State changes and `ctx.Publish` peer fan-out are delivered directly via the in-memory connection registry.

In multi-instance deployments, a user's connections may be spread across different servers. The `pubsub` package provides cross-instance messaging via Redis Pub/Sub so that `ctx.Publish` calls, group updates, and server actions reach all relevant connections regardless of which instance they're on.

**When you need it:** Any deployment with 2+ application instances behind a load balancer.

## Setup

```go
import (
    "time"

    "github.com/livetemplate/livetemplate"
    "github.com/livetemplate/livetemplate/pubsub"
    "github.com/redis/go-redis/v9"
)

client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})

broadcaster := pubsub.NewRedisBroadcaster(client,
    pubsub.WithReconnectDelay(5*time.Second),
)
defer broadcaster.Close()

tmpl := livetemplate.New("app",
    livetemplate.WithPubSubBroadcaster(broadcaster),
)
```

With PubSub configured, `TriggerAction()` automatically publishes to Redis so all instances can update their local connections for the user:

```go
// Instance 1: User connects here
session.TriggerAction("update", nil)

// Instance 2: If user has tabs here, they also receive the update
// (Happens transparently via Redis PubSub)
```

No code changes needed in your controllers.

## Broadcaster Interface

The core interface that all broadcaster implementations must satisfy:

```go
type Broadcaster interface {
    PublishServerAction(userID string, action string, data map[string]interface{}) error
    Start() error
    RegisterServerActionHandler(handler ServerActionHandler) error
    Close() error
}
```

`Handle` calls `Start` once. It connects to Redis and waits for the answer. If Redis is unreachable, `Start` returns an error after the `DialTimeout` of the client (5 seconds by default). The app then works, but messages from other instances do not reach its pages.

`RedisBroadcaster` is the built-in implementation using Redis Pub/Sub.

## DynamicSubscriber Interface

An optional interface for broadcasters that support per-scope channel subscriptions:

```go
type DynamicSubscriber interface {
    SubscribeToServerAction(userID string) error
    UnsubscribeFromServerAction(userID string) error
}
```

`RedisBroadcaster` implements both `Broadcaster` and `DynamicSubscriber`.

**How it works:** During WebSocket connection setup, the handler type-asserts the broadcaster:

```go
if ds, ok := broadcaster.(pubsub.DynamicSubscriber); ok {
    ds.SubscribeToServerAction(userID)
}
```

This happens automatically — no application code needed. If the broadcaster doesn't implement `DynamicSubscriber` (e.g., a custom implementation that handles channel management differently), the assertion returns false and subscriptions are skipped.

## KeySharer Interface

An optional interface for broadcasters that give all instances one secret. Core uses it for [Direct uploads](uploads.md#direct--browser-uploads-straight-to-cloud-storage) without a WebSocket, so that such an upload can end on a different instance than the one where it started:

```go
type KeySharer interface {
    SharedKey(ctx context.Context, mine []byte) ([]byte, error)
}
```

`SharedKey` returns the secret that all instances share. If there is none yet, it stores `mine` and returns it. If two instances call it at the same moment, both must get the same secret. The secret must have 32 bytes or more.

`RedisBroadcaster` keeps the secret in the key `livetemplate:secret`, without an end time. Core asks for it only if an upload field has the mode Direct. If Redis is away, each instance uses a secret of its own and asks again later, at most each 10 seconds. An instance also accepts the last two secrets of before, so a change of the key does not stop the uploads that run.

Whoever can read this key can make an address that core accepts, so protect Redis as you protect your sessions there. To change the secret, stop all instances, delete the key, and start them again. A Direct upload without a WebSocket that runs at that time must start again.

## What an Instance Can Send

Each message has an action and its data, never a finished page. The instance that gets it runs the action for each connection of that group, user or topic, so each page shows its own state.

| Method | Scope | Use Case |
|--------|-------|----------|
| `PublishServerAction(userID, action, data)` | User's action handler | Server-initiated actions |
| `PublishGroupAction(groupID, action, data)` | Group's action handler | Cross-instance fan-out backing `Session.TriggerAction` — invoked by `localSession.TriggerAction` for server-initiated actions, independent of any user-level Publish |
| `PublishToTopic(topic, action, data)` | Topic subscribers | Cross-instance leg of `ctx.Publish` / `handler.Publish` — relayed only for topics the local instance has subscribers for, exact-match `SUBSCRIBE` or wildcard `PSUBSCRIBE` |

`GroupActionMessage` is used by `Session.TriggerAction` for cross-instance delivery of server-initiated actions (the `(groupID, action, data)` triple is mirrored verbatim). Unlike `ServerActionMessage` (user-scoped), it targets all connections in a session group. Each receiving instance dispatches the action on local connections via their event loop. `ctx.Publish` and `handler.Publish` ride a parallel `TopicActionMessage` channel (`PublishToTopic`) — the wire carries a `Topic` field on the envelope, the `Seq` field provides per-instance monotonic ordering, and a bounded in-process `(instanceID, seq)` seen-ring deduplicates the SUBSCRIBE+PSUBSCRIBE double-fire for cross-instance wildcard topics.

## Redis Channel Schema

Each scope maps to a dedicated Redis Pub/Sub channel:

| Channel Pattern | Scope | Description |
|----------------|-------|-------------|
| `livetemplate:start` | None | All instances subscribe at startup, to see that Redis answers. No instance publishes to it |
| `livetemplate:action:user:{userID}` | ServerAction | Subscribed when an authenticated user connects |
| `livetemplate:groupaction:group:{groupID}` | GroupAction | Subscribed when a connection joins a group |
| `livetemplate:topic:{topic}` | Topic | Subscribed when a connection subscribes to the topic |

Per-scope channels provide **transport-level data isolation**: an instance only receives messages for groups and users it has active connections for.

## Subscription Lifecycle

### On WebSocket Connect

When a WebSocket connection is established, the handler automatically subscribes to the relevant Redis channels:

1. **Group action channel** — always (every connection has a groupID)
2. **Server action channel** — if authenticated (userID is non-empty)

### Deduplication

Multiple connections can share the same groupID (e.g., multiple tabs in the same browser session) or userID (e.g., multiple devices). The `subscribedChannels` map inside `RedisBroadcaster` tracks active subscriptions and prevents duplicate Redis `SUBSCRIBE` calls. Calling `SubscribeToGroupAction("g1")` ten times results in only one Redis subscription.

### Reconnect Replay

If the Redis connection drops, `RedisBroadcaster` automatically reconnects and replays all tracked subscriptions atomically. The `subscribedChannels` map serves double duty: dedup during normal operation, and replay source during reconnection.

### On WebSocket Disconnect

`subscribedChannels` counts the connections of each channel. When the last connection of a group or user disconnects, the instance sends `UNSUBSCRIBE` to Redis.

## Data Isolation

LiveTemplate uses two independent isolation models:

### Session Isolation (State Boundaries)

Handled by the session store and connection registry. All connections with the same `groupID` share the same state instance. Different groups have completely separate state. This is unaffected by pubsub. See [Multi-Session Isolation](../design/multi-session-isolation.md) for details.

### Message Routing Isolation (PubSub)

Handled by per-scope Redis channels and application-layer filtering. Two layers provide defense-in-depth:

| Layer | Mechanism | Protects Against |
|-------|-----------|-----------------|
| **Transport** | Per-scope Redis channels | Instance only receives messages for its active groups/users. Limits exposure in memory dumps, debug logs, and telemetry. |
| **Application** | `registry.GetByGroup()` / `GetByUser()` exact-match lookups | Only connections belonging to the target group/user receive the message. Prevents delivery to wrong connections. |

Neither layer alone is sufficient. Transport isolation limits what data *reaches* a process. Application filtering limits what data *leaves* a process to end users.

## Topic Subscribe / Publish API

A `lvt:"persist,sync"` field reaches the session's other tabs on every instance with no `Subscribe` or `Publish`: see [Session Reference](session.md#sync-fields-follow-the-sessions-other-tabs). For everything else, `ctx.Subscribe(topic)` opts the calling connection into a topic; `ctx.Publish(topic, action, data)` fans out a named action to every connection subscribed to that topic. The complete primer is in the [Controller+State Pattern reference](controller-pattern.md#cross-tab-updates-with-subscribe--publish); what follows is the wire-level and operator contract.

### Topic Grammar

Two namespaces, each with its own validator:

- **Reserved namespace** (`lvt:` prefix) — the framework owns these. `Subscribe` accepts a reserved-namespace topic only on **exact equality** to the caller's `SelfTopic()`; any other `lvt:` string is rejected (anti-spoof). `SelfTopic()` itself resolves to `lvt:session:<groupID>` and is ACL-exempt.
- **Developer namespace** (everything else) — segments matching `[a-zA-Z0-9_-]+` or the literal `*`, separated by `/`. Examples: `room/lobby`, `room/*/log`, `*/alice`. Single-segment and multi-segment wildcards are both supported. Developer topics run through `WithTopicACL` and are deny-by-default.

**Patterns are Subscribe-only.** Wildcards (`*` segments) can be passed to `Subscribe` to receive any matching concrete topic, but `Publish("room/*", ...)` is a hard error: the matcher would have no concrete topic to fan out to. The runtime rejects pattern-Publishes with a clean error rather than silently swallowing them.

### How Long a Page Has a Topic

After a link from room 1 to room 2, the page has only the news of room 2. `Mount` needs no `Unsubscribe` for this:

```go
func (c *RoomController) Mount(s RoomState, ctx *livetemplate.Context) (RoomState, error) {
    s.Room = ctx.GetString("room")
    if err := ctx.Subscribe("room/" + s.Room); err != nil {
        return s, err
    }
    // load the room
    return s, nil
}
```

`Mount` also runs again after a `Changed`, a `Remount` or a tab sync. For each of these runs, the rules are:

| In this `Mount` | What happens |
| --- | --- |
| The same call of `Subscribe` asks for a different topic | The page gets the new topic, and then leaves the old one |
| The same call asks for the same topic | Nothing changes, and no message gets lost |
| The call does not run | Its topic stays |
| `Mount` returns an error | The topics stay as they were before this `Mount` |
| `TopicACL` refuses a topic that the page has | The page loses it, also if `Mount` ignores the error |

A call that does not run changes nothing, because an app can subscribe one time only, for example behind `if !s.Joined`. So if an address of the same page has no room, leave the last one:

```go
room := ctx.GetString("room")
if room == "" && s.Room != "" {
    ctx.Unsubscribe("room/" + s.Room)
}
```

If an `if` and its `else` each have their own call, the topic of the other branch stays. Choose the topic first, and then call `Subscribe` one time.

A call in a loop asks for all its topics together. If the loop runs zero times, its topics stay.

A topic from an action, from `OnConnect` or from an `Async` that ends after `Mount` stays until `Unsubscribe` or until the connection ends. This is also so if `Mount` asked for the same topic. A new connection starts with the topics of its own `Mount` and `OnConnect`.

If a message waits while the page leaves its topic, the page does not get it.

### Cross-Instance Exactly-Once

Cross-instance topic delivery rides Redis. Two ordering / dedup constraints to know about:

- **`Seq` is monotonic per-instance, not per-Type.** A single counter increments on every `GroupActionMessage` emit (both group-action and topic flows), so the seen-ring keys on `(instanceID, seq)` without assuming contiguity per message type.
- **`seq == 0` ⇒ pre-upgrade sender.** A rolling-upgrade instance running pre-Phase-2 code omits the `Seq` field (JSON unmarshal → 0); the seen-ring **bypasses dedup** when `seq == 0` (process unconditionally). A pre-Phase-2 instance has no topic `PSUBSCRIBE`, hence no double-fire, so unconditional processing is correct. A naive `(instanceID, 0)` key would collapse all-but-one of an old instance's messages — the bypass exists precisely to prevent that.
- **Redis `*` spans `/`.** PSUBSCRIBE over-delivers (e.g. `room/*` matches `room/alice/log` at the Redis level). The framework re-applies the strict whole-segment `segmentMatch` in `handleTopicActionMessage` before dispatching to local subscribers — transparent to controllers, but the reason cross-instance wildcard topics are exactly-once.

### Client Error Envelope (`lvt:error`)

A controller that propagates a `*TopicForbiddenError` from `Mount` on the WS-connect path causes the server to:

1. Send a wire-level error envelope: `{"type":"error","code":"topic_forbidden","topic":"<denied topic>"}`
2. Log a structured `slog.Warn` (`"Mount Subscribe denied by topic ACL; surfaced to client, connection kept open"`) with the topic + error attributes
3. Adopt the controller's returned `newState` and **fall through to the shared success-path lifecycle** — `saveFields`, `OnConnect`, drain pending publishes, send initial tree. The WS stays open and functional; no auto-reconnect storm

The TypeScript client (`@livetemplate/client` v0.9.0+) sees the envelope as an error message (`state/decode.ts`) and dispatches a `CustomEvent` on the `[data-lvt-id]` wrapper element:

```ts
new CustomEvent("lvt:error", {
  detail: { code: "topic_forbidden", topic: "<denied topic>" },
  bubbles: false,
});
```

**Listening from application code.** Because the event does not bubble, listeners must register on the wrapper directly — or use a capture-phase listener on `document`/`window` to observe wrapper-targeted events without attaching per-wrapper:

```js
// Capture phase observes the dispatch on the wrapper even though bubbles:false.
document.addEventListener("lvt:error", (event) => {
  const { code, topic } = event.detail;
  if (code === "topic_forbidden") {
    // Render a toast, route to a fallback page, etc.
  }
}, true); // <-- capture: true
```

**Two `lvt:error` events share the name by design — they never collide.** The form-lifecycle manager (`state/form-lifecycle-manager.ts`) also dispatches a `lvt:error` event, but with a *different target* (the `<form>` element, not the wrapper) and a *different detail shape* (`ResponseMetadata`, not `{code, topic}`). Both are non-bubbling, so each event is observable only by listeners attached to its specific target (or in capture phase, observable on the path to that target). A `grep lvt:error` across application code will surface both call sites; verify the listener's target before treating one as the other.

**Envelope is emitted only on propagated error.** A controller that swallows the denied Subscribe — `_ = ctx.Subscribe("denied"); return s, nil` — produces **no envelope**, no Warn, no `lvt:error`. The propagation is the signal.

**Over HTTP, a refused topic gives the status 403.** The text is "Forbidden", and the log has a warning with the topic. This is so for a page load, a form, an action over HTTP and the JSON request of the client. An error or a panic in `TopicACL` gives the status 500, because it says nothing about the right of the user. An error that wraps `ErrTopicForbidden` is a refusal. See [Subscribing to ACL-Gated Developer Topics](controller-pattern.md#subscribing-to-acl-gated-developer-topics).

### Out-of-Band `handler.Publish`

`Template.Handle()` returns a `LiveHandler` with its own `Publish(topic, action, data)` method — the trusted-server-code analogue of `ctx.Publish`. Used to push topic-scoped fan-outs from outside an action handler (cron jobs, webhook handlers, in-process queues).

**No symmetry-collision warning.** `ctx.Publish` runs a `slog.Warn` when the published action name collides with a client-wired action (the dispatch-symmetry hazard — see the proposal §"Design constraints"). `handler.Publish` deliberately **does not** emit the same warning: there is no per-Context template binding to resolve the wired-name set against, the caller is trusted server code, and the parser-derived wired-action set is template-scoped while `handler.Publish` is global. Documented as a deliberate gap, not a missed case.

### `handler.Remount(topic)`

`Remount` runs `Mount` again on every connection subscribed to `topic`, locally and cross-instance, and sends each its diff. Use it when data that `Mount` loads changed outside livetemplate, for example in a database hook. The loading code then lives in `Mount` alone, with no separate refresh action:

```go
app.OnRecordAfterUpdateSuccess("todos").BindFunc(func(e *core.RecordEvent) error {
    _ = handler.Remount(livetemplate.UserTopic(e.Record.GetString("owner")))
    return e.Next()
})
```

`Mount` sees `ctx.Action() == ""`, the connection's original connect kind, and the query params of its latest connect or navigate. If `Mount` returns an error, it is logged, the connection keeps its current state, and its streams keep running. The same topic rules as `Publish` apply.

A `Subscribe` in the re-run `Mount` passes a topic ACL the connection's WebSocket upgrade request, as on connect, so a `Mount` that joins a developer topic works the same on a remount. The request is the one from connect time, so its cookies and headers can be older than the user's current credentials.

Cross-instance, a `__close__` or `__remount__` message from the broadcaster is trusted, so only your app instances may write to its Redis channels.

If the dispatch queue of a busy page is full, the page still gets the last remount. `Remount` never blocks its caller.

### `Changed` on several servers

With `WithPubSubBroadcaster`, a [`Changed`](controller-pattern.md#run-mount-again-when-data-changes) on one server also reaches the pages of the other servers. The message has the set, the field names and a hash of each value. It goes over the topic `lvt:changed`. A hash of a short value is easy to guess, so keep Redis private.

`Changed` does not wait for Redis, because a goroutine sends the changes in their order. If a server cannot publish, it logs an error and tries again, at most 30 s apart. Then each waiting page of the other servers runs `Mount`. This is also so if more than 1,000 changes wait. `Shutdown` waits for the changes that are on their way.

When Redis confirms this channel again after a new connection, each page that waits for changes runs `Mount`. A program without a LiveTemplate handler cannot send a change.

### `handler.Close(topic, reason)`

`Close` ends every connection subscribed to `topic`, locally and cross-instance. For a user topic (`livetemplate.UserTopic(id)`), it also ends every connection signed in as that user, so a page does not have to subscribe to be signed out. Each gets a close frame with code `livetemplate.WSCloseByServer` (4000) and `reason`. The server closes the socket itself 500ms later, so a client that ignores the frame cannot keep the session. A browser that still has not taken its earlier messages 5 seconds after that loses the connection without the frame. `Publish` and `Remount` on a user topic still reach only the pages that subscribed. Use it after a password change or a revoked session:

```go
handler.Close(livetemplate.UserTopic(userID), "signed out")
```

If a user signs out in an action, use [`ctx.EndSession()`](session.md#the-end-of-a-session) in its place. It ends the session of this browser only, and it also removes the stored fields. Its close code is `livetemplate.WSCloseSessionEnded` (4001), and the client then loads the page again.

The client reconnects, and the new connection runs the `Authenticator` again, so a revoked user comes back signed out. `Close` never goes through a connection's dispatch queue, so it does not wait for a busy page. It returns an error when the broadcaster cannot reach other instances.

With a broadcaster, each instance subscribes to one Redis channel for each signed-in user it serves, so that a `Close` from another instance reaches them. A `Close` sent while a page is still connecting on another instance can miss it, because Redis does not keep messages for a channel before its subscribe lands. If that subscribe fails, the instance logs an error and its pages for that user miss a `Close` from other instances.

## Operator Contracts

Two failure modes operators need to know about, neither of which is a code-change item — both surface in logs only:

**If `Start` fails in `Handle()`, the instance gets no messages from other instances until it restarts.** It serves HTTP and WebSocket, and its own messages reach the others when Redis is back. The log has a warning with `Pub/sub subscriber failed - cross-instance dispatch disabled`. With more than one instance, make it an alarm.

A broadcaster serves one `Handle()`. A second `Handle()` with the same broadcaster logs `Pub/sub subscriber failed` too, and gets no messages from other instances. Give each `Handle()` its own broadcaster.

**`Publish` and `Session.TriggerAction` never wait for a busy page.** Each page has a queue for 16 actions. If it is full, the page keeps only the last call of each action, and runs it when there is room. So a page always gets the newest value, for example of a progress bar. The calls between are dropped and counted in `livetemplate_websocket_dispatch_dropped_total`. If each call must count, keep the data in your store and let the action read it.

## Troubleshooting

**Messages not received cross-instance:**
- Verify `WithPubSubBroadcaster(broadcaster)` is configured
- Check Redis connectivity from all instances
- Confirm instances use the same Redis server/cluster

**Subscriptions lost after Redis reconnection:**
- Should auto-recover via reconnect replay. Check logs for `"Reconnected successfully"` with `dynamic_channels` count.
- If `dynamic_channels=0`, subscriptions were never established — verify WebSocket connections are being set up correctly.

**High Redis Pub/Sub memory:**
- Each instance subscribes only to channels for its active groups/users
- Count the instances that listen with `redis-cli pubsub numsub livetemplate:start`
- List the channels in use with `redis-cli pubsub channels 'livetemplate:*'`

## See Also

- [Server Actions Reference](server-actions.md) — `TriggerAction` API
- [Session Reference](session.md) — Session stores and connection management
- [Multi-Session Isolation](../design/multi-session-isolation.md) — State isolation model
- [Scaling Guide](../guides/SCALING.md) — Redis configuration and scaling tiers
- [Configuration Reference](CONFIGURATION.md) — Environment variables and WebSocket settings
