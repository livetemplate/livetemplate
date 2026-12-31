# Plan: M5d, the connection in the client

After M5d, the client always knows if it has a connection, and the user sees each click that is lost. A slow network with a large page works too, and actions without a WebSocket keep their order.

The words of [m5.md](../m5.md) apply here. A break is the time in which the page has no connection to the server. A try is one attempt to connect again. The note is a small message that the client shows after a lost click. A part is a piece of a long message.

Each statement about the code has a mark. (ran): a test shows it. (read): only the code shows it. (open): it depends on a step of M4b or M5b that is not built yet.

## State

The owner answered questions 1 to 5 on 2026-12-26, each as recommended, and question 6 on 2026-12-30. The owner's short page is [m5d.md](../m5d.md).

Done: this audit (2026-12-25), and a second agent that tried to refute it. The audit ran the 43 tests of the trial on the client of today and on the client of M4b. The second agent ran small trials with core, with middleware and in Chrome. It changed decisions 5, 6, 12 to 18 and the states. The owner approved the page on 2026-12-26. The new files of Phase B came on the same day. A second audit on 2026-12-30 compared this plan with core `e1756c75` and with the client branches of that day. It answered the four points of links with trials in Chrome, and it added decisions 20 to 22. The modules of Phase B know the messages of that day (client `3aa1cdf`). Phase A is built on 2026-12-31. Its first form fetched a page before the click. The lead took this out on the same day (decision 1). Next: the note as a new file.

| Phase | What | Repos | Tool lines | Waits for | Status |
|---|---|---|---|---|---|
| A | The browser loads links to other paths | client, lvt, docs | 0 | Phase C of [M5e](m5e.md), because it is built and changes the same files | Built on 2026-12-31. Open: Firefox |
| B | Modules that the client and core do not use yet: the states, the line of requests, the parts | client, core | 0 | Nothing. Only new files | Built on 2026-12-26, the additions on 2026-12-30. Open: `/simplify` |
| C | The new connection in the client. Each listener has its end | client, core | 0 | A, B, the core part of M5b Phase E, M5c Phase C | ☐ |
| D | The note for lost clicks, a large page on a slow network, and a browser that is gone | client, core, lvt, docs | 0 | C, M5b Phase F. The note itself is a new file and can start now | ☐ |
| E | Without a WebSocket, one action after the other | client | 0 | C, the core part of M5b Phase E. One agent builds it together with the client part of that phase | ☐ |
| F | The lock of all forms at the first load goes | client, docs | 0 | C, [M5e](m5e.md) Phase C, because both change `dom/redact.ts` | ☐ |
| G | The tool, all suites, the docs | all | 1 | D, E, F | ☐ |

At the end 50 of 52 lines are green. Work is on local branches.

The reports, the 43 tests and the patches are outside the repository. Use them as a source, not as commits. The trial saves clicks, and the owner refused this.

## Questions for the owner

| | Question | Answer |
|---|---|---|
| 1 | What does the user see after a lost click? | A note, without any work in the app |
| 2 | The user comes back to the tab, and the connection is good. Does the page stay as it is? | Yes |
| 3 | Does the browser load links to other paths in the usual way? | Yes. The browser loads the page at the click, and not before it (decision 1, 2026-12-31) |
| 4 | Without a WebSocket, can the user click on while a report runs? | Yes, with an answer in two pieces. Moved to the release after M5 on 2026-12-30. In M5, the click waits |
| 5 | Does the client send a typed text again that the server never got? | No. The text stays on the page, and the note comes |
| 6 | Does the page also show a note without a click, when the connection is away for more than 10 seconds? | No, only after a click (2026-12-30) |
| 7 | An app has a sign-out link that works by GET. The browser fetches a link when the button goes down, also at the start of a scroll on a phone. Does the client leave out links that look like a sign-out? | Not necessary any more. The browser fetches nothing before the click (2026-12-31) |

The owner saw the picture of each state on a phone before the answer to question 6.

## What the user sees

| What occurs | Today | After M5d |
|---|---|---|
| The user clicks Delete, and the connection stops before the answer | Nothing shows (ran) | The note: "No answer came. Look at the page before you try again." |
| The user clicks during a break | The click goes away, or it acts on different data (ran) | The note: "Not sent, because there is no connection. Try again." |
| The user types the last sentence of a comment, and the connection stops | The text stays on the page, and nothing says that it is not saved (read) | The text stays, and the note comes |
| The server starts again | Up to 20 seconds without a try (read) | The first try comes after at most 1 second |
| A large page on a slow network | The client closes a good connection, and starts again without end (ran) | The page arrives |
| The page opens on a network that swallows the WebSocket | A click waits 10 seconds (read) | A click waits at most 3 seconds, and only on the first page |
| The first load has no network | The forms stay locked, also when the network is back (ran) | The client tries again |
| Two fast clicks on "+1" without a WebSocket | One can be lost (ran) | Both count |
| The user comes back to the tab after 5 seconds | The page starts again. A selected row is not selected any more (ran) | The page stays |

The note on a phone. The app can use its own text and look:

```
+----------------------------+
| Orders                     |
| [ ] 1001  Smith   Delete   |
| [ ] 1002  Miller  Delete   |
|                            |
| +------------------------+ |
| | Not sent, because there| |
| | is no connection.      | |
| | Try again.           x | |
| +------------------------+ |
+----------------------------+
```

## Decisions

Already decided, and not open here: the client saves no click (question 4 of [m5.md](../m5.md)). After a break, the page starts again. A rule for a page that goes on comes in the release after M5 ([M5i](m5i.md#for-the-release-after-m5)), and the client needs no part of it here. An action that was sent is never sent again. One exception is safe, because the server ran nothing: a submit whose file the server does not have any more (M5f, decision 8). Question 5 made no other exception. `IsReconnect` keeps the meaning of v0.39.12 ([m5b.md](m5b.md), decision 16).

**Links (Phase A)**

1. The browser loads a link to a different path in the usual way. A link that changes only the query still changes the page without a load. Back and Forward between two such addresses load the page.
   - alternative: repair the exchange of the page in the client | because: scripts of the new page do not run (ran), and Back loses the typed text and the scroll position (ran). The exchange needs 534 lines, and two faults of the connection exist only there
   - Without an open WebSocket, the browser also loads a link that changes the query. With one, the client changes this page itself
   - At Back and Forward to a different query or path of the same document, the client calls `location.reload()`, over a WebSocket and over HTTP. Decided by the lead (2026-12-31)
     - alternative: `__navigate__`, as a click does | because: a `Mount` that sets a field only if its parameter is there keeps the old value (ran, three examples of docs did it). The released client loads the page here too
     - The price: an open dialog and typed text go away, as in the released version. The scroll position stays. An address with a part after `#` shows this part (ran)
     - The reload comes after the next frame, because the browser scrolls to the old place there. Without this wait, the place was lost in some runs (ran)
     - A second step back during the load loads again, so the address and the page always agree
     - A link can stop this load during the wait for a save. If the browser later shows the page that it kept, the client loads it. Decided by the lead
       - alternative: load each kept page whose address is different | because: a script of the app can write its own address. Such a page would then lose its typed text (ran, Chromium 147). Decided by the agent
     - The client compares only path and query, so `/a` and `/a?` are the same address. A link to `?` can leave the address as it is, and a link to a part of the page then loads nothing (ran)
     - At its start, the client calls `history.replaceState` with the state and the address that are there. The entry of a page that answers a form is then one of a GET, so Back and the reload button do not send the form again (ran). A script that replaced this method, for example to count pages, does not see the call. An embedded app does not do it
   - Without a WebSocket, a link loads the new page one time, and "Loading" shows at once. The lead decided it and told the owner (2026-12-30)
     - because: today the client gets the page of the link, then connects again and gets it a second time. So the slow work of `Mount` runs two times (ran). The old page also stays until this work ends. The request of the client over HTTP does not say that it can show "Loading" (read)
     - The load by the browser repairs both, so no new code is necessary
   - A click on a link to the address that the page shows runs `Mount` again, as the browser does without the client. The history gets no new entry. The lead decided it and told the owner (2026-12-30)
     - because: today the client does nothing (read, `dom/link-interceptor.ts`). So a link such as "Try again" needs a new number in its address. The example `slow-page` of docs has the number `try` for this, and then loses it
     - A link that differs only in the part after `#` stays as it is today
     - Without a WebSocket, the browser gives this address as `Referer`. Core knows a click by `Sec-Fetch-User: ?1`, and "Loading" shows. A page that loads itself again does not have this header (ran). A browser that does not send it waits for the work, as before
     - A link with `lvt-on:click` to this address runs only its action
   - `lvt-nav:no-intercept` stays, for a link that changes the query
   - The browser fetches nothing before the click, and no option changes this. Decided by the lead, as a promise to the owner (2026-12-31)
     - alternative: a fetch when the mouse button goes down. This branch had it, and links were faster on a slow network | because: two rounds of attack tests found cases in which such a page was not the newest one for this user. Each repair brought a new rule, for example a list of words in addresses
     - The cost: a small page shows 3 to 35 ms later than in the released version, see "What this phase showed" in Phase A
   - A browser can prefetch a page by itself, or by a speculation rule of the app. The request then has `Sec-Purpose: prefetch`. Core answers each of them with 503 before `Mount`, and the browser loads the page at the click. Decided by the lead (2026-12-31)
     - because: a page that nobody opens otherwise uses up a flash, sets one, or clears stored fields. A page that waits for its user can also be old
     - alternative: 503 only if a flash waits or the state has stored fields | because: a `Mount` that sets a flash and redirects still left it for the next page (ran)
     - The cost: a speculation rule of the app does not make a LiveTemplate page faster
     - With `prefetch;prerender`, only the page itself gets 503 (`Sec-Fetch-Dest: document`). Decided by the agent | because: the browser marks the requests of a prerendered page in the same way, and does not send them again. With 503, a LiveTemplate page in an `<iframe>` stayed empty (ran, Chromium 147)
     - alternative: status 204 | because: the click then does nothing
     - The 503 has `Vary: Sec-Purpose` beside `no-store`. A middleware can write a different `Cache-Control` after core, and the browser then still asks again at the click (ran)
     - For a page without LiveTemplate, a rule of the app can show a page from before a sign-in. `navigate.md` says how to prevent it
   - New apps of lvt sign out with a form with POST | because: an address that changes data by GET is not safe for any prefetch. The route keeps GET for the apps of today. Decided by the agent

**One state (Phases B and C)**

2. One value has the state, and it replaces 26 fields (read). The [table of its changes](#contract) is a table in the code. Each other change is an error in the log.
   - alternative: a library for states | because: the table is short
3. The state `live` starts when the first tree is on the page, and not when the WebSocket opens.
   - because: after a break, the page still shows the old data between the two. A click then acts on the new data, and can change the wrong row (read)
   - At the first connect, the actions that wait go out when the WebSocket opens, as today. The number of M4b keeps the first tree and the reply apart (read)
4. The actions before the first connection wait, as today. This is no break, because the page shows the same data as the new connection. If no connection comes, they are lost, and the note comes.
5. If a WebSocket does not open in a try, or closes before the first tree, the client asks for the page over HTTP. With an answer, the page works over HTTP, and the client goes on to try the WebSocket. Without an answer, it waits.
   - alternative: only wait, if a WebSocket worked before. The trial did this | because: a person who moves to a network that blocks WebSockets then has a page that refuses each click
   - The first try of a page waits at most 3 seconds for the WebSocket, and each later one 10 seconds as today. The tab stores in `sessionStorage` that no WebSocket brought anything, and the first message of one removes this. A WebSocket that opens and then brings no message ends after 12 seconds, as a dead connection does (decision 10). A slow `Mount` is no problem, because core sends a pong during it (read: `TestPongDuringSlowAction`). Its next page then starts with HTTP, and tries the WebSocket beside it
     - because: after decision 1, each link is a new page. Without this entry, each page waits 10 seconds on such a network (read)
     - Phase C does not turn on the 12 seconds for the first tree before core sends parts (decision 12). The browser says nothing about a message before all of it is there, so a large first tree on a slow network looks like a silent WebSocket (read)
   - The request for the page over HTTP ends after 30 seconds without a piece of the answer. If the user comes back during it, it has 2 more seconds, and then a new try starts
     - because: otherwise a request that gets no answer holds the page for ever, also after the server is good again (ran in Chrome)
    - The cost: over HTTP, a `Mount` of more than 30 seconds never shows. Nothing of the answer comes while it runs
    - A page with "Loading" is different: core said that slow work runs. Its request has no limit of 30 seconds and none of 2 seconds. It works like this today, and the work otherwise starts again without end. Decided on 2026-12-30, because the first of two pieces does not come in M5 (open)
   - A page with "Loading" asks again in the state `http`, with waits up to 30 seconds. Each time it tries the WebSocket first, and then HTTP, because two requests at the same moment run `Mount` two times. A click ends the open request, and the asking goes on after its answer
     - After a first error 502, 503 or 504, the client tries 6 more times before the error shows, and not 5 times as today | because: half of each wait is chance now, and a server that starts again needs up to 31 seconds
   - If the server sends this request to a different address, the browser goes there. If it refuses with 401, 403 or 404, the browser loads the page again, but only if the page had a connection before. So a person who signed out sees the sign-in page, and a first load never repeats without end
     - A 404 counts only with the header `X-LiveTemplate-WebSocket` of core. During a new release, a proxy can send its own 404. A status of 5xx is no answer
     - alternative: the old page always stays, with the note | because: it then shows data that this person must not see any more. Only text that is not sent is a reason to stay
   - A connection that brings the page again after a break says so in its address (decision 20)
   - If text is not sent, the page waits, and the third note shows. The rule is decision 22 of [M5c](m5c.md) (owner, 2026-12-26)
6. The wait before a try is at most 1 second, then 2, 4, and up to 30 seconds. Half of each wait is chance. Over HTTP, the longest wait is 5 minutes. The network that comes back, or the return to the tab, starts a try at once. A hidden tab does not try.
   - because: all pages of a server lose their connection at the same moment, when the server starts again
   - The wait goes back to 1 second only after 10 seconds with a connection, over the WebSocket or over HTTP. Otherwise a server that closes each new connection gets a try each second from each page
   - Over HTTP, a try starts only if no request is open, and a click ends the try. So no click waits for a network that swallows the WebSocket. A try that a click ended does not make the next wait longer
   - `autoReconnect` and `reconnectDelay` go, because the client always connects again
7. Core writes `data-lvt-socket="off"` on the wrapper, if the app turned the WebSocket off. The HEAD request before each connection goes. The client reads the attribute at the start of the page.
   - alternative: keep the request | because: each connection waits for it on a slow network. It also causes a connection that nobody closes (ran, B8)
8. The wrapper has `data-lvt-connection` with the state, and `lvt:connection` tells each change and its reason. It replaces `lvt:connected`, `lvt:disconnected` and `lvt:reconnected`. The callbacks `onConnect`, `onDisconnect` and `onError` stay.
   - because: `lvt:reconnected` also comes when no WebSocket opened (ran), and a page cannot see that it uses HTTP (ran)
   - The loading bar shows after 1 second without a connection, and not at each page load. `WithLoadingDisabled` then turns off only this bar
9. One `AbortSignal` for each `connect` ends each listener, timer and observer. If two clients share a listener, the last client removes it.
   - because: 34 of 41 listeners stay today, and an effect then runs two times (ran)
   - The signal ends only at `disconnect`, and not when the browser leaves the page. The page can come back from the cache of the browser, and `pageshow` then starts a try

**A dead connection and a slow network (Phase D, the ping in Phase C)**

10. The client sends a ping each 20 seconds, as today. Each ping says if the tab is hidden, and one goes out at once when the user hides the tab. | because: core refreshes a hidden page only each 30 seconds (M5i, built)
   - After an action over HTTP, the ping has the number of the action, and the pong says if core has it. This is built (`serverHas`), and the new connection keeps it
   - It also sends one if an action got no message for 2 seconds. If no message comes in 10 seconds after a ping, the connection is dead.
    - because: the user then sees a click on a dead connection after at most 12 seconds, and not after 30
    - A slow action is no problem. Core sends a pong during it (ran in M5b, `TestPongDuringSlowAction`)
    - `data-lvt-heartbeat-ms` stays for the 20 seconds. The 10 seconds do not depend on it any more
11. After the user comes back to the tab, the client sends a ping. If a message comes in 2 seconds, the page stays as it is. If not, it connects again.
    - alternative: always a new connection, as today | because: it removes the selected row and each open part that the app did not store, also with a good connection
12. Core writes a message of more than 16 KB in parts of 16 KB. Each part ends the wait for the pong. The client joins the parts and then reads the message.
    - because: a browser tells a page nothing about a message before all of it is there. The test had 50 KB in a second, pings each 2 seconds and a page of 300 KB. The client connected 6 times in 24 seconds and showed nothing. With parts, 1 connection showed the page (ran)
    - With the times of today, this occurs if the first page needs more than 30 seconds, or a later message more than 10 (read)
    - The cut is at the end of a character, because a browser refuses a text with half a character. A test with `ü`, `€` and an emoji was correct (ran)
    - `Parts` in `internal/send/parts.go` and `transport/parts.ts` are built, and no code calls them. The writer runs in a shared worker, and the number of these has no limit. So a slow browser holds up only its own page (read, `workers.go`)
    - The writer makes the parts, and not `Send`. Otherwise they fill the queue of 50 messages, and core closes the connection
    - The client puts the number of its message format into the address of the WebSocket, and core removes it before `Mount`. Without this number, core sends one message as today, for example to a tab with an old client. With compression, the parts need 1% more bytes (ran)
    - alternative: a longer limit, for all messages or for one whose size core tells first | because: a dead connection then stays unknown for longer
    - alternative: no limit until the first tree is there | because: a large message later has the same fault, and a dead first connection stays unknown
    - The browser tests of lvt and docs read the messages in Chrome, and their client has the number. `RecordWSFrames` reads only a text that starts with `{` or `[` (read). So it must join the parts
13. While the browser still sends a long message of the user, the limit for the pong starts again each time `bufferedAmount` gets smaller.
    - because: a ping waits behind this message. Files leave the WebSocket in M5f
    - alternative: no limit while `bufferedAmount` is more than 0 | because: on a dead connection it never gets smaller. In Chrome, it had the same value after 1 and after 18 seconds (ran). The client then never sees the break

**A lost click (Phase D)**

14. The client shows the note for each lost action of the user. It is there without any work in the app. It stays until the user closes it, or until a later action works. The app controls its text, its look, and if it shows (owner, 2026-12-30).
    - There are two texts. "Not sent" is for an action that never went out. "No answer" is for one that perhaps ran, for example a payment
    - alternative: one text | because: a person who reads "try again" after "No answer" can pay two times
    - alternative: only an event | because: most apps then show nothing, as today
    - The note is on by default. The app controls three things for each [state of the note](#contract), without JavaScript. This is also so for the notes of decision 22 here and decision 22 of [M5c](m5c.md)
      - Text: an element with `data-lvt-lost="<state>"` and `hidden`. The client copies its content into the note, without scripts, ids and `lvt-` attributes, and adds the x. The note also gets the classes of this element. The generator of lvt writes the elements for the two texts into the layout, so the developer translates them there
      - Off: the same element without content, for example `<div data-lvt-lost="old" hidden></div>`. The client then shows nothing for this state. Spaces and comments count as no content
      - Look and place: normal CSS of the app, with a class on its own element or with a rule for `[data-lvt-note]`. Each rule of the app wins over the default look, without `!important`
      - because: the note speaks to the user in the name of the developer
    - The default look has no weight against the CSS of the app, and it works with a strict content security policy. The design is a style sheet that the client makes (`adoptedStyleSheets`), with the selector `:where([data-lvt-note])`. Nobody tried it yet, also not in Firefox and Safari (open)
      - alternative: `element.style`, as this plan said before | because: it wins over each rule of the app
      - alternative: a `<style>` element or a `style` attribute | because: a strict policy stops both (ran)
    - The event `lvt:lost` comes for each state, also if the note is off. So an app can show a message of its own, for example a toast. For a lost action, the element that started it gets the event, and for each other state the wrapper
      - If an app turns off `waits` or `moved`, its message must have a way to the new page. A normal page load is sufficient, and the docs say so
    - The loading bar reads `OpenActions` and does not count events, so a lost action also ends it. A form opens and keeps its text, as in M4b
    - An answer with an error status, or one that the client cannot read, also gives "No answer". A file action with status 204 ran, so it gives no note, also if the WebSocket then closes. An action that ends because the user leaves the page gives none
    - A refusal with a reason shows at its form and gives no note: a refused file (M5b, decision 13), and a file that is too large for a proxy (M5f, decision 18)
    - If a request with a file ends without an answer, the note says "No answer". The form keeps its text and its file, and only a new submit sends them again
      - because: the browser cannot say if the full body went out. With HTTP/2, a fast action ran 60 of 60 times, and Chrome never gave the event for the end of the body (ran). The user would pay a second time
    - If a dialog is open with `showModal`, the note goes into this dialog, and else into `<body>`. In both cases it is a popover with `popover="manual"`. It moves to `<body>` when the dialog closes, and Patch leaves it alone (open: `state/patch.ts`, M4b Phase D)
      - because: outside an open dialog, nobody can click its x, and a screen reader does not find it, also not as a popover (ran in Chrome). Inside the dialog, both work
15. All lost actions go through `onEnd` of `OpenActions` (M4b), also those that never went out. Today such an action has no end there (ran).
    - No note comes for a message that the user did not start: the next rows of a list, the parts of a file, and a text that a newer one replaced in the line. The list asks again, and the file has its own error
16. If a saved text of a field with `Change()` is lost, the text stays on the page, and the client does not send it again. The user sees the note, with one of the two texts of decision 14. It stays until a save of this field works.
    - The next key in the field sends the full text, as today
    - alternative: send it again, if the server shows the value from before the edit | because: this value does not show that it is the same record. In a trial with core, the user typed a comment for record 7. After the break, the page showed record 1, because the selection had no tag. Both comments were empty, so the text went into record 1 (ran)
    - alternative: send it again only in a form with the same `data-key` | because: the user then sees two behaviors, and the developer must know the rule. It can come later without a break

**Without a WebSocket (Phase E)**

17. The client sends one action, and then waits for its answer before the next one. A request with a file goes beside this line, and so does the request for the full page.
    - because: two requests at the same moment can lose a change and can arrive in the wrong order (ran). M5b decision 10 needs this
    - alternative: core puts the requests in order | because: two servers with one store cannot do it without a common lock
    - Chrome sends a request again by itself, if the connection closes without one byte of an answer. Against this, each action has a number: the client sends `X-Lvt-N` also without a WebSocket. A repeat then gets the answer of the first run
      - because: one click ran up to 3 times without it, and one time with it (ran, Chrome 159)
      - Decision 14 of [M5b](m5b.md) has the rules and the gaps, and its [Contract](m5b.md#contract) has the headers. The core part of M5b Phase E builds it
      - alternative: the status 103, which needs no code in the client | because: some versions of nginx hang with it, and HAProxy 2.4 lost data (ran)
    - A saved text that still waits in the line goes away, when a newer text of the same field comes
    - If the server refuses an action, the line goes on. If the network gives no answer, the action gets "No answer", and all behind it "Not sent"
18. The answer in two pieces moves to [the release after M5](#for-the-release-after-m5) (owner, 2026-12-30). In M5, an action over HTTP that calls `Async` gets one answer, when the work is complete ([M5b](m5b.md), decision 15). The JSON request for the first tree works this way already.
    - The cost: with decision 17, the next click waits until the report is there. In v0.39.12 it does not wait, but the report never comes
    - The reader in `transport/answer.ts` already knows two pieces. It stays, and no answer of M5 has a second one

**The first load (Phase F)**

19. The lock of all forms at the first load goes. The user can type at once.
    - because: the lock removes the focus and the typed letters (ran in Chrome)
    - A form with `data-lvt-redact` waits for the client, and the browser does not post it. Without this rule, the browser sent a private value (ran)
    - Before the script loads, no rule can stop the browser. The docs say this

**A page that is gone, and old data (Phases C and D)**

20. After a break, the client says in the address of the WebSocket that a WebSocket already brought this page: `lvt-page=<name>.<id>~back`. If `Mount` then gives `ErrNotFound` or a refused topic, core closes with the code 4001. The page loads again and shows 404 or 403.
    - because: today the page stays open for ever with the old record, and core cannot see that this is no first connection (ran)
    - The mark comes only after a first tree over a WebSocket. The page id alone is not enough, because a page that began over HTTP has it too. In the trial, such a page then loaded a second time for nothing (ran)
    - No loop is possible, because the new page connects without the mark. A `Mount` that fails only on the WebSocket loads the page one time after each break (ran)
    - A client inside a page that it does not own never sends the mark, so it works as today | because: it cannot load the page again. In the trial it connected 7 times in 6 seconds
    - Core removes the mark before `Mount`, as `~full` and `~wait`
    - alternative: core remembers the pages | because: after a restart, or on a second server, it knows none of them
    - [M5h](m5h.md), decision 16, promised a note for a refused topic after a break. It is the third note, if text is not sent. Without such text, the page loads again
21. The code 4001 ends the connection, and the client does not connect again. After 1 second it loads the page with `location.replace`, as today. Text that is not sent holds the page, with the third note.
    - because: 4001 means a session that ended, or a page that is gone. A connection after it brings the same answer
    - The second gives the answer of the action time to set its cookie, as today
    - A client inside a page that it does not own connects again one time, as today
    - A page that comes back from the cache of the browser after 4001 does not connect again by itself
22. If the page can show old data, a fourth kind of note says so. It is `role="status"`, it takes no focus, and it goes away by itself.
    - alternative: also after 10 seconds without a connection | because: the owner wants a note for a lost connection only after a click (2026-12-30)
    - If the connection is good, but a `Mount` after a signal or a `Remount` failed: "New data did not arrive. This page can show old data." This is the answer of the owner in [M5i](m5i.md)
      - Core sends `{"old":true}` at the second failure in a row, or at the first one if nothing tries again. After the next good `Mount` it sends `{"old":false}`, also if the page did not change | because: a failed refresh sends nothing today, so the client cannot know it (read, `run.go :: settle`)
      - Core sends it only to a client that has `lvt-wire` in its address, so an older client gets no unknown message
      - A new connection starts without the note. If its `Mount` fails, no first tree comes, and the page shows no note until a click
    - Only one note shows. The sequence is: the page is gone, a new page waits, a lost click, old data
    - Its state is `old`, and the app controls it as decision 14 says

**A browser that is gone, and a slow one (Phase D, core)**

23. Core closes a page after about 3 minutes without a sign of its browser, but only if this browser sent a ping before. The lead decided it and told the owner (2026-12-30).
    - because: today core does nothing, and only the operating system finds such a browser. [M5b](m5b.md#phase-f-the-memory) has the times: up to 16 minutes, and longer behind some proxies
    - Each message of the browser is a sign. The time in which core does not read, because clicks wait for a slow action, does not count
    - The close code is not 4001, so the client connects again when the user comes back
    - A script or an older client that never sends a ping keeps its connection, as today
    - The client sends one ping when the user hides the tab, and then none (read, `connection.ts`). So this rule must not close a hidden tab with a good connection, because the user then loses the selected row (question 2). The audit of Phase D chooses: a rare ping in a hidden tab, or no limit for it (open)
24. The queue of a slow browser has a limit in bytes too, and not only 50 messages. The lead decided it and told the owner (2026-12-30).
    - because: with messages of 100 KB, one page can hold 5.6 MB until its connection closes (ran, [M5b](m5b.md#phase-f-the-memory))
    - At this limit, core does the same as with 50 messages ([M5b](m5b.md), decision 17). One message that is larger than the limit still goes out if nothing waits before it
    - Phase D measures the size of the limit. A large first tree and an update after it must not close a good connection (open)

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| client | `dom/link-interceptor.ts`, `dom/page-tags.ts`, `livetemplate-client.ts`, `tests/navigate.test.ts`, `tests/navigation.test.ts`, `tests/page-tags.test.ts` | 1 |
| client | `transport/connection.ts`, `transport/request-line.ts`, `transport/answer.ts`, `upload/file-request.ts`, `transport/parts.ts`, `transport/page-token.ts`, a test for each. `transport/websocket.ts` goes | 2 to 6, 10 to 13, 17, 18, 20, 21 |
| client | `livetemplate-client.ts`, `state/repair.ts`, `state/open-actions.ts`, `state/form-lifecycle-manager.ts`, `event-spec.ts`, `types.ts` | 3, 4, 7, 8, 15 |
| client | `dom/page-listeners.ts` (new?), `events/attach.ts`, `dom/focus.ts`, `dom/directives.ts`, `dom/reactive-attributes.ts`, `dom/hash-link.ts`, `dom/invoker-polyfill.ts`, `dom/observer-manager.ts` | 9 |
| client | `dom/lost-note.ts` (new?), `state/patch.ts` (from M4b), `dom/loading-indicator.ts`, `events/line.ts` | 8, 14 to 16, 22 |
| client | `dom/form-disabler.ts` (goes), `dom/redact.ts` | 19 |
| client | `tests/connection.test.ts` (new?, from the 43 tests), `tests/websocket.test.ts`, `tests/heartbeat.test.ts`, `tests/visibility-reconnect.test.ts` | 2 to 11 |
| core | `internal/session/registry.go`, `internal/send/parts.go`, `connection.go` | 12, 23, 24 |
| core | `template.go`, `http_page.go` (new? from M5b Phase E), `mount.go`, `prefetch_test.go` | 1, 5, 7 |
| core | `page_id.go`, `connection.go`, `run.go`, `reads.go`, `internal/send/response.go`, `testdata/wire.ts` | 20, 22 |
| core | `async.go`, `http_page.go` (new?), `run.go`, as a part of M5b Phase E | 17, 18 |
| core | `inspect/stages.json`, `inspect/lines.go`, `inspect/browser.go`, `inspect/exampleapp/data/`, `e2e/inspect/connection_test.go` (new?) | [Contract](#contract) |
| core | `docs/design/update-flow-details.md`, `docs/references/navigate.md`, `docs/references/client-attributes.md`, `docs/references/server-actions.md`, `CHANGELOG.md` | all |
| lvt | `internal/generator/auth.go`, `internal/kits/system/multi/templates/auth/handler.go.tmpl` | 1 |
| lvt | The layout templates of the kits, their golden files, `testing/websocket.go`, `e2e/rendering_test.go`, `testing/chrome.go`, `e2e/connection_test.go` (new?) | 1, 8, 12, 14 |
| docs | `content/client/index.md`, `content/reference/client-attributes.md`, `content/reference/navigate.md`, `content/recipes/ui-patterns/navigation/`, `content/recipes/apps/slow-page.md`, `examples/slow-page/`, `e2e/helpers_test.go`, `examples/connection/` (new?) | 1, 8, 12, 14, 17 |

## Assumptions to verify before building

- A link that the browser loads is slower than the exchange of today (ran, 2026-12-26, Chromium 147). The heading of a small page comes 25 to 29 ms later, and of a page with 5 style sheets and 5 scripts 39 to 52 ms later. On a page of 360 KB the heading comes 114 to 126 ms earlier, but the first click works 78 to 248 ms later. Phase A has the times of the finished code.
- If a page connects again while core still holds its old WebSocket, core gives the page id to the new one. `takeover.go` does this (read).
- Chrome and Safari on a phone: a `pageshow` from the cache of the browser finds a closed WebSocket. No test had a real phone.
- The 401, 403 and 404 of decision 5 come also from an app with its own sign-in in front of the handler.

## What can start now

- **Phase A**, when Phase C of [M5e](m5e.md) is merged. Both change `livetemplate-client.ts`.
- **The note as a new file**, with the text, the look and the switch of decision 14.
- **Phase C** waits for the core part of M5b Phase E and for M5c Phase C. M5c brings the redirect that the states need.
- **The core half of decision 17** and the one answer of decision 18 belong to M5b Phase E.

## Phases

Each phase starts with its audit, and changes this plan before the code. At its end, "What this phase showed" records only surprises.

The 43 tests of the trial (`A1` to `G1`) sort this way. On the client of M4b 36 fail (ran), but not each one is a fault:

| Tests | What |
|---|---|
| A4, A7, B1, B2, B4 to B7, E1, E2, E6 to E9, F4 to F6 | Stay |
| A1 to A3, C5 | Change: the action is lost, and the note comes |
| A5, A6, D2 | Change: they look for `lvt:lost` and the note |
| B8, E4 | Change: they use the HEAD request and the exchange of the page. The new ones use `disconnect` during a try, and a second `connect` |
| C1, C2, C4, E5, G1 | Pass with M4b, and stay |
| B10, C3, C6 | Fail only because of the test: a false clock, an older core, an old name. Repair the test |
| C7, D1 | Change: the second request starts after the first answer |
| B3, B9, D3, E3, F1 to F3 | Go, with the exchange of the page, `autoReconnect` and the saved clicks |

### Phase A: links

- [x] `/simplify` on the diff, in one pass without other agents.
- [x] `TestLinkToOtherPath` and `TestLinkToOtherQuery` in Chrome, with and without a WebSocket: Back shows the typed text and the old scroll position. With a WebSocket, a link that changes the query keeps the typed text, and Back loads the page. The text after Back needs the complete Chrome (ran, 159), because headless-shell keeps no page in memory.
- [x] `git grep handleNavigationResponse` in the client finds nothing.
- [x] The time from the click until the page shows, in turns with the released pair and a second copy of it as a control. "What this phase showed" has the times.
- [x] `TestLinkLoadsAtClick` in Chrome, with and without a WebSocket: a press that ends beside the link, a scroll and a long touch send no request. A change of the data or of the user during the press shows on the page. A click on a slow page runs `Mount` one time over HTTP. With the first form of this phase the test fails.
- [x] `TestBackToOtherQuery` in Chrome, with and without a WebSocket: after Back, the page has only the query of its address and the user of now. The scroll position stays. An address with a part after `#` keeps it, and the page shows this part. Two steps in 20, 60 or 250 ms end at the right page.
- [x] `TestBackSendsNoForm`, `TestBackInOpenPage` and `TestBackAfterSave` in Chrome: Back sends no form again. A step that changes only the part after `#`, or an entry of the app with the same address, keeps the page. Back waits for a save.
- [x] `TestPrefetchOfApp` in Chrome, and `TestEarlyLoad` in Go: a speculation rule of the app, with `prefetch` and with `prerender`, runs no `Mount`, uses up no flash and leaves none.
- [x] A generated app of lvt signs out with a form (`TestLoginMessageShowsOnce` in lvt).
- [x] `TestLinkToOwnAddress` in Chrome, with and without a WebSocket: a click on a link to the address of the page runs `Mount` one time more. Back then opens the page before it. A link that differs only in the part after `#` runs no `Mount`.
- [x] `TestSlowPage` in `docs/examples/slow-page` passes without the number `try`, and with 0 for `again`. So without a WebSocket, a link shows "Loading" at once, and the report loads one time. `slow-page.md` does not say any more that it can load two times.
- [x] `TestBackToFormAnswer` in Chrome: Back from a different page shows the answer to a form, and the server gets the form one time. The state of the app and the part after `#` stay, also if a script changed the address before the client started.
- [x] `TestPartAfterLinkToAll` in Chrome: after a link to `?`, a link to a part of the page keeps the page and its typed text, and sends no form.
- [x] `TestBackBehindStoppedLoad` in Chrome: a kept page whose load a link stopped loads again. A page with an address of the app stays.
- [x] `TestPrefetchBehindCacheHeader` in Chrome: a middleware lets the browser keep each answer, and the click still shows the page.
- [x] `TestBackAfterSignOut` in the complete Chrome: a page that comes back from memory shows nothing of the user who signed out in this tab, with a form, or in a second tab.
- [x] `TestLinkAfterAction` in Chrome: an action that runs at the click on a link goes on, also over HTTP and with a long text. After an action, the next page has its result.
- [ ] In Firefox, a click opens the page. No computer of the work had Firefox.

What this phase showed (2026-12-31):

- **Back from memory kept the page of the old user without a WebSocket.** The exchange fetched the page at Back, so this occurred only with full loads. The client now asks the server at each return from memory. For about one round trip, the browser still shows the old page.
- **The browser stops an open request with its page.** With the exchange, an action over HTTP went on. Now the request has `keepalive` if it is short. A longer one holds the link for at most 1 second.
- **A form with a file stops if it is on its way at a click on a link to a different path,** as on each other website. With the exchange its request went on (read).
- **Back between two queries counts a page view** in the analytics of lvtpb, because the page loads. A click between them counts none.
- **A small page shows later than in the released version** (medians from the click until the page shows, in turns, 2026-12-31). The control is a second copy of the released pair. The first three numbers are from Chrome 159 on a rented computer, the others from Chromium 147 on a different one.

  | Page | Released | Control | Now | Released | Control | Now | Clicks |
  |---|---|---|---|---|---|---|---|
  | Small, 50 ms delay in each direction | 120 ms | 120 ms | 125 ms | 128 ms | 128 ms | 158 ms | 24 |
  | Small, no delay | 23 ms | 22 ms | 25 ms | 26 ms | 27 ms | 61 ms | 24 |
  | 1,530 links, no delay | 137 ms | 130 ms | 154 ms | 355 ms | 360 ms | 257 ms | 24 |
  | 2 seconds on the server | 2,021 ms | 2,020 ms | 2,030 ms | 2,029 ms | 2,028 ms | 2,059 ms | 8 |

  A second round on the rented computer gave the same differences within 4 ms.

  The browser starts each page from zero and runs its scripts. The exchange did not do this. The lead decided that no new design repairs it.
- **Back between two queries over a WebSocket also shows later than in the released version** (medians, 14 steps each in turns, Chromium 147, 2026-12-31). The reason is the same, and the client also waits for one frame.

  | Page | Released | Control | Now |
  |---|---|---|---|
  | Small, 50 ms delay in each direction | 121 ms | 121 ms | 148 ms |
  | Small, no delay | 20 ms | 21 ms | 51 ms |

  Without a WebSocket, Back is faster than before, because the browser keeps the page: 13 ms and not 122 ms with the delay.
- **A page without LiveTemplate can come back from memory with the data of the user before.** This is normal in browsers. With `Cache-Control: no-store`, Chrome loaded the page again in 10 of 10 runs, because the login cookie had changed. Without it, the old page came in 4 of 10. After only a change of the data, a page with `no-store` can still come from memory (1 of 3). `navigate.md` in docs says it.
- **Ctrl and a click right after typing can open a page without the last text.** The browser opens the new tab by itself, and the save is still on its way. This was so before this phase.
- **Back during the wait for a save goes one page too far.** A browser alone stays on the page if the user goes back while a link loads (ran). The wait is at most 1 second, and only with a save that has no answer. The page cannot stop Back to a different page, so this stays.

### Phase B: modules without a page

- [ ] `/simplify` on the diff.
- [ ] `connection.test.ts` has one test for each row of the state table, and one for each change that is not in it. Also a silent WebSocket, a request for the page without an answer, an error in each hook, and an app that ends the connection and starts it again inside a hook.
- [ ] `request-line.test.ts`: a refusal, no network, a file beside the line, a newer text of one field, and a page that goes away.
- [ ] `TestParts` in Go and `parts.test.ts` read the same recorded parts. A random test cuts texts with characters of 1 to 4 bytes.
- [x] The modules know the messages of 2026-12-30 (ran, client `3aa1cdf`). These are the close code, two addresses, the hidden tab and the question for an action. The mark `~back`, the headers of a posted action and a page with "Loading" are there too. The tests of the modules fail without each rule. `connection.random.test.ts` ran 100,000 sequences.

### Phase C: the new connection

- [ ] `/simplify` on the diff.
- [ ] `TestGoneAfterABreak` (new) in Chrome: the record goes away during a break, a topic is refused, and the work of `Mount` says `ErrNotFound`. Each time the page shows 404 or 403 after one load. A page that began over HTTP, an embed and a first connection load no page again. A `Mount` that fails only on the WebSocket loads the page at most one time after each break. `TestGoneInChrome` still passes.
- [ ] The tests of the first row of the table pass, except F4, which waits for Phase D. B8 and E4 pass in their new form.
- [ ] A test compares the listeners, timers and observers before `connect` and after `disconnect`, also after five connections.
- [ ] `TestConnectionInChrome` (new) with a real server: the server goes away for 1 second. The connection is back in less than 3 seconds after the stop, and the forms work.
- [ ] The same test with a proxy that refuses the WebSocket during a break: the page goes on over HTTP. When the proxy permits it again, the page is `live`.
- [ ] A person who signed out in a different tab sees the sign-in page after the server closes the connection. If the first try gets 403, the page does not load again.
- [ ] The same person has text that is not sent. The text stays, and the third note shows with a link to the sign-in page.
- [ ] A return to the tab in less and in more than 2 seconds without a pong. A selected row stays selected with a good connection.
- [ ] `TestBackToHTTPPage` (new) in Chrome: a page without a WebSocket comes back from the cache of the browser, and the next click works.
- [ ] A page without a WebSocket has work of 40 seconds in `Mount`. "Loading" shows, the result comes, and the work runs one time. Also if the user leaves the tab and comes back during it.
- [ ] A network that swallows the WebSocket: the first page works after 3 seconds, and the next page of the tab at once. A 404 without the header of core loads nothing.
- [ ] With a false clock: 1,000 pages lose the server at one moment, and no 100 milliseconds have more than 25% of the first tries. A server that closes each new connection after the first tree gets at most 5 tries from one page in 30 seconds.
- [ ] `git grep -nE 'useHTTP|wsRetryFailures|connectGeneration|navigationEpoch|autoReconnect'` in the source of the client finds nothing.

### Phase D: the note, and a slow network

- [ ] `/simplify` on the diff.
- [x] Before the code, the owner sees the note in a picture of a phone, in light and dark colors, and answers question 6 (2026-12-30).
- [ ] `TestOldDataNote` (new) in Chrome: a database that does not answer after a signal gives the note, and its next answer removes it, also if the data did not change. A server that is away for 12 seconds gives no note until a click. A typed text and its cursor stay.
- [ ] A5, A6, C5, D2, F4 and A1 to A3 pass in their new form. Each names the text that shows.
- [ ] `TestLostClickInChrome` (new): a click during a break, a click whose answer does not come, a submit, and a click on a dead connection. The last one shows the note after at most 12 seconds. A screen reader gets the text (`role="alert"`).
- [ ] The content of the app shows in the note, also after an update of the page around it. With an open dialog, the x of the note works, and the note stays when the dialog closes. Also with the policy `default-src 'self'`.
- [ ] `TestNoteOfTheApp` (new) in Chrome, for each of the five states: the text of the app shows. An element without content shows nothing, also with a space and a comment in it. An empty value without content turns off both lost clicks. `lvt:lost` comes in each case with the state.
- [ ] The same test with the policy `default-src 'self'`: the default look is there. A class and a rule for `[data-lvt-note]` change the colors and the place, without `!important`. The class is on the element of the app. The look stays if the page sets `document.adoptedStyleSheets` itself.
- [ ] `TestSilentBrowserIsClosed` (new), with a false clock: a page closes after 3 minutes without a sign. A client that never sent a ping stays, and so does a page behind a slow action. In Chrome, a tab that was hidden for more than 3 minutes still has its selected row.
- [ ] `TestQueueInBytes` (new): a browser that reads nothing gets messages of 100 KB, and its page never holds more than the limit. One message that is larger than the limit arrives. `TestUpdatesFasterThanTheSocket` still passes.
- [ ] `TestLargePageSlowNetwork` (new) in Chrome through a slow proxy: a page that needs 40 seconds arrives with 1 connection, as the first tree and as a later message. It fails before the change.
- [ ] A client without the format number in its address gets one message, and `Mount` never sees the number. `RecordWSFrames` gives a message of 100 KB as one message.
- [ ] `go test -bench 'CompositeUpdate$' -benchmem .` has the same allocations as before, for a message of less than 16 KB.
- [ ] A text of 900 KB at 50 KB in a second keeps its connection. If not, the audit finds a different sign for decision 13. The same text on a dead connection gives the note after at most 12 seconds.
- [ ] `TestLostTextStaysOnItsRecord` (new): the trial of decision 16 in Chrome. No record gets the text after the break, and the note shows. A click on a different button does not remove this note. If the page shows the same record, the next key saves the full text and removes it.
- [ ] `examples/connection` in docs shows a break, the note, and the text, the look and the event of the app. Its browser test passes.

### Phase E: one action after the other

- [ ] `/simplify` on the diff.
- [ ] `TestTwoClicksOverHTTP` (new) in Chrome: 20 fast clicks on "+1" give 20. `TestM5TwoPostsLoseOne` of the trial sends its requests itself, so it does not prove this step.
- [ ] `TestAsyncOverHTTPInChrome` (new): an action asks for slow work, and a second click comes during it. The result shows, and then the second click runs. With a `WriteTimeout` shorter than the work, the result still comes. Behind a middleware without `Unwrap`, the page shows "No answer".
- [ ] A request with a file breaks before and after the end of its body, with HTTP/1 and HTTP/2. Both give "No answer", and the form keeps its file.
- [ ] `TestNoSecondRun` (new) in Chrome: the server runs an action and closes the connection without an answer. Each click runs one time, with HTTP/1 and with HTTP/2, and also with a close at 0 ms. A generated app of lvtpb is one of the servers.
- [ ] The answer to a file comes after the answer to a later click: the page shows both changes.

### Phase F: the first load

- [ ] `/simplify` on the diff.
- [ ] `TestM5Lock` of the trial in Chrome: the typed text and the focus stay.
- [ ] `TestRedactBeforeConnect` (new) in Chrome: after a submit before the connection, no request has the private value. The form goes out after the connection. If no connection comes, the note comes.
- [ ] `git grep FormDisabler` in the client finds nothing.

### Phase G: end

- [ ] `/simplify` on the diff.
- [ ] The rules `s` are green, and `TestRoadmapTable` passes with 50 of 52.
- [ ] Each line "Not true today" of the section Connection in `update-flow-details.md` is gone, or names a later step.
- [ ] All suites of core, client, lvt and docs pass, with the browser tests.

## Constraints

- Core and client come out as one pair, with all of M5. The parts and the attribute of decision 7 need both.
- tinkerdown calls `connect(selector)` and `disconnect`, with `wsUrl` and `liveUrl`. Browser tests wait for `isReady()` and `data-lvt-loading`, and pages read `ws`. All of these stay.
- After decision 17, two actions of one tab do not run at the same moment without a WebSocket. So the test of M5b Phase E with a fast and a slow action is only for the server, and it stays.
- No new option. The 2, 3, 10, 12 and 30 seconds, the 3 minutes, the 16 KB and the limit of the queue are constants.
- Nothing is pushed or released.

## Known gaps

- After each break, an opened row closes, and text in it that is not saved is lost ([M5i](m5i.md), decision 3). So a connection that counts as dead by mistake costs more than a new try.
- Without a WebSocket, a click waits for slow work of the action before it. nginx ends a request after 60 seconds without data, so a longer report gives "No answer". The release after M5 repairs both.
- After a pause, a phone frequently has a dead connection. The first click can then get the note, because the client saves no click.
- The first tree sends the page a second time, and without compression, if the app did not turn it on. This is the largest cost on a slow network, and no milestone has it.
- Without a WebSocket, a request with a file goes beside the line. If a click at the same moment changes the same stored field, one change is lost. This is also a known gap of M5f. M5i removes the stored fields, and with them this gap.
- Over HTTP there is no ping. An action on a dead network waits until the browser ends it, and the loading bar shows during this time. Only the request for the page has a limit (decision 5).
- If the server answers pings but its first tree never comes, the page stays in `connecting` (ran). The client cannot see a difference to a slow `Mount`, and HTTP would run the same `Mount`.
- If the user closes the tab with the note on the page, the text that was not saved is lost. If the page shows a different record after the break, the text stands in the field of this record. The next key then saves it there (known gap of M4b, `data-key` on the form ends it).
- Decision 13 sees only what the browser still holds. Of 20 MB, the first 2.7 MB were already in other buffers (ran). So a text under the limit of core can wait there on a slow network, and the connection then counts as dead (open).
- After decision 11, a return to the tab does not run `Mount`. An app that changes data without a `Publish` or a signal of M5i then shows old data until the next action.

## Contract

The states:

| State | Meaning | An action of the user |
|---|---|---|
| `off` | Before `connect` and after `disconnect` | lost, "Not sent" |
| `connecting` | The first try of this page | waits. The browser posts a form itself, but not one with a private field |
| `live` | The WebSocket brought the page | goes over the WebSocket |
| `http` | HTTP brought the page | goes into the line |
| `waiting` | No connection. The next try comes later | lost, "Not sent" |
| `reconnecting` | A try runs, and the page has no connection | lost, "Not sent" |

The changes. Each other change is an error:

| From | When | To |
|---|---|---|
| `off` | `connect` | `connecting` |
| `off` | The page comes back from the cache of the browser, but not after 4001 | `reconnecting` |
| `connecting`, `reconnecting` | The first tree comes over the WebSocket | `live` |
| `connecting`, `reconnecting` | The WebSocket is off, did not open in this try or on the last page, opened and brought nothing, or closed before the first tree. HTTP brings the page | `http` |
| `connecting`, `reconnecting` | None of the two | `waiting` |
| `live` | The WebSocket closed, or is dead | `waiting` |
| `live`, `connecting`, `reconnecting`, `http` | The server closed with 4001. The client then loads the page, or an embed calls `connect` again | `off` |
| `http` | A try brings the first tree over the WebSocket | `live` |
| `http` | A request of the line got no answer from the network. A request with a file does not count | `waiting` |
| `waiting` | The wait is over, the network is back, or the user is back | `reconnecting` |
| `connecting`, `reconnecting` | The first message is a redirect of M5c, also if the client waits with it or does not follow it (M5c, decisions 4 and 22) | `off` |
| Each state | `disconnect`, or the browser leaves the page (`pagehide`) | `off` |

Rules `s`, for the way out. The first rule that fits decides, and the number of lines stays six:

| | When | Then |
|---|---|---|
| s0 | The client is not connected, and this is not the first try | do not send, and tell the user |
| s1 | It is the first try of this page | keep the message, and send it when the connection is there |
| s2 | The user chose a file in the form, in an input without `lvt-upload` | an HTTP request beside the line |
| s3 | The page uses HTTP, and a request is open | wait for its answer |
| s4 | The page uses HTTP | an HTTP request |
| s5 | None of these | the WebSocket |

The promise of this stage in `stages.json` today is "The connection loses no action". The new one is "An action arrives one time, or the user sees that it is lost".

Parts: the address of the WebSocket has `lvt-wire=<number>`, the number that the ping has today. A text that starts with `+` has more parts behind it, and one that starts with `=` is the last. The rest of the text is a piece of the message. A message that starts with `{` is complete. The page id in the address has `~back` behind it after a break (decision 20).

Old data: `{"old":true}` and `{"old":false}` are messages of their own, and only on a WebSocket. They take the next type in `testdata/wire.ts`.

The attribute and the events:

- `data-lvt-connection` has the name of the state.
- `lvt:connection` on the wrapper has `{from, to, because}`. The reasons for `http` are "the server has no WebSocket", "the WebSocket did not open", "the server gave no sign" and "the WebSocket closed before the page".
- `lvt:lost` has `{state, action}`, with one of the five states of the table. `action` is there only for `unsent` and `unknown`. The event for the end of `old` and `waits` is open, and Phase D decides it.
- `data-lvt-lost="<state>"` names the element of the app for a state (decision 14). An empty value is for `unsent` and `unknown` together.
- `data-lvt-note` is on the note, for the CSS of the app.

The states of the note:

| State | When it shows | Its end |
|---|---|---|
| `unsent` | An action never went out | The user closes it, or a later action works |
| `unknown` | An action went out, and no answer came | The same |
| `old` | The page can show old data (decision 22) | It goes away by itself |
| `waits` | A new page waits for text that is not sent (decision 22 of [M5c](m5c.md)). It has a link | It goes away when the page change does not wait any more |
| `moved` | The page is gone, and text is not sent (decisions 5, 20 and 21). It has a link | It does not close after a later action |

## Risks to act on

- **High: the client says "Not sent", but the server ran the action, and the user does it again.** Act: "Not sent" only comes if the message never went to `send` or `fetch`. The test of each state looks at the messages that the server got.
- **High: a good connection counts as dead, and the page starts again.** Act: `TestLargePageSlowNetwork` and a slow action run together, with pings, in Phases C and D.
- **Medium: M5b, M5c, M5d and M5e change `livetemplate-client.ts`.** Act: only one part at a time works on this file. The sequence is M5e Phase C, then Phases A here, M5c Phase C, and Phases C, E, D and F here.

## For the release after M5

The owner moved this out of M5 on 2026-12-30. The design stays here for the next plan.

### Decision 18: an answer in two pieces

18. Core sends the answer in two pieces, if the action asked for slow work with `Async`. The first piece ends the action, so "Loading" shows and the line goes on. The second one brings the result. The JSON request for the first tree does the same, if `Mount` has an `Async`.
    - The result does not use the data of the first request, because a later click can have changed it. Core loads the stored fields, runs `Mount` again, and then uses the result. After M5i there are no stored fields, so core only runs `Mount`
    - The cost: `Mount` runs one more time, and the result does not find a field without a tag that the action set
    - The copy of the page in core counts the open work. Otherwise the answer to the next click ends "Loading" too early (open: M5b Phase E)
    - If the answer ends without its second piece, the client asks for the full page, and the user sees "No answer". In a trial, a `WriteTimeout` shorter than the work gave exactly this: the first piece, and then an error (ran)
    - So core takes the write limit away after the first piece is out, with the same code as decision 6 of [M5f](m5f.md). It sets the limit again for the second piece. If a middleware has no `Unwrap`, core cannot do this, and the log has one warning (open)
      - because: each app with the usual limit of 15 seconds otherwise finds this fault in production. Over a WebSocket, such work has no limit today
    - While the work runs, core writes an empty line each 20 seconds, with a short limit of its own. The usual limit of nginx is 60 seconds without data. With a limit of 3 seconds, nginx cut a report of 6 seconds, and an empty line each second prevented this (ran)
    - `Shutdown` ends such work, as it does over a WebSocket. `Server.Shutdown` alone waits for it (ran)
    - An open answer counts for `WithMaxConnections` and `WithMaxConnectionsPerGroup`. Today both count only WebSockets (read)
    - If three such answers are open, the line waits until one ends. A browser opens six connections to a server without HTTP/2. With six open answers, a click waited 4 seconds (ran in Chrome). M5f uses two for files
    - alternative: keep the answer until the work is complete, as in decision 15 of M5b | because: with decision 17, a report of 20 seconds then stops each click for 20 seconds
    - The first piece arrived alone through the compression of chi and of `gzhttp`, and through a proxy in Go (ran). Behind `http.TimeoutHandler` or a middleware without `Unwrap`, `Flush` returns an error, and a small piece waits as in decision 15 of M5b (ran). The middleware in the lvt kits `multi` and `single` has no `Unwrap` (read), and M5f Phase C repairs it. For nginx, core sends `X-Accel-Buffering: no`. With gzip in nginx, the first piece came alone only with this header (ran)
    - A redirect in the second piece has its flash in the message, as over the WebSocket, because the headers are already gone. Decision 5 of M5c names this
    - The second piece sets the cookie of a flash as a WebSocket does, because the headers are already gone ([M5c](m5c.md), decision 5)

Two pieces of an answer: each piece is one complete message on its own line. JSON has no line end inside, so the client reads line by line. The client ignores an empty line. The first line has the reply, and `"more":true` if a second one follows. The second one is a push with `answers`, as over the WebSocket.

Core must know that the client can read two pieces. A page that was open during the update has the older client, which reads one JSON value. The header `X-Lvt-Page` can be this sign (open).

Make sure before the build that a hosted proxy lets the first piece and its empty lines through. nginx and a proxy in Go were in the trial.

- [ ] A report of 3 minutes comes through nginx with its usual settings.
- [ ] `TestAsyncAnswerInTwoPieces` (new, core): the client gets the first piece before the work ends, through chi with compression. Also behind `http.TimeoutHandler`, where one answer has both. The server waits for a sign of the client, and not for a time.
- [ ] In Chrome: "Loading" shows, a second click gets its answer, "Loading" stays, and then the result comes. The page also shows the change of the second click. With a `WriteTimeout` shorter than the work, the result still comes. Behind a middleware without `Unwrap`, the page shows "No answer", and "Loading" ends.
- [ ] An empty line goes out each 20 seconds. An open answer counts for `WithMaxConnections`, and its end gives the place back.
- [ ] A click during the work gets its answer, and `.lvt.Pending` stays true. The second piece then has the change of this click and the result.
