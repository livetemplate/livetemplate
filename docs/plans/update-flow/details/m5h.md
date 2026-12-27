# Plan: M5h, good defaults for the first page

After M5h, `Mount` runs one time for a page that opens, and `Async` works in `Mount`. A refused topic gives 403, and the tool shows which actions have no check. A restart sends the pages away in groups, and a new app knows its memory limit. The owner's short page is [m5h.md](../m5h.md).

These words have one meaning in this plan:

- A **page load** is the GET request of a browser for the HTML.
- A **socket** is the WebSocket of a page. The **first tree** is its first message.
- A **waiting page** is a page load whose socket did not come yet. It has the state, the topics and the work of its `Mount`.
- To **take** a waiting page is to use it for a socket, so that `Mount` does not run again.
- The **ticket** is a random text in the HTML. It finds one waiting page, one time.
- The **trial** is a test version of this plan, on a copy of the branch of M5b.

Each statement has a mark. (ran): a test shows it. (read): only the code or a text shows it. (open): nobody tested it.

## State

**Correction of 2026-12-27.** The short page of this plan is now [m5i.md](../m5i.md), with the open questions of both plans. If the owner agrees, decisions 1 to 8 and 14 and Phase B go away: `Mount` runs for the page and for the connection, as today. Then three points change:

- Decision 9: a page load for a browser starts no work of `Async`, because the `Mount` of the connection starts it. So the work runs one time (open). A page load for each other client waits for the work.
- Decision 10 goes away, because no result can come before the page.
- Phase C loses its limit of 1,000 works. Its other lines stay.

The four questions of the first version were: one `Mount`, "Loading", "Forbidden" and a check of rights. Done (2026-12-27): the four traps measured on v0.39.12 and on the branch of M5b, two trials for the first trap, and one for the second. The Go suite of core ran on the trial. Only tests that count `Mount`, read the text of the attribute, or expect the old rules failed. The author attacked the trials, but no second agent did.

| Phase | What | Repos | Waits for | Status |
|---|---|---|---|---|
| A | A refused topic gives 403 | core, docs | nothing | ☐ |
| B | The waiting page | core, client | M5b, question 1 | ☐ |
| C | `Async` in `Mount` | core, client, docs | B, M5d Phase E, question 2 | ☐ |
| D | The tool shows actions and a slow `Mount` | core | question 4 | ☐ |
| E | The restart and the memory limit | core, lvt | M5d Phase C for the restart | ☐ |
| F | All suites, the docs, the changelog | all | A to E | ☐ |

M5h turns no line of the tool green. The number stays 52 of 52.

### What the traps are (ran, equal on v0.39.12 and on the branch)

| Trap | Result |
|---|---|
| 1 | A `Mount` of 300 ms runs two times. The first tree comes 302 ms after the page. In Chrome, four tabs give eight calls |
| 2 | `Async` in `Mount` never starts. "Loading" stays, and only the log has a line |
| 3 | A refused topic gives 500 with "Failed to initialize application state". On a socket, the page stays open and gets the message `topic_forbidden` |
| 4 | An action that no button of the page has runs |

### What LiveView does (read, tag v1.2.18)

- `mount` runs two times. `connected?` is the guard that each app writes.
- `assign_async` and `start_async` start their work only on the connected `mount`. So the first HTML has "Loading", also for a robot.
- `on_mount` and `live_session` put one check before many views. The security guide tells the developer to check each event again.
- The proposal "Allow LiveViews to be adopted" keeps the process of the page load for the connection. It is in issues 3551 and 4317, and in the open pull request 4503. It names the same risks: memory, an attack, and two servers.

## Decisions

**One `Mount` for each page that opens (Phase B)**

1. The page load keeps its state in the memory of the server, and the socket takes it. `Mount` does not run again. `OnConnect` runs as today.
   - because: the first tree came after 367 ms and not after 663 ms (ran, Chrome). No option turns this off
   - alternative: the browser carries the state, encrypted in the HTML | because: it needs no memory and works with two servers. But in the trial, 150 of 150 pages lost news between the load and the socket (ran). Values without JSON are lost too (read)
   - alternative: `Mount` runs again, and a function shares the result of the query | because: the developer must know the trap and call this function. Its key decides who sees which data, so a wrong key shows the data of a different person
   - alternative: the page load sends a page without data, and only the socket runs `Mount` | because: a robot and a browser without JavaScript then get no data, and a missing record gives no 404
   - alternative: the session store keeps the state for all servers | because: the store takes only JSON, and each page load then writes to it
2. The socket takes the page only if all of this is equal: the ticket, the user, the session group, the page name, the query and the stored fields. It also compares the cookies.
   - Core ignores its own cookies, and those whose name starts with `_`. Scripts for statistics write such cookies at each page load
   - Each topic passes the check of the app again, with the request of the socket. If one is refused, `Mount` runs as today
   - because: a person who signed out, or lost the right to a topic, must not get the page. The tests have each of these cases (ran)
   - alternative: no ticket, only user and address | because: an app can give one session group to all people. Then the page of one person can go to a different one (read)
3. Core sees what `Mount` calls during the page load. After one of these calls, the page does not wait, and `Mount` runs again as today: `IsInitialMount`, `IsNewConnect`, `IsReconnect`, `IsHTTP`, `Request`, `Session`, `SetCookie`, `DeleteCookie`, `Publish`, `EndSession` and `Stream`.
   - because: with these calls, the second `Mount` can do different work. So `IsReconnect` and the others keep the meaning of v0.39.12 (M5b, decision 16)
   - `Stream` is in the list because events between the load and the socket would be lost. The feed of [M5g](m5.md#m5g-news-and-shared-updates) can wait as a topic does, and then `Stream` leaves the list
   - alternative: the developer says that `Mount` is safe | because: this is an option, and most developers never find it
4. `Subscribe` in a page load is real from its first moment. Core makes the queue of the connection at the first `Subscribe`, and the socket gets this same connection. So no `Publish` is lost or comes two times.
   - The socket empties the queue before it starts. If the queue of 16 was full before, `Mount` runs again
   - because: without these two rules, some pages lost messages at one `Publish` in each millisecond. With them, none of 3,750 did, and 74 ran `Mount` again (ran)
   - `Close`, `EndSession`, `Remount`, `TriggerAction` and a tab sync reach a waiting page too. After one of them, `Mount` runs again. `Close`, `Remount` and `TriggerAction` ran in the trial. `EndSession` is open, and so are the same calls from a second server
   - With Redis, news from a second server arrives too: 30 of 30 (ran, with a Redis in the memory of the test)
   - The cost: the `SUBSCRIBE` for a topic without another viewer moves from the socket to the page load. A page of two rows then needs 0.22 ms, and 0.07 ms on v0.39.12 (ran). Load and socket together do the same work as today
     - alternative: such a page does not wait, and `Mount` runs again | because: a slow query costs much more than one message to Redis
5. The context of `Mount` lives as long as the page. It ends if the browser leaves during `Mount`, if no socket comes, or when the socket closes.
   - because: an app can start a goroutine in `Mount` that ends with this context. The docs promise that it lives as long as the connection. Without this rule, it would end with the page load, and nobody would see it (ran)
   - After the socket took the page, the values of the context come from the request of the socket, as today
6. A page waits for at most 10 seconds. All waiting pages of the process together have at most 64 MB, and one page at most 4 MB. The oldest page goes first.
   - Core counts the size of the state with `reflect`, and stops at the limit. The page load did not get slower, also with 1,000 rows (ran)
   - because: an attack with many page loads then only removes waiting pages, and all users get what they have today. 24,000 loads in 5 seconds kept 72 MB, and 1 MB after 11 seconds (ran)
   - alternative: 30 seconds | because: it helps only slow networks, and it keeps the pages of robots three times as long
7. If the ticket finds nothing, `Mount` runs as today. This is so after a restart, on a second server and after a break. It is also so for a page from the cache of the browser.
   - The owner's answer to question 4 of M5 stays: a page starts again after a break
   - The JSON request for the first tree also uses the ticket. So a page without a socket needs one `Mount` less. The actions over HTTP still run `Mount`, as decided in M5b
8. The ticket has its own attribute `data-lvt-ticket` beside `data-lvt-page`. The client sends it as `lvt-ticket` with its first connection only, and core takes it out of the address.
   - because: `Mount` and the authenticator must not see it, as with the page id. An older client ignores the attribute, and `Mount` then runs two times
   - alternative: the ticket in the text of `data-lvt-page` | because: the first trial did this. A POST before the first message then had no valid page name, and its data went to the page of a different address (ran, `TestPageName_FixedAddress`)

**Slow data (Phase C)**

9. `Async` works in `Mount`, for each cause: a page load, a socket, a link, a `Remount`, a tab sync and the JSON request. The work starts when `Mount` ends without an error.
   - This changes decision 15 of [M5b](m5b.md), where it does not run in a page load
   - The result goes into the queue of decision 4. If it is there before the socket, the first tree has it. So the work runs one time (ran)
   - If no socket takes the page in 10 seconds, core cancels the context of the work
   - Several calls run at the same time, and each result is its own update. `.lvt.Pending` ends with the last one (ran)
   - An error or a panic goes to `apply`, as in an action (ran). The status is then 200, because the page is already out
   - alternative: a new function such as `assign_async` with its own type for "loading, ready, failed" | because: the developer then learns a second way for the same thing. A field that is empty until the result comes does this already
10. The page load waits 100 ms for the work, and then sends the page.
    - because: a user cannot read "Loading" in this time, and most sockets need longer. This is a reason and not a result. With work of 50 ms, the first HTML had the result, and no "Loading" was visible (ran)
11. Only a browser gets a page with "Loading". Each other client waits for all results, as it waits for a slow `Mount` today.
    - A browser is a request with `Sec-Fetch-Dest: document`. Chrome sends it also when it fetches a page before the click (ran). Firefox and Safari are open
    - Browsers send this header only over HTTPS and to the own computer (open: I know this from the web standard). Without it, the page waits, which is slow but correct
    - The answer to a form without JavaScript also waits. A second load of the page would remove the errors of the form (open)
    - The answer has `Vary: Sec-Fetch-Dest`, so that a cache does not mix the two pages
    - alternative: a list of the names of robots | because: such a list is never complete
12. A page with "Loading" has `<noscript><meta http-equiv="refresh">` in its head. A browser without JavaScript then loads the page again with `lvt-wait=1`, and gets the full page (ran). Core removes this parameter before the app reads the address.
    - alternative: send the rest of the HTML later in the same answer | because: without JavaScript, nothing can put it into its place
13. `Mount` itself still runs to its end before the first byte. So a 404, a redirect and a cookie work as today.
    - A redirect in the result of an `Async` uses the redirect of [M5c](m5c.md), decision 4
    - alternative: send the head of the page before `Mount` | because: the status 200 is then out, and a missing record or a sign-in cannot change it
    - So a slow query without `Async` holds the page. This is the part that the framework cannot repair
14. At most 1,000 works of waiting pages run at the same time in the process. Above this, the page load waits for its work.
    - because: otherwise a request ends after 100 ms while its work goes on, and an attack costs less than today (open)

**A refused topic (Phase A)**

15. If `Mount` returns a refused topic over HTTP, the status is 403 with the text "Forbidden". This is for a page load, an action and a JSON request. A panic in the check stays 500 (ran).
    - The log has a warning with the topic, and not "Mount failed" as an error
    - alternative: show the page without the news | because: the docs of `Subscribe` tell the app to use the topic as its access control. The app can load the data before the check, and today only the status 500 hides it
    - `Subscribe` still returns the error. An app that wants the page without news handles it in `Mount`, without `IsInitialMount` (read)
    - The guard in `controller-pattern.md` goes. It is worse than the trap: it skips the check in the page load, so the page can show the data to anyone (read)
16. On a socket, a refused topic keeps the page open, as today. After a break, the client loads the page again, and the user sees 403.
    - It loads again only if core gave the page an id before, so at most one time for each break. An app whose `Mount` asks for the connect kind keeps what it has today
    - because: after a break, the page otherwise shows what `Mount` had before the check, and the user sees no reason (read). The page load is the rule of decision 5 of [M5d](m5d.md)

**The check of rights (Phase D)**

17. The tool lists each action that a browser can send. For each one it shows if the handler has `WithActionGuard`, and if the page offered the action when it ran. The list states facts and has no warning.
    - because: core cannot know who has which right. A warning at the start would be wrong nearly always. Of 454 action methods, 46 are only behind an `if` (ran, a rough count). I read the names of 40, and they are dialogs, lists, joins and sign-in
    - alternative: core refuses an action that the page never offered | because: a script or a key can send an action without a button. It also does not stop a person who sends the id of a row of a different person. Over HTTP, core would have to make the page one more time before each action
18. The tool shows the time of each `Mount`, and marks one above 100 ms that has no `Async`. It also shows why `Mount` ran again, for example "`Mount` called `Session`".

**The restart of a server (Phase E)**

19. `Shutdown` closes the pages in groups, over at most 5 seconds. It never uses more than half of the time that the app gives. With fewer than 100 pages, it closes all at once, as today.
    - because: today it sends the close message to all pages in one loop (read, `mount.go :: startShutdown`). The client then waits at most 1 second ([M5d](m5d.md), decision 6), so all pages run `Mount` in the same second
    - LiveView has the option `drainer` for this (read). Here it is the default, and there is no option
    - alternative: a longer wait in the client | because: after a short break of one user, this user then waits for nothing
    - alternative: a limit for the number of `Mount` at the same time | because: it also holds usual page loads
20. An app that calls only `Shutdown` of its HTTP server gets this too.
    - because: the apps from lvt do this (read, `main.go.tmpl` of three kits). Go does not close a WebSocket there, so all pages are cut when the process ends, also in the middle of an action
    - The generated `main.go` calls `Shutdown` of the handler first. For other apps, the audit tries `RegisterOnShutdown` of the server, which core finds in the context of a request (open)

**The memory limit of a container (Phase E)**

21. The generated `main.go` reads the memory limit of the container at its start, and gives 90% of it to Go. If `GOMEMLIMIT` is set, it changes nothing.
    - because: the templates for Kubernetes and Fly set a limit for the container (read), and Go does not read it. A user who makes the container larger then needs no second change
    - Core does not do this, because a library must not change a setting of the full program. The docs show the lines for other apps
    - alternative: the variable `GOMEMLIMIT` in the templates | because: it is a second number that must follow the first one

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `waiting_page.go` (new), `waiting_page_test.go` (new) | 1 to 7, 10, 14 |
| core | `mount.go`, `connection.go`, `run.go`, `async.go`, `lifecycle.go` | 1, 5, 9 to 13, 15, 16 |
| core | `context.go`, `topic_context.go`, `topic_runtime.go`, `session_impl.go`, `end_session.go` | 3, 4, 15 |
| core | `internal/session/registry.go` | 4 |
| core | `page_id.go`, `internal/parse/recorder.go`, `template.go` | 8, 12 |
| core | `inspect_record.go`, `inspect/stages.json` | 17, 18 |
| client | `transport/page-token.ts`, `livetemplate-client.ts`, `tests/page-token.test.ts` | 8, 16 |
| docs | `docs/references/controller-pattern.md`, `pubsub.md`, `api-reference.md`, `server-actions.md`, `CHANGELOG.md` of core, and the same pages in docs | all |
| docs | `examples/slow-page/` (new) | 9 |
| core | `mount.go`, `shutdown_test.go` (new) | 19, 20 |
| lvt | `internal/kits/system/{single,multi,simple}/templates/app/main.go.tmpl`, `internal/starters/pocketbase/files/main.go.tmpl` | 20, 21 |

## Assumptions to verify before building

- The `SUBSCRIBE` in a page load, with a Redis on a different computer (open). The test had it in the same process.
- Firefox and Safari send `Sec-Fetch-Dest`, and follow the refresh inside `noscript` (open).
- A robot of a search engine that sends `Sec-Fetch-Dest: document` runs JavaScript, and gets the full page over HTTP (open).
- `http.StripPrefix`, chi and PocketBase do not change the query between the page load and the socket (open).
- `RegisterOnShutdown` works for a server that already has requests, and two handlers in one server do not disturb each other (open).
- The file with the memory limit is the same in Docker, Kubernetes and Fly (open).
- M5f gives the code that takes the write limit away. A page load that waits for its work needs it too (open).

## Phases

Each phase starts with an Audit, which reads the code again and changes this plan first. The Implementation comes next, and the Acceptance is the list. "Learn" records only surprises.

### Phase A: a refused topic

- [ ] `/simplify` on the diff.
- [ ] `TestRefusedTopic` (new): 403 for a page load, a POST and a JSON request. A panic in the check gives 500. The page has no data of the state.
- [ ] `TestRefusedTopicAfterABreak` (new) in Chrome: the user sees 403 after one page load. With the old guard, the page stays as on v0.39.12.
- [ ] `git grep -n 'IsInitialMount' docs/references` shows no guard around `Subscribe`.

### Phase B: the waiting page

- [ ] `/simplify` on the diff.
- [ ] `TestWaitingPage` (new, from the cases of the trial, with `-race`): one `Mount`, and a second one for each line of the [Contract](#contract).
- [ ] `TestWaitingPageNews` (new): 150 pages with one `Publish` in each millisecond, 25 times. No page loses a message. The same test runs with two servers and Redis.
- [ ] `TestWaitingPageLimits` (new): a flood of page loads stays under the limit, and nothing is left after 11 seconds, also no goroutine.
- [ ] `TestConnectKind`, `TestPostedToOwnPage` and `TestPageName_FixedAddress` pass without a change. `TestFormOnANewSocket` counts one `Mount` less in two cases, and nothing else in it changes.
- [ ] Old client with new core, and new client with old core: each page works, with two calls of `Mount`.
- [ ] `BenchmarkPageLoad` and `BenchmarkOpen` (new, 20 and 1,000 rows) are not slower than v0.39.12, and not more than 2% slower than the commit before. With Redis on a different computer, the sum of load and socket is not slower.
- [ ] `TestMemIdle` (new): an idle viewer needs less than on v0.39.12. The 0.4 KB of the context get smaller, or this plan says why not.
- [ ] A row for a sign-out in a second tab, between the load and the socket: with `EndSession`, with `Close`, and with a cookie of the app.

### Phase C: `Async` in `Mount`

- [ ] `/simplify` on the diff.
- [ ] `TestAsyncInMount` (new): each cause of decision 9. The work runs one time for a page load with its socket.
- [ ] `TestSlowPage` (new) in Chrome: with work of 1 second, the page shows in 300 ms. With work of 50 ms, "Loading" never shows. Without JavaScript, the page has the result.
- [ ] `curl` and a request without `Sec-Fetch-Dest` get the full page.
- [ ] A 404, a redirect and a cookie of `Mount` work with an `Async` in the same `Mount`.
- [ ] Over HTTP, the JSON request answers in two pieces (M5d, decision 18), and uses the work of the page load.
- [ ] 2,000 page loads with work of 5 seconds: at most 1,000 works run at the same time.

### Phase D: the tool

- [ ] `/simplify` on the diff.
- [ ] `TestInspectActions` (new): the list has each action once, with the guard and with "offered" or "not offered".
- [ ] `TestInspectMount` (new): a `Mount` of 200 ms has the mark, and the reason for a second `Mount` shows.
- [ ] The examples of docs give no line with the word "warning".

### Phase E: the restart and the memory limit

- [ ] `/simplify` on the diff.
- [ ] `TestShutdownInGroups` (new): 1,000 pages close over 5 seconds, 50 pages at once. With 2 seconds from the app, all close in 1 second. A running action ends first, as today.
- [ ] `TestShutdownOfTheServer` (new): an app that calls only `Shutdown` of its HTTP server closes the pages in groups too.
- [ ] A test with 1,000 browsers and a new server shows the largest number of `Mount` in one second, before and after.
- [ ] `TestMemoryLimit` (new, lvt): the generated app reads a limit of 512 MB as 460 MB. `GOMEMLIMIT` wins. Without a container, nothing changes.

### Phase F: the end

- [ ] `/simplify` on the diff.
- [ ] All suites of core, client, lvt and docs pass, with the browser tests. Each changed test has its reason in the changelog.
- [ ] The five lines of [defaults.md](../defaults.md) about `Mount`, the first page, `subscribe`, the restart and the memory limit say "Done" and name their test.

## Constraints

- No option, no new attribute in templates, and no new method on `Context`.
- Core and client come out as one pair with all of M5. Nothing is pushed or released.
- The state of a waiting page belongs to one page. Core never gives it to two sockets.
- Later steps can change the queue of M5b. The rule stays: a waiting page gets each `Publish` one time, or `Mount` runs again.

## Known gaps

- With two servers and no fixed way from a browser to its server, a part of the pages runs `Mount` two times, as today.
- An app that looks for the header `Upgrade` in `Mount` loses its second `Mount`, and core cannot see it. None of 50 `Mount` methods in our apps does it (ran, a search in the text).
- `Mount` can ask for the connect kind only on some paths. If the page load does not reach this line, the page waits, although the second `Mount` would reach it.
- An app without an `Authenticator` whose own session cookie starts with `_` does not see a sign-out in these 10 seconds.
- A change of the database without `Publish`, between the load and the socket, does not show until the next action.
- Core does not see memory that a function in the state holds.
- Each page has a new ticket. So middleware that compares the bytes of a page never answers 304.
- `Remount` and a tab sync in an app with many tabs start the `Async` of `Mount` in each tab.

## Contract

| What occurs between the page load and the socket | `Mount` on the socket |
|---|---|
| Nothing, or up to 16 `Publish` to its topics | does not run |
| More `Publish` than the queue has room for | runs |
| `Close`, `EndSession`, `Remount`, `TriggerAction`, or a different tab saves a stored field | runs |
| A different user, group, page, query or cookie, or a topic is refused | runs |
| More than 10 seconds, no room in 64 MB, a restart, a second server, a second use of the ticket | runs |
| `Mount` made one of the calls of decision 3 | runs |

```go
// waitingPage is a page load that waits for its socket. Mount ran for it.
type waitingPage struct {
	ticket  string              // random, in the HTML, for one use
	asked   pageAsked           // user, group, page, query, cookies
	connSt  *connState          // the state, the messages and what the store had
	conn    *session.Connection // the topics and the results, or nil if Mount asked for none
	working int                 // how many Async calls run
	ctx     *pageContext        // of Mount, ends with the page
	again   atomic.Bool         // Mount must run on the socket
}

// take gives the page of the ticket to s, or nil. After nil, Mount runs as before.
func (p *waitingPages) take(s *socket, ticket string) *waitingPage
```

## Risks to act on

- **High: a person gets the page of a different person.** Act: decision 2 compares the ticket and who asks. `TestWaitingPage` uses the ticket of a different browser and of a different user in one session group.
- **High: a page misses a change and shows old data for hours.** Act: `TestWaitingPageNews` runs with one and with two servers. A page that is not sure runs `Mount`.
- **High: an app counts on its second `Mount`, and nobody sees the fault.** Act: decision 3. Phase B also runs the browser suites of docs and lvt before Phase C starts.
- **Medium: a result of an `Async` comes while core makes the page.** Act: only the page load applies results until the page waits, and then only the socket. All tests run with `-race`.
- **Medium: a program that needs nearly all its memory becomes slow and does not stop.** Act: the log shows the limit at the start, and Go uses at most half of the processor time for this work.
- **Medium: M5b, M5c, M5d and M5g change the same files.** Act: Phase A can start now. Phase B waits for the end of M5b.
