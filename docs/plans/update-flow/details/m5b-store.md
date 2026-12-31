# Plan: M5b, the store and the end of a session

A store gets one record for each page of a session. Core compares versions, so a usual save stays one call. A sign-out leaves a small mark, so an open tab does not bring old fields back. [Known gaps](#known-gaps) has the exceptions.

[M5k](m5k.md) replaces a part of this page: decisions 3 to 8, 17, 21, 22, 31 and 33 now apply only to stored fields. A page has the hash of its session, so core does not ask the store if a page is old. A page of a sign-out stays open as a page of the new session.

The owner approved the interface and `ctx.EndSession()` on 2026-12-26. This page has decision 11 of [m5b.md](m5b.md), and the gaps about stored fields and the sign-out. "Tested" means a trial with real code in a copy. "Modelled" means a program that runs the store calls in many random orders. "Phase C" is the code that this branch had before step 3.

## State

Done: the design, its trials, the corrections after an attack on it, and steps 1 to 5. The page name has the prefix, the store has one record for each page, v0.39.12 works beside it, and a form with a file needs one read. The SQL example of step 9 is done too. Steps 6 and 7 are also done: `ctx.EndSession()`, the message to other servers, and code 4001 in core. Step 8 is done in the client, with its tests in Chrome. Step 9 is done too: the docs and both changelogs. Decisions 31 to 33 are done in core and in the client, with their tests in Chrome. Open: the last box below, which M5b measures again at its end.

## Decisions

### The record and the end of a session

1. A version is a positive `int64`: the time in milliseconds in the upper bits, and 20 random bits. It is always larger than the version that it replaces, also if the clock of the server is late.
   - alternative: the stamps of today | because: they start again each two years
2. Core adds a last key with a fixed size to the JSON of the fields: the time of the last use, and the origin. The origin is the version of the first save of this record.
   - alternative: more parameters of `Set` | because: the owner approved the interface, and v0.39.12 ignores a key that it does not know
   - To keep a record alive, core calls `Set` with an equal old and new version. No other tab gets a conflict from it
3. `EndSession` first writes a mark, then calls `Delete`. The mark is a record in a session of its own: `lvt-end:<hash>`, page `end`. The hash has the first 8 bytes of the SHA-256 of the session name. If a mark is there, `EndSession` replaces it.
   - alternative: `Delete` first | because: a save between the two calls then stores the old fields (modelled)
   - alternative: keep the first mark | because: after a second sign-out on the same day, old tabs then store their fields (modelled)
   - If the name of a session starts with `lvt-`, core puts `lvt-name:` before it | because: a user can have a name such as `lvt-end:<hash>`, and his sign-out then removes the mark of a different user (tested)
   - A store of an app gets `lvt-long:` and a SHA-256 for a session name above 200 bytes.
     - alternative: the name as it is | because: core has no limit for it, and the key of a database has one
4. Core reads the mark only in the cases of the table in [Contract](#contract).
   - alternative: only if the record is gone | because: the next person can already have a new record, and the old tab then writes into it (modelled)
5. If the store lost the data, the tab writes an empty record with a new origin, reads the mark, and then writes all its fields. It also reads the mark and writes all fields over an empty record, and over an older version of its own record.
   - because: a Redis can start from an older file. If the tab then stores only its last change, the changes before it are lost, and v0.39.12 keeps them (modelled)
   - alternative: write the fields at once | because: a sign-out between the calls then leaves them in the store (modelled)
   - alternative: keep the origin, or put only the changed fields into an empty record | because: old fields can then stay, or a field gets lost (both modelled)
   - "All its fields" are those that the tab shows. A field that it only keeps for a different tab does not go into the new record | because: it can be a field of a session that ended (tested)
   - If the store refuses this write, the save starts again, and leaves the `sync` fields that it did not change | because: it otherwise removes the change of a different tab (modelled)
6. A mark counts if it is newer than the origin that the tab knows, minus one minute. A page that found no record, or a value of v0.39.12, has no origin. For it, a mark counts if it is newer than the start of its request.
   - alternative: the last `Get` or save of the tab, minus one minute | because: with clocks that differ by up to three minutes, old fields came back in 7% of the runs. It also refused good clicks after a new sign-in (both modelled)
   - alternative: no minute | because: the clocks of two servers differ. If core refuses a tab by mistake, the tab loads again, and its last change is lost
7. The mark lives as long as a record that nobody uses. This is the time that the app gives to a store of core, 24 hours without a value. A store of an app must keep each record for 24 hours or more.
   - alternative: no end | because: the store then grows with each sign-out
8. A direct `store.Delete` leaves no mark, so open tabs store their fields again, as in v0.39.12. The docs name `ctx.EndSession()` for a sign-out.
   - alternative: core's own `Delete` writes the mark | because: `TestStoredFields_LostSession` needs the behavior of today

### The key of a record

9. The page name has three parts: the name of the template, the prefix that `http.StripPrefix` took off, and the path. Core accepts a name if the template is the same, and if the prefixes are equal or one of the two is empty.
   - because: two handlers with one template name behind `/a/` and `/b/` read each other's fields today. With the change, neither the address nor the page name of the other handler opens them (both tested)
   - alternative: accept only an equal prefix | because: a page behind `/app/` with its WebSocket at the fixed address `/ws` then loses its stored fields. This works in Phase D (tested)
   - alternative: the prefix directly after the name of the template | because: the template `app` behind `/x/y` and the template `app/x` behind `/y` then share their fields (tested)
   - alternative: `r.Pattern` | because: a page and its fixed address `/ws` have different patterns
   - The name has only hashes of the three parts | because: an address can have a secret in it
   - An asset of the page, such as `/favicon.ico`, has no name and makes no record. If the browser asks for HTML, `/files/a.txt` is a page like any other
10. A request without a page name comes from an old client, or from a form without JavaScript. It uses the record of its own path. If there is none, core takes the page that this session opened last. Core has this name in memory, and the hourly cleanup of core removes it with the session. After a restart, its Redis store finds the page that was saved last with one more call, and a store of an app starts fresh.
    - alternative: a record that names the last page | because: a load of a different page then needs one more write
    - A record says if a page load made it. Core uses this for a request without a name: a record that no page load made is not a page

### Redis

11. A session stays one hash with the key of today. `_meta` and `state` have the main page, which v0.39.12 reads. This is the page that was saved last. Each other page has a field for its version and one for its data.
    - alternative: one key for each page | because: v0.39.12 then reads nothing after a step back
12. One Lua script compares and writes. If the data has more than 2 KB, it goes beside the script in the same transaction, as in Phase C. The usual way stands first in the script: one compare with the start of `_meta`, which has the version and the page.
    - because: a save on one page then needs the same time as in v0.39.12. A script that compared more needed 5 to 10 µs more (tested)
    - alternative: `WATCH` | because: these are more calls. Core uses it only if Redis refuses scripts
    - If `state` has more than 64 KB, the script does not move it. This page then stays the main page, and the new page goes into its own fields. The limits also count there
    - These rules of Phase C stay, with their tests:
      - If the answer gets lost, the script runs again, finds its own version, and gives success
      - After an error that ends by itself, such as `BUSY` or `LOADING`, the script runs again
      - If Redis refuses a command, core uses only the commands of v0.39.12 for a minute. Two servers can then lose a change
13. `Get` gives a value of v0.39.12 to each page that asks. Its version is the first 40 bits of its SHA-1. The first page that saves takes it, as in Phase C.
    - alternative: keep it for all pages | because: each new page then starts with old fields
    - alternative: more bits of the SHA-1 | because: the version, and so the origin, can then be in the future. No mark is newer than it, and old fields come back after each sign-out (modelled)
    - A key in the oldest form of core is a plain string. It counts as no record, and a save replaces it | because: each page of this session otherwise fails until the key ends (tested)

### Limits

14. The browser chooses the path and the page name, so it can make many records. The two stores of core keep 50 pages for each session, and 1 MiB for all but the main page. The page that nobody saved for the longest time goes first, and an open tab of it writes it again.
    - alternative: 64 KB as in Phase C | because: a save no longer reads the other pages, and 64 KB is only eight pages of 8 KB
15. A store of an app does this in a cleanup each hour. It removes records that nobody used for 24 hours, and all but the 50 newest of each session.
    - Until then, each request with a new path or page name can add a record. In v0.39.12, a browser without a cookie can do the same: 1,000 requests made 1,000 values (tested). So a public app limits its requests, as today
    - alternative: core counts the pages | because: this needs one more call for each new page

### Many users of one session

16. The queue of Phase C for the saves of a session (decision 10 of [m5b.md](m5b.md#decisions)) stays, for all stores. One save uses the store, and takes the changes of all saves on the same page that wait.
    - alternative: each save alone | because: with a store of 20 ms, 100 users who click at once then need 10,000 calls and 4 seconds. The queue needs 4 calls and 80 ms (tested)
    - Each handler also remembers the last record of a page that several tabs save, up to 4 MB for all pages. So two tabs that click in turns need one call for each click, as in v0.39.12 | because: without it, each click needs three calls (tested)
    - The store still compares the version. If the record in this memory is old, the save only needs the two calls more

### `ctx.EndSession()`


17. The method writes the mark and deletes the records before it returns. It returns an error if one of them fails. If the action fails after it, the session is still over.
    - The error has a text for the user, "The session did not end. Please try again.", and the log has the cause | because: the page shows the text of an error, and the one of a database can have an address
    - alternative: wait until the action ends | because: the action then cannot say that the sign-out failed
    - The two calls go on if the browser leaves, for at most 5 seconds | because: with the context of the request, the mark is there and the records stay (tested)
18. The page of the action shows the state that the method returned. Core stores only the fields that the method changed. It stops each `Async` and stream that this page started before.
    - alternative: store the whole state | because: `return state, ctx.EndSession()` then stores the old fields again. So a stored field that the method did not change is gone at the next load, and the docs say it
    - It works without the results: an `Async` that already waits in the queue of the page is dropped, and `.lvt.Pending` is false in the answer
    - The page then counts as one that found no record, and it stores only what changes after the end | because: core otherwise refuses its next click (modelled)
    - `return AccountState{}, ctx.EndSession()` stores the empty values, as `Delete` does today. The docs return the start values of the app
    - After an error, no tab closes, and the page shows the error. Its next save works if the records are still there
19. The other tabs close after the answer of the action and its `Publish` went out, also if the action failed or had a panic. The message to the other servers goes out at the same moment, and an error of it is only in the log.
    - "The other tabs" are all but the one whose WebSocket ran the action. For an action over HTTP, core cannot tell its own tab from the others: a form without JavaScript names no page. So this tab closes too. The browser is on its way to the answer, and the client must not stop that | because: a new load in this second takes the user back to the old page
    - alternative: close at once, here or on the other servers | because: the answer has the new cookie of `SignOut`. A tab that loads before it is still signed in. `SignOut` can come before or after `EndSession`
20. Core closes with a new code, 4001. The new client then waits one second and loads its address again with GET. In an embed, it empties the app and connects again. An embed is a client with `updateDocumentTitle: false`, which the docs already ask for there. If the browser is on its way to a different page, the client does not load.
    - Core also closes a tab with this code if the store refuses its save because of a mark. Its answer goes out first, also the answer to a form with a file, which goes over HTTP
    - alternative: code 4000 of `Close` | because: apps use it for other things
    - Clients up to 0.39.8 connect again after up to 20 seconds, or at the next click. They show the fresh state, but a field with the cursor can keep its text
    - Over HTTP, core sends the answer of the action, also if it refuses the save
21. The call reaches each handler that has an open tab of this session and finds the mark in its own store. This is the same rule for this process and for a message from a different server.
    - alternative: compare the stores with `==` | because: two handlers can have two `RedisSessionStore` values for one Redis. And a message says nothing about the store: two apps can share a Redis for messages, and both have a user `alice`
    - Handlers with different stores share no mark. There, the call ends the session in each store of a handler with the same login. If one store fails, it returns the error. The message to the other servers has all these marks
      - because: a sign-out in the handler `/account` otherwise leaves the fields of the handler `/` (tested)
      - The same login is: core's anonymous cookie, a `CookieAuthenticator` with an equal cookie name, one or equal `Authenticator` values, or two values of one type that core cannot compare. For two types, the session must have a page in the other handler
      - alternative: only for the default stores | because: with one store of the app and one default store, the call returned no error, and the other tab still showed the private field (an attack on 2026-12-27)
      - alternative: all handlers with the default store | because: two different apps in one process can both have a user `alice`
      - alternative: one default store for the process | because: the tests of an app then see each other's fields
    - Two handlers of one process can have a broadcaster each. So the message has the name of the process that sent it, and this process ignores it | because: it otherwise closes the page of the action (tested)
    - If the store gives no answer for the mark, the tab closes | because: a new load costs less than old private data on the screen
    - The list of handlers uses weak pointers. Core also removes what each of them has in memory for this session: what it knows of the records, messages that wait, and what a form with a file changed. The last page over HTTP stays, because the next answer only has the changes to it, and a new load drops it
    - v0.39.12 ignores the message (tested with real processes). Without a broadcaster, a tab there stays open until its next save. The mark refuses this save if the tab knew a record
22. In `Mount` and `OnConnect`, the method does the same as in an action, one time for each visit. A visit is a page load or a link. If the last `Mount` of a page ended the session, a call in its next `Mount` does nothing, until a new visit.
    - alternative: remove the fields and close no tab, as until 2026-12-30 | because: a slow action from before the sign-out page then sent its data to the next person with `TriggerAction` (ran, second attack)
    - alternative: end the session at each `Mount` | because: a sign-out page that stays open then signs out the next person at each `Changed` and each new WebSocket. It also stops its own slow work
    - A page whose `Mount` ended the session has the mark `~end` in its page name. The client gives it back, also to a different server. So core knows it when the page connects, also if only the first `Mount` calls the method
    - The other tabs close with 4001 and load again. A page with the mark also closes with 4001, but empties itself and only connects again | because: two sign-out pages otherwise load each other again without end (ran, on one server and on two)
      - alternative: leave it open | because: its WebSocket has the old cookies, and somebody can have used the page since then
    - A WebSocket without a page name, for example of client 0.39.8, only connects again, because it does not know the code 4001. In its `Mount` at connect, the method removes only the fields | because: core cannot tell if its page load ended the session already
    - A request for a file such as `/favicon.ico` ends nothing | because: the browser makes it by itself after a load, so the page could load again without end
    - A flash from the request stays in `Mount` | because: it is for this page, for example "You are signed out"
    - With a user ID, a late `Publish` to `SelfTopic` still reaches the other devices of the user, as after an action
23. After the action ended, for example in a goroutine, the method returns an error. It also does this in `OnUpload` and in the guard of an upload, because the action comes after them and has no answer yet. In a unit test without a handler, it returns nil.
31. The page name has a stamp: a hash of the session in which the page began, and the time. If this session ended later, core refuses the page. A WebSocket closes with 4001. A request over HTTP gets 410 with the header `X-Lvt-Ended`, before core reads its body. Core does this also with the login of the next person.
    - because: a tab can sleep or have no network during the sign-out. Without this rule, it connects as the next person, shows the typed text of the first one, and saves it (ran in Chrome, with this core and with v0.39.12)
    - alternative: a sign in the first message, after which the client drops the text and does not load
      - because: that page still has old elements, so each kind of kept value needs a rule of its own. With a refusal, the client empties the whole page
    - The client can still send the text one time: over HTTP, while the WebSocket is down. Core refuses it unread
      - alternative: ask core first | because: each click without a WebSocket then needs one more request
    - alternative: compare only the login | because: the same person can sign in again, and an app can have no login
    - The client empties the page, forgets the saves that wait, the chosen files and the `data-lvt-redact` values, and loads after one second. A page with `~end`, an embed, and a page that never had a connection connect again as a new page | because: they cannot load, or could load without end
    - The page that calls `EndSession` gets a new stamp with its answer. The client then drops the typed text and the files, and keeps the page. Core drops the uploads that are not complete
    - If the stored fields of a page are older than the page, they prove that there is no mark, because `EndSession` removes them. Then core reads no mark. A click over a WebSocket never reads one
    - A new WebSocket subscribes while core reads the store. The message for the other servers goes out at least 20 ms after the mark. So if the subscription took less than 20 ms, no sign-out can get lost between the two. If it took more, core reads the mark again
      - alternative: read the mark after the subscription | because: a new WebSocket with Redis then needs 13% to 22% more time (measured)
    - Over HTTP, a page asks one time if its stored fields are younger than the page. The answer then has the page name with a later time in the header `X-Lvt-Page`
    - An app without stored fields has no such proof, so core reads the mark at each click over HTTP. See [Speed](#speed)
    - The client does not wait for an answer before its first message. So this message can have the text, and core refuses it unread | because: a wait costs each first click one round trip
    - If the store gives no answer in one second, the page counts as young | because: a short fault otherwise takes the typed text from all users
32. A `data-lvt-redact` value is in the `sessionStorage` of the tab, and no longer in `localStorage`. The client keeps the stamp of the first page that stored a value. The next page of the tab sends it with its `HEAD` request, and forgets the values if that session ended.
    - because: the next person otherwise sees the value in each tab, also in a new one (ran in Chrome)
    - alternative: a key for each session in `localStorage` | because: each tab of the browser can then still read the value, and nothing removes it
    - The user loses the value when the tab closes, and does not have it in a second tab
33. The end of a direct upload over HTTP counts only if core gave the address after the last end of the session.
    - alternative: none considered

### Other users of the store

24. Each address of a direct upload is a session of its own, as today. The list of addresses uses versions.
    - alternative: a read and a write under a lock, as today | because: two servers can then lose an entry
25. The health checker writes, reads and deletes a record in a session with a random name.
    - alternative: the fixed name of today | because: two servers then refuse each other's `Set`
    - alternative: a `Set` that the store must refuse | because: it passes on a full disk (tested). The check of v0.39.12 writes, so it finds this
26. An app changes stored fields in `Mount` or in an action, and not with `Set`. Code with `Get`, `Set` or `List` does not compile any more. A line with `store.Delete(ctx, id)` still compiles and works as today, so the release notes name it.
    - alternative: a helper for `Set` | because: no doc of v0.39.12 names this use
27. If `Get` returns an error, a page starts with its start values and the log says it, as in v0.39.12. A save then removes nothing, because it first tries to insert.
    - alternative: status 500 | because: a short error of the store then stops all pages, and today they still open

### A form with a file

28. Without a WebSocket, core reads the store again only in two cases: the body needed more than 100 ms, or this server saved a field of the same session in the meantime.
    - because: such a form needs one read more than in v0.39.12 today. With the change it needs none (tested)
    - alternative: only the time | because: `TestClickDuringUpload` then fails (tested)
    - A save of a different server in these 100 ms does not get lost, because the store compares the version. Only the action does not see it
    - Core counts the saves in 4,096 fixed counters, and picks one by a hash of the session (tested)
      - alternative: one counter for each session | because: nothing removes it, so the memory grows with each visitor
      - alternative: one counter for all sessions | because: on a busy server, the saves of other users then bring the read back

### A sign-out that only clears the state

29. If a method makes all stored fields of its page empty, the save writes all of them, also those that did not change in this tab. Empty means no value, or the start value of the field.
    - because: an app can sign out without a call of `Delete`. A private field that only a different tab changed then stays for the next person (tested)
    - Its price: a click that empties the last stored field also removes a newer value of a different tab. Each save in v0.39.12 did this
    - If no stored field changed, core looks at the whole state. Only a method that made all of it empty counts
    - alternative: write all fields only if the whole state is empty | because: a sign-out that keeps one field without a tag, such as a message, then leaves the private field

### A visit to a different page

30. The stored fields survive a reload, and not a visit to a different page, as our docs of v0.39.12 promise. A page load starts fresh if the browser loaded a different page in the meantime, and no open tab with the same login shows the page.
    - because: an attack (2026-12-27) found an old draft that went over the text of a colleague, an order page that stayed on "thank you", and private fields after a sign-out in a plain handler
    - The store has one more record for each session: the page that was loaded last, and the open tabs of each page on each server. In memory it stands in the session. For other stores it is in `lvt-open:<session>`
    - A page load reads it beside the stored fields, and writes it only if the page is a different one. A click never uses it. With Redis, a WebSocket that opens or closes writes it later, and nobody waits
    - A tab counts after a break of its network for 30 seconds, or until this browser loads a different page. A tab that the user closed does not count: the browser sends the code 1001 then
        - because: without a network, a user can leave a page, and no message tells it. In Chrome with random breaks, an old field came back in 33 of 72 runs. With this rule, in 0 of 52
        - A tab that connects again takes the place of its old connection, also on a different server. The server can see that break much later. The released client does not name its page, so there the old connection counts until the server sees the break
    - A tab counts only for a page load that has all its cookies | because: the next person can sign in while a tab of the last one is open
    - A server that crashed leaves its tabs there. They count for 3 hours, and each server writes its open tabs again each hour
    - A form without JavaScript counts as a load of its page, because the browser loads it after the answer
    - alternative: only the memory of each server, as in v0.39.12 | because: with two servers, about half of the visits then find old fields, and an open tab on the other server loses its own
    - alternative: a warning in the docs | because: the owner decided on 2026-12-27 that the default must be right

## Speed

No usual way needs more calls to the store than in v0.39.12. A test counted the calls of v0.39.12, and `TestStoredFields_Calls` counts the new ones for Redis and for a store of an app. The memory store gets the same calls.

| Way | v0.39.12 | New |
|---|---|---|
| Action on a WebSocket that changes a field | 1 | 1 |
| Form or JSON post, also with a small file | 2 | 2 |
| First load of a page | 2 | 4, two at a time (decision 30) |
| Load again | 2 | 2 at the same time, and one more if the last use is more than 30 seconds ago |
| Connect | 2 | 1, and 2 in the background if several servers can use the store |
| Two tabs of one server change one page in turns | 1 | 1, and 3 for the first change of the second tab |
| Two servers change one page at the same moment | 1, and one change is lost | 3 |
| First save after the store lost the data | 1 | 5 |
| 100 users of one page and session at the same moment | 100, and 99 changes are lost | 4 |
| `EndSession` | not there | 2, or 4 if a mark is there |

One call to a real Redis on the same computer, medians of 6 runs in microseconds. "New" is the script of the trial. Single runs of one version differ by up to a factor of two, so only a clear difference counts.

| Call | v0.39.12 | New |
|---|---|---|
| Save, 100 bytes and 8 KB | 158, 191 | 150, 195 |
| The same, two pages in turns | 155, 181 | 181, 248 |
| Load, 100 bytes and 8 KB | 147, 192 | 129, 169 |

The whole way of a request, with a browser connection and a real Redis on the same computer. Medians of 8 runs in microseconds, with stored fields of 50 bytes and 8 KB:

| Way | v0.39.12 | Phase C | New |
|---|---|---|---|
| Click on a WebSocket | 424, 545 | 415, 499 | 426, 527 |
| Clicks on two pages in turns | 442, 554 | 449, 566 | 445, 596 |
| Form with POST and its redirect | 1,617, 2,094 | 1,437, 1,863 | 1,493, 1,973 |
| First load of a page | 1,245, 1,390 | 1,015, 1,159 | 1,021, 1,138 |
| Load again | 877, 1,082 | 585, 761 | 611, 861 |

Phase C is up to 13% faster in this test with one client. Code that is the same in both versions is also slower there, by the same factor. Phase C had a second task beside each load, and this probably keeps the processor awake. Two more tests of "load again" with 8 KB fit this:

| Test | v0.39.12 | Phase C | New |
|---|---|---|---|
| One client, and the processor always has work | 1,063 | 732 | 727 |
| 8 clients at the same time | 1,737 | 1,059 | 1,096 |
| The same, loads in a second | 4,360 | 6,670 | 6,540 |

`ctx.EndSession()` came after these numbers. A click then costs 0.2 microseconds more in core, 19.0 in place of 18.8. In the test above with Redis, no difference is left. Medians of 14 runs before and after it: 421 and 419 for a click with 50 bytes, 510 and 505 with 8 KB.

Decision 31 came later. The table has medians of 15 turns with a real connection and a Redis in the same process, in microseconds. "Again" is the code before it, as a control:

| Way | Before | After | Again |
|---|---|---|---|
| Stored fields: click on a WebSocket | 204 | 211 | 207 |
| Stored fields: click over HTTP | 159 | 166 | 162 |
| Stored fields: new WebSocket | 394 | 366 | 401 |
| No stored fields: click on a WebSocket | 36 | 36 | 36 |
| No stored fields: first click over HTTP | 109 | 153 | 107 |
| No stored fields: click over HTTP | 87 | 137 | 88 |
| No stored fields: new WebSocket | 282 | 307 | 285 |

An app with Redis and without stored fields is slower in two ways, because of one more call to Redis. A click over HTTP waits for this call. A new WebSocket makes it beside the subscription, so it does not wait longer for the network. With the memory store and stored fields, two runs show a page load 0% to 11% slower and a new WebSocket 2% to 10% slower. The two controls of the same code differ there by up to 7%.

A store of an app that needs 10 ms for each call, median time of a click in milliseconds:

| Tabs | v0.39.12 | New |
|---|---|---|
| 1 tab, or 20 tabs on different pages | 10.3, 10.7 | 10.3, 10.5 |
| 2 tabs of one page in turns | 10.3 | 10.3 |
| 3 or 20 tabs of one page that all click without a pause | 10.3, 10.8, and changes are lost | 20.6, 20.9 |

In the last line, a click also waits for the save before it. This is accepted, because v0.39.12 is faster there only by the loss of changes: after the run with 20 tabs, 5 of 6 fields were gone.

Two pages that save in turns are slower, because each save then moves the main page to its own fields. This is accepted. v0.39.12 is faster there only because it drops the fields of the other page.

## Files

- `session_stores.go`, `session_redis.go`: the interface and both stores
- `stored_record.go`: the version, the origin and the mark
- `stored_fields.go`, `stored_save.go`: what a tab knows, and what a refused save does
- `check_store.go`: `CheckSessionStore`
- `e2e/store/`, `.github/workflows/store-e2e.yml`: the tests with v0.39.12 and with databases
- `end_session.go`: the method, the list of handlers, the message
- `page_id.go`, `stored_fields.go`: decision 9
- `mount.go`, `run.go`, `context.go`: the end of an action, the close code, and decision 28
- `direct_uploads.go`, `health.go`: decisions 24 and 25
- Client, `livetemplate-client.ts`: code 4001
- `docs/references/session.md`, `CHANGELOG.md`

## Steps

Each step is one commit with its tests.

1. The page name has the prefix. Two tests of `page_id_test.go` compute the name and change with it. The tab sync has no request, so there core takes the name without a look at the prefix.
2. `stored_record.go` with the test of all orders, and `CheckSessionStore`.
3. The new interface, both stores, their limits, and all users of the store. Steps 2 and 3 are one commit, because the old interface cannot stay beside the new one.
4. The tests with v0.39.12 in a real Redis. They are in a module of their own, `e2e/store`, because one program cannot have two versions of core.
5. Decision 28.
6. `EndSession` on one server, with several handlers.
7. The message to other servers, and code 4001 in core. Steps 6 and 7 are one commit, because the close of a tab needs its code.
8. The client loads again at code 4001.
9. Docs, the SQL example with its cleanup, and the changelog. The release notes start with the sign-out.

## Acceptance criteria

These tests are new, except those marked "today".

- [x] `TestPageName_StripPrefix`: two handlers with one template name and one store never show each other's fields, by address, page name or `Referer`
- [x] `TestPageName_FixedAddressOutside`: two pages behind `/app/` with their WebSockets at `/ws` keep their fields, also on a second server
- [x] `TestEndMark_SameUserSignsInAgain`: after a sign-out and a new sign-in, a page load, a post and a WebSocket save their fields
- [x] `TestEndMark_AllOrders`: all orders of two old tabs, a sign-out, a loss and a new person leave no old field. It fails for each tested alternative of decisions 3 to 6
- [x] `TestEndMark_Clocks`: the model with clocks that differ by 30 seconds, a second sign-out, a tab sync, and a store that goes back. No old field comes back. The only losses are those in Known gaps
- [x] `TestEndMark_ValueOfV03912`: a page takes over a value of v0.39.12, then a sign-out, then a click in an old tab. No old field is in the store
- [x] `TestSave_ManyUsersOfOneGroup` (today) passes with all stores: 100 saves need at most 4 calls
- [x] `TestSave_ManyNewTabs`: 10 tabs that open a new page at the same moment save without an error, with at most 7 calls
- [x] `TestSave_StoreThatHidesARecord`: a save ends after 5 tries that find the same version, and the log says what is wrong with the store
- [x] `TestStoredFields_LostSession`, `_OtherAddress`, `_TabsAfterRestart`, `_TwoHandlers` (today) pass. Since decision 30, they read a page as the client does, with its name
- [x] `TestStoredFields_Calls`: the numbers of the table above, for Redis and a store of an app
- [x] `TestRedisStore_StepBack`: v0.39.12 reads the page that was saved last. The new version reads what v0.39.12 wrote, also between a `Get` and a `Set`. If a page above 64 KB is there, v0.39.12 reads this one
- [x] `TestRedisStore_Random`: the script and a map give the same answers, also with random writes of v0.39.12 between them. `TestRedisStore_OldestForm` has a key that is a plain string. `TestRedisStore_NoScripts` and `_ClusterAndRing` pass as in Phase C
- [x] `TestRedisStore_LostAnswer`, `_ErrorsThatPass` and `_RefusedCommands` do the same as the tests of Phase C with these names
- [x] `TestStoredFields_Asset` (today): a file makes no record and has no page name. A page at `/files/a.txt` has its own fields
- [x] `TestStoredFields_Limits`: 500 pages leave 50, and pages of 60 KB leave 1 MiB, also with a `state` above 64 KB
- [x] `TestEndSession_RealServers` (`e2e/store`): two processes with this core and one with v0.39.12 have one real Redis. A sign-out closes the tabs on the other server, and the tab of v0.39.12 stays open and works
- [x] `TestReleased_Update`, `_StepBack` and `_SideBySide` (`e2e/store`): a program with the real v0.39.12 and this core use one real Redis. Both read what the other one wrote, also in a random order
- [x] `TestCheckSessionStore`: the stores of core pass, and each wrong store of the test fails, except the three that [Contract](#contract) names
- [x] `TestSQLExample`: the code in the docs and its cleanup pass on SQLite and PostgreSQL
- [x] `TestEndSession`: HTTP and WebSocket, with `Publish`, `Async`, an error and a panic, before and after `SignOut`
- [x] `TestEndSession_OtherApp`: two default stores with different logins and one user name do not reach each other. The same applies to two apps with one Redis for messages and two stores
- [x] `TestEndSession_NextClick`: after the end, the next click on the same page is stored, without an old field
- [x] `TestEndSession_StoresThatDiffer`: two handlers with one login and two stores. After the call, no stored field of the login is left, and the other tab loads again. If the second store fails, the user sees the error. `_StoresThatDifferOnTwoServers`: the same with two servers that have both handlers
- [x] `TestEndSession_BrowserLeaves`: the records are gone, also if the browser leaves during the call
- [x] `TestEndSession_OtherHandler`, `_OtherServer`, `_WithoutBroadcaster`, `_SaveOnItsWay`, `_Mount`, `_LateCall`
- [x] `TestEndSession_MountHasNoLoop` (new): three sign-out pages and three usual pages are open, on one server and on two. After a few loads, all stay. It has four ways to call the method, and three kinds of client
- [x] `TestEndSession_MountStopsLateNews` (new): nothing of a slow action from before the sign-out page reaches the next person, on one server and on two
- [x] `TestEndSession_MountOneTimeForEachVisit`, `_MountOfARefresh`, `_MountOfANewSocket`, `_MountOfAnAsset` and `_MountKeepsItsFlash` (new). 15 rules of decision 22 were undone one at a time, and for each one a test failed
- [x] `TestTwoPeople` has three columns for a sign-out page: alone, during a slow action, and with a second tab. Only the row with the headers of the page stays open there, as after an action, because core sets no `Cache-Control` for a page
- [x] `TestEndSession_MountInChrome` (new, in `e2e/inspect`): the tab of the user loads again, and two sign-out pages stay
- [x] `TestEndSession_CookieLogin`: the example of the docs with two devices. The other device stays signed in and starts fresh. If the store gives no answer, the login cookie goes all the same
- [x] `TestStoredFields_WarnsOfEqualNames`: the log has a warning at the start if two handlers with one store have a field with an equal name
- [x] `TestEndSession_AnswerFirst`, `_StoreFails`, `_StopsWork`, `_ResultWaits`, `_WaitingMessage`, `_RememberedRecord`, `_NoAnswerForMark`, `_InOnUpload`, `_MessageComesBack`, `_ReservedName`
- [x] `TestEndSession_Browser` (chromedp): the second tab loads again and shows no old text. A page from a form post does not send it again. An embed connects again
- [x] `TestEndSession_OldClient` (chromedp, client 0.39.8): the second tab shows the fresh state after at most 20 seconds, or at its next click
- [x] `TestFileFormCalls`: a form with a small file needs one read and one write, also while other sessions save. `TestClickDuringUpload` (today) passes
- [x] `TestOpenedPages`: after a visit to a different page, a page starts fresh, but not while a tab shows it. With each store and with two servers. `_Crash` and `_Refresh` have a server that is gone, and the hourly cleanup
- [x] `TestDirectUploadsOnTwoServersAtTheSameMoment` (today) and `TestHealth_TwoServers` pass
- [x] `BenchmarkSessionStore` runs. A save on one page and a load are not slower than in v0.39.12, see [Speed](#speed)
- [x] `TestEndSession_OldPage`, `_WhileASocketOpens`, `_NoAnswerForAPage`, `_OwnPageIsNotOld`, `_AsksOneTimeForAPage`, `_BodyOnItsWay`, `_UploadsOfTheOwnPage` and `_AddressOfBefore` (new): decisions 31 and 33, on one server and on two. Each rule was undone one at a time, and for each one a test failed
- [x] `TestTwoPeople` has three more rows: a tab that slept, a body on its way, and the address of an upload
- [x] `TestEndSession_TabThatSlept` (new, in `e2e/inspect`): offline and frozen, as a page and as an embed. The control without a sign-out shows the text, so the test can see a leak
- [x] `TestEndSession_RedactedValue` (new, in `e2e/inspect`): decision 32
- [ ] No other way is slower than in Phase C. Measured: up to 6% slower, and "load again" with 8 KB up to 13%, see [Speed](#speed)

## What must not break

- An app that uses a store of core and does not call it compiles without a change
- Stored fields in Redis are there after the update, and v0.39.12 works after a step back
- While the store keeps its data, two tabs or two servers lose no change. An error of `Get` removes nothing
- An open tab of client 0.39.8, `Close`, `SignOut` and code 4000 work as today
- What `IsReconnect` means, and what a page gets from its own `Publish`, do not change

## Known gaps

- If a server crashes while a tab is open, this page keeps its stored fields for up to 3 hours, also after a visit to a different page (decision 30).
- If an app gives a cookie a new value while a tab is open, this tab does not count as open for decision 30. A second page of its path then starts fresh, as in v0.39.12.
- A tab without a WebSocket never counts as open for decision 30. So a visit to a different page in a second tab removes its fields at its next load, as in v0.39.12.
- During a deploy, a save of v0.39.12 removes the records of the other pages, and open tabs write theirs again. v0.39.12 also ignores the mark, so its tabs can bring fields back after a sign-out.
- After the update, only the first page that saves keeps the old value from Redis, as in Phase C. In v0.39.12, a visit to a different page removed the value, so it has the fields of one page only.
- If a page loads before the browser has the answer of the sign-out, its `Mount` still sees the old login. Core can then store what this `Mount` or a post set, as today.
- Without a broadcaster, a tab that never had a record can store its next click after a sign-out on a different server. It has only the fields that this click changed.
- Without a broadcaster, a tab with no save for the time of decision 7 can write its fields again after a sign-out. The same applies if Redis removes the mark because its memory is full.
- If the clocks of two servers differ, a page that opened shortly before a sign-out can count as young. It then keeps its typed text. A page that opened shortly after it can load one time more.
- A tab that sleeps longer than the mark lives keeps its typed text (decision 7). The same applies if the store gives no answer in the moment when it wakes.
- A page whose name a middleware refuses, and a form that the browser sends without the client, have no stamp. Core cannot refuse them.
- On the page that calls `EndSession`, the text in a `contenteditable` element stays.
- After a sign-out without `EndSession`, a tab that slept still shows its typed text to the next person, and can save it. The docs say it.
- If the clocks of two servers differ by more than one minute, old fields of a young record can come back after a sign-out. The docs ask for a time service on each server.
- After a sign-in within one minute after a sign-out, a page whose record goes away loses one click, because the mark still counts.
- After a loss of data, the first tab that saves decides. A field that only a different open tab knows goes back to an older value, until this tab changes it. In v0.39.12, the last tab decides.
- If a store goes back to an older copy, and the clocks of two servers differ, a change of one tab can get lost. With 30 seconds, this was 4% of such cases (modelled).
- With a store of an app, a direct `store.Delete` does not find a session whose name has more than 200 bytes or begins with `lvt-`, because core gives it a different name. `ctx.EndSession()` finds it.
- If a sign-out without `Delete` keeps a stored field, such as a theme, the fields that only a different tab changed stay (decision 29).
- If an app only clears its own fields at a sign-out and does not call `ctx.EndSession()`, the fields of the other pages stay. Nothing warns the app, so the release notes start with this.
- A sign-out that only deletes the cookie of the app stays unsafe by default. The next person at the same browser can then see data of the last one. The lead decided it and told the owner (2026-12-30). A trial closed 200 of the 375 cells of `internal/twopeople` that failed. But it lost the session at each change of a different cookie, so it is not built. The docs say to call `ctx.EndSession()`.
- If a page with the mark `~end` signs a user in without a new page load, and the login ends while its WebSocket is broken, the next `Mount` ends nothing. The next page load does. The docs say it.
- If a page loads something without a known file ending from a handler whose `Mount` ends the session, such as `/avatar/7`, it can load again without end. The app must not end the session for such an address.
- After `ctx.EndSession()`, a page without a WebSocket shows its old text until its next click or load. The docs say it.
- If a call of a store hangs for more than 5 seconds and then answers, its save still runs. If the user changed the same field again in the meantime, the old value goes over the new one. Dropping the late save is worse, because a single click then never reaches the store.
- If a page and its WebSocket have two different prefixes, core does not accept the page name there. Decision 10 then finds the page.
- If two tabs change `lvt:"persist"` fields, the save that comes last replaces the ones of the other tab, as in v0.39.12. For a `lvt:"persist,sync"` field, two clicks at the same moment in two tabs can also lose one change. The owner decided on 2026-12-27 to build nothing more here, because a new plan for stored data is on its way.
- If a tab calls `ctx.EndSession()` and its next click saves a field, the save leaves the fields that did not change since before the call. A field that a different tab stored in the meantime then stays beside the new one. A random test found it with 1 of 40 seeds.
- Until v0.39.12, two handlers with one store shared the fields with equal names, for example the steps of a wizard. Core cannot know if this was a wish: two copies of one page behind `http.StripPrefix` did it by mistake. So they do not share, and the log says it at the start.
- If a proxy changes the path, or two handlers share a store without `StripPrefix`, they need different template names. The docs say it.
- One handler behind two prefixes, such as `/en` and `/de`, has separate fields for each. The release notes say it.

## Risks to act on

- An app can get the new core with an old client. Release the client first, because it also works with the old core.

## Contract

The interface, and the test function for the store of an app:

```go
type SessionStore interface {
	// Get returns the record of a page. Version 0 says that there is none.
	Get(ctx context.Context, session, page string) (data []byte, version int64, err error)

	// Set writes the record only if the store still has the version old.
	// With old 0, it writes only if there is no record.
	Set(ctx context.Context, session, page string, data []byte, old, new int64) (saved bool, err error)

	// Delete removes the records of all pages of a session.
	Delete(ctx context.Context, session string) error

	// List returns the sessions that have a record.
	List(ctx context.Context) ([]string, error)
}

func CheckSessionStore(ctx context.Context, s SessionStore) error
```

What a save does if the store does not have the version that the tab knows:

| What core finds | Reads the mark | Without a mark |
|---|---|---|
| A newer record with the same origin | no | puts its fields onto it, but only the changed ones of `lvt:"persist,sync"`, and saves again |
| A record with another origin | yes | the same, and takes the origin |
| An empty record, a value of v0.39.12, or an older version of its own record | yes | writes all fields, with a new origin |
| No record, and the page knew one | after an insert of an empty record | writes all fields |
| No record, and the page found none at its start | no | inserts the fields |
| No record, and the page called `EndSession` | no | inserts only the fields that changed since then |

With a mark, core stores nothing and the tab loads again. A tab sync and decision 28 also read the store. If they find another origin, they first read the mark, because the tab otherwise takes the record of the next person (modelled). A page load that finds an empty record starts with its start values.

If a tab sync or decision 28 finds an older version of the same record, it takes nothing. The tab goes on with the newer fields that it knows, and its next save repairs the store. Phase C does this already (`TestFileWithAnOlderStore`, `TestTabSync_OlderStore`).

The comment of the interface also says what a store must do:

- It accepts a session name of up to 200 bytes with any characters, also `/` and `..`. A browser can choose a part of this name. A page name has up to 30 bytes, and the data is JSON in UTF-8.
- `Set` copies the data that it keeps, because core uses this memory again.
- `Get` reads what the last `Set` wrote, and not a late copy. In DynamoDB this is `ConsistentRead`, and in PostgreSQL the primary server.
- If `Get` hides an old record, a `Set` for a new record must write over it.
- The compare is a step of the database, and not a lock in the app.

`CheckSessionStore` cannot find a mistake in the last three rules (tested). A `Get` that is always late fails, but one that is late now and then can pass. The core stores do not show sessions with `lvt-` in `List`.

The hash in Redis:

```
_meta      {"version":"2","stamp":"<16 hex>","page":"<name>","updated_at":<10 digits>}
state      the data of the main page
v:<page>   <16 hex: version><10 digits: size>
d:<page>   the data
older      the size of all d: fields
```

After a refused save above 2 KB without a record, Redis keeps an empty `state` for one second. `List` can show it.

Defaults: 50 pages, 1 MiB, 24 hours, 100 ms, 4,096 counters, 5 tries without progress, one minute for clocks, one second before the client loads again.
