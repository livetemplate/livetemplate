# Plan: M5b, one way through the server for each message

M5b makes one function for each message that a page gets, on both transports. It also makes a connection smaller. The owner's short page is [m5.md](../m5.md).

The transport is the way of a message: WebSocket or HTTP. A push is an update that no action of this browser caused. The handler is the function that `net/http` calls for a request. A field without a tag has no `lvt:"persist"`, so core does not store it.

## State

Done: the audits, the answers of the owner (2026-12-25), and the code and the speed of Phase A. The audit of Phase B is also done: two audits, and one agent that tried to refute them. The code and the docs of Phase B are done too. The audit, the code and the speed of Phase C are done, and the two parts of its save are joined. The speed of step 7 is done. `/simplify` read the diff from step 7 on. The code of Phase D is done on the branch `m5b-page`, and also the repairs after an attack on it. The [store](m5b-store.md) and `ctx.EndSession()` are done too. The second repair of forms with a file is joined with them, and all suites of core, client, lvt and docs ran on the joined code. A form with a file is now faster than in v0.39.12. Next: an attack on the joined code, and `/simplify` for Phase A and for steps 1 to 6 of Phase B. Then Phase E.

Phase F is done too (2026-12-30). A page with 20 rows needs 22 KB, and 74 KB in v0.39.12. Core no longer keeps a copy of a long text. The state of the app still has the text.

Part E1 of Phase E is done in core (2026-12-30), without the page with "Loading" on plain `http`. Its trial did not run. Part E2 in the client is open.

Two more attacks on 2026-12-27 compared this branch with v0.39.12, one on stored fields and one on forms with a file. Their breaks are repaired: a form with a file never waits long for its page, a page starts fresh after a visit to a different page, a sign-out reaches each store of the process, and a reload shows the fields of one tab. The tests of both attacks then ran again on both versions. The owner decided on the same day that two clicks at the same moment in two tabs get no new rule, because stored data gets a plan of its own.

All of M5a and `ctx.ResetField` of M4b are on this branch of core. The security repairs of uploads came in three merges on 2026-12-26. The first one had only a part of them. The second one brought the next eight commits, and the third one the last two. The owner approved the plans of M5c, M5d and M5f on 2026-12-26. They change decisions 8, 10 and 13 to 15 here, and Phases D and E. The work in the client needs a branch of the client that has M5a and M4b.

| Phase | What | Repos | Lines | Waits for | Status |
|---|---|---|---|---|---|
| A | The WebSocket code in small functions | core | 0 | M4b Phase A | ☐ |
| B | One function for each message, and an error for an unknown action | core, client, lvt, docs | 4 | A, and M5a | ☐ |
| C | A save writes only the changed `lvt:"persist,sync"` fields, and all other stored fields of its tab | core | 0 | B | ☐ |
| D | The page id: a file action uses the page of the WebSocket | core, client | 0 | C | ☐ |
| [Store](m5b-store.md) | One record for each page in the store, and `ctx.EndSession()` | core, client | 0 | D | ☐ |
| E | Without a WebSocket, one copy of the page for each tab | core, client | 0 | Store. The client part waits for M5d Phase C | ☐ |
| F | Less memory for each connection | core | 0 | Store | ☐ |
| G | All suites, the speed, the docs | all | 0 | E, F | ☐ |

At the end 49 of 52 lines are green. Work is on local branches.

The branch `m5b-page` has a newer text of this plan. On 2026-12-27 the owner approved [M5i](m5i.md), which removes the stored fields. The decisions that this changes say so below. [M5i](m5i.md#what-this-plan-replaces) lists them all.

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
   - As today, one message waits in the channel and one in the reader. Then the reader stops, and TCP holds the rest. While it waits, it sends a pong each second
     - alternative: a queue of 64 messages, or a refusal | because: the queue holds up to 64 MiB for one browser. After a refusal, the client counts earlier good clicks as lost
     - It counts the second from the last pong, and not from the start of the wait. Otherwise, 20 waiting clicks of 0.9 seconds give no pong for 16 seconds
   - `Connection.Pong` (new) sets a mark and never waits. A pong that cannot go out does not end the connection. Otherwise, an action that runs loses its Async, and the waiting clicks do not run. The mark takes no place in the send queue, because a queue of one place then closes the connection. Only the writer goroutine writes. In the client, each message of the WebSocket ends the wait for the pong, but an answer over HTTP does not
     - alternative: `Connection.Reply` | because: it can wait 5 seconds, and then it closes the connection
   - If the browser is gone, an action whose reply cannot go out does not end the loop. The clicks that core has still run, and the reader then ends the loop. Today, the first failed reply ends it. In a trial, some of three clicks then did not run
     - Core has two waiting clicks, and these run. The network holds the later ones, and TCP can drop them when a pong goes to a closed tab. In a trial, this was three of five clicks
     - After `LiveHandler.Close`, no waiting click runs, because the user can be signed out
   - The rate limit also permits the messages that a browser can send at the permitted speed while a method ran: its time multiplied by the limit. This permission ends after one second without a message. So a flood behind a slow action is still refused
     - The bucket of the limit fills above its burst only while the reader waits for the loop, because TCP then holds the messages. The bucket is a small type in core, because `golang.org/x/time/rate` always stops at the burst
     - alternative: judge each message by the time when it arrived | because: the reader takes the third click only after the action, so 39 of 41 clicks have the same time. The clock of the limiter has the same fault
     - One second, and not "the queue is empty" | because: the queue is also empty for a moment while TCP still holds messages
     - because: in a trial, 20 of 41 clicks at a permitted speed got "Too many requests" after a slow action
3. One function takes a message and gives a reply. The table [Causes](#contract) says what each cause does, and it becomes a table in the code. A transport reads the message before it, and writes the reply after it.
   - alternative: one function for WebSocket and HTTP actions only | because: there are five copies today, and the copies for a push and for Async have faults of their own
   - `run` calls the method, saves and publishes. `message` makes the update. `start` starts the Async and the streams after the update went out
     - alternative: one part | because: the lock of decision 14 is then around a slow method
   - An action never gets its own Publish or its own tab sync. Over HTTP beside a WebSocket, this starts with Phase D. Before that, only this tab sync brings the new value to the WebSocket
   - If a method returns an error, nothing that it asked for happens: no new data, Publish, Async or Stream. A stream that already runs goes on. `ctx.SetFlash`, `ctx.ResetField`, `ctx.Subscribe` and `Session.TriggerAction` still work
     - alternative: all of it happens | because: the Async then works on data that core did not keep, and "Loading" shows on a form with an error
     - One exception, as today: the app refuses a topic in `Mount` of a new connection. The connection then stays open, with its Publish and its streams
     - If `OnConnect` fails, the connection also stays open, but nothing that `OnConnect` asked for happens. What `Mount` asked for happens. Today, the Publish and the streams of the failed `OnConnect` start
     - Core drops the data that the method returned, and saves nothing. But a map or a slice that the method changed in place is also a part of the old data. So this change stays in the memory. The page shows it, and the next action that works saves it
       - alternative: a copy of the data before each method | because: it costs time in each action, and core cannot copy each type. The docs say that a method must copy a map before it changes it, if it can still fail
   - The end of an upload can start an Async and a stream, as an action can. Over HTTP, it now has its own line of the table: no form schema, and it clears only its own errors
     - because: the client sends it without a form, so the schema then checks fields that nobody sent
   - What the result of an Async or a stream asks for with the Context of its method goes away, and the log says it. Today, nothing says it. If the result has an error, the log has only this error
     - because: core takes the work of a method when the method returns. A call after that has no answer to go with
4. The rules of `m` and `r` are two lists. The first rule that fits decides. The order is in [Contract](#contract).
   - alternative: "cannot read it" before "too many messages" | because: core then reads 1 MiB before it refuses the message
5. An action that no method handles keeps the old data and gives an error, "This action does not exist." The log has at most 100 characters of the name.
   - alternative: a check when the app starts | because: it gives a wrong warning for a form that posts to a different route
   - Three names are optional: `submit`, `upload_<field>_complete` for a declared field, and the action of a push. The page did not choose these names
   - The name of a form is not optional, and `load_more` is not. So `<form name="filter">` without a method `Filter` gives the error
     - alternative: success, as today | because: the client empties the form, and the user believes that it is saved
   - An empty name is unknown on both transports. Only a form post without a name gets `submit`
     - alternative: `submit` for each empty name | because: a click on an element with `lvt-on:click=""` then saves a form
   - Without JavaScript, a clicked button arrives as a field without a value. An empty input arrives in the same way. If the form has only one such field, core takes its name for the action. If no method has this name and the template has an input with it, `submit` is the action, and the method gets the input
     - because: today such a form saves nothing, and nobody sees why. With the new error, it can never be sent
     - alternative: `submit` for each such name without a method | because: a button with a wrong name then saves the form
     - Core compares the name with the names in the template. In a name with an action, such as `item-{{.ID}}`, only the fixed parts count. The control with the longest fixed part decides. If a field and a button fit equally well, the button wins | because: a wrong name of a button must not save the form
     - Core does not know a field that a `template.HTML` value makes. The changelog says it
   - A named button that needs no method also gets the error. For example, `<button name="cancel" formnovalidate>` in a dialog does not close it any more. The docs show the correct HTML: no `name`, and `command="close"`
     - because: core cannot know which button needs no method
   - Core finds out alone that no method has the name. If a method returns `ErrMethodNotFound`, this is an error like any other. Today, core shows nothing for it
   - If `DispatchWithState` finds no method in the other controller, the user sees the fixed text, and the log has the name of the type
   - After an error, the client asks for more rows when the end of the list comes into view again. If the end stays in view, the client tries again after 1 second, and doubles this time after each error, up to 30 seconds
     - alternative: only when it comes into view again | because: the end of a short list is always in view, so the list then stops for ever
   - In the same release, the autocomplete of lvt sends `keydown_<id>` only for the keys that it uses
6. Only an action or a link of this page clears all errors. The end of an upload clears its own. A push, a remount and a tab sync clear none, because a different tab does not correct the text of this user.
   - An error in the result of an Async shows on the page. Owner, 2026-12-25
     - alternative: only the log, as today | because: "Loading" then ends, and nothing says why
     - The user sees the text of the app's own error, as after a click. The changelog says this
     - A `FieldError`, a `MultiError` and the errors of a library for validation show at their fields, as after a click. The errors stay until the next action or link of this page
     - The work of an Async that ends with `runtime.Goexit` counts as one with a panic, so "Loading" ends
     - An error of an event of a stream is only in the log | because: the user did not ask for this event
7. If the template has an error in an update that is no reply, the browser gets an error message without a page. The client fires `lvt:error`.
   - alternative: only the log, as today | because: the app then cannot show that "Loading" does not end
   - A panic of the template is such an error too. Go makes no error of a panic in an iterator that `{{range}}` calls, but core does
   - If no action caused the error, the message goes out one time, until an update of this page works again
     - alternative: one for each event | because: a stream with 10 events in a second then gives the user 10 notes in a second
   - After such an error in the result of an Async, the browser also gets its last data that worked, without "Loading". `_general` has the text of the error until the next update
     - because: otherwise "Loading" stays until an update works again, and a page without a script for `lvt:error` says nothing
     - alternative: only the error message | because: `.lvt.Pending` is a value in the page, so only an update can change it
     - If the template also has an error with this data, the browser gets only the message
   - The result of an Async waits for space in the queue of the page. M4b built this
   - `.lvt.Pending` is true while at least one Async of this page runs. This changes a rule of the docs. Core counts them on the page, and takes one off before it does anything with a result. So no fault leaves "Loading" on the page
     - alternative: only in the update of its own action, as today | because: a second click then ends "Loading" too early
8. If the server refuses the start of an upload, the browser gets one entry with the reason for all its files. The entry has its own id and the name of the first file.
   - alternative: one entry for each file | because: the guard gives one reason, and the list of files can be long
   - M5f replaces this entry with one result for each file, in the same sequence (M5f, decision 3). The WebSocket then has no upload message any more
   - These refuse the whole start: the guard, the rate limit, a message that core cannot read, a field that the app did not declare, and too many files. M5a built most of these answers
   - A fault of one file refuses only this file. For example, the file is empty or has a wrong type, or the storage gives no address
   - Over HTTP the status is 200, also if the guard gives `ErrNotFound`. The client reads the body only then | alternative: 404 or 403, as today for the guard | because: the user then sees a technical text
   - On a WebSocket, `.lvt.UploadError` shows the reason at once, in all four modes. Over HTTP only the event has it, until M5f
   - A new refusal takes the place of the older ones at its field. If the rate limit refuses many starts, only the first one gives an update of the page
     - alternative: one update for each | because: a browser that sends too much then makes the server run the template each time
   - If a field has several refused files, the page shows the error of the first one | alternative: none considered. Before, each update could show a different one
   - The user sees the text of a presigner only if it is a `FieldError` or a `MultiError`. Each other error gives "the server cannot take this upload now", and the log has the cause. Today the user can see the address of the storage
   - The same is true if core cannot create the file, because this error has a path of the server
   - The update that shows a reason has `"uploads": true`, because no method ran. The client then keeps the files that the user chose, also if the reason changes the input or comes in front of it
     - alternative: the client compares the page and finds out alone | because: M5a tried this three times, and each time a file went to a wrong record
     - Without the mark if the browser does not show the last data yet, for example after an error of the template
   - If the guard sends the browser to a different page, the client goes there
   - `ctx.HasUploads` does not count a file that core refused before it made its entry, as in the released versions
   - A plain error of `OnUpload` stays visible, because `OnUpload` is a method of the app, as an action is
   - Each request with files gets its own folder. Until Phase D, the request removes it at its end. The end of a WebSocket removes only its own folder. Today it deletes the files of a form post that still runs
   - If core refuses a form, it also removes the files of this form in the folder of the app (`Dir`). In each other case, they stay
9. A panic of the app is the same as an error of this call. Its text is "An error occurred. Please try again.", and the table Causes says who sees it. The log has one line, with the value and the stack. The connection stays.
   - alternative: close the connection, as today | because: in Phase F, a panic without a `recover` stops the process
   - A `recover` is around each call to the app, to the `SessionStore` and to the broadcaster, also outside a message. One more is around each message, for a fault of core. After it, the next answer is the full page
     - alternative: only one around each message | because: core then does not know if the method, the save or the template failed
   - An error whose text panics, as the one of a nil `*MyError` does, is a panic of the method that returned it
   - The user also sees this text if a presigner or `OnUpload` panics. A check of the origin or of a topic refuses after a panic, and `Identify` gives status 503, because the user did nothing wrong ([M5k](m5k.md), decision 14)
   - After a panic of the store in `Get`, core does not know what the store has. So nothing runs and nothing is saved, because a fresh page would write empty fields over the stored ones. An HTTP request gets status 500 with the text above. A new WebSocket closes, as after a panic in `Mount`. A tab that follows a sync keeps its data
     - alternative: start with fresh fields, as after a store that has nothing | because: the user then loses the stored data
   - After a panic of the store in `Set`, the action succeeds, as after an error of `Set`
   - A guard with a panic refuses. A panic in `Mount` of a new connection closes it. One in `OnConnect` is only in the log. `http.ErrAbortHandler` continues only in an HTTP request. On a WebSocket and in an Async it is a panic like all others. In a trial, it stopped the process when it came from an Async
   - The docs say two things. A slice or a map that the method changed in place stays changed, as for an error today. Middleware that reports panics does not see them any more, but the log does

**Stored fields (Phase C)**

Decisions 10 and 11 are true until M5i. Then no field is stored, and both go away.

10. A save writes only the `lvt:"persist,sync"` fields that changed since this tab last loaded or saved them, and all other stored fields of its tab. If no stored field changed, it writes nothing. There is one way to save, in `stored_save.go`. Only one save of a session group at a time uses the store, and it takes the saves that wait with it. The method runs outside this turn.
    - because: today a save writes all stored fields of its tab, and so it writes old values of `lvt:"persist,sync"` fields back
    - alternative: only the changed fields, for both kinds | because: two tabs then mix fields that belong together. An attack (2026-12-27) charged a wrong total, and a page gave status 500 at each reload. The owner refused the mix. A value for all tabs is `lvt:"persist,sync"`, and there is no new word
    - alternative: a lock, and one save after the other | because: 100 users of one group with a store of 20 ms then waited 4.09 seconds, and 23 ms before this phase. Now they wait at most four calls
    - The saves that go together to `RedisSessionStore` need one script for each page, and the scripts of different pages run at the same time
      - because: 100 users of one group otherwise wait for up to 200 calls, one after the other
      - Each save of a page is on top of the one before it, and Redis gets only the last form
    - A save waits at most 5 seconds for the one before it. Then it starts beside it | because: one call that hangs then stops the saves of all users of the group
    - The wait goes on if the browser leaves, and the change is saved
      - alternative: the save stops with the browser | because: v0.39.12 did not wait, so it saved such a change
    - `MemorySessionStore` has a lock of its own and needs no turn
    - An action that gives a field the value that its own tab already shows is no change. So the values of a different tab stay, and the docs say to use `lvt:"persist,sync"` for such a field
    - A page that found no stored fields remembers its fresh ones. So if one read failed, a save keeps the stored fields that the page did not change
    - Core keeps a hash of the JSON of each field for each tab, 8 bytes in place of the JSON
    - alternative: compare the state before and after the action | because: a save that failed, a change in `OnConnect` and a map that a failed method changed then never reach the store
    - If the store has no fields of this page, the save writes all of them | because: the time of the session can end while a tab is open
    - An action that changes no stored field writes at most each 30 seconds. Until then, core does not call the store
      - because: a store can remove a session that nobody writes, and today each action writes
    - If a store changes the form of the JSON, core first gives each field its own form | because: the order of the keys of a map is no change
    - A field that core does not know stays in the store | because: during an update, two versions of the app run at the same time
    - If a store of core removes a session after less than a minute, the limit is half of this time in place of 30 seconds
    - If a save fails, nobody knows if the store has the change. The next save then writes these fields again, also if the user took the change back
    - If Redis gives no answer, the save tries again, as each write does. Then it fails, and the next action saves the change | because: an empty answer in place of the error removes all pages
    - The saves of this session that wait for their turn then get the same error. The next save of each tab tries again | because: if Redis hangs, each tab otherwise waits for all tries of the ones before it
    - Two actions at the same moment that change the same field can still lose one change. M5d repairs it for the clicks of one tab, because the client then sends one of them at a time
    - A request with a file goes beside this line (M5d, decision 17). So without a WebSocket, a click at the same moment can still lose one change. It is in [Known gaps](#known-gaps)
    - Two servers at the same moment keep both changes, also with a store of an app (decision 11)
11. The store has one record for each page of a session, and each record has a version. `ctx.EndSession()` ends a session. [m5b-store.md](m5b-store.md) has the decisions, the steps and the gaps.
    - It replaces the first form of this decision, which kept the interface, with all paths in one value and a stamp for each path

**The page id (Phase D)**

12. Each page has a name and an id. The HTML has the name, and the first message has both. The client sends them back with each new connection and each request over HTTP.
    - The name is the one of the stored fields (decision 11). Core writes it into the wrapper as `data-lvt-page`. The client sends it back and does not interpret it. It is equal for all visitors, so a cache, Back and a duplicated tab do no harm
      - because: the client cannot say its path. Behind `http.StripPrefix` or a proxy, the browser sees a different path than the app. In an embed, it sees the path of the page around it
      - Only the handler writes it. `Template.Execute` and `WithStaticPage` give the same HTML as today
      - The HTML that answers a form post has the name of the page whose fields the post used
    - Core gives an id only to a request with a good name, and with this same name. It never makes a name from the address of a WebSocket | because: a page without a name then keeps the name of `/ws`, and loses its stored fields
    - The id is random. The client keeps it only in the memory of the script, and a page load has a new one
      - alternative: the id in the HTML or in `sessionStorage` | because: Back and a duplicated tab then give two tabs one id
    - A link to a different path starts a new page: a new name and no id. If the new HTML has no name, the client also forgets the old one. A connection that the client opens again keeps the id
      - alternative: the id stays, as this plan said before | because: one id then belongs to two pages
    - Core uses the name for the stored fields and for the tab sync, in place of the path of the request. So a fixed address such as `/ws` works, also if it is a page of its own
      - because: in the attack on Phase C, such a WebSocket took and saved the fields of a different page (ran). The tab sync of a POST also never reaches it (read)
    - Core trusts nothing of it. A name with a wrong length, wrong characters or a different handler counts as no name. An id with a wrong form also counts as none. A name opens only stored fields of the same session group
    - The id only finds a page. Core compares the user, the session group, the name and the id, and takes the newest connection. The session group alone is not sufficient, because an app with its own sign-in can have two users in one group
    - If the first address never opens, the client opens the plain one, until core gives the page an id. The first JSON GET without a WebSocket does the same after a refusal | because: middleware can check a signature over the whole query. A usual page makes no additional request
      - After the id, only the address with the name is right, because core took it before
      - alternative: the name as a subprotocol of the WebSocket | because: Chrome closes the connection if the server does not repeat it. An older core, for example during a deploy, does not
      - alternative: the name only in the first message | because: core needs it for `Mount`, which runs before
      - alternative: remember the refusal for the next page | because: the middleware can differ for each path
    - Core reads the header only in a POST | because: `fetch` sends it again when it follows a redirect. The new page then gets the fields of the old one
    - A request without a name follows the rule of today. This is client 0.39.8, a tool, or HTML that the app writes itself
    - A form without JavaScript also has no name. Core then uses the page in the header `Referer`, if it has the same origin and if the browser loaded this page. If not, the rule of today applies
    - After a break of the connection, the page starts again as today. Fields without `lvt:"persist"` go back to their first value. Owner, 2026-12-25
      - A page that goes on comes in the release after M5 ([M5i](m5i.md#for-the-release-after-m5), owner, 2026-12-30)
    - alternative: the server keeps the page for 60 seconds | because: the owner did not want it. So M5d must not save clicks. In a test, a saved click then deleted the wrong row
13. An action with files goes over HTTP, as today, but it names its page and has a number. It then runs in the turn of the WebSocket, on the same data. If the turn is not free in 100 ms, or if the login is a different one, it runs in the request, as in v0.39.12. The answer to the request brings the update, and the WebSocket gets a short message with this number at its place. This is also for uploads in the mode Proxied and for the end of a direct upload.
    - because: today there are two copies of the page, and the next click writes the old data back
    - The request never waits long for the page. An attack on the first code (2026-12-27) found four breaks with one source: the form waited for the page while its middleware held a lock, or ran for the person of the page
      - The loop has 100 ms to take the form. If it does not, the request runs `Mount` and the method at once, as in v0.39.12, and answers. The loop takes the result later: the fields, the errors, the flash and the files. It starts the `Async` and the streams, and sends the update over the WebSocket
        - because: a click that needs the database transaction of the form, and a form that waits for the click, stopped both for ever. A long limit is still a break: the page hangs
        - alternative: the form never runs in the loop | because: the next click then writes the old fields back, and the form does not see the fields without a tag
      - The method gets the fields without a tag that the page has and `Mount` does not load, for example the id of the open record. Core gives it no list, map or pointer of the page | because: the click can change them at the same moment
      - The page takes each field that the method replaced, but not over a value that the page got after the end of the method | because: a later click has the newer list (a random test found it, seed 101)
      - Core cannot see a change in the same slice, map or pointer. So it runs the template for the page of the request, before and after the method. If the page changes at the same place with a field of the request, it takes this field. This reads only what the template reads
      - If the page does not change exactly as the page of the request did, the click and the form changed the same data. Then `Mount` runs again on the page, as after `Changed`, and tries again if it fails. Decided by the agent, 2026-12-30 | because: without it, a photo that a method put into a row in place never showed. v0.39.12 showed it until the next click
        - alternative: `Mount` always runs again | because: an app without a database, or with a `Mount` that keeps its rows, then loses the change
        - alternative: compare the full data before and after the method | because: core then reads maps that other goroutines write
      - The loop takes the result only after the handler of the request ended | because: middleware can commit its transaction there, and `Mount` read the old rows before it
      - A form with other cookies than its WebSocket is a request of its own: `Mount` runs, the method gets the person of the request, and the page takes nothing. The next update of the WebSocket is then a full page. Core leaves out its own flash and the cookies of known visitor counters | because: the user can sign in as a different person in another tab
      - Core reads no map, slice or pointer of the app to find what changed | because: other goroutines can write them, and core does not know their lock
    - The client sends the number only while its WebSocket is open. A number says "answer on my WebSocket". Without it, HTTP has the answer, as today
      - because: core can still hold a WebSocket that the browser already lost. The user then sees nothing
    - The update has only the changes, also the errors of the method. It is the next message of the WebSocket, but the request brings it. The WebSocket gets a marker in its place: the number, the result, and the places in the tree that the update changes
      - because: if the WebSocket is dead, the user saw no error text and no file name. Compression by middleware also did not work, so an update of 700 KB stopped the page for 3.7 seconds on a line of 200 KB/s. Now it stops for 0.1 seconds, as in v0.39.12
      - because: before, this plan did not trust an answer over HTTP, as it comes over a different connection. The marker now gives it its place, so no later update can overtake it. A test with random delays compares the page with the one of the server, 300 times
      - The first message over a WebSocket has a random number, its place. Each later update, refusal and marker counts one more, and the header `X-Lvt-Place` has the number of the answer | because: a number in each message costs bytes for each app
      - An update for other places does not wait for the answer. If the update has a title, a reset or a full page, each later message waits | because: two updates for different places give the same page in each order
      - alternative: a full page in each answer | because: a small change then stops a page of 300 KB for 1.7 seconds, and each form costs the bytes of the page
      - alternative: the update over the WebSocket, and only the result over HTTP | because: the text of an error then still depends on a dead WebSocket
      - If the WebSocket closed during the method, the answer has the full page | because: messages on their way can be lost
      - If the request ended before the method, the update comes over the WebSocket. If the handler can still write, the status is 204
    - If core refuses the request before the turn, HTTP answers with the status of today, and the form shows the error
    - The sequence is: `Mount` for the right, the guard, the body, the turn. Core looks for the page before the body and again after it, because the client can connect again during a long upload
      - Core reads the body before it takes the turn. `OnUpload` runs while the bytes arrive, so it is also outside the turn, and it has no state, as today | because: otherwise each click waits for the bytes. In a trial with a slow line, a click waited 7.8 seconds
      - `Mount` runs before the body for each request, as in v0.39.12, so it can refuse the file. If core finds the page, only the error of `Mount` counts, and the action runs on the data of the page | because: an app can check a right only in `Mount`, and a person who lost it could still send files from an open page
        - This `Mount` gets a state of its own with the stored fields | because: with an empty state, a `Mount` that looks at a stored field refuses a person with the right
        - Its state, messages, Publish, `Async` and streams go away. `EndSession` does nothing and `SetCookie` returns an error. `TriggerAction` of its `Session` works | because: an app can keep this `Session` for later
        - The answer to a refusal is the one of a page load: 403, 404, 500 or a redirect. The same is true for each other action over HTTP | because: with two servers, the form can come to the one without the page
        - A redirect is a reason to refuse only if `Mount` returns its error | because: v0.39.12 ran the method of an app that ignores this error
        - alternative: `Mount` does not run, as for each click over a WebSocket | because: this was the plan before, and it took away a protection of v0.39.12
      - If the page is gone after the body, core loads the stored fields and runs `Mount`. The action then runs as an HTTP action without a page
    - If the queue is full, the request waits. If the WebSocket closes during the wait, the action runs as an HTTP action without a page. If the app ended the connection, for example at a sign-out, the action does not run, and the browser gets the status 503. If the action already runs, the request waits for its end, because the method can write a cookie
      - alternative: an error also if the WebSocket closes, as this plan said before | because: the server already has the file, and the user would have to send it again
    - The server has the whole body, so the end of the request does not stop the action, also if the browser is gone or a time limit ends the request. Only a page that the app closed stops it. `Shutdown` ends the wait, and the action then runs over HTTP, as in v0.39.12
      - because: the user sent a complete form. In v0.39.12 such a form counts, for example if the user loads the page again while a slow click runs
      - alternative: the action does not run if the browser is gone, as this plan said before | because: 5 of 5 files got lost at a reload, and 0 of 5 in v0.39.12
      - Core counts the bytes that it reads. If the request ended and bytes are missing, nothing runs | because: at the limit of `http.TimeoutHandler`, `net/http` throws a part of the body away while core reads it. The method then got a cut file in 6 of 180 uploads with v0.39.12
      - The `Context` of an action that then runs over HTTP does not end with its request
    - If the queue of a page is full, the page keeps the last push of each action, for at most 64 names. This is so for each method, also after a click
      - because: a method that calls `TriggerAction` 50 times for its progress ended at 32 %. In v0.39.12, a click has the same fault
    - A closed connection also stops the wait if the loop is busy or `OnDisconnect` runs
    - If the page connects again while the method runs, the new connection takes over what the method changed: the fields, the errors, the flash and the files. All other fields start as after each break. Asked by the owner, 2026-12-26
      - because: without it, the user sees no file name and no error text. v0.39.12 showed them, but the server did not know it, and a later update could be wrong
      - Core compares the fields before and after the method. The stored ones come from the store, so a later change of a different tab stays
      - The page can also connect again after the method, while the answer is on its way. So core keeps the changed fields for 10 seconds. A later action of the old connection changes them too
      - A new connection takes them only for the same user, group, page name and page id. After `Close` it gets nothing
      - The new connection takes a field only if its `Mount` left it as it was before the form, or with its start value. If the form ended later and a field does not fit, `Mount` runs one more time | because: a row that a different person added before the reconnect went away
      - A connection with other cookies takes nothing, and a field with a map stays with its old page
      - alternative: the new connection takes the whole state of the old one | because: `Mount` can have newer data
      - alternative: the client adds the error texts to the new page | because: the server does not know them, so the client then needs the full page before each next update
    - While the action waits and while it runs, the time limits of the `http.Server` do not count. After the method, the answer has the full `WriteTimeout`. This is also true if the page closed during the wait
    - A second request with the same number to the same address runs nothing, and gets the answer of the first one (decision 14 says how) | because: Chrome repeats a POST by itself if a connection closes without an answer. After a redirect with status 307 or 308, the number is also the same, but the browser sends the form to the new address
      - The address has the query too. If a redirect with 307 or 308 goes to its own address, core does not keep this end, so the next step runs there
      - A second request gets the same status as the first one | because: with 303 in place of 307, the form does not go to the new address
    - The status 204 has the header `X-Lvt-Done: 1` if the method worked. If the WebSocket is lost before the update arrives, the client ends the form with success. Without the header, the form opens and keeps its text
    - The client infers no order from a 204 | because: it comes over a different connection than the update, and can be first. The end of a posted action says nothing about other actions
    - If the request ends without an answer, the client sends a ping with the number. The pong says if the server has the action. Then the client waits for the WebSocket, and if not, the form gets an error
    - If the marker is there and no byte of the answer comes for 2 seconds, the client asks for the full page over the WebSocket. If the answer is there and the WebSocket is 1 second behind, the client asks for it with a POST. A full page comes in place of all messages before it
    - The `Context` of the action lives as long as the connection, as the one of a click. Its values are of the request until the update is out, and then of the WebSocket
      - because: chi uses the values of a request again. In 49 of 50 tries, an `Async` read the id of a different request, which can be of a different user
      - because: the context of the request ends with the answer, so a database call in the result of an `Async` failed
    - In the turn, the page gets no own Publish and no own tab sync. An action over HTTP without a page still sends both to all tabs, because its own tab learns the new value only from them
    - The update shows the files of this request. A refused file stays at its field until the next choice, as over the WebSocket
    - The progress goes only to the tab of the request. Without a page, it goes to all tabs of the session, as today. If a queue is full, core drops the message | because: today it goes to all tabs of the session, and a full queue closes a tab
    - This changes decision 5 of [M4b](m4b.md): an action with files has a number, if a WebSocket is open
    - A flash of an earlier action goes away before the method runs, but not for a second request or a button without a method
      - because: over HTTP, a flash is for one answer, as the comment of `SetFlash` says. Without this, "Saved" stays beside the error of the next form
    - A redirect with status 301, 302 or 303 to a different page gives the status 200, a short JSON body with the address and `done`, and the header `X-Lvt-Location`. The client then fires `lvt:success`, if the method worked, and loads this page. It is also so without a WebSocket, but only for a client that sends `X-Lvt-Page`
      - because: a `fetch` follows a redirect by itself and uses up the flash. The user then never sees it
      - because: a proxy can take an unknown header away, so the body has the address too
      - alternative: status 204, as before | because: it has no body
      - 307 and 308 stay real redirects | because: the browser must send the form there again
      - alternative: the client shows the page that the `fetch` brought | because: that page can also be one without LiveTemplate, or a download
    - A redirect with 301, 302 or 303 to the path of the page itself runs in the same turn: core loads the stored fields, runs `Mount` as for a new page load, and sends the full page. If the query is new, `X-Lvt-Address` has the address
      - because: before, the client took this page from a second request, and the WebSocket still compared with its old page. In 4 of 4 orders of forms, a later update was wrong
      - alternative: only forget the old page | because: what the redirect must remove then comes back, for example an open dialog in a field without a tag
      - `Mount` runs two times, with the kinds of a page load | because: an app can load its data in only one of them
      - The browser loads the page itself if the method sets a cookie, if the user is a different one, if `Mount` fails, or if the app has `OnConnect`
    - If the session ends while a form with a file waits or runs, these rules join this decision with [the end of a session](m5b-store.md#ctxendsession):
      - The method calls `ctx.EndSession()`: the other tabs close after the answer to the request, and the page of the form stays. If the page connected again during the method, its new WebSocket closes too | because: it started with the data of the old user (tested)
      - After a redirect to its own page, the page shows what the next person sees at a new load, and its next click is stored
      - The form waits, and a different tab ends the session: the method does not run, and the status is 503
      - The method works, and the store refuses its save because of a mark: the browser gets the answer, and then this page closes with 4001 | alternative: close it in the turn, as after a click | because: the browser then loads again before the answer with its cookie
      - What core keeps of a form for a new WebSocket goes away with the session. If the store refused the save, core keeps nothing | because: an embed connects again with the same page id, and it then showed the fields and the file of the old user (tested)
      - The files of an `Async` that `EndSession` stopped go with the next posted action | because: its result never comes, so they stayed until the WebSocket closed (tested)
    - The files of its form follow [the rule of M5f](m5.md#m5f-files-over-http). If there is no WebSocket, their folder goes at the end of the request. Else it goes with the next posted action of the page, or when the WebSocket closes. While an `Async` or a `Stream` of the action runs, the folder stays
      - because: the page shows only the files of the last posted action. If all folders stay, one visitor can fill the disk
    - With several servers, the request can reach a server without the page. The action then runs on the stored fields. The message for the tab sync also names the page and its changed fields, so the open tab takes exactly these
      - because: otherwise the tab does not know the new value. If the user then empties the field, core sees no change and keeps the value of the upload
      - alternative: a known gap | because: with two servers and no fixed server for each browser, about half of the uploads reach the wrong one

**One copy for each tab (Phase E)**

14. Without a WebSocket, the server keeps one copy of the page for each tab, and an answer has only the changes. Owner, 2026-12-25. The copy is the tree that the browser shows. It does not have the data of the app.
    - because: today one copy is for a session group, so two tabs share it. A lost answer leaves up to 40 of 40 pages wrong. After a click in one tab, the second tab kept the old text also after its own click (ran again, 2026-12-30)
    - Each POST request starts from the stored fields and runs `Mount`, as today. After M5i it starts from `Mount` only. So a check of the rights in `Mount` runs each time, and `handler.Close` needs no change
    - `Mount` runs after the body of each POST request | because: otherwise the action starts from the data before the upload. `takeChanges` and `quickBody` go
      - Before the body of a form with files, and before the start of an upload, core asks only for the right, as for a page with a WebSocket (decision 13). This `Mount` has a state of its own, and only its error counts | because: otherwise a person without the right sends a whole file to `OnUpload`, or gets an address for a direct upload
      - A page from before a sign-out gets its refusal there too
      - The cost: a form with files runs `Mount` two times, also without a WebSocket
    - A request says in the header `X-Lvt-Shows` which number its page shows, and each answer has its own number (`order`, built). If the copy has this number, the answer has only the changes. If not, or without a copy, it is the full page. This repairs an answer that got lost
      - The number is the time in microseconds, so it goes up also after a restart. If the number of the page is higher than that, the next answer gets an even higher one | because: the clock of a second server can be behind, or the clock after a restart. The page showed no answer then, in 10 of 20 clicks (ran, 2026-12-31)
      - A higher number of the browser counts only for its own tab. More than 142 years ahead, core does not use it | because: nobody can then push the numbers of other tabs, or go past what JavaScript can count
      - Two servers that answer the same number give two different ones | because: else a server could make changes from a page that the browser does not show
      - An answer with only the changes starts from the number of its own request. So the answer needs no second number
      - The client keeps the rule for a page that shows a different number now. [Contract](#contract) has it
    - A request takes the copy out of the store, and puts it back after the build. Nobody waits for a copy: a second request at the same moment finds none, and gets the full page
      - alternative: a lock around the build and the answer, as this plan said before | because: middleware can hold a lock of a database that the template or `Mount` of the other request needs. Then both stop. A slow browser also held the lock
    - If a different answer of the tab went out after `Mount` ran for a request, `Mount` runs again on its state before the build | because: a slow action started from the data before the fast one. Its answer comes last, and showed the old value again. This is the code that `Changed` uses
      - A `Mount` that returns a new state then drops the fields without a tag that only the action set. The page does not show the result of the slow action. A `Mount` that changes the state that it gets keeps them. The docs of `Mount` say so (decided 2026-12-31)
    - The key of the copy is the name and the id of the page, the group, the user and the session of [M5k](m5k.md) | because: two tabs with the same address have the same name. Only the id is of one tab. One function makes the key (`tabOf`)
      - Without an id or without `X-Lvt-Shows`, as from an older client, the answer is the full page and core keeps no copy | because: a wrong small answer is worse than a large one
    - All copies of the process together use at most 64 MB, with the kept answers of the next point. This is about 26,000 tabs with 20 rows, or 1,500 tabs with 1,000 rows (ran). Above it, the oldest tab goes, and it gets a full page one time. The time limit and `WithEphemeralSweepTTL` stay as today
      - One browser has at most 4 MB when the 64 MB are full. Above it, its own oldest tab goes first | because: otherwise one browser with many page names pushes out the copies of all others
      - A server that gives all visitors one group and no user counts as one browser. Its tabs then get more full pages, and each page is correct
    - Each action over HTTP has a number (`X-Lvt-N`), also without a WebSocket. Core keeps the last answers of a tab. If the browser sends the request again, core waits for the first run and gives the same bytes
      - because: if a connection closes without an answer, Chrome sends the request again by itself. One click ran up to 3 times (ran, Chrome 159)
      - It is one way for both transports, and it takes the place of the ends on the WebSocket. So it also works if the page connected again in between
      - Core looks for the number before it reads the body | because: `OnUpload` runs while the body arrives. If the body of the first request breaks, its action did not run, and the second request runs it
      - The kept answer has the status, the headers and the body | because: a new `Mount` does not know the errors, the flash and the fields without a tag of the first run
      - A tab keeps the last 32 answers for one minute. An answer goes earlier if a request shows its number. A running action always stays. A repeat after that runs again
      - Only a request with the same cookies gets the kept answer | because: a different person can use the browser now
      - The `Context` of the method does not end with the connection | because: otherwise the repeat gets the error of a database call that was stopped
      - alternative: the status 103 before the method, as this plan said before | because: nginx 1.18 to 1.28 with `proxy_http_version 1.1` hangs, HAProxy 2.4 lost data, and some proxies double a cookie (ran, 2026-12-30)
      - The gaps are in [Known gaps](#known-gaps): a crash in the method, several servers, and a form without JavaScript
    - The write limit of the server does not count while an action over HTTP runs. The answer then has the full limit, as with a WebSocket (decision 13) | because: with HTTP/2 and a short limit, the browser got no answer also with the number (ran)
    - alternative: a fixed number of copies | because: it is too small for a large site with small pages, and too large for a small server with large pages
    - alternative: no copy and always the full page | because: the owner wants small answers. The full page has 2.4 KB for 20 rows and 102 KB for 1,000 rows
    - alternative: the server also keeps the data of the app | because: `Mount` then does not run for each action, and a person who lost the rights keeps the page
15. If an action over HTTP asks for an `Async`, the request does the work, and one answer brings the result. An `Async` in `Mount` is a part of `Mount` over HTTP ([M5h](m5h.md), decision 9).
    - because: today core does not start this work. "Loading" stays for ever, and only the log has a line (`async.go`)
    - The work and `apply` run after the method, on the state of this request. So the result finds each field that the action set, and `Mount` does not run again. The answer has no "Loading"
    - Two pieces, with "Loading" first, move to [the release after M5](m5d.md#for-the-release-after-m5) (owner, 2026-12-30). The cost: the next click waits for the work (M5d, decision 17)
    - A result is a change of the page as over a WebSocket: it is saved, it reaches the other tabs, and its error shows on the page. `success` is that of the method
    - `apply` can call `ctx.Redirect`, `ctx.SetCookie` and `ctx.SetFlash`, because the request still waits. If the method already redirected, its work does not start, and the log has a warning | because: nobody sees the result, and the browser must not wait for it
    - No copy is taken while the work runs, so a different click in the tab can get its answer first
    - The write limit does not count while the work runs (decision 14)
      - because: apps from the generator have a limit of 15 seconds, and over a WebSocket such work has no limit
      - If a middleware has no `Unwrap`, core cannot do this, and the log has one warning. M5f Phase C repairs the middleware of the generator
    - The work ends if no request waits for its answer for 5 seconds | because: Chrome sends a request again at once, and the second one needs the result. The method itself goes on
    - `Shutdown` ends the work when it closes the last page. Then `apply` runs with the error, so the page keeps no "Loading". `Server.Shutdown` alone waits for the work
    - If nobody waits or the session is over, `apply` does not run, as after a WebSocket that closed
    - A stream over HTTP gives a warning in the log
16. `IsInitialMount`, `IsNewConnect`, `IsReconnect` and `ConnectKind` stay, with exactly the meaning of v0.39.12. Owner, 2026-12-26.
    - A WebSocket has `IsReconnect` if core found stored fields for its page. If core found none, it has `IsNewConnect`. The JSON request for the first tree has `IsInitialMount`, as the page load
    - The page id does not count for them. It decides only which page an action with a file uses, which stored fields a page gets, and the tab sync
    - alternative: `IsReconnect` says that this page had a connection before. Owner, 2026-12-25, and built in Phase D | because: an attack showed that this breaks apps that follow the docs. A default under `IsNewConnect` replaced the choice of the user at each reload. Pages were empty after a break, and after a restart of the server
    - Each path has its own stored fields (decision 11), so some cases give `IsNewConnect` where v0.39.12 gave `IsReconnect`. "Known gaps" has them
    - Core takes the name and the id out of the address before the authenticator, `Mount` and `ctx.ConnectRequest` read it. The other parameters stay as the browser sent them

**The memory (Phase F)**

17. Shared workers write the messages, so an idle connection has no goroutine that writes. `Pong` also calls a worker.
    - alternative: a new goroutine for each write | because: Go must grow its small stack each time
    - While more work waits, a worker lets other goroutines go first after 1 ms | because: without this, the timers of the app came late
    - If the queue of a page is full, an update that is no reply waits 10 ms for room. Then the connection closes, as before | because: a stream without a pause closed browsers that read at once
18. Core copies the first request only when an app asks for it, and frees the two buffers of 4 KB that `net/http` keeps. It reads with a buffer of 1024 bytes, as before.
    - alternative: a buffer of 256 bytes | because: it saves about 0.8 KB, but a message of 250 to 2,000 bytes then needs one more read
19. The handler of `net/http` stays until the connection ends, and it reads the messages of the browser.
    - alternative: the handler ends when the WebSocket opens | because: with a router that uses its memory again, an action can then read the values of a different request. No way is safe for every router
    - The start and the end of the connection run in a worker, where `net/http` does not catch a panic. So a `recover` is around them
20. The workers of decision 17 also run `Mount`, the actions, the pushes and the streams. A page without a message has no goroutine for them.
    - A method that waits holds up only its own page. The number of workers has no limit, and one more comes while work waits
    - alternative: one goroutine for each page with a reserve of stack | because: it needs more than half of the memory of a page
21. This plan does not change the cost of a stream, about 6 KB for each viewer. A trial found a way for news that needs no goroutine for each viewer. It goes into [M5g](m5g.md), in the release after M5.
    - The owner's rule of 2026-12-25: speed and memory do not depend on a choice of the app, and only the fastest way is available. A stream must cost less than a `Publish`
22. The server copy has a sum in place of each text of more than 128 bytes: its length and 128 bits of hash. Decided in Phase F, 2026-12-30.
    - because: core needs an old text only to compare it. The browser has the text, and the inspect tool keeps its own trees
    - The keys of the hash are new in each process, and no sum leaves the server. So nobody can prepare two texts with one sum
    - A long text that did not change needs no copy during an update | because: with the hash alone, an update made as much garbage as before, and Go collected more often
    - A sum in a message is an error, not a wrong text on the page
    - alternative: SHA-256 | because: it needs 75 microseconds for 100 KB, and this hash needs 19
    - alternative: one shared copy for equal pages, here | because: it saves 1.3 KB for 20 rows. Equal pages do not share their lists in M5. If they do later, they can share the copy too
23. Core does nothing special for a quiet page. Decided in Phase F, 2026-12-30.
    - because: after 100 updates and 20 quiet seconds, a page keeps 0.8 KB more than before them. The limit for a repair was 1 KB

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `run.go` (new), `mount.go`, `connection.go`, `dispatch.go`, `lifecycle.go`, `page.go`, `async.go`, `stream.go`, `topic_runtime.go`, `session_impl.go`, `direct_uploads.go`, `each_cause_test.go` | 1 to 9, 15 |
| core | `stored_fields.go` (new), `state.go`, `session_stores.go`, `internal/session/registry.go` | 2, 10 to 13, 15 |
| core | `internal/session/workers.go` (new), `connection.go`, `run.go`, `ws_gorilla.go` | 17 to 20 |
| core | `internal/build/sum.go` (new), `internal/parse/recorder.go`, `internal/diff/`, `page.go` | 22 |
| core | `page_id.go` (new), `internal/send/response.go`, `internal/send/message.go`, `internal/upload/protocol.go` | 7, 8, 12 to 14 |
| core | `posted.go` (new), `takeover.go` (new), `posted_end_test.go` (new), `e2e/inspect/file_form_test.go` (new) | 13 |
| core | `context.go`, `topic_context.go`, `template.go`, `mount.go` | 12 to 14, 16, 19 |
| core | `e2e/connmem/` (new, the program that measures the memory), `e2e/routers/` (new, with its own `go.mod`, so core gets no new dependency), `.github/workflows/routers-e2e.yml` (new) | 17 to 20 |
| core | `inspect/stages.json`, `inspect/lines.go`, `inspect/browser.go`, `inspect/page.htm`, `inspect/exampleapp/data/`, `e2e/inspect/` | 4 |
| core | `CLAUDE.md`, `docs/design/update-flow-details.md`, `docs/design/CODE_STRUCTURE.md`, `docs/references/`, `docs/specifications/tree-update-specification.md`, `docs/guides/new-contributor-walkthrough.md`, `docs/guides/progressive-complexity.md`, `CONTRIBUTING.md`, `CHANGELOG.md` | all |
| client | `livetemplate-client.ts`, `dom/observer-manager.ts`, `transport/`, `upload/`, `types.ts`, `state/decode.ts` (from M4a), `state/open-actions.ts` (from M4b), `state/socket-sequence.ts` (new), `state/repair.ts` | 2, 5, 7, 8, 12 to 15 |
| lvt | `components/autocomplete/templates/default.tmpl` and `multi.tmpl`, `e2e/` (a test for this) | 5 |
| docs | `pubsub.md` and `server-push.md` in `content/recipes/`, `api.md`, `uploads.md`, `error-handling.md`, `controller-pattern.md`, `navigate.md`, `server-actions.md` in `content/reference/`, the five demos without a WebSocket | 5 to 9, 14, 15, 19 |

## Assumptions to verify before building

- Before Phase D: the repairs of Phases B and C and the faster save are on this branch. They change `loadFields`, `choose`, `saveFields` and `mount.go`.
- What an app loses if `IsReconnect` is never true after M5i (decision 16), and what the changelog tells it to use.
- The browser suites of handcar and tinkerdown did not run with the new versions. handcar comes from a core that is many versions old.

## Phases

Each phase starts with its audit, and changes this plan before the code. `heavy` is a local command that runs one large job at a time. A measurement of the speed has 10 rounds, in turns with the commit before. It uses the benchmarks `CompositeUpdate_LoopbackWS`, `TopicFanout_FullPipeline` and `TriggerActionFanout` with 1, 10, 100 and 1,000 viewers, on 1 and on 8 processors. The same commit against itself shows the noise first. If a median is more than 5% slower, the phase stops, and the owner decides.

### Phase A: small functions

- [ ] `/simplify` on the diff.
- [ ] All tests of core pass with no changed test, also with `-race`. The browser tests of docs pass.
- [x] The speed, `connmem` and the comparison of 35 cases pass.

What this phase showed: small functions made an update for 1,000 viewers 25% slower, because the garbage collector halves the stack of a waiting loop. A reserve of 3 KB on this stack stops it. A viewer needs 57.9 KB, and 49.9 KB without the reserve. Phase F removes the reserve.

### Phase B: one function

The trial has all causes of a WebSocket except the end of an upload. Step 6 has all causes, and its speed is measured.

Steps, each with its own commit:

1. `TestEachCause` gets the values of this plan, and the status and the headers of each answer over HTTP. New lines: an error and a panic after a redirect, `http.ErrAbortHandler`, and a panic of the guard and of the store. Also an undeclared upload field, a refused file in each mode, the guard for a request with a file, and `OnUpload` that asks for work.
   - Done
2. The reader, `Pong` and the rate limit (decision 2).
   - Done
3. A connection that opens while `Shutdown` runs gets the close message. The folder for each request with files. The comment about the context of `Mount`.
   - Done. A WebSocket counts under a lock, and it looks for a shutdown again after it is in the registry
   - A browser has 5 seconds to answer the close message. Then core closes its connection, but `Shutdown` still waits for an action that runs. Each call of `Shutdown` waits for the end or for its own time limit
   - The folder has a random name, because the name of the session group comes from the cookie of the browser. With a changed cookie, the end of a WebSocket removed any folder of the server. The released versions have this fault
   - Core also removes the files that `net/http` writes for a large form, because `net/http` does not do it for a copy of the request. This is also true if the `Authenticator` reads the form, which only an app without a Proxied upload and without `Dir` permits. If middleware in front of core reads it, the files belong to the middleware
   - A refused file does not end the reading of a form. The action gets all fields, and core skips the files after the refused one. In a trial with today's code, `Submit` ran in place of `save`, or `save` wrote an empty title. This was only in apps with a Proxied upload or an upload with `Dir`. The error of a wrong type has the name of the field, and not `type`. For the other apps, a form without JavaScript still shows no error, and too many files give none. M5f changes this way of the files
   - A form that does not arrive whole runs no action and gives status 400, as rule `m3` says. Today, `Submit` runs without data. The files that already arrived in the folder of the app go. Since the merge of M5a on 2026-12-26, they also go if the guard refuses the action
   - Only the user of the server can open the folder of a request or of a connection. The mode of the file stays, because an app can move the file to a folder that a different program reads
   - The context of `Mount` over a WebSocket ends after the connection, but not while `Mount` runs. The docs now say it
4. The refused start of an upload (decision 8).
   - Done. M5a had already built the answers for the rate limit, for a start that core cannot read and for an empty file
   - Over HTTP, the client took each answer for late if the answer to a later request arrived before it. Without a WebSocket, a form and its file are two requests. The client then loaded the page again, and neither result was visible. So an answer over HTTP now has a number, `order`. For the end of an upload, this number decides which answer is late. Then the client makes the page again from both answers, in the order of core. It asks for the full page only if this fails, because a state that core does not store is not in the full page. For two actions of the user, the old rule stays: core read the data for the first one before the second one changed them. This changes decision 5 of [M4b](m4b.md). Phase E can use the number for its own check
5. One helper for all panics (decision 9).
   - Done, in `panic.go`. A panic of the template becomes an error in `internal/parse`. As a fault of core, it also lost the `Async` of the action, and "Loading" did not end
   - The store can also panic in the sweep that frees the pages of old sessions. In the released versions, this stops the process
   - A `WSConn` of the app has no `recover`: its methods run in the reader and the writer of `internal/session`
6. The one function with the rules of today: first the WebSocket, then uploads and HTTP. `TestEachCause` passes with `phaseB = false`. Then measure the speed.
   - Done, in `run.go`. The table is `causes`, with a line for each cause. `livePage` is the page, and it has no connection over HTTP
   - A method over HTTP can write the answer itself (`ctx.Redirect`). So `run` also says if there is an answer already, and the HTTP handler then makes no update
   - The end of an upload over HTTP was an action in the table: it cleared all errors. Step 7 gives it the row of an upload
   - Over HTTP, the handler picks the copy of the page after the method, because a redirect needs none
   - `TestContextOfEachCause` (new) records what the Context of each cause has. It passes on the code before this step too
   - Speed in 10 pairs: the work of core for an action over a WebSocket takes 12% less time, with 46 allocations in place of 53. With a real connection on the same computer, the difference in time is too small to be sure
   - An action over HTTP takes 7% less time, a push to 100 pages 15% less, and to 1,000 pages 20% less. The two controls have no difference
   - Memory: a viewer of `connmem` needs 0.1 KB more, of approximately 58 KB. The stack stays the same. Phase F can remove the fields that `socket` and `livePage` both have
7. The new rules of decisions 3, 5, 6 and 7, one commit for each. The last one removes `phaseB`.
   - Decision 3 is done. `TestErrorAfterAChangeInPlace`, `TestErrorDoesNotEndAStream` and `TestErrorInOnConnect` (new) prove the parts that `TestEachCause` does not have
   - Decision 5 is done. `TestUnknownAction` and `TestFormWithOneEmptyField` (new) prove the names and the form without JavaScript.
   - Decision 6 is done. `TestErrorOfAnAsync` (new) shows each kind of error of a result, and that a push keeps it
   - Decision 7 is done, and `phaseB` is gone. `TestTemplateErrorOnce`, `TestLoadingEnds`, `TestLoadingAfterAFaultOfCore` and `TestLoadingAfterAPanicOfTheStore` (new) prove it
8. `inspect/stages.json`, `CLAUDE.md`, the docs and the changelog.
   - Done. Four lines of the contract are green now: the value of Action, and the rules `m`, `r` and `t`. On this branch, 44 of 52 lines are green. The red ones are the five of M4b, and the rules `e`, `g` and `s` of the client
   - The record of a method has the full state before and after it, up to 64 KB. A field that the template does not show is in it too, so the comment of `WithInspect` says this
   - `TestRulesOfEachCause` (new) compares the rules of each record with the ones that `TestEachCause` names. It found one line with a wrong name: `OnUpload` asks for work in a form, which is rule `m7` and not `m5`
   - These older tests changed, because records have more in them now: `TestInspectRecordsUpdates`, `TestInspectFailedSend`, `TestInspectServerLines`, `TestRulesReached` and `TestLivePage`
   - These changed only for the new form of a function: `TestInspectRefusal`, `TestChecksInOrder`, `TestChecksNameTheRule`, `TestReplyWaitsForRoom` and the helper `sendUpdate`
   - The reason of rule `r5` has a fixed text and not the error of the method. The user can see the reply, which has the error as before
   - After this step and the merge of Phase C, all tests of core pass with `-race`. The Chrome tests of the visualiser and the browser suite of lvt also pass, with the client of this milestone

Step 1 is first. Step 3 comes after step 2, because both change `socket.open`. Step 4 can run beside them, in its own worktree. Steps 5 to 8 come one after the other. Each step puts the value of the plan in place of its own `changesInPhaseB` lines. The work in client and lvt can run beside all steps, and must be complete before the browser tests.

- [ ] `/simplify` on the diff. It is done from step 7 on.
- [x] `TestEachCause` passes without `phaseB`. Each line names the rule `m` or `r` that it proves. Seven lines have none: a page load for JSON, and a request that fails before its action.
- [ ] `TestM5PongWaitsForASlowAction`, `TestM5PushDropsErrors` and `TestM5TemplateErrorInPush` of the audit fail before the change, and pass after it. The last two do.
- [x] `TestPongDuringSlowAction` and `TestPongFlood` (new), with `-race`: with 0 to 3 waiting clicks, a pong comes at least each 2 seconds. 1,000 pings to a browser that reads nothing do not close the connection. A write that fails leaves the gauge of the send buffer at 0.
- [x] `TestPongDuringManyActions` and `TestLeaveDuringSlowAction` (new): 20 waiting clicks of 0.9 seconds have a pong in each second. If the tab closes or `Shutdown` starts during a slow action with 0 to 5 waiting clicks, the Async of the action starts. The waiting clicks that core can still read run. `TestCloseDuringSlowAction` (new): after `LiveHandler.Close`, none runs.
- [x] `TestRateLimitAfterSlowAction` (new): 41 clicks at 8 in a second during an action of 5.5 seconds all get a good answer. Later, 41 clicks at one moment do not. Of 1,000 clicks at one moment during the slow action, at most 80 pass.
- [x] `TestShutdownDuringOpen`, `TestShutdownWithoutAnswer`, `TestShutdownTwice` and `TestFormFolder` (new): `Shutdown` ends without an error, also if a browser does not answer. A tab that closes removes no file of a form post, and no file stays after the answer. `TestFormWithRefusedFile` (new): the action gets the fields after the file, in each mode over HTTP. Phase D changes the last part for a page with a WebSocket.
- [x] `TestPanicOfTheApp` (new): each call of decision 9 gives one line with a stack, and the next action works. No message to the browser has the value of the panic.
- [x] `TestAsync_ResultWaitsForAFullQueue` passes. "Loading" also ends if the store has a panic at the save of the result (`TestLoadingAfterAPanicOfTheStore`).
- [x] `TestTemplateErrorOnce` (new): 10 events of a stream with a broken template give one message. After a good update, a new error gives one more.
- [x] `TestRefusedUploadStart` (new): each of the four modes shows its reason in `.lvt.UploadError`. A client test sends two files, and one refused entry ends the wait for both and empties the input. The secret text of a presigner is only in the log. An empty list of files gives no panic.
- [x] Client tests: an error message fires `lvt:error` with `code`, `message` and `answers`, and the page stays the same. An update ends the wait for the pong. After `success: false`, `load_more` goes out again after a pause that grows, or when the end of the list comes into view again.
- [x] In Chrome: a refused upload shows its reason at the field. A named form keeps its text after the error. Typing in the autocomplete of lvt does not show "This action does not exist." "Loading" ends after a panic of the page (`TestLoadingEndsAfterAPanicOfThePage` in lvt).
- [ ] Only these older tests change: `TestLvtPending_PerRenderSemantics` (now `TestLvtPending_WhileWorkRuns`), `TestPingIsSubjectToRateLimit`, `TestActionNumber`, `TestActionGuard_UploadStart`, `TestActionGuard_UploadStartOverHTTP`, `TestInspectRecordsUpdates`, `TestLiveHandler_MetricsMoveOnRealTraffic` and `TestHTTPMultipartUpload_FilesAvailableInAction`. The commit names each other one.
- [ ] `go test -run '^$' -bench 'CompositeUpdate$' -benchmem .` gives at most 53 allocations, as today. The trial has 44. Steps 6 to 8 have 46. The speed passes with `heavy --measure`, before step 7 and after it. Phase C has the table of the second one.
- [x] The value of Action and the rules `m`, `r` and `t` are green, and `go test ./inspect -run TestRoadmapTable` passes. A record of a browser with rules of Click is accepted.

### Phase C: stored fields

[m5b-store.md](m5b-store.md) replaced the store of this phase. A store of an app now needs one call for each save, so its `Get` before each `Set` and the slower times below are gone. Some tests have a new name there.

What the audit found:

- Two handlers with one store read the fields of each other today, if the names are the same. The docs never said this, and it also mixes the search of one page into a different one. It ends, and the changelog says so. Such an app needs its own store for a value like the name of the user.
- After this phase, stored fields of an older page are still there when a user comes back. If a browser has several users, the next one can find them. The docs now say how an app ends a session: `store.Delete(ctx, ctx.GroupID())` removes all paths, and the action returns a state without the fields of the user. A tab that is still open stores its own fields again, as today.
- A change over a WebSocket needed a read and a write of the store after the first part of this phase. Before the phase it needed one write. Then each path got a stamp, so core sees without a read that nobody changed it. This makes it one call again for the two stores of core. A store of an app keeps the read and the write until it has the new interface (decision 11). An action without a change, a second load of a page and a new connection need less than today. The first load of a path needs one read more. The table has the numbers.
- If an app changes the type of a field, the whole page starts fresh, as today. The next save replaces the bad entry. The other paths stay.
- During an update of several servers, an older server writes only its own page. The other paths of this session then start fresh.

| Cause | Calls of the store before | Calls now, stores of core | Calls now, store of an app |
|---|---|---|---|
| Load of a page, new path | 1 read, 1 write | 1 read, 1 write | 2 reads, 1 write |
| Load of a page again | 1 read, 1 write | 1 read | 1 read |
| A WebSocket opens | 1 read, 1 write | 1 read | 1 read |
| Action over a WebSocket that changes a stored field | 1 write | 1 write | 1 read, 1 write |
| Action over a WebSocket that changes no stored field | 1 write | none | none |
| Action over HTTP that changes a stored field | 1 read, 1 write | 1 read, 1 write | 2 reads, 1 write |
| Action over HTTP that changes no stored field | 1 read, 1 write | 1 read | 1 read |

A test that counts the calls gave these numbers. A save of a store of core that finds the change of a different tab needs one call more.

An action is as fast as in v0.39.12 or faster, with two exceptions. Both are actions that change a stored field with a store of an app: one whose calls are slow, and one with many paths that have large fields. The table has the medians in microseconds. All versions ran in turns with `heavy --measure`, 22 rounds of 200 actions. "Joined" is the code that has both parts of Phase C and the repairs. "Control" is a second build of v0.39.12, and it shows the noise.

| Action | Fields | v0.39.12 | Control | Before Phase C | Joined | Joined against v0.39.12 |
|---|---|---|---|---|---|---|
| WebSocket with a change, Redis | 1 path, 5 bytes | 366 | -6% | 306 | 315 | -11% |
| | 1 path, 5 KB | 419 | 0% | 376 | 384 | -7% |
| | 20 paths, 5 bytes | 348 | 0% | 319 | 335 | -8% |
| | 20 paths, 5 KB | 424 | -3% | 375 | 386 | -8% |
| WebSocket without a change, Redis | 1 path, 5 bytes | 365 | -2% | 306 | 141 | -61% |
| HTTP with a change, Redis | 1 path, 5 bytes | 374 | +6% | 366 | 385 | +5% |
| | 1 path, 5 KB | 503 | -3% | 458 | 485 | -3% |
| | 20 paths, 5 bytes | 397 | -2% | 363 | 392 | -2% |
| | 20 paths, 5 KB | 500 | -2% | 470 | 533 | +4% |
| HTTP without a change, Redis | 1 path, 5 bytes | 388 | +2% | 376 | 225 | -42% |
| WebSocket with a change, memory | 1 path, 5 bytes | 161 | +17% | 153 | 158 | +3% |
| | 20 paths, 5 KB | 215 | +1% | 192 | 187 | -15% |
| HTTP with a change, memory | 1 path, 5 bytes | 58 | -6% | 37 | 41 | -26% |
| | 20 paths, 5 KB | 112 | -2% | 98 | 93 | -18% |
| WebSocket with a change, store of an app | 1 path, 5 bytes | 172 | 0% | 142 | 157 | -10% |
| | 20 paths, 5 KB | 208 | +4% | 193 | 272 | **+33%** |
| HTTP with a change, store of an app | 1 path, 5 bytes | 42 | -3% | 32 | 41 | -9% |
| | 1 path, 5 KB | 97 | 0% | 90 | 107 | +9% |
| | 20 paths, 5 KB | 102 | 0% | 90 | 161 | **+60%** |
| WebSocket with a change, store with 1 ms for each call | 1 path, 5 bytes | 1457 | 0% | 1425 | 2608 | **+79%** |
| HTTP with a change, store with 1 ms for each call | 1 path, 5 bytes | 2518 | 0% | 2500 | 3662 | **+45%** |

Each percentage is the median of the differences in each round, so it can differ from the difference of two medians.

- **HTTP with a small change in Redis:** four runs gave between -2% and +5% for one path of 5 bytes. The longest one had 87 rounds and gave +1%, with -1% for the control. So it is as fast as v0.39.12. It needs 13 to 64 µs more than before Phase C. 14 µs of this are in Redis: the script needs 22 µs, and the transaction of before needed 8 µs. A script that only compares and writes is not faster.
- **HTTP with one path of 5 KB, store of an app:** this run gave +9%. A longer run with 51 rounds of 2,000 actions gave +1%, and +2% for the control. So it is as fast as before.
- **The save alone** needs more time than in v0.39.12 with a small state: 0.5 µs more in memory, 3 µs more in a store of an app, and 16 µs more in Redis. With 5 KB in memory, it needs 4 µs less. Other parts of an action got faster in Phases A and B, so the whole action is not slower.
- **A store of an app with 20 paths of 5 KB** needs 60 µs more. Core gives `Set` one value with the fields of all paths, here 72 KB. This one buffer is 92% of the memory of the save. The store can keep it, so core must make a new one each time. v0.39.12 stored one path and lost the others. A lower limit than 64 KB for the older paths (`maxOlderFields`) makes this cheaper, and more paths then start fresh. The owner decides.
- **The `Get` before each `Set`** cannot go in a store of an app. The interface has no compare. Without the read, a save removes the changes of a different server, and it brings back fields after a `Delete` in an action. If a store needs 1 ms for a call, this read adds 1 ms to each action that changes a stored field. An action without such a change needs one call less than before. Only a new method in `SessionStore` can end this, and the owner decides.
- **Two paths in turns:** two tabs on two paths of one session can click in turns. Each save then moves the page that was used last to its own field. In an earlier run, this needed 119 µs in place of 84 µs. With 200 KB in each page, it needed 2.6 ms in place of 1.4 ms (decision 11b).

100 users of one group who click at the same moment over HTTP get their answers as fast as in v0.39.12 or faster, except with a slow store. This table has milliseconds, with 20 rounds.

| Store | Fields | v0.39.12 | Control | Before Phase C | Before the parts were joined | Joined | Joined against v0.39.12 |
|---|---|---|---|---|---|---|---|
| Redis | 1 path, 5 bytes | 10.6 | -3% | 6.9 | 28.9 | 8.2 | -23% |
| Redis | 1 path, 5 KB | 13.0 | -3% | 9.9 | 41.3 | 10.7 | -20% |
| Redis | 20 paths, 5 bytes | 10.3 | 0% | 6.6 | 32.9 | 10.1 | -4% |
| Redis | 20 paths, 5 KB | 13.2 | -4% | 10.1 | 43.3 | 13.3 | -5% |
| Memory | 1 path, 5 KB | 9.4 | +2% | 7.3 | 9.7 | 9.7 | -5% |
| Store of an app | 1 path, 5 KB | 9.1 | -7% | 5.4 | 8.5 | 7.4 | -18% |
| Store with 1 ms for each call | 1 path, 5 bytes | 10.3 | +1% | 6.4 | not measured | 11.1 | **+8%** |

- Before Phase C, each save wrote all fields of its tab, so it removed the changes of others in other fields. Now these changes stay, and this work needs the time.
- The queue of m5b gave Redis one save after the other, so 100 users waited three times as long. Decision 10 has the repair.
- In a batch, core parsed the page again for each save. With 5 KB this made 100 users 18% slower than v0.39.12. Now a page keeps its parsed fields until the batch ends.

The next table is from before the two parts of the save were joined. It compares `035999ed`, the end of step 7, with the commit before step 7 and with v0.39.12. It has the medians of 10 rounds in turns, with `heavy --measure` on 8 processors. "Control" is the commit before step 7 against itself. Each round is an action or a push over a WebSocket, up to the message that the browser gets.

| Benchmark | Before step 7 | Control | v0.39.12 | `035999ed` |
|---|---|---|---|---|
| `CompositeUpdate_LoopbackWS` | 127 µs | -1% | +15% | +2% |
| `TopicFanout_FullPipeline`, 1 viewer | 45 µs | -3% | +65% | +2% |
| `TopicFanout_FullPipeline`, 10 viewers | 142 µs | -2% | +30% | +2% |
| `TopicFanout_FullPipeline`, 100 viewers | 457 µs | -3% | +70% | -7% |
| `TopicFanout_FullPipeline`, 1,000 viewers | 3,420 µs | -2% | +96% | +3% |
| `TriggerActionFanout`, 1 viewer | 16 µs | -2% | +63% | +2% |
| `TriggerActionFanout`, 10 viewers | 124 µs | -4% | +35% | 0% |
| `TriggerActionFanout`, 100 viewers | 424 µs | +1% | +62% | +1% |
| `TriggerActionFanout`, 1,000 viewers | 3,189 µs | +1% | +86% | 0% |
| Action that saves, memory, small state | 19.3 µs | 0% | +48% | **+13%** |
| Action that saves, memory, 8 KB | 53 µs | +2% | +18% | -7% |
| Action that saves, store of an app, small state | 19.8 µs | -3% | +42% | **+25%** |
| Action that saves, store of an app, 8 KB | 54 µs | 0% | +15% | **+15%** |
| Action that saves, Redis, small state | 274 µs | -3% | +5% | +6% |
| Action that saves, Redis, 8 KB | 353 µs | -3% | +2% | +2% |

- Four saves are more than 5% slower than before step 7, by 2.5 to 16 µs. Compared with v0.39.12, the two with a small state in memory are 12 to 23% faster, and the other two are as fast.
- With the memory store, the save itself needs approximately 1 µs more. Core makes a hash of each field and compares the page in the store, so that no tab writes over a different one. On one processor the action is 5 to 8% slower, and on 2 to 8 processors 10 to 13%. The rest has no clear cause. The profile shows more time to wake threads.
- A store of an app gets one `Get` before each `Set`. The store in this test is in the memory of the process.
- With Redis, the difference is the script, as above.
- The first form of the save queue was slower. The memory store now needs no queue, a save that is alone needs no timer, and core copies the JSON one time less.

- [x] `/simplify` on the diff. It took out a function with one caller and one copy of the JSON.
- [x] After the two parts were joined, all tests of core pass with `-race`, and all browser tests of lvt pass.
- [x] `TestM5OldValueOfAnotherTab` and `TestM5OtherPathDropsStoredFields` pass, with each store and with `-race`.
- [x] Two POST requests at the same moment that change two different fields keep both changes (`TestTwoPostsKeepBothFields`). Without the turn, the test fails.
- [x] A store in the old form gives its data to the first path that reads it (`TestStoredFields_OldForm`).
- [x] The released v0.39.12 read a value in the new form and changed it, and this version read the result. `TestStoredFields_StepBack` keeps the reader of the old version.
- [x] Fields that one action clears stay clear, and a tab that is open after the end of a session saves all its fields (`TestStoredFields_Clear`, `TestStoredFields_LostSession`).
- [x] A store of an app that changes the form of the JSON causes no save and no old value (`TestStoredFields_FormOfAMap`).
- [x] After a sign-out in an action, no path has a field of the user, over HTTP and over the WebSocket (`TestStoredFields_SignOut`).
- [x] A failed read of Redis removes no path (`TestStoredFields_FailedRead`, `TestStoredFields_BrowserLeaves`).
- [x] The limits hold (`TestStoredFields_Limits`), and a value with any bytes causes no panic (`FuzzStoredValue`, 25 seconds).
- [x] A save is one call to Redis, also with 20 paths, after a load of a page and for a large state. An HTTP action needs two (`TestStoredFields_Calls`). A store of an app has a read and a write (`TestStoredFields_CallsOfAnAppStore`).
- [x] Two servers that save one session at the same moment keep both changes (`TestStoredFields_TwoServers`, `TestStoredFields_ManyAtTheSameTime`).
- [x] They also do after a fault of the network (`TestStoredFields_FaultOfTheNetwork`), and for a save that needs `WATCH` (`TestStoredFields_TwoServersWithoutTheScript`).
- [x] A lost answer stores a change one time (`TestStoredFields_LostAnswer`). If a save fails and the store has the change, the user can take it back (`TestStoredFields_UnknownResult`).
- [x] If Redis refuses the script, each guarantee holds on one server (`TestStoredFields_NoScripts`, and `TestStoredFields_RefusedCommands` with users of a real Redis, one of them with only the rights that v0.39.12 needs).
- [x] An error that ends by itself does not stop the scripts (`TestStoredFields_ErrorsThatPass` with a real Redis that is busy, full or read-only, and `TestFaultOf`).
- [x] If Redis gives no answer, one tab of a session tries, and the others do not wait longer (`TestStoredFields_NoAnswer`).
- [x] An open tab does not write an old value over an edit that the app made with `Get` and `Set` (`TestStoredFields_EditOfTheApp`).
- [x] A click without a change keeps a session with a short time to live (`TestStoredFields_ShortTTL`), and no key in Redis stays for ever (`TestStoredFields_LostScript`).
- [x] A page that lost its fields in Redis gets them again (`TestStoredFields_MissingFields`).
- [x] If the store goes back to older data, an open tab gives its fields back, and it writes over no later change (`TestStoredFields_OlderStore`, `TestNewStamp`).
- [x] The script and `storedValue.put` give the same result for random saves, in miniredis and in a real Redis (`TestSwapScript`). It also runs through the clients for a Cluster and a Ring (`TestStoredFields_ClusterAndRing`).
- [x] A type of an app that contains a store of core gets each `Get` and `Set` (`TestStoredFields_StoreInAStore`).
- [x] 100 saves of one group at the same moment call a store of an app at most four times (`TestSave_ManyUsersOfOneGroup`). A call that hangs stops only its own save (`TestSave_StoreHangs`, `TestSave_TakenByOneThatHangs`). Without the repair, each of these tests did not end.
- [x] A store with a limit for the size still saves each click (`TestSave_LimitOfTheStore`). A late answer of the store removes no change (`TestSave_LateStore`). After one failed read, the fields stay (`TestSave_AfterAFailedLoad`). A sync with a value in the old form works (`TestTabSync_OldForm`). Each of them fails without its repair.
- [x] 100 users of one group that click at the same moment need at most 3 calls to Redis for one path, and 21 for 10 paths (`TestSave_ManyUsersInRedis`). The pages go at the same time (`TestSave_PagesAtTheSameTime`).
- [x] Saves that go together lose no change if the session ended or if a different server saves in between (`TestSave_TogetherAfterTheEndOfTheSession`, `TestSave_TogetherWithWatch`).
- [x] Only one save of a session uses a store of an app, and a different session does not wait (`TestSaveQueue`, `TestSaveQueue_TwoStores`). A save goes on if its browser leaves (`TestSaveQueue_BrowserLeaves`).
- [x] An error goes only to the saves that wait for it (`TestSave_ErrorsThatAreNotShared`). After a call that hung, the tab saves again (`TestSave_TabGoesOnAfterAHang`).
- [x] A store that takes a value and gives an error does not lose the other paths (`TestSave_UnknownResultIsNoLimit`). If the store takes only one of two paths, the tab of the other one saves again (`TestSave_LimitOfTheStoreForTwoPaths`).
- [x] A save that takes others with it goes on if its own browser leaves (`TestSaveQueue_FirstBrowserLeaves`). The memory store keeps no memory of a save (`TestSave_MemoryStoreHasACopy`).
- [x] After the end of a session, no tab brings back the fields of a different tab (`TestSave_LoadBetweenTheTwoWritesOfANewSession`).
- [x] After a panic of the store, or if the browser leaves, core calls the store no second time (`TestSave_CallsAfterAFault`). If core itself has a panic, the saves that go with it give an error (`TestSave_PanicOfCore`). A save with `WATCH` that cannot read writes nothing (`TestSave_FailedReadWithWatch`).
- [x] Each repair of both parts was undone alone in a copy, and a test failed for each. Two rules have no such test, because they only save time: `sum` in `knownFields` and `raw` in `storedPage`.
- [x] A value that an older version wrote in the meantime counts, and v0.39.12 read and changed a session of this version in a real Redis (`TestStoredFields_OldVersionInRedis`).

### Phase D: the page id

What the audit found. A test on the branch ran for the first two points, and the attack on Phase C ran the third:

- The JSON request for the first tree has `IsInitialMount`, so `Mount` counts one page load two times. This stays as in v0.39.12 (decision 16).
- `Mount` sees each parameter in the address of the WebSocket. So the client sends the name only to a core that gave one. Client 0.39.8 ignores the new attribute and the new field, so the number `wire` stays.
- An upload beside the WebSocket saved a value. The user then emptied the field, and a reload showed the value of the upload again.
- The WebSocket of the client keeps one address for ever, so an automatic reconnect never sends a new id (read).

Steps. Steps 1 and 4 need the client too:

1. The name and the id in the HTML, the first messages, the address and the header. `Mount` and the authenticator do not see them.
2. The name decides about the stored fields and the tab sync, and `Referer` helps a form without JavaScript.
3. `IsInitialMount`, `IsNewConnect` and `IsReconnect` have the meaning of v0.39.12 (decision 16). A test compares each way to connect with that version.
4. An action with files runs in the turn of the WebSocket.
5. The progress goes to one tab and closes none. The files stay until the WebSocket closes.
6. The tab sync tells an open tab what its own upload changed on a different server. Today, `beginTabSync` and `persist` send nothing if no field with `sync` changed. So this message needs its own condition. The tab that takes it has the same user, name and id.

Criteria:

- [x] `/simplify` on the diff.
- [x] `TestPageToken` (new): the first page has the name, and the first message has the name and the id, over both transports. A request without a name gets no `page`. `Mount`, the authenticator and `ctx.ConnectRequest` see neither, and `?q=a%2Fb&q=c` stays as it is. A long, a broken and a foreign value count as none. After a POST with a redirect, the GET of the new page does not use the name of the old one.
- [x] `TestPageName_FixedAddress` (new), with and without `http.StripPrefix`: a WebSocket at `/ws`, and one at an address that is also a page, load and save the fields of their page. This is also true if it connects before the first page load, with an empty store and with a store in the old form (`TestPageName_BeforeFirstPageLoad`).
- [x] `TestPageName_Sync` (new): two tabs of one page with the WebSocket at `/ws` follow each other, also after a POST. A tab of a different page does not.
- [x] `TestPageName_FormWithoutJavaScript` (new): a form on `/edit` that posts to `/` uses the fields of `/edit`. A `Referer` of a different origin or of an unknown page changes nothing.
- [x] `TestStoredFields_OtherAddress` and `TestStoredFields_TabsAfterRestart` pass without a change. They have no name, as client 0.39.8.
- [x] `TestM5FileBesideSocket` and `TestM5FileBesideSocketPage` pass. The same test reads the store after the click: an emptied field stays empty. So the last click also wins if it gives a field the value that the WebSocket had before the file.
- [x] `TestProgressClosesNoTab` (new): the progress of a file goes only to its own tab. If the queue of a page is full, core drops the message, and the connection stays open.
- [x] `TestEachCause`, action over HTTP beside a WebSocket: the page has no old errors, and gets no own Publish and no own tab sync. A click after it keeps both changes. A new line has the same action without a number, and it stays as today.
- [x] `TestClickDuringUpload` (new), with and without a WebSocket and with `-race`: while a body or `OnUpload` waits, an action of the same page gets its answer. Then the action with the file runs on the data of this click.
- [x] If the store goes back to older data while a body arrives, the action runs on the newer data (`TestFileWithAnOlderStore`). A tab that follows a sync does the same (`TestTabSync_OlderStore`, `TestTabSync_UnknownStamp`). The first two tests failed before the repair. A field that `Mount` changed stays (`TestFileAfterMount`).
- [x] A page takes no fields of a different page, and the answer to a form names the page whose fields it used (`TestPageName_NoFieldsOfAnotherPage`). After such a form, the open tabs follow (`TestPageName_SyncAfterAForm`). If a page has two WebSockets, the newer one gets the update (`TestPostedFileOnTheNewerSocket`). Without its rule, each test fails.
- [x] `TestFileActionEnds` (new), with `-race`: the WebSocket closes before the body ends, during the wait and during the method. The method runs one time or never, and each request gets an answer. The same for `Shutdown`, `ctx.Redirect` and a panic. If the browser goes away after the whole body arrived, the method still runs (`TestPostedReload`), but not after `handler.Close` (`TestPostedWhileAnotherTab`). A click that waits when the browser closes the tab still counts.
- [x] `TestPostedFileStays` (new): a file without `Dir` stays while its page shows it, also if a different tab closes. It goes with the next posted action, also a refused one, and with the WebSocket. An `Async` can still read the file of its action after the next form. Without a WebSocket, the file goes with the answer. `uploads.md` and the changelog say this.
- [x] `TestPostedTwice` (new): a second request with the same number runs nothing and leaves no file. It gets the same status, also after a redirect, a refusal and a panic. The same number to a different address runs. After a 307 or 308, each step runs one time, also if only the query changes or the address is the same (`TestPostedTo307`). A second request gets the same 307 (`TestPostedTwiceTo307`).
- [x] `TestPlaceOfAPostedUpdate` (new): the answer has the changes and its place, and the WebSocket gets the marker. A click after it counts one more. A client without the id of its page gets no place.
- [x] `TestFormOnANewSocket` (new): the page connects again before the end of the body, during the method, after it, and two times. The new connection shows the fields without a tag, the errors, the flash and the file. A later action counts. A different user and a closed page get nothing.
- [x] `TestPhotoBesideAClick` (new): a form with a file changes a row beside a slow click: in the same list, a new list, a list of pointers, a pointer, a map and a text. The click changes nothing, only copies the list, or changes the same list. It ends before or after the form. `Mount` loads the rows, keeps them, or does nothing. The page shows both changes, also after one more click. Each rule was undone one at a time, and a test failed for each.
- [x] `TestPhotoWhenMountFails`, `TestPhotoOnANewSocket`, `TestSharedMapBesideAClick`, `TestFormBesideAClickSharesNoList` and `TestFormBesideAClickReadsTheStore` (new): `Mount` fails two times, the WebSocket breaks, and middleware commits late. The form shares no list with the click, and a stored number comes from the store.
- [x] `TestPhotoInChrome` (new, in `e2e/inspect`): the same in Chrome, with a list that starts empty, one directly in the body and one beside a heading.
- [x] `TestFileFormInChrome` (new, in `e2e/inspect`): a dead WebSocket, a new one during the method, a stopped request, a reload, a slow answer, and three redirects. Before the repairs, six of its eight parts failed.
- [x] `TestRightInMount` (new), with one and two servers: `Mount` or `BeforeMount` refuses a form with a file, a form with `Dir`, a Proxied form and the end of a Direct upload. Nothing runs, no file stays, and the answer is the one of a page load. It failed before the repair. `TestRightInMount_Allowed`: a person with the right sends the form, and nothing of this `Mount` comes to the page.
- [x] `TestRefusedFileFormInChrome` (new, in `e2e/inspect`): a small file, one of 3 MB and one of 30 MB. The form opens again with its text and without `lvt:success`, or the browser loads the page of the redirect.
- [x] `TestAnswerBeforeTheBody` and `TestReadRest` (new): a client sends 32 MB and reads the answer only then. It gets each early answer of core: the origin, the login, `Mount`, the guard and the size limits. Middleware without `Unwrap` changes nothing. A client that sends nothing or never stops holds core for the time limit only. Without the repair, each early answer fails, also in v0.39.12.
- [x] `TestPostedRequestEnds` (new): the request ends before the method. The update comes over the WebSocket, one time.
- [x] `TestPingAsksForAPost` and `TestPostedFullPage` (new): the pong says if the server has the action. The full page comes over a POST, and says so if the page has no WebSocket.
- [x] `TestChangedPlaces` (new): the places that a marker names, for a text, a list, a full page, a title and a reset.
- [x] `TestPostedFileWriteTimeout` (new): with a `WriteTimeout` of 0.3 seconds, a file that waits 0.6 seconds gets its answer. The next request on this connection also works. If the page closes during the wait, the method runs over HTTP, and the limit starts after it (`TestPostedFileWriteTimeoutAfterWait`).
- [x] `TestPostedContext` (new): the method sees the values of its request, also after the time limit of the request. Its `Async` and the result see those of the WebSocket.
- [x] `TestPostedFileIsWhole` (new): a limit ends the request in the middle of the body. The method gets the whole file, or it does not run. With and without a `Content-Length`, and for an older client.
- [x] `TestPostedFlash` (new): the flash of a form with a file goes away with the next one, also with a refused one. A click keeps it, as today.
- [x] `TestLastPushArrives`, `TestEnqueueDispatch_LastCallArrives`, `_LimitOfNames` and `_HeldAtClose` (new): a method calls `TriggerAction` 50 times. The last value arrives, after a click and after a form with a file. Many names do not fill the memory, and a closed page keeps no goroutine.
- [x] `TestRedirectOfClient` (new): the address of a different page comes in a header with the status 204, and the cookie has the flash. A second request gets the same. An older client gets 303.
- [x] `TestPostedToOwnPage`, `TestPostedToOwnPageAsLoaded`, `TestPostedToOwnPageByBrowser` and `TestPostedToOwnPageOfOnConnect` (new): after a redirect to its own page, the page shows what a new load shows, for each kind of `Mount`. The next click and an `Async` from before are right too. With a cookie, with an error of `Mount` or with `OnConnect`, the browser loads the page, and the work of the method starts one time.
- [x] `TestEndSession_OwnPageAfterAFile`, `_WhileAFileWaits`, `_FileOnANewSocket`, `_NoTakeover` and `_FilesOfStoppedWork` (new): a form with a file and the end of a session, with each store. No old field is in the store, on the page or on a new WebSocket.
- [x] `TestFile_StoreRefusesItsSave` and `_StoreRefusesItsSaveWithoutASocket` (new): the session ends on a different server while the method works. The browser gets the answer first, and then the page closes.
- [x] `TestPostedToOwnPage_AfterAnEndElsewhere` and `_MountFails` (new): after a redirect to its own page, the next save counts. If `Mount` fails there, the page has its data as before.
- [x] `TestTabSync_OtherAddress` and `TestEndSession_WhileAPageOpens` (new): rules at the joined places that had no test. 28 rules there were undone one at a time, and for each one a test failed.
- [x] `TestFile_AnotherTabSavesMeanwhile` (new): the store refuses the first save of the form, because a different tab changed the record. The form ends last, so the store has all its fields, also on a new WebSocket.
- [x] `TestStoredFields_OfOneTab` and `_OfOneTabAtTheSameTime` (new): two tabs change different `lvt:"persist"` fields that belong together. A reload shows the fields of the tab that saved last, with each store and with two servers. A `lvt:"persist,sync"` field keeps its newest value
- [x] `TestTabSync_FieldsOfOneTabGoTogether` (new): the same over two WebSockets, with a tab sync between the saves
- [x] `TestEndSession_FileFormInChrome` (new, in `e2e/inspect`): a form with a file signs out and shows its own page, with and without a new cookie. The page does not load again, and the other tab does.
- [x] `TestSignedAddressInChrome` (new, in `e2e/inspect`): middleware signs the whole query. A click and a form with a file work, with and without a WebSocket. A page without this check makes the same requests as before. Four tests in `tests/page-token.test.ts` of the client check the second try.
- [x] `TestPostedFormReadBefore` (new): middleware reads the form, and then closes the body or takes it away. The action runs.
- [x] `TestFileAfterLinkWithToken` (new): with an old `lvt-page` in the address of a link, core uses the one of the page, which is the last.
- [x] `TestFileOnAnotherServer` (new), with two handlers, one store and one broadcaster: the action works, and the HTML shows its result. The open tab knows the value, so a click can empty it. A tab with a different id does not get a field without `sync`.
- [x] `TestPageOfAnotherUser` (new): a different user in the same session group who sends the name and the id gets nothing of the page. A link from `/a` to `/b` on the same handler gives `/b` no data of `/a`.
- [x] Client tests in `tests/page-token.test.ts` (new): a 204 before and after its update, a WebSocket that closes between the two, and a refused file. The form opens each time. If the socket closes and the action worked, the form ends with success. A socket that brings nothing for 5 seconds after the 204 is replaced, and one that brings a pong stays. After a link, the name is the new one and the id is gone. After a redirect of the JSON GET, `lvt-page` is not in the address bar. A request to a different origin does not have the headers.
- [x] Client 0.39.8 with this core, and this client with core v0.39.12: a click, an upload, a link, a break and a reload work as with the released pair. `TestPageIDInChrome` in `e2e/inspect` (new) ran with each of the four pairs. With core v0.39.12, the test had one other expected value: that core keeps the stored fields of one path only.
- [x] `TestConnectKind` (new): the kind of each `Mount`. The cases are a page load, a reload, a break, a restart with the memory store, a second path, and a page without a WebSocket. Each case runs with and without stored fields, and with and without the page id. The same file also ran on v0.39.12. Six cases have a different value there, and the test names it.
- [x] `TestConnectKind_LoadsData` (new): the four apps of the attack that use the helpers as the docs say. Each of them failed with the meaning of 2026-12-25, and passes on v0.39.12.
- [x] In Chrome (`TestPageIDInChrome`), with this client and with client 0.39.8: a page load, a reload and a link have `IsInitialMount` and then `IsReconnect`, because the page load stored a field. After the network stops for 5 seconds, the new connection has `IsReconnect`. Core v0.39.12 gives the same.
- [x] `TestE2E_IsReconnect_ReflectsStateRestoration` of lvt passes without a change.
- [x] The speed of a click, a page load and a new connection does not get worse, with `heavy --measure`. Compared with v0.39.12, each one is faster.

What the work taught:

- Two attacks on forms with a file found 14 faults, and two trials compared the repairs. The answer over HTTP brings the update again, as in v0.39.12, but only with the changes and at its place on the WebSocket.
- With client 0.39.8, fewer forms end in the test of the trial with random updates: 48 of 73, and 69 of 79 with core v0.39.12. This is no fault of core. In 33 of the 69, a push ended the form with a false success, because each push had `meta`. With its own answer or that of a click, 14 forms ended in v0.39.12, and 48 to 50 do now.
- The template must also show the files of an action that came over HTTP. They are not in the upload registry of the WebSocket. So `showPosted` gives them to the template until the user chooses new ones (`TestPostedFileOnThePage`).
- After a panic with `http.ErrAbortHandler`, the page can be changed in part. So the next update has the full page.
- An action over HTTP that redirects to a different origin now needs its permission for `X-Lvt-Page`, because `fetch` sends the header again. Before, a target with permission for credentials was sufficient.
- An attack found 15 faults in the code of this phase. Seven of them, and the folders without a limit, are repaired here, each with a test that failed before. Two are in "Known gaps". The other six came from the approved decisions 13 and 16. The owner then changed decision 16, and those faults are gone. For decision 13, the changelog says what an app must change.
- The `Context` of an action still had its HTTP response after the request ended. So an `Async` could write a cookie that nobody gets. Now it gets `ErrNoHTTPContext`, as after a click over a WebSocket.
- `net/http` sees that a browser goes away only after the end of the body. The parser of a form stops before it. So core now reads the end first. Without it, the result was a different one in 1 of 10 tries of `TestFileActionEnds`.

The speed of the joined code. Medians of 3 rounds in turns in microseconds, with `heavy --measure`, over real connections, with 20 rows and stored fields of 50 bytes. The first number is with 1 processor, the second one with 8.

| Way | v0.39.12 | Phase C | Now |
|---|---|---|---|
| Click, memory | 235, 446 | 137, 265 | 144, 275 |
| Click, Redis | 499, 815 | 402, 576 | 399, 566 |
| First load, memory | 354, 680 | 202, 400 | 208, 406 |
| First load, Redis | 1,008, 1,717 | 609, 1,143 | 612, 1,154 |
| Load again, memory | 327, 647 | 165, 356 | 177, 357 |
| Load again, Redis | 811, 1,383 | 413, 712 | 409, 781 |
| New WebSocket, memory | 680, 1,103 | 583, 819 | 559, 839 |
| New WebSocket, Redis | 1,335, 1,955 | 877, 1,230 | 829, 1,173 |
| Form without a file, memory | 322, 624 | 224, 463 | 241, 489 |
| Form without a file, Redis | 804, 1,415 | 690, 1,207 | 700, 1,207 |
| Form with a file beside a WebSocket, memory | 607, 994 | 744, 1,135 | 513, 912 |
| Form with a file beside a WebSocket, Redis | 1,179, 1,781 | 1,326, 1,960 | 1,000, 1,465 |
| Form with a file without a WebSocket, memory | 580, 1,071 | 682, 1,182 | 468, 916 |
| Form with a file without a WebSocket, Redis | 1,196, 1,782 | 1,415, 1,920 | 1,088, 1,754 |
| Push to 1 viewer | 222, 406 | 127, 252 | 126, 258 |
| Push to 100 viewers | 32,877, 6,907 | 14,259, 2,851 | 14,354, 2,574 |
| Push to 1,000 viewers | 327,396, 56,376 | 162,043, 26,237 | 160,346, 26,732 |

- No way is slower than in v0.39.12, also not with stored fields of 8 KB. The smallest gain is 2%, for a form with a file without a WebSocket, with Redis and 8 processors.
- **A form with a file was up to 23% slower than in v0.39.12, already in Phase C.** Each request made two folders, one in the other, and removed them. This was 30% of its time. Now the folder of a request has the files directly in it, and core first removes the files that it knows. So the form needs fewer calls of the disk, and its file opens one time and not two times. Each request still has its own folder (decision 13 of [m5a.md](m5a.md))
  - alternative: all files in one folder | because: a file that the app makes beside `TempPath` then stays for ever
- "Load again" with Redis and 8 processors is 10% to 14% slower than in Phase C, with 1% to 6% more work for the processor. [m5b-store.md](m5b-store.md#speed) has the cause. A few other ways were 5% to 8% slower in some runs. Runs of 20,000 requests gave +2% for a form without a file and -1% for "load again".

### Phase E: one copy for each tab

This phase has two parts, so that core does not wait for the client:

- **E1, core, can start now:** the copy for each tab with its limit and its numbers. Also `Mount` after the body, the number of each action, and the work of an `Async` in the request. Tests in Go send the requests. The page with "Loading" on plain `http` is a part of it, with its trial first ([M5h](m5h.md), decision 11).
- **E2, after M5d Phase C:** the client sends `X-Lvt-Shows` and `X-Lvt-N`, and asks for the full page after a gap. The tests in Chrome belong here. M5d Phase E needs both parts.

- [ ] `/simplify` on the diff.
- [x] `TestM5TwoTabsHTTP` and `TestM5LostSmallAnswer` pass, and `TestM5AsyncOverHTTP` in a form with one answer: it has the result, and no "Loading". After a lost answer, 0 of 40 pages are wrong.
- [x] `TestAsyncAfterTheWriteLimit` (new): the result still comes with a `WriteTimeout` shorter than the work. Without `Unwrap`, the log has one warning.
- [x] `TestShutdownDuringAsyncOverHTTP` (new): `Shutdown` ends the work, and the page shows the error of the app and no "Loading". `TestWorkWithoutABrowser` and `TestSignOutDuringAsyncOverHTTP` (new): the work also ends without a browser and at a sign-out.
- [x] `TestNoSecondRun` (new) in Chrome, with a small test client that sends the number (E2 brings the real one): the connection closes during the method, or the write limit is shorter than the method. With HTTP/1.1 and HTTP/2, each click runs one time, and the page gets the result. The same is so for the work of an `Async`. Without the number, the method runs two times.
- [x] `TestRepeatedAction` (new) and the other tests in `kept_answers_test.go`, on both transports: an action with an error, a panic, a redirect, a cookie and a file. A repeat gets the same answer, waits for a slow method, and runs again after one minute. `TestSlowActionAfterTheWriteLimit` (new), with HTTP/1.1 and HTTP/2: the answer arrives after a method that is longer than the `WriteTimeout`.
- [x] `TestStateAfterBody` (new), without a WebSocket: a click changes a value in the database during the upload. The action with the file then sees the new value, because `Mount` ran after the body. `TestMountRefusesBeforeTheBody` (new): `OnUpload` never runs for a person whom `Mount` refuses.
- [x] With 1,000 rows and one changed row, the answer over HTTP has the same tree as the answer over the WebSocket (`TestOneRowOverHTTPAndWebSocket`).
- [x] `TestServersWithDifferentClocks` (new): a tab shows each answer of two servers whose clocks differ by one hour, and after a restart with a clock that is behind. `Mount` runs one time for each click.
- [x] `TestTwoServersNeverGiveOneNumber`, `TestWrongNumberOfABrowser` and `TestForgottenTabKnowsItsNewestAnswer` (new): no wrong number of a browser stops its tab or changes a different one.
- [x] `TestCopiesHaveALimit` and `TestKeptAnswersHaveALimit` (new): 100,000 browsers without a cookie keep at most 64 MB of copies and answers. One browser with many page names does not push out the others. A tab without a copy gets a full page, and then small answers again.
- [x] A person who loses the rights in `Mount` gets no more data with the next action (`TestLostRightOverHTTP`).
- [ ] The trial for plain `http`: what Firefox, the engine of Safari and known robots send with a page load. If a known robot then gets "Loading" in place of the data, core stays as it is. If not, `TestSlowPageOnPlainHTTP` (new) in Chrome: the page shows at once, and the work runs one time. The page then also has `Upgrade-Insecure-Requests` in `Vary`.
- [x] A slow action and a fast one in the same tab: the fast one gets its answer first, and the page is correct after both (`TestSlowAndFastActionOverHTTP`, `TestClickDuringTheWork`).
- [x] One list of actions gives the same errors and the same `success` on both transports (`TestSameResultOnBothTransports`). The test does not compare the number or the fields, because without a WebSocket each action starts from `Mount`. A guard with `ErrNotFound` gives status 404 over HTTP and an error over the WebSocket.

### Phase F: the memory

Built so far (2026-12-29): the two buffers of `net/http` are free after the upgrade, and the copy of the first request is made only when needed. 1,000 pages without streams need 39.1 KB each after 5 updates, and 48.6 KB before. With two streams they need 50.7 KB, and 60.0 KB before.

Built too (2026-12-29): shared workers run the pages and write the messages, and the handler of `net/http` reads. A page needs 21.9 KB before the first update and 22.5 KB after 5, with or without two streams.

The push to 1,000 pages was slower after the first commit because Go collects when the heap has doubled. With the same number of collections, it is not slower. A CPU profile shows the same share for the collector then.

Speed against the code before Phase F, on a rented computer, runs in turns:

- Push to 1,000 pages: with `GOGC=100`, 8% to 12% slower, on 1 and 8 processors. With `GOGC=230`, which gives fewer collections than before, it is faster.
- Push to 100 pages on 1 processor: 5% slower with `GOGC=100`, not slower with `GOGC=160`.
- Push to 1 page and a click over a socket: no difference above the noise.
- With `GOGC=100`, a push to 1,000 pages or 100 pages (8 processors) takes less time than in v0.39.12.
- A light page beside 64 pages with slow methods gets no fewer pushes, in 3 runs each. The spread is large.

Built too (2026-12-29): a plain `<title>` no longer goes through the HTML tokenizer, which made a buffer of 4 KB for each update. One push to 1,000 pages makes 853 allocations and 23.9 KB for each page, and 858 and 28.3 KB before. A click makes 806 and 22.6 KB, and 811 and 26.9 KB before. No buffer is used again.

`TestEachMessageRuns` sends from many goroutines to pages with few workers. It fails with each of three faults that lose a wake-up.

Measured again with the last code (2026-12-29, the same rented computer, default `GOGC`, runs in turns, with the base two times as control):

- No case is slower than the base by more than the control. This is so for a push to 1, 100 and 1,000 pages and for a click, on 1 and 8 processors.
- A push to 1,000 pages takes 26 to 28 ms on 8 processors. The base takes 27 to 30 ms, and v0.39.12 takes 53 to 57 ms.
- The 8% to 12% of the list above did not show again.
- With 1,000 pages, a page needs 22.4 KB after 5 updates. In the base it needs 48.8 KB, and in v0.39.12 72.6 KB.

Built too (2026-12-30): the server copy has sums in place of long texts (decision 22). `TestLongTexts` and `TestCopyWithSums` compare thousands of updates of random pages with the full page. These and three smaller tests find each of nine planted faults.

The memory of a page, heap and stacks after 5 updates (2026-12-30, a rented computer, 1,000 pages, and 300 for 1,000 rows in v0.39.12). A difference of 1.5 KB is noise:

| Page | v0.39.12 | Before decision 22 | Now |
|---|---|---|---|
| 20 rows | 74.2 KB | 22.5 KB | 22.3 KB |
| 100 rows | 116 KB | 35.9 KB | 37.3 KB |
| 1,000 rows | 620 KB | 183 KB | 183 KB |
| 20 rows and a text of 100 KB | 383 KB | 232 KB | 127 KB |
| The same text with characters that HTML escapes | 807 KB | 303 KB | 128 KB |
| The same, and the app shares the text between its pages | 700 KB | 198 KB | 22 KB |

The speed of decision 22, in 3 rounds in turns with v0.39.12, the code before it, and that code again as control. The numbers are the fastest and the slowest median in milliseconds, on 1 processor:

| Update | v0.39.12 | Before | Control | Now |
|---|---|---|---|---|
| 100 pages, 20 rows, one value changed | 30.6 to 32.0 | 14.2 to 16.9 | 14.3 to 15.1 | 13.9 to 14.9 |
| 100 pages, a text of 100 KB stays, the title changed | 54.7 to 65.4 | 35.0 to 35.7 | 35.1 to 38.2 | 34.4 to 38.8 |
| 100 pages, each gets another text of 100 KB | 113 to 118 | 54.4 to 89.6 | 55.0 to 60.9 | 59.5 to 64.4 |
| 1 page, 1,000 rows with a list in each, one value changed | 41.5 to 43.4 | 10.1 to 10.5 | 10.4 to 10.5 | 10.4 to 10.6 |
| The same with a text of 600 bytes in each row, the title changed | 16.7 to 18.4 | 9.8 to 10.4 | 9.9 to 10.1 | 10.9 to 11.1 |

- A page without a long text needs the same time as before, and makes the same garbage.
- An update that must make many hashes takes approximately 10% more time than the code before. No case is slower than v0.39.12.

What a page does over time:

- **10,000 updates.** With 200 pages, the heap for each page grows from 13.9 to 15.3 KB. With 20 pages, it grows from 13.9 to 23.2 KB, and after 40,000 updates it is 24.2 KB. So the process grows by 200 to 280 KB in total, and not each page. `TestPageDoesNotGrow` checks one page.
- **A list that grows and gets small.** From 20 to 5,000 rows and back, a page needs 24.8, 851 and then 27.0 KB. `TestSmallListFreesItsRows` checks it.
- **Many updates and then quiet.** A page needs 22.4 KB before 100 updates, and 23.2 KB after them and 20 quiet seconds. Until Go collects by itself, after approximately 2 minutes, the process keeps more.
- **Long work.** `Async` and `Stream` hold no old state while they run. `TestLongWorkHoldsNoOldState` checks it.
- **A browser that reads nothing.** Its queue has 50 messages. With small messages, the page needs 42 KB until the connection closes. With messages of 100 KB it needs 5.6 MB, because the limit counts messages and not bytes. Decision 24 of [M5d](m5d.md) adds a limit in bytes. After the end, the memory is free. In v0.39.12 it was 5.7 MB.

How long the server keeps the page of a browser that vanished without a word:

| Way to the server | No update | One small update each second |
|---|---|---|
| Direct | 147 s | 443 to 451 s. In v0.39.12, 268 to 271 s |
| A proxy that tests its connections | 147 s | 943 s |
| nginx with its defaults | 56 s | 943 s |
| A proxy that does not test them | More than 1,500 s | 943 s |

The operating system finds these browsers, and core does nothing. The client sends a ping each 20 seconds, so core can see the silence. Decision 23 of [M5d](m5d.md) closes such a page.

Open:

- The goal of 22 KB of garbage for each page is not met. Most of the rest is made by `text/template` and `html/template`: a call of an escaper goes through `reflect`.

- [x] `/simplify` on the diff of decision 22.
- [x] `connmem` with 1,000 viewers after 5 updates: at most 34 KB for each viewer with two streams, and at most 24 KB without streams. It showed 33.3 and 21.3 KB.
- [x] These tests pass with `-race`: `TestMethodsThatWaitForEachOther`, `TestSlowMethodHoldsNobody`, `TestNoLostMessage`, `TestMessageBeforeMount`, `TestTurnOnlyWhileOpen`, `TestWorkersLetOthersGoFirst`, `TestUpdatesFasterThanTheSocket` and `TestEachMessageRuns`.
- [x] `TestPanicOfTheApp`, `TestReaderPanics` and `TestCloseOfTheLibraryPanics` pass with `-race`. A panic at the start or at the end of a connection does not stop the process.
- [x] `TestRequestValuesAfterOpen` passes in core and in `e2e/routers/`. The routers are chi, the one of PocketBase, and one that uses its memory again at once.
- [x] `TestLongTexts`, `TestCopyWithSums`, `TestRetainLeavesTheRows`, `TestHashOfASum` and `TestLongTextNeedsNoMemory` pass with `-race`.
- [x] `TestPageDoesNotGrow`, `TestSmallListFreesItsRows` and `TestLongWorkHoldsNoOldState` pass with `-race`.
- [x] Shutdown, `MaxConnections` and `WithActionGuard` work as before. `TestCompositeHarnessSerializes` and `TestFanoutHarnessOneFramePerSession` pass.
- [x] The speed of a push in the five cases above, in turns with v0.39.12 and with the code before: no case is slower than in v0.39.12.
- [x] `TestLongTextsInChrome` in `e2e/inspect/`: a browser shows each long text of a list that starts empty, of one in `<body>`, of one beside a heading, and of rows with a list.

### Phase G: end

- [ ] All suites of core, client, lvt and docs pass, with the browser tests.
- [ ] Each line "Not true today" about the two transports in `update-flow-details.md` names the later step that repairs it.
- [ ] A fresh reader gets only the docs, and says correctly what stays after a break and after a restart of the server. This waits for Phase F of [M5i](m5i.md), because it decides what stays.

## Constraints

- Phase B, M5a and the change of the autocomplete come out in one release, because each action without a method then shows an error.
- Phase C does not come out without Phase D. An app whose WebSocket or form has a different address than its page can lose stored fields in between.
- The app sees no new option. The limit of 64 MB for the copies is a constant.
- Nothing is pushed or released.

## Known gaps

- [m5b-store.md](m5b-store.md#known-gaps) has the gaps of the stored fields and of the sign-out.
- A tab whose stored fields are gone, for example after a day of sleep, can get the fields of the page that the browser loaded last. This occurs today too. From Phase D, only a request without the name of its page does this.
- `IsNewConnect` is true in some cases where v0.39.12 had `IsReconnect`, because each path has its own stored fields:
  - After a restart with the memory store, each path has it one time. In v0.39.12, only the first tab of the session had it.
  - A sign-out on one path removes the fields of all paths. A tab on a different path then has it at its next connection. After `ctx.EndSession()`, each other tab has it at once, because it loads again.
  - A page whose fields went away because the session opened more than 50 paths has it. So does a page from the cache of a proxy.
  - An action after a `Delete` that changes no stored field saves nothing. The next connection then has it. The same applies if the browser asked only for a file before the WebSocket.
- `IsReconnect` does not tell a break from the first connection after a page load, as in v0.39.12. Without a WebSocket, `Mount` counts one page load two times.
- Without a WebSocket, a field without a tag starts again at each action. After M5i, this is true for each field. The docs say it.
- With client 0.39.8, a named button in `<form method="dialog">` without a method closes the dialog, and the page behind it shows the error. The new client names the kind of the form, so core gives no error. Owner, 2026-12-26
- After a restart of the server, a page without stored fields starts again. After M5i, this is true for each page.
- Over HTTP, the result of an Async gets lost if the network stops. It also gets lost behind a middleware without `Unwrap`, if the write limit is too short. `http.TimeoutHandler` also ends the work, and nginx ends a request after 60 seconds without data. The release after M5 repairs the case of nginx. The next action shows the result, if the app stored it. In M5d, the user sees "No answer".
- Without a WebSocket, an action with a file and a click can run at the same moment. Until M5i Phase F, one change is lost if both change the same stored field.
- The client does not count a `<select>` with `lvt-on:change` as an automatic save. It counts only a save on `input`. M5f decides if its rule `k6` needs this.
- Over HTTP, core does not limit the number of actions, as today. The app needs its own limit. Rule `m2` is only for a WebSocket.
- After a break, fields without a tag start again. After M5i, this is true for each field. The release after M5 changes it. A click during the break is lost. A file that no action read and a stream that an action started do not come back.
- An action or an Async that never ends keeps its page waiting, and the pong now hides this. The docs say that the app gives its own calls a time limit.
- On a slow network, a page or a part of a file that needs more than 10 seconds stops the ping. The client then connects again. M5d decides the repair.
- A form without a name that uses GET or a different address still gets success, and the browser does not go there. M5e decides the repair. `lvt-form:no-intercept` works today.
- With two servers, an action with files can reach the server that does not have the page. It then does not see the fields without a tag, and after M5i only what `Mount` loads. Without a broadcaster, the open tab also does not learn the new value. Without a WebSocket, a tab that changes the server gets a full page.
- A tab with client 0.39.8 sends no name and no number. Until its next reload, an upload beside its WebSocket and a fixed address work as before Phase D.
- If the app is on a different origin than its page, the client does not send the two headers. An upload then works as today | because: a new header needs a permission (CORS) that the app did not give. The name in an address needs no permission.
- If Chrome sends an action again, it runs a second time in these cases: the process crashed during the method, the second request reaches a different server, or the form has no JavaScript. Today it is the same. An action that must run one time, such as a payment, needs a key of its own in the database.
- An action with a file that redirects with status 307 or 308 to a page of the same app sends the form there again. The second action then runs on the data of the first page. A test gave the same result with v0.39.12. Status 303 does not have this fault.
- If a page connects again to a different server while its form with a file runs, the new connection does not show what the form changed, also not its errors. The event `lvt:error` still has them. A message through the broadcaster can close this, with a test of two servers.
- The new connection does not see a change behind a pointer, in the same map or in the same part of a slice, because core does not read them. So its `Mount` runs one more time after the form. An app that does not store the change shows it only at the next action.
- If a slow click and a form with a file change the same list, and `Mount` does not load this list again, the page keeps only one of the two changes. The same applies to a list that the page does not show at this moment. After M5i, `Mount` is the only source of such data.
- If the session of the app is on the server and its cookie stays the same for the next person, core cannot see the change of the login. The page then shows the first person until its next load, as after a click.
- If a cookie of the app changes with each request, and it is not one of the known counters, each form with a file runs as over HTTP. It works as in v0.39.12, but the page then gets a full update.
- After a form with other cookies than its WebSocket, an `Async` of the method ends with the answer, as in v0.39.12.
- If the queue to a slow browser is full, the page waits up to 5 seconds. A form then runs beside it.
- The `Async` and the `Stream` of an action end with its connection, as for a click.
- `Stream` stays as in v0.39.12 and has two faults. The release after M5 repairs both with [M5g](m5g.md):
  - If each room has its own key, the stream of room 1 goes on after a link to room 2 (ran)
  - If a refresh asks for source B under the same key, the page stays at source A (ran)
- If middleware checks the whole query, the first WebSocket fails, and the client opens a second one without `lvt-page` (decision 12). Each new connection of such a page then costs one more request. The page has no id, so a form with a file works there as with an older client.
- If such middleware answers with a redirect, and not with an error, the client without a WebSocket shows the page of this redirect after a link. It cannot tell it from a usual redirect of the app.
- If each form with a file starts an `Async` or a `Stream` that does not end, its files stay while the page is open. A limit for the folders of one connection can close this. In v0.39.12, 15 to 19 of 20 files stayed for ever.
- If middleware reads a form before core, core cannot see that a part of its body is missing. This is as in v0.39.12.
- A later update for the same part of the page as a large answer waits for this answer. For a list, the marker could name the changed rows.
- An update with a title, a reset or a new outer structure names no places, so all later messages wait for it. The same applies to each update with `WithInspect`, which is only for development.
- If the WebSocket is dead and lost a push, the text of a form shows after 1 second. It was 0.03 seconds with v0.39.12. A shorter limit asks for more full pages on a slow line.
- While a method with a file works, the page shows no value that this method sends with `TriggerAction`. It shows only the last one, after the method. In v0.39.12, it showed about 46 of 50 values, and then went back to the old one. After a click, nothing changes: it also showed none. In an `Async`, the values show in both cases. The owner decides if core must show them.
- A direct upload with a fixed WebSocket address fails if the WebSocket closes before the end of the upload. This is as today, and the user sends the file again. Today, two handlers behind `http.StripPrefix` can have equal names. After decision 9 of [m5b-store.md](m5b-store.md) the name can repair this, but no phase has it.

## Contract

Rules `m`, for a message from the browser:

| | When | Then |
|---|---|---|
| m1 | It is a ping. One of more than 256 bytes also counts for `m2` | a pong |
| m2 | There are too many messages from this WebSocket, and it is not a part of an accepted upload | a reply with an error |
| m3 | The server cannot read it | no answer, and a line in the log |
| m4 | The browser asks for the full page | send all |
| m5 | It is a part of an upload | the upload code |
| m6 | It is a link to the same page | `Mount` |
| m7 | None of these | the method |

Over HTTP, `m2` does not apply, and `m1`, `m3`, `m4` and `m6` give status 400.

The start of an upload is different. Under `m2` and `m3`, it gets one refused entry, if core can read the name of its field. Over HTTP, the status is then 200. Without this name, it is 403 if the guard refuses, and 400 if not.

Rules `r`, for the result:

| | When | Then |
|---|---|---|
| r1 | No method has this name, and the name is not optional | the old data and an error |
| r2 | No method has this name, and the name is optional | the old data. Save and publish nothing |
| r3 | The app does not permit it | the old data and an error |
| r4 | The method opens a different page. In M5b, only over HTTP and for an action with files | the address, and no tree. Save and publish the new data, but not if the method failed |
| r5 | The method failed | the old data. The table Causes says who sees the error |
| r6 | None of these | the new data. Save and publish it |

Rules `t`, for the way out: an HTTP request, a closed connection, space in the queue, a full queue for a reply, a full queue. A reply waits 5 seconds for space. Then, and for each other message, a full queue closes the connection.

Causes. "Own" means only the errors of its own upload field:

| Cause | Guard | Clears old errors | Form schema | Publish | Tab sync | Async | Starts a stream | Save | Its error goes to |
|---|---|---|---|---|---|---|---|---|---|
| Action | yes | all | yes | yes | yes | yes | yes | yes | the page |
| Link | no | all | yes | yes | yes | no | yes | yes | the page |
| End of an upload | yes | own | no | yes | yes | **yes** | **yes** | yes | the page |
| Push | no | **none** | yes | no | no | no | yes | yes | the log |
| Remount, tab sync | no | **none** | yes | no | no | no | yes | yes | the log |
| Async result | no | none | no | no | yes | no | no | yes | **the page** |
| Event of a stream | no | none | no | no | yes | no | no | yes | the log |
| Full page | no | none | no | no | no | no | no | no | none |

The bold cells are different from today on a WebSocket. A link, a remount and a tab sync run `Mount`. A tab sync saves only if `Mount` changed a stored field. The start, the parts and the cancel of an upload are no cause, and stay in the upload code. A "no" for Publish or Async writes a line in the log, if the app calls it and the method does not fail. The same is true for a stream in a result and in `OnUpload`. If the method fails, nothing that it asked for happens, so there is no such line. Its error goes to the place in the last column. `OnUpload` has "no" for Publish, Async and streams. Over HTTP, the lines are the same, but a stream does not start, and an Async is a part of the request (decision 15). A topic check gets the request in an action, a link, a remount, a tab sync, and the end of an upload over HTTP.

Status over HTTP. The client reads a body only with a status of 2xx:

| What occurs | With JavaScript | Without JavaScript |
|---|---|---|
| The action worked | 200, or 204 with `X-Lvt-Done: 1` if the request ended first and the WebSocket has the answer | 303 to the same page |
| An error of the method, an unknown action, a refusal of the guard | 200, `success: false`, or 204 if the request ended first and the WebSocket has the answer | 200, the page with the error |
| A full page for a page whose WebSocket is gone | 410 | no such request |
| A panic of the method | 200, `success: false` | 500, the page with the error |
| A redirect, also if the method fails after it | 303, or 200 with the address in the body and in `X-Lvt-Location` for a different page | 303 |
| The guard refuses the start of an upload, also with `ErrNotFound` or a panic | 200, a refused entry | no such request |
| The guard gives `ErrNotFound` in each other request | 404 | 404 |
| The guard refuses a request with a file with a different error, or with a panic | 403 | 403 |
| An error in the template | 500 | 303, or 500 if the action failed |
| An error or a panic in `Mount` before the action, or a panic of the store in `Get` | 500 | 500 |

New in the messages: `"uploads": true` in an update for which no method ran (decision 8), and `"order"` in each answer over HTTP (step 4). Then `{"type":"error","code":"render","message":"An error occurred rendering the page. Please try again."}` for decision 7, with `answers` if an action caused it. The wrapper has `data-lvt-page="<name>"` with 30 characters. If the request had a name, the first message has `"page":"<name>.<id>"` beside the tree, and the id has 22. All characters are `A-Z`, `a-z`, `0-9`, `-` and `_`. The client sends back the last one that it got. It is `lvt-page` in the address of each new WebSocket and of each JSON GET, and the header `X-Lvt-Page` in each POST. An HTML GET ignores `lvt-page`, so it stays `IsInitialMount`. The header `X-Lvt-N` has the number of the action. If the page has a WebSocket, the answer has `X-Lvt-Place` with its place, and the marker on the WebSocket is `{"answers":7,"meta":{…},"changes":["0.3"]}`. The first message has `"place"` with the number to count from. `changes` is absent if all later messages wait. A ping with `"n":7` gets a pong with `"has":true` or `false`. A POST with the action `__full__` and the number of a WebSocket gets the full page. The message for the tab sync has `page` and `fields` beside `path`, and an older server ignores them. The next section has the two numbers of an answer over HTTP.

Numbers of a page without a WebSocket:

| | Who | Rule |
|---|---|---|
| `X-Lvt-Shows` | the client, in each POST without a WebSocket | the `order` of the last answer that the page shows. It is 0 after a load, a link, the JSON request for the first tree, or a message of a WebSocket. With it, `X-Lvt-N` does not say "answer on my WebSocket" |
| `X-Lvt-N` | the client, in each POST that runs an action | the number of the action. One page id never uses a number again. A repeat of the browser has the same one. The start of an upload has no number |
| `order` | core, in each answer with an update | the number of this answer. It goes up for each tab, also if a different server answers. After an answer without it, such as an error or a redirect, the page shows the same number as before |

What the client does with an answer:

| The answer | Then |
|---|---|
| has the full page (`tree.s`), and its `order` is higher than the one that the page shows | show it |
| has changes, and its request had the number that the page shows now | show it |
| has an `order` that is lower than the one that the page shows | only end the action. The page has these changes already |
| has changes for a different number, and a higher `order` | end the action, and ask for the first tree again with the JSON request |

## Risks to act on

- **High: a page id gives data to a different person.** Act: core also compares the user, the group and the name. `TestPageOfAnotherUser` runs with each later phase.
- **Medium: the name brings the stored fields of one page to the address of a different page.** They are always from the same session. But a stored field can say who may do what. Act: the docs say that `Mount` and the action check the rights again.
- **High: Phase B changes what an app sees in a rare case.** Act: `TestEachCause` first records the behavior of today for each cause, and the commit names each line that changes.
- **Medium: the smaller connection is slower.** Act: each step of Phase F is its own commit with its own measurement, so one of them can go.
