# LiveTemplate Performance Characteristics

## Summary

| Operation | Latency | Bandwidth Savings |
|-----------|---------|-------------------|
| Initial Render | ~20-65µs | — |
| Small Update (1-2 fields) | ~18-20µs | 85% vs full render |
| Large Update (5+ fields) | ~65µs | 65% vs full render |
| Range Operations | ~30-65µs | 80% vs full render |

Numbers from baseline (Go 1.26, Apple M1/M2). Full results in [`testdata/benchmarks/baseline.txt`](../../testdata/benchmarks/baseline.txt).
These are per-template primitives; for the cost of a full interaction (dispatch →
render → diff → serialize → WebSocket send) and fan-out/capacity numbers, see
[Composite Pipeline & Fan-Out](#composite-pipeline--fan-out-2026-07-30) below.

**How updates stay small:** The first render ships full HTML and the client caches the static parts. Subsequent renders ship only the changed dynamic values — the statics never travel again until the template structure itself changes (detected by an FNV-1a fingerprint).

### Running Benchmarks

```bash
# Run all benchmarks
make bench

# Compare against baseline
make bench-compare

# Generate performance profiles
make profile-cpu
make profile-mem
```

For statistically confident timing comparisons, use `make bench-10x` with `benchstat` — single-run timings can swing 2-4x due to thermal and GC noise.

---

> **These numbers are older than the present engine.** Since the release after v0.39.10,
> `html/template` runs each update. For numbers of your own machine, run `make bench`.
>
> **Benchmark Environment:** Go 1.26.0, arm64 (Apple M2). Numbers updated 2026-03-22,
> except where a section carries its own date. The composite-pipeline and fan-out
> sections below are dated 2026-07-30 and were measured on linux/arm64 (Neoverse-N1,
> shared machine) with Go 1.26.1 — timings are not comparable across the two machines;
> allocation counts and wireB/op are machine-independent.
> ns/op timings can vary significantly between runs (2-4x swings observed) due to system
> load, thermal throttling, and GC timing.
> Allocation counts (B/op, allocs/op) are deterministic and stable across runs — use these
> to assess actual code changes. For statistically confident timing comparisons, use
> `make bench-10x` with benchstat. The baseline is single-run to keep CI fast.
>
> **Baseline change notes:** This baseline captures PRs #219 (parse alloc reduction),
> #220 (Dynamics map→slice), and #224 (shared statics, buffer pool, reflection dedup).
> Key allocation improvements vs the previous (2026-03-19) baseline: subsequent render 170→61
> allocs, small update 154→46 allocs, large update 357→123 allocs, E2E range add 406→222
> allocs, E2E user journey 16174→5083 allocs. These are real improvements from eliminating
> map allocations in Dynamics, sharing sentinel statics, pooling bytes.Buffer, and deduplicating
> reflection lookups.

## Where the time goes

One update runs the page once with `html/template`, compares the new tree with the server copy, and writes the changes as JSON. [How an update works](../design/update-flow.md) explains the stages.

- Data, Build and Diff grow with the size of the page: the server runs the whole template for each update, also when one value changed.
- Encode and Send grow with the size of the change.

So a long list makes an update slower, but not larger. [Known bottlenecks](known-bottlenecks.md) has the profiles.

## Send

### Operations

- Action message parsing (HTTP/WebSocket)
- Update response wrapping
- JSON serialization
- Ordered JSON marshaling

### Complexity

- **Message parsing:** O(message size)
- **JSON serialization:** O(tree size)

### Optimizations

1. **Efficient Parsing**
   - Reuses HTTP form parser
   - WebSocket JSON unmarshaling

2. **Ordered JSON**
   - Deterministic output for testing
   - Keys sorted: "s" first, then numeric

### Benchmark Results

```
BenchmarkParseActionFromHTTP          1968 ns/op    6962 B/op    30 allocs/op
BenchmarkParseActionFromWebSocket     827.0 ns/op   656 B/op     13 allocs/op
BenchmarkSerializeUpdate              998.0 ns/op   648 B/op     10 allocs/op
```

### Key Findings

- WebSocket parsing roughly 2.4x faster than HTTP (827ns vs 1968ns)
- Serialization: ~998ns per update (648 B/op, 10 allocs/op)
- Low allocation counts across all operations

### Async WebSocket Sends

The session registry (`internal/session/`) implements channel-based async message delivery:

**Architecture:**
- Each connection has a dedicated `writePump` goroutine that drains a buffered `sendChan`
- `Send()` queues messages to the channel (lock-free), the pump writes to the WebSocket
- Backpressure: slow clients are closed when buffer is full (fail-fast)
- Closing one connection: the writer has 5 seconds for the waiting messages, with `sync.Once` protection

**Configuration:**
- Buffer size: `LVT_WS_BUFFER_SIZE` env var (default: 50)
- Config option: `WithWebSocketBufferSize(int)`
- Metrics: `wsBufferFull`, `wsSlowClientCloses`, `wsWriteErrors`, `wsSendBufferSize`

**Benchmark Results:**

```
BenchmarkRegisterUnregister        2698 ns/op     1210 B/op    13 allocs/op
BenchmarkGetByGroup                276.4 ns/op    896 B/op     1 allocs/op
BenchmarkCloseConnection           1224 ns/op     248 B/op     3 allocs/op
BenchmarkBroadcastToGroup          15726 ns/op    4096 B/op    101 allocs/op
BenchmarkMemoryUsage               40346 ns/op    98126 B/op   620 allocs/op
BenchmarkConcurrentRegistrations   2708 ns/op     1239 B/op    11 allocs/op
BenchmarkConcurrentConnections/1000  143886 ns/op  36001 B/op  2000 allocs/op
```

**Buffer Size Scaling:**

```
BenchmarkBufferSizes/buf_10    275.6 ns/op   113 B/op   3 allocs/op
BenchmarkBufferSizes/buf_50    172.5 ns/op    54 B/op   2 allocs/op
BenchmarkBufferSizes/buf_100   152.7 ns/op    47 B/op   2 allocs/op
BenchmarkBufferSizes/buf_500   175.3 ns/op    36 B/op   2 allocs/op
BenchmarkBufferSizes/buf_1000  175.7 ns/op    36 B/op   2 allocs/op
```

**Key Findings:**
- ~981 bytes per connection (`BenchmarkMemoryUsage`: 98126 B/op / 100 connections)
- Group lookup is fast (~276ns) with dual indexing by groupID and userID
- Register/unregister cycle: ~2.7µs
- Broadcast to 100-connection group: ~16µs (~157ns per connection)
- Buffer size sweet spot: 50-100 messages (diminishing returns above 100)

**Note (updated 2026-07-30):** `BenchmarkAsyncSendThroughput` now routes through the
real `writePump` via `Register` and a counting discard connection (`internal/benchharness`),
and only stops timing once every queued message has actually been written; the old
drain-into-the-void body is preserved as `BenchmarkAsyncSendThroughput_EnqueueOnly` for
contrast. Both variants absorb genuine `ErrClientTooSlow` backpressure by recreating the
connection (production behavior) instead of failing, which also resolved the intermittent
failures previously tracked in [#186](https://github.com/livetemplate/livetemplate/issues/186).

## End-to-End Performance

### Benchmark Results

```
BenchmarkPageUpdate/no-changes    2263 ns/op   2201 B/op    46 allocs/op
BenchmarkPageUpdate/small         2305 ns/op   2201 B/op    46 allocs/op
BenchmarkPageUpdate/large         6739 ns/op   5187 B/op   123 allocs/op
```

### Real-World Examples

From benchmark data (Go 1.26.0):

| Operation | Latency | Bandwidth Savings |
|-----------|---------|-------------------|
| Initial Render | ~1.9ms | - |
| Small Update (1-2 fields) | ~2.3µs | 85% vs full render |
| Large Update (5+ fields) | ~6.7µs | 65% vs full render |
| Range Operations | ~5.5-9.5µs | 80% vs full render |

Latency numbers are from Go micro-benchmarks (no network). Update latencies dropped ~4x from the previous baseline due to Dynamics slice, shared statics, and buffer pooling. Wire size savings come from static stripping — updates omit cached `"s"` arrays.

### User Journey Performance

Renamed 2026-07-29: the old `BenchmarkE2E*` benchmarks in `e2e_bench_test.go` measured
only the `Page.Update` render+diff primitive (no dispatch, no connection) and now
carry `*_UpdateOnly` names (e.g. `BenchmarkE2ERangeOperations` →
`BenchmarkRangeOperations_UpdateOnly`). The `BenchmarkE2EUserJourney` name was
re-pointed at a genuinely end-to-end composite bench (`composite_bench_test.go`) — see
the composite-pipeline section below. Primitive numbers (2026-03-22, Apple M2):

```
BenchmarkRangeOperations_UpdateOnly/add-items      9516 ns/op   9404 B/op   222 allocs/op
BenchmarkRangeOperations_UpdateOnly/remove-items   5453 ns/op   5495 B/op   124 allocs/op
BenchmarkRangeOperations_UpdateOnly/reorder-items  6780 ns/op   6776 B/op   157 allocs/op
BenchmarkRangeOperations_UpdateOnly/update-items   6745 ns/op   6776 B/op   157 allocs/op
```

## Composite Pipeline & Fan-Out (2026-07-30)

> **Environment:** Go 1.26.1, linux/arm64 (Neoverse-N1, 8 cores, **shared machine at
> load ~10**). ns/op values are indicative only (±20-30% observed between runs);
> **allocs/op and wireB/op are exact and machine-independent** — every claim below
> that matters rests on those. wireB/op = serialized bytes reaching the write
> boundary per operation.

These benchmarks drive the full production cycle — action dispatch → controller →
render → diff → serialize → `Connection.Send` → real `writePump` — through the real
handler (`composite_bench_test.go` and friends), faking only the `WriteMessage`
syscall. The previous "E2E" benchmarks measured only the render+diff primitive; the
composite numbers below are ~1.7× the allocations (97 vs 57 per interaction) and
~2.5× the wall time (indicative), which is the size of the old suite's blind spot.

### Single interaction

```
BenchmarkCompositeUpdate      ~31µs/op     78.7 wireB/op    6325 B/op     97 allocs/op
BenchmarkCompositeUpdate_LoopbackWS (real socket)  ~75µs/op   7466 B/op   104 allocs/op
BenchmarkE2EUserJourney (100 actions)  ~3.0ms/op   632 KB/op   9705 allocs/op
BenchmarkUserJourney_UpdateOnly (primitive)  ~1.2ms/op   279 KB/op   5683 allocs/op
```

One full interaction costs **~97 allocs and ~79 wire bytes**; the render+diff
primitive alone is ~57 allocs — dispatch, context, response envelope, and the
real send path add ~70%. The loopback-WS variant (~2.4× the harness) bounds what
real socket I/O adds on top.

### Fan-out to N subscribers (full pipeline per receiver)

| N | Topic publish (in-process) | TriggerAction (muster shape) | Topic publish (cross-instance Redis, miniredis) |
|---|---|---|---|
| 1 | ~57µs · 203 allocs · 136 wireB | ~25µs · 94 allocs · 60 wireB | ~238µs · 327 allocs · 136 wireB |
| 10 | ~275µs · 1025 allocs · 667 wireB | ~207µs · 941 allocs · 588 wireB | ~434µs · 1150 allocs · 667 wireB |
| 100 | ~2.4ms · 9229 allocs · 6.0 KB | ~2.2ms · 9398 allocs · 5.8 KB | ~2.2ms · 9352 allocs · 6.0 KB |
| 1000 | ~22ms · 91.3k allocs · 59 KB | ~24ms · 93.7k allocs · 57 KB | ~22ms · 91.3k allocs · 59 KB |
| 10000 | ~196ms · 920k allocs · 590 KB | ~183ms · 923k allocs · 563 KB | — (capacity sweep gated at 1000) |

- **Fan-out is linear through N=10000** — per-subscriber marginal cost is ~92
  allocs ≈ one single-connection interaction. The fan-out machinery itself
  (registry scan + enqueue) is noise; the per-receiver pipeline is the cost.
- **Capacity planning:** one publish to 10k subscribers ≈ 190-200ms wall /
  ~920k allocs / ~590 KB wire on this hardware; budget accordingly.
- **The Redis hop is a constant ~110-190µs per publish** (serialize + relay +
  remote dispatch, miniredis in-process) and is fully amortized by N≈100 —
  Redis traffic is O(1) per publish, not O(N). Relay-level round trip:
  `pubsub/BenchmarkRedisTopicRelay` ~110-130µs, 91 allocs. Real-network RTT is
  NOT modeled; see `BenchmarkRedisTopicRelay_RealRedis`. (Documented
  scaling-claim protection: no surveyed consumer app uses Redis fan-out.)
- Dead session handles cost ~0.9µs / 3 allocs per `TriggerAction` error
  (`BenchmarkTriggerAction_DeadHandle`) — muster-style prune-on-error is cheap.

### Chat-room append (shared history, whole-range re-render per receiver)

| history | peers | per message | allocs | wire |
|---|---|---|---|---|
| 10 | 10 | ~1.0ms | 6.3k | 1.3 KB |
| 100 | 10 | ~6.2ms | 42.9k | 1.3 KB |
| 1000 | 10 | ~33ms | 426k | 1.3 KB |
| 10000 | 10 | ~357ms | 4.29M | 1.3 KB |
| 100 | 100 | ~35ms | 394k | 11.9 KB |
| 100 | 1000 | ~347ms | 3.91M | 117 KB |

Server cost is **O(history × peers)** — every receiver copies and re-renders the
whole list — while wire cost stays **O(peers)** (~130 B/receiver: stable content
keys mean only the insert/remove ops ship). A 10k-message room costs a third of a
second of server work per message at just 10 peers: cap chat history.

### Wide-grid actions and large-document diffs

```
BenchmarkWideTableAction (50×20 grid, 1-cell toggle)   ~25ms/op   108k allocs   1519 wireB
BenchmarkLargeDocDiff/files=10,lines=100  (1k lines)   autokey ~28ms · 93.5k allocs · 6519 wireB
                                                       datakey ~30ms · 102k allocs · 305 wireB
BenchmarkLargeDocDiff/files=50,lines=200  (10k lines)  autokey ~242ms · 919k allocs · 13.1 KB wire
BenchmarkLargeDocDiff/files=100,lines=500 (50k lines)  autokey ~1.1-1.2s · 4.6M allocs · 32.6 KB wire
```

Two independent findings (both fed into [Known Bottlenecks](known-bottlenecks.md)):

1. **Server CPU/allocs scale with total rendered items, not with the change** —
   ~90-100 allocs (~25-30µs loaded) per grid cell / document line / list item per
   action, across three unrelated workload shapes. One O(1) mutation on a 50k-line
   document costs ~1.2s and 4.6M allocs. This is the dominant current bottleneck.
2. **Wire: content-hash auto-keys churn on in-place edits** — the edited item's
   key changes, so the diff re-ships the containing range (wire grows with the
   file's line count: 6.5→32.6 KB). Explicit `data-key` makes update wire **O(1)
   (~305 B steady-state)** at ~9% more allocs. Use `data-key` for large
   edit-in-place ranges (matches the guidance in CLAUDE.md).

### Upload modes (server-side cost per upload)

```
BenchmarkUpload_Proxied/64KB..16MB   700-1100 MB/s    114 allocs/op (constant across sizes)
BenchmarkUpload_Volume/64KB..16MB    190-435 MB/s     121 allocs/op (disk-bound, retained staging)
BenchmarkUpload_Direct               ~12µs/op          32 allocs/op (presign protocol only — bytes go browser→cloud)
BenchmarkUpload_Preview              ~7µs/op           19 allocs/op (metadata only — bytes stay on device)
```

Uploads are **not** a bottleneck: the Proxied stream is genuinely zero-copy
(allocation count independent of file size), Volume is disk-write-bound, and
Direct/Preview are microsecond protocol handling.

### HTTP Mode Optimization

HTTP POST handlers now cache templates per session group using `sync.Map`, enabling diff-based updates for HTTP mode:

**How it works:**
- First POST for a session group clones the template and caches it in `httpTemplates` (`sync.Map`)
- Subsequent POSTs diff against the previous tree, matching WebSocket behavior
- Previously each POST was a full render with statics — now only changed dynamics are sent
- Per-entry `sync.Mutex` handles concurrent access from multiple tabs in the same session

**Cleanup:**
- Background `httpTemplateSweepLoop` goroutine runs every 10 minutes
- Evicts cache entries for sessions no longer in the `SessionStore`
- Prevents unbounded memory growth on long-running servers

**Impact:** HTTP mode now benefits from the same bandwidth savings as WebSocket mode (65%+ reduction on updates).

## Scalability Characteristics

### Template Complexity

Allocation counts scale with template complexity (ns/op varies between single runs):

- **Simple fields:** 115 allocs/op, ~4.7 KB/op
- **Conditionals:** 87 allocs/op, ~4.0 KB/op
- **Ranges:** 182 allocs/op, ~7.6 KB/op
- **Nested:** 176 allocs/op, ~7.7 KB/op

### Data Size Scaling

Tree operations scale with data size:

- **10 items:** 6.9µs
- **100 items:** 63µs (10x data, ~9x time)
- **1000 items:** 663µs (100x data, ~96x time)

Scaling is roughly linear with fixed overhead — allocation counts scale at O(n) (266 → 2516 → 25763 allocs/op for 10x data steps), confirming the algorithm is linear, while timing includes per-iteration fixed costs that inflate the apparent ratio at smaller sizes.

### Concurrent Session Scaling

```
BenchmarkTemplateConcurrent/goroutines-1      3704 ns/op   3033 B/op    61 allocs/op
BenchmarkTemplateConcurrent/goroutines-10     3588 ns/op   3033 B/op    61 allocs/op
BenchmarkTemplateConcurrent/goroutines-100    4191 ns/op   3034 B/op    61 allocs/op
```

Per-session allocations remain constant under concurrency (61 allocs/op regardless of goroutine count, down from 170 in previous baseline). The ~3x reduction in allocations comes from Dynamics slice, shared statics, and buffer pooling. Allocation stability confirms no lock contention was introduced.

## Memory Usage

### Per-Session Memory

From benchmark allocations:

- **Initial render (one-time):** ~419 KB allocated (`BenchmarkTemplateExecute/initial-render`)
- **Subsequent render:** ~3 KB allocated (`BenchmarkTemplateExecute/subsequent-render`)
- **Small update:** ~2.2 KB allocated
- **Large update:** ~5.2 KB allocated

## Performance Testing

### Running Benchmarks

```bash
make bench
make bench-compare
```

### Regression Monitoring

CI runs benchmarks on every PR:
- Compares against baseline
- Warns on >10% regression (critical paths)
- Fails on >20% regression (critical paths)

### Profiling

```bash
make profile-cpu
make profile-mem
go tool pprof -http=:8080 profiles/cpu.prof
```

## References

- [Benchmarking Guide](benchmarking-guide.md) - How to run and interpret benchmarks
- [Known Bottlenecks](known-bottlenecks.md) - Current optimization opportunities
- [Tree Update Specification](../specifications/tree-update-specification.md) - Wire format details
