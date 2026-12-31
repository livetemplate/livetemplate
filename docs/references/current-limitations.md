# Current Limitations

Known limitations of LiveTemplate, organized by category. Each entry includes the impact, workaround, and current status. For planned improvements, see the [Roadmap](../../ROADMAP.md).

All limitations verified against the current codebase.

---

## Template Features

A template can use everything that `html/template` accepts. [What a template can use](template-support-matrix.md) lists the errors that you can get.

---

## JavaScript Requirements

These features require the JavaScript client (fetch or WebSocket transport). Standard HTML form submission (no-JS) does not support them.

| Feature | No-JS Alternative | Why |
|---------|-------------------|-----|
| Standalone buttons outside `<form>` | Wrap in `<form method="POST">` | Button click events require JS to intercept |
| `Change()` live input binding | N/A — form is submit-only | Requires client to detect input changes and send to server |
| `form.name` routing | Use `button name` instead | JS client reads `form.name` as an action router — standard HTML POST ignores it as a routing signal |
| `lvt-*` attributes | Use standard HTML equivalents (see [Progressive Complexity Guide](../guides/progressive-complexity.md)) | Custom attributes require JS to interpret |
| Server push / broadcast | N/A — poll or page reload | Requires WebSocket connection |
| SPA navigation (link interception) | Standard full-page navigation | Requires JS to intercept clicks and use `fetch()` |

See the [Transport Compatibility table](progressive-complexity-reference.md#transport-compatibility) for a complete feature-by-transport breakdown.

---

## State & Serialization

| Limitation | Detail | Workaround |
|-----------|--------|-----------|
| JSON serialization overhead | State is cloned via JSON marshal/unmarshal per session | Keep state structs small; avoid large nested structures |
| State must be JSON-serializable | Functions, channels, and unexported fields cannot be in state | Put non-serializable dependencies in the controller |
| Dependency detection is heuristic | `AsState[T]()` only catches 9 known dependency patterns (stdlib + `*redis.Client`) | Add `AssertPureState[T](t)` to test files for stricter validation |

See [Session Reference — State Safety](session.md#state-safety) for the full enforcement architecture.

---

## Session Behavior

| Limitation | Detail | Workaround |
|-----------|--------|-----------|
| Tabs don't update each other by default | Each connection owns its state independently (peer fan-out is opt-in) | Tag the field [`lvt:"persist,sync"`](session.md#sync-fields-follow-the-sessions-other-tabs), or subscribe to `ctx.SelfTopic()` in `Mount`, then `ctx.Publish(ctx.SelfTopic(), "Action", data)` from the action that mutated shared state |
| Actions over HTTP can run at the same time | Without a WebSocket, each request starts from the stored fields and runs `Mount`. If two requests change the same stored field, the last save counts | Keep data that several requests change in your database |

See [Session Reference](session.md) for session stores and connection management.

---

## HTTP vs WebSocket Feature Split

Some features are only available in one transport mode. This is by design — each transport has different capabilities.

| HTTP-Only | WebSocket-Only |
|-----------|---------------|
| `ctx.SetCookie()` / `ctx.GetCookie()` / `ctx.DeleteCookie()` | `ctx.Publish()` peer fan-out (HTTP POSTs queue+drain locally; cross-tab dispatch requires a live WS receiver) |
| `ctx.Redirect()` | Server push via `Session.TriggerAction()` |
| Query params merged with form data | Real-time bidirectional communication |
| | `livetemplate.Stream()` |

Use `ctx.IsHTTP()` to check which transport is active in an action method.

---

## Validation

| Limitation | Detail | Workaround |
|-----------|--------|-----------|
| `ctx.ValidateForm()` merges all forms in a template into one schema | `ExtractFormSchema` builds a single schema for the whole template, so multiple distinct forms share one rule set. Core does not check the value of a checkbox with the rules of a text field. If the `value` of that checkbox comes from the template, core cannot tell the two apart. The text field then keeps only the checks for `required`, `type="email"` and `type="url"` | Use `ctx.BindAndValidate()` with struct tags for per-form rules |
| `formnovalidate` skip needs an empty-value button on the no-JS tier | The no-JS submitter is identified by its empty-value form field, so a `formnovalidate` button carrying a `value` isn't recognized as the submitter without JavaScript (JS tiers send an explicit submitter and are unaffected) | Omit `value` on no-JS draft buttons, or skip validation explicitly in the action |

---

## Performance

| Limitation | Detail | Status |
|-----------|--------|--------|
| TreeNode allocations (22.7% of memory) | Inherent cost of tree-based diffing architecture | Investigated — `sync.Pool` yielded only 2.7% allocation reduction, not worth the complexity |
| State cloning JSON round-trip | Per-session cost on first request | Keep state small; subsequent renders are fast (~3 KB, 61 allocs) |

See [Known Bottlenecks](../performance/known-bottlenecks.md) for detailed profiling data and optimization history.

---

## See Also

- [Roadmap](../../ROADMAP.md) — Planned improvements and feature timeline
- [Session Reference — State Safety](session.md#state-safety) — Enforcement layers for state purity and session isolation
- [What a template can use](template-support-matrix.md) — What an update sends for each construct, and the errors
- [Known Bottlenecks](../performance/known-bottlenecks.md) — Performance profiling and optimization
