# Plan: M5i, where the data of an app lives

After M5i, `Mount` reads the database, and an action writes to it. Core runs `Mount` again when the code of the database reports a change. The tags `lvt:"persist"` and `lvt:"persist,sync"` go away, and so does the session store. After a break, a page starts again, as today. The owner's short page is [m5i.md](../m5i.md).

These words have one meaning in this plan:

- **[M5k](m5k.md)** is a step of M5: a page never changes its session.
- A **socket** is the WebSocket of a page. A **break** ends a socket, and the same page opens a new one.
- A page that **starts again** gets what `Mount` gives on an empty state. This is what v0.39.12 does after each break, for a page without a tag.
- A **store** is the code between an app and its database, for example lvtpb. The **session store** is the interface `SessionStore` of core.
- A **signal** is a call of `Changed` in a store. A **refresh** is a `Mount` that core runs because of a signal.
- **News** is a `Publish` or a value of a `Stream`.
- The **first trial** is a test version of the plan before the correction of 2026-12-27. The **second trial** kept the pages in the memory of the server.

Each statement has a mark. (ran): a test shows it. (ran, larger form): it ran with the repairs of the second attack, which kept more pages than decision 3 does. (read): only the code or a text shows it. (open): nobody tested it.

## State

The owner approved the corrected plan on 2026-12-27. Done: two trials, one attack on each of them, and an audit of Phase B. Phase B is built and in the joined branch `m5-join` of core and client. A second attack on it found faults, which are repaired. The first attack refuted a record of each page in a store. The second one refuted `Mount` on the old page after a break. Next: "Show more" of Phase C, and then Phase F. The Go types for PocketBase left M5 on 2026-12-30 (owner), see [their section](#pocketbase-with-go-types-after-m5).

The suite of lvtpb passes on both trials (ran). In the suite of core, 3 tests fail on the second trial, and none of them shows a fault of this plan (ran). The tests with tags ran there on the old code, so they show nothing about Phase F.

The phases run in this sequence:

| Phase | What | Repos | Waits for | Status |
|---|---|---|---|---|
| B | `Reads` and `Changed`, also between servers | core, client | nothing | ✅ built |
| C | "Show more" of lvtpb in the address | lvt | nothing | ☐ |
| F | The tags and the session store go away | core, lvt, docs | C, the sealed text of [M5f](m5f.md), the core part of M5b Phase E, the first upgrade check, the step M5k | ☐ |
| A | Moves to [the release after M5](#for-the-release-after-m5) | | | |
| Go types for PocketBase | Move to [a release of lvt after M5](#pocketbase-with-go-types-after-m5). No phase here waits for them | | | |
| G | All suites, the speed, the docs | all | B, C, F | ☐ |

Phase D (SQL) and Phase E (a form without JavaScript) went away, see decisions 16 to 18.

### What this plan replaces

| Plan | Decision | After M5i |
|---|---|---|
| M5, question 4 | A page starts again after a break | It starts again in M5 too. In the release after M5, it goes on by the rule of decision 3. The client sends no click from before the break |
| M5b, 10 and 11 | What a save writes, and one entry for each path | Go away, because no field has a tag. The page id of decision 12 stays |
| M5b, 14 and 15 | An action over HTTP starts from the stored fields and `Mount` | It starts from `Mount` only. The copy of the tree for each tab stays |
| M5b, 16 | `IsReconnect` is true if core found stored fields | The rule stays. No field is stored, so each socket has `IsNewConnect`, and `IsReconnect` is never true |
| M5f, 11 | The record of a kept file is in the session store | The browser keeps it as a sealed text |
| M5g | Each viewer runs the same query after a change | The same in M5. Only a live list of lvtpb shares one read for the pages of one user, as today. Different users do not share a read ([M5g](m5g.md#known-gaps)) |

The plan `m5b-store.md` is on the branch `m5b-page`. Its code is there too. Phase F does this with its decisions:

| Decisions | What occurs | Because |
|---|---|---|
| 1 to 8, 10 to 16, 25 to 30 | They go, for example the versions, the marks and the rule for a visit to a different page | There is no record of a page |
| 9 | Stays: the three parts of a page name | The copy of a page over HTTP and a form with a file need it ([M5b](m5b.md), decisions 13 and 14) |
| 17, 18, 21 | They stay without records and marks: `ctx.EndSession()` and its message | Decision 22 has the new rule |
| 19, 20, 22, 23 | Stay: when the other tabs close, code 4001, calls in `Mount` and calls that come late | They need no record. The close after a refused save goes |
| 24 | Goes: the addresses of direct uploads are a sealed text in the browser | Decision 11 of [M5f](m5f.md) |

## Decisions

**What `Mount` returns is the page (Phase B)**

1. After a refresh, a link or a `Remount`, the page is what `Mount` returns. `Mount` gets the page as it is, as `Remount` does today. Core gives no value back and empties none. The table in [Contract](#contract) shows what an app sees.
   - alternative: core knows the writer of each field and gives the value of the user back | because: core cannot tell a corrected value from an old one. A page got the id of one record and the title of a different one, and a save went into the wrong record (ran)
     - The same rule put a user without the right back on the forbidden tab, after `Mount` had moved the user away (ran)
2. Goes away, because decision 1 needs no value from before `Mount`.

**A page after a break**

3. Decisions 3 to 5 and Phase A move to [the release after M5](#for-the-release-after-m5) (owner, 2026-12-30). In M5, each page starts again after a break, and core keeps no page without a socket.
   - because: M5 is ready earlier, and no other phase needs them
   - The cost: an opened row closes, also in an app that keeps it open today with a tag. Text in this row that is not saved is lost (ran, client `9d13da0`). A field that must stay goes into the address
   - If a record or a right went away during the break, the page still loads again and shows 404 or 403. The mark `~back` does this ([M5d](m5d.md), decision 20). It does not need this part
   - The check of the cookies stays where M5 uses it: a form with a file and the copy of a page over HTTP (`loginOf`). The stamp of [M5k](m5k.md) says it for all other requests

6. Goes away, because core puts no field into a store.

**The session store goes away (Phase F)**

7. The interface `SessionStore`, its versions for memory and Redis, `WithSessionStore`, `CheckSessionStore` and its health checks go away.
   - because: without tags, no field of a page goes there. About 2,700 lines and 5,000 lines of tests go (read)
   - Direct uploads also use it. Core keeps there each address that it gave out, so that a browser cannot send a wrong one (read, `direct_uploads.go`). The kept files of M5f have the same need. The browser keeps this record as a sealed text, see decision 11 of [M5f](m5f.md). A trial with two servers worked (ran, 2026-12-30)
   - An app with a store of its own does not compile until it removes this code. The changelog says so

**Data stays fresh (Phase B)**

8. Core gets the functions `Reads` and `Changed` of the [Contract](#contract). A store calls them. An app with data of its own can call both, `Reads` in `Mount` and `Changed` after a write.
   - In M5, only apps call them. lvtpb uses them from [the release of lvt after M5](#pocketbase-with-go-types-after-m5)
   - `Reads` also says if core follows the data. A store can then tell a `Mount` from an action (`TestReadsSaysIfItCounts`) | because: the later release of lvt then needs no new core
   - `Reads` comes before the query, so no change between the query and the wait gets lost. A `Mount` that reads in one long transaction can still lose one (ran, SQLite)
   - Core finds the pages with an index over the fields that pages filter by. It never looks at each page. One change among 100,000 filters costs 0.55 microseconds, the same as among 1,000 (ran)
   - `Changed` also goes to the other servers through the broadcaster that core has. For each field of a row, it sends the name and a hash of the value.
     - because: without this, a page on a second server was still old after 2 seconds (ran). Without a broadcaster it stays old, as with `Publish`
   - A person with access to Redis can guess a small value from its hash.
   - With more than 100 rows, `Changed` sends no rows, and each page that reads the set wakes.
   - `Changed` does not wait for the broadcaster. A goroutine sends the changes in their order | because: with Redis down, a click waited 2 seconds (ran, attack)
     - After a failed try, or with more than 1,000 waiting changes, the other servers wake all their pages (ran)
     - `Shutdown` waits for this goroutine. It tries one last time and then gives up (ran)
   - `Reads` counts in `Mount` and in the work that `Mount` starts with `Async`. In an action and in `OnConnect` it does nothing, because a refresh runs only `Mount`.
   - alternative: `Subscribe` and `Remount`, which exist | because: a store then uses topics, and the check of the app can refuse them. A row that moves also needs two topics that only the reader knows
9. The signal is the only way. Core has no refresh after each action | because: with 1,000 open pages of one user, a click that opens a row made 1,000 queries with this refresh, and none with the signal (ran).
   - alternative: `Mount` of this page after each action | because: it wrote the full list over the result of a search, and a click waited for a service of 300 ms (ran)
   - alternative: no refresh if only fields changed that `Mount` never sets | because: it lost a change. "Save" closes its dialog and writes to the database (ran)
   - An action that only changes a search text sends no signal. It opens the address with the new text ([M5c](m5c.md), decision 1), or it loads the list itself, as today
10. If an action changes data that its own page reads, `Mount` runs before the answer. This needs the `ctx` of the page in the write. Over HTTP, this second `Mount` gets the query of the request. So the answer has the change, and the action loads nothing. Only an action that wrote waits for this (ran).
11. Signals that come together are one refresh. The pause between two refreshes is three times the last `Mount`, and at least 100 ms.
    - With 200 changes in 2 seconds and a `Mount` of 100 ms, `Mount` ran 6 times, and the slowest click needed 102 ms (ran). Without this pause, a click needed 506 ms and more beside a slow `Mount` (ran)
    - If a `Mount` fails, the page keeps its filters, and core tries again with longer pauses. After two errors, the page was right after 1.2 seconds (ran)
    - A signal from a refresh counts, but at most three in a row. Merged signals keep the smallest count. The work of `Mount` keeps the count of its `Mount`. Core logs a dropped signal. Five pages whose `Mount` writes what it reads made 20 calls of `Mount`, and then stopped (ran)
    - alternative: a refresh never sends a signal | because: a `Mount` that marks messages as read then leaves the number in a second page old (read)
    - A page that the user does not see refreshes at most one time each 30 s, so that a title with a count still changes (owner, 2026-12-29). The client tells core
    - A refresh never runs the work of `Async` inside the loop. The running work shows its result, and then the new work starts. So a signal never holds a click (decided for now, the owner can change it)
    - A signal keeps a running `Stream` of `Mount` with the same key. A link and a `Remount` still replace it. If this needs more than about 20 lines, it stays a known gap (decided for now, the owner can change it)
    - A write without the `ctx` of the page has no count. Then only the pause limits a loop (open)

11a. A later `Mount` of a page with a socket that fails with `ErrNotFound` or a refused topic loads the page again (decided for now, the owner can change it). This is so for a signal, a link, a `Remount`, a tab sync and their work. An app returns these for data that the user must not see.
    - The `Mount` of a new connection and its work do not load it, also after a break. The new page could get the same error, without end. For a refused topic, see [M5h](m5h.md), decision 16
    - A check of `TopicACL` that fails with an error of its own is no refusal (ran)
    - An action over HTTP keeps the status of today: 403 for a refused topic, and 500 for `ErrNotFound` (ran for 403, read for 500)
    - After each other error, for example of a database that does not answer, the page keeps its data (owner, 2026-12-29). A refresh tries again with pauses of up to 30 s. Core never closes a page for such an error. M5d adds a small note for the user
    - Work of `Mount` that fails tries again too, if the page read a set, also on the first load | because: without this, such a page showed its error until the data changed (ran)
    - alternative: close the page after five errors | because: a database that is down then loads each open page again

**PocketBase**

12. Decisions 12 to 15 move to [a release of lvt after M5](#pocketbase-with-go-types-after-m5) (owner, 2026-12-30): `Find`, `Create`, `Update` and `Delete` with Go types, `lvt gen store`, and `lvt new` without a database.
    - because: M5 is ready earlier, and no other phase needs them. Phase F needs only decision 20
    - The first cost: with lvtpb, a person who leaves a team can still see its rows on a page that is already open, until this page loads again (owner, 2026-12-30)
    - The second cost: M5 has no shorter code for the database. An app that keeps data only in tags uses lvtpb of today or its own SQL
    - lvtpb of today stays in M5, and works with the new core

**SQL (goes out of M5)**

16. Goes away, because a write woke each page of its table. With 1,000 people who each have their own list, a click took 107 to 320 ms, and not 3 ms (ran). The signal for SQL gets its own plan after M5 (owner, 2026-12-27). Until then, an app with SQL calls `Publish`, as today.
17. Goes away with decision 16. The history of this file has the first design, and the results of its trial.

**A form without JavaScript (only an example)**

18. Goes away, because core keeps nothing between two clicks over HTTP (owner, 2026-12-27). The app keeps the steps of a form in hidden fields, in the address or in its database. Decision 21 shows this to the developer.
    - alternative: core moves the page to the next click, with a name in the address | because: Back, a restart and a second server then lose it (read)

**The tags go away (Phase F)**

19. An app with a tag `lvt:"persist"` does not start. The compiler does not check tags, so the start is the first moment. The error names each field and the four new places: `Mount`, the address, the database, or a plain field. It says that a plain field goes away at a reload and at each break, and that the address keeps a field after both. For `sync` it also names `Publish`, because the tab sync goes with the tags.
    - because: a tag that does nothing loses data, and nobody sees it
    - alternative: a line in the log | because: nobody reads it
20. lvtpb moves the number of rows shown (`.Shown`) into the address, and its tag goes away. A new page shows more rows with a link that has the number in its address. The button `show-more` stays. Over HTTP it opens the same address. Over a WebSocket it shows the rows at once, but the address stays, because an action cannot change it before Phase C of [M5c](m5c.md). The link and the button work without JavaScript (ran in a trial, on the branch `m5i-store`). This is Phase C. It is built on lvtpb of today, and not on that branch.
    - because: with the tag, an app does not start (decision 19)
    - The parameter is `shown.<list>`, for example `?shown.recent=40`. `.MoreURL.<list>` gives the link
    - A number that is wrong gives the first page. `Config.MaxRows` is the limit
    - A second tab does not follow any more (owner, 2026-12-29)
    - alternative: a plain field in M5, and the address in the release after it | because: "Show more" works today in each app with PocketBase and a paged list. With a plain field, a reload or a break shows only the first rows. Without a WebSocket, each click starts from the first rows again (read, `lvtpb/live.go :: window`)
21. The docs have an example of a form with three steps and hidden fields, which works without JavaScript. The tool marks an action over HTTP that changed a plain field, because the next click starts without it (open).
    - because: a plain field works in the tests of the developer over a WebSocket, and a user without one loses it. The owner wants the tool to show this (2026-12-27)
22. `ctx.EndSession()` stays, without records and marks. It closes the pages of this login in each handler of the process. A message does the same on the other servers.
    - After an end, in an action or in `Mount`, what still runs for the session sends nothing to it: `Publish` to its own topic (only without a user ID), `TriggerAction`, and a flash. Its `Async` and `Stream` stop because its tab closes. A publish to a different topic and `Changed` stay, because they have no data of the session alone.
    - [M5k](m5k.md) builds this. The message has a hash of the session, and not the login. So Phase F deletes `sharesLogin`
    - Two apps on one host share the session of the browser, so a sign-out in one closes the pages of the other ([M5k](m5k.md), "What a developer sees")
    - Without a broadcaster, the tabs of the browser tell each other
23. Core has a test of two people at one browser, in `internal/twopeople`. `want_test.go` has what each cell gives today, and why. The test fails if a cell gets worse, and if it gets better and the table is old.
    - because: a place that keeps data of a person shows only in a run of both persons
24. Built: a state can have a method `BeforeMount`. Core calls it before each `Mount`, on the same state, and handles its error as an error of `Mount` (owner, 2026-12-29).
    - because: a library that an app embeds in its state can load its own data without code in `Mount`
    - It stays in M5, also without a user in lvt | because: the later release of lvt then needs no new core

## How each field moves

A script counted the fields with a tag, without tests (ran). I gave each field its place by its name and its comment (read).

| New place | our review tool | docs | examples | lvtpb |
|---|---|---|---|---|
| `Mount` already knows it, so only the tag goes | 14 | 2 | 3 | 0 |
| A plain field, so only the tag goes | 22 | 5 | 4 | 0 |
| The address | 7 | 4 | 4 | 1 |
| The database, or the file of the app | 7 | 23 | 15 | 0 |
| The login cookie | 0 | 2 | 4 | 0 |
| All, 117 | 50 | 36 | 30 | 1 |

This count was made when a page still went on after a break. Of the 31 plain fields, those that must stay after a break now need the address. The audit of Phase F reads them again.

An existing app takes these steps:

1. It starts with the new version, and the error lists its fields.
2. It removes the tag of the fields in the first two lines. A plain field goes away at a reload, at each click over HTTP, and at each break. If the field opens a row with a form, it goes into the address, because its typed text is otherwise lost at a break.
3. It reads the fields for the address with `ctx.GetString` in `Mount`, and changes the buttons to links.
4. It moves the rest to its database, and loads it in `Mount`. The database is its own SQL, or PocketBase with lvtpb of today.
5. For a field with `sync`, the app calls `Publish` after the write, or `Reads` and `Changed`. A live list of lvtpb needs neither.
6. It removes `WithSessionStore`, and its own session store.

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `reads.go` (new), `run.go`, `context.go`, `connection.go`, `mount.go`, `mount_work.go`, `template.go`, `pubsub/redis.go` | 1, 8 to 11a |
| core | `state.go`, `stored_fields.go`, `stored_save.go`, `stored_record.go`, `session_stores.go`, `session_redis.go`, `check_store.go`, `opened_pages.go`, `health.go`, `template.go` | 7, 19 |
| core | `direct_uploads.go`, `end_session.go`, `inspect_record.go` | 7, 21, 22 |
| client | `livetemplate-client.ts`, `transport/websocket.ts` | 11 |
| lvt | `lvtpb/live.go`, `lvtpb/doc.go`, `lvtpb/paging_test.go`, `lvtpb/e2e/` | 20 |
| docs | `docs/references/session.md`, `controller-pattern.md`, `CHANGELOG.md` of core, the guides and 13 examples of docs, `examples/form-steps/` (new) | 1, 7, 18, 19, 21 |

## Assumptions to verify before building

- An older client works with the new core (open). It never says that it is hidden, so its page refreshes also while hidden (read). The client of today needs up to 20 seconds in Chrome to connect again (ran), and M5d makes this fast.
- A page of lvtpb reads its address again after a link, and not only at a connect (open).

## Phases

Each phase starts with an Audit, which reads the code again and changes this plan first. The Implementation comes next, and the Acceptance is the list. "Learn" records only surprises.

### Phase B: the signal
- Audit: read the queue of `internal/session/registry.go`, and each caller of `Mount`. A `Mount` after a signal must know the user that the middleware put into the request, and today a push does not (`TestContextOfEachCause`). Decide what the user sees if the error of a `Mount` stays, for example after somebody deleted the record.
- Implementation: decisions 1 and 8 to 11.
- [x] `/simplify` on the diff.
- [x] `TestMountIsThePage` (new, from the second trial): each line of the table for a refresh in [Contract](#contract), also for a link and a `Remount`.
- [x] `TestReads` (new): the second page of a list wakes, and the page of a different list does not. A row that moves wakes both lists.
- [x] `TestReadsOrder` (new): a change during `Mount`, during an action, and between the page load and the socket. No page stays old.
- [x] `TestReadsTwoServers` (new): two processes with one Redis. The page on the second server has the new row, and the message has no plain value.
- [x] `TestReadsAfterAnError` (new): two `Mount` calls fail, and then the page is right without a new write.
- [x] `TestReadsSlowMount` (new): a `Mount` of 300 ms and a write each 50 ms. A click that writes nothing does not wait for a refresh that did not start.
- [x] `TestReadsLoop` (new): two pages whose `Mount` writes stop after three signals in a row.
- [x] `TestReadsHidden` (new) in Chrome: a hidden tab runs `Mount` at most one time each 30 s, and is right when it shows.
- [x] `BenchmarkChanged` (new): the time does not grow from 1,000 to 100,000 filters.
- [x] `TestReadsRandom` (new): after random writes, errors, links, closes and hidden pages, each open page equals a new page. 200 seeds with `-race`, and three faults that it found.
- Learn:
  - A link can take a change that waits, and a `Mount` can replace the work of a refresh. If this `Mount` or its work then fails, core must retry (`TestReadsAfterAFailedWorkOfALink`, `TestReadsAfterAFailedReplacement`).
  - The random test did not find the second case, because it makes errors only in a `Mount` that took a change.
  - Redis confirms a channel again after each new connection, so core can wake the pages then. No new function was necessary.
  - A click has the same number of allocations as before. It has 32 more bytes over a WebSocket, and 194 more over HTTP.
- [x] `TestReadsSaysIfItCounts` (new): `Reads` returns true in `Mount` and in its work. It returns false in `OnConnect`, in an action, for a closed page and without a page.
- Repair after the attack on Phase B:
  - [x] `TestReadsAfterAFailedWorkBeforeReads`: a page keeps its filters until all work is done, and the pauses grow.
  - [x] `TestReadsAfterAFailedFirstWork`: a failed first load tries again.
  - [x] `TestReadsGone` and `TestReadsGoneAtConnect`: the rules of decision 11a.
  - [x] `TestGoneInChrome`: a link and a `Remount` end on the 404 or 403. A `Mount` that fails only on the socket loads the page once.
  - [x] `TestPostedForm_ContextOfTheMountAfterABreak`: this `Mount` also has the values of the request.
  - [x] `TestChangesWait`, `TestShutdownSendsChanges` and `TestReadsTwoServers`: `Changed` does not wait, and no page stays old after Redis comes back.
  - [x] `TestReadsRandom` also sends actions over HTTP, and work fails before its query. 200 seeds with `-race`.

### Phase C: "Show more" in the address
- Audit: read `window` and `Mount` in `lvtpb/live.go`. Decide what a number does that is no number, is negative or is too large, so that nobody can ask for all rows of a database.
- Implementation: decision 20, on lvtpb of today.
- [ ] `/simplify` on the diff.
- [x] `TestMoreInTheAddress` (new): "Show more" works with and without JavaScript, and stays after a reload and after a break.
- [x] `TestPaging_ShowMoreWithJavaScriptOff` (today) passes without the tag of `.Shown`. `TestPaging_ShowMoreInTwoTabs` (today) has its new result, and the changelog names it.
- [ ] All tests of `lvtpb` and `lvtpb/e2e` pass with core and client of M5.
- Learn:

### Phase F: the tags go away
- Audit: count the fields again with the script, and read each one. Decide for each plain field if it opens a row with a form, because such a field needs the address. This phase does not wait for the [Go types](#pocketbase-with-go-types-after-m5). Before the store goes, two things must be in: the sealed text for direct uploads ([M5f](m5f.md), first commit of Phase D), and `Mount` after the body of a request with a file ([M5b](m5b.md), Phase E).
- Implementation: decisions 7, 18, 19, 21 and 22, and the examples.
- [ ] `/simplify` on the diff.
- [ ] `TestTagStopsTheStart` (new): the error has each field of the state and its type, and `Publish` for a field with `sync`.
- [ ] `git grep 'lvt:"persist'` finds only this test and the changelog, in core, lvt and docs. `git grep SessionStore` finds only the changelog.
- [ ] `TestDirectUploadsOnTwoServersAtTheSameMoment` (today) passes with the new place. A wrong address is refused, as today.
- [ ] `TestEndSession` and `TestEndSession_OtherServer` (today) pass without their lines about records. `TestEndSession_OtherApp` (today): two apps in one process, and two apps with one Redis for messages, do not close pages of each other.
- [ ] `TestFormSteps` (new) in Chrome, without JavaScript: the example with hidden fields has three steps, Back, a reload, an error of a field, and two tabs at the same time.
- [ ] `TestRowInTheAddress` (new) in Chrome: a row with its number in the address stays open after a break, and the typed text in it stays. A row in a plain field closes.
- [ ] `TestInspectPlainField` (new): the tool marks the action over HTTP of decision 21, and not the same action over a WebSocket.
- [ ] Each example of docs passes its browser tests. The counter uses a database, with SQL or with lvtpb of today.
- Learn:

### Phase G: the end
- [ ] `/simplify` on the diff.
- [ ] All suites of core, client, lvt and docs pass, with the browser tests. Each changed test has its reason in the changelog.
- [ ] A click, a page load and an idle viewer are not worse than on v0.39.12.
- [ ] `defaults.md` names the test of each line that this plan changes.

## Constraints

- Core has no database, and no name of one. A store gets `Reads` and `Changed`, and a state can have `BeforeMount`.
- No option, no new attribute, no new method for an app on `Context` other than the standard `Value`.
- M5i comes out together with M5. Nothing is pushed or released.

## Known gaps

- Data that an action loads into the state gets no refresh, until the page starts again (ran).
- After a break, a row in a plain field closes, and the text in it that is not saved is lost. The app can put the row into the address. The release after M5 repairs the case that nothing else changed.
- A refresh writes over text that is not saved, if `Mount` sets the same field (ran). A `Remount` does this today, but a signal comes more often. The browser keeps the text of the field that has the cursor.
- A list that `Mount` loads only if it is empty, or only for some users, stays as it was after a refresh (ran). The docs say: `Mount` sets each field that it owns at each run.
- Code behind `IsNewConnect` in `Mount` runs at each signal (ran). `IsInitialMount` or `OnConnect` is the place for a counter of visits.
- With lvtpb, a person who leaves a team can still see its rows on a page that is already open, until this page loads again. The owner accepted it for M5 on 2026-12-30. [The release of lvt after M5](#pocketbase-with-go-types-after-m5) repairs it.
- With lvtpb, the button `show-more` over a WebSocket leaves the address as it is. A reload or a break then shows the first rows again. Today the extra rows stay. Phase C of [M5c](m5c.md) closes this gap, and the link of decision 20 does not have it.
- With lvtpb and without a WebSocket, a record that an action saves with `app.Save` shows only at the next load. The same is true for a write in the work of an `Async`.
- An app with PocketBase cannot have its data on several servers.
- If an `Authenticator` cannot answer, for example because the database is away, a new page gets the status 503 ([M5k](m5k.md), decision 14).
- The sign-out of lvtpb closes the other open tabs with [M5k](m5k.md), Phase D.
- A process that ends without `Shutdown` can lose changes that wait for the broadcaster. If an app closes its broadcaster without `Shutdown`, core tries again without end.
- A record that goes away during a break stays on the page. The new connection closes, and the client tries again about each second. The mark `~back` closes this gap ([M5d](m5d.md), decision 20).
- An action over HTTP on a page without a socket does not load it again for `ErrNotFound`. It answers 500.
- A program without a LiveTemplate handler cannot send a signal.
- A `Mount` that writes at each run stops after three refreshes. A page can then stay old, and core logs a warning.
- A refresh keeps a running `Stream` with the same key, also if `Mount` now gives it a different source. [M5g](m5g.md) repairs it in the release after M5.
- An upload over HTTP that writes does not have its change in the answer. The page gets it at the next load.

## Contract

```go
// BeforeMount of a state runs before each Mount, on the same state. A library puts it on
// a type that an app embeds in its state. Its error is handled as an error of Mount.
func (s *T) BeforeMount(ctx *livetemplate.Context) error
```

What a page shows after a refresh, a link or a `Remount`:

| What `Mount` does with a field | The field after it |
|---|---|
| Always sets it | what `Mount` gives, also if the user changed it |
| Sets it only sometimes, and this time it does not | stays as it was |
| Sets it only if it is empty: a start value, a key, a version, a list | stays as it was, so a list gets old |
| Changes what is there, for example the tab of a user without the right | what `Mount` makes of it |
| Adds rows to what is there | has the rows two times, as with `Remount` today |
| Never sets it: only an action or news does, or it has `json:"-"` | stays |

```go
// Reads says that the page of ctx shows rows of set. where are pairs of a field and its
// value. A store calls it before its query. In a ctx that is of no page, it does nothing.
// where must have an even number of strings, else the page reads the whole set.
// Only equal values filter. For each other filter, leave the field out.
func Reads(ctx context.Context, set string, where ...string)

// Changed says that rows of set changed. A store calls it after the commit, with each row as
// it was and as it is. Without rows, it concerns each page that reads set.
// A row without a filtered field concerns each page that filters by that field.
// Call Changed after the commit. A change that a Mount cannot read yet gets lost.
func Changed(ctx context.Context, set string, rows ...map[string]string)
```

## Risks to act on

- **High: a person gets the page of a different person.** Act: the tests in `internal/twopeople` (decision 23), and `TestEndSession` with `TestEndSession_OtherServer`. No page waits without a socket in M5.
- **High: a page stays old, and nobody sees it.** Act: `TestReadsOrder`, `TestReadsTwoServers` and `TestReadsAfterAnError`. The tool shows a query without the `ctx` of the page (open). No module of lvt calls `Reads` in M5, so only the tests and the apps show a fault.
- **High: an app that used `sync` forgets `Publish`.** Act: the error of decision 19 names `Publish` for each field with `sync`.
- **Medium: an app puts an opened row into a plain field, and its user loses typed text at a break.** Act: the error of decision 19 and the changelog name the address.
- **Medium: PocketBase stops an app in production.** Act: the starter of today pins its version.

## For the release after M5

The owner moved this out of M5 on 2026-12-30. The design stays here for the next plan.

A page that **waits** has no socket at this time. It is in the memory of its server.

### Decisions 3 to 5: a page after a break

3. A page goes on only after a break of its socket, on the same server and within 3 minutes. An action of the user must have run on it. The rule has four steps:
   - First, the owner of the new request is equal (decision 5). Core compares it before it touches the old socket
   - Second, core runs `Mount` and `OnConnect` on an empty state with the new request, as v0.39.12 does
   - Third, if the state after this `Mount` is equal to the state after the last `Mount` of the page, the page goes on. Its own topics, streams and works stay
   - Fourth, in each other case the new state is the page, and it gets a new page name. The old page ends, but only if the owner was equal
   - because: each doubt gives the behavior of v0.39.12. A larger form of this rule passed the tests of the attack three times (ran, larger form). This exact rule is open
   - A state that core cannot compare safely is not equal: a map, a function, a channel, or a pointer that core followed too deep. Core must not read a map that a different goroutine writes
   - `IsNewConnect` is true in this `Mount` | because: a `Mount` that loads only `if ctx.IsNewConnect()` otherwise gives an empty list (ran)
   - alternative: the page goes on without `Mount`, as in Blazor | because: a page then keeps the old person if the server changes the person behind an equal cookie. An app without a signal shows old data
   - alternative: `Mount` on the old state | because: rows came two times, topics and streams ended, and rows of a lost right stayed (ran)
4. The page object itself waits in the memory of the server, with its private fields, pointers, topics and works. Core encodes nothing, and Redis never gets a field.
   - alternative: a record of the page in a store | because: after a break, a page came back with half of its state, for example with step 3 and the price 0 (ran)
   - A new socket waits at most 2 seconds for a method that still runs, for an action and for news. Then the page starts again
   - A page on which only news of the server ran does not wait | because: after one `Publish`, 100 of 100 viewers waited (ran)
   - If the memory gets low, the largest page goes first | alternative: the oldest one | because: one browser then pushed out the page of a different user in 5 seconds (ran)
   - The limit is for the process and looks at its real memory | because: core counted 16 MB for pages that held 1.5 GB behind pointers (ran)
   - `Shutdown`, a restart and a second server start the page again. The new page name stops an old page on the first server from coming back (ran, larger form). A tab that the user closes sends the code 1001, and its page ends at once. Each other end is a break (ran)
5. The owner of a page is a hash of the user, the group, the page name, all cookies, all headers and the client certificate. Core leaves out only its own flash cookie, the headers of the transport and the cookies of known statistics scripts.
   - because: a name that core does not know must start a page again, and not leak. So each name that core leaves out must be safe
   - alternative: a list of headers that name a user | because: a second person got the data through a header that was not in the list (ran)
   - Only whole names of statistics scripts are on the list, and each has a test | because: `__Host-`, `_gallery_session` and `ph_session` can be login cookies (ran). `loginOf` on the branch `m5b-page` already has these names
   - If an answer sets a new cookie, it becomes a part of the owner. If an answer changes a cookie, the page starts again after a break | because: this can be a new person (ran)
   - A cookie or a header that is new in each request starts the page again at each break. The log names it, without its value (open)

What a page shows after a break. "Goes on" means that all fields stay. "Starts again" means that all fields come from the new `Mount`:

| What occurred | The page |
|---|---|
| The user opened a row, and `Mount` gives the same data | goes on |
| `Mount` adds rows to its list, or subscribes behind a private flag | goes on, with each row one time and with its topics |
| `Mount` gives different data: a changed row, less after a lost right, a new key, the time or a random value | starts again |
| `Mount` returns an error, or a refused topic | starts again with this error. [M5h](m5h.md), decision 16, has the refused topic |
| No action of the user ran on the page | starts again |
| A cookie, the user or a header changed | starts again. Core does not touch the page of the other owner |
| More than 3 minutes, a restart, a different server, or a socket that waited 2 seconds for a method | starts again |
| A signal, a link or a `Remount` ran `Mount` on the page before the break | open, see the audit of [Phase A](#phase-a-a-page-after-a-break) below |
| The page works over HTTP | no page waits. Each click starts from `Mount` |

Files: `kept_page.go` (new), `connection.go`, `mount.go`, `page_id.go`, `takeover.go` and `end_session.go` in core.

Make sure before the build that no usual proxy names the user in a header that decision 5 leaves out (read). No real proxy ran.

Two gaps come with this part. The owner accepted both on 2026-12-27:

- Data that an action loads is old after a break too (ran). If the user loses the right to it during a break, it can stay on the page. v0.39.12 removes it.
- The server can change the person behind an equal cookie. If `Mount` gives the same data for both persons, the next person sees the open page. An app with an `Authenticator` does not have this gap.

### Phase A: a page after a break

A new attack tests the finished phase before it goes into a branch. This is the stop rule. If the attack finds data of a different person, lost data or wrong data, decisions 3 to 5 go away. Each page then starts again after a break, as in M5.

- Audit, before any code:
  - A signal, a link and a `Remount` run `Mount` on the page as it is. The state after it also has the open row, so a `Mount` on an empty state cannot give an equal one (read). Such a page starts again, for example after the user added a task. Find a safe compare, or tell the owner
  - The new `Mount` can lose a right to a topic and hide the error. Its state is then equal, and the old page still gets the news (read). Decide how core compares the topics, and if the result of `OnConnect` counts
  - Decide what ends the topics, streams and works that the new `Mount` started, if the old page goes on
  - Read `takeover.go`. A form with a file waits there on the older socket, and one way must cover both
  - Choose the limit for the memory of all pages that wait
- Implementation: decisions 3 to 5.
- [ ] `/simplify` on the diff.
- [ ] `TestAfterABreak` (new): each line of the table in [Decisions 3 to 5](#decisions-3-to-5-a-page-after-a-break).
- [ ] `TestAfterABreakTwin` (new): 300 seeds with `-race`, also with `Async`, `Stream` and a link. After each break, the page is equal to its twin without a break, or to a page that starts again. It is never a mix. A state with a map that a different goroutine writes gives no race.
- [ ] `TestNextPerson` (new): the 17 cases of the second trial, the cookie names of decision 5, and an unknown header. A second person cannot close the page.
- [ ] `TestSignOutWhileAPageWaits` (new): a sign-out on server B reaches a page that waits on server A. Also without a broadcaster and with an equal cookie. In the second trial, this case leaked (ran).
  - One idea: the client forgets the page name of each tab at a sign-out (open). If no way works, pages wait only in an app with one server or with a broadcaster
- [ ] `TestBackToTheFirstServer` (new): a tab goes from server A to B and back to A. It never shows the old page of A.
- [ ] `TestSlowMethodInABreak` (new): an action of 20 seconds, and a slow method for news. The page works after at most 2 seconds.
- [ ] `TestWaitingPagesLimit` (new): 100 viewers do not wait after one `Publish`. Pages with data behind pointers stay under the limit, and a small page outlives the large ones of a different browser.
- [ ] `TestBreakInChrome` (new): a break, a reload, a duplicated tab, Back, and Back after the next person signed in.
- [ ] `BenchmarkTurn` (new): a click on 20 and 1,000 rows is not slower than on the commit before. 10,000 pages that come back together are not slower than on v0.39.12.
- [ ] The full suite of core passes with `-race` on this rule. The new attack found nothing, or the stop rule applied.
- Learn:

## PocketBase with Go types, after M5

The owner moved this out of M5 on 2026-12-30. It is a release of lvt only and can come out alone, before or after the other parts that left M5. The design stays here for its plan.

After this release, a developer reads and writes records as Go types. `Mount` runs again when a record changes that it read, and an open page follows each right that its rules read.

This page of an app has no code that loads the list again:

```go
type State struct {
	lvtpb.State
	List  string       // which list shows is in the address
	Tasks []store.Task // Mount loads it, and core runs Mount again when it changes
}

type Tasks struct{ lvtpb.PageOf[State] }

func (c *Tasks) Mount(s State, ctx *livetemplate.Context) (State, error) {
	var err error
	s.List = ctx.GetString("list")
	s.Tasks, err = store.Tasks.Find(ctx, store.Tasks.List.Is(s.List), store.Tasks.Title.Up())
	return s, err
}

func (c *Tasks) Add(s State, ctx *livetemplate.Context) (State, error) {
	_, err := store.Tasks.Create(ctx, store.Task{Title: ctx.GetString("title"), List: s.List})
	return s, err // "Cannot be blank." shows beside the field title
}
```

### What exists

- The steps 1 to 4 [below](#the-steps-of-the-go-types) are built. Steps 2 to 4 are on the branch `m5i-store` of lvt, and they are not ready. A second attack found cases in which an open page still keeps rows after a lost right. Their repair is in work, and a new attack must follow.
- That branch also has repairs for lvtpb of today, and its changelog lists them. Four are in M5 in a small form that does not need the Go types:
  - A write of a page in `app.RunInTransaction` gives an error at once (`TestPageWriteInTransaction`).
  - A page shows a hidden email only to a person who may manage its user, also after a lost right (`TestHiddenEmail_LostRight`).
  - A database that does not answer signs nobody out (`TestNoAnswer`, `TestLiveList_UserThatCannotBeRead`).
  - Without a WebSocket, a page shows its own writes (`TestWrite_ShowsWithoutWebSocket`).
- Core of M5 has `Changed`, `BeforeMount` (decision 24) and `Reads`, which says if core follows the data (decision 8). So this release needs no new core.

### Decisions 12 to 15, 25 and 26

12. `store.Find` and the `.Live` lists use the same live list, with the same rules and the same check of a changed row by its id. The open pages with the same user, query and filter share one list.
    - After a change, the list checks only the changed rows. If its rows are different after that, it calls `Changed`, and only the pages of this list run `Mount`. The set of `Reads` is the list, and not the collection
    - because: a read of 500 rows takes 9.0 ms, and a check of one row 0.09 ms (ran). For 100 users with 500 rows, one full read for each user is about 900 ms for each write
    - alternative: the collection is the set, and `Changed` gets the old and the new row | because: with a rule such as "the rows of my teams", each write then wakes each page of the collection. Each write must also read the old row first, and an update took 235 µs and not 131 µs (ran)
    - alternative: pages share one full read for 1 second, as in the audit | because: users cannot share a read
    - lvtpb links each write of a page to its `ctx`, because PocketBase does not pass it on (ran). So the answer to an action has the change (decision 10)
    - A new page always reads by itself, so a change without a signal shows there
    - Only the `Find` of `Mount` and of its `Async` uses a live list. In an action, `Find` reads the database one time
      - because: a search box made a live list for each text, and each click waited for the lists of all visitors (ran, attack)
    - Two pages share a list only if the same SQL runs with the same values | because: a key that is only similar can give the rows of a different person (ran, attack)
    - If a rule or a filter reads a second collection, a change in that collection checks the full list | because: an open page otherwise keeps rows after a lost right (ran). The `.Live` lists get the same rule
    - A rule with the time, for example `@now`, checks the full list at each read | because: a row that is too old otherwise stays (ran)
    - `store.Find` goes to new apps, because it is as fast as a `.Live` list. The test had 100 users with 500 rows each. One change took 277 to 331 ms of the processor with `Find`, and 345 to 388 ms with `.Live` (ran)
    - A sorted list with more than 50 rows checks the changed rows first. It reads all rows only if a row can have a different place. At most 15 lists read at the same time, because a new connection to SQLite cost more than the read of a row (ran). Both kinds of lists have this
    - PocketBase checks a saved record with the rule that the record was loaded with. If a job loads a record, and the rule then changes, lvtpb itself tells the lists (ran)
    - If a rule changes and lvtpb cannot use the new one, or cannot read the rows with it, the list is empty and the log has the reason. If the rules are the same and only the read fails, a page of `Mount` keeps its rows, also after a change of its user
13. `lvt gen store` writes one Go type and one table for each collection. `Is` gives a filter, `To` a new value, and `Up` and `Down` the order.
    - because: `store.Tasks.Titel` does not compile, and the message names the file and the line (ran)
    - `Find`, `Create`, `Update` and `Delete` use the rules and the checks of PocketBase that lvtpb has. "Cannot be blank." arrives at the field `title` (ran)
    - `Create` leaves out empty values (open) | because: the rule `@request.body.done:isset = false` otherwise refuses each new record (ran)
    - `Find` also takes a filter text and a limit | because: a search needs both. Values go into the text only as parameters
    - `Find` without a limit gives all rows, as `Records.Find` does | alternative: at most `Config.MaxRows` | because: a sum over the rows is then wrong, and nobody sees it
    - `Find` takes a `context.Context`, so the work of `Async` can use it. Without a page in it, for example in a job, `Find` returns an error and reads nothing
    - `Create` puts the signed-in user into an empty relation only if the create rule asks for it, as in `owner = @request.auth.id` (decided for now, the owner can change it)
      - because: the field `assignee` of a task also got the user, and nobody saw it (ran, attack)
      - `Create` does not fill it for `owner.id = @request.auth.id`, or for a rule with `||`. The app then sets the field itself
      - The built-in action `create` still fills each empty relation to the users, as in v0.18.1
    - In `app.RunInTransaction`, a call needs `lvtpb.InTransaction(ctx, tx)`. Without it, the call gives an error at once
      - because: such a write otherwise waits for the transaction that calls it (ran, attack)
      - alternative: lvtpb finds the transaction by itself | because: PocketBase gives it only to the function of the developer (read)
    - `Records.Find` refreshes a page only if the page has a state of its own | because: such a page is new. In a page of today, `Mount` would run at moments when it does not run now
    - `Update` takes only the fields that change | because: a full record writes old values over the change of a different person
    - alternative: generics without a generator | because: they give a type for the row, but no names for a filter
    - A name that is the same in singular and plural, such as `people`, gets the type `PeopleRecord` | because: the first version did not compile (ran)
14. Under `go run`, a change of a collection in the dashboard writes the types again, beside the migration. `store.go` holds the id of each collection and the names and types of its fields. The app compares them with the collections at the start and at each typed call. A field that is missing or has a different type stops the start. While the app runs, a load or a save gives the same error (owner, 2026-12-29).
    - The message is: "store/store.go does not know the change of the collection tasks: title is now name. Run lvt gen store." (open). A new field does not stop the app, because old code can ignore it
    - The generator loads the migrations of the app and not its pages | because: a page with an old type otherwise stops the command that repairs it (read)
15. `lvt new` makes an app without a database. The first command that needs one adds PocketBase: `lvt gen store`, `lvt gen page`, `lvt gen resource` or `lvt gen auth`. The kits with SQL stay for an app with several servers (owner, 2026-12-27: "pocketbase only if persistence is needed").
    - because: an app that shows a clock or the prices of a different service stores nothing. A database then only adds a file, a login and a dashboard that somebody must protect
    - alternative: PocketBase in each new app, which the owner refused, or SQLite with the SQL kit | because: with SQLite, a new app has no sign-in, no rules and no dashboard at its first start
    - A new collection without a rule gets one: only signed-in people, and each person sees only the own rows. The command adds a field for the owner of a row (owner, 2026-12-29)
    - `lvt gen resource` adds PocketBase, makes the collection with its rule and its owner field, and writes a page. `lvt gen auth` adds PocketBase, which has the account pages
    - PocketBase starts the program. So the start code of a new app is in `start.go`, and the command replaces this file. The pages keep their addresses (ran, without the command)
    - The first line of `start.go` has a hash of the rest. If the developer changed the file, the command shows the new lines and changes nothing (open)
    - PocketBase runs on one server. Its docs for v0.43.3 say that it is "NOT recommended for production critical applications yet" (read, 2026-12-27)
    - If an app moves from PocketBase to SQL, its actions call `Publish`. Queries, rules and users do not move by themselves
25. A page of lvtpb has its own state with `lvtpb.PageOf[State]`, and this state embeds `lvtpb.State`. `BeforeMount` of `lvtpb.State` then gives the user, the language and the lists. So the app cannot forget it.
    - A page with `lvtpb.Page` works as today: `Page.Mount` loads the lists, and an app with its own `Mount` calls it | because: such an app sets values before this call, or writes a row before it
    - The app does not start if a method has the state of a different page, or if a state hides `BeforeMount` of lvtpb | because: core does not call such a method, and nobody sees it
26. A number changes safely with `Add` and `AtLeast` (owner, 2026-12-30). Nothing of it is built. The database computes the new value, and `AtLeast` refuses the update if the new value is too small:

    ```go
    cup, err := store.Products.Update(ctx, id, store.Products.Stock.Add(-1), store.Products.Stock.AtLeast(0))
    ```

    - because: a page that reads the stock and then writes it gave 6 to 20 orders for 5 cups, without a warning (ran, attack)
    - lvtpb runs the update in a transaction of its own, or in the one of the app. The rules, the hooks and the signals stay as they are
    - The app can find the refusal with `errors.Is`
    - An order in the same step still needs `RunInTransaction` around both calls | because: a failed order otherwise leaves the stock too small
    - alternative: `"stock-": 1`, which PocketBase has | because: it has no condition, and outside a transaction it also gave 6 to 20 orders (ran)
    - alternative: only `RunInTransaction` with a read and a write, which gave exactly 5 orders in 3 runs (ran) | because: the short code is then the wrong one, and a test with one user does not show it
    - LiveView with Ecto has one step with a condition: `update_all` with `where` and `inc` (read)

### The names that lvtpb gets

The generated code uses `Table`, `Field` and `With`, and the developer uses the rest:

```go
type PageOf[S any] struct{ /* ... */ } // the controller of a page with the state S
type Page = PageOf[State]

type Table[T any] struct{ Collection string }
func (t Table[T]) Find(ctx context.Context, how ...) ([]T, error)
func (t Table[T]) Create(ctx context.Context, v T) (T, error)
func (t Table[T]) Update(ctx context.Context, id string, set ...) (T, error)
func (t Table[T]) Delete(ctx context.Context, id string) error

type Field[V any] string // Is(v) filters, To(v) is a new value, Up() and Down() sort
type With string         // a relation that Find also reads
func Filter(text string, params ...dbx.Params) // for Find
func Limit(n int)                              // for Find

func InTransaction(ctx context.Context, tx core.App) context.Context // for calls in app.RunInTransaction
func (r Records) InTransaction(tx core.App) Records
```

### Files of the Go types

| Repo | Files | Decisions |
|---|---|---|
| lvt | `commands/new.go`, `commands/new_pocketbase.go`, `commands/gen_store.go` (new) | 15 |
| lvt | `lvtpb/ownstate.go` (new), `lvtpb/store.go` (new), `lvtpb/mountlist.go` (new), `lvtpb/rulereads.go` (new), `lvtpb/savedfields.go` (new), `lvtpb/transaction.go` (new), `lvtpb/errors.go` (new) | 12, 13, 25, 26 |
| lvt | `lvtpb/hooks.go`, `lvtpb/livelist.go`, `lvtpb/liveclients.go`, `lvtpb/live.go`, `lvtpb/query.go`, `lvtpb/records.go`, `lvtpb/register.go` | 12, 13, 25 |
| lvt | `lvtpb/gen_store.go` (new), `lvtpb/pagecmd.go`, `internal/starters/pocketbase/files/` | 14, 15 |

Make sure before the build that `EXPLAIN` names each collection that a list rule reads. It did for a relation (ran). `@collection` and a relation of the user are open.

### The steps of the Go types

The audit is done. A page has its own state with `lvtpb.PageOf[State]`. The live lists of today stay, because `Reads` and `Changed` on the collection were slower: one change for 200 pages took 52 ms of the processor before, and 1,023 ms after (ran). The pages of an app without a database keep their addresses when it gets PocketBase (ran).

Each step ends with `/simplify` on its diff and is one commit.

| Step | What | Status |
|---|---|---|
| 1 | The dashboard answers only in development mode (lvt pull request 418), and core calls `BeforeMount` | done, in M5 |
| 2 | lvtpb: a page with its own state | on the branch |
| 3 | lvtpb: the signal of a live list, and the second collection of a rule | on the branch, repairs in work |
| 4 | lvtpb: `Find`, `Create`, `Update` and `Delete` with types, on the live lists | on the branch, repairs in work |
| 5 | `lvt gen store`, and the check for old types | ☐ |
| 6 | `lvt new` without a database, and the commands that add PocketBase | ☐ |
| 7 | "Show more" in the address | It is [Phase C](#phase-c-show-more-in-the-address) of M5. Join it with this branch |
| 8 | The docs, and the starter with a test of a page | ☐ |
| 9 | `Add` and `AtLeast` | ☐ |
| 10 | A new attack on the finished layer, before it goes into the joined branch | ☐ |

The ticks below are from runs on the branch before the second attack. Run them again after its repairs.

Steps 2 to 4, for all apps:

- [x] `TestPageOwnState` and `TestPageOwnState_Actions` (new): a load, a socket, a link, a refresh, `Async` and the built-in actions on a page with its own fields.
- [x] `TestPageWrongState` (new): the app does not start in the cases of decision 25.
- [x] `TestMountWritesFirst` (new): a `Mount` that writes and then calls the `Mount` of lvtpb shows the new row.
- [x] `TestTyped` (new): create, find, update, delete, a relation, the error of one field, and a write from the dashboard. Also a create rule with `isset`, and `Find` with a filter text and a limit.
- [x] `TestTypedOwnAnswer` (new): the answer to an action has the row that the action wrote.
- [x] `TestTypedRules` (new): rows go away after a lost right, after a changed rule, and with a rule that uses the time.
- [x] `TestTypedNoPage` and `TestTypedTwoApps` (new): `Find` in a job gives an error. Two apps in one process do not wake each other.
- [x] `TestOldCopy` (new): a job saves an older copy of a record that moved to a different list. Both lists are right. In the first trial, one stayed old (ran).
- [x] `TestSignalTransaction` (new): a rollback changes no page, and a slow hook of the app does not hold the signal.
- [x] `TestStoreRandom` (new): random users, teams, rules and writes by pages, jobs, the API and the dashboard. In the end, each open page equals a new page of its user. During the run, no page shows a row that its user could not read since its `Mount` began.
  - The check during the run is for the lists that `Mount` reads. The `.Live` lists, and the name of an expanded user, have only the check at the end
  - The run takes a right away at least 5 times, and reads fail in a quarter of its steps. 20 runs with 300 steps found nothing
- [x] `BenchmarkTypedFind500x100` (new) is not slower than the same `.Live` list.
- [x] `BenchmarkLive_ManyLists` and `BenchmarkLive_Fanout100` are not slower than on the commit before.
- [x] `TestCreate_Owner` and the tests in `listkey_test.go`, `findonce_test.go`, `lostright_test.go`, `rulereads_test.go`, `broken_test.go` and `transaction_test.go`. Each group fails on the code before its repair.
- [x] A database that does not answer signs nobody out (`TestBroken_User`). A list tries again by itself (`TestBroken_LiveList`, `TestBroken_Async`, `TestBroken_OtherReader`).
- [x] A message in a busy room costs the pages of the room 104 to 111 ms of the processor. Before the signal of step 3 it was 103 to 121 ms, with that step 648 to 699 ms, and on v0.18.1 171 to 192 ms.
- [ ] The tests of the second attack pass, and the full suite of lvtpb with `-race` ends in less than 10 minutes.

Steps 5 to 9:

- [ ] `TestWrongField` (new): `go vet` refuses a wrong name and a wrong type.
- [ ] `TestStoreIsOld` and `TestStoreRenamedWhileRunning` (new): the app stops with the message of decision 14 after a renamed field, and starts after a new one. While it runs, a load and a save give the same error.
- [ ] `TestNewWithoutDatabase` (new): an app from `lvt new` compiles, and its `go.mod` names no database.
- [ ] `TestAddPocketBase` (new): each command of decision 15 adds PocketBase to this app, and it compiles. With a changed `start.go`, the command changes no file and shows the lines.
- [ ] `TestStock` (new): 20 buyers and 5 cups give 5 orders in many runs. Also with an order in the same transaction, a failed order that gives the cup back, two `Add` of one field, a number without a value, and a rule that hides the record.

Learn:

- `x.members ?= @request.auth.id` compares the text of the whole relation in PocketBase. The rule that works for a member is `x.members.id ?= @request.auth.id`.
- Only the random test found the case of a job that loads a record before its rule changes, in about 1 of 30 runs.
- The browser tests found that the records of a new guest had no context. No unit test read with them.
- After a failed read, the first page that reads the list again can be a different one. The list must then tell all its pages. Only the random test with 300 steps found this, in 2 of 20 runs.
- The answer of PocketBase to a write in a transaction comes only at its end. So lvtpb takes the saved record from the hook.

### Constraint and gaps of the Go types

An app that uses lvtpb of M5 works without a change.

- A write of a second process on the same data, or with SQL, sends no signal. The page shows it at the next load.
- A rule that uses the time changes rows without a signal. The page shows it after the next change of the list, or at the next load.
- An app can call `IgnoreUnchangedFields(true)` on a record. Two such saves at the same time can hide a new row from a list with a path value until its next read (read).
- lvtpb does not see a transaction in a goroutine that the transaction started, or in `Transactional` of dbx. A write there waits without end if it has no `InTransaction`.
- An action that wraps its `ctx`, for example with `context.WithTimeout`, still gets a live list from `Find`. The same is true for `OnConnect`. The result of `Reads` in core of M5 closes this gap.
- If a `Stream` of `Mount` calls `Find`, it gets an error, because core gives the stream no `ctx` of the page.
- PocketBase drops the message for a `.Live` list if its own check of the row fails at that moment. The row then shows at the next load or full read, as in v0.18.1 (ran).
- After `SignInGuest`, `Find` with Go types still acts as a visitor in the same request, and finds less (ran). The records that `SignInGuest` returns act as the guest.
- PocketBase can delete more records because of one delete. The answer to this action can lack these other changes, and the page gets them right after it (read).
