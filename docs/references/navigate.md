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
| Back or Forward | The same path as before, a different query, and an open WebSocket | The same message |
| A link to a different path, or no open WebSocket | Any | Nothing. The browser loads the page |
| Any link, clicked with Ctrl, Cmd, Shift or Alt, or not with the first button | Any | Nothing. The browser opens a tab or a window |
| A click that a script of the page cancelled | Any | Nothing |
| A link to a different origin, or with `target="_blank"`, `download` or `lvt-nav:no-intercept` | Any | Nothing. The browser follows the link |

The popstate path matters: when a user hits Back, the browser updates `window.location` first and then fires the event. The link interceptor stores the previous URL on each push so the popstate handler can compare against the right "before" URL.

### A link to a different path

The browser loads the page in the usual way, so its scripts run. Back shows the old page with the typed text and the scroll position, if the browser kept it.

To make this fast, the client lets the browser fetch the page when the mouse button goes down, about 0.1 seconds before the click. The client uses a speculation rule for this (`<script type="speculationrules">`). Chrome and Edge know it, on `https` and on `localhost`. Every other browser loads the page at the click.

**`Mount` can run for a page that nobody opens.** A user can press the button and then move away. On a phone, a scroll that starts on a link also counts as a press. So a link must not change data by GET. Use a form with `method="post"`.

The browser does not fetch these links early:

- a link with `rel="nofollow"`, `download`, `target`, `data-confirm` or `onclick`
- a link with `lvt-nav:no-intercept`, or inside an element with it
- an address with `logout`, `signout`, `log-out` or `sign-out`

If your app signs out with a different link, for example `/bye`, give it `rel="nofollow"`:

```html
<a href="/bye" rel="nofollow">Sign out</a>
```

**The browser uses a fetched page for one click.** It is the click that ends the press. If the press ends in a different way, the client removes its rule, and the browser forgets the page. So a form, a script, the keyboard or a new tab after that shows a new page. Later the client adds the rule again, for the next press.

**A sign-in and a sign-out send a header.** A fetched page shows the user of the time of the press. The header `Clear-Site-Data: "prefetchCache"` tells the browser to forget such pages in all tabs. The answers to `ctx.EndSession()` over HTTP and to `SignIn` and `SignOut` of `CookieAuthenticator` have it. If your own handler signs a user in or out, send it yourself:

```go
w.Header().Add("Clear-Site-Data", `"prefetchCache"`)
```

**Core refuses the early fetch of some pages,** because a page that nobody opens must leave nothing behind. It answers with the status 503, and the browser loads the page at the click. In the log of a proxy, this 503 is no error. These are the pages:

- A flash waits. The page would use it up. `Mount` does not run.
- The state has a field with `lvt:"persist"`. A visit to a different page can clear these fields, and this fetch is no visit. `Mount` does not run.
- `Mount` or core sets or deletes a cookie. It can be a flash with a redirect, a sign-in, or a new session. `Mount` runs again at the click.

Core cannot refuse a link to a plain `http.Handler` of your app. If the handler sets a cookie or calls `SetFlashCookie`, add `rel="nofollow"` to the link.

**To count page views on the server**, count this fetch too. If the user opens the fetched page, no second request comes. The fetch has these headers:

```
Sec-Purpose: prefetch
Sec-Speculation-Tags: "lvt"
```

The second header comes from version 136 of Chrome and Edge on. The number is a little too high, because some users press a link and do not open it.

**With a Content Security Policy**, the rule needs the nonce of your scripts. The client copies it. Without a nonce, the browser refuses the rule, writes this to the console, and loads the page at the click. The policy can also permit the rule with the source `'inline-speculation-rules'`, for example `script-src 'self' 'inline-speculation-rules'`. Without one of the two, a policy with `report-uri` or `report-to` sends one more report for each page.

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
