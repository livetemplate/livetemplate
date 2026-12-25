# Plan: M5b, one way through the server for each message

M5b makes one function for each message that a page gets, on both transports. It also makes a connection smaller. The owner's short page is [m5.md](../m5.md).

The transport is the way of a message: WebSocket or HTTP. A push is an update that no action of this browser caused. The handler is the function that `net/http` calls for a request. A field without a tag has no `lvt:"persist"`, so core does not store it.

## State

Done: the audit, a second agent that tried to refute it, a third that looked for gaps, a trial of the memory, the answers of the owner (2026-12-25), and the code and the speed of Phase A. Next: the browser tests of docs for Phase A. Phase B starts when M5a and `ctx.ResetField` of M4b are on this branch.

| Phase | What | Repos | Lines | Waits for | Status |
|---|---|---|---|---|---|
| A | The WebSocket code in small functions | core | 0 | M4b Phase A | ☐ |
| B | One function for each message, and an error for an unknown action | core, client | 4 | A, and M5a | ☐ |
| C | A save writes only the changed fields | core | 0 | B | ☐ |
| D | The page id: a file action uses the page of the WebSocket, and `IsReconnect` is correct | core, client | 0 | C | ☐ |
| E | Without a WebSocket, one copy of the page for each tab | core, client | 0 | D | ☐ |
| F | Less memory for each connection | core | 0 | D | ☐ |
| G | All suites, the speed, the docs | all | 0 | E, F | ☐ |

At the end 49 of 52 lines are green. Work is on local branches.

The patches and tests of the trials are in the owner's cache folder `livetemplate-m5`, outside the repo. Use them as a source, not as commits.

## Decisions

The owner's rule of 2026-12-25: a decision must be good for every customer of LiveTemplate and for later uses. What the owner's own apps do today only shows what a change can break.

**The structure (Phase A)**

1. `handleWebSocket` becomes a struct with small functions: open, read, loop, close. The handler stays until the connection ends. This phase changes no behavior.
   - alternative: together with Phase B | because: moved lines and changed rules in one commit are hard to review. The trial has 522 new and 454 old lines

**One function for each message (Phase B)**

2. The goroutine that reads also answers a ping, before the rate limit. It runs no action.
   - because: today a ping waits behind an action of the app. The client then closes a good connection
   - alternative: the reader runs the actions under a lock, which saves one goroutine | because: it then cannot answer a ping during an action
3. One function takes a message and gives a reply. It has the causes action, link, upload, push, Async result, stream, remount, tab sync and full page. A transport reads the message before it, and writes the reply after it. The table [Causes](#contract) says what each cause does.
   - An action never gets its own Publish or its own tab sync, on both transports. The end of an upload can start an Async, as an action can
   - alternative: one function for WebSocket and HTTP actions only | because: there are five copies today, and the copies for a push and for Async have faults of their own
4. The rules of `m` and `r` are two lists. The first rule that fits decides. The order is in [Contract](#contract).
5. An action that no method handles keeps the old data and gives an error, "This action does not exist." The log has the name of the action.
   - Three causes give no error: `submit` from a form without a named button, the end of an upload, and a push. Their method is optional. The Enter key in a search field sends `submit`, and a page that reacts to each typed letter needs no such method
   - alternative: a check when the app starts | because: it gives a wrong warning for a form that posts to a different route
6. A push does not clear the field errors. Only an action of this page does.
7. If the template has an error in a push or an Async result, the browser gets an error message without a page. The client fires `lvt:error`.
   - alternative: only the log, as today | because: the app then cannot show that "Loading" does not end
8. If the app refuses an upload at its start, the browser gets the reason for each file, and shows it at the field.
9. If a method panics, the user gets an error, and the log has the stack. The connection stays.
   - alternative: close the connection, as today | because: in Phase F, a panic without a `recover` stops the process
   - The state is the value from before the action, and nothing is saved. If the method changed a slice or a map in place, this change stays in the page, as for an error today. The docs say that a method copies a slice before it changes it

**Stored fields (Phase C)**

10. A save writes only the stored fields that this action changed. Core compares them as JSON before and after the action. A lock for each session group protects the read and the write of the save, and not the method.
    - Two actions at the same moment that change the same field can still lose one change. M5d repairs it for one tab, because the client then sends one request at a time
    - because: today a save writes all stored fields of its tab, and so it writes old values back
    - Two servers at the same moment can still lose one change, as today. It is in [Known gaps](#known-gaps)
11. The value of a session group in the store has one entry for each path, and at most 50 of them. The path that was not used for the longest time goes first. The interface `SessionStore` does not change, so the store of an app still works. Data in the old form counts for the first path that reads it. The map `httpLastPaths` goes.
    - because: today a second tab on a different path of the handler deletes the stored fields of the first. After this step, a user who comes back to the first path finds them again

**The page id (Phase D)**

12. The first message of a page has a random page id. The client keeps it only in the memory of the script, and sends it with each later request and with each new connection. A page load has a new id. A link to a different path keeps the id, but not the data.
    - The id only finds a page. Core also compares the user, the session group and the path. The session group alone is not sufficient, because an app with its own sign-in can have two users in one group
    - After a break of the connection, the page starts again as today. Fields without `lvt:"persist"` go back to their first value. Owner, 2026-12-25
    - alternative: the server keeps the page for 60 seconds | because: the owner did not want it. So M5d must not save clicks. In a test, a saved click then deleted the wrong row
    - alternative: the id in the HTML or in `sessionStorage` | because: Back and a duplicated tab then give two tabs one id
13. An action with files goes over HTTP, as today, but it names the page. It then runs in the turn of the WebSocket, on the same data. The WebSocket sends the update, with the number of the action. This is also for uploads in the mode Proxied and for the end of a direct upload.
    - If the action ran, HTTP answers with status 204 or a redirect. If core refuses the request before that, HTTP answers with the status of today, and the form shows the error
    - If this server does not have the page, or its WebSocket is closed, the action runs as an HTTP action without a page. If the queue is full, the request waits. If the WebSocket closes during the wait, the action does not run, and the browser gets an error
    - because: today there are two copies of the page, and the next click writes the old data back
    - This changes decision 5 of [M4b](m4b.md): an action with files has a number, if a WebSocket is open
    - The files of its form follow [the rule of M5f](m5.md#m5f-files-over-http)

**One copy for each tab (Phase E)**

14. Without a WebSocket, the server keeps one copy of the page for each tab, and an answer has only the changes. Owner, 2026-12-25. The copy is the tree that the browser shows. It does not have the data of the app.
    - Each POST request starts from the stored fields and runs `Mount`, as today. So a check of the rights in `Mount` runs each time, and `handler.Close` needs no change
    - A request says which number its page shows, and an answer has its own number. If the copy has a different number, or if the server does not have the copy, the answer is the full page. This repairs an answer that got lost
    - The client does not use the tree of an answer that starts from a different number than its page. It then asks for the full page
    - All copies together use at most 64 MB. This is about 34,000 tabs with 20 rows, or 1,000 tabs with 1,000 rows. Above it, the oldest copy goes, and its tab gets a full page one time. The time limit and `WithEphemeralSweepTTL` stay as today
    - A lock for each copy is around the build and the answer, and not around the method. So a slow action does not stop the other clicks of its tab
    - because: today one copy is for a session group, so two tabs share it. A lost answer leaves up to 40 of 40 pages wrong
    - alternative: a fixed number of copies | because: it is too small for a large site with small pages, and too large for a small server with large pages
    - alternative: no copy and always the full page | because: the owner wants small answers. The full page has 2.4 KB for 20 rows and 102 KB for 1,000 rows
    - alternative: the server also keeps the data of the app | because: `Mount` then does not run for each action, and a person who lost the rights keeps the page
    - Cost, for each open tab: 1.9 KB for 20 rows and 64 KB for 1,000 rows
15. The Async of an action over HTTP runs before the answer goes out, and ends if the browser goes away. An Async in `Mount` does this only for the JSON request of a page without a WebSocket. In a page load, it does not run.
    - The docs say that the `WriteTimeout` of the server must permit the time of this work. Apps from the generator have 15 seconds
    - A stream over HTTP gives a warning in the log
    - alternative: drop it with a warning, as today | because: "Loading" then stays for ever. The cost is that the user waits
16. `IsInitialMount`, `IsNewConnect`, `IsReconnect` and `ConnectKind` stay. Owner, 2026-12-25. `IsReconnect` gets the meaning of its name: this page had a connection before. The client says it with the page id in the address of the WebSocket.
    - because: today `IsReconnect` means "a field was stored", so it is also true for the first connection after a page load
    - `IsNewConnect` is true for the first connection of a page. The JSON request for the first tree also counts as this, because `IsInitialMount` counts one page load two times today. This request can still set a cookie and redirect
    - Core takes the id out of the address before `Mount` reads the query

**The memory (Phase F)**

17. The writer goroutine starts when there is something to send, and ends when the queue is empty.
18. A connection keeps one copy of the first request, and reads with a buffer of 256 bytes.
19. The handler ends when the WebSocket opens, and a goroutine of core continues. It is the last commit of the phase, and it goes in only if its criteria pass. Owner, 2026-12-25: yes, if the criteria pass.
    - It must be safe with every router and every middleware, and the app must not have to know about it. Tests with three routers alone do not prove this
    - because: this saves the most memory, 58 to 37 KB for each viewer
    - One `recover` is around each message, and one is around the start and the end of the connection. So a panic in `Mount`, `OnConnect`, the action guard, a topic check, a presigner, the template or `OnDisconnect` does not stop the process. If `Mount` or `OnConnect` has a panic, the connection closes, as it does for an error today
    - The context of an action keeps the values of the request, but it does not end with the handler. The danger is a value whose memory the router uses again for a different request
    - The audit of the phase compares three ways. Core finds such a value and refuses it with an error. Or core gives an action only values that cannot change. Or the handler stays, and only its memory gets smaller
    - A missing value must never look like "allowed"
    - If no way is safe for every router, the handler stays. A sentence in the docs is not a repair
    - alternative: the handler stays | because: it needs approximately 52 KB for each viewer. This number is an estimate, because decisions 17 and 18 were measured only after decision 19
20. The event loop does not start on demand.
    - because: it saves 5 KB more, but updates were 2% to 32% slower in its best version
21. This plan does not change the cost of a stream, about 6 KB for each viewer. A trial found a way for news that needs no goroutine for each viewer. It goes into [M5g](m5.md#m5g-news-and-shared-updates).
    - The owner's rule of 2026-12-25: speed and memory do not depend on a choice of the app, and only the fastest way is available. A stream must cost less than a `Publish`

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `mount.go`, `connection.go` (new), `run.go` (new), `page.go`, `async.go`, `stream.go`, `topic_runtime.go`, `session_impl.go`, `each_cause_test.go` (new) | 1 to 9, 15 |
| core | `state.go`, the stores in `internal/session/`, `internal/session/registry.go` | 10, 11, 17, 18 |
| core | `page_id.go` (new), `internal/send/response.go`, `internal/send/message.go`, `internal/upload/protocol.go` | 7, 8, 12 to 14 |
| core | `context.go`, `topic_context.go`, `template.go`, `mount.go` | 14, 16, 19 |
| core | `e2e/connmem/` (new, the program that measures the memory), `e2e/routers/` (new, with its own `go.mod`, so core gets no new dependency), `.github/workflows/routers-e2e.yml` (new) | 17 to 19 |
| core | `inspect/stages.json`, `inspect/lines.go`, `inspect/browser.go`, `inspect/page.htm`, `inspect/exampleapp/data/`, `e2e/inspect/` | 4 |
| core | `CLAUDE.md`, `docs/design/update-flow-details.md`, `docs/design/CODE_STRUCTURE.md`, `docs/references/`, `docs/specifications/tree-update-specification.md`, `docs/guides/new-contributor-walkthrough.md`, `CONTRIBUTING.md`, `CHANGELOG.md` | all |
| client | `livetemplate-client.ts`, `transport/`, `upload/`, `types.ts`, `state/decode.ts` (from M4a), `state/open-actions.ts` (from M4b) | 7, 8, 12 to 14 |
| lvt | `e2e/` (the test for the helpers of `Mount`) | 16 |
| docs | `content/recipes/pubsub.md` and `api.md`, `controller-pattern.md`, `navigate.md`, `server-actions.md` in `content/reference/`, the five demos without a WebSocket | 14 to 16, 19 |

## Assumptions to verify before building

- What an app loses with the new meaning of `IsReconnect` (decision 16), and what the changelog tells it to use.
- The browser suites of handcar and tinkerdown did not run with the new versions. handcar comes from a core that is many versions old.
- PocketBase gives its own objects back after the handler. Find out if a request that core keeps can read them (decision 19).

## Phases

Each phase starts with its audit, and changes this plan before the code. `heavy` is a local command that runs one large job at a time. A measurement of the speed has 10 rounds, in turns with the commit before. It uses the benchmarks `CompositeUpdate_LoopbackWS`, `TopicFanout_FullPipeline` and `TriggerActionFanout` with 1, 10, 100 and 1,000 viewers, on 1 and on 8 processors. The same commit against itself shows the noise first. If a median is more than 5% slower, the phase stops, and the owner decides.

### Phase A: small functions

- [ ] `/simplify` on the diff.
- [ ] All tests of core pass with no changed test, also with `-race`. The browser tests of docs pass.
- [x] The speed, with `heavy --measure`. On one processor, the median of each benchmark is at most 4% slower than before, except one. That one had rounds between 18 and 45 ms for the same old code, and its fastest round is 2% slower.
- [x] On eight processors, 100 viewers take 1.27 ms, and it was 1.25 and 1.29 ms (25 rounds). With 1,000 viewers, the medians are 6% to 8% faster, but the rounds differ by a factor of two.
- [x] `connmem` with 1,000 viewers and two streams: at most 60 KB for each viewer. It was 73.6 KB, and now it is 57.9 KB.
- [x] A test with 35 cases compares each call, log line and message of the old and the new code, in sequence. They are the same.

What this phase showed:

- Small functions alone made an update for 1,000 viewers 25% slower. The garbage collector halves the stack of a waiting loop, and the next update grows it again. This costs approximately 4 microseconds for each viewer.
- A reserve of 3 KB on the stack of the loop stops this. The speed is then the same as before. The memory is 57.9 KB, and without the reserve it was 49.9 KB.
- The numbers in decision 19 are from before this phase, so Phase F measures them again.
- The function names in `inspect/exampleapp/data/answers.json` change when code moves. No other test data changed.
- Three faults are older than this phase. Phase B decides where each one goes:
  - A connection can open while `Shutdown` runs. It then gets no close message, and `Shutdown` can wait until its time limit.
  - When one WebSocket closes, core deletes the upload folder of the session group. A form post of a different tab can still use it.
  - A comment says that `Mount` stops when the browser goes away. It does not stop.

### Phase B: one function

`TestEachCause` has 71 lines, and 26 of them have a value of today and a value of this plan. Phase B makes the second value true. The audit of the phase must answer these points first. Phase A found them with this test:

- With a slow action and two waiting clicks, the reader stops and does not read the ping. Decide how many messages can wait, and what happens above this number.
- `Connection.Reply` can wait 5 seconds, so the reader must not use it for the pong. Name a different way.
- The client sends the `name` of a form as its action. So `<form name="filter">` without a method `Filter` gets the error of decision 5. An empty action name in a JSON request also gets it.
- A missing method that is optional does not save and does not publish, as today.
- A remount and an action of a different tab still remove the field errors. Decision 6 says that only an action of this page does. Make them agree.
- For an HTTP action beside a WebSocket, "never its own Publish" needs the page id of Phase D. The Async over HTTP needs Phase E.
- A refused start of an upload over HTTP has the status 403 today. Decide if it keeps the status and also gets a reason for each file. Each refused file needs its own id.
- An event of a stream also sends nothing after a template error. A panic in an Async result has no stack in the log, and the user gets no error.
- After an action that failed, its Async and its stream still start, but its Publish does not go. Decide one rule.
- A second action while an Async runs sets `.lvt.Pending` to false, so "Loading" ends too early.

- [ ] `/simplify` on the diff.
- [ ] `TestEachCause`: a table with each cause on each transport compares the state, the errors, the reply and the save.
- [ ] `TestM5PongWaitsForASlowAction`, `TestM5PushDropsErrors` and `TestM5TemplateErrorInPush` of the audit pass. They fail before the change. `TestM5Guard` proves nothing, and the two lines of `TestEachCause` about the guard take its place.
- [ ] A client test shows that an error without a page fires `lvt:error` and does not change the page. In Chrome, a refused upload shows its reason at the field.
- [ ] An unknown action gives the error on both transports. `submit` without a method, the end of an upload and a push give none.
- [ ] A panic in an action gives an error, and the next action works.
- [ ] `TestAsync_ResultWaitsForRoom` of the trial for news passes: the result of an Async arrives also if the queue of the page is full, and "Loading" ends. Today the result is lost.
- [ ] The value of Action and the rules `m`, `r` and `t` are green, and `TestRoadmapTable` passes. A record of a browser with rules of Click is accepted.

### Phase C: stored fields

- [ ] `/simplify` on the diff.
- [ ] `TestM5OldValueOfAnotherTab` and `TestM5OtherPathDropsStoredFields` pass, with each store and with `-race`.
- [ ] Two POST requests at the same moment that change two different fields keep both changes.
- [ ] A store in the old form gives its data to the first path that reads it.

### Phase D: the page id

- [ ] `/simplify` on the diff.
- [ ] `TestM5FileBesideSocket` and `TestM5FileBesideSocketPage` pass. The progress of the file shows only in its own tab.
- [ ] An action with files works if the server does not have the page, and the HTML shows its result.
- [ ] A different user in the same session group who sends the id gets nothing of the page. A link from `/a` to `/b` on the same handler gives `/b` no data of `/a`.
- [ ] In Chrome: the first connection after a page load has `IsNewConnect`, also with a stored field. After the network stops for 5 seconds, the new connection has `IsReconnect`. A reload has `IsInitialMount` and then `IsNewConnect`.

### Phase E: one copy for each tab

- [ ] `/simplify` on the diff.
- [ ] `TestM5TwoTabsHTTP`, `TestM5LostSmallAnswer` and `TestM5AsyncOverHTTP` pass. After a lost answer, 0 of 40 pages are wrong.
- [ ] With 1,000 rows and one changed row, the answer over HTTP has the same tree as the answer over the WebSocket.
- [ ] 100,000 browsers without a cookie keep at most 64 MB of copies. A tab without a copy gets a full page, and then small answers again.
- [ ] A person who loses the rights in `Mount` gets no more data with the next action.
- [ ] A slow action and a fast one in the same tab: the fast one gets its answer first, and the page is correct after both.
- [ ] One list of actions gives the same stored fields, the same errors and the same `success` on both transports. The test does not compare the number or fields without a tag. A guard with `ErrNotFound` gives status 404 over HTTP and an error over the WebSocket.

### Phase F: the memory

- [ ] `/simplify` on the diff.
- [ ] The audit first measures decisions 17 and 18 with the handler that stays, and writes the numbers here.
- [ ] `connmem` with 1,000 viewers and two streams: at most 32 KB for each viewer after 5 updates. Without streams and before the first update: at most 18 KB. If decision 19 does not go in, the audit of this phase sets a limit below the 57.9 KB of Phase A.
- [ ] The audit looks for a way without the reserve of 3 KB that is as fast. For example, a few goroutines with a large stack make the updates of all viewers. After M5g, one shared update needs no large stack for each viewer.
- [ ] A panic in each place of decision 19 does not stop the process.
- [ ] Of the real routers, only chi can show the fault, because PocketBase makes a new event for each request. The fourth router below is the important one. A trial with an early return failed with chi and with the fourth router in each run.
- [ ] A topic check gets the original request, and not the copy of decision 18. With an early return it read the address of a different request. The repair is part of decision 19.
- [ ] `TestRequestValuesAfterOpen` with `net/http`, chi and the router of PocketBase: while 100 other requests arrive, an action reads the values of its own request, or gets an error. A fourth router, made for this test, uses all of its memory again and changes it at once. If one case shows a value of a different request, this commit does not go in, and the owner gets the result.
- [ ] Shutdown, `MaxConnections` and `WithActionGuard` work as before. `TestCompositeHarnessSerializes` and `TestFanoutHarnessOneFramePerSession` wait for the end of the connection and not for the handler.
- [ ] The speed, with `heavy --measure`, for each of the three commits. In the trial, an update to 1,000 viewers with 20 rows on 8 processors was approximately 15% slower with the changes of this phase. The audit finds the cause first.

### Phase G: end

- [ ] All suites of core, client, lvt and docs pass, with the browser tests.
- [ ] Each line "Not true today" about the two transports in `update-flow-details.md` names the later step that repairs it.
- [ ] A fresh reader gets only the docs, and says correctly which fields stay after a break of 10 seconds, after 61 seconds, and after a restart of the server.

## Constraints

- M4b Phase A must be complete, because it changes the same functions in `mount.go`. M5a must be complete before Phase B, because the hover lines of lvt name actions without a method.
- The app sees no new option. The limit of 64 MB for the copies is a constant.
- Nothing is pushed or released.

## Known gaps

- Two servers with one store can lose a change, if both save the same field at the same moment.
- Without a WebSocket, a field without a tag starts again at each action. The docs say it.
- After a restart of the server, a page without stored fields starts again.
- Over HTTP, an Async that needs more time than the server, a proxy or the browser permits gives no answer. The next action shows its result, if the app stored it. A better way needs a new message.
- Over HTTP, core does not limit the number of actions, as today. The app needs its own limit. Rule `m3` is only for a WebSocket.
- After a break, fields without a tag start again, and a click during the break is lost. A file that no action read and a stream that an action started do not come back.
- With two servers, an action with files can reach the server that does not have the page. It then runs on the stored fields only. Without a WebSocket, a tab that changes the server gets a full page.

## Contract

Rules `m`, for a message from the browser:

| | When | Then |
|---|---|---|
| m1 | The server cannot read it | no answer. Over HTTP: status 400 |
| m2 | It is a ping | a pong |
| m3 | There are too many messages from this WebSocket, and it is not a part of an accepted upload | a reply with an error |
| m4 | The browser asks for the full page | send all |
| m5 | It is a part of an upload | the upload code |
| m6 | It is a link to the same page | `Mount` |
| m7 | None of these | the method |

Rules `r`, for the result:

| | When | Then |
|---|---|---|
| r1 | No method has this name, and the method is not optional | the old data and an error |
| r2 | The app does not permit it | the old data and an error |
| r3 | The method failed | the old data and its errors |
| r4 | The method opens a different page. In M5b, only over HTTP and for an action with files | the address, and no tree |
| r5 | None of these | the new data. Save and publish it |

Rules `t`, for the way out: an HTTP request, a closed connection, space in the queue, a full queue for a reply (wait 5 seconds), a full queue (close the connection).

Causes. "Own" means that the cause clears only the errors of its own upload field:

| Cause | Guard | Clears old errors | Form schema | Publish | Tab sync | Async | Starts a stream | Save |
|---|---|---|---|---|---|---|---|---|
| Action | yes | all | yes | yes | yes | yes | yes | yes |
| End of an upload | yes | own | no | yes | yes | **yes** | **yes** | yes |
| Push | no | **none** | yes | no | no | no | yes | yes |
| Async result, event of a stream | no | none | no | no | yes | no | no | yes |

The bold cells are different from today on a WebSocket. A "no" for Publish or Async writes a line in the log, if the app calls it. Publish and tab sync go to the other pages, and never to the page of the action. Over HTTP, the lines are the same, but a stream does not start.

A link, a remount, a tab sync and the full page run no method. The audit of Phase B writes down what they do today, and they keep it.

New in the messages: `{"type":"error","code":"render"}` for decision 7, with `answers` if an action caused it. The first message has `"page":"…"` beside the tree. The page id is in the address of each new WebSocket and in the header `X-Lvt-Page` of each HTTP action. Over HTTP, the audit of Phase E names the two numbers of an answer: the one that it starts from, and its own.

## Risks to act on

- **High: a page id gives data to a different person.** Act: core also compares the user, the group and the path. The test with two users in one group runs with each later phase.
- **High: Phase B changes what an app sees in a rare case.** Act: `TestEachCause` first records the behavior of today for each cause, and the commit names each line that changes.
- **Medium: the smaller connection is slower.** Act: each step of Phase F is its own commit with its own measurement, so one of them can go.
