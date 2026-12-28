# Plan: M5d, the connection in the client

After M5d, the client always knows if it has a connection, and the user sees each click that is lost. A slow network with a large page works too, and actions without a WebSocket keep their order.

The words of [m5.md](../m5.md) apply here. A break is the time in which the page has no connection to the server. A try is one attempt to connect again. The note is a small message that the client shows after a lost click. A part is a piece of a long message.

Each statement about the code has a mark. (ran): a test shows it. (read): only the code shows it. (open): it depends on a step of M4b or M5b that is not built yet.

## State

The owner answered the five questions on 2026-12-26, each as recommended. The owner's short page is [m5d.md](../m5d.md).

Done: this audit (2026-12-25), and a second agent that tried to refute it. The audit ran the 43 tests of the trial on the client of today and on the client of M4b. The second agent ran small trials with core, with middleware and in Chrome. It changed decisions 5, 6, 12 to 18 and the states. The owner approved the page on 2026-12-26. Next: the new files of Phase B.

| Phase | What | Repos | Tool lines | Waits for | Status |
|---|---|---|---|---|---|
| A | The browser loads links to other paths | client, lvt, docs | 0 | M5a, M4b Phase G, the client part of M5b Phase D | ☐ |
| B | Modules that the client and core do not use yet: the states, the line of requests, the parts | client, core | 0 | Nothing. Only new files | ☐ |
| C | The new connection in the client. Each listener has its end | client, core | 0 | A, B, M5b Phase E, M5c Phase C | ☐ |
| D | The note for lost clicks, and a large page on a slow network | client, core, lvt, docs | 0 | C, M5b Phase F. Decision 16 also waits for [M5e](m5e.md) Phase C | ☐ |
| E | Without a WebSocket, one action after the other | client | 0 | C, M5b Phase E with the core half of decision 18, M5f Phase C | ☐ |
| F | The lock of all forms at the first load goes | client, docs | 0 | C, M4b Phase B, [M5e](m5e.md) Phase C, because both change `dom/redact.ts` | ☐ |
| G | The tool, all suites, the docs | all | 1 | D, E, F | ☐ |

At the end 50 of 52 lines are green. Work is on local branches.

The reports, the 43 tests and the patches are outside the repository. Use them as a source, not as commits. The trial saves clicks, and the owner refused this.

## Questions for the owner

| | Question | Answer |
|---|---|---|
| 1 | What does the user see after a lost click? | A note, without any work in the app |
| 2 | The user comes back to the tab, and the connection is good. Does the page stay as it is? | Yes |
| 3 | Does the browser load links to other paths in the usual way? | Yes. Asked again with the measured times: yes, and the browser fetches the page when the mouse button goes down |
| 4 | Without a WebSocket, can the user click on while a report runs? | Yes, with an answer in two pieces |
| 5 | Does the client send a typed text again that the server never got? | No. The text stays on the page, and the note comes |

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

Already decided, and not open here: the client saves no click (question 4 of [m5.md](../m5.md)). After a break, the page goes on if `Mount` gives the same data as before, and else it starts again (owner, 2026-12-27). Phase A of [M5i](m5i.md) builds this last, and the client needs no part of it here. An action that was sent is never sent again. One exception is safe, because the server ran nothing: a submit whose file the server does not have any more (M5f, decision 8). Question 5 made no other exception. `IsReconnect` keeps the meaning of v0.39.12 ([m5b.md](m5b.md), decision 16).

**Links (Phase A)**

1. The browser loads a link to a different path in the usual way. A link that changes only the query still changes the page without a load, and Back between two such addresses too.
   - alternative: repair the exchange of the page in the client | because: scripts of the new page do not run (ran), and Back loses the typed text and the scroll position (ran). The exchange needs 534 lines, and two faults of the connection exist only there
   - Without an open WebSocket, the browser also loads a link that changes the query
   - `lvt-nav:no-intercept` stays, for a link that changes the query
   - The browser fetches the page when the mouse button goes down, with a speculation rule of the kind `prefetch` and the eagerness `conservative`. No option turns it off
     - alternative: the usual way without it | because: a small page then shows 25 to 29 ms later than today (ran)
     - alternative: `prerender` | because: it was not better on the small page without delay (ran), and it runs the scripts of a page that the user can leave unopened
     - The cost: `Mount` also runs if the user moves away and does not open the link. A browser without speculation rules loads the page at the click
     - The audit of Phase A answers four points before the code (open). First, a link that changes data, for example a sign-out by GET. Second, a page that the browser fetched and shows only minutes later, also after a sign-out. Third, a flash message that the unopened page uses up. Fourth, a Content Security Policy that blocks the rule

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
   - If the server sends this request to a different address, the browser goes there. If it refuses with 401, 403 or 404, the browser loads the page again, but only if the page had a connection before. So a person who signed out sees the sign-in page, and a first load never repeats without end
     - A 404 counts only with the header `X-LiveTemplate-WebSocket` of core. During a new release, a proxy can send its own 404. A status of 5xx is no answer
     - alternative: the old page always stays, with the note | because: it then shows data that this person must not see any more. Only text that is not sent is a reason to stay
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

10. The client sends a ping each 20 seconds, as today. It also sends one if an action got no message for 2 seconds. If no message comes in 10 seconds after a ping, the connection is dead.
    - because: the user then sees a click on a dead connection after at most 12 seconds, and not after 30
    - A slow action is no problem. Core sends a pong during it (ran in M5b, `TestPongDuringSlowAction`)
    - `data-lvt-heartbeat-ms` stays for the 20 seconds. The 10 seconds do not depend on it any more
11. After the user comes back to the tab, the client sends a ping. If a message comes in 2 seconds, the page stays as it is. If not, it connects again.
    - alternative: always a new connection, as today | because: it removes the selected row and each open part that the app did not store, also with a good connection
12. Core writes a message of more than 16 KB in parts of 16 KB. Each part ends the wait for the pong. The client joins the parts and then reads the message.
    - because: a browser tells a page nothing about a message before all of it is there. The test had 50 KB in a second, pings each 2 seconds and a page of 300 KB. The client connected 6 times in 24 seconds and showed nothing. With parts, 1 connection showed the page (ran)
    - With the times of today, this occurs if the first page needs more than 30 seconds, or a later message more than 10 (read)
    - The cut is at the end of a character, because a browser refuses a text with half a character. A test with `ü`, `€` and an emoji was correct (ran)
    - The writer makes the parts, and not `Send`. Otherwise they fill the queue of 50 messages, and core closes the connection
    - The client puts the number of its message format into the address of the WebSocket, and core removes it before `Mount`. Without this number, core sends one message as today, for example to a tab with an old client. With compression, the parts need 1% more bytes (ran)
    - alternative: a longer limit, for all messages or for one whose size core tells first | because: a dead connection then stays unknown for longer
    - alternative: no limit until the first tree is there | because: a large message later has the same fault, and a dead first connection stays unknown
    - The browser tests of lvt and docs read the messages in Chrome, and their client has the number. `RecordWSFrames` reads only a text that starts with `{` or `[` (read). So it must join the parts
13. While the browser still sends a long message of the user, the limit for the pong starts again each time `bufferedAmount` gets smaller.
    - because: a ping waits behind this message. Files leave the WebSocket in M5f
    - alternative: no limit while `bufferedAmount` is more than 0 | because: on a dead connection it never gets smaller. In Chrome, it had the same value after 1 and after 18 seconds (ran). The client then never sees the break

**A lost click (Phase D)**

14. The client shows the note for each lost action of the user. It is there without any work in the app. It stays until the user closes it, or until a later action works.
    - There are two texts. "Not sent" is for an action that never went out. "No answer" is for one that perhaps ran, for example a payment
    - alternative: one text | because: a person who reads "try again" after "No answer" can pay two times
    - alternative: only an event | because: most apps then show nothing, as today
    - An app gives its own text with an element that has `data-lvt-lost` and `hidden`. The client copies its content into the note, so the x and the place stay the same. The generator of lvt writes both elements into the layout, so the developer translates them there
    - The element that started the action gets the event `lvt:lost`. The loading bar reads `OpenActions` and does not count events, so a lost action also ends it. A form opens and keeps its text, as in M4b
    - An answer with an error status, or one that the client cannot read, also gives "No answer". A file action with status 204 ran, so it gives no note, also if the WebSocket then closes. An action that ends because the user leaves the page gives none
    - A refusal with a reason shows at its form and gives no note: a refused file (M5b, decision 13), and a file that is too large for a proxy (M5f, decision 18)
    - If a request with a file ends without an answer, the note says "No answer". The form keeps its text and its file, and only a new submit sends them again
      - because: the browser cannot say if the full body went out. With HTTP/2, a fast action ran 60 of 60 times, and Chrome never gave the event for the end of the body (ran). The user would pay a second time
    - If a dialog is open with `showModal`, the note goes into this dialog, and else into `<body>`. In both cases it is a popover with `popover="manual"`. It moves to `<body>` when the dialog closes, and Patch leaves it alone (open: `state/patch.ts`, M4b Phase D)
      - because: outside an open dialog, nobody can click its x, and a screen reader does not find it, also not as a popover (ran in Chrome). Inside the dialog, both work
    - The note sets its look with `element.style`, because a strict content security policy stops a `<style>` element and a `style` attribute (ran)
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
    - Before an action over HTTP runs, core sends the status 103. If a connection closes without one byte of an answer, Chrome sends the request a second time by itself. This occurs with HTTP/1 and with HTTP/2. Over HTTP/2, 72 of 72 requests ran two times, and with the status 103 each of 72 ran one time (ran). Core sends it to the innermost `ResponseWriter`, which it finds with `Unwrap` in a loop. The writer of PocketBase otherwise keeps 103 as the status of the answer, and a redirect gets the status 200 (ran). This also occurs today
      - alternative: a number for each action, which core remembers | because: the numbers are in memory, so they do not help after a restart
      - Firefox, Safari, proxies and older middleware must be tested with this status (open)
    - A saved text that still waits in the line goes away, when a newer text of the same field comes
    - If the server refuses an action, the line goes on. If the network gives no answer, the action gets "No answer", and all behind it "Not sent"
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

**The first load (Phase F)**

19. The lock of all forms at the first load goes. The user can type at once.
    - because: the lock removes the focus and the typed letters (ran in Chrome)
    - A form with `data-lvt-redact` waits for the client, and the browser does not post it. Without this rule, the browser sent a private value (ran)
    - Before the script loads, no rule can stop the browser. The docs say this

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| client | `dom/link-interceptor.ts`, `dom/page-tags.ts`, `livetemplate-client.ts`, `tests/navigate.test.ts`, `tests/navigation.test.ts`, `tests/page-tags.test.ts` | 1 |
| client | `transport/connection.ts` (new?), `transport/request-line.ts` (new?), `transport/parts.ts` (new?), a test for each (new?). `transport/websocket.ts` goes | 2 to 6, 10 to 13, 17, 18 |
| client | `livetemplate-client.ts`, `state/repair.ts`, `state/open-actions.ts`, `state/form-lifecycle-manager.ts`, `event-spec.ts`, `types.ts` | 3, 4, 7, 8, 15 |
| client | `dom/page-listeners.ts` (new?), `dom/event-delegation.ts`, `dom/focus-manager.ts`, `dom/directives.ts`, `dom/reactive-attributes.ts`, `dom/hash-link.ts`, `dom/invoker-polyfill.ts`, `dom/observer-manager.ts` | 9 |
| client | `dom/lost-note.ts` (new?), `state/patch.ts` (from M4b), `dom/loading-indicator.ts`, `state/change-auto-wirer.ts` | 8, 14 to 16 |
| client | `dom/form-disabler.ts` (goes), `dom/redact.ts` | 19 |
| client | `tests/connection.test.ts` (new?, from the 43 tests), `tests/websocket.test.ts`, `tests/heartbeat.test.ts`, `tests/visibility-reconnect.test.ts` | 2 to 11 |
| core | `internal/session/registry.go`, `internal/send/parts.go` (new?), `connection.go` | 12 |
| core | `template.go`, `mount.go` | 5, 7 |
| core | `async.go`, `mount.go`, `run.go` (from M5b), as a part of M5b Phase E | 18 |
| core | `inspect/stages.json`, `inspect/lines.go`, `inspect/browser.go`, `inspect/exampleapp/data/`, `e2e/inspect/connection_test.go` (new?) | [Contract](#contract) |
| core | `docs/design/update-flow-details.md`, `docs/references/navigate.md`, `docs/references/client-attributes.md`, `docs/references/server-actions.md`, `CHANGELOG.md` | all |
| lvt | The layout templates of the kits, their golden files, `testing/websocket.go`, `e2e/rendering_test.go`, `testing/chrome.go`, `e2e/connection_test.go` (new?) | 1, 8, 12, 14 |
| docs | `content/client/index.md`, `content/reference/client-attributes.md`, `content/reference/navigate.md`, `content/recipes/ui-patterns/navigation/`, `e2e/helpers_test.go`, `examples/connection/` (new?) | 1, 8, 12, 14, 17 |

## Assumptions to verify before building

- A link that the browser loads is slower than the exchange of today (ran, 2026-12-26, Chromium 147). The heading of a small page comes 25 to 29 ms later, and of a page with 5 style sheets and 5 scripts 39 to 52 ms later. On a page of 360 KB the heading comes 114 to 126 ms earlier, but the first click works 78 to 248 ms later. With decision 7 and a prefetch at the press of the button, links are faster than today from 50 ms delay in each direction. Without delay they stay 14 to 42 ms slower. The owner accepted this on 2026-12-26.
- A hosted proxy lets the first piece of decision 18 and its empty lines through. nginx and a proxy in Go were in the trial.
- If a page connects again while core still holds its old WebSocket, core gives the page id to the new one (open: M5b Phase D).
- Chrome and Safari on a phone: a `pageshow` from the cache of the browser finds a closed WebSocket. No test had a real phone.
- The 401, 403 and 404 of decision 5 come also from an app with its own sign-in in front of the handler.

## What can start now

- **Now:** the new files of Phase B. They do not import `OpenActions`, because the branches `m5` and `m4b` have two forms of it. No file of today changes.
- **Done, outside the repos:** the time of a page load against the exchange of today (decision 1). It is more than 5% slower, so the owner decided question 3 again: with the fetch at mouse-down.
- **Not now, although small:** the attribute of decision 7. M5b changes `template.go` in Phase B now, and again in Phases D and E.
- **After M4b Phase G and the client part of M5b Phase D:** Phase A. `handleNavigationResponse` is in `livetemplate-client.ts`, and both milestones change this file. Because of the answer to question 3, the page id of M5b Phase D needs no code for the exchange.
- **After M5b Phase E and M5c Phase C:** Phase C. M5c changes `transport/websocket.ts`, which Phase C removes, and brings the redirect that the states need.
- **From [M5h](m5h.md), decision 16:** if a topic is refused after a break, Phase C shows a note and keeps the page and its text. An error of the check is no refusal. The client asks more than one time before it shows the note.
- **With M5b Phase E:** the core half of decision 18, because it changes decision 15 of M5b. So it is built one time.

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

- [ ] `/simplify` on the diff.
- [ ] `TestM5Nav` of the trial in Chrome, with and without a WebSocket: Back shows the typed text and the old scroll position. With a WebSocket, a link that changes the query keeps the typed text.
- [ ] `git grep handleNavigationResponse` in the client finds nothing.
- [ ] The time from the click to the new page, in Chrome with 10 rounds in turns with the commit before. With a delay of 50 ms in each direction it is not slower. Without delay it is at most 42 ms slower.
- [ ] `TestLinkPrefetch` (new) in Chrome: a press and a release on the link run `Mount` one time over HTTP. A press that ends beside the link leaves the page as it is. A page that the browser fetched before a sign-out does not show after it.

### Phase B: modules without a page

- [ ] `/simplify` on the diff.
- [ ] `connection.test.ts` has one test for each row of the state table, and one for each change that is not in it. Also a silent WebSocket, a request for the page without an answer, an error in each hook, and an app that ends the connection and starts it again inside a hook.
- [ ] `request-line.test.ts`: a refusal, no network, a file beside the line, a newer text of one field, and a page that goes away.
- [ ] `TestParts` in Go and `parts.test.ts` read the same recorded parts. A random test cuts texts with characters of 1 to 4 bytes.

### Phase C: the new connection

- [ ] `/simplify` on the diff.
- [ ] The tests of the first row of the table pass, except F4, which waits for Phase D. B8 and E4 pass in their new form.
- [ ] A test compares the listeners, timers and observers before `connect` and after `disconnect`, also after five connections.
- [ ] `TestConnectionInChrome` (new) with a real server: the server goes away for 1 second. The connection is back in less than 3 seconds after the stop, and the forms work.
- [ ] The same test with a proxy that refuses the WebSocket during a break: the page goes on over HTTP. When the proxy permits it again, the page is `live`.
- [ ] A person who signed out in a different tab sees the sign-in page after the server closes the connection. If the first try gets 403, the page does not load again.
- [ ] The same person has text that is not sent. The text stays, and the third note shows with a link to the sign-in page.
- [ ] A return to the tab in less and in more than 2 seconds without a pong. A selected row stays selected with a good connection.
- [ ] `TestBackToHTTPPage` (new) in Chrome: a page without a WebSocket comes back from the cache of the browser, and the next click works.
- [ ] A network that swallows the WebSocket: the first page works after 3 seconds, and the next page of the tab at once. A 404 without the header of core loads nothing.
- [ ] With a false clock: 1,000 pages lose the server at one moment, and no 100 milliseconds have more than 25% of the first tries. A server that closes each new connection after the first tree gets at most 5 tries from one page in 30 seconds.
- [ ] `git grep -nE 'useHTTP|wsRetryFailures|connectGeneration|navigationEpoch|autoReconnect'` in the source of the client finds nothing.

### Phase D: the note, and a slow network

- [ ] `/simplify` on the diff.
- [ ] Before the code, the owner sees the note in a picture of a phone, in light and dark colors.
- [ ] A5, A6, C5, D2, F4 and A1 to A3 pass in their new form. Each names the text that shows.
- [ ] `TestLostClickInChrome` (new): a click during a break, a click whose answer does not come, a submit, and a click on a dead connection. The last one shows the note after at most 12 seconds. A screen reader gets the text (`role="alert"`).
- [ ] The content of the app shows in the note, also after an update of the page around it. With an open dialog, the x of the note works, and the note stays when the dialog closes. Also with the policy `default-src 'self'`.
- [ ] `TestLargePageSlowNetwork` (new) in Chrome through a slow proxy: a page that needs 40 seconds arrives with 1 connection, as the first tree and as a later message. It fails before the change.
- [ ] A client without the format number in its address gets one message, and `Mount` never sees the number. `RecordWSFrames` gives a message of 100 KB as one message.
- [ ] `go test -bench 'CompositeUpdate$' -benchmem .` has the same allocations as before, for a message of less than 16 KB.
- [ ] A text of 900 KB at 50 KB in a second keeps its connection. If not, the audit finds a different sign for decision 13. The same text on a dead connection gives the note after at most 12 seconds.
- [ ] `TestLostTextStaysOnItsRecord` (new): the trial of decision 16 in Chrome. No record gets the text after the break, and the note shows. A click on a different button does not remove this note. If the page shows the same record, the next key saves the full text and removes it.
- [ ] `examples/connection` in docs shows a break, the note and the text of the app. Its browser test passes.

### Phase E: one action after the other

- [ ] `/simplify` on the diff.
- [ ] `TestTwoClicksOverHTTP` (new) in Chrome: 20 fast clicks on "+1" give 20. `TestM5TwoPostsLoseOne` of the trial sends its requests itself, so it does not prove this step.
- [ ] A request with a file breaks before and after the end of its body, with HTTP/1 and HTTP/2. Both give "No answer", and the form keeps its file.
- [ ] `TestNoSecondRun` (new) in Chrome: the server runs an action and closes the connection without an answer. Each click runs one time, with HTTP/1 and with HTTP/2, and also with a close at 0 ms. A generated app of lvtpb is one of the servers.
- [ ] A report of 3 minutes comes through nginx with its usual settings. `Shutdown` ends a report that still runs.
- [ ] The answer to a file comes after the answer to a later click: the page shows both changes.
- [ ] `TestAsyncAnswerInTwoPieces` (new, core, in M5b Phase E): the client gets the first piece before the work ends, through chi with compression. Also behind `http.TimeoutHandler`, where one answer has both. The server waits for a sign of the client, and not for a time.
- [ ] In Chrome: "Loading" shows, a second click gets its answer, "Loading" stays, and then the result comes. The page also shows the change of the second click. With a `WriteTimeout` shorter than the work, the result still comes. Behind a middleware without `Unwrap`, the page shows "No answer", and "Loading" ends.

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
- No new option. The 2, 3, 10, 12 and 30 seconds, and the 16 KB, are constants.
- Nothing is pushed or released.

## Known gaps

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
| `off` | The page comes back from the cache of the browser | `reconnecting` |
| `connecting`, `reconnecting` | The first tree comes over the WebSocket | `live` |
| `connecting`, `reconnecting` | The WebSocket is off, did not open in this try or on the last page, opened and brought nothing, or closed before the first tree. HTTP brings the page | `http` |
| `connecting`, `reconnecting` | None of the two | `waiting` |
| `live` | The WebSocket closed, or is dead | `waiting` |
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

Parts: the address of the WebSocket has `lvt-wire=<number>`, the number that the ping has today. A text that starts with `+` has more parts behind it, and one that starts with `=` is the last. The rest of the text is a piece of the message. A message that starts with `{` is complete.

Two pieces of an answer: each piece is one complete message on its own line. JSON has no line end inside, so the client reads line by line. The client ignores an empty line. The first line has the reply, and `"more":true` if a second one follows. The second one is a push with `answers`, as over the WebSocket.

The attribute and the events:

- `data-lvt-connection` has the name of the state.
- `lvt:connection` on the wrapper has `{from, to, because}`. The reasons for `http` are "the server has no WebSocket", "the WebSocket did not open", "the server gave no sign" and "the WebSocket closed before the page".
- `lvt:lost` on the element has `{action, sent}`. `sent` is false for "Not sent".
- `data-lvt-lost="unsent"` and `data-lvt-lost="unknown"` name the two elements of the app. An element with an empty value is for both. `data-lvt-lost="moved"` is the third one, from decision 22 of [M5c](m5c.md). It has a link, and it does not close after a later action. `data-lvt-lost="waits"` is the fourth one, also from this decision and with a link. It goes away when the page change does not wait any more.

## Risks to act on

- **High: the client says "Not sent", but the server ran the action, and the user does it again.** Act: "Not sent" only comes if the message never went to `send` or `fetch`. The test of each state looks at the messages that the server got.
- **High: a good connection counts as dead, and the page starts again.** Act: `TestLargePageSlowNetwork` and a slow action run together, with pings, in Phases C and D.
- **Medium: M4b, M5b, M5c and M5d change `livetemplate-client.ts` at the same time.** Act: Phase B has only new files, Phase A waits for M4b and M5b, and Phase C for all three.
