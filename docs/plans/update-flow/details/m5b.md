# Plan: M5b, one way through the server for each message

M5b makes one function for each message that a page gets, on both transports. It also makes a connection smaller. The owner's short page is [m5.md](../m5.md).

The transport is the way of a message: WebSocket or HTTP. A push is an update that no action of this browser caused. The handler is the function that `net/http` calls for a request. A field without a tag has no `lvt:"persist"`, so core does not store it.

## State

Done: the audit, a second agent that tried to refute it, a third that looked for gaps, and a trial of the memory (2026-12-25). Next: the answers of the owner, then Phase A.

| Phase | What | Repos | Lines | Waits for | Status |
|---|---|---|---|---|---|
| A | The WebSocket code in small functions | core | 0 | M4b Phase A | ☐ |
| B | One function for each message, and an error for an unknown action | core, client | 4 | A, and M5a | ☐ |
| C | A save writes only the changed fields | core | 0 | B | ☐ |
| D | The page goes on after a short break, and a file action uses the page of the WebSocket | core, client | 0 | C | ☐ |
| E | HTTP without a kept page | core, client | 0 | B | ☐ |
| F | Less memory for each connection | core | 0 | D | ☐ |
| G | All suites, the speed, the docs | all | 0 | E, F | ☐ |

At the end 49 of 52 lines are green. Work is on local branches.

The patches and tests of the trials are in the owner's cache folder `livetemplate-m5`, outside the repo. Use them as a source, not as commits.

## Decisions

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
   - Three causes give no error: `submit` from a form without a named button, the end of an upload, and a push. Their method is optional. In a test without these exceptions, `submit` without a method gave an error, and some filter fields of the apps have no such method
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

**The page after a break (Phase D)**

12. The first message of a page has a random page id. When the client connects again, it sends this id. The server keeps the page of a closed WebSocket for 60 seconds, and at most 1,000 of them. `Mount` then runs on this data, as for a link. **Owner, question 4.**
    - alternative: a new page each time, as today | because: a click that the client saved then acts on different data. In a test it deleted the wrong row
    - Only the same user, in the same session group, on the same path gets the page. The session group alone is not sufficient, because one app of the owner has two users in one group. The client forgets the id when a link opens a different path
    - Fields with `lvt:"persist,sync"` come from the store. All other fields come from the kept page, also those with only `lvt:"persist"`, because they belong to this tab
    - The kept page has the state, the field errors and the flash messages. It has no files and no streams of an action
    - These pages are not kept: one that `handler.Close` ended, one whose `Mount` failed, one with an open Async, and one with a file that no action read. `handler.Close` also removes pages that are kept already, so a kept page has the list of its topics
    - If 1,000 pages are kept, the oldest one goes. If the old WebSocket is still open, the new one closes it and waits for the action that runs
    - The id is only in the memory of the script. In `sessionStorage`, a duplicated tab copies it. Core removes the id from the address before `Mount` reads the query
13. An action with files goes over HTTP, as today, but it names the page. It then runs in the turn of the WebSocket, on the same data. The WebSocket sends the update, with the number of the action. This is also for uploads in the mode Proxied and for the end of a direct upload.
    - If the action ran, HTTP answers with status 204 or a redirect. If core refuses the request before that, HTTP answers with the status of today, and the form shows the error
    - If this server does not have the page, or its WebSocket is closed, the action runs as an HTTP action without a page. If the queue is full, the request waits. If the WebSocket closes during the wait, the action does not run, and the browser gets an error
    - because: today there are two copies of the page, and the next click writes the old data back
    - This changes decision 5 of [M4b](m4b.md): an action with files has a number, if a WebSocket is open

**HTTP without a kept page (Phase E)**

14. Without a WebSocket, each answer has the full tree, and the server keeps no page between two requests. `httpPage`, its map, its timer and `WithEphemeralSweepTTL` go. **Owner, question 2.**
    - alternative: one kept page for each tab | because: it needs an id, a lock, update numbers and a total limit. `handler.Close` does not find such a page, and a check in `Mount` does not run again. The full tree repairs two faults without this: two tabs that share a page, and an answer that got lost (0 of 40 wrong, and up to 40 of 40 today)
    - Cost: 2.4 KB for 20 rows and 102 KB for 1,000 rows. With gzip in a proxy, it is 0.6 and 12 KB
15. The Async of an action over HTTP runs before the answer goes out, and ends if the browser goes away. An Async in `Mount` does this only for the JSON request of a page without a WebSocket. In a page load, it does not run.
    - The docs say that the `WriteTimeout` of the server must permit the time of this work. Apps from the generator have 15 seconds
    - A stream over HTTP gives a warning in the log
    - alternative: drop it with a warning, as today | because: "Loading" then stays for ever. The cost is that the user waits
16. `IsReconnect`, `IsNewConnect`, `ConnectKind` and `WithConnectKind` go. `IsInitialMount` stays, and it is true only for a page load in the browser. The JSON request for the first tree does not count. The rest of this request does not change: `Mount` can still set a cookie and redirect. **Owner, question 5.**
    - because: no app that was searched uses them, and `IsReconnect` means "a field was stored" today

**The memory (Phase F)**

17. The writer goroutine starts when there is something to send, and ends when the queue is empty.
18. A connection keeps one copy of the first request, and reads with a buffer of 256 bytes.
19. The handler ends when the WebSocket opens, and a goroutine of core continues. It is the last commit of the phase, and it goes in only if its criteria pass. **Owner, question 3.**
    - because: this saves the most memory, 58 to 37 KB for each viewer
    - One `recover` is around each message, and one is around the start and the end of the connection. So a panic in `Mount`, `OnConnect`, the action guard, a topic check, a presigner, the template or `OnDisconnect` does not stop the process. If `Mount` or `OnConnect` has a panic, the connection closes, as it does for an error today
    - The context of an action keeps the values of the request, but it does not end with the handler. The docs say that `Mount` must copy what the app needs from its router
    - alternative: remove all values from the context | because: an app can read a missing value as "allowed"
    - alternative: the handler stays | because: it needs approximately 52 KB for each viewer. This number is an estimate, because decisions 17 and 18 were measured only after decision 19
20. The event loop does not start on demand.
    - because: it saves 5 KB more, but updates were 2% to 32% slower in its best version
21. This plan does not change the cost of a stream, about 6 KB for each viewer. A separate trial looks for one way for news that needs no goroutine for each viewer. Its result goes into M5g.
    - The owner's rule of 2026-12-25: speed and memory do not depend on a choice of the app, and only the fastest way is available. A stream must cost less than a `Publish`

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `mount.go`, `connection.go` (new), `run.go` (new), `page.go`, `async.go`, `session_impl.go` | 1 to 9, 15 |
| core | `state.go`, the stores in `internal/session/`, `internal/session/registry.go` | 10, 11, 17, 18 |
| core | `kept_page.go` (new), `internal/send/response.go`, `internal/send/message.go`, `internal/upload/protocol.go` | 7, 8, 12, 13 |
| core | `context.go`, `topic_context.go`, `template.go`, `mount.go` | 14, 16, 19 |
| core | `e2e/connmem/` (new, the program that measures the memory), `e2e/routers/` (new, with its own `go.mod`, so core gets no new dependency) | 17 to 19 |
| core | `inspect/stages.json`, `inspect/lines.go`, `inspect/browser.go`, `inspect/page.htm`, `inspect/exampleapp/data/`, `e2e/inspect/` | 4 |
| core | `CLAUDE.md`, `docs/design/update-flow-details.md`, `docs/design/CODE_STRUCTURE.md`, `docs/references/`, `docs/specifications/tree-update-specification.md`, `CHANGELOG.md` | all |
| client | `livetemplate-client.ts`, `transport/`, `upload/`, `types.ts`, `state/decode.ts` (from M4a), `state/open-actions.ts` (from M4b) | 7, 8, 12 to 14 |
| lvt | `e2e/` (the test for the helpers of `Mount`) | 16 |
| docs | `content/recipes/pubsub.md` and `api.md`, `controller-pattern.md`, `navigate.md`, `server-actions.md` in `content/reference/`, the five demos without a WebSocket | 14 to 16, 19 |

## Assumptions to verify before building

- Each `Mount` of the apps works on data that is already there (decision 12). Nobody read them for this. Apps with a remount or with links of the kind `?query` do it today.
- No `Mount` depends on `IsInitialMount` for the JSON request (decision 16).
- The browser suites of handcar and tinkerdown did not run with the new versions. handcar comes from a core that is many versions old.
- The five demos without a WebSocket are the only apps of the owner that turn it off.
- PocketBase gives its own objects back after the handler. Find out if a request that core keeps can read them (decision 19).

## Phases

Each phase starts with its audit, and changes this plan before the code. `heavy` is a local command that runs one large job at a time. A measurement of the speed has 10 rounds, in turns with the commit before. It uses the benchmarks `CompositeUpdate_LoopbackWS`, `TopicFanout_FullPipeline` and `TriggerActionFanout` with 1, 10 and 100 viewers. The same commit against itself shows the noise first. If a median is more than 5% slower, the phase stops, and the owner decides.

### Phase A: small functions

- [ ] `/simplify` on the diff.
- [ ] All tests of core pass with no changed test, also with `-race`. The browser tests of docs pass.
- [ ] The speed, with `heavy --measure`. In a trial, one run was 12% to 18% slower with 100 viewers.
- [ ] `connmem` with 1,000 viewers and two streams: at most 60 KB for each viewer.

### Phase B: one function

- [ ] `/simplify` on the diff.
- [ ] `TestEachCause`: a table with each cause on each transport compares the state, the errors, the reply and the save.
- [ ] `TestM5PongWaitsForASlowAction`, `TestM5PushDropsErrors`, `TestM5TemplateErrorInPush` and `TestM5Guard` of the audit pass. They fail before the change.
- [ ] A client test shows that an error without a page fires `lvt:error` and does not change the page. In Chrome, a refused upload shows its reason at the field.
- [ ] An unknown action gives the error on both transports. `submit` without a method, the end of an upload and a push give none.
- [ ] A panic in an action gives an error, and the next action works.
- [ ] The value of Action and the rules `m`, `r` and `t` are green, and `TestRoadmapTable` passes. A record of a browser with rules of Click is accepted.

### Phase C: stored fields

- [ ] `/simplify` on the diff.
- [ ] `TestM5OldValueOfAnotherTab` and `TestM5OtherPathDropsStoredFields` pass, with each store and with `-race`.
- [ ] Two POST requests at the same moment that change two different fields keep both changes.
- [ ] A store in the old form gives its data to the first path that reads it.

### Phase D: the page after a break

- [ ] `/simplify` on the diff.
- [ ] The five tests of the trial pass with `-race`: the saved click acts on the selected row, a half-open connection, a different user in the same group, a newer stored value, and `handler.Close`.
- [ ] In Chrome: the network stops for 5 seconds, and a field without a tag keeps its value. After 61 seconds, the page starts again without an error.
- [ ] `TestM5FileBesideSocket` and `TestM5FileBesideSocketPage` pass. The progress of the file shows only in its own tab.
- [ ] Two tabs have a different value in a field with `lvt:"persist"`. After a break, each tab has its own value.
- [ ] After a link from `/a` to `/b` on the same handler, `/b` has no data of `/a`.
- [ ] A saved submit whose file is gone does not run, and the client gets a new page.
- [ ] 2,000 closed connections keep at most 1,000 pages. `handler.Close` removes the kept pages of its topic.
- [ ] An action with files works if the server does not have the page, and the HTML shows its result.

### Phase E: HTTP

- [ ] `/simplify` on the diff.
- [ ] `TestM5TwoTabsHTTP`, `TestM5LostSmallAnswer` and `TestM5AsyncOverHTTP` pass.
- [ ] One list of actions gives the same stored fields, the same errors and the same `success` on both transports. The test does not compare the tree, the number or fields without a tag. A guard with `ErrNotFound` gives status 404 over HTTP and an error over the WebSocket.
- [ ] `git grep -nE 'httpPage|EphemeralSweep|IsReconnect|IsNewConnect|ConnectKind' -- '*.go' CLAUDE.md docs/references docs/design/update-flow-details.md` finds nothing.

### Phase F: the memory

- [ ] `/simplify` on the diff.
- [ ] The audit first measures decisions 17 and 18 with the handler that stays, and writes the numbers here.
- [ ] `connmem` with 1,000 viewers and two streams: at most 32 KB for each viewer after 5 updates. Without streams and before the first update: at most 18 KB. If decision 19 does not go in, the first limit is 55 KB.
- [ ] A panic in each place of decision 19 does not stop the process.
- [ ] `TestRequestValuesAfterOpen` with `net/http`, chi and the router of PocketBase: while 100 other requests arrive, an action reads the values of its own request. If a router fails, this commit does not go in, and the owner gets the result.
- [ ] Shutdown, `MaxConnections` and `WithActionGuard` work as before. `TestCompositeHarnessSerializes` and `TestFanoutHarnessOneFramePerSession` wait for the end of the connection and not for the handler.
- [ ] The speed, with `heavy --measure`, for each of the three commits.

### Phase G: end

- [ ] All suites of core, client, lvt and docs pass, with the browser tests.
- [ ] Each line "Not true today" about the two transports in `update-flow-details.md` names the later step that repairs it.
- [ ] A fresh reader gets only the docs, and says correctly which fields stay after a break of 10 seconds, after 61 seconds, and after a restart of the server.

## Constraints

- M4b Phase A must be complete, because it changes the same functions in `mount.go`. M5a must be complete before Phase B, because the hover lines of lvt name actions without a method.
- The app sees no new option. The numbers 60 seconds and 1,000 pages are constants.
- Two POST requests at the same time can still show the older data, until M5d sends them one after the other.
- Nothing is pushed or released.

## Known gaps

- Two servers with one store can lose a change, if both save the same field at the same moment.
- Without a WebSocket, a field without a tag starts again at each action. The docs say it.
- After a restart of the server, a page without stored fields starts again.
- Over HTTP, core does not limit the number of actions, as today. The app needs its own limit. Rule `m3` is only for a WebSocket.
- After a break, a file that no action read and a stream that an action started do not come back.
- With two servers, an action with files can reach the server that does not have the page. It then runs on the stored fields only.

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

New in the messages: `{"type":"error","code":"render"}` for decision 7, with `answers` if an action caused it. The first message has `"page":"…"` beside the tree. The page id is in the address of the WebSocket and in the header `X-Lvt-Page` of an action with files.

## Risks to act on

- **High: a kept page gives data to a different person.** Act: the key has the user, the group and a random id. The test with two users in one group runs with each later phase.
- **High: Phase B changes what an app sees in a rare case.** Act: `TestEachCause` first records the behavior of today for each cause, and the commit names each line that changes.
- **Medium: the smaller connection is slower.** Act: each step of Phase F is its own commit with its own measurement, so one of them can go.
