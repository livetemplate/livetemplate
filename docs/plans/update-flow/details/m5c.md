# Plan: M5c, what a reply can say

After M5c, an action can open a different page, and it can send an event with data to a script of the page. The client moves the cursor to a wrong field and scrolls to a new row. All of this works with and without a WebSocket. The owner's short page is [m5c.md](../m5c.md).

These words have one meaning in this plan:

- A **redirect** is a reply that opens a different page.
- An **event** is a name with data that the server sends to one element of the page, one time, with `ctx.Push`. It is never in the state.
- A **push** is an update that no action of this browser caused. It is not the method `ctx.Push`.
- A **flash** is a short message that the template shows, for example "Saved".
- The **collector** is the part of `Context` that keeps what an action asks for: `contextShared`.

| What the user does | Today | After M5c | Decisions |
|---|---|---|---|
| Deletes a product on its page | Without a WebSocket, the app can open the list. With one, the user sees an error | The list opens with "Deleted", on both ways | 1 to 6 |
| Opens a page without the right to see it, and the WebSocket finds it out | The connection closes and opens again and again | The sign-in page opens | 4 |
| Adds a note in the middle of a long list | The app needs its own script to show the note | An attribute on the list scrolls to the note, one time | 20 |
| Sends a form with a wrong email | The error shows, and the cursor stays at the button | The client moves the cursor to the email | 21 |
| Has a page open while the app gets a new message format | The page can show wrong lists, and only a log says it | The page loads again one time | 14 |

## State

The owner answered the six questions and approved the short page on 2026-12-26. Done: the audit of the code (2026-12-25), with small trials in a copy of the branch of M5b. An older trial of the full step ran in Chrome on `m4b` and `m4a`. Its patches are outside the repository. A second agent tried to refute the plan (2026-12-25), with two more trials in Chrome. It changed decisions 3 to 7, 9, 10, 14 and 18, and what can start now. The answers changed decisions 8 to 14 and added 20 to 22, and no agent attacked these yet. Phases A and B are built, with the open points in the table. The part of Phase C in core is built (decisions 1 to 6, 8, 9, 11, 12 and 15). Next: the client.

| Phase | What | Repos | Waits for | Status |
|---|---|---|---|---|
| A | The TypeScript types come from the Go types | core, client | nothing | Built. Open: one run of `check-pair.sh` with a missing file |
| B | Two parts that nothing uses yet: the client code for decisions 10, 20 and 21, and "Cancel" as a link | client, lvt | nothing | Built. Open: `/simplify` in lvt, the test of "Cancel" in Chrome |
| C | Redirect, `ctx.Push`, the scroll and the cursor work | core, client | The core part of M5b Phase E, Phase C of [M5e](m5e.md) | ☐ |
| D | A page with an old client loads again | client | Phase C of [M5d](m5d.md) | ☐ |
| E | The pages that lvt generates | lvt, client | C | ☐ |
| F | The tool, the docs and all suites | all | C to E | ☐ |

M5c turns no line of the tool green. The number stays 49 of 52. Work is on local branches.

[M5i](m5i.md) removes the tab sync (owner, 2026-12-27). Its signal runs `Mount` as a `Remount` does, so each rule here for a `Remount` is also for a signal.

What each statement rests on: **(ran)** is a trial of this audit, in Chrome or on a copy of the branch of M5b. This copy is gone, so the second agent did not repeat its Go results. **(ran before)** is the older trial. **(read)** is code that I read. **(open)** needs code that does not exist yet. A "because" without a mark is a reason, and not a result.

### What exists already

An audit on 2026-12-30 compared this plan with the code of that day, core `e1756c75` and client `ace8242`:

| Part | State |
|---|---|
| The types from Go (Phase A) | `testdata/wire.ts` and `state/wire.ts` are equal, and the tests pass (ran). All messages for the browser have a type. `testdata/messages.json` has one of each (ran, core `b0924c99`, client `da3f587`) |
| The client code for decisions 10, 20 and 21 | `dom/after-update.ts` is there, and nothing calls it (ran with its tests). The value `added` is there, and `bottom`, `top` and `into-view` are missing (read) |
| "Cancel" in page mode | It is a link, in both kits of lvt (read) |
| One place for what a method asked for | `outcome` and `takeWork` in `run.go` (read). So a redirect and the events need one call there |
| A redirect of an action over HTTP | Built in M5b, in a different form than this plan had. Decisions 2, 3 and 5 now follow it |
| The flash in the first tree over HTTP (decision 6) | Built, but without the seconds of `FlashExpiry` (read) |
| The next event code of the client | It came before this step. So Phase C changes `events/attach.ts` and `events/line.ts`, and not `dom/event-delegation.ts` |
| Decisions 1, 4, 7 to 9, 11 to 15, 18, 19 and 22 | Not built (read) |

## Decisions

**Open a different page**

1. `ctx.Redirect(url, code)` keeps its form and works for each cause in [the table](#contract). It only notes the address. Core writes the answer after the method. The last call wins.
   - because: today it writes the HTTP answer at once (`redirectClient`, read again on 2026-12-30). A flash or a cookie that the method sets later is then lost, and on a WebSocket there is nothing to write to. In the trial, a flash after the call arrives (ran)
   - alternative: a new method for the WebSocket | because: the app then has to know the transport
   - alternative: no `code` | because: a public page that moved needs 301 or 308, so that search engines learn the new address. The code counts for a page load and for a form without JavaScript
2. With JavaScript, the reply has the address in the field `location`, on both transports. Over HTTP it is the answer that M5b built: status 200, `{"location":"/products","done":true}` and the header `X-Lvt-Location`. On a WebSocket it is `{"location":"/products","done":true,"answers":7}`. `done` is there if the method worked.
   - because: `fetch` follows a 303 itself. The page then loads two times, and the first load takes the flash (ran before)
   - because: a second name for the same thing, such as `redirect`, needs a second reader in the client
   - The statuses 301, 302 and 303 have this form. Over HTTP, 307 and 308 stay real redirects, because the browser must send the form there again ([M5b](m5b.md), decision 13). On a WebSocket there is no form to send, so each code opens the address
   - A page load and a form without JavaScript keep the real redirect
   - The client keeps its code for a 303 that arrives. A sign-in proxy in front of the app still sends one
3. The client opens the address in the usual way of the browser, and not as an update of the page. It resolves a relative address against the address of the app.
   - because: an action can change who the user is. The open WebSocket still has the old user
   - If an action with a WebSocket opens the path of its own page, no page loads (owner, 2026-12-30). Core renews the page in the same turn, as M5b does for a form with a file: it runs `Mount` as for a new page load, and sends the full page. The update has the new query and the part after `#` in the field `address`, and over HTTP in the header `X-Lvt-Address`. The client writes it into the address line and scrolls to the part after `#`
     - because: M5b built this for one of the two transports. With a second rule for the WebSocket, one method has two results
     - The cost: scripts that the app runs at a page load do not run again
     - The browser loads the page in the four cases of M5b: a cookie, a different user, an error of `Mount`, and an app with `OnConnect`. After `EndSession` it loads the page too
     - The `Mount` over a WebSocket gets a response, as on a page load. No browser gets this response, so a cookie in it makes the browser load the page
     - On a WebSocket, `address` is the text of the method, and the client resolves it. An answer over HTTP has the full path in the field and in the header
   - For a page load to the same path and query, the browser only scrolls, and the old data stays (ran, Chrome). So the client first writes a different query into the address of the page (`replaceState`), and then calls `location.replace` with the new address. The server gets one GET, and the page opens at the note (ran, Chrome)
     - alternative: `location.reload()` | because: Chrome then keeps the old scroll position, and the note is not in view. On a page that came from a form POST, it sends the POST again (both ran, Chrome)
   - `Redirect("/notes#note-7")` opens the list at the note, so no event has to survive a page load
   - Core writes `Redirect("")` as `./` with the last part of the path, as today. So a message always has an address
4. `Mount` and `OnConnect` can redirect too. Then `Mount` before a POST stops the action, and a new connection gets the message and no tree. The server then ends this connection, and the client does not connect again.
   - The client uses `location.replace` for each redirect from `Mount` or `OnConnect`, also after a link, a `Remount` and a tab sync. Otherwise Back opens the page that sends the user away again (ran, Chrome)
   - `sessionStorage` counts the redirects that came in place of a first tree. A first tree sets the count to 0. After five in 30 seconds, or without `sessionStorage`, the client does not follow. It fires `lvt:error` with the code `redirect_loop`
     - The 30 seconds are for a plain sign-in page, which never gets a first tree
   - If the client is inside a page that it does not own, it does not follow a redirect in place of a first tree. It fires `lvt:error` with the code `redirect`
     - because: a person who only opens the page around the app would lose this page
     - alternative: compare the address with the page itself | because: two pages that send the user to each other then load for ever
   - `Mount` before a POST stops the action only if it returns the error of `Redirect`. Otherwise the action runs, as in v0.39.12
     - because: the `Mount` of a sign-in page redirects each person who is signed in, and the form "Sign out" can post to this page
   - The server ends the connection with the code 1000, and not with 4001. The client must open the new address, and not its own page
   - `BeforeMount` has the same rule as `Mount`, and so has a run that a signal of [M5i](m5i.md) starts
   - because: today such a `Mount` returns an error, and the connection closes without a reason (ran before). The client then tries again and again (read)
5. The flash goes with the redirect in the cookie `lvt-flash`, for 10 seconds as today. Over HTTP the server sets it, and scripts cannot read it. On a WebSocket the message has the text, and the client writes the cookie. Over HTTP, the result of an `Async` is in the same answer ([M5b](m5b.md), decision 15), so its redirect sets the cookie in the usual way.
    - The client writes the cookie when it opens the address, and not when the message arrives. Otherwise a redirect that waits (decision 22) loses its flash after 10 seconds
   - On a WebSocket, only a flash that this method set goes along. The connection also keeps old ones, such as a "Saved" that nobody cleared (read). A redirect in place of a first tree also takes the flash that the page load brought
   - The cookie also has the seconds that `FlashExpiry` has left, as a second value of the same name. Today a redirect loses it (read), so on a WebSocket a flash for 5 seconds then stays
   - alternative: the client writes it on both transports, as in the older trial | because: a script cannot replace a cookie that the server set as `HttpOnly` (ran, Chrome). And `TestM5RedirectFlash` uses a client without a script
   - alternative: the server keeps the flash for the next page load | because: with two servers, the next request can reach the other one
   - A browser drops a cookie above 4 KB. Core then writes a warning in the log
6. Without a WebSocket, the JSON request for the first tree takes the flash that the page load kept. Today it deletes this flash, and the text goes away after approximately one second.
   - Built (`mount.go :: takePendingMessages`, read). Open: this way sets the flash without its `FlashExpiry`. The second value of decision 5 repairs it
7. After a redirect, the form stays locked until the page goes. It opens after 5 seconds if the page is still there, and when Back shows the page again. In this time, the client also does not send the same action with the same data a second time.
   - because: today the form opens at once, and a button outside a form has no lock. So a second click during the page load can send the order two times (read)
   - because: if the address is a download, the page stays, and no event tells the client so. After Back, a locked form is still locked (both ran, Chrome)
   - If the page stays, the form keeps its text, and the edit counts as not accepted, as today over HTTP (`postAction`). A redirect also goes out after an error, so it does not say that the server stored the text. M5d must not show such an action as a lost click
   - The 5 seconds are a constant. The connection stays open, because after a download the page goes on
   - alternative: open at once, as today | because: of the second order
   - alternative: refuse all clicks for 5 seconds | because: after a download, the user goes on with the page
8. After a redirect to a different page, the reply has no tree. After one to the own path, it has the full page (decision 3). The new data is saved and published, but not after an error. `Async` and streams of this action do not start. They, and events beside a redirect, write a line in the log.
   - The redirect also goes out after an error or a panic, as M5b decided. An error of an action that opens no page stays an error
   - because: the page that would show the result goes away
   - A push can redirect too. It waits for unsent text (decision 22). An address of a different site needs its own method, `ctx.RedirectExternal(url)`. It takes only `http` and `https`, and no flash.

**Send data to a script**

9. There is one method: `ctx.Push(id, event, data)`. It sends a DOM event with the data to the element with this `id`. The owner chose the name on 2026-12-26.
   - because: only the server has new points for a chart, and the state is a bad place for data that a script needs one time. Phoenix LiveView has `push_event` for this (its guide, read)
   - alternative: also `ctx.Focus` and `ctx.ScrollTo`, as this plan had before | because: the owner asked if the client must do this. The server does not know where the cursor is, or what the user sees. Decisions 20 and 21 do it in the client
   - An event needs no script: `lvt-el:addClass:on:pulse="hot"` hears it (ran before)
10. The client refuses an event with the name of a browser event, such as `click` or `submit`. It also refuses a colon, a space and a capital letter. It then does nothing and writes a warning in the console.
    - because: a `click` from the server would start an action of the client. HTML writes the names of attributes in small letters, so `lvt-el:` never hears `noteAdded`
    - The test is `"on" + name in element`, plus `focusin` and `focusout`, which have no such property (ran, Chrome)
    - alternative: a list of the browser events in core | because: core and the client then need the same list, and a test that compares them. The cost: the log of the server has no warning, and a new version of a browser can add a name
    - If the data cannot become JSON, core sends no event and writes a line in the log
11. An event goes only to the tab whose method ran, in the update of this method, one time. Core never stores it. If the connection breaks, the event is lost. For other tabs, the app uses `Publish`, and each tab runs its own method.
    - alternative: keep it for the next connection | because: a sound or a toast that comes 20 seconds later surprises the user
12. The events follow the way of `ctx.ResetField`: the same collector, the same causes, also after an error of an action. A call in `Mount` or `OnConnect` does nothing and writes a warning.
    - because: `Mount` also runs after a change in a different tab
13. After a change of the page, the client works in this sequence: `reset`, the form opens and its dialog closes, the events, the scroll, the cursor. If the page waits for the full tree, all of this waits too.
    - If the element of an event does not exist, the console has a warning, and the next event goes out
    - The server cannot copy a text to the clipboard.

**An old client**

14. If a page had the correct format number before, and then gets a different one, it loads again. If the first number of a page is different, it only warns, as today. The owner decided it on 2026-12-26.
    - It uses the one function that loads the page again after the code 4001 ([M5d](m5d.md), decision 21), and not a second one
    - It waits for unsent text (decision 22). A page load in Chrome removes typed text (ran)
    - because: the new page starts from its own first number, so it cannot load again and again. Nothing has to remember the attempt. During a change with two servers of different versions, a page also does not load for nothing
    - The page opens its own address as in decision 3, because `location.reload()` can send a form POST again (ran, Chrome)
    - If a client is inside a page that it does not own, it only warns
    - It helps only pages that have the client of M5 or a later one. An older client does not have this code
15. The format number goes from 4 to 5, one time for all of M5.
    - because: an older client cannot read a redirect, and takes it for a failed request (read)

**A page change that the user did not start**

22. If a text field has text that is not sent, a page change that the user did not start waits. It goes on when no such text is left, because the server accepted it or the user removed it. The owner decided it on 2026-12-26.
    - It is one rule for these causes:
      - a redirect from a push, a `Remount` or a tab sync
      - a redirect in place of a first tree after a break
      - a new format number
      - a page that the server refuses after a break (decision 5 of [M5d](m5d.md))
    - "Not sent" is rule 7 of [M4b](m4b.md): the edit is not sent, or its save is open, refused or lost. Ticks and choices do not count, because a tick that no action reads can never be sent
    - A text counts only if it has a character that is not a space, and if its field can go out. Such a field has a name and is in a form, or its own event starts an action. Otherwise a search box that only a script reads holds the page without an end (ran)
    - A text in an element with `contenteditable` counts from the first input until its form is sent, because the client cannot see if a script saved it (open)
    - The client looks again after each input, each answer and each update
    - A page change that the user starts does not wait: a link, or an action of this tab that redirects. If a second address comes during the wait, the last one wins
    - During the wait after a push or a new format number, the page can send the text. After a new format number, its lists can be wrong, as today. The page shows a note with a link: "A new page is ready. Send or copy your text, and then open it." The owner decided it on 2026-12-26. The app controls it with the state `waits` ([M5d](m5d.md), decision 14)
      - because: without it, a password or a forgotten draft holds an old page without an end, and the user does not know why (ran)
    - If the app must hide data at once, it sends an update without this data, because updates do not wait
    - After a refused page there is no connection, so the text cannot go out. The page then shows a third note, beside the two of M5d: "This page is not available any more. Copy your text, and then open the new page.", with a link to the address. Its state is `moved`
      - because: without the note, the user types on and does not know that nothing can be saved
    - alternative: open the page at once for a person who lost the rights | because: the most frequent cause is a sign-in that ended during a long text, and this text is then lost
    - The cost: a person who lost the rights sees the old page until then, without a limit

**The contract**

16. The Go types of the messages are in `internal/send`, `internal/upload` and the root package. The list `serverMessages` in `wire_types_test.go` names each message for the browser and the functions that send it. A test makes the TypeScript types from it with `go test -run TestWireTypes . -update`, and fails if the file in the repo is different. The client has a copy of the file, and its own test compares the two.
    - alternative: one Go file, `internal/wire/wire.go`, as this plan said before. The owner decided on one Go file and a command | because: a move of the types gives no new check, and it conflicts with the other steps (decided during Phase A, 2026-12-30)
    - because: the older trial needed 172 lines for the command. Reading the types with `reflect` needs approximately 60, and no comment in a special form (ran)
    - The types fit all 93 recorded messages, and `tsc` refuses a wrong field (ran). In Phase C, 84 lines of the client go
    - alternative: types by hand, with the recorded messages as the test | because: no recorded message has an upload, an error or a pong, so a new field there stays unseen
    - alternative: a tool from outside | because: it cannot make the types of a tree, and each developer has to install it
17. M5c does not change the form of the older messages. It adds `location`, `address`, `flash` and `push`.
    - alternative: a name for the kind of each message, and `meta` in two parts | because: approximately 200 lines and new recordings, and no user sees a difference. M5f changes the upload messages in any case

**lvt**

18. The script in the generated pages goes. In page mode, "Delete" opens the list and "Save" opens the page of the record, both with `ctx.Redirect`. "Cancel" is a usual link to this page, as "Edit" is today. In modal mode, "Cancel" keeps its action, because it closes the edit window. Both modes use one template, `editForm` (read).
    - because: today the script opens the list before the delete has a reply. After a save it does nothing, and after "Cancel" the page says that there are no records (ran before)
19. `toast.Success(ctx, title, text)` and its three sisters replace the container in the state. They use `ctx.Push`. If a redirect follows, the generated code uses `SetFlash`, and the layout shows the flash in the look of a toast.
    - A flash about a success hides after 5 seconds, with CSS and without a script. An error stays until the user closes it. Without this, "Deleted" stays on the list, because a flash on a WebSocket goes only with `ClearFlash`, or at the next update after its `FlashExpiry` (read)
    - because: an event is lost with its page. Today the toast after a delete never shows in page mode
    - The code that draws a toast stays in the client in M5c and hears the event `toast`. The list in the state, `TakePendingJSON` and `data-pending` go
    - alternative: move the drawing to lvt, 144 lines | because: lvt has no way to give a page the script of a component. This is in [Known gaps](#known-gaps)

**Scroll and cursor, in the client**

20. `lvt-fx:scroll:on:add:success="added"` on a list scrolls to the first row that the update of the action `add` added in this list. `added` is a new value beside `bottom`, `top` and `into-view`.
    - Only the tab that sent the action gets the state `success`, so a row of a different user moves nothing. The released client 0.39.8 has this form of attribute, for example with `bottom` (ran, jest). M3b removed it, so M5c brings it back for `scroll` with all four values: `added`, `bottom`, `top` and `into-view`. Today `scrollToAdded` knows only `added` (read), and an app with `bottom` loses it without a sign. The changelog lists the form as removed for each `lvt-fx`, so its line must except `scroll`
    - If the row is visible in full, nothing moves. If the update added no row, nothing moves
    - A row that moved, or a list that came again in full, is not a new row. The client compares the rows before and after. This needs the own `Patch` of M4b. (open)
    - The states `pending`, `success`, `error` and `done` exist only after a form is sent (read). So `:on:copy:success` does nothing for a button outside a form (ran again, 2026-12-30). In M5c, these states also reach an attribute that names the action after a click outside a form. They do not come from an automatic save, or from a field that saves by itself. An attribute without a name, such as `lvt-el:reset:on:success`, stays with forms, because it would react to each click of the page
    - `lvt-el:reset` hears only the answer to the submit of its own form, and it keeps what the user changed after the submit. In a trial, a button with the same action name emptied a form while the user typed in it (ran). The client before M5c already loses the text that is typed after a submit (ran), and M4b repaired this part. The rest is open: the answer to one form empties a second form with the same action name and `lvt-el:reset`, also a text from before the submit (ran, 2026-12-30)
    - A lost action also gives `done`. Otherwise a button stays busy after a break (ran again, 2026-12-30)
    - The state does not depend on the form being in the page, because the answer can remove it (ran again, 2026-12-30)
    - alternative: `lvt-fx:scroll="into-view"` on the row, as today | because: the state must then say which row is new, and a new page load scrolls again
21. After a sent form gets errors, the client moves the cursor to the first field of this form, in the sequence of the page, whose name has an error. The owner approved this for each app on 2026-12-26.
    - because: a browser does this for a `required` field, and people who use a screen reader find the error at once
    - It moves only after the user sent the form. An action during typing, such as `lvt-on:input` with `lvt-mod:debounce`, can give errors for fields that the user did not reach yet
    - It moves only if the focus is where it was at the submit, or if nothing has the focus. So it does not move if the user or the app moved the focus after the submit
      - because: with the first form of this rule, a letter that the user typed just after the answer went into the wrong field (ran in Chrome)
    - In a radio group, it goes to the chosen button
    - A field that cannot get the cursor, for example a hidden one, is skipped. If no field fits, nothing moves
    - With files, the answer comes over HTTP. The same rule works there

## Questions for the owner

| | A user | Options | Answer |
|---|---|---|---|
| 1 | Anna has a page open for the whole day. At noon the app gets a version with a new message format, and her page still has the old client | A: only a warning in the console, as today. B: her page loads again one time, after her text is sent. C: the page stops and asks her to load it | Answered: B. The cost: her scroll position is lost |
| 2 | Ben closes a ticket, and the app sends all viewers to the list. Clara is typing a comment in this ticket | A: her page opens the list at once, and her text is lost. B: it waits until she sends her text or removes it. C: only her own click can open a page | Answered: B. The rule is in decision 22 |
| 3 | David clicks "Pay", and the app must open the page of a payment service | A: a second method, `ctx.RedirectExternal`. B: not possible, as today, so the app needs a route of its own. C: `ctx.Redirect` takes each address | Answered: A. With C, an address from a form can send users to a false site |
| 4 | An app shows a chart with its own script, and an action gives it new points | A: one general method. B: nothing new, the app puts the data into an attribute | Answered: A, with the name `ctx.Push` |
| 5 | Finn clicks "Copy link", and the server makes the link | A: the server cannot copy. B: it can, and the page shows an error if the browser refuses. C: an attribute that copies a text of the page at the click | Answered: A in M5c. A browser can refuse a copy after a reply. M5e decides about C, together with the other attributes |
| 6 | Eva saves a form, and the server says that her email is wrong | A: the cursor goes to the email in each app. B: only with an attribute on the form. C: as today | Answered: A |

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `context.go`, `action.go`, `run.go`, `mount.go`, `http_page.go` (new? from M5b Phase E), `connection.go`, `async.go`, `stream.go`, `auth.go` (only the comment) | 1 to 13 |
| core | `wire_types_test.go`, `wire_messages_test.go`, `testdata/wire.ts`, `testdata/messages.json`, `internal/send/response.go`, `encode.go`, `message.go`, `internal/upload/protocol.go`, `topic_runtime.go` | 2, 11, 15 to 17 |
| core | `redirect_test.go` (new?), `push_test.go` (new?), `each_cause_test.go`, `update_reply_test.go`, `json_answer_test.go`, `handle_test.go`, `internal/send/response_test.go` | 1 to 13 |
| core | `inspect/stages.json`, `inspect/exampleapp/data/`, `e2e/inspect/`, `.github/workflows/cross-repo-test.yml`, `scripts/check-pair.sh` | 2, 16 |
| core | `docs/references/`, `docs/specifications/tree-update-specification.md`, `docs/design/update-flow-details.md`, `docs/design/CODE_STRUCTURE.md`, `CLAUDE.md`, `CHANGELOG.md` | all |
| client | `dom/after-update.ts`, `state/wire.ts`, their tests in `tests/`, `state/decode.ts`, `state/repair.ts`, `state/form-lifecycle-manager.ts`, `livetemplate-client.ts`, `types.ts`, `upload/types.ts`, `dom/directives.ts`, `events/attach.ts`, `events/line.ts`, `dom/builtin-handlers.ts`, `CHANGELOG.md` | 2 to 21 |
| lvt | `components/toast/`, `internal/kits/system/multi/components/layout.tmpl`, `internal/kits/system/{multi,single}/components/form.tmpl`, `internal/kits/system/{multi,single}/templates/resource/`, `testdata/golden/`, `e2e/` | 18, 19 |
| docs | `api.md`, `authentication.md`, `limitations.md`, `navigate.md`, `server-actions.md`, `error-handling.md` in `content/reference/`, `content/recipes/progressive-enhancement/index.md`, `content/recipes/todos/index.md`, `examples/todos/`, `examples/patterns/`, one new recipe page with its entry in `content/tinkerdown.yaml` (new?) | all |

## Assumptions to verify before building

- The generated code can show a flash inside `lvt:toast:container:v1`, which gets only its own data today.
- No middleware in lvt reads a status 303 of an action with JavaScript. `lvtpb` uses `Redirect` in 9 places (read).
- Safari and Firefox behave as Chrome does for a download, for Back, for the cookie, and for the new address of decision 3. Only Chrome was tested.
- `lvt-el:` hears an event of `ctx.Push` also on an element that the same update added.
- The error of a nested field has only the name of the inner field, for example `city` and not `address.city` (ran). So the cursor does not find the field. Phase C decides if core gives the full name.
- If an app moves the cursor with its own script after an error, the script runs after the client, and its choice stays.

## Phases

Each phase starts with its audit, and changes this plan before the code. It ends with what it showed.

### Phase A: the types

- [x] `/simplify` on the diff. One pass in core and the client, for Phases A and B (2026-12-30, core `b0924c99`, client `da3f587`).
- [x] `go test -run TestWireTypes .` makes the same text as `testdata/wire.ts`. It fails after a field gets a new name in Go: six fields, one after the other (ran, core `b0924c99`). `TestWireTypesOfFields`: the generator skips a field that is not in the JSON, and stops for one that it cannot describe.
- [ ] `npx jest wire-types` in the client compares `state/wire.ts` with the file of core. `scripts/check-pair.sh <client> --no-chrome` runs it, and fails with a planted field and with a missing file. The script passed on core `b0924c99` with client `da3f587`, and `wire-types` fails with a new name of a field (ran). A missing file is open.
- [x] `npx tsc --noEmit` passes, and the compiler accepts all recorded messages and the 15 of `testdata/messages.json` (ran, client `5df7028`).
- [x] The generator covers `send.Result`, the pong with `n` and `has`, both errors and the redirect in the body of an answer. `TestServerMessagesHasEachSender` fails for a function that sends JSON to a browser and is not in the list. It cannot see a second message of a function in the list. `state/decode.ts` has no type of its own for them (ran, core `b0924c99`, client `da3f587`).
- [x] `TestWireMessages` compares 15 messages of a live handler with `testdata/messages.json`, and `npx jest wire-types` reads them (ran, core `b0924c99`, client `da3f587`).

### Phase B: two parts that nothing uses yet

- [ ] `/simplify` on the diff. Done in the client (2026-12-30), open in lvt.
- [ ] `tests/after-update.test.ts`: an event reaches its element. A missing element gives one warning, and the next event goes out. Each name that decision 10 refuses gives one warning and no event.
- [ ] `tests/after-update.test.ts`: the scroll takes the first new row, and nothing for a moved row, a visible row or a list without a new row. The cursor takes the first field with an error, and skips a hidden one.
- [ ] In Chrome with a generated app: in page mode, "Cancel" opens the page of the record, and the record shows. In modal mode, it closes the edit window. The first case fails before the change.

### Phase C: redirect, `ctx.Push`, scroll and cursor

- [ ] `/simplify` on the diff.
- [ ] `tests/decode.test.ts` has a redirect with and without a flash. A redirect with an empty address is an error.
- [x] `TestRedirectToOwnPath`, `TestRedirectToOwnPathByBrowser`, `TestPushToOwnPath` and `TestUploadToOwnPath` (new), and `TestPostedToOwnPage` for HTTP: with a WebSocket, an action over each transport opens the path of its own page with a new query. No page loads, the update has the new address, and a later update is correct. An app with `OnConnect` loads the page.
- [ ] In Chrome: the address line changes, and Back works.
- [ ] `npx tsc --noEmit` passes with the types of `state/wire.ts` in the client, and with new recorded messages for a redirect and an event.
- [x] `TestEncodeRandom` passes with the new fields, and `TestEncodeAllocs` with its old limit. `go test -run '^$' -bench 'CompositeUpdate$' -benchmem .` has the same number of allocations.
- [x] `TestEachCauseRedirect` and `TestEachCauseEvents` (new) are the columns Redirect and Events of the [contract](#contract), for the same causes as `TestEachCause`. Only these older lines change: the redirect over the WebSocket, and over HTTP the redirect and an error or a panic after it.
- [ ] Only these older tests change: `TestRedirectKeepsThePage`, `TestRedirect_RelativeBranch`, "a page that redirects" of `TestBackGetsNoJSONFromTheCache`, and `TestUpdateResponse_JSONStructure` for the field `push`. In `Mount` before a POST, `IsHTTP` stays false, so `TestPageLoadMount_PostUnchanged` passes. In a trial with only the redirect, no other test failed (ran, without the fuzz tests and the tests that need the client).
- [x] `TestM5RedirectFlash` (new): a form without JavaScript opens the next page with the flash, one time. `TestRedirectFlashFirstTree` (new): the page and its first JSON tree have the flash, and a reload does not.
- [x] `TestRedirectFlashOnlyNew` (new): on a WebSocket, an old flash does not go to the next page. `TestRedirectFlashTwoPages` (new): after two redirects, one from an action and one from `Mount`, the flash of the action shows. A flash with `FlashExpiry` is gone at the first update after its time.
- [x] `TestPushOnce` (new): each update has only its own events, and the full page has none. An event of a tab goes to no other tab. An `Async` and a stream can send events. `TestPushDropped` (new): the log has a line for each event that no page hears.
- [x] `TestEachCauseRedirect` (new): each cause of the [contract](#contract) with a method that redirects, and with one that then fails. `TestRedirectOfNewConnection` (new): the message, the code 1000 and no tree.
- [x] `TestRedirectStaysOnTheSite` (new): 54 addresses from a form, over each transport. Node gave the page that a browser opens for each.
- [ ] In Chrome, with and without a WebSocket: a redirect loads the next page one time, and it shows its flash. On a WebSocket the flash stays until `ClearFlash`, as today. Without one, it goes with the next answer. `/notes#note-7` from `/notes` scrolls to the new note, also if the page came from a form POST. With a WebSocket, no page loads. Without one, the server gets one GET and no POST. After `Mount` redirects, Back goes to the page before, also after a link.
- [x] `TestRedirectExternal` (new): it refuses `javascript:`, `//host` and an address without a host. It carries no flash. `Redirect` still refuses a different site.
- [x] `TestRedirectWithFiles` (new): an action with files, beside an open WebSocket. HTTP brings the redirect, and the WebSocket sends no update for it.
- [ ] In Chrome: one page whose `Mount` redirects to itself stops after five redirects, with `redirect_loop`. Two pages that send the user to each other stop too. An app inside a different page does not open a new page.
- [x] `TestPushBadData` (new): data that cannot become JSON gives one line in the log and no event.
- [ ] `attribute-census` in the client passes with the name `lvt-flash` in its list.
- [ ] In Chrome: during a page load of 3 seconds, a second click sends nothing, in a form and on a button outside a form. After a download, the form opens after 5 seconds and keeps its text, and a different button works at once. After Back, the form is open.
- [ ] In Chrome, with and without a WebSocket: a form with two wrong fields puts the cursor in the first one, also with a file in the form. It does not move after `lvt-on:input`, or if the user or the app moves the focus before the answer. A letter typed just after the answer stays in the field of the user.
- [ ] In Chrome: with `added`, the list scrolls to a new row in its middle, after a form and after a button outside a form. A second tab does not move. A button with the same action name empties no form.
- [ ] `npx jest reactive-attributes directives`: an attribute without the name of an action still does not react to a button outside a form.
- [ ] In Chrome: a push redirects while a user types. The page stays, takes the next update, and opens the address after the text is sent, and also after the text is removed. A tick does not hold it. An own action that redirects opens its address at once.
- [ ] In Chrome: `Mount` redirects after a break while text is not sent. The text stays, the third note shows with the link, and the link opens the address. Without text, the address opens at once.
- [x] `TestAsyncRedirectOverHTTP` (new): an `Async` without a WebSocket opens a page, and a different one sends an event.
- [ ] In Chrome: if the client cannot apply an update, its event goes out one time, after the full page.
- [ ] The speed, with `heavy --measure` and the limits of M5b, for an update without an event, and for a list of 10,000 rows with `added`.

### Phase D: an old client

- [ ] `/simplify` on the diff.
- [ ] `tests/old-client.test.ts` (new): a page that had the correct number loads again after a different one. A page whose first number is different only warns. It does not load a page with unsent text, or a page around the app.
- [ ] In Chrome: the server restarts with a different number while the user types. The text stays, and after the form is sent the page loads again. If the page came from a form POST, the server gets a GET.

### Phase E: lvt

- [ ] `/simplify` on the diff.
- [ ] In Chrome with a generated app in page mode, with and without a WebSocket: a slow delete opens the list without the row, and with "Deleted". After 5 seconds, the text is not visible any more. A refused delete stays and shows the error. Save opens the page of the record.
- [ ] `git grep -nE 'client\.send = |TakePendingJSON|data-pending'` finds nothing in lvt and the client, except changelogs.
- [ ] `TestToastShowsOnce` in `e2e/toast_once_test.go`: one toast after two more updates, and none after a reload.
- [ ] The todos example of docs shows its toasts, and its toast container is not in the state.

### Phase F: end

- [ ] `/simplify` on the diff.
- [ ] `git grep -nE '__(ping|full|navigate|inspect)__|"pong"|X-Lvt-|"lvt-flash"|upload_(start|chunk|complete)' -- '*.go' ':!*_test.go'` finds one definition for each name. `serverMessages` has the redirect of a WebSocket and the events.
- [ ] `cross-repo-test.yml` takes the client branch with the same name, as it does for lvt, and sets `LIVETEMPLATE_FIXTURES_DIR` for all tests of the client. The file does both since 2026-12-30. It runs only for a pull request and on `main`, so its first run comes at the release.
- [ ] `TestCodeNamesInDocs` passes.
- [ ] `go test ./inspect -run TestRoadmapTable` passes with the new text of rule `r4` and the new rule of list `o`. A record of an action that redirects shows `r4`.
- [ ] A new example of docs has three parts: a save that opens the list, a scroll to a new row, and the cursor in a wrong field. Its Chrome test runs with and without a WebSocket.
- [ ] `git grep -n ErrNoHTTPContext -- content` in docs names only the cookie methods and the sign-in.
- [ ] All suites of core, client, lvt and docs pass, with the browser tests.

## Constraints

- Core and the client of M5 come out together, because an older client takes a redirect for a failure.
- `ctx.Redirect` still refuses an address with a scheme or a host. The client also refuses it, if the message does not say that the app wants it.
- Only one phase at a time works on a file. M5b Phase F also changes `context.go` and `connection.go`, and M4b Phases D to G also change `livetemplate-client.ts`. So Phase C runs before or after them, and not beside them. Phase C of [M5e](m5e.md) comes before Phase C here, because it is built.
- No option is new. The 5 seconds, the 10 seconds, and the five redirects in 30 seconds are constants.
- An update without an event and without a redirect has the same bytes as before.
- Nothing is pushed or released.

## Known gaps

- `SetCookie` and `SignIn` still need HTTP. A sign-in form uses a form post, as today.
- Two tabs of one browser share the cookie of the flash. If a second tab loads a page in the same moment, it can show the flash of the first. Today it is the same.
- Without a WebSocket and with two servers, the flash can go away after one second, if the first tree comes from the other server.
- If the next page needs more than 5 seconds, the form opens, and a second click can send the order again. The browser gives no sign that a page load still runs.
- After a download, the page shows the old data until its next update, because the reply has no tree.
- If the client is inside a page that it does not own, a redirect of an action opens the new address in place of the full page, as today over HTTP.
- An app cannot see that an event found no element. Only the console of the browser says it.
- Each page still loads the code that draws a toast, until lvt can serve the script of a component.
- Without JavaScript there are no events, no scroll and no move of the cursor. The page loads again, and the browser goes to its top.
- If the update also brings a new row of a different person above the own one, the list scrolls to that row.
- If a component hides its real input, the cursor goes to the next wrong field.
- If an update removes a field with text during the wait of decision 22, the text is gone, and the page change goes on.
- A row that comes later than the answer, for example from `Async`, does not start the scroll with `added`.

## Contract

The messages have these parts. Each is one Go type or one constant:

| Part | Members |
|---|---|
| From the server | update with `meta` and `tags`, result of an action over HTTP, redirect, pong, error with a code, start of an upload, progress, cancelled upload |
| Codes of an error | `topic_forbidden` today, `render` from M5b (open) |
| From the browser | action, start of an upload, part, end, cancel, end of a direct upload over HTTP, record for the tool |
| Reserved names | `__navigate__`, `__ping__`, `__full__`, `__inspect__`, `upload_start`, `upload_chunk`, `upload_complete`, `cancel_upload` |
| Names in HTTP | the fields `lvt-action` and `lvt-submitter`, the headers `X-Lvt-Upload` and `X-Lvt-Inspect`, the cookie `lvt-flash` |
| Numbers | the format number, 5 |
| From M5b (open) | `page` in the first message, the header `X-Lvt-Page`, and the two numbers of an answer over HTTP |

`__remount__`, `__sync__` and `__close__` never go to a browser, so they stay in `action.go`. The key attributes stay in `testdata/key-attributes.json`, because both sides already test against it. M5f removes all messages of an upload from the WebSocket.

New in the messages, beside the fields of today:

- `{"location":"/products","done":true,"answers":7}`. On a WebSocket also `"flash":"success=Deleted&success=5"`, in the form of the cookie. The second value is there only with `FlashExpiry`. A message from `Mount` or `OnConnect` also has `"replace":true`, and one for a different site has `"external":true`.
- In an update, `"address":"/notes?sort=name#note-7"` after a redirect to the own path.
- In an update, after `reset` and before `number`: `"push":[{"to":"sales","event":"points","data":{"n":2}}]`.
- `location` is the first field of its message. A redirect has no `place`, and the client does not count it. Over HTTP the body also has `replace`.
- `redirect_loop` and `redirect` are only codes of `lvt:error` in the browser. No message has them.

The table adds two columns to the causes of M5b:

| Cause | Redirect | Events | After an error of the method |
|---|---|---|---|
| Page load | yes, with its status code | no | the redirect |
| First tree over HTTP | yes | no | the redirect |
| New connection: `Mount`, `OnConnect` | yes. The connection ends | no | the redirect |
| `Mount` before a POST | yes, if `Mount` returns the error of `Redirect`. Then the action does not run | no | the redirect |
| Action, and its guard | yes | yes | both |
| Link | yes | no | the redirect |
| End of an upload | yes | yes | both |
| Push | yes, after unsent text | yes | none, because no update goes out |
| Remount, tab sync | yes, after unsent text | no | none |
| Async result | yes | yes | both |
| Event of a stream | yes | yes | none, because no update goes out |
| Full page over a WebSocket | no method runs | no method runs | none |
| Guard of an upload | yes, over HTTP | a warning in the log | the redirect |
| `OnUpload` | yes, if the method opens no other page | a warning in the log | none |

With JavaScript, Back skips the page after each redirect from `Mount` or `OnConnect` (decision 4). "No" for events writes a warning in the log. If an action has files and its page has a WebSocket, HTTP brings the redirect, and the WebSocket sends no update for it.

## Risks to act on

- **High: `Mount` redirects in a loop, and the page loads for ever.** Act: the count of decision 4 stops it after five, and Phase C tests it with one and with two pages. The docs show one check that is the same for a page load and a connection.
- **Medium: M5b Phase E moves the code of the requests to `http_page.go`.** Act: no code of core for the redirect starts before its core part is merged. Phase C starts with an audit of `run.go` and of this file.
- **Medium: the page loads again after each new version, and many pages do it at once.** Act: only a new format number starts it, and not each release. The client already spreads its new connections.
