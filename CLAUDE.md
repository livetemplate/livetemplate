# LiveTemplate - Development Guidelines

## Project Overview

LiveTemplate is a high-performance Go library for building reactive web applications. It provides an API similar to `html/template` but with the additional capability of generating minimal, tree-based updates that can be efficiently transmitted to clients.

**Related repositories:**
- **CLI Tool (lvt)**: Code generator and development server — maintained at `github.com/livetemplate/lvt`
- **TypeScript Client**: Browser-side update handler — maintained at `github.com/livetemplate/client`

## Controller+State Pattern

Controllers hold dependencies (singleton, never cloned). State holds pure data (cloned per session). Action methods: `func (c *Controller) Action(state State, ctx *Context) (State, error)`. Mount runs on every HTTP request and WebSocket connect.

**Key caveats:**
- **Mount() guard pattern:** Mount runs on POST too, so guard side effects with the connect-kind helpers: `if ctx.IsInitialMount() { trackPageView() }` (initial HTTP GET only) or `if ctx.IsReconnect() { ... }` (WS reconnect with restored state). The older `if ctx.Action() == ""` idiom still works but conflates GETs with WS connects/reconnects and internal navigate POSTs.
- **Publish ordering:** `ctx.With*()` creates shallow copies. Call `ctx.Publish()` AFTER all `With*()` calls, or publishes queued before the copy won't propagate.
- **Tab sync covers `lvt:"persist,sync"` fields only:** when an action changes one, the session's other tabs on the same page take the stored sync fields and re-run Mount. A field tagged only `lvt:"persist"` survives a reload and stays in its tab. Everything else needs code: an untagged field, another user or another device is reached only via `ctx.Subscribe(ctx.SelfTopic())` in Mount (or a developer topic) plus an explicit `ctx.Publish(topic, action, data)`.
- **Sign-out:** call `ctx.EndSession()` in the action. It removes the `lvt:"persist"` fields of all paths, and the tabs of this browser load again. In an HTTP handler that signs a user in or out, call `livetemplate.EndSession(w, r)`, after the app changed its login. A tab of the same user keeps its page and the typed text, see `visitor.owns` in `end_session.go`. An action that clears its state does this for its own path only.
- **Errors:** if a method returns an error or panics, core drops its state, `Publish`, `Async` and `Stream`. The page shows the error of an action, a link, the end of an upload and the result of an `Async`. An error of a push or a `Stream` is only in the log. An action without a method gives "This action does not exist."
- **AssertPureState[T]():** Use in tests to catch dependency types accidentally in state structs.

See `docs/references/controller-pattern.md` for the full pattern guide with examples.

## Progressive Complexity

Standard HTML (forms, buttons, dialogs) handles Tier 1. `lvt-*` attributes (`lvt-on:`, `lvt-el:`, `lvt-fx:`, `lvt-mod:`, `lvt-form:`, `lvt-nav:`) are reserved for Tier 2 behaviors HTML cannot express.

See `docs/guides/progressive-complexity.md` for the full walkthrough.

## Architecture

`New` runs **Compile** once (`internal/parse`). Then `Page.update` (`page.go`) runs the stages of each update in order: **Data** (`internal/context`), **Build** (`internal/parse`), **Diff** (`internal/diff`), **Encode** (`internal/send`), **Retain** (`internal/diff`). **Send** (`internal/session`) writes the bytes. Every update of every page takes this path. Before it, `livePage.run` (`run.go`) calls the method. The table `causes` there says what each cause of an update does, on both transports. Supporting packages: `internal/build/` (the tree type), `internal/keys/`, `internal/observe/`, `internal/upload/`, `internal/fuzz/`, `inspect/` (records and the visualiser).

See `docs/design/ARCHITECTURE.md` for design decisions and `docs/design/CODE_STRUCTURE.md` for the complete file-by-file map.

## Key Data Structures

### TreeNode
```go
type TreeNode struct {
    Statics     []string                // Static HTML parts (key: "s")
    Dynamics    []interface{}           // Dynamic content indexed by position (keys: "0", "1", etc.)
    AutoKey     string                  // Range item key, replaces previous "_k" map key
    Range       *RangeData              // Range operation data (key: "d")
    Metadata    *TreeMetadata           // Additional metadata (key: "m")
}
```
- Core structure for representing static/dynamic content
- Custom JSON marshaling maintains wire format compatibility (numeric keys for dynamics)
- Can be nested for complex templates

### Program and Page
- `parse.Program`: the compiled page. It is an `html/template` with marks in it, and never changes after `New`. All sessions share it.
- `Page`: what the server keeps for one page of one browser: the copy of its tree, its title and its uploads. `tmpl.NewPage()` makes one, and `page.Update(w, state)` writes the next message.
- `context.Data`: what the template reads: `State` and `Lvt`. Compile rewrites `{{.Title}}` to a read of `$.State.Title`.

## Testing Strategy

### Test Files Structure
- `template_test.go`: Core template functionality tests
- `update_parity_test.go`: Random templates and updates; the page after each update must equal the page that html/template makes
- `tree_test.go`: Tree structure invariant validation
- `e2e_update_spec_test.go`: Tree update specification compliance tests
- Internal package tests: `internal/*/`

**Browser-based E2E Tests:**
Browser-based chromedp E2E tests are maintained in the lvt repository:
- Location: `github.com/livetemplate/lvt/e2e/livetemplate_core_test.go`
- These tests validate the library from a black-box perspective using real browser automation
- Tests include: complete rendering sequences, loading indicators, focus preservation, etc.

### Test Data
- `testdata/fixtures/`: Template fixtures for unit tests
- `testdata/golden/`: Golden files for snapshot testing
- `testdata/fuzz/`: Fuzz test corpus

### Running Tests
```bash
# Run all tests, the root package in parts at the same time
scripts/test.sh

# Run all tests without the script
go test -v ./...

# Run specific test categories
go test -run TestTemplate -v          # Template engine tests
go test -run TestTreeInvariant -v     # Tree invariant tests
go test -run TestFuzzUpdateParity -v  # Random updates, compared with html/template
go test -run TestInspect -v           # Records of updates

# Run with timeout
go test -v ./... -timeout=30s
```

## Development Conventions

### Release Process
- **Never create git tags manually** - Always use `release.sh` script for releases

### Code Style
1. **No unnecessary comments** - Code should be self-documenting
2. **Follow existing patterns** - Check neighboring code for conventions
3. **Use existing utilities** - Don't reinvent the wheel
4. **Maintain idiomatic Go** - Follow Go best practices

### Template Processing Flow
1. **Compile**: the files -> one program (`internal/parse/program.go :: Compile`). An error has the file and the line
2. **Handle**: compares the names in the page with the type of the state, and panics for a name that is not there
3. **First page**: `Template.Execute` runs the program and writes the HTML
4. **Update**: `Page.update` runs the same program into a recorder, which makes a tree. Diff compares it with the copy of the last tree

### Row Keys
- The key attribute of a row is `data-key`, or else `id`. It is on the first tag of the row, and its value is in double quotes and has an action in it (`internal/keys/generator.go`). The key of the row is the text of this attribute
- Any other row has a hash of its values as its key. The key changes when a value changes
- `internal/parse/list.go :: buildList` picks the rule, and one rule covers the whole list

### Best Practices: `data-key` Attributes in Range Templates

When rendering lists with `{{range}}`, the diff engine needs stable keys to track items across renders. By default, LiveTemplate auto-generates hash-based keys from item content. Explicit `data-key` attributes give you control:

```html
{{range .Items}}
<div data-key="{{.ID}}">{{.Name}}</div>
{{end}}
```

**When to use explicit `data-key`:**
- Items have a natural unique identifier (database ID, UUID)
- List items are reordered frequently (drag-and-drop, sorting)
- Items may have identical content but different identity

**When auto-generated keys suffice:**
- Small static lists (<100 items) with no reordering
- Items are always appended/removed, never reordered
- Content is unique across all items

**Key stability matters for performance:** Stable keys enable the diff engine to emit minimal `["u", key, changes]` operations instead of removing and re-inserting items. Unstable keys (e.g., using array index) cause unnecessary DOM thrashing on the client.

## Important Implementation Details

### Wire Format Optimization
The library implements a critical optimization per the tree-update-specification.md:
- **First Render**: Tree includes complete static structure (`"s"` arrays) + all dynamics
- **Updates**: Tree includes ONLY changed dynamics, NO statics (client has them cached)

This is implemented by `Compare(oldTree, newTree)` (`internal/diff/compare.go`), which:
1. Takes two full trees WITH statics: the server copy of what the client has, and the new tree
2. Returns only the slots that changed. A nested node goes WITHOUT its statics if its own statics did not change and the node around it does not go in full
3. Implements spec requirement: "Updates MUST include ONLY changed dynamics"

**Key Architectural Points**:
- Trees are ALWAYS generated WITH statics (ensures consistent comparison)
- `compareSlot` decides what the client needs for one slot. The first case that fits decides
- A list is compared with the old value in the same slot (`internal/diff/list.go :: compareList`). There is one list algorithm for both forms of the server copy: full rows, or keys and hashes
- This is NOT a "reactive fix" - it's the correct implementation of specification
- Result: Updates are ~10% the size of full renders (statics are largest part)

### Structure Comparison

The server compares the statics of two nodes directly to decide if the client needs them again. It keeps no registry of the statics that the client has ([PR #86](https://github.com/livetemplate/livetemplate/pull/86) removed `ClientStructureRegistry`).

**Decision flow** (`internal/diff/compare.go`):
```go
func ownHTMLChanged(oldNode, newNode *TreeNode) bool {
    return (oldNode.Range == nil) != (newNode.Range == nil) ||
        len(oldNode.Dynamics) != len(newNode.Dynamics) ||
        !slices.Equal(oldNode.Statics, newNode.Statics)
}
```

`ownHTMLChanged` looks only at the node itself. A change further down is found in its own slot, so an `{{if}}` that changes deep in the page does not send every ancestor again. For two lists, `rowHTMLChanged` compares the statics of the rows. If they differ, the server sends the full list.

**Most lists** keep no rows (`internal/diff/small.go`). If the rows have one shape and no list inside, the copy has the key of each row, a hash of each text and the shape of one row. So an update sends only the values that changed. If the keys are hashes of the rows, the copy has the key and one more hash of each row, for each shape.

**Key functions**:
- `Compare(oldTree, newTree)` — Returns the slots that differ (`internal/diff/compare.go`)
- `ownHTMLChanged(oldNode, newNode)` — Returns true if the client needs the statics of a nested node again (`internal/diff/compare.go`)
- `compareList(oldNode, newNode)` — Returns the range operations, or `false` when the client needs the full list (`internal/diff/list.go`)

### Wrapper ID Injection
- All templates get a wrapper div with unique ID (`lvt-[random]`)
- Full HTML documents: Wrapper injected around body content
- Fragments: Entire content wrapped
- Used for targeting updates on client side

### Tree Update Format
```json
{
  "s": ["<div>", "</div>"],     // Static parts (cached client-side)
  "0": "Dynamic content",        // Dynamic value at position 0
  "1": {                         // Nested tree for complex structures
    "s": ["<span>", "</span>"],
    "0": "Nested dynamic"
  }
}
```

After first render, client caches the `"s"` arrays. Subsequent updates omit them:
```json
{
  "0": "Updated content"         // Only changed dynamic, no statics
}
```

### Range Operations
For list updates, special operations are used:
- `["u", "item-id", updates]`: Update existing item
- `["i", "after-id", data]`: Insert new item after another item
- `["a", items]`: Add items at the end
- `["p", items]`: Add items at the start
- `["r", "item-id"]`: Remove item
- `["o", ["id1", "id2", ...]]`: Reorder items

## Pre-commit Hook
The repository has a pre-commit hook that:
1. Auto-formats Go code using `go fmt`
2. Runs `golangci-lint` with `errcheck,govet,ineffassign,staticcheck,unparam,unused`
3. Runs all tests with 300-second timeout
4. Blocks commits if any step fails
5. Automatically stages formatted files

### Linter Set Rationale

The authoritative linter list is `--enable-only=...` in `scripts/pre-commit.sh` — this table is descriptive only and may drift if the script changes without a doc update.

| Linter | Catches |
| --- | --- |
| `errcheck` | Unchecked error returns |
| `govet` | Suspicious constructs — printf formats, struct tags, copy locks |
| `ineffassign` | Ineffective assignments |
| `staticcheck` | SA*/S*/ST* — wide static analysis |
| `unparam` | Unused params, always-constant args, dead returns |
| `unused` | Unused vars, funcs, types, constants |

### `unparam` Scope and Limitations

`unparam` was added to the gate after the cleanup landed in [PR #372](https://github.com/livetemplate/livetemplate/pull/372). It catches a class the other linters miss: **(a)** a param the body never references, **(b)** a param every caller passes the same constant value for, and **(c)** a returned value no caller reads.

**Two limitations to know about:**

1. **No transitive tracing.** A param passed through a chain of walker functions (e.g., `walkAST(keyGen) → walkList(keyGen) → handleRange(keyGen) → …`) counts as "used" at every level even when nothing ultimately invokes anything on it. The streaming-range Phase 8.5 cleanup ([PR #370](https://github.com/livetemplate/livetemplate/pull/370)) removed ~816 lines of exactly this kind of pass-through drift, none of which `unparam` flagged. **Periodic manual audit is still required** for that class — the methodology used in PR #370 (search for transitively-passed params; check what eventually calls anything on them) is the canonical recipe.

2. **The gate is less strict than standalone `unparam -tests ./...`.** golangci-lint v2's default `unparam` config reliably catches always-nil-error returns, always-constant-arg patterns, and unused params on closures bound to typed function aliases — but it skips some pure-unused-param cases on unexported functions that the standalone tool flags. If you suspect drift the gate isn't catching, run `unparam -tests ./...` directly for a stricter pass.

The pre-commit hook prints linter-specific fix guidance for AI assistants when lint fails — see `scripts/pre-commit.sh` for the full block.

## Common Tasks

### Changing How a Template Becomes Slots
html/template runs every action, so a new function or action of Go needs no code here. To change the slots:
1. Change `marker.body` in `internal/parse/program.go` (which parts get a mark) and `recorder.marked` in `internal/parse/recorder.go` (what a mark does)
2. Run `go test ./internal/parse` and `go test -run TestFuzzUpdateParity .`
3. If a rule changes, change `inspect/stages.json` and `docs/design/update-flow-details.md` in the same commit

### Changing What an Action or a Push Does
1. Change the line in `causes` (`run.go`), or the rule in `livePage`. Each page has only one turn at a time
2. Change the lines of `TestEachCause`. Each has one cause and all its effects, on each transport
3. Run `go test -run 'EachCause' .`. If a rule `m` or `r` changes, step 3 of the section above applies too

### Debugging an Update
1. Start the app with `LVT_INSPECT=log`. For each update it writes what was sent, which rule sent it, and if the page is correct
2. For the trees and the template next to each other, use the option `WithInspect`
3. `TestInspect*` tests show how to read a record in a test

### Updating Client Library
The TypeScript client is maintained in a separate repository at `github.com/livetemplate/client` (locally `../client`).
1. Make changes in the client repository
2. Ensure compatibility with tree format
3. Test with browser test suite
4. Update TypeScript types if needed

## Performance Considerations

1. **Build and Diff**: each grows with the size of the page, not with the size of the change
2. **Memory**: Trees are kept in memory for diffing. Of most lists, the server keeps only keys and hashes
3. **Hashes of a list**: `hash/maphash`, 64 bits for each text. The seed is new in each process, so a hash must never go into a message or a record
4. **Row keys**: a hash for each row without a key attribute. `data-key` is cheaper, and the key stays when a value changes

## Security Notes

1. **HTML Escaping**: html/template escapes the first page and each update, and both come from one program. The recorder only reads what html/template writes. A row key goes into a message as the same text (`a&amp;b`), and only the client decodes it, with the browser's parser. `TestRange_EscapedKeys`, `TestEscapeParity` and `TestEscapeParityLive` check this.
2. **Fail closed**: `internal/parse/program.go :: probe` runs a test page at the first `New`. If this version of Go does not work as the recorder needs, `New` returns an error. A template with an error does not start the app.
3. **Wrapper IDs**: Random generation prevents conflicts

## Troubleshooting

### Test Failures
- Check golden files in `testdata/golden/` and `testdata/fixtures/`
- Verify tree structure matches expected format
- Ensure key generation is consistent
- Check for HTML escaping issues
- For browser E2E test failures, see lvt repository

### Tree Generation Issues
- An error `internal: html/template wrote a value that has no slot` is a bug in Compile (`marker.body`), not in the app
- Find the smallest template that fails, and add it to `internal/parse/program_test.go`

### Async WebSocket Issues

**Connection Closes Unexpectedly:**
- Check metrics for `wsSlowClientCloses` counter
- Client may be too slow (buffer full). A reply waits 5 seconds for space, and any other message closes the connection at once
- Increase buffer size with `LVT_WS_BUFFER_SIZE` or `WithWebSocketBufferSize()`
- Default buffer: 50 messages

**Goroutine Leaks:**
- Ensure all connections are unregistered via `registry.Unregister(conn)`
- `Unregister()` calls `Close()` which signals writePump to exit
- Check `pumpExited` channel closes (5-second timeout)
- Run tests with `go test -race` to detect race conditions

**High Memory Usage:**
- Each connection: ~980 bytes base + (buffer size x avg message size)
- Default 50-buffer: ~1KB per connection + message overhead
- Reduce buffer size for memory-constrained environments
- Monitor `wsSendBufferSize` gauge metric

**Messages Not Delivered:**
- Check `wsWriteErrors` metric for write failures
- Verify client WebSocket is connected and reading
- Check for `ErrConnectionClosed` or `ErrClientTooSlow` errors
- Review server logs for "WebSocket write failed" warnings
- With `WithInspect`, the record of the update names the rule of Send (`t2` to `t5`)

**Performance Tuning:**
- Benchmark results: 165M concurrent sends/sec, 54.7M queued sends/sec
- For high-throughput: Increase buffer size (100-1000)
- For low-latency: Decrease buffer size (10-20)
- Monitor `wsBufferFull` metric to detect backpressure
- Use Prometheus metrics at `/metrics` endpoint for observability

### PubSub / Cross-Instance Peer Fan-Out Issues

**Cross-instance messages not received:**
- Verify `WithPubSubBroadcaster(broadcaster)` is configured
- Check Redis connectivity; all instances must use the same Redis
- Subscriptions are created automatically during WebSocket setup via `DynamicSubscriber` type assertion

**Server hangs at startup (Handle() never returns):**
- `Start()` of the broadcaster waits until Redis answers
- An unreachable Redis gives a warning after the `DialTimeout` of the client (5 seconds by default). Then the app runs without messages from other instances
- A Redis that accepts the connection and then gives no answer blocks `Start()`. Restart Redis or the app

**Subscriptions lost after Redis reconnection:**
- Should auto-recover: `reconnect()` replays all tracked channels from `subscribedChannels` map
- Check logs for `"Reconnected successfully"` with `dynamic_channels` count
- If `dynamic_channels=0`, no dynamic subscriptions were active

**See also:** [PubSub Reference](docs/references/pubsub.md)

## Future Improvements
- Consider adding more sophisticated diffing algorithms
- Optimize memory usage for large trees
- Add metrics and profiling hooks
- Enhance client-side caching strategies

## AI Code Review Workflow

The Claude review bot runs on every push to open PRs and posts a fresh review as a PR comment. The rules below are distilled from observed patterns across multiple PR review cycles and reviewed by the maintainer before landing — apply them directly when working on PRs.

*Rules 1–3 apply to whoever is driving the PR (human or agent). Rule 4 is a reminder about the review bot's own behavior.*

- **Bot review loop convergence** *(for the PR author)*. The bot re-runs end-to-end on every push, which means review rounds can iterate indefinitely if each round only rewords previous suggestions. **The convergence signal is "successive rounds aren't identifying any new functional issue"** — only style, phrasing, or wording alternatives on content that was already accepted. As a rough heuristic, two consecutive rounds of that shape is usually enough to stop, but the underlying criterion is "no new functional issue," not a fixed count; a single round of clearly-substantive new feedback is not a convergence signal even if surrounded by cosmetic ones. Recognize the pattern and stop pushing; address remaining cosmetic nits by reply rather than by push.

- **Decline with a PR reply, never silently** *(for the PR author)*. When declining a bot suggestion, post a PR comment explaining the rationale with a reference to project guidance (e.g., "don't DRY this 5-line goroutine — duplication teaches the canonical cancellation pattern; see CLAUDE.md 'don't create helpers for one-time operations'"). Silent decline causes the same suggestion to reappear in the next review round under different framing; explicit decline breaks the cycle because the bot reads prior comments before writing its next review.

- **Project guidance trumps bot suggestions when they conflict** *(for the PR author)*. The bot generally favors DRY, explicit constants, and extracted helpers. Project guidance favors pedagogical clarity in examples and minimal abstractions in small helper code. When the two conflict, cite the project rule and decline the bot. **Important: the "decline" examples below apply specifically to examples-repo patterns code — they are NOT license to dismiss DRY or const-declaration suggestions in library (`internal/`, `mount.go`, and other core library) PRs, where the bot's defaults are usually correct.** Common recurring conflicts in examples-repo work:
  - Duplicated goroutine bodies **in patterns examples** are pedagogical, not DRY violations.
  - Small string enums **in a single examples file** (e.g., `Status` with 4 valid values used only in that file) don't need `const` declarations.
  - Inline template comments documenting a deliberate deviation are better than no comment — the comment is the deviation record.

- **Factual claims in docs get bot-verified (with caveats)** *(reminder about the bot's behavior)*. The bot attempts to verify file paths, function names, error strings, call site counts, and `go.mod` versions cited in doc changes — and has caught genuine drift in past reviews. Its verifications are not infallible (it can hallucinate line numbers and occasionally miss a call site), but it is reliable enough that authors should keep assertions precise or phrase them temporally ("as of v0.8.18", "at the time of writing") to avoid drift failures. **Prefer grep anchors over hardcoded line numbers in code references** — grep anchors are self-updating, line numbers silently drift when the file changes.
