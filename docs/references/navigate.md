# Navigate Action Reference

The `__navigate__` action is a reserved WebSocket-only message that re-runs `Mount` with new query parameters on the **same** WebSocket connection — no reconnect, no full-page reload. It powers in-handler SPA-style navigation (search filters, tab switches, faceted browse) without giving up the LiveTemplate session, the cached statics, or the open WS pipe.

This page is the invariant catalogue (issue #349). It documents what `__navigate__` does, when the client emits it, and the rules a controller must satisfy to behave correctly under it.

---

## What `__navigate__` Does

When the server receives `{action: "__navigate__", data: {<query params>}}` over a session's WebSocket:

1. The event loop bypasses `DispatchWithState` (the normal action router).
2. It treats `msg.Data` as the new query string and re-invokes `Mount` with that data.
3. The render that follows is a tree **update**, not a full render — the client already has statics cached, so only the changed dynamic slots travel over the wire.
4. Flash messages set with `SetFlash` survive the navigate by default; only `ClearFlash(key)` or `ClearAllFlash()` removes them. (See "Flash interaction" below.)

The reserved constant lives at `livetemplate/action.go` — grep `actionNavigate = "__navigate__"`. There is **no controller method named `__navigate__`**, and adding one is not how you customize navigation behavior. Mount is the customization point.

---

## When the Client Emits It

The TypeScript client emits `__navigate__` from `client/dom/link-interceptor.ts`. The cases:

| Trigger | Condition | What gets sent |
|---|---|---|
| A click on a link | The same path, a different query, and an open WebSocket | `{action: "__navigate__", data: <new query params>}`. Then the client adds the address to the history |
| A click on a link | The address that the page shows, without `#`, and an open WebSocket | The same message, so `Mount` runs again. The history gets no new entry |
| Back or Forward | A different query | Nothing. The client loads the page again. If only the part after `#` changes, the page stays |
| A link to a different path, or no open WebSocket | Any | Nothing. The browser loads the page |
| Any link, clicked with Ctrl, Cmd, Shift or Alt, or not with the first button | Any | Nothing. The browser opens a tab or a window |
| A click that a script of the page cancelled | Any | Nothing |
| A link to a different origin, or with `target="_blank"`, `download` or `lvt-nav:no-intercept` | Any | Nothing. The browser follows the link |

### Back and Forward

Back to a different query of the same path loads the page with `location.reload()`, with and without a WebSocket. The state of the open page can have more than the new address says. For example, a `Mount` that sets `Filter` only if the address has it would keep the old filter. The open page can also be of a user who signed out in a different tab.

The page keeps its scroll position. If the address has a part after `#`, the page shows this part. Typed text and open dialogs go away, and `IsInitialMount()` is true. If a save waits for its answer, the client first waits for it, for at most 1 second.

An app that is embedded in a different page (`embedded: true`) does nothing at Back.

Back to a page that is the answer to a form does not send the form again. At its start, the client makes the entry in the history one of a GET. So the reload button there also loads the page with GET.

**A script of your page can work against Back.** If it adds a query with `history.pushState` at each load, Back never leaves the page. If it writes a different query at each load and then changes the part after `#`, the page loads without end. To prevent both, use `history.replaceState` with a fixed value.

### A link to a different path

The browser loads the page at the click, so its scripts run. Back shows the old page with the typed text and the scroll position, if the browser kept it.

A page without LiveTemplate can come back this way with the data of the user before, after a sign-in or a sign-out. To prevent this, send `Cache-Control: no-store` with each private page.

If a save still waits for its answer, the client holds the link for at most 1 second. The next page then has the saved text. It does the same for an action over HTTP.

**A browser or a script of your app can load a page before the user opens it,** and perhaps nobody opens it. For example, a speculation rule of your app does this. Such a request has the header `Sec-Purpose: prefetch`. Core answers it with the status 503 before `Mount` runs, and the browser then loads the page when the user opens it. In a log, this 503 is no error. So such a rule does not make a LiveTemplate page faster.

The answer has `Cache-Control: no-store` and `Vary: Sec-Purpose`. So the browser asks again at the click, also if a middleware writes a different `Cache-Control` after core. A middleware that writes `Vary` must add its value and keep the one of core. Else the browser can show the 503 at the click.

If a proxy removes the headers `Sec-Purpose` or `Sec-Fetch-Dest`, LiveTemplate cannot see that a request is early. The same is true for a prerendered page over plain HTTP, but not on `localhost`. The page can then show the user from before for a moment, until it connects. To prevent this, let the proxy pass both headers, and use HTTPS.

Older browsers send a different header or none, so a link must not change data. Use a form with `method="post"`.

A page of your app without LiveTemplate can still load early. If your own speculation rule loads it before a sign-in, the browser can show this old page after the sign-in. To prevent this, leave pages with user data out of the rule, or answer `Sec-Purpose: prefetch` with 503 there too.

If the browser prerenders a page without LiveTemplate, a LiveTemplate page in an `<iframe>` of it still loads, and its `Mount` runs.

---

## What the Controller Must Do

### Mount must be safe to re-run

Mount runs on every HTTP request, every WS connect, AND every `__navigate__`. Crucially, **inside Mount, a `__navigate__` re-run is indistinguishable from a connect-time Mount** — the dispatch loop deliberately rebinds `ctx.Action()` to `""` for navigate so handlers don't have to special-case it. (Grep `mount.go` for `WithAction("") // ctx.Action()=="" matches connect-time Mount`.)

That means the standard `if ctx.Action() == "" { ... }` guard from the controller-pattern docs filters out form POSTs but does **not** filter out navigate re-mounts — it still fires on each `__navigate__`. There are two ways to handle one-time side effects (analytics page-view, audit log, expensive bootstrap):

**Preferred — `ctx.IsInitialMount()`:** Returns true only for the initial HTTP GET, false for WS new-connects, reconnects, *and* `__navigate__` re-mounts (which dispatch through the WS event loop as an action, not as a GET). Side effects fire exactly once per initial page load:

```go
func (c *Controller) Mount(state State, ctx *livetemplate.Context) (State, error) {
    if ctx.IsInitialMount() {
        c.analytics.TrackPageView(ctx.UserID())
    }
    state.Filter = ctx.GetString("filter")
    return state, nil
}
```

**Fallback — `ctx.Action() == ""` + persist flag:** If you still use the older idiom (which is true for GETs, WS connects, *and* navigate re-mounts), gate side effects on per-session state so they don't fire repeatedly:

```go
if ctx.Action() == "" && !state.PageViewTracked {
    c.analytics.TrackPageView(ctx.UserID())
    state.PageViewTracked = true
}
```

**`ConnectKind` behavior during navigate re-mounts:** The connection remembers the connect kind it was given when the WebSocket connected, and the dispatch loop sets it on the Context of every `__navigate__` re-mount. (Grep `mount.go` for `WithConnectKind(connSt.connectKind)`.) So inside a navigate re-mount:

- `ctx.IsInitialMount()` is always **false** (the GET fired earlier, with a different Context).
- `ctx.IsNewConnect()` reflects the *original* WS connect-time classification — true if no stored fields were found for this path when the WS connected, false otherwise.
- `ctx.IsReconnect()` likewise reflects the original WS classification — true if state was restored when the WS first connected.

Only `IsInitialMount()` is guaranteed false inside a navigate re-mount; the other two helpers report the underlying WS's connect-kind, not a navigate-specific value.

### Subscribe in each Mount

If `Mount` calls `ctx.Subscribe("room/" + room)`, the page follows the link to its new room and leaves the old one. If the new address has no room, call `Unsubscribe`. See [How Long a Page Has a Topic](pubsub.md#how-long-a-page-has-a-topic).

### Read query params from `ctx`

Inside Mount, `ctx.GetString("filter")` and friends return whatever was in `msg.Data` for a `__navigate__`, or the URL query for the initial GET. Same call site, same data shape — your Mount code does not need to branch on "am I initial vs. navigate."

### Don't touch the URL yourself

The client owns `pushState`. Mount must not redirect or rewrite paths in response to a `__navigate__` — doing so will desynchronize the browser URL from the server-side state. If you need to deny a navigation, return an error from Mount; the client surfaces it without committing the URL change.

---

## Flash Interaction

PR #344 paired `__navigate__` with a "persist-until-cleared" flash lifecycle. The rules:

- `ctx.SetFlash(key, msg)` — flash persists across renders, including across `__navigate__` re-mounts, until explicitly cleared.
- `ctx.SetFlash(key, msg, livetemplate.FlashExpiry(5*time.Second))` — flash auto-expires after the duration even if not cleared.
- `ctx.ClearFlash(key)` — removes a single keyed flash.
- A bulk `ClearAllFlash()` API is proposed in [issue #345](https://github.com/livetemplate/livetemplate/issues/345) but has not landed — until then, clear keys individually.

The "cleared after one render" semantics from older versions are gone. If you want one-shot flash-after-action, call `ClearFlash` at the top of the handler that consumes it (typically in Mount when the relevant query param disappears).

---

## What Travels Over the Wire

Because the client has the statics cached from the initial render, a `__navigate__` response is a tree **update** — only the changed dynamic slots ship. The shape is identical to any other action's update payload. No special framing, no per-page bundle.

For a counter-template-sized handler (two slots: `Selected`, `MountCount`), the navigate update is on the order of 10-20 bytes. For a search-results handler (item list), it's roughly the bytes of the item list, with the surrounding chrome (header, filter UI, footer) shipped only once at first connect.

---

## Verification

The test that proves this is `TestNavigateActionReMountsWithNewQueryData` in `navigate_test.go`. It:

1. Connects a WebSocket with `?s=alpha`.
2. Confirms the rendered tree shows `state.Selected == "alpha"` and `MountCount == 1`.
3. Sends `{action: "__navigate__", data: {s: "beta"}}` over the same WS.
4. Confirms the next render flips `Selected` to `"beta"` and bumps `MountCount` to `2` — proving Mount re-ran without any reconnect.

Browser-level chromedp tests live in the lvt repo at `e2e/livetemplate_core_test.go` per the [test strategy](../../CLAUDE.md). Both layers must stay green.

---

## Related: the `__ping__` reserved action (liveness heartbeat)

`__ping__` is another reserved WebSocket-only action. A client sends
`{action: "__ping__"}` and the server replies with exactly `{"pong":true}` —
a bare liveness reply, **not** an `UpdateResponse` (no `tree`, no `meta`). The
goroutine that reads the WebSocket sends it, so the pong also comes while an action
or `Mount` runs. A ping runs no action and changes no state.

If more than one message of the browser waits for a slow action, the server cannot
read a ping. It then sends a pong each second without one.

A ping does not count for `WithMessageRateLimit`. Many pings at once can get one
pong. A ping of more than 256 bytes is handled as an action is: it waits for its turn,
and it counts for the limit.

It exists because browsers cannot send WebSocket ping *control frames* from JS,
so a client that wants to detect a dead — or **zombie** (still reports `OPEN`
while its TCP is gone, firing no `close` event, a documented mobile behaviour) —
socket needs an app-level round-trip: it pings on a timer and treats a missing
pong as a dead socket, then reconnects.

A client of your own must ignore `{"pong":true}`, also if it sends no ping. A pong
can arrive before the first tree. The client half lives in the separate [`client`](https://github.com/livetemplate/client)
repo (`data-lvt-heartbeat-ms`).

## Related: the `__full__` reserved action

A client sends `{action: "__full__"}` when it could not apply an update. The server answers with the full
page, and runs neither an action nor `Mount`. See
[A Change That Does Not Fit](../specifications/tree-update-specification.md#29-a-change-that-does-not-fit).

---

## See Also

- [Controller+State Pattern](controller-pattern.md) — Mount-time conventions
- [Client Attributes](client-attributes.md) — `lvt-nav:no-intercept` opt-out
- [Standard HTML Reactivity](../guides/standard-html-reactivity.md) — Why navigation is a Tier 1 concern
- [PR #344](https://github.com/livetemplate/livetemplate/pull/344) — Original implementation
- Follow-up issues: [#345](https://github.com/livetemplate/livetemplate/issues/345) (`ClearAllFlash`), [#346](https://github.com/livetemplate/livetemplate/issues/346) (peer-fan-out inside `Mount` on navigate — see `ctx.Publish` to `SelfTopic()`), [#347](https://github.com/livetemplate/livetemplate/issues/347), [#348](https://github.com/livetemplate/livetemplate/issues/348)
