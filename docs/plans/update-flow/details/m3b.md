# Plan: M3b, one reply for each action, changed values only, and the checks of Diff and Encode

M3b repairs the replies of the server, sends only the changed values of a row, and gives Diff and Encode a check. It replaces the brief of 2026-12-20, which is on branch `m3a`. The owner's short page is [m3b.md](../m3b.md).

A line is one row of the [contract](m0b.md#contract). A push is an update that no action of this browser caused.

## State

Done: the audit of the brief, five trials, and Phases 0 and A to F (2026-12-24). The owner decided 1, 10 and 20 on 2026-12-24. Next: Phase G, which waits for the owner.

| Phase | What | Repos | Lines | Status |
|---|---|---|---|---|
| 0 | The repair of the stuck browser and the cut uploads goes from `main` into `m3a` | core | 0 | ☑ |
| A | One reply for each action, and a right copy without a WebSocket | core, client | 0 | ☑ |
| B | The raw push over Redis goes | core, docs | 0 | ☑ |
| C | One encoder, and one message for all apps | core, lvt, docs | 0 | ☑ |
| D | Only the changed values of a row | core, lvt, docs | 0 | ☑ |
| E | The checks of Diff and Encode, the rules of Build and Encode | core | 7 | ☑ |
| F | All suites, the speed, the docs | all | 0 | ☑ |
| G | Land it with M0b to M3a | all | 0 | ☐ waits for the owner |

At the end 34 of 52 lines are green. Work is on local branches `m3b`. They start from `m3a` in core, lvt and docs, and from `fix-row-gap` in the client.

The trial patches are in the owner's cache folder `livetemplate-m3b`, outside the repo. Use them as a source, not as commits.

## Decisions

The owner decided 1, 10 and 20 on 2026-12-24, each as written here.

**Scope**

1. The wire form of a list, the generated contract, the list of key attributes, the `<html>` field, the version warning, the one function for static HTML and the one key for each row move to M4.
   - alternative: all of them in M3b, as in the brief
   - because: 40,000 random cases (104,724 updates) found no bug in today's form, and M4 writes the only reader again. Two questions of the brief get no work. A new Go type for a slot saved only 7 to 11% of the allocations. A hidden part that opens again costs 10 KB compressed in handcar's Library. M3b makes no message that client 0.39.8 cannot read, so the warning has nothing new to say before M4

**Replies (Phase A)**

2. A template error and the rate limit get a refusal: see [Contract](#contract). The text is fixed, and the log has the Go error. The rate limit refuses before it reads the message, so its refusal has no action name.
   - alternative: send the Go error text | because: M3a decision 14 keeps it off the page
   - alternative: read the message first | because: a refused message must cost no JSON parsing
3. A failed upload action gets a normal reply: the tree, `success: false`, the errors of the app and its action. The reply is also `success: false` when a file did not arrive complete, or when the user removed it. The reply has only the errors of this upload. The page shows them too, until the next upload, and the errors of a form stay.
   - alternative: a refusal | because: the page must show the errors that the app set
4. Async work of an action whose template fails still runs.
   - alternative: none considered
5. A push has no `meta`. `errors` is always an object, and `Page.encode` sets it.
   - alternative: a field `push: true` | because: today's client already updates the page and leaves the form alone when `meta` is missing
6. Without a WebSocket, a GET drops the kept page. A failed write, or a request context that ended, drops it too, under the lock of the entry. The HTML answer with errors and the first tree of a WebSocket get the same rule. A GET drops the page at its start and at its end, because a post can run in between. An action that calls `ctx.Redirect` gets no update, because the browser does not read the body of a redirect.
   - alternative: the browser sends the number of its last update | because: that needs the reply design of M5
7. When the HTTP request of the waiting form fails, the client makes the refusal itself and gives it to `handleResponse`. The text stays in the form. A failed request of another element opens no form. `tree: null` from an older core is an empty tree. Only the answer to its own request opens a form that was sent over HTTP. A lost socket, a new connection or another message does not open it. When an action redirects to another page, the client goes to that page.
   - alternative: only unlock the form | because: `lvt:done` and `lvt:error` would not fire, and a page that waits for them stays busy

**Redis (Phase B)**

8. `PublishGlobal`, `PublishToGroup`, `PublishToUser`, `BroadcastMessage`, `BroadcastScope` and `MessageHandler` go. The four methods of `DynamicSubscriber` for group and user go. `Subscribe(handler)` becomes `Start()`, which opens the connection and the receive loop. Then `Page.mu` goes, and `pending` is a plain bool.
   - alternative: keep them deprecated | because: no app calls them, and they render the wrong state

**Encode (Phase C)**

9. One encoder writes the message in one pass from the tree, with today's bytes. Build uses it for the hash of a row without a key. `Page.Update` keeps its signature and writes the tree, the title and the table `S`, without `meta`.
   - alternative: also write `<`, `>` and `&` plain | because: it saves 3.5% after gzip and changes each saved message
   - alternative: `Page.Update` also takes a reply | because: M5 designs the reply

**Changed values (Phase D)**

10. A small list keeps one 64-bit hash for each text of each row, at each depth, in one flat array.
    - alternative: 32 bits, 48 KB and not 65 KB for 1,000 rows of four texts | because: a wrong match leaves an old value until it changes again or the page loads again
    - alternative: one hash for each row, as today | because: it cannot tell which value changed
11. The hash is `hash/maphash` with a seed for each process.
    - alternative: FNV over JSON text, as today | because: Diff and Retain then need 22,029 allocations and not 31 for one changed value
12. Diff gives its hashes to Retain, only when both lists have the same kind of key.
    - alternative: Retain makes them again | because: a list without a change then keeps its old arrays
13. A list whose keys are hashes of its rows keeps the key and one seeded 64-bit hash of each row, for each shape of row. `buildList` sets a flag for it. If a key stays and the hash differs, the list goes in full (rule `x5`). The record of Retain gets rule `q6` for such a list.
    - alternative: only the keys | because: a key is 48 bits of a hash without a seed, so a user could search for two texts with one key
14. Rules `j1` and `j2` become one: "send only the values that changed".
15. `TreeNodeEqual` compares `Range.StreamState`.
    - alternative: none considered
    - because: a list with one row and an empty list with the same HTML are equal today

**Checks (Phase E)**

16. Both checks run after the write, and only when the tool or its log runs (`WithInspect` or `LVT_INSPECT`). On a socket they run in the event loop. Over HTTP they run in a goroutine, after the lock of the kept page is released, and wait for the checks of the update before. The record is complete only after them.
    - alternative: also in `WithDevMode` | because: that option turns off the origin check (M3a)
17. The check of Diff uses the full old tree, and the check of Encode uses the typed changes. Neither uses code of Diff or of the encoder.
    - alternative: the small copy | because: it did not find a planted bad hash
18. Rule `i` is None for a message without static HTML. The contract gets four more example updates: a real fault (`bug-622.json`), and in `more.json` extra data (rule `x6`), a table `S` with two entries, and an empty list.
    - alternative: only the five updates | because: a constant None turns two of the lines green
19. A fault in the browser leaves `Fault` empty and the page "wrong" until M4. After a wrong update of the server, each later record of the page has its number in `Earlier`, because the page can still be wrong. A refusal is the message in the record of its action.

**After M3b**

20. M4 comes next, on local branches. The release of M0b to M3b and M1b come later, and before the work of M6 in handcar and tinkerdown.
    - alternative: release after M3b, then M1b | because: the owner keeps all work local for now

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `mount.go`, `action.go` | 2 to 6, 8 |
| core | `page.go`, `template.go`, about 30 root tests that call `page.Update` | 5, 8, 9 |
| core | `pubsub/redis.go`, `pubsub/types.go`, `docs/references/pubsub.md` | 8 |
| core | `internal/build/encode.go`, `internal/send/encode.go`, `internal/build/types.go`, `internal/keys/hash.go`. `internal/send/json.go` and `statics.go` are gone | 9, 11 |
| core | `internal/diff/list.go`, `compare.go`, `transition.go`, `payload.go`, `rules.go`, `helpers_compare.go`, `internal/diff/small.go`, `internal/parse/list.go` | 10 to 15 |
| core | `inspect_check.go`, `internal/send/apply.go`, `internal/send/same.go`, `internal/send/sizes.go`, `internal/parse/lists.go`, `internal/keys/step.go`, `inspect_record.go`, `inspect/recorder.go`, `inspect/browser.go`, `inspect/lines.go`, `inspect/stages.json`, `inspect/page.htm`, `inspect/exampleapp/data/` (with `more.json`) | 14, 16 to 19 |
| core | `docs/design/update-flow.md`, `update-flow-details.md`, `CODE_STRUCTURE.md`, `docs/references/api-reference.md`, `docs/specifications/tree-update-specification.md`, `CHANGELOG.md` | all |
| client | `livetemplate-client.ts`, `state/form-lifecycle-manager.ts`, `dom/loading-indicator.ts` | 5, 7 |
| lvt | `e2e/testdata/e2e/todos/*.golden.json`, `e2e/wire_format_test.go`, `e2e/livetemplate_core_test.go`, `e2e/component_funcs_test.go`, `lvtpb/audit_m4_test.go` | 5, 9, 10 |
| docs | `examples/update-readout/`, `content/guides/read-an-update.md`, `content/guides/scaling.md`, `content/client/index.md`, `content/reference/client-attributes.md` | 5, 8, 9 |

In M1b, tinkerdown passes `tree` of the message to `updateDOM`, which already expands table `S`. handcar's saved update payloads change.

## Assumptions to verify before building

- No app reads `lvt:updated`, `lvt:success`, `lvt:done`, `lvt:error` or `meta` after a push in a way that decision 5 breaks: search handcar, tinkerdown, docs, lvt and the other apps of the owner.
- An Async result needs no `meta` to open its form, because the action already got its reply.
- Client 0.39.8 applies an update of a row with only some of its values, and a push without `meta`. Run the new fixtures against it, not only against `fix-row-gap`.

## Phases

### Phase 0: take the repair

**Acceptance**

- [x] `git merge-base --is-ancestor` shows that `m3a` has the repair commit of `main`.
- [x] `TestStuckBrowser*` and the upload tests of the repair pass on `m3a`, and so do all other core tests.
- [x] A list of the parts of `faults.patch` that the repair replaces: `internal/session/registry.go`, `slow_client_test.go`, `stuck_browser_test.go`.

**Learn**: nothing new.

### Phase A: one reply for each action

**Audit**

- [x] The tests of `faults.patch` fail for each fault that is left after Phase 0.
- [x] A list of all calls of `sendTraced` and `sendUpdate`, each marked as reply or push.
- [x] A test posts a file, sends an action through the socket, and posts again. It shows if the kept HTTP page is behind (see Known gaps).

**Implementation**: decisions 2 to 7.

**Acceptance**

- [x] `/simplify` on the diff. A review by eight agents had it as one of its three topics. It confirmed 16 of 21 findings. Six of them change what core does, and each of these repairs has a test that fails without it.
- [x] `TestTemplateErrorAnswersTheAction`, `TestTemplateErrorKeepsAsyncWork`, `TestFailedUploadAction` and `TestRateLimitAnswerHasATree` pass. The first one also finds the Go error in the log and not in the message.
- [x] `TestUploadOfAnotherSizeIsRefused`: a file that did not arrive complete gives `success: false`.
- [x] `TestPushHasNoMeta`: a push, an Async result and a stream event have no `meta`.
- [x] `TestLostHTTPAnswer`, `TestLostHTTPAnswerBeforeAWaitingPost`, `TestBrowserLeavesDuringAPost` and `TestReloadOverHTTPStartsANewPage` pass.
- [x] `TestHTMLAnswerDropsThePage`: an HTML answer with errors, while a second post waits. `TestPostDuringAPageLoad`, `TestSocketStartsANewPage` and `TestRedirectKeepsThePage` pass too.
- [x] `TestErrorsIsAnObject` passes for each message with `meta`.
- [x] client: jest tests for status 500, a network error, a failed request of another element, `tree: null`, and a push during a waiting form. In each one, the typed text stays. After a failed request of the waiting form, `lvt:error` and `lvt:done` fire.
- [x] client 0.39.8 with a refusal, a push without `meta` and a failed upload: the same jest cases show what works and what needs the new client.
- [x] client: a jest test shows that an update without `meta` does not hide the loading bar of a running action.
- [x] `e2e/inspect`: in Chrome, a form with typed text opens after a template error, status 500, a network failure and the rate limit. It stays locked, with its text, when a push arrives first.

**Learn**

- Replies: the first tree, the answer to an action over both transports, the answer to `upload_complete`, and the refusals. Pushes: a group action, the results of `Async` and `Stream`, the raw push over Redis (3 places), and the update after `upload_start` or a bad chunk.
- The test with the two copies on the server shows the gap. A post sets a number to 1, the socket sets it to 2, and the next post sets it to 1. The answer is empty, and the browser shows 2. M5 owns this.
- Client 0.39.8 with the new core: a refusal opens the form and keeps its text, and a failed upload shows its errors. A push without `meta` changes the page, and the form waits. Only the loading bar goes too early. A failed request, `tree: null` and a redirect need the new client.
- A form opened after a successful action that redirected, with the text "The request failed". Only the review found this, because each test had an answer in JSON.
- The first repair of a form that lost its socket was incomplete. The first message of the new connection still opened the form, and an answer after it gave no event. A second review found this. A test of a lost connection must also connect again.

### Phase B: the raw push goes

**Audit**

- [x] `grep` finds no caller of the removed functions in the repos of [Files](#files-to-modify), handcar and tinkerdown. Only core itself, its docs and `scaling.md` in docs named them.
- [x] The tests in `pubsub/redis_test.go`. Deleted, because their method is gone or a second test does the same: `PublishGlobal`, `PublishToGroup`, `PublishToUser`, `SubscribeAndReceive`, `GroupBroadcast`, `UserBroadcast`. All others now use a group action or a user action. New: `Start`, `CloseStopsStart`.

**Implementation**: decision 8.

**Acceptance**

- [x] `/simplify` on the diff: three reviewers, for cleanup, concurrency, and tests with docs.
- [x] `go doc` finds none of the removed names, and `go test -race ./pubsub` passes against a real Redis with `Start()`.
- [x] `TestUpdateIsTheOnlyPath` and `TestPushDuringAsync` pass with a group action, 20 times with `-race`.
- [x] `go doc livetemplate.Page.Update` says that one goroutine at a time can call it, and that messages go in the same sequence.

**Learn**

- The global channel had a second job: its answer showed that Redis works, and a ring client panics without a channel. `Start` subscribes to `livetemplate:start` for this, and nobody writes to it.
- `Close` did not stop a `Start` that waits for a Redis without an answer. go-redis reads only the deadline of a context, not its cancel. `TestRedisBroadcaster_CloseStopsStart` failed before the repair.
- A broadcaster with `GroupActionSubscriber` and without `DynamicSubscriber` got no group actions. The two are now independent.
- `pubsub.md` was wrong in four places before this phase: it named functions that are gone, said that nobody unsubscribes, and gave the wrong direction and the wrong timeout for a failed start.

### Phase C: one encoder, one message

**Audit**

- [x] `TestWireFixtures` and the comparison with the old encoder pass before the change: 239,259 messages of the root tests are equal.

**Implementation**: decision 9. The old encoder moves into the test.

**Acceptance**

- [x] `/simplify` on the diff: three reviewers, for correctness, quality, and tests with docs.
- [x] `TestWireFixtures` passes without `-update`.
- [x] `TestEncodeRandom` passes: random trees with more than 10 slots, bad UTF-8 and equal static HTML in different arrays.
- [x] The root tests with the old encoder beside the new one find no difference (`LVT_ORACLE=1`), in 1,474,250 messages.
- [x] `TestOneMessage`: after the first message, `Page.Update` and a push of the live handler write the same bytes for one state.
- [x] `TestEncodeAllocs`: at most 5 allocations for the first page of 1,000 rows.

**Learn**

- The encoder walks the tree two times: first it counts the static HTML, and then it writes. The trial wrote one time and filled holes in the text later, with much more code. The bytes are written only one time in both.
- The old encoder in the test shares no code with the new one. The encoder of the trial test called `MarshalJSON`, which this phase replaces, so it compared the new code with itself.
- `TestWireFixtures` does not see a wrong sequence of more than 10 slots. Only `TestEncodeRandom` does.
- A byte that is not UTF-8 is now `\ufffd` in a message, and before it was the character itself. JSON reads both as the same text.
- `BenchmarkEncode`, old and new in turns: 10.8 ms and 0.38 ms for the first page of 1,000 rows, 7.7 and 1.4 µs for one row, 4.1 and 1.0 µs for one text.
- With the race detector, `sync.Pool` drops buffers, so a test that counts allocations fails there. The hook runs without `-race` and CI runs with it. Only the review found this. Such a test skips when `raceEnabled` is true.
- The guide "Read an update" in docs shows the message of `Page.Update`, so its example changed. Two saved messages of lvt now have a table `S`.

### Phase D: only the changed values

**Audit**

- [x] The saved messages that change are only these: 3 of 27 wire fixtures, 7 cases of `TestCompare`, one message of `TestSpecificationCompliance`, `TestStreamMode_FullDynamicsMapInvariant`, `TestTransitionToStreamMode_HomogeneousFires`, one lvt golden, and update 3 of the example app.
- [x] `TestShrunkListIsNotEmpty` fails before the change. `TestLastRowGoes` already passed.

**Implementation**: decisions 10 to 15. The memory limits of `TestRangeRetainedMemory_LegacyVsStream` go from 4.0 and 5.0 to 3.0 and 3.8. The recording of the example app is made again in Chrome.

**Acceptance**

- [x] `/simplify` on the diff: three reviewers, for correctness, cleanup, and tests with docs. The first one found no fault in 223,809 random updates.
- [x] `TestShrunkListIsNotEmpty` passes, and `TestLastRowGoes` still passes for 22 forms of a list.
- [x] `TestSmallIsAsFull` passes: the message from the small copy is the message from the full rows, except for a list with a repeated key.
- [x] `TestSameKeyOtherRow`: a list with hash keys goes in full when a key stays and its row differs.
- [x] `TestHashesOfDiffAreKept`: an unchanged list keeps its old arrays, and a list that changes its kind of key gets new ones.
- [x] `TestDiffAllocs`: at most 40 allocations in Diff and Retain for one changed value in 1,000 rows.
- [x] `TestNoHashLeaves`: two processes write the same messages and the same records for the same updates.
- [x] `inspect/stages.json` and `internal/diff/rules.go` have no rule `j2`.
- [x] `TestFuzzUpdateParity` passes with 4,000 cases on four seeds.
- [x] client: `npx jest wire-fixtures` passes with `LIVETEMPLATE_FIXTURES_REQUIRED=1` on `m3b`. On 0.39.8 the 3 changed fixtures pass. The same 11 others fail there with the messages from before this phase and with the new ones.
- [x] `TestOpenPageMemory`: an open page with 1,000 rows of four texts keeps at most 70 KB (it is 58 KB). The table of `BenchmarkWideTableAction` without a `data-key` keeps at most 20 KB (it is 3 KB).
- [x] `TestChangedValueIsSmall`: one changed value in the list of `BenchmarkRangeDiff_Stream/Update/1000` is 40 bytes.
- [x] `e2e/inspect` in Chrome: all tests of the tool pass.

**Learn**

- After Phase C, the recorder of the example app saved the first message as the tree. That message now has the tree in `tree`, so the recording was wrong. The hook of core does not run `e2e/inspect`. Thus, each phase that changes a message must run it.
- Client 0.39.8 fails 11 of the 27 fixtures, for example each list with a special character in a key. The earlier text of the plan said that all pass.
- `newList` made two equal maps when no key changed. Without the second one, a list of 1,000 rows without a change needs 0.20 ms and not 0.30 ms.
- `internal/build/fingerprint.go` had only one caller left, so it is gone. `sameHTML` compares the rows directly.
- The third reviewer planted about 25 faults. The tests did not see seven of them, for example a hash that ignores an inner list, and a small list that nobody made. The new tests now find each of the seven.
- The example app now has no update with extra data. `bug-622.json` still has one, from v0.39.6. Phase E adds one for the judge (decision 18).

### Phase E: the checks

**Audit**

- [x] Each of the [planted faults](#planted-faults) still applies to the code. Eleven did. Two had no effect after Phase D and changed, and one is new.

**Implementation**: decisions 16 to 19. `Build` notes rules `n` and `k` when it makes the list. The recording and `answers.json` are made again, and the owner sees each answer that changes (updates 2 and 4: rule `i` is None).

**Acceptance**

- [x] `/simplify` on the diff. One of three reviewers did it, and the other two looked for bugs and weak tests.
- [x] `TestInspectServerLines`: 28 server lines are green.
- [x] `TestApplyFixtures` and `TestApplyRandom` pass: old tree plus message is the new tree, for 27 fixtures and 5,000 random cases (`-rapid.checks=5000`; a commit runs 100). `TestChecksRandom` does the same for the checks in a record.
- [x] `TestPlantedFaults`: each fault turns its line red, and the record of a fault in Diff or Encode has the correct rule. `TestChecksNameTheRule` compares the full reason, and runs with each commit.
- [x] `TestJudgeCatchesLostValue` passes with `bug-622.json`, and `TestInspectMoreExamples` with the three examples in `more.json`.
- [x] `TestChecksAfterTheWrite`: the browser gets the bytes while a slow check still runs, and the record is complete only after the check.
- [x] `TestFaultInTheBrowser` in Chrome plants a fault in the browser: `Fault` is empty, and the page is "wrong".
- [x] After a wrong update of the server, the next record names that update, and the tool does not blame the browser: `TestChecksNameTheRule`, `TestLogNamesTheFault`, and "an earlier fault" in `TestLivePage` in Chrome. Over HTTP the checks run in the order of the updates (`TestChecksInOrder`).
- [x] `TestInspectRefusal`: the record of a refused action has the refusal, and a push with a template error says that core sent nothing.
- [x] `TestInspectOffSendsSameBytes` passes, and `BenchmarkPageUpdate` has the same allocs/op as before Phase E with the log off.
- [x] `TestContract` in `e2e/inspect`: the page of the tool shows "34 of 52 lines are green".

**Learn**

- The full tree of an update starts right again after a fault. Thus, the next update passed its checks, and the text blamed the browser. `Record.Earlier` now has the number of the first wrong update of the page.
- A check needs a test that makes it fail. 62 of 90 faults that a reviewer planted in the checks passed the tests of a commit, because all pages in them were correct.
- Two row keys that differ only in bytes that are not UTF-8 are one key in a message. Diff takes them as two, so an update can change the wrong row. The check of Diff now finds this. The one key of each row in M4 repairs it.
- After Phase D, no form of a list gives more data than the other. "No list becomes small" is thus a fault of Retain only.
- The size of an update did not count the values in a list inside a row.
- A planted fault that no test sees is a missing test until it is proven to have no effect. One such line was removed and came back: it finds a `null` in a message.

### Phase F: all suites, the speed, the docs

**Acceptance**

- [x] `/simplify` on the full diff of core, with a second review of the client. Core `7b98ad5f` has 328 lines less.
- [x] All tests of core, client, lvt, `lvtpb` and docs pass on the local branches, browser suites included. The random tests pass 5,000 cases each with seeds 61 and 62.
  - The client also passes on the final code with core's saved updates: 1,700 tests.
  - With its switch on, the test of an idle WebSocket in `lvtpb` (`TestAudit_A3_WebSocketOutlivesServerTimeouts`) passes without the race detector. With it, the detector finds a race in the cron timer of PocketBase at shutdown.
  - `TestEditModalReopenFix` in lvt asked for its app at a wrong address, so it never ran on Linux. With the repair and a running app, it passes.
  - Not run in docs: 35 picture checks, which ask Claude to judge a screenshot.
  - Not run in lvt: two tools that take screenshots of a running app, and the tests that deploy to Fly or Docker.
  - Not run in the client: one test that is switched off in the source, about a shadow root in a template. The plan of M4 deletes this code.
  - Not run in `e2e/inspect`: `TestRunningCopy`, which needs the address of the always-on copy.
- [x] The first message of the 200-row table in a copy of tinkerdown is less than 25,000 bytes: 20,157, and 174,564 before.
- [x] The benchmarks of core, `m3a` against `m3b`, six runs in turns: `benchstat` shows no growth of B/op or allocs/op. Growth of sec/op stays below 5%, or has p ≥ 0.05. `TestOpenPageMemory` judges the kept memory. Result of 173 benchmarks: no growth of B/op or allocs/op, and 75 are faster. `TreeNodeCreation/nested-medium` had 7.5% more time (p = 0.009). In ten longer runs it had 2% more (p = 0.39), so this was noise.
- [x] In `update-flow-details.md`, each "Not true today" line under Build, Diff, Encode and Retain is gone, except six. M4 owns the key made twice, the two forms of a list, the key attributes, and the functions for the static HTML ([decision 1](#decisions)). The bytes `\u003c` and the record that moves before Send stay.
- [x] `details/m4.md` and `details/m5.md` list the gaps below, and `details/m5.md` no longer lists what Phase A did.

**Learn**

- The audit of M4 found a fault of Phase A: a page script could no longer replace `client.send`. The repair is in the client, with a test.
- A reviewer proposed to remove a check in the GET of a page, for speed. A page at `/files/app.js` would then get an empty update after a reload. The case is now a test.
- `TestPlantedFaults` replaces exact lines of the source. A clean-up of `internal/diff` changed one, and only the Chrome suite of the tool finds this, because the commit hook does not run it.
- A test that builds an app with `go build` took the released core. `GOFLAGS=-overlay` gives it the local one, and `-modfile` does not.
- `Page.Update` now writes `{"tree":…}` around the changes, so each message has 9 bytes more. `RangeFullSwap_Simple`, `RecursiveUpdate` and `Counter/Dashboard/payload-size` show this. Compare such sizes with a fixed number of rounds, because the size depends on the round.
- The 173 benchmarks have no wide row. A trial with 200 rows, 40 columns and one changed value in each row gives 4.0 MB per update, and 7.5 MB in `m3a`. The message has 5,996 bytes, and 114,897 in `m3a`.

### Phase G: land it

- [ ] The owner approves the merge and the releases of M0b to M3b.
- [ ] Client first, then core, then lvt on the same day.
- [ ] Before the client release, each app that loads the newest client gets a fixed version. With core 0.39.10, the client of M3b shows 9 of 25 saved updates wrong, and client 0.39.8 shows 12. Three of the 9 are right with client 0.39.8: `quoted-keys`, `two-lists-same-keys` and `typed-keys`.

## Constraints

- No push, pull request or release until the owner says so.
- The bytes of a message change only in Phase A (replies), Phase C (`Page.Update`) and Phase D (rows). Each commit says which saved messages it changes.
- The seeded hashes never go into Redis, a record or a message.
- With the log off, an update does no work for the tool.
- One heavy job at a time, through `heavy`. A commit runs the tests of its own repo, and the browser suites of lvt and docs run once, in Phase F.
- The always-on copy of the tool stays on branch `m0b`.

## Known gaps

M5 owns these:

- Without a WebSocket, a small reply can get lost with no error on the server. In a trial, the server saw the end of the connection in 3 to 27 of 40 runs.
- Without a WebSocket, all tabs of one browser share the kept page. A change in one tab can be missing in the other.
- A page with a WebSocket still posts a file over HTTP. The two copies on the server do not know each other.
- The client opens a waiting form for each message with `meta`, and does not compare the action. Thus, the reply to an upload, to a typed text or to a refused ping can open a form too early.
- A template error in a push is only logged.
- Without a WebSocket, an action that redirects to another live page loses its flash message. The browser's request follows the redirect and uses the message, and then the client loads that page again.
- Without a WebSocket, two posts at the same time can arrive in the wrong sequence. The client applies each answer when it arrives.

M4 owns this: the client puts a row without an end tag in the wrong place when text follows the list.

No step owns these: a list whose rows have different shapes, or a list in its rows, keeps the full rows if it has a `data-key` (798 KB and 267 KB in the trial). A small list with a repeated key goes in full at each update.

## Contract

| Message of the server | `tree` | `meta` |
|---|---|---|
| First tree | full | `success: true`, `errors: {}`, capabilities |
| Reply to an action or an upload | the changes | `success`, `errors` by field, `action` |
| Refusal | `{}` | `success: false`, `errors: {"_general": text}` and `action`, or `errors: {"_rate_limit": text}` without `action` |
| Push, Async result, stream event | the changes | none |

The rules that change in `inspect/stages.json`. List `q` has the sequence `q1`, `q2`, `q3`, `q4`, `q5`:

| ID | When | Then |
|---|---|---|
| `j1` | A row changed | Send only the values that changed |
| `q2` | The keys are hashes of the rows | Yes: keep the key and one hash of each row |
| `q5` | None of these | Yes: keep the key and a hash of each text, and the form of one row |
| `p0` | The template returns an error | Keep the old copy, and send a refusal if this is a reply |

### Planted faults

`TestPlantedFaults` in `e2e/inspect/faults_test.go` has each of them.

| Fault | Where | What must go red |
|---|---|---|
| No new order when a row is gone | `orderRows` | check of Diff |
| Two texts of one length are equal | `textHash`, `DeepEqual` | check of Diff |
| An update of a row leaves out slot 3 | `changedValues` | check of Diff |
| No row is removed | `removeRows` | check of Diff |
| The key and the hash of a row skip its last slot | `internal/keys/hash.go`, `writeNode` | check of Diff |
| A row goes after the wrong row | `addRows` | check of Diff |
| Encode loses slot 1 | `Page.encode` | check of Encode |
| The encoder loses slot 2 | `treeWriter.slots` | check of Encode |
| Each part gets number 0 in table `S` | `staticHTML.table` | check of Encode |
| HTML that occurs one time goes into `S` | `staticHTML.table` | rules `i` |
| Build loses the rows of a list | `recorder.endList` | rules `n` |
| No key is one value | `internal/parse/keys.go` | rules `k` |
| An update of a row has a value that did not change | `changedValues` | reason of extra data |
| No list becomes small | `keepRule` | rules `q` |

Phases C and D replaced some of these functions, so the faults moved to the new ones. After Phase D, a full list and a small list give the same update. Thus, "no list becomes small" no longer sends extra data, and a new fault takes its place.

## Risks

- **High: a push without `meta` changes what an app sees.** `lvt:updated` then has no `success`. Act: the search in Assumptions comes first. If an app needs it, decision 5 goes back to the owner.
- **High: a check that is always green.** The two checks passed in all five example updates of the trial. Act: Phase E starts with the planted faults, and a line turns green only with a fault that makes it red.
- **Medium: `mount.go` changed in the repair on `main` and in M3a.** Act: Phase 0 is a step of its own, with all core tests.
