# Plan: M5h, good defaults for the first page

After M5h, `Async` works in `Mount`, so slow data does not hold the first page. A refused topic gives 403, and the tool shows which actions have no check. With several servers, a restart sends the pages away in groups. The owner's short page is [m5i.md](../m5i.md).

`Mount` runs for the page and for the connection, as today.

These words have one meaning in this plan:

- A **page load** is the GET request of a browser for the HTML.
- A **socket** is the WebSocket of a page. The **first tree** is its first message.
- The **JSON request** asks for the first tree over HTTP, if a page has no socket.
- The **work** is the function that an app gives to `Async`. Its **result** goes to `apply`, the second function.
- The **first version** is the plan before the correction of 2026-12-27. Its trial ran on a copy of the branch of M5b.

Each statement has a mark. (ran): a test shows it. (ran, first version): the trial shows it, but the code around it changed. So the tests of the phase must show it again. (read): only the code or a text shows it. (open): nobody tested it.

## State

Done: Phases A, C, D and G, with `/simplify` and the docs repo (core `dd6ddd4b`, docs `b7661d1` and `3fff7c0`). Phase E is done in core and lvt, with `livetemplate.Shutdown` (decision 28), but its test with 1,000 browsers is open. Then comes Phase F. Two docs wait for Phase F of [M5i](m5i.md): what a restart keeps, and the four places for a field.

The owner approved the corrected plan on 2026-12-27. Four attacks found faults, and the rule of decision 9 came from the third one. The fourth attack found only three faults that were put into its copy. A test now finds each of them.

| Phase | What | Repos | Waits for | Status |
|---|---|---|---|---|
| A | A refused topic gives 403 | core, client, docs | nothing | ☑ |
| B | Goes away with decision 1 | | | |
| C | `Async` in `Mount` | core, docs | nothing | ☑ |
| D | The tool shows actions and a slow `Mount` | core | C | ☑ |
| E | The restart. The memory limit moves to [the release after M5](#for-the-release-after-m5) | core, lvt | nothing. Only the test with 1,000 browsers waits for M5d Phase C | ☐ |
| F | All suites, the docs, the changelog | all | A, C, D, E, G | ☐ |
| G | A topic of `Mount` follows `Mount` | core | A | ☑ |

M5h turns no line of the tool green. The number stays 52 of 52.

### What the traps are (ran, equal on v0.39.12 and on the branch)

| Trap | Result | In M5 |
|---|---|---|
| 1 | A `Mount` of 300 ms runs two times. The first tree comes 302 ms after the page | It stays (owner, 2026-12-27). A slow query has an answer, `Async`. A fast query runs two times |
| 2 | `Async` in `Mount` never starts. "Loading" stays, and only the log has a line | Phase C |
| 3 | A refused topic gives 500 with "Failed to initialize application state". On a socket, the page stays open and gets the message `topic_forbidden` | Phase A |
| 4 | An action that no button of the page has runs | Phase D shows it |

### What LiveView does (read, tag v1.2.18)

- `mount` runs two times. `connected?` is the guard that each app writes.
- `assign_async` and `start_async` start their work only on the connected `mount`. So the first HTML has "Loading", also for a robot.
- `on_mount` and `live_session` put one check before many views. The security guide tells the developer to check each event again.

## Decisions

**One `Mount` for each page that opens (Phase B, goes away)**

1. Goes away, because five faults came only from a page load that waits for its socket. In one of them, 1,500 page loads held 1.5 GB (ran).
2. Goes away, because no socket takes a page of a page load.
3. Goes away, because each `Mount` runs, also after `Session` or `SetCookie`.
4. Goes away, because `Subscribe` in a page load only checks the right, as today.
5. Goes away, because the context of `Mount` ends as today: with its request or with its socket.
6. Goes away, because no page waits, so no limit for time or memory is necessary.
7. Goes away, because `Mount` runs for each socket. [M5i](m5i.md) has the rule after a break.
8. Goes away, because the HTML has no ticket.

**Slow data (Phase C)**

9. `Async` works in `Mount`, for each cause: a page load, a socket, the JSON request, a link, a `Remount`, a tab sync and a signal of [M5i](m5i.md). The work starts when `Mount` ends without an error.
   - Without a connection, `Async` in `Mount` is a call in `Mount`. This is so for an action over HTTP, the first JSON request, a robot and a page without JavaScript. The work runs before the action, and an error of it is an error of `Mount` (ran)
     - because: the same app with the slow call directly in `Mount` works like this today. So `Async` is never worse than no `Async`
     - alternative: the action runs first, and its answer waits | because: behind a proxy with a time limit, the action ran and the user did not see it. An older answer also replaced a newer one (ran)
   - A page load for a browser does not start the work, and the page shows "Loading". The `Mount` of the socket starts it, so the work runs one time (ran)
   - On a connection, a result shows only if the state is the one from which the work started. If something else changed the state, core drops the results. It then runs `Mount` one more time with the work inside, as without `Async` (ran)
     - because: after a sign-out that empties the state, the report of the last user came back and was saved. A message that came while the list loaded went away (ran, third attack)
     - The second time, clicks wait as without `Async`, so the data comes after at most two runs. A page also gets its data if changes come faster than the work ends
     - A change is a method that ran, also with an error or without a change, because core cannot see a change inside a map. An action, a push, an upload, a result of a different `Async` and a `Stream` event count. A `Mount` that gives a different state does the work itself. If a `Mount` leaves the state as it was, the running work goes on, and the newest work starts after it (ran)
     - After a link, a user who clicks during the work sees the click at once, and the data one run later. In one test with work of 2 seconds, the data came after 4.0 seconds. The direct call showed both after 2.0 to 2.5 seconds (ran)
     - alternative: the docs show a check in `apply` | because: the check that the docs gave passed, and the data was still old (ran)
     - alternative: clicks wait until the first result is there | because: one slow report then stops the whole page
   - A refused topic, an `EndSession` or a `Mount` that asks for no work ends the running work. A different error of a `Mount` does not end it (ran). A refused topic of a page with a socket also loads it again ([M5i](m5i.md), decision 11a)
     - because: after one short fault, the page otherwise never got its data (ran)
   - `ctx` of the work has the values of the request, for example the tenant that a middleware puts there (ran). Without them, a connection loaded no rows of the tenant (ran)
   - After a break, the new connection does the work inside `Mount`, so the page keeps its data and "Loading" does not come back (ran)
   - Several calls run at the same time. `.lvt.Pending` is true only for the first work of a page and after a link (ran)
   - The work of `OnConnect` goes on like the work of an action (ran). An error or a panic of the work goes to `apply`, as in an action
   - This changes decision 15 of [M5b](m5b.md), where an `Async` in `Mount` works only for the JSON request
   - alternative: a new function such as `assign_async` with its own type for "loading, ready, failed" | because: the developer then learns a second way for the same thing. A field that is empty until the result comes does this already
10. Goes away. Without a connection, the work is a part of `Mount` and ends before the action. With one, the result comes as an update after the page.
11. Only a browser gets a page with "Loading": `Sec-Fetch-Dest` is `document`, `iframe`, `frame`, `embed` or `object`. A link that the client fetches gets it too. Each other request waits for all results, as for a slow `Mount` today (ran).
    - Browsers send this header only over HTTPS and to the own computer (open: I know this from the web standard). Without it, the page waits, which is slow but correct
    - A page on plain `http` can show at once too, if a trial finds no problem. The lead decided it and told the owner (2026-12-30). Core then takes the header `Upgrade-Insecure-Requests: 1` as the sign of a browser, if `Sec-Fetch-Dest` is missing
      - because: today such a page waits for the work, and the work then runs a second time. Chrome sends this header with a page load on plain `http` (ran). In an app that used it, the page showed at once, with one call of the slow service (ran)
      - First the trial: Firefox, the engine of Safari, and a look at the robots that send this header. Such a robot gets the page without its data. The step is in Phase E of [M5b](m5b.md#phase-e-one-copy-for-each-tab)
    - A page load that comes from its own address (`Referer`) waits for the work. So does the answer to a form without JavaScript
    - Only the page with "Loading" has `Vary: Sec-Fetch-Dest, Referer, X-Lvt-Page`, so that a cache does not mix the two pages
    - A page with results has the mark `~full` after its page name. Its first connection then keeps the data (ran)
    - alternative: a list of the names of robots | because: such a list is never complete
12. A page with "Loading" has `<noscript><meta http-equiv="refresh">` in its head. A browser without JavaScript then loads the page again with `lvt-wait=1`, and gets the full page (ran). Core removes this parameter before the app reads the address.
    - The cost: without JavaScript, the page loads two times (owner, 2026-12-27)
    - If something removes `lvt-wait`, the `Referer` stops the loop (ran). A `<meta name="referrer">` in the same `noscript` makes sure that the browser sends it. There is no cookie
    - A frame can forbid the refresh, so the page has a link in `noscript` too (ran)
    - If the first JSON request fails while the page says "Loading", the client sends it again with a growing pause, and keeps the page until a good answer. An error that stays shows: a 4xx at once, a 500 after the third try, a 502, 503 or 504 after the fifth (ran)
      - because: a fault of 4 seconds otherwise gave an error page and removed the typed text (ran)
    - alternative: send the rest of the HTML later in the same answer | because: without JavaScript, nothing can put it into its place
13. `Mount` itself still runs to its end before the first byte. So a 404, a redirect and a cookie work as today.
    - A page with "Loading" is already out when the result comes. So the app decides about these in `Mount` itself, and the docs say it
    - A redirect in the result of an `Async` uses the redirect of [M5c](m5c.md), decision 4
    - Only the first connection of a page with "Loading" removes the flash cookie. The mark `~wait` in the page name says so, as `~full` does (ran). Each new connection removed the flash of a different tab, also in an app without `Async` (ran)
    - alternative: send the head of the page before `Mount` | because: the status 200 is then out, and a missing record or a sign-in cannot change it
    - So a slow query without `Async` holds the page, and it runs two times. The framework cannot repair this
14. Goes away. A page with "Loading" starts no work. A robot that asks for many slow pages costs what a slow `Mount` costs today (ran).

**A refused topic (Phase A)**

15. If `Mount` returns a refused topic over HTTP, the status is 403 with the text "Forbidden". This is for a page load, an action and a JSON request. A panic in the check stays 500 (ran, first version).
    - The log has a warning with the topic, and not "Mount failed" as an error
    - alternative: show the page without the news | because: the docs of `Subscribe` tell the app to use the topic as its access control. The app can load the data before the check, and before Phase A only the status 500 hid it
    - `Subscribe` still returns the error. An app that wants the page without news handles it in `Mount`, without `IsInitialMount` (read)
    - The guard in `controller-pattern.md` goes. It is worse than the trap: it skips the check in the page load, so the page can show the data to all people (read)
16. On a socket, a refused topic keeps the page open without the news, as today. After a break, a page with the client of M5d loads again and shows 403. If it has text that is not sent, it stays with a note ([M5d](m5d.md), decisions 20 and 21). The owner decided this on 2026-12-30.
    - An error of the check, for example from the database, is a fault with the status 500. It is not "Forbidden"
    - This is about the connect after a break. A link, a `Remount`, a tab sync and a signal of a page with a socket load it again ([M5i](m5i.md), decision 11a)
    - because: a short fault of the database is an error of the check, and no refusal. So it takes no page away. In an earlier trial, such a fault took each open page away, with the text of its user (ran)

**The topics of a page (Phase G)**

22. If the same call of `Subscribe` runs again in a later `Mount` that worked, only its new topics stay. A call that does not run takes nothing away. Decided by the session of 2026-12-30, and the owner has a question about it.
    - because: a topic only came and never went. After a link from room 1 to room 2, the page still got the news of room 1, also in v0.39.12 (ran)
    - "The same call" is the place in the code, with the places of its callers up to `Mount`. So two calls of one helper are two calls
    - alternative: after each `Mount`, the page has exactly the topics that this `Mount` asked for | because: an app that subscribes behind `if !s.Joined` works today. It would lose its news at the next link, `Changed` or tab sync, and nobody would see why (ran)
    - alternative: exact, but only if the `Mount` asked for a topic | because: a library that subscribes in each `Mount` would then take away the guarded topic of the app
    - A guard with `IsNewConnect`, `IsReconnect`, `IsInitialMount` or `Action()` answers the same in each `Mount` of a connection. So it loses nothing under each of these rules (ran)
23. A topic from an action, from `OnConnect` or from an `Async` that ends after `Mount` stays until `Unsubscribe`, also if `Mount` asked for it too.
    - If the work of an `Async` runs inside `Mount`, decision 22 is for its topics too (ran)
    - alternative for an `Async` that ends later: as in `Mount` | because: each result comes alone, so two results of one `Mount` would take the topics of each other away
24. A new topic starts at once in `Mount`, and an old one ends after `Mount` and its work. So a topic that stays has no gap, and Redis gets no command for it.
    - After an error, only the new topics go. An `Unsubscribe` in this `Mount` has no effect then
    - At the first connect, a refused topic keeps the page open (decision 16). The page then keeps the topics from before the refusal
25. If `TopicACL` refuses a topic that the page has, the page loses it at once, also if the app ignores the error. An error of the check takes nothing away.
26. A message that waits while the page leaves its topic does not run. If the queue is full and one request stands for two topics, it runs, because else the second topic could lose its last message.
27. `RedisBroadcaster` writes `SUBSCRIBE` and `UNSUBSCRIBE` in the order of its counts.
    - because: one page could leave a topic while another one came, and Redis then lost the channel (ran on the old code). Links now make this moment more frequent

**The check of rights (Phase D)**

17. The tool lists each action that a browser can send. For each one it shows if the handler has `WithActionGuard`, and if the page offered the action when it ran. The list states facts and has no warning.
    - because: core cannot know who has which right, so a warning at the start would be wrong nearly always. Of 454 action methods, 46 are only behind an `if` (ran, a rough count). I read the names of 40, and they are dialogs, lists, joins and sign-in
    - alternative: core refuses an action that the page never offered | because: a script or a key can send an action without a button. It also does not stop a person who sends the id of a row of a different person. Over HTTP, core would have to make the page one more time before each action
18. The tool shows the time of each `Mount`, and marks one above 100 ms that has no `Async`.

**The restart of a server (Phase E)**

19. If the app has a PubSub broadcaster, `Shutdown` of the handler closes the pages in groups, over at most 5 seconds. It never uses more than half of the time that the app gives. Without a broadcaster, or with fewer than 100 pages, it closes all at once, as today.
    - because: only an app with a broadcaster has other servers that can take the pages. With one server, the new process starts after the end of the old one, and groups only make the pages wait. Decided by the lead on 2026-12-30
    - An app with one server whose new process starts first (blue-green) also closes all at once. The docs say it
    - because, for the groups: today it sends the close message to all pages in one loop (read, `shutdown.go :: startShutdown`). The client then waits at most 1 second ([M5d](m5d.md), decision 6), so all pages run `Mount` in the same second
    - LiveView has the option `drainer` for this (read). Here it is the default, and there is no option
    - alternative: a longer wait in the client | because: after a short break of one user, this user then waits for nothing
    - alternative: a limit for the number of `Mount` at the same time | because: it also holds usual page loads
    - Each 100 ms, an equal part of the pages gets the close message. A page works until its turn: a click runs on its state, a sign-out closes it, and its changes go to the other servers (ran)
    - A second call can only make the first one faster (ran). A browser has 5 seconds to answer the close message, or half of the time of the app if that is shorter. So a laptop that sleeps does not use up the time of the app. Decided by the session of 2026-12-30
    - With a broadcaster and a second server, 1,000 pages gave at most 215 `Mount` in one second, and 1,000 without groups (ran 3 times with a real process, and with the wait of [M5d](m5d.md), decision 6, in a Go program). The broadcaster was a stub, without Redis
    - With one server, the result is the same as in v0.39.12: 1,000 `Mount` in one second. A page is without a WebSocket for 0.8 seconds, and the slowest for 1 second (ran 3 times in turns)
    - alternative: groups with one server too | because: a page was then without a WebSocket for 4.4 seconds, and the slowest for 12.6 seconds (ran 3 times). The old server refuses a page that connects again, and each refusal makes the next wait longer
    - Fly sends SIGINT and ends a program after 5 seconds, if `fly.toml` has no `kill_timeout` (read in its docs, 2026-12-31). The limit is 300 seconds, and the value is a number
    - The templates of lvt give 70 seconds: `kill_timeout` for Fly, `terminationGracePeriodSeconds` for Kubernetes and `stop_grace_period` for Docker Compose. DigitalOcean waits 120 seconds without a setting (read)
    - because: `main.go` gives the pages 30 seconds, the HTTP server 5 more (decision 28), and then the background jobs 30. The sum is 65. With 30 seconds, as the plan said before, the host ends the program at the same moment as its own limit. Decided by the session of 2026-12-31
20. The app must close its pages before `Shutdown` of its HTTP server. The generated `main.go` of all kits does it with `livetemplate.Shutdown` (decision 28), and lvtpb does it when PocketBase ends.
    - because: Go does not close a WebSocket in `Shutdown` of the HTTP server. With 200 open pages and 10 running actions, it returned at once. All 200 pages were cut, and 0 of 10 actions ended. With the handler first, 200 of 200 pages got the close code 1001, and 10 of 10 actions ended (ran 3 times, 2026-12-30)
    - alternative: core calls `RegisterOnShutdown` by itself | because: `Shutdown` does not wait for these functions. The result was the same as without it: 200 pages cut and 0 of 10 actions (ran 3 times, 2026-12-30). Core does not know another way to hold the program
    - An app from an older lvt needs the new end of `main`, which the README of lvt has as one block (ran for the three kits, 2026-12-31). Only the call is not enough: the old `os.Exit(1)` leaves the database open. An app with PocketBase needs only the new lvtpb
    - lvtpb closes the pages before PocketBase stops its server, because PocketBase waits only 1 second for it. It also waits for the actions over HTTP, also for one that starts before all pages are closed. After that, it answers 503, because new forms without a pause held up the end for the full 35 seconds (ran). So analytics, backup and database end after the last action (ran)
    - If the time is over, `main.go` returns and does not call `os.Exit(1)`. So the database closes, and Litestream sends its last data. The status is then 0, and it was 1. Decided by the session of 2026-12-31

28. `livetemplate.Shutdown(ctx)` closes the pages of all handlers of the program at the same time, and waits until no action runs on them. The method `Shutdown` of one handler stays. Owner, 2026-12-31.
    - because: `main.go` cannot see each page. `RequireAuth` and the pages with detail URLs put a function around the handler
    - alternative: lvt writes a function around each page, and `main.go` closes these pages. This was the first form | because: an app that nobody generated has no such function, and an older app needs changes in many lines
    - The points below are decided by the session of 2026-12-31. (ran) means a test in `shutdown_all_test.go`, if no other one is named
    - **How core knows the handlers.** `Handle` already puts each one into `end_session.go :: process`, with a weak pointer. So the list holds no handler, page or store in memory (ran). With 10,000 handlers, the memory is the same as before this function (ran, a program of its own)
    - **A new handler during the call** refuses WebSockets with 503, as the others do. It works after the call returned, so no handler stays closed for ever (ran). `enter` looks at a counter of the calls that run
      - alternative: shut down a new handler too | because: it then stays closed, for example in the next test
      - A handler that the app makes between this call and `srv.Shutdown` accepts pages, and the restart cuts them (ran). So the docs say to call `srv.Shutdown` directly after it. lvtpb makes handlers late, so it has a mark of its own
    - **The server has 5 seconds more than the pages.** A form over HTTP can start until all pages are closed. With one time for both, a restart cut a form that came near the end (ran, `TestGeneratedAppShutdown`)
      - alternative: 5 seconds that start after the pages | because: if the pages close at once, a form of 9 seconds is then cut (ran). Today such a form has all 30 seconds
    - **It closes the pages of all apps in the process.** Two apps in one process and parallel tests use the method. If a page connects to a handler after its end, the log has one warning for this handler (ran)
    - The method `Shutdown` of a type of the app around a handler is not called (ran). The docs say it
    - **An action over HTTP runs**, as with the method (ran, `TestFileActionEnds`), because `Shutdown` of the HTTP server waits for it. Only a WebSocket gets 503
    - **Errors:** `errors.Join`, with one line for each different error and not one for each handler. `WithShutdownTimeout` of each handler counts. A program without a handler gives no error (ran)
    - **An action on a WebSocket that calls it** waits for itself until the time is over (ran), and for ever without a limit (read). The method does the same. An action over HTTP does not wait for itself (ran)
    - **The groups of decision 19 count for the program.** Without this, 20 handlers with 50 pages each close 1,000 pages at once. Each handler starts at its own part of the 5 seconds, so 1,000 handlers with one page are spread too (ran)
      - A handler without a broadcaster closes at once, as before. Its pages do not count (ran)
    - **lvtpb closes only its own handlers.** PocketBase runs the same hook when a test app ends (read), so one test would close the pages of a different test. For pages beside lvtpb, the developer calls the method in a hook with the priority -10000. With the default priority, PocketBase stops its server first (ran)

21. The memory limit of a container moves to [the release after M5](#for-the-release-after-m5) (owner, 2026-12-30). The `kill_timeout` of decision 19 stays in M5.

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `async.go`, `mount.go`, `connection.go`, `run.go`, `lifecycle.go` | 9, 11, 13 |
| core | `template.go`, `internal/parse/recorder.go` | 12 |
| core | `mount.go`, `context.go`, `topic_context.go`, `topic_runtime.go`, `session_impl.go` | 15, 16 |
| core | `page_topics.go` (new), `topic_runtime.go`, `topic_context.go`, `run.go`, `connection.go`, `mount.go`, `internal/session/registry.go` | 22 to 26 |
| core | `pubsub/redis.go` | 27 |
| core | `inspect_record.go`, `inspect/stages.json` | 17, 18 |
| core | `shutdown.go`, `posted.go`, `end_session.go`, `shutdown_groups_test.go`, `e2e/inspect/restart_test.go` | 19, 20 |
| core | `shutdown.go`, `connection.go`, `end_session.go`, `shutdown_all_test.go` (new) | 28 |
| client | `livetemplate-client.ts` | 16 |
| core | `docs/references/controller-pattern.md`, `pubsub.md`, `api-reference.md`, `server-actions.md`, `CHANGELOG.md` | all |
| docs | the same pages, and `examples/slow-page/` | all, 9 |
| lvt | `internal/kits/system/{single,multi,simple}/templates/app/main.go.tmpl`, `internal/kits/system/{single,multi}/templates/resource/handler.go.tmpl`, `internal/generator/route_injector.go`, `internal/generator/auth.go`, `lvtpb/terminate.go` (new) | 20 |
| lvt | the templates in `internal/stack/fly`, `internal/stack/k8s` and `internal/stack/docker`, `README.md` | 19, 20 |

## Assumptions to verify before building

- Firefox and Safari send `Sec-Fetch-Dest` over HTTPS, and follow the refresh inside `noscript` (open).
- A robot of a search engine that sends `Sec-Fetch-Dest: document` runs JavaScript, and gets the full page over HTTP (open).
- A Content Security Policy does not stop the refresh, and a cache obeys `Vary` (open).
- A page that the browser fetched before the click connects when it shows, and its work starts then (open).
- `RegisterOnShutdown` works for a server that already has requests, and two handlers in one server do not disturb each other (open).
- M5f gives the code that takes the write limit away. A page load that waits for its work needs it too (open).

## Phases

Each phase starts with an Audit, which reads the code again and changes this plan first. The Implementation comes next, and the Acceptance is the list. "Learn" records only surprises.

### Phase A: a refused topic

- Audit: decision 16 moved to M5d Phase C, see its reason.
- Implementation: decisions 15 and 16.
- [x] `/simplify` on the diff. One pass in one session, not the usual four reviews side by side (2026-12-30, core `dd6ddd4b`).
- [x] `TestRefusedTopic`: 403 for a page load, a POST and a JSON request. A panic or an error in the check gives 500. The page has no data of the state.
- [x] `TestRefusedTopicAfterABreak` in Chrome: after a break, the page and its text stay, and the news of the topic do not come. v0.39.12 itself was not run again.
- [x] `git grep -n 'IsInitialMount' docs/references` shows no guard around `Subscribe`.
- Learn: the docs named a guard around `Subscribe`. The docs of core and the docs repo now say to call it in each `Mount`.

### Phase C: `Async` in `Mount`

- Audit: try work that never ends in the request of a robot, `http.TimeoutHandler`, and a robot that opens 1,000 slow pages.
- Implementation: decisions 9 and 11 to 13.
- [x] `/simplify` on the diff. One pass in one session, not the usual four reviews side by side (2026-12-30, core `dd6ddd4b`).
- [x] `TestAsyncInMount`, with the JSON request in `TestAsyncInMountOverHTTP/who_waits`: each cause of decision 9 that core has. For a page load with its socket, the work runs one time.
- [x] `TestAsyncInMountRemounts` with `-race`: more than 100 `Remount` calls during the work. The page shows the newest result, and no work is left.
- [x] `TestSlowPage` in Chrome: with work of 1 second, the page shows in 300 ms, and then the result. Without JavaScript, the page has the result.
- [x] `TestAsyncInMountOverHTTP/who_waits`: a request without `Sec-Fetch-Dest` gets the full page.
- [x] `TestAsyncInMountOverHTTP/status_and_cookies_of_Mount`: a 404, a redirect and a cookie of `Mount` work with an `Async` in the same `Mount`.
- [x] `TestAsyncOldResult` and `TestAsyncInMountFails`: an action that empties the state, a lost right, and a pushed message during the work. No data of before comes to the page or into the store, and the message stays. The data comes after at most two runs, also with a click in each run.
- [x] `TestAsyncInMountFails`: a `Mount` that fails one time during the work, and a link that fails. The page still gets its data.
- [x] `TestAsyncInMountValues`: the work gets the values of the request on a page load, a socket and a link.
- [x] `TestSlowPage/a_short_fault` in Chrome: 4 seconds of errors after the page load. The page and the typed text stay, and the data comes.
- [x] `TestAsyncInMountOverHTTP/a_flash_after_a_form_in_an_app_without_work`: a second tab does not remove the flash of the first one. A click during a slow new WebSocket goes over HTTP (client, `visibility-reconnect.test.ts`, "goes over HTTP while it opens").
- [x] `TestSlowPage/without_a_WebSocket` and `TestAsyncInMountOverHTTP/Loading_ends_in_the_answer_to_the_JSON_request`: with the WebSocket off, the first JSON request brings the result. "Loading" ends also after an error and a panic of the work.
- [x] `TestSlowPage` in `docs/examples/slow-page` (ran, docs `b7661d1`), in Chrome with a WebSocket, without one and without JavaScript: an error, `Try again` and the report. `Loading` is checked for the first page with JavaScript, and for a link with a WebSocket. The core `TestSlowPage` checks the times of the other cases.
- [x] A fresh reader built a slow page from the docs alone (ran, 2026-12-30, before the last repairs of the text). It passed in Chrome with and without JavaScript, with one call of the slow service for each page.
- Learn:
  - The error of `apply` over HTTP is an error of `Mount`, so the page gets the status 500. A page with `Try again` keeps the error in a field.
  - The client does nothing after a click on a link to the address that it shows. So `Try again` needs a new address, until decision 1 of [M5d](m5d.md) is built.

### Phase D: the tool

- Audit (done): decisions 17 and 18 hold.
  - `inspect_record.go` records the name, the data and the state of each action. It records no guard, no time of `Mount` and nothing of what a page offers.
  - The action methods come from `dispatch.go :: buildMethodCacheNewSignature`, without `Mount`, `OnConnect` and `OnDisconnect`. `OnUpload` is no action method, so the list does not have it.
  - `WithActionGuard` is one function for each handler.
  - The server has the HTML of each page: of the page load, and after each update. So it reads from it which actions the page offers, as the client sends them.
  - A script of the app can send an action that no element names. So "not offered" states a fact, and is no fault.
  - The server reads the names with patterns, and it errs to "offered". For example, any field offers `change`.
- Implementation: decisions 17 and 18.
  - A run counts only if the method ran, so an action that the guard refuses has no run.
  - An action that never ran has "did not run". An action that ran from a page without it has "not offered (1 of 2 runs)".
  - `Mount` has one row for each handler: the runs, the last and the longest time, `Async`, and the mark "slow, without Async".
  - The mark depends on whether `Mount` called `Async`. So work that is a part of `Mount` over HTTP gives no mark.
- [x] `/simplify` on the diff. One pass in one session, not the usual four reviews side by side (2026-12-30, core `dd6ddd4b`).
- [x] `TestInspectActions`: the list has each action once, with the guard and with "offered" or "not offered". `TestOfferedActions` has each way a page names an action, and `TestActionsAndMount` shows the list in Chrome.
- [x] `TestInspectMount`: a `Mount` of 200 ms has the mark, and one with the same time in `Async` has none.
- [x] The examples of docs give no line with the word "warning". The log of `cmd/site` during its full browser suite has 403 lines, and none of them is one. The log of all example tests also has none. No line has the level WARN (2026-12-30).

### Phase E: the restart

- Audit: done on 2026-12-30, see decision 20.
- Implementation: decisions 19, 20 and 28.
- [x] `/simplify` on the diff of core.
- [x] `/simplify` on the diff of lvt. One pass in one session, not the usual four reviews side by side (2026-12-31).
- [x] `/simplify` for decision 28, with the tests and docs, in core, lvt and docs. One pass in one session, not the usual four reviews side by side (2026-12-31).
- [x] `TestShutdownInGroups` (new): 1,000 pages close over 5 seconds, 20 pages at once. With 2 seconds from the app, all close in 1 second. A running action ends first, as today (`TestShutdownInGroupsWaitsForAnAction`). `TestShutdownInGroupsTwice` has a second call and an ended context, and `TestShutdownInGroupsWithoutAnswer` has browsers that sleep. Without a broadcaster, all 1,000 pages are told at once.
- [x] `TestWaitingPageWorks` (new): a click, a form over HTTP, a sign-out in a different handler and a change for the other servers, all while the page waits for its turn.
- [x] `TestRestartDuringClicks` (new) in Chrome: a user clicks during the restart. The page then has the live updates of the new server, and the typed text stays.
- [x] `TestGeneratedAppShutdown` (new, lvt): an app of each kit gets the signal to end while an action runs on each page, also behind `RequireAuth` and on a detail URL. Each action ends, and each open page gets the close code 1001. The same for an app with PocketBase. An action over HTTP ends too, also one that starts after the signal. The test finds these faults: the server first, one time for both, 5 seconds that start after the pages, and no call.
- [x] `TestShutdownPages` and `TestInjectRoute_InMiddleware` (new, lvt): a page that somebody opens during the end, and a sign-in around a page with middleware of the app.
- [x] `TestRestartOfProgram` (new): a real program gets SIGTERM while an action runs on each handler. The handlers are plain, behind middleware and in a type of the app.
- [x] `TestShutdownRefuses`, `TestShutdownErrors`, `TestShutdownInAnAction`, `TestShutdownInGroupsOfAllHandlers` and `TestShutdownFreesHandlers` (new): the points of decision 28. The tests found each of 11 planted faults.
- [ ] A test with 1,000 browsers and a new server shows the largest number of `Mount` in one second, before and after.
- Learn:
  - "The handler shuts down" was one mark for "refuse new pages" and "all pages are closed". With groups these are two moments, and a sign-out missed the pages between them.
  - `docker rm -f` in the `Makefile` of lvt gave the app no signal. Now `docker stop` runs before it.
  - A click that meets the close message can get lost, in v0.39.12 too: 5 of 100 restarts in Chrome with each version, with clicks from 10 ms before to 15 ms after the message (ran). The browser still says that the WebSocket is open, but the action does not run (ran). Probably the browser drops the message (open). Phase C of [M5d](m5d.md) repairs it.
  - A click over HTTP in the moment when the new WebSocket opens can be missing in the state of this WebSocket. The next click can then overwrite the first one, also if the page looks correct. With the first click at the worst moment, this was 39 of 60 restarts in v0.39.12, and 53 of 60 now (ran). It belongs to Phase C of [M5d](m5d.md) too.

### Phase F: the end

- [ ] `/simplify` on the diff.
- [ ] All suites of core, client, lvt and docs pass, with the browser tests. Each changed test has its reason in the changelog.
- [ ] Three lines of [defaults.md](../defaults.md) say "Done" and name their test: the slow query, `subscribe` and the restart. The first two are done. The line "`Mount` runs two times" stays open.

### Phase G: the topics of a page

- Audit (done): a topic of `Mount` only came, and never went. `Reads` already follows `Mount`, but it needs no exception for a guard, because its news only run `Mount` again.
- Implementation: decisions 22 to 27.
- [x] `TestTopicsOfALink`: after a link from room 1 to room 2, the page hears room 2 only. It fails on the old code (ran).
- [x] `TestTopicsOfSomeMounts`: an app with a guard keeps its news, for each kind of guard. It also has one helper for a guarded topic and the room.
- [x] `TestTopicsAfterAnError`, `TestTopicsOfATabSync`, `TestTopicsByHand`, `TestTopicsOfActions`, `TestTopicsOfARefusal` and `TestTopicsOfAnOwnChange` have the other rules.
- [x] `TestTopicsOfTwoServers` with Redis: after a link, each server has only the channels of its pages. A topic that stays sends no command.
- [x] `TestTopicsWhileMountRuns`, with one and two servers: a message of the old room that waits does not run, and the news of a topic that stays all come.
- [x] `TestTopicStaysWhileTheLastOneLeaves`: fails 3 of 3 times on the old `redis.go` (ran).
- [x] `TestSharedTopicDoesNotWaitForASlowOne`: a page joins and leaves a shared topic while Redis is slow with a different one.
- [x] `TestRightInMount_Allowed/other_topic`: a form with a file changes no topic of its open page.
- [x] 25 faults were put into a copy, one at a time. The tests found each of them. Only the test for the order of the commands of Redis is weak, because the fault is a race. It found this fault in 2 of 20 runs.
- [x] Speed with 1,000 pages, each with two topics (ran 8 times in turns with the old code). For a page with one short text, a `Changed` needs 39.0 µs of processor time, and 38.2 µs before. With a list of 100 rows, there is no difference. A page needs 145 bytes more.
- Learn:
  - A broadcaster that starts wakes each page of the process. So a test with Redis must not run beside other tests: two of the new ones made `TestReads` fail now and then.
  - Most of the time to name a call is for the code of core below `Mount`. The first form read all places, and a `Changed` of a page with one short text needed 44% more time. Now core reads only the places of the app, usually one.

## Constraints

- No option, no new attribute in templates, and no new method on `Context`.
- Core and client come out as one pair with all of M5. Nothing is pushed or released.
- An app that calls no `Async` in `Mount` gets the same page and the same number of `Mount` as today. The only exception is a refused topic.

## Known gaps

- A sign-out during the end misses the store of a handler that already ended (ran, 3 of 3, with the method too). If the app has two lasting stores, a field of the person can come back after the restart. The repair comes after M5k.
- A `Changed` during the end is lost if only a handler that already ended has the broadcaster (ran, 3 of 3, with the method too). The repair comes after M5k.
- lvtpb does not wait for an action over HTTP on a page that the developer adds beside it. PocketBase gives it 1 second (ran). It is a question to the owner.
- An action over HTTP can end after all pages closed and before `srv.Shutdown` returns. If it calls `Changed`, the other servers do not hear it, and their pages stay old (ran, 3 of 3, with the method too). Repair: such an action sends its change itself and waits for it.
- `Handle` starts a goroutine that ends only when the handler shuts down. It holds the handler, about 5 KB. So an app that calls `Handle` for each request loses this memory. A goroutine with a weak pointer would repair it. But `EndSession` would then miss the store of a handler that is gone (read). M5k takes this step away from the sign-out, so the repair fits after it.
- After a refused WebSocket, the client loses a click until the JSON of the page is there ("No transport available" in the console, ran in Chrome). With several servers, a restart in groups can make this more frequent: a load balancer can send a page back to the old server, which refuses for up to 5 seconds. Phase C of [M5d](m5d.md) must repair it, before a release has the groups.
- A fast query without `Async` runs two times for each page that opens. The owner decided on 2026-12-27 not to change this in M5.
- `Remount` and a tab sync in an app with many tabs start the `Async` of `Mount` in each tab.
- A browser with JavaScript that cannot load the client script keeps "Loading" (open). The page does not work there today either.
- If a link goes from a room to an address of the same page without a room, the page keeps its news, as today. The app calls `Unsubscribe`. Core cannot tell this from a guard (decision 22). The same is so for two different calls in an `if` and its `else`, and for a loop that runs zero times.
- The list of actions is only on the page of `WithInspect`. `LVT_INSPECT=log` does not print it.

## Contract

What a page load gives if `Mount` calls `Async`:

| Who asks | The answer | Which `Mount` starts the work |
|---|---|---|
| A browser, and the page gets a socket | the page with "Loading", at once | the one of the socket |
| A browser, and the page has no socket | the page with "Loading", at once | the one of the JSON request |
| A browser without JavaScript | the page with "Loading", which loads again with `lvt-wait=1` | the one of the second page load, which waits |
| A form without JavaScript | the full page, after the work | the one of this request |
| Each other client, for example a robot | the full page, after the work | the one of this request |

## Risks to act on

- **High: a page shows "Loading" for ever.** Act: `TestAsyncInMount` and `TestSlowPage` have each line of the [Contract](#contract).
- **Medium: an old result replaces a new one.** Act: `TestAsyncOldResult` has this case, and it passes.
- **Medium: work that never ends holds the requests of robots.** Act: the audit of Phase C tries it, and compares it with a slow `Mount` of today.
- **Medium: M5b, M5c, M5d and M5g change the same files.** Act: Phases A and C start on a branch from the current code of M5b.

## For the release after M5

The owner moved this out of M5 on 2026-12-30. The design stays here for the next plan.

### Decision 21: the memory limit of a container

21. The generated `main.go` reads the memory limit at its start, and gives 90% of it to Go. The limit is the smaller one of two numbers: the limit of the container, and the memory of the computer. If `GOMEMLIMIT` is set, it changes nothing.
    - The limit of the container is in `/sys/fs/cgroup/memory.max`, or for the older cgroup v1 in `/sys/fs/cgroup/memory/memory.limit_in_bytes`. Docker with 512 MB gives 536870912, and without a limit the word `max` (ran, 2026-12-30)
    - The memory of the computer is in `/proc/meminfo` | because: Fly gives each app a small computer and not a container. There the first file says `max`, also if the computer has only 512 MB (ran on a computer of this kind)
    - because: the templates for Kubernetes and Fly set a limit (read), and Go does not read it. A user who makes the container larger then needs no second change
    - Core does not do this, because a library must not change a setting of the full program. The docs show the lines for other apps
    - alternative: the variable `GOMEMLIMIT` in the templates | because: it is a second number that must follow the first one

Files: the four `main.go.tmpl` of lvt, the same as for decision 20. A container with cgroup v1 did not run.

- The file with the memory limit is the same in Docker, Kubernetes and Fly (open).
- [ ] `TestMemoryLimit` (new, lvt): the generated app reads a limit of 512 MB as 460 MB. `GOMEMLIMIT` wins. With the word `max`, without the file, or with a number that is larger than the computer, the memory of the computer counts.
- **Medium: a program that needs nearly all its memory becomes slow.** Act: the log shows the limit at the start. Go uses at most half of the processor time for this work.
