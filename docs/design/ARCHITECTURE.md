# LiveTemplate Architecture

## Overview

LiveTemplate is a reactive web framework for Go that uses tree-based DOM diffing to send minimal updates to clients. This document explains the system architecture, design decisions, and operational flow.

**New contributor?** Start with the [contributor walkthrough](../guides/new-contributor-walkthrough.md), which follows one update through the code.

## System Flow

`New` compiles the template files into one program, one time. Then each update goes through six stages on the server:

| Stage | Takes | Returns | Code |
|---|---|---|---|
| Compile, one time | template files | a program that `html/template` can run | `internal/parse/program.go :: Compile` |
| Data | the state of the session | the data that the template reads | `internal/context/data.go :: NewData` |
| Build | the program and the data | a tree: static HTML and the values of its slots | `internal/parse/recorder.go :: Program.Update` |
| Diff | the new tree and the server copy of the old one | the changes | `internal/diff/compare.go :: Compare` |
| Encode | the changes | the message, as JSON | `page.go :: Page.encode` |
| Retain | the new tree | the next server copy | `page.go :: Page.retain` |
| Send | the message | bytes on a WebSocket or in an HTTP response | `internal/session/registry.go :: Connection.Send` |

`page.go :: Page.update` calls Data to Retain, in this sequence. No update takes a different path. The browser then does four more stages, which are in the repository of the client. [How an update works](update-flow.md) explains all of them.

## Package Structure

| Package | Stage | Responsibility |
|---------|-------|----------------|
| `internal/parse/` | Compile, Build | The program, and the recorder that makes a tree from what `html/template` writes |
| `internal/build/` | Build, Encode | The type of a tree, and how it becomes JSON with the table of repeated HTML |
| `internal/diff/` | Diff, Retain | Comparison of two trees, and the small form of a list in the server copy |
| `internal/send/` | Encode, Send | Parsing of an action, and the message |
| `internal/keys/` | Compile, Build, Diff | The key attributes, and the hash that is the key of a row without one |
| `internal/session/` | Support | WebSocket connection registry with async write pump |
| `internal/observe/` | Support | Operational metrics and Prometheus export |
| `internal/context/` | Data | The state and the `lvt` helpers that a template reads |
| `internal/upload/` | Support | File upload infrastructure |
| `internal/uploadtypes/` | Support | Upload type definitions |
| `internal/discovery/` | Support | Template file auto-discovery |
| `internal/codeplace/` | Support | File, function and line of a rule, for a record |
| `inspect/` | Top-level | The record of one update, the page that shows it, and the log |
| `internal/util/` | Support | String utility functions |
| `internal/testutil/` | Support | Test utilities (Redis helpers) |
| `internal/fuzz/` | Support | Fuzz testing framework |
| `pubsub/` | Top-level | Redis pub/sub for distributed broadcasting |

[CODE_STRUCTURE.md](CODE_STRUCTURE.md) lists each file.

## Design Decisions

### Why Tree-Based Updates?

**Problem:** Sending full HTML on every update wastes bandwidth

**Solution:** Separate static HTML (structure) from dynamic data (values)

**Result:**
- First render: Send complete tree with statics `["<div>", "</div>"]` + dynamics
- Updates: Send only changed dynamics, client has statics cached
- Bandwidth reduction: 50-90% for typical templates

**Example:**
```json
// First render
{
  "s": ["<div>Counter: ", "</div>"],
  "0": "5"
}

// Update (client has statics)
{
  "0": "6"
}
```

### Why HTTP-First (WebSocket Optional)?

**Decision:** All features work over HTTP, WebSocket only for broadcasts

**Rationale:**
- ✅ HTTP works everywhere (no proxy/firewall issues)
- ✅ Simpler deployment and debugging
- ✅ Stateless until you need state
- ✅ WebSocket adds complexity, only needed for server-initiated updates

**When to use WebSocket:**
- Real-time collaboration
- Live notifications
- Server-initiated broadcasts
- Multiple simultaneous updates

### Why Server-Side State?

**Decision:** State lives in Go, not split between client/server

**Benefits:**
- ✅ Type safety via Go's type system
- ✅ No synchronization issues
- ✅ Simpler mental model
- ✅ Backend logic stays in backend
- ✅ No need for API layer

**Trade-offs:**
- ❌ Not suitable for offline-first apps
- ❌ Requires server round-trip for interactions
- ✅ But: Perfect for admin dashboards, internal tools, forms

### Why One Engine?

**Decision:** `html/template` renders the first page and each update

**Rationale:** Two engines that read one template can disagree. An older version had its own evaluator for updates, and most of its bugs were a value or an escape that differed from the first page. Now a recorder reads what `html/template` writes, and the tree comes from that. So every function and every rule of Go templates also works in an update.

**Trade-off:** An update runs the full template again, also for the parts that did not change. Diff finds what changed.

## Performance Characteristics

### Template Parsing
- **Frequency:** Once per template (cached)
- **Complexity:** O(n) where n = template size
- **Optimization:** Parsed templates are reused

### Tree Building
- **Frequency:** Every render
- **Complexity:** O(n) where n = data size
- **Optimization:** The program and the static HTML of each part are made one time

### Tree Diffing
- **Frequency:** Every update (not first render)
- **Complexity:** O(n) where n = tree node count
- **Optimization:** Early exit on no changes, range operation detection

## Wire Format Optimization

### First Render
Client receives complete tree with statics:
```json
{
  "s": ["<div class='card'>", "<span>", "</span>", "</div>"],
  "0": "Title",
  "1": "Description"
}
```

Client caches statics for reuse in subsequent updates.

### Subsequent Updates
The server compares the new tree with its copy of the last tree, slot by slot (`internal/diff/compare.go :: Compare`). This function decides if the client needs the statics of a nested node again:

```go
func ownHTMLChanged(oldNode, newNode *TreeNode) bool {
    return (oldNode.Range == nil) != (newNode.Range == nil) ||
        len(oldNode.Dynamics) != len(newNode.Dynamics) ||
        !slices.Equal(oldNode.Statics, newNode.Statics)
}
```

A change further down is found in its own slot, so it does not send every ancestor again.

When structure is unchanged, client receives only changed dynamics:
```json
{
  "1": "Updated description"
}
```

Client uses cached statics + new dynamics to rebuild DOM.

**Bandwidth savings:** ~90% for typical updates (statics are the largest part)

### Structure Comparison
- **No registry**: The server compares the statics of the two nodes directly
- **One list algorithm**: A list is compared with the old value in the same slot. The algorithm is the same for both forms of the server copy: full rows, or keys and hashes (`internal/diff/list.go :: compareList`)
- **Long texts as sums**: The server copy has the length and a hash of 128 bits of a text over 128 bytes, because core only compares it (`internal/build/sum.go :: TextSum`)
- **Full list as the fallback**: If operations cannot carry a change of a list, the server sends the full list

## Security Considerations

### HTML Escaping
- `html/template` escapes the first page and each update. Both come from one program, so a value has the same text in both. A typed value (`template.URL`, `HTML`, `JS`, `CSS`, `HTMLAttr`) is trusted only in the context that its type names.
- If this version of Go works differently from what the recorder needs, `New` returns an error (`internal/parse/program.go :: probe`).
- A template with an error does not start the app. There is no other path that serves it.

### WebSocket Authentication
- Configurable `Authenticator` interface
- Anonymous mode for development
- User-based session isolation for production

### Session Management
- Sessions isolated by user ID
- Session groups for multi-tab support
- Automatic cleanup on disconnect

## Observability

### Structured Logging (slog)
All logs are structured JSON:
```json
{
  "time": "2025-10-31T12:34:56Z",
  "level": "INFO",
  "msg": "template_executed",
  "template": "todos",
  "data_type": "*main.TodoState",
  "duration_ms": 5,
  "user_id": "user-123",
  "session_id": "sess-456"
}
```

### Metrics
Emitted periodically via slog:
- Counters: actions_processed, templates_executed, etc.
- Gauges: active_connections, active_groups
- Histograms: p50/p95/p99 latencies

See [OBSERVABILITY.md](../guides/OBSERVABILITY.md) for complete guide.

## Future Optimizations

### Planned
- [ ] Streaming updates for large datasets
- [ ] Client-side caching improvements
- [ ] Binary diff format (more compact than JSON)
- [ ] Diff batching (combine multiple small updates)

### Under Consideration
- [ ] Multi-user broadcast optimization
- [ ] Partial tree invalidation
- [ ] Template compilation cache
- [ ] WebSocket message compression

## Related Documentation

- [OBSERVABILITY.md](../guides/OBSERVABILITY.md) - Logging and metrics guide
- [ROADMAP.md](../../ROADMAP.md) - Project roadmap
- [CODE_STRUCTURE.md](CODE_STRUCTURE.md) - Codebase organization
- [API Reference](https://pkg.go.dev/github.com/livetemplate/livetemplate) - Go package docs
