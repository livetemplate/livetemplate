# Plan: M5d, the connection in the client

After M5d, the client always knows if it has a connection, and the user sees each click that is lost. A slow network with a large page works too, and actions without a WebSocket keep their order.

The words of [m5.md](../m5.md) apply here. A break is the time in which the page has no connection to the server. A try is one attempt to connect again. The note is a small message that the client shows after a lost click. A part is a piece of a long message.

Each statement about the code has a mark. (ran): a test shows it. (read): only the code shows it. (open): it depends on a step of M4b or M5b that is not built yet.

## State

The owner answered questions 1 to 5 on 2026-12-26, each as recommended, and question 6 on 2026-12-30. The owner's short page is [m5d.md](../m5d.md).

Done: this audit (2026-12-25), and a second agent that tried to refute it. The audit ran the 43 tests of the trial on the client of today and on the client of M4b. The second agent ran small trials with core, with middleware and in Chrome. It changed decisions 5, 6, 12 to 18 and the states. The owner approved the page on 2026-12-26. The new files of Phase B came on the same day. A second audit on 2026-12-30 compared this plan with core `e1756c75` and with the client branches of that day. It answered the four points of links with trials in Chrome, and it added decisions 20 to 22. The modules of Phase B know the messages of that day (client `3aa1cdf`). Phase A is built on 2026-12-31. Its attack found that a fetched page can show the wrong user, and the repair is in decision 1. Next: the note as a new file.

| Phase | What | Repos | Tool lines | Waits for | Status |
|---|---|---|---|---|---|
| A | The browser loads links to other paths | client, lvt, docs | 0 | Phase C of [M5e](m5e.md), because it is built and changes the same files | Built, attacked and repaired on 2026-12-31. Open: the sign-out of a generated app with a second tab, and Firefox |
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
| 3 | Does the browser load links to other paths in the usual way? | Yes. Asked again with the measured times: yes, and the browser fetches the page when the mouse button goes down |
| 4 | Without a WebSocket, can the user click on while a report runs? | Yes, with an answer in two pieces. Moved to the release after M5 on 2026-12-30. In M5, the click waits |
| 5 | Does the client send a typed text again that the server never got? | No. The text stays on the page, and the note comes |
| 6 | Does the page also show a note without a click, when the connection is away for more than 10 seconds? | No, only after a click (2026-12-30) |
| 7 | An app has a sign-out link that works by GET. The browser fetches a link when the button goes down, also at the start of a scroll on a phone. Does the client leave out links that look like a sign-out? | Yes, as decision 1 says. The lead decided it and told the owner (2026-12-30) |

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

1. The browser loads a link to a different path in the usual way. A link that changes only the query still changes the page without a load, and Back between two such addresses too.
   - alternative: repair the exchange of the page in the client | because: scripts of the new page do not run (ran), and Back loses the typed text and the scroll position (ran). The exchange needs 534 lines, and two faults of the connection exist only there
   - Without an open WebSocket, the browser also loads a link that changes the query. With one, the rule below leaves out the own path, because the client changes this page itself
   - Without a WebSocket, a link loads the new page one time, and "Loading" shows at once. The lead decided it and told the owner (2026-12-30)
     - because: today the client gets the page of the link, then connects again and gets it a second time. So the slow work of `Mount` runs two times (ran). The old page also stays until this work ends. The request of the client over HTTP does not say that it can show "Loading" (read)
     - The load by the browser repairs both, so no new code is necessary
   - A click on a link to the address that the page shows runs `Mount` again, as the browser does without the client. The history gets no new entry. The lead decided it and told the owner (2026-12-30)
     - because: today the client does nothing (read, `dom/link-interceptor.ts`). So a link such as "Try again" needs a new number in its address. The example `slow-page` of docs has the number `try` for this, and then loses it
     - A link that differs only in the part after `#` stays as it is today
     - Without a WebSocket, the browser gives this address as `Referer`. Core knows a click by `Sec-Fetch-User: ?1`, and "Loading" shows. A page that loads itself again does not have this header (ran). A browser that does not send it waits for the work, as before
     - A link with `lvt-on:click` to this address runs only its action
  - `lvt-nav:no-intercept` stays, for a link that changes the query
   - The browser fetches the page when the mouse button goes down, with a speculation rule of the kind `prefetch` and the eagerness `conservative`. No option turns it off
     - alternative: the usual way without it | because: a small page then shows 25 to 29 ms later than today (ran)
     - alternative: `prerender` | because: it was not better on the small page without delay (ran), and it runs the scripts of a page that the user can leave unopened
     - The cost: `Mount` also runs if the user moves away and does not open the link. A browser without speculation rules loads the page at the click
   - A fetched page has four dangers. Each has one repair. All ran in Chrome on 2026-12-30, on a plain server, and the one for the flash with core:
     - **A link that changes data by GET.** The browser fetched a sign-out link when the button went down, also if the user moved away. It also did so at the start of a scroll and after a long touch, with touch events of the developer tools. The rule leaves out a link with `rel="nofollow"`, `download` or `target`, a link in `lvt-nav:no-intercept`, and an address with `logout`, `signout`, `log-out` or `sign-out`
       - because: the address of a sign-out frequently belongs to a different handler, so core cannot refuse the request
       - lvt generates `<a href="/auth/logout">` today (read, `internal/generator/auth.go`). The new code uses a form with POST, and the route keeps GET for the pages of today
       - It also leaves out `data-confirm` and `onclick`, because such a link asks a question before it changes data. The fetch does not wait for the answer. Decided by the agent of Phase A
       - The rule is only for links in the wrapper of the app. The other links of the page are not of the client
       - alternative: only `rel="nofollow"` | because: the apps of today do not have it, and a scroll then signs the user out
       - The cost: an address with a different name, for example `/bye`, needs `rel="nofollow"`. The docs say so
     - **An old page after a sign-out.** The fetched page belongs to the page that fetched it. After a change of the cookie, the click still showed the page of the old user, also with `no-store` and `Vary: Cookie`. The same occurs for each way to the address: a form with a redirect, a script, the keyboard, a new tab, and after Back. A page without LiveTemplate then stays wrong (ran). Decided by the agent of the repair: **a fetched page serves one press**
       - The rule goes away when the press ends without a new page, and when the page leaves. The browser then drops its pages. The client does not look at the kind of the click
       - The rule comes back after the next frame. In the same task as the end of the old rule, a new rule brings the old page back. In a later task it does not (ran, Chrome 128, 136, 145 and 159)
       - alternative: the rule never comes back in this page | because: one scroll that starts on a link then makes all later links slow
       - The navigation starts in a later task than the end of the rule. In the same task, Chrome showed the old page in 10 of 10 runs, and in 0 of 120 with this (ran, Chrome 159)
       - An action after the press makes the page old too. The client keeps the number of the last action before the press. If it changed at the click, the client opens the page itself
       - If the answer is a file or has the status 204, the browser stays and no event says so. The page then stays until the next press or the next navigation of this page, which drops it
       - The answers of core to `ctx.EndSession()` over HTTP and to `SignIn` and `SignOut` of `CookieAuthenticator` have the header `Clear-Site-Data: "prefetchCache"`. The other tabs then drop their fetched pages too. A browser without this value ignores it
       - A sign-in or a sign-out that does not call `EndSession` must send this header itself. The generated `HandleLogout` does not call it (read), so it gets the header. The docs name it for apps with their own handler
       - alternative: no fetch after the first action of a page | because: links of a page with many clicks are then slow
     - **An unopened page that leaves something behind.** If a request has `Sec-Purpose: prefetch`, core answers with 503 in three cases, and the browser loads the page at the click. Decided by the agent of the repair
       - The cookie `lvt-flash` waits. Without this, the flash was gone (ran)
       - The state has stored fields. The fetch made its page the last page of the session, so the page that the user saw lost its fields at the next load (ran, with three stores). The cost: such a page has no early fetch, and the server gets one short request more
         - alternative: core keeps the fetch as "early" and counts the visit when its page connects | because: it needs one more state in the store. It can come later without a break
       - The answer sets a cookie, for example a flash with a redirect, a sign-in or a new session. The user then saw "Please sign in" on the next page (ran). `Mount` runs again at the click
         - A new session has no exception. The page with the link already has its cookie, so this is rare, and a page that nobody opened could replace it
       - Core cannot take back what `Mount` itself does, such as `Publish` or a write to the database. It also cannot refuse a plain `http.Handler`. The docs say so
       - alternative: status 204 | because: the click then does nothing
       - alternative: build the page and keep the cookie | because: the opened page then shows the flash, and the next page shows it a second time
     - **A Content Security Policy.** Without a nonce, `script-src 'self'` stops the rule. The browser then loads the page at the click. With a nonce, the rule works if it has the nonce of the script of the client. So the client copies it. A policy can also permit it with `'inline-speculation-rules'`. After a refusal or an error, the client adds no other rule in this page, and `connect()` goes on
       - alternative: the header `Speculation-Rules` from core. It passes each policy (ran) | because: the browser then loads one more file, and core has no address of its own for it. It can come later without a break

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
| core | `template.go`, `http_page.go` (new? from M5b Phase E), `end_session.go` | 1, 5, 7 |
| core | `page_id.go`, `connection.go`, `run.go`, `reads.go`, `internal/send/response.go`, `testdata/wire.ts` | 20, 22 |
| core | `async.go`, `http_page.go` (new?), `run.go`, as a part of M5b Phase E | 17, 18 |
| core | `inspect/stages.json`, `inspect/lines.go`, `inspect/browser.go`, `inspect/exampleapp/data/`, `e2e/inspect/connection_test.go` (new?) | [Contract](#contract) |
| core | `docs/design/update-flow-details.md`, `docs/references/navigate.md`, `docs/references/client-attributes.md`, `docs/references/server-actions.md`, `CHANGELOG.md` | all |
| lvt | `internal/generator/auth.go`, `internal/kits/system/multi/templates/auth/handler.go.tmpl` | 1 |
| lvt | The layout templates of the kits, their golden files, `testing/websocket.go`, `e2e/rendering_test.go`, `testing/chrome.go`, `e2e/connection_test.go` (new?) | 1, 8, 12, 14 |
| docs | `content/client/index.md`, `content/reference/client-attributes.md`, `content/reference/navigate.md`, `content/recipes/ui-patterns/navigation/`, `content/recipes/apps/slow-page.md`, `examples/slow-page/`, `e2e/helpers_test.go`, `examples/connection/` (new?) | 1, 8, 12, 14, 17 |

## Assumptions to verify before building

- A link that the browser loads is slower than the exchange of today (ran, 2026-12-26, Chromium 147). The heading of a small page comes 25 to 29 ms later, and of a page with 5 style sheets and 5 scripts 39 to 52 ms later. On a page of 360 KB the heading comes 114 to 126 ms earlier, but the first click works 78 to 248 ms later. With decision 7 and a prefetch at the press of the button, links are faster than today from 50 ms delay in each direction. Without delay they stay 14 to 42 ms slower. The owner accepted this on 2026-12-26.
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
- [x] `TestLinkToOtherPath` and `TestLinkToOtherQuery` in Chrome, with and without a WebSocket: Back shows the typed text and the old scroll position. With a WebSocket, a link that changes the query keeps the typed text. The text after Back needs the complete Chrome (ran, 159), because headless-shell keeps no page in memory.
- [x] `git grep handleNavigationResponse` in the client finds nothing.
- [x] The time from the click until the page shows, in Chrome with 10 rounds in turns with the commit before (medians). With a delay of 50 ms in each direction it is not slower. Without delay it is at most 42 ms slower.
  - Small page: 21 ms before and 37 ms now without delay, 123 ms and 98 ms with it
  - Page with 1,530 rows: 154 ms and 170 ms without delay, 284 ms and 210 ms with it
  - Back with 50 ms delay: 115 ms and 9 ms
  - The first click on the large page works 76 ms later without delay, after 283 ms
- [x] `TestLinkPrefetch` in Chrome: a press and a release on the link run `Mount` one time over HTTP. A press that ends beside the link leaves the page as it is. A page that the browser fetched before a sign-out does not show after it, in the same tab and in a second one. This is so with `EndSession`, and with a handler of the app that sends the header.
- [ ] The same in a second tab, with the sign-out of a generated app of lvt. Its handler sends the header (`TestClearLiveTemplateSession`), but no test in Chrome has a generated app with two tabs.
- [x] `TestPrefetchLeavesOut` in Chrome: a press, a scroll and a long touch on `/auth/logout`, on `rel="nofollow"` and on `download` send no request. A generated app of lvt signs out with a form (`TestLoginMessageShowsOnce` in lvt).
- [x] `TestPrefetchKeepsFlash` in Chrome: a flash, a press that ends beside the link, and then a page by its address. The flash shows one time.
- [x] `TestFetchedPageServesOnePress` in the complete Chrome: a press, a scroll, a long touch, a stopped click, Ctrl and a click, or a click and Back. After it, a form with a redirect, a script or the keyboard shows a new page. `TestNewTabAfterPress` does the same for a new tab. Without the repair, both fail.
- [x] `TestSlowPageLoadsOnce` in Chrome: a click on a page of 1.5 seconds runs `Mount` one time over HTTP.
- [x] `TestPrefetchSetsNoFlash` in Chrome, and `TestEarlyFetch` and `TestEarlyFetchKeepsStoredFields` in Go: a page that nobody opens sets no cookie, uses no flash and clears no stored field.
- [x] `TestPrefetchWithPolicy`: in Chrome with `script-src 'nonce-x'`, the link is fetched. With `default-src 'self'`, the click opens the page.
- [x] `TestLinkToOwnAddress` in Chrome, with and without a WebSocket: a click on a link to the address of the page runs `Mount` one time more. Back then opens the page before it. A link that differs only in the part after `#` runs no `Mount`.
- [x] `TestSlowPage` in `docs/examples/slow-page` passes without the number `try`, and with 0 for `again`. So without a WebSocket, a link shows "Loading" at once, and the report loads one time. `slow-page.md` does not say any more that it can load two times.
- [x] `TestBackAfterSignOut` in the complete Chrome: a page that comes back from memory shows nothing of the user who signed out in this tab, with a form, or in a second tab.
- [x] `TestLinkAfterAction` in Chrome: an action that runs at the click on a link goes on, also over HTTP and with a long text. After an action, the next page has its result.
- [ ] In Firefox, a click opens the page. No computer of the work had Firefox.

What this phase showed (2026-12-31):

- **Back from memory kept the page of the old user without a WebSocket.** The exchange fetched the page at Back, so this occurred only with full loads. The client now asks the server at each return from memory. For about one round trip, the browser still shows the old page.
- **The browser stops an open request with its page.** With the exchange, an action over HTTP went on. Now the request has `keepalive` if it is short. A longer one holds the link for at most 1 second.
- **A form with a file stops if it is on its way at a click on a link to a different path,** as on each other website. With the exchange its request went on (read).
- **A server that counts page views missed each click on a link.** The analytics of lvtpb leave out `Sec-Purpose: prefetch`, and at the click no more requests come. The rule now has the tag `lvt`, and the browser sends it as `Sec-Speculation-Tags: "lvt"`. The analytics count a fetch with this tag, so a press without a click counts too. Back between two queries does not count any more, as a click between them.
- **A browser test can find the script of the rule.** `chromedp.WaitVisible("ul")` without `ByQuery` also searches text, so it found `speculationrules` and waited until its limit (`TestContract`). The client adds no rule on plain http, where the browser does not fetch early. On https and localhost, such a test needs `ByQuery`. The changelog says it.
- **The repair costs no time on a usual link** (medians of 42 clicks, 2026-12-31). With 50 ms delay in each direction, a small page shows 41 ms after the click, and 37 and 40 ms in two runs of the state before the repair. The exchange needs 120 ms. A page with 1,530 links and no delay shows after 138 ms, before and after the repair, and after 126 ms with the exchange. A page of 2 seconds shows after 1,945 ms.
- **The first rule must come at once.** In the first version it came one frame after `connect`. In a tab in the background, it came only when the user opened the tab, so `TestTwoTabs` in docs saw a change. The large page showed one frame later too.
- **A page with stored fields shows 145 ms after the click,** and not 41 ms, with 50 ms delay. The exchange needed 121 ms.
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

- If an answer was a file, had the status 204 or was stopped, the browser keeps it. A new tab that a script opens on the same address can then show it. The header `Clear-Site-Data` of the sign-in prevents this for a second user.
- Core and lvtpb must send `Clear-Site-Data` also in the new sign-out of M5k: the function `EndSession` for a plain handler, and the sign-in of a guest. This is work for the join.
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
- **Medium: the addresses that decision 1 leaves out are a list of words.** Act: `TestPrefetchLeavesOut` has the words. If the owner refuses the list, only the attributes stay.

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
