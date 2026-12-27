# Plan: M5i, where the data of an app lives

After M5i, `Mount` reads the database, and an action writes to it. Core runs `Mount` again when this data changes, and a page goes on after a break. The tags `lvt:"persist"` and `lvt:"persist,sync"` go away. The owner's short page is [m5i.md](../m5i.md).

These words have one meaning in this plan:

- A **socket** is the WebSocket of a page. A **break** ends a socket, and the same page opens a new one.
- The **page id** is a random text of core that lives only in the JavaScript of one open page.
- A **store** is the code between an app and its database: lvtpb, or the SQL package of lvt.
- A **signal** is a call of `Changed` in a store. A **refresh** is a `Mount` that core runs because of a signal.
- A **writer** is what changed a field last: `Mount`, `OnConnect`, the user, or news (a `Publish` or a `Stream`).
- The **trial** is a test version of this plan, on a copy of the branch of M5b.

Each statement has a mark. (ran): a test shows it. (read): only the code or a text shows it. (open): nobody tested it.

## Correction of 2026-12-27: a proposal

Two attacks tested this plan. The first one refuted Phase A, and the second one refuted its first replacement. The owner has six questions on the [short page](../m5i.md). Until the answers, build none of decisions 1 to 7, 16 to 18, and Phases A, D and E. After them, the decisions below replace the old ones, and this section goes away.

| Old | New | Because |
|---|---|---|
| 1 to 3, the writer of each field | What `Mount` returns is the page, as with `Remount` today | Core cannot tell a corrected value from an old one. A page got the id of one record and the title of a different one (ran) |
| 4 and 6, a record in the store | The page object itself waits in the memory of the server. No store | Private fields, pointers and news stay. Nothing is encoded, and Redis never gets a field |
| 5, who owns the page | A hash of the user, the group, the page name, all cookies, all headers except those of the transport, and the client certificate | A name that core does not know must start a page again, and not leak. With a list of user headers, a second person got the data (ran) |
| 5, "cookies whose name starts with `_`" | Only whole names of statistics scripts count as unimportant. Each one has a test | `__Host-`, `_gallery_session` and `ph_session` can be login cookies (ran). The same fault was in `loginOf` on `m5b-page`, and it is repaired |
| 7, `EndSession` and the store | The interface `SessionStore`, its Redis version and `CheckSessionStore` go away | Only fields with a tag used them. About 3,100 lines and their tests go (read) |
| 14, `Changed` on one server | The broadcaster sends the hashes of the rows to the other servers | Without this, a second server stays old (ran in the attack). Not built |
| 16 and 17, the SQL package | Later, in its own step | It wakes each page of a table. With 1,000 people with own lists, a click took 107 to 320 ms (ran) |
| 18, `lvt-at` | The app keeps the steps, in hidden fields or in its database | A page is moved and not copied, so Back, a restart and a second server lose it (read) |

**The rule after a break (question 1).** It is for a break of a WebSocket, on the same server, within 3 minutes, and only if an action of the user ran on the page.

1. The owner is equal. Core compares it before it touches the old socket.
2. Core runs `Mount` and `OnConnect` on an empty state with the new request. This is what v0.39.12 does.
3. If the state after this `Mount` is equal to the state after the last `Mount` of the page, the page goes on. Its own topics, streams and works stay.
4. In each other case, the new state is the page, with a new page name. The old page ends.

- because: each doubt gives the behavior of v0.39.12. An extra row, a topic behind a flag, a new key and a lost right all changed the result or needed no second call on the old state
- A state that core cannot compare safely is not equal: a map, a function, a channel, or a pointer that core followed too deep. Core must not read a map that a different goroutine writes
- A larger form of this rule passed the tests of the attack three times (ran). This exact form is open, and also the race detector and the full suite on it
- A new socket waits at most 2 seconds for a method that still runs, for an action and for news. Then the page starts again
- News of the server does not make a page wait. If the memory gets low, the largest page goes first
- `Shutdown`, a restart and a second server start the page again
- alternative: the page goes on without `Mount`, as in Blazor | because: a page then keeps the old person if the server changes the person behind an equal cookie, and an app without a signal shows old data
- alternative: `Mount` on the old state | because: rows came two times, and topics and streams ended (ran)

**Before Phase A goes into a branch:**

- [ ] A sign-out on server B reaches a page that waits on server A, also without a broadcaster and with an equal cookie. One idea: the client forgets the page name of each tab at a sign-out. If no way works, pages wait only in an app with one server or with a broadcaster.
- [ ] A sign-out in one app does not close the pages of a different app in the same process. Today the marks in the store decide this. `sharesLogin` must decide it, and the message to the other servers must name the login.
- [ ] A new attack finds no data of a different person, no lost data and no wrong data. **If it finds one, this rule goes away**, and each page starts again after a break, as today.

**The repairs of the signal** that the first attack asked for: a failed `Mount` tries again with longer pauses (ran). The pause is at least three times the last `Mount`, and only an action that wrote waits (ran). Not built: the signal between servers, a typed `Create` that leaves out empty values, and `Find` with a text filter and a limit.

## State

The owner answered the four questions and approved the plan on 2026-12-27. Next: two agents attack it, and then Phase A. Done (2026-12-27): five trials on copies of core, lvtpb and a small app. No second agent attacked it.

The suite of lvtpb passes on the trial. In the suite of core, 11 tests fail (ran), and [Tests that change](#tests-that-change) has the reason of each. The suites of the client and of lvt did not run.

| Phase | What | Repos | Waits for | Status |
|---|---|---|---|---|
| A | A page goes on after a break | core | Steps 1 to 9 of the M5b store | ☐ |
| B | `Reads` and `Changed` | core | A | ☐ |
| C | The typed layer of lvtpb. A new app gets PocketBase when it needs a database | lvt | B | ☐ |
| D | The SQL package of lvt | lvt | B | ☐ |
| E | A form with steps, without JavaScript | core | A | ☐ |
| F | The tags go away | core, lvt, docs | C, D, E | ☐ |
| G | All suites, the speed, the docs | all | A to F | ☐ |

### What this plan replaces

| Plan | Decision | After M5i |
|---|---|---|
| M5, question 4 | A page starts again after a break | It goes on. The client still sends no click from before the break |
| M5b, 10 | A save writes only the changed stored fields | Not necessary: no field has a tag |
| M5b store, 5, 10, 11, 13, 16, 28 to 30 | One record for several tabs, values of v0.39.12, a visit to a different page | Not necessary: one page id has one writer |
| M5b store, 14 | At most 50 pages for one session | Only the limit in bytes stays (decision 4) |
| M5b store, 1 to 4, 6 to 9, 12, 15, 17 to 27 | Versions, the mark of a sign-out, `EndSession` | They stay. The page is the page id and not the path |
| M5b, 12 to 14 | The page id, files in the turn of the socket, one copy for each tab | They stay |
| M5g | Each viewer runs the same query after a change | lvtpb shares one read (decision 12). Equal parts of pages stay in M5g |
| M5h, 2 and 3 | The socket compares the stored fields, and a tab sync runs `Mount` again | Both parts go. A signal between page load and socket runs `Mount` again |
| M5h, 7 | `Mount` runs as today after a break | The page goes on first, and then `Mount` runs |

Three files of core have 1,208 lines for fields with a tag: `stored_fields.go`, `stored_save.go` and `stored_record.go`. Their tests have 3,146 lines (read). Phase A keeps the versions and the mark of `stored_record.go`.

## Decisions

**A page goes on (Phase A)**

1. Core knows the writer of each field of an open page. It keeps a hash of each field, 8 bytes, and compares after `Mount` and when the writer changes. This costs 3 microseconds for 20 rows, and 135 for 1,000 (ran) | because: "fields that `Mount` never sets" has no safe test. An empty list from the database looks like a field that `Mount` did not set
   - alternative: run `Mount` two times, on an empty and on the old state | because: the result does not tell a start value from a list that loads only if it is empty
2. Before each `Mount` on an open page, core takes back what the last `Mount` changed. All other fields stay | because: one rule then covers each hard case, and all of them ran, for a refresh and for a break. The table in [Contract](#contract) has them
   - alternative: `Mount` gets the old state, as `Remount` does today | because: a field that `Mount` sets only for an admin then stays after the person lost this right (read)
   - This changes `Remount` and a link to the same page too. The changelog says it
3. After a break, the page gets only the fields that its user changed: with an action, or with the `Async` of an action. News starts again | because: nobody knows which news the page missed, so an old list of them has a hole
   - A page with 25 random steps and many breaks showed the same as its twin without a break: 60 runs with 330 breaks, with the race detector (ran)
4. A socket writes these fields one time, when it ends. A click writes nothing. The limit is 64 KB for one page.
   - The next socket reads them and empties the record in one step (ran) | because: without it, a second server gave a page its fields from an earlier break (ran)
   - The number of pages has no limit, only their bytes | because: 1,000 pages of one user broke together, and with the limit of 50 only 50 went on. Without it, all 1,000 went on (ran)
   - If a socket is still open here, core closes it first and waits for its action, at most 2 seconds. This took 4 ms (ran)
   - alternative: write at each click, as M5b does for fields with a tag | because: it costs one call to the store for each click
   - Without a socket, the client gets the page over HTTP. Then core writes at each click (open)
5. The record belongs to one user, session group, page name and set of cookies. Core ignores its own cookies, and those whose name starts with `_` | because: 14 ways to change the person ran, and the page id was the worst case: it stayed in the browser. Each way that changes a cookie or the user gave an empty page
   - In Chrome, a reload and a new tab start again, and Back never shows the fields to the next person (ran)
   - alternative: only the user and the group | because: an app with its own login cookie gives core neither of them
6. The store gets a hash of the page id as the name, and the fields encrypted with a key from the page id | because: today, only a field with a tag goes to Redis. Now each field can, also one with a password. A test looked for the text and the id in Redis, and found neither (ran)
   - A field with `json:"-"` never goes there (ran)
7. The interface `SessionStore` does not change. `EndSession` deletes these records too, and its mark refuses a late one. The trial ran it on the page, in a second tab, and after a break.
   - `IsNewConnect` stays true after a break | because: with a different value, a `Mount` with `if ctx.IsNewConnect()` loads nothing, and the list is empty (ran)
   - `Shutdown` closes the pages, so they go on after a restart if the store is Redis (ran). With the memory store they start again
   - alternative: lvtpb keeps the pages in PocketBase, so that a new app survives its restart (open)

**Data stays fresh (Phase B)**

8. Core gets the functions `Reads` and `Changed` of the [Contract](#contract). Only stores call them.
   - `Reads` comes before the query, so no change between the query and the wait gets lost
   - Core finds the pages with an index over the fields that pages filter by. It never looks at each page. One change among 100,000 filters costs 0.55 microseconds, the same as among 1,000 (ran)
   - alternative: `Subscribe` and `Remount`, which exist | because: a store then uses topics, and the check of the app can refuse them. A row that moves also needs two topics that only the reader knows
9. The signal is the only way. Core has no refresh after each action | because: with 1,000 open pages of one user, a click that opens a row made 1,000 queries with this refresh, and none with the signal (ran). The pages of other users stay old with it (read)
   - alternative: no refresh if only fields changed that `Mount` never sets | because: it lost a change. "Save" closes its dialog and writes to the database (ran)
10. If an action changes data that its own page reads, `Mount` runs before the answer. So the answer has the change, and the action loads nothing (ran).
11. Signals that come together are one refresh. If refreshes follow without a pause, the page waits up to 200 ms between them. A signal from a refresh counts, but at most three in a row.
    - 1,000 writes to a list with 20 open pages made 63 to 79 queries. All pages were right after 62 ms (ran)
    - Five pages whose `Mount` writes what it reads made 20 calls of `Mount`, and then stopped (ran)
    - alternative: a refresh never sends a signal | because: a `Mount` that marks messages as read then leaves the number in a second page old (read)
    - A page that the user does not see waits until it shows. The client tells core (open)
    - A write without the `ctx` of the page has no count. Then only the 200 ms limit a loop, to five calls in a second (open)

**PocketBase (Phase C)**

12. Pages that one change wakes share one read, if they have the same user, query and filter, and if no record changed since the read began.
    - because: 1,000 pages with one list made one read, and all had the new row after 18 ms (ran)
    - A new page always reads by itself. So a changed rule never gives old rows to it
13. `lvt gen store` writes one Go type and one table for each collection. `Is` gives a filter, `To` a new value, and `Up` and `Down` the order.
    - because: `store.Tasks.Titel` does not compile, and the message names the file and the line (ran)
    - `Find`, `Create`, `Update` and `Delete` use the rules and the checks of PocketBase that lvtpb has. "Cannot be blank." arrives at the field `title` (ran)
    - `Update` takes only the fields that change | because: a full record writes old values over the change of a different person
    - alternative: generics without a generator | because: they give a type for the row, but no names for a filter
    - A name that is the same in singular and plural, such as `people`, gets the type `PeopleRecord` | because: the first version did not compile (ran)
14. Under `go run`, a change of a collection in the dashboard writes the types again, beside the migration. At the start, the app compares the types with the collections, and stops if a field is missing or has a different type.
    - The message is: "store/store.go does not know the change of the collection tasks: title is now name. Run lvt gen store." (open)
    - A new field does not stop the app | because: old code can ignore it
15. `lvt new` makes an app without a database. The first command that needs one adds PocketBase: `lvt gen store`, `lvt gen page`, `lvt gen resource` or `lvt gen auth`. The kits with SQL stay for an app with several servers (**owner, question 3**: "pocketbase only if persistence is needed").
    - because: an app that shows a clock or the prices of a different service stores nothing. A database then only adds a file, a login and a dashboard that somebody must protect
    - alternative: PocketBase in each new app, as `lvt new --pocketbase` makes it today | because: the owner refused it
    - A page keeps its fields after a break also without a database (decision 4)
    - Adding PocketBase changes `main.go`, because PocketBase starts the program. If the developer changed `main.go`, the command shows the lines to add and changes nothing (open)
    - PocketBase runs on one server. Its docs for v0.43.3 say that it is "NOT recommended for production critical applications yet" (read, 2026-12-27)
    - Pages keep their code when an app moves, because both stores use the same rule. Queries, rules and users do not move by themselves
    - alternative: SQLite with the SQL kit as the default | because: a new app then has no sign-in, no rules and no dashboard at its first start

**SQL (Phase D)**

16. The package opens a `*sql.DB` that calls `Reads` and `Changed` by itself. Each word of a statement counts as a possible table. A transaction sends its signal after the commit.
    - because: also the SQL that a developer writes by hand then sends the signal. A wrong word only wakes a page that finds no change
    - alternative: only the generated code sends it | because: one own `UPDATE` then leaves pages old, and nobody sees why
    - This wakes each page of the table, and not only those of the row: 1,000 pages made 1,000 queries in 61 ms (ran, with data in memory). The generated queries can name the row and its filter (open)
    - A view, a trigger and a write of a different program send no signal (read). Postgres needs `NOTIFY` for them, and a message for a second server (open)
17. The same app ran in two forms, by hand with `Publish` and with this design, on SQLite. In 22 runs with 12 tabs, 1,320 clicks and 195 breaks, no tab was wrong in either form (ran). The code that differs has 29 lines with the design, and 47 by hand.
    - 20 tabs clicked 800 times at the same moment. Each tab was right 271 ms after the last click (ran)

**A form without JavaScript (Phase E)**

18. After a form that worked, core stores the fields of the user as in decision 4. It puts a new page id into the address of the redirect, as `lvt-at`. The next form goes to this address.
    - because: the developer writes nothing for it. The trial has three steps, a reload, Back, an error of a field and two tabs at the same time (ran)
    - Each step has its own record, so Back and a new answer give the right form. With `persist`, both tabs share one form
    - A sent link gives an empty form to a different browser, and also to the next person with a different login (ran)
    - alternative: the step in the address and the values in hidden fields | because: the developer must write each value again in each step, and the browser can change them
    - Without a login, the next person can open the address from the history of the browser. Core keeps such a record for one hour and not for 24 (open)

**The tags go away (Phase F)**

19. An app with a tag `lvt:"persist"` does not start. The compiler does not check tags, so the start is the first moment. The error names each field and the four new places: `Mount`, the address, the database, or a plain field.
    - because: a tag that does nothing loses data, and nobody sees it
    - alternative: a line in the log | because: nobody reads it
20. lvtpb moves the number of rows shown (`.More`) into the address. "Show more" is a link with the number, and works without JavaScript (open).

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

An existing app takes these steps:

1. It starts with the new version, and the error lists its fields.
2. It removes the tag of the fields in the first two lines.
3. It reads the fields for the address with `ctx.GetString` in `Mount`, and changes the buttons to links.
4. It moves the rest to its database, and opens this database with the package of lvt.
5. It removes the code that loads a list again after a write. This code still works, and only costs one more query.

## Tests that change

| Tests of core that fail on the trial (ran) | Reason |
|---|---|
| `TestNavigateActionReMountsWithNewQueryData`, `TestNavigateAction_BroadcastFromMountOnNavigate…` | `Mount` counts its own calls from its old value. Decision 2 takes this value back. No `Mount` of our apps does it (read) |
| `TestPRGFallback_RelativeSelf_UnderStripPrefix` | The address of the redirect has `lvt-at` (decision 18) |
| `TestPageToken`, `TestPostedFileOnTheNewerSocket`, `TestFormOnANewSocket`, `TestEndSession_FileOnANewSocket` | A second socket with the same page id closes the first. The last three have a form with a file: this is work for Phase A |
| `TestPostedToOwnPageAsLoaded`, `TestStoredFields_Limits`, `TestConnectKind` | They test stored fields and the limit of 50 pages |
| `TestContextOfEachCause` | `Mount` after a signal sees the values that the middleware put into the request. A store needs them to know the user. Today it does not see them |

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `kept_page.go` (new), `connection.go`, `run.go`, `mount.go`, `end_session.go`, `takeover.go` | 1 to 7, 18 |
| core | `reads.go` (new), `run.go`, `context.go`, `internal/session/registry.go` | 8 to 11 |
| core | `state.go`, `stored_fields.go`, `stored_save.go`, `stored_record.go`, `session_stores.go`, `session_redis.go`, `inspect_record.go` | 7, 19 |
| client | `livetemplate-client.ts` | 11 |
| lvt | `commands/new.go`, `commands/new_pocketbase.go`, `commands/gen_store.go` (new) | 15 |
| lvt | `lvtpb/typed.go`, `lvtpb/gen_store.go` (new), `lvtpb/hooks.go`, `lvtpb/register.go`, `lvtpb/pagecmd.go`, `lvtpb/live.go` | 12 to 15, 20 |
| lvt | `pkg/livesql/` (new), the templates of the three kits, `internal/starters/pocketbase/files/` | 14 to 16 |
| docs | `docs/references/session.md`, `controller-pattern.md`, `CHANGELOG.md` of core, the guides and 13 examples of docs | 19 |

## Assumptions to verify before building

- A page that connects over HTTP can use decision 4 with one write for each click (open).
- The cookies of a login do not change during a usual visit. An app that writes its login cookie again at each page load loses the open row after a break (open).
- An older client works with the new core (open). The client of today connects again only after 19 seconds in Chrome (ran). M5d makes this fast.
- A list rule of PocketBase that reads a second collection wakes the page. `EXPLAIN` of the query can name each collection, as lvtpb does for views (open).
- `Reads` works in the page load of M5h, before a socket exists, and a shutdown with 1,000 pages is fast with a real Redis (open).

## Phases

Each phase starts with an Audit, which reads the code again and changes this plan first. The Implementation comes next, and the Acceptance is the list. "Learn" records only surprises.

### Phase A: a page goes on
- Audit: read `takeover.go`. A form with a file waits there on the older socket, and decision 4 closes this socket. One way must cover both. Read each caller of `Mount`.
- Implementation: decisions 1 to 7. The tags still work in this phase.
- [ ] `/simplify` on the diff.
- [ ] `TestGoesOn` (new, from `TestM5iGoesOn`): each line of the table in [Contract](#contract), for a refresh, a link and a break. Also a `Mount` that loads only `if ctx.IsNewConnect()`.
- [ ] `TestGoesOnTwin` (new): 300 seeds with `-race`, also with `Async`, `Stream` and a link.
- [ ] `TestNextPerson` (new): the 14 ways of the trial, and each case of the findings 3, 4 and 5 of the attack on M5b.
- [ ] `TestGoesOnServers` (new): a second server with a real Redis, a restart, and a break that the first server did not see. 1,000 pages of one user that break together all go on.
- [ ] `TestBreakInChrome` (new): a break, a reload, a duplicated tab, Back, and Back after the next person signed in.
- [ ] `BenchmarkTurn` (new): a click on 20 and 1,000 rows is not slower than on the commit before.
- [ ] `TestMemIdle`: the writers of a page with 20 fields need less than 1 KB.
- Learn:

### Phase B: the signal
- Audit: read the queue of `internal/session/registry.go`, and try the page load of M5h with `Reads`.
- Implementation: decisions 8 to 11.
- [ ] `/simplify` on the diff.
- [ ] `TestReads` (new): the second page of a list wakes, and the page of a different list does not. A row that moves wakes both lists.
- [ ] `TestReadsOrder` (new): a change during `Mount`, during an action, and between the page load and the socket. No page stays old.
- [ ] `TestReadsLoop` (new): two pages whose `Mount` writes stop after three waves, and a write without `ctx` runs at most five times in a second.
- [ ] `TestReadsHidden` (new) in Chrome: a hidden tab runs no `Mount`, and is right when it shows.
- [ ] `BenchmarkChanged` (new): the time does not grow from 1,000 to 100,000 filters.
- Learn:

### Phase C: PocketBase
- Audit: read what `lvt new --pocketbase` and the kits write into `main.go`, and try to add PocketBase to a finished app. Decide how a page of lvtpb gets a state of the app. Today each page has `lvtpb.State`, so the trial served its page beside lvtpb. Try the shared read with a list rule that uses the time.
- Implementation: decisions 12 to 15 and 20.
- [ ] `/simplify` on the diff.
- [ ] `TestTyped` (new): create, find, update, delete, a relation, the error of one field, and a write from the dashboard.
- [ ] `TestWrongField` (new): `go vet` refuses a wrong name and a wrong type.
- [ ] `TestStoreIsOld` (new): the app stops with the message of decision 14 after a renamed field, and starts after a new one.
- [ ] `BenchmarkLive_ManyLists` is not slower than on the commit before.
- [ ] `TestNewWithoutDatabase` (new): an app from `lvt new` compiles, and its `go.mod` names no database.
- [ ] `TestAddPocketBase` (new): `lvt gen store` adds PocketBase to this app, and it compiles. With a changed `main.go`, the command changes no file and shows the lines.
- Learn:

### Phase D: SQL
- Audit: list each driver that our apps use, and the interfaces that the package must pass on.
- Implementation: decisions 16 and 17, and the `ctx` in the templates.
- [ ] `/simplify` on the diff.
- [ ] `TestSameApp` (new, from the trial): both forms give the same pages, with SQLite and with Postgres.
- [ ] `TestTransaction` (new): no signal before the commit, and none after a rollback.
- [ ] `grep -rn 'context.Background()' internal/kits` finds no query of a page.
- [ ] The suites of the generated apps pass, and two tabs of one app follow each other without `Publish`.
- Learn:

### Phase E: a form without JavaScript
- Audit: try chi, `http.StripPrefix`, a form with an own `action`, and a form with a file.
- Implementation: decision 18.
- [ ] `/simplify` on the diff.
- [ ] `TestFormSteps` (new, from the trial): three steps, a reload, Back, two tabs, an error, a sent link and the next person.
- [ ] `Mount` and the authenticator never see `lvt-at`, and no log line of core has it.
- [ ] With JavaScript, the same form keeps a clean address.
- Learn:

### Phase F: the tags go away
- Audit: count the fields again with the script, and read each one.
- Implementation: decisions 19 and 20, and the examples.
- [ ] `/simplify` on the diff.
- [ ] `TestTagStopsTheStart` (new): the error has each field of the state and its type.
- [ ] `git grep 'lvt:"persist'` finds only this test and the changelog, in core, lvt and docs.
- [ ] Each example of docs passes its browser tests. The counter uses a database.
- Learn:

### Phase G: the end
- [ ] `/simplify` on the diff.
- [ ] All suites of core, client, lvt and docs pass, with the browser tests. Each changed test has its reason in the changelog.
- [ ] A click, a page load and an idle viewer are not worse than on v0.39.12.
- [ ] `defaults.md` names the test of each line that this plan changes.

## Constraints

- Core has no database, and no name of one. Only `Reads` and `Changed` are new for a store.
- No option, no new attribute, no new method on `Context`.
- M5i comes out together with M5. Nothing is pushed or released.
- A record of a page goes to one socket, one time.

## Known gaps

- Data that an action loads into the state gets no refresh, and it is old after a break too (ran). The tool shows such an action. The way out is the address.
- With two servers, a break that the first server did not see starts the page again (ran). A message between the servers can repair it (open).
- If the cookie stays the same and the server changes the person behind it, the kept fields stay (ran). This occurs only in the tab that already shows them.
- An app that needs its data on several servers, and uses PocketBase, has no way today.
- An action that changes a list which `Mount` loads only if it is empty keeps this list after a refresh (read). Three `Mount` methods of the docs load a list this way.

## Contract

| Field in `Mount` | After a refresh | After a break |
|---|---|---|
| `Mount` always sets it | fresh | fresh |
| `Mount` sets it only sometimes, and now it does not | empty | empty |
| `Mount` sets it only if it is empty: a start value that the user changed | the value of the user | the value of the user |
| `Mount` sets it only if it is empty: a list that nobody changed | fresh | fresh |
| `Mount` makes it smaller, for example the number of the page | what `Mount` makes of the user's value | the same |
| `Mount` and an action set it | what `Mount` sets | what `Mount` sets |
| Only an action sets it, also in place in a map | stays | stays |
| Only news sets it | stays | empty |
| It has `json:"-"` | stays | empty |

```go
// Reads says that the page of ctx shows rows of set. where are pairs of a field and its
// value. A store calls it before its query. In a ctx that is of no page, it does nothing.
func Reads(ctx context.Context, set string, where ...string)

// Changed says that rows of set changed. A store calls it after the commit, with each row as
// it was and as it is. Without rows, it concerns each page that reads set.
func Changed(ctx context.Context, set string, rows ...map[string]string)
```

## Risks to act on

- **High: a person gets the fields of a different person.** Act: `TestNextPerson` in Phase A. If one way fails, Phase A stops.
- **High: a page stays old, and nobody sees it.** Act: `TestReadsOrder` and `TestSameApp`. The tool shows a query without the `ctx` of the page.
- **Medium: PocketBase stops an app in production.** Act: the generator pins its version. The page code of Phase D is the same, and `TestSameApp` proves it for both stores.
