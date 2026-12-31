# M5k details: a page belongs to its last person

Each end of a session gives the browser a new random name, and a page belongs to the last person that core made it for. What core forgets to clean then has an old name, and the next person cannot reach it. The owner's short page is [m5k.md](../m5k.md).

**State:** Done: two trials in copies, and an attack on the second one. The owner said yes on 2026-12-30. Phases A to G are done too. Next: the lead joins the branch.

Each statement has a mark. (ran): a test shows it. (read): only the code or a text shows it. (open): nobody tested it.

Words: the **session** is one person at one browser, from one sign-in or sign-out to the next. Its **name** is random and is in a cookie. The **stamp** is a hash of the session and one of the last user, which core writes into the page. The **hook** is the function `livetemplate.EndSession(w, r)`. The **mark** is the record of a sign-out that core writes into the session store.

## Tracker

| Phase | What | Repository | Waits for | Done |
|---|---|---|---|---|
| A | The cookie, the stamp and the hook | core | nothing | ☑ |
| B | The client loads an old page again, and the tabs tell each other | client | nothing. It comes out together with A | ☑ |
| C | The last old rules go, and the join with the answers over HTTP | core, client | A, B | ☑ |
| D | Our apps and the docs | lvt, docs | C | ☑ |
| E | An attack by an agent that did not write it | all | D | ☑ |
| F | A page goes only when the person changed | all | E | ☑ |
| G | A login that ran out is no sign-out | all | F | ☑ |

## Decisions

**The rule**

1. The session has a cookie of its own: `livetemplate-session`, or `__Host-livetemplate-session` over HTTPS. The value is `rand.Text()`. It goes away when the browser ends.
    - The first name of a browser also has the time of its answer, see decision 3
    - No other value ever becomes the name. `livetemplate-id` stays the group of a guest
    - alternative: `livetemplate-id` is the name, as in the first trial | because: an app can choose the groups of its guests. Then an old name came back after a restart, and one guest closed the tabs of all guests (ran)
    - Two cookies with one of these names count as none, because somebody planted one of them. Over HTTPS, the name without the prefix does not count
    - A browser that sent the name with the prefix gets the new one with it too, also if a proxy did not say that it uses HTTPS | because: the browser otherwise keeps the old name beside a new one, and refuses each page of the next person (ran, Chrome)
2. Core writes the stamp behind the name of the page: `<name>!<11 characters><11 characters>`. The first part is a hash of the session. The second part is a hash of the ID of the last user, and for a guest it is always the same.
    - Each request of a page brings the stamp and the cookie. Core compares them in one place, `identify` in `end_session.go`
    - alternative: compare the time of the page with the time of the mark, as today | because: this needs the store, and M5i Phase F removes the store
3. A page belongs to the last person that core made it for, and it stays until a different person comes or the session ends (`visitor.owns`). A user is the same person if the `Authenticator` gives the same ID. Then the page moves to the session that the browser has now, and keeps the typed text, the cursor and the scroll position.
    - If nobody is signed in now, only the session decides. A login that ran out ends no session, so the page works for nobody and keeps the hash of its last user. `Mount` and the actions then run without a user, as before M5k. If this user comes again, the page is his. If a different one comes, it goes
    - If the session cookie went away too, the page goes, for example after a logout that deletes all cookies (ran, `TestSamePerson_LoginRanOut`). In the first 30 seconds of the browser it stays, because core cannot tell this from several first tabs
    - alternative: the page becomes one of a guest, as in Phase F | because: it then went away at the next sign-in, with the text (ran, attack)
    - The hash of the user has no session in it | because: the page can move to a different session while nobody is signed in
    - A page of a different handler at the same address keeps its stamp too, for example for a different kind of login (ran, `TestSamePerson_OtherHandler`)
    - alternative: the page goes when the session changes, as in Phases A to D | because: a user whose login ran out, and who signed in again, lost the text in his other tabs (ran, attack)
    - alternative: `SignIn` and the hook decide who stays | because: the hook does not know who signs in, and a sign-out can come before the tab asks. So the tab asks when it comes back
    - A page of a guest has only its session. If only the user is new and nobody ended the session, core accepts it. An app with its own login that does not call the hook at the sign-in then keeps the open tabs
    - Several first tabs of a browser get one name each, and the last one wins. No session ended there. So if nobody is signed in, a page stays if its first name is at most 30 seconds older or newer than the first name of now. That session must not be over. A sign-out also ends the other first names of the same user from these 30 seconds (ran, `TestSamePerson_FirstTabsEndTogether`)
    - If such a name is of a different device of the user, its tab connects again and keeps the typed text (ran)
    - The first page of a new browser gets a stamp too, because it comes together with the cookie. If the browser refuses the cookie, core does not refuse this page (ran)
    - A refused WebSocket closes with the code 4001, and a request gets the status 410 with `X-Lvt-Ended`
4. Core remembers in memory that a session is over. A request with the old cookie gets a new name.
    - A session with an open page stays there for 24 hours, at most 200,000 of them. Any other name stays for 10 minutes, at most 50,000. So nobody can fill the memory with names that he made up, or push out a real one
    - No entry goes away in its first 15 seconds, because decision 5 needs it
    - alternative: make the new name from the old one, so that all tabs agree at once | because: a person who knows an old cookie then knows the next one
    - The same list stops late work of the old page: a save, a flash, a publish to its own topic, `Async`, `Stream` and `TriggerAction`
5. The end closes all tabs of the session, in each handler of the process, after the answer. A message with the hash of the session goes to the other servers. Each closed tab asks who is at the browser, with a `HEAD` request and the header `X-Lvt-Ask`.
    - Until the answer, the tab sends nothing and is hidden. A visible tab hides after 0.3 seconds, because most answers come before that
    - The browser gets its new cookies only with the answer of the sign-in or the sign-out. Until then, it still sends the old name, and its login says nothing. So core answers "ask again" (`X-Lvt-Ended: ~`), for at most 15 seconds after the end. If a user loads a page in this time, it gets no new name. If nobody is signed in, this is so only when the new name comes over HTTP | because: a new name would take the place of the one in the answer, and the other tabs then lost their text (ran, `TestPerson`)
    - alternative: the tab waits one second and then loads, as in Phases A to D | because: after a slow sign-out, tab 2 stayed signed in as Alice (ran, attack)
    - If the answer never arrives, the login that the browser sends decides after 15 seconds
    - A click in this time waits in the tab. It goes out only if the person is the same
    - A request can arrive before the tab knows that it must ask. If no method of the app ran, core answers it with 410 and `X-Lvt-Ended: ~`, also if the session ended while the body arrived. The client then sends it again after the question, for the same person only (ran, `TestSamePerson_BodyArrivesLate`)
    - If the WebSocket closes in the middle of a file, the client sends the whole file again over HTTP. It does so after a break of the network too (ran, Chrome)
    - alternative: a second place in the client that sends clicks again | because: the parts for the answers over HTTP and for the new connection build it. They have the exact contract
    - An answer 401 can be a fault of the login. The tab asks again until 15 seconds after its first question, and only then it goes. Another answer that is not of core must stay for one second (ran, `tests/session-ended.test.ts`)
    - The page that called `EndSession` always loads again. So no code of core has to make a page empty and go on
    - A move is like a short break of the network. `Async` and `Stream` of the old connection stop, `Mount` runs again, and `TriggerAction` of an old `Session` gives an error. An action that runs at this moment stores nothing. The form of an action that ran at this moment opens again with its text. Without a WebSocket, the next answer has the full page

**How the new name gets to the browser**

6. An answer over HTTP has the new cookie. A WebSocket cannot set a cookie. So the client of this page sends one `HEAD` request with its stamp, and the answer has the new cookie.
    - alternative: no `HEAD`, because the tabs now tell each other | because: after a restart or on a second server, the next person then saw the page of Alice (ran). In Chrome with one running process, all 15 cases pass without it (ran)
    - A `HEAD` with an unknown name keeps nothing in memory (ran, 100,000 requests)
7. The tabs of one browser tell each other. The client writes the hash of the session into `localStorage`, and a tab with a different hash asks core as in decision 5. It looks at the `storage` event, when the tab wakes, and after Back.
    - This closes an open tab on a second server without a message channel, and a tab that loaded before a slow logout answered (ran, Chrome)
    - alternative: `BroadcastChannel` | because: a tab that sleeps misses the message, and then there is no value to read
    - Without `localStorage`, the server closes the tabs as in decision 5

**When a session ends**

8. `ctx.EndSession()` ends it in an action, in the `Mount` of a link, and in `Mount` when the browser loads a page. The loaded page can stay open. It is then a page of the new session, and has the mark `~end` behind its name.
    - A later `Mount` of this page does not end the session again and does not run `SignOut` again. The client does not load the page again | because: it otherwise signs the next person out (ran)
    - Without a WebSocket, the client leaves this page for the folder above it, when core refuses a click there (ran, Chrome)
    - It removes the stored fields of the open tabs too, as the hook does. A different handler can give them a different group (ran)
    - alternative: an error without `ctx.Redirect`, as in the second trial | because: a page "You are signed out" that calls `SignOut` in `Mount` then left the other tabs open, without an error (ran, attack)
    - In the `Mount` of a new WebSocket and in `OnConnect` it is an error
9. `SignOut` of `CookieAuthenticator` ends it. `SignIn` ends it for a guest and for a different user (owner, 2026-12-30).
    - The same user with a new token keeps the session and the tabs (ran)
    - If his login ran out, core sees a guest who signs in, and the session ends. By decision 3, his tabs keep their text all the same (ran, Chrome)
    - The tabs of a guest load again, and unsent text there goes away. An app must keep the cart of a guest in its database, with a cookie of its own
    - Both keep the stored fields, as today. `ctx.EndSession()` and the hook delete them, but not those of a user whom the same answer signs in
10. An app with its own logout calls the hook, `livetemplate.EndSession(w http.ResponseWriter, r *http.Request)`. It reaches each handler of the process.
    - alternative: a method of `LiveHandler` | because: an app has several handlers, and one forgotten handler is a leak
    - Phoenix LiveView has two steps for this: `configure_session(renew: true)`, and a broadcast of `"disconnect"` to a `live_socket_id` that the app sets
    - It has no error. Without the cookie in the request, it writes one warning and sets a new cookie. It waits for the end of the request, but at most 5 seconds
    - The docs give one order: the app deletes its login, then it calls the hook, and the answer leads to a page with the client | because: this page tells the other tabs, also at a second server (ran, attack)
    - A login handler calls it too, also for the same user. Only the generated login of lvt leaves it out for him | because: its pages have no `Authenticator`, so core sees a guest there
    - If an action ends the session, the page of its redirect comes first, also at the same address. The client loads that page in full (ran, Chrome)
11. If nobody calls the end, core sees a new person in one case: an open tab of the same page, whose address would now give a different user (`hasNewUser`). Core asks the `Authenticator` with the address of this tab and the new cookies.
    - alternative: end it if a cookie of the open tab changed, as in the second trial | because: with the user in the address and a cookie that changes at each load, two tabs loaded each other again without end (ran, attack)
    - A user who becomes nobody is not enough, because a login can be valid for a part of the addresses
    - An open tab can be of a user and work for nobody, because the login ran out. If a user opens a page, core closes this tab, and it asks who is there. The session does not end by this
    - If the `Authenticator` has no answer, the tab stays
    - If a cookie of an open tab is gone, core writes one line into the log for each cookie name, also in production (owner)
12. A sign-out ends only the session of this browser (owner). For all devices of a user, the app calls `Close(UserTopic(id), reason)`.
13. A connection without the session cookie belongs to its user. All these connections of one user are one session, and it ends together with the session of each of his tabs that closes.
    - This closes a frame on a different site, and a tab that connected before an update of core gave its browser the cookie (ran)
    - If the app deleted its login in the store first, core does not learn the user from the request. It then closes the connections that sent the same login cookie as the request (ran, Chrome)
    - If a guest has a group from core, the group takes the place of the user. If the app chose his group, core does not know that two of his tabs are one browser
    - alternative: a sign-out in a tab without the cookie ends all sessions of the user | because: his other devices then lose their session, and the owner wants them to stay
    - alternative: always find the browser by its equal login cookie | because: two devices can have the same cookie (reasoned). In the case above, such a device only connects again

**When the login has no answer**

14. If the `Authenticator` returns an error that wraps `ErrAuthUnavailable`, or panics, the page, a POST and the WebSocket get the status 503. All other errors stay 401.
    - alternative: 503 for each error | because: an app returns an error for a wrong password too, for example with `BasicAuthenticator`

**The stored fields, until M5i Phase F**

15. M5k keeps the mark in the session store for stored fields only. It writes and reads the mark as today. The pages do not use it any more.
    - because: an app can give two persons the same group, and the fields have the group as their key
    - `MemorySessionStore` gets no mark for a guest without a stored field, or for a group that core made for the same request, because nobody gets this group again. So requests of a stranger do not fill the memory (ran, `TestSamePerson_EndOfNothing`)
    - alternative: look for the groups that stay, as in the first trial | because: it leaked after an error of the `Authenticator`, and after a slow save (ran)
    - The hook has one more step, `removeFields`: it asks the open tabs and the `Authenticator` for the groups | because: without it, `TestSessionName_Hook` fails
    - If an open tab gave a group, the hook does not take a group that the `Authenticator` gives for nobody | because: the login is gone already, and this group can have the fields of all guests (ran)
16. If the store fails, the session is over all the same. `EndSession` returns an error, and the page can show its text.
17. The end of a direct upload opens only for the person who began it. The user is in the seal, and for a guest the hash of the session.
    - alternative: compare the time of the upload with the mark, as before | because: this needs the store. Without any check, a file of an old client came to the next person (ran, attack)

**The answers without a WebSocket (M5b)**

18. The copy of a page and the kept answers of a tab have the session in their key. The next person with the ID of an old tab gets neither of them (ran).
    - If the browser sends the request of a sign-out again, it still has the old cookie. It then gets the kept answer, with the new cookie | because: the answer 410 would lose the page after the sign-out. Only a request with the same cookies, number and address gets it (ran)
    - The end of the session also ends work that an answer waits for (ran)
    - A form with a file goes over HTTP beside the WebSocket of its page. After its sign-out, this WebSocket runs nothing more, and it closes 5 seconds later | because: the client otherwise loads the old page, and not the page of the redirect (ran, Chrome)

## The rules, and the attack that fails without each one

I took away each rule alone, and each time the named test failed (ran). Only the row "The tabs tell each other" is from the second trial: a client without this rule, in Chrome.

| Rule | A test that fails without it | After M5i Phase F |
|---|---|---|
| A random name in its own cookie, `__Host-`, two are none | `TestSessionName_Cookies`, `_ProxyThatSaysNothing` | stays |
| The stamp is compared | 85 cells of `internal/twopeople` | stays |
| The user is in the stamp | `TestSessionName_NobodyCalls`, `TestPerson` (Chrome) | stays |
| The same user keeps the page | `TestSamePerson`, `TestPerson` (Chrome) | stays |
| The page keeps its last person while nobody is signed in | `TestSamePerson_LoginRanOut`, `_TabOfTheLastPerson`, `TestPerson` (Chrome) | stays |
| Several first names of one browser | `TestSamePerson_Raced`, `_FirstTabsEndTogether`, `TestPageOfAnotherUser`, `TestPerson` (Chrome) | stays |
| Core waits for the answer of a sign-in or a sign-out | `TestSamePerson_LoadBeforeTheAnswer`, `_LoadBeforeTheSignIn`, `_EndIsTooLate`, `TestPerson` (Chrome) | stays |
| The client hides the page, holds the clicks and asks | `tests/session-ended.test.ts`, `TestPerson` (Chrome) | stays |
| The first page has a stamp | `TestSessionName_FirstPage` | stays |
| Names that are over | `TestEndSession_NextClick` | stays |
| Late work of the old page stops | `TestEndSession_LateNews`, `TestEndSession_FilePageCloses` | stays |
| A page that opens while the session ends | `TestSessionName_EndsWhileATabOpens` | stays |
| The tabs close after the answer, and the page of the action last | `TestEndSession`, `TestEndSession_FileFormInChrome`, `TestEndSession_FileFormStaysInChrome` | stays |
| The other servers get a message | `TestEndSession_OtherServer` | stays |
| The `HEAD` | `TestSessionName_HeadOfAStranger` | stays |
| The tabs tell each other | `TestSignal` (Chrome) | stays |
| Connections without the cookie | `TestSessionName_WithoutTheCookie`, `_TabWithoutASession`, `TestSamePerson_LoginIsGoneInTheStore` | stays |
| `SignIn` and `SignOut` | `TestSessionName_SignIn` | stays |
| The page of a sign-out stays, and ends nothing again | `TestSessionName_SignOutPage`, `TestEndSession_Mount`, `TestSamePerson_SignOutPageAgain` | stays |
| The redirect of a sign-in or a sign-out comes first | `TestSessionRedirect` (Chrome) | stays |
| The flash of before the end | `TestEndSession_LateNews`, 47 cells | stays |
| A new person without a sign-out | `TestSessionName_NobodyCalls`, `_OtherUserAtAPage` | stays |
| The session is in the seal of an upload | `TestSessionName_DirectUpload` | stays |
| The session is in the key of a tab over HTTP | `TestTabAfterSignOutOverHTTP` | stays |
| A repeated sign-out gets its answer again | `TestRepeatedSignOut` | stays |
| The mark of the stored fields | `TestEndSession` | goes |
| Fields in other stores | `TestEndSession_OtherHandler` | goes |
| The copy of the fields in memory | `TestEndSession_RememberedRecord` | goes |
| A page whose save is refused | `TestEndSession_WithoutBroadcaster` | goes |
| `EndSession` looks for the groups | `TestSessionName_Hook`, `_HookAfterTheLogin`, `TestSamePerson_FieldsOfTheOpenTabs` | goes |

These are 30 rules, and 25 after Phase F of M5i. Two of them came with the answers over HTTP of M5b. The code before M5k has 17 for the same work, and they do not see a person who changes without a call of `EndSession`. So M5k does not have fewer rules, and core has about 320 more lines with it. Phase F of M5i takes the last five rows away.

## Order

M5k comes first, and M5i Phase F comes later. M5i Phase F then deletes the last five rules of the table together with the store.

- alternative: M5i Phase F first | because: it removes the mark that protects the pages today. Until M5k is there, an old page would work for the next person
- alternative: both together | because: M5i Phase F waits for the typed layer of lvtpb. The page after a break (M5i Phase A) needs the name of the session before that

## Files

| Repository | Files | Decisions |
|---|---|---|
| core | `end_session.go`, `page_id.go`, `context.go`, `connection.go`, `mount.go`, `run.go`, `posted.go`, `takeover.go`, `session_impl.go`, `internal/session/registry.go` | 1 to 8, 11, 13, 14 |
| core | `auth.go` | 9, 14 |
| core | `stored_record.go`, `direct_uploads.go` | 15 to 17 |
| core | `http_tabs.go`, `kept_answers.go`, `http_work.go` | 18 |
| core | `session_name_test.go`, `same_person_test.go`, `internal/twopeople/want_test.go`, `e2e/inspect/person_test.go`, `e2e/inspect/session_redirect_test.go` (all new, except `want_test.go`) | all |
| core | `docs/references/session.md`, `authentication.md`, `docs/design/CODE_STRUCTURE.md`, `CHANGELOG.md` | 1, 6 to 14 |
| client | `transport/browser-session.ts` (new), `dom/curtain.ts` (new), `dom/link-interceptor.ts`, `transport/page-token.ts`, `transport/websocket.ts`, `livetemplate-client.ts`, `dom/redact.ts` | 3, 6 to 8 |
| lvt | `internal/kits/system/multi/templates/auth/handler.go.tmpl`, `pkg/cookie/cookie.go`, `lvtpb/auth.go`, goldens | 10 |
| docs | `examples/login/`, the page about sessions | 9, 10, 12 |

## Assumptions to verify before building

- No other part changes `connection.go`, `end_session.go` or `livetemplate-client.ts` at the same time. The answers over HTTP change `mount.go` and `posted.go`, so Phase C joins them.
- Only an app with its own copy of an old client mixes versions. Core names one version of its client (read, `client_assets.go`).

## Phase A: core

- Audit: read each `case` of `identify`, and each caller of `EndSession` in the tests.
- Implementation: decisions 1 to 6 and 8 to 17.
- [x] `go test ./...` passes, with the cells of `internal/twopeople`.
- [x] `TestSessionName_*` passes, and each test fails without its rule in the table above.
- [x] The references in `docs/` say what the code does now: the new cookie, the hook, `SignIn`, and 503.
- Learn: an own group of guests needs two rules in the hook, one for an open tab and one without. A sign-out page over HTTP must be of the new session, because the next person can sign in while it is open.

## Phase B: client

- Audit: `onSessionEnded` in `livetemplate-client.ts`, and each user of `PageToken`.
- Implementation: decisions 3 and 6 to 8. A page that never had a connection only connects again, without its stamp, so a page of a cache does not load for ever.
- [x] `npx jest` passes, with `tests/session-ended.test.ts`.
- [x] The bundle grows by at most 1.5 kB. It grew by 0.7 kB.
- Learn: a page whose load ended the session is right to stay, so the client must know the mark `~end`. Without it, the page loads again.

## Phase C: the join, and the old rules go

- Audit: each key of core that has a group or a user, and no session.
- Implementation: the copy of a page over HTTP gets the session in its key. The marks stay only for the stored fields.
- [x] The diff of A, B and C was read with the questions of `/simplify`, by hand and without its review agents. One dead field, two hashes and two slices for each request went away.
- [x] `go test -race` passes for the root package, `./internal/...` and `./pubsub/...`.
- [x] Chrome: the programs of the two trials and of the attack pass, with a real deploy from v0.39.12. Six cases of `TestSteps` and `TestNote` say FAIL as in the second trial, because the programs themselves are wrong there. In no case does the next person see or save something of Alice, outside the known gaps.
- [x] `e2e/inspect` passes in Chrome. `TestEndSession_FileFormInChrome` shows the page of the redirect after a sign-out with a file.
- [x] Forty normal events lose the same as before M5k (`TestKeeps`, a program of the trial).
- [x] `TestOwnerOfEachValue`, a program of the trial, finds no value of a different person in an answer or in memory. It finds the five planted leaks.
- [x] A page load costs at most 1 microsecond more than before M5k. It costs 0.5 more. A click and a connect over the WebSocket cost the same. A click over HTTP costs 0.4 more of 48, which is less than the difference between two builds of the same code.
- [x] `TestConnect_SubscribesBesideTheStore` passes, and fails if the connection does one after the other.
- Learn: Phase A made a connect with Redis slower, because it subscribed only after the read of the store. No test saw it. The comparison with the old file did.
- Learn: `e2e/inspect` found that a sign-out in a form with a file lost its redirect. It is no part of the tests that a commit runs.
- Learn: the first repair kept this page open for five seconds, and only a click was tested. A `Publish` of a different device and the result of an `Async` still came to it. Now an ended session runs nothing that the server sends.

## Phase D: our apps and the docs

- Audit: each logout and login handler in our repositories.
- Implementation: the hook in each of them. The docs of `EndSession`, `SignIn`, `SignOut` and `Authenticator`.
- [x] `cookie.ClearLiveTemplateSession` has no caller in the kits, and is marked as deprecated.
- [x] Two tabs in Chrome: `TestAuth_SignOutReachesTheOtherTab` for lvtpb, `TestLogin_SignOutReachesTheOtherTab` for the login example, and `TestLoginMessageShowsOnce` for a generated app. After the sign-out, tab 2 shows no user. The first and the last one fail without the hook.
- [x] The docs show the hook in a logout handler and at an own login, and say who needs it. They say that a user must keep one ID, and that the cart of a guest needs the database (`content/guides/sessions.md` and `content/reference/authentication.md` in the docs).
- Learn: the change of an email address in lvtpb also gives the user a new login, so it ends the session too. An app that `lvt` generated before keeps its old handler, so the changelog says which two lines to change.

## Phase E: the attack

- [x] A fresh agent attacked core, client, lvt and docs. It found four things to repair and eight smaller ones. Phase F repairs seven of them, and the others are in the known gaps.
- Learn: the first four had two causes. Core asked if the name of the session changed, and not if the person changed. And the client looked at the end of the session before the redirect.

## Phase F: a page goes only when the person changed

- Audit: `visitor.owns` and all callers of `identify`, `EndSession` and `renewSession`. In the client, `sessionEnded` and all requests.
- Implementation: decisions 3, 5, 8, 9 and 13.
- [x] `TestPerson` passes with 80 seeds: random steps of Alice, Bob and guests in one Chrome, with two servers. After each step, no tab has something of a different person, and the text of the same person is still there. It finds nine planted faults, on both sides.
- [x] `TestSessionRedirect` passes: a sign-in, a sign-out, `EndSession` and a sign-out link, each with and without a WebSocket. They go to a page with the client, to one without it, and to the same address.
- [x] Each repair was taken away alone, and its test failed.
- [x] A page load, a click and a connect cost the same as before this phase. The first page of a new browser costs 3 microseconds more, 70 in place of 67. This occurs one time for each browser.
- [x] An entry of the lists of decision 4 needs 125 bytes, so the full lists need about 31 MB. Many sign-outs in 15 seconds can go over it, because no entry goes away in its first 15 seconds.
- [x] `go test -race`, `e2e/inspect`, the client tests, and the login tests of lvt, lvtpb and docs pass.
- [x] The programs of the attack show no text of Alice to Bob, outside the known gaps. In the steps where `TestSteps` types after the sign-out, a page of a guest is open (ran). The program then signs Bob in without the hook, so the page stays, as decision 3 says.
- Learn: `TestPerson` found five faults that no other test found. Four of them lost text or a redirect, for example when a page loaded before the answer of a sign-in.
- Learn: if a browser goes to a different page, the client must know it before its first request. It otherwise loads the old page and stops that.

## Phase G: a login that ran out is no sign-out

- Audit: `visitor.owns`, `parsePageToken` and `hasNewUser`. In the client, `askWho` and `post`. In v0.39.12, a page whose login ran out works for nobody and keeps its text. If `Mount` sends a guest away, the page stays as it is (ran, Chrome).
- Implementation: decisions 2, 3, 5, 11 and 15.
- [x] `TestSamePerson_*` passes. Each of 17 planted faults makes one of its tests fail.
- [x] `TestPerson` has two new steps: the login runs out (in the store, by time, in the browser), and all tabs connect again. It passes with 80 seeds, and finds five planted faults.
- [x] The client tests fail without each of its three repairs.
- [x] A page load, a click and a connect cost the same as before this phase. The differences are as large as those between two runs of the same code.
- [x] 581,000 calls of the hook with invented names need 35 MB. Before this phase, they needed 309 MB. As many actions that call `ctx.EndSession` need 46 MB, and before 178 MB.

## Constraints

- No new option. A new app is right without a call.
- `CookieAuthenticator`, `BasicAuthenticator` and an own `Authenticator` compile without a change.
- A user on two devices stays signed in on the second one.
- The name of a session is in no page, no log and no message to a different server. Only its hash is there.

## What changes in the other plans

| Plan | What | Change |
|---|---|---|
| M5b | The status 401 after a panic of `Identify` | It is 503 now (decision 14) |
| M5b-store | Decisions 3 to 8, 17, 21, 22, 31 and 33 | The mark stays only for stored fields, and pages do not use it |
| M5d | An own logout must send `Clear-Site-Data` | The hook, `EndSession`, `SignIn` and `SignOut` give the new name in one place, `renewSession`. M5d puts the header there |
| M5f | Decision 11, the sealed text of a kept file | The hash of the session is in the seal. Then a text from before the sign-out does not open |
| M5i, 5 | The cookies that say if the person is the same after a break | The stamp says it |
| M5i, 22 | `EndSession` without marks, and `sharesLogin` | Decision 5 replaces both. M5i Phase F deletes the last five rules of the table |

## What a developer sees

- A sign-out ends the session in all apps on this host, also in a different app with its own login. A user who is signed in there keeps his page, and a guest there starts again without his cart. On a computer for development, all ports of `localhost` are one host.
- `EndSession` in `OnConnect` is an error. In the `Mount` of a new WebSocket it is an error too.
- The action that ends the session cannot show its own last page, because this page loads again. A `Mount` can.
- A user who signs in again keeps the text in his open tabs. A tab is hidden while it asks. After a slow sign-in, this can take as long as the answer.
- If several tabs of a new browser open at the same moment, some of them connect again one time, and keep their text.
- Middleware must let a `HEAD` request to a page through, as it does a `GET` request. If it answers the question of a tab itself for one second, the tab loads again. For an answer 401, this takes 15 seconds. So if the `Authenticator` gives an error for guests, the other tabs are hidden for 15 seconds after a sign-out.
- An app that calls `EndSession` after it wrote the answer gives the browser no new cookie. Its next page is then hidden for up to 15 seconds, and core writes one warning into the log.
- If a login runs out, the open pages work for nobody, as before M5k. If the same user signs in again, they are his again, with the typed text.
- An `Authenticator` that gives a new user for each request loads its page one more time. Its clicks without a WebSocket get the status 410.
- An `Authenticator` that cannot answer gives 503 in place of 401.

## Known gaps

- **An app with its own login that calls nothing.** Core sees only the case of decision 11. The log line helps. Phase D puts the hook into our own apps and docs.
- **The hook cannot learn the group of the fields.** The app deleted the login first, no tab is open, and the app chose a group that stays. The fields stay, and the next person of the same group sees them (ran). Core writes a warning if the `Authenticator` gives an error. M5i Phase F closes it, and is in the same release.
- **A sign-out in a tab without the session cookie, beside a tab with it.** The tab with the cookie stays open until its next load (ran). This needs a page in a frame whose cookies the browser blocks. Decision 13 says why.
- **A guest whose browser refuses all cookies, in an app that gives all guests one group.** His other tab stays open after a sign-out (ran).
- **A guest loses typed text in his other tabs in two cases.** He signs in, with `SignIn` or the hook. Or he opens two first tabs more than 30 seconds apart, and the first answer needs that long. Core cannot tell the first case from a different person who signs in.
- **An app whose pages have no `Authenticator`.** Core sees each visitor as a guest, so a new sign-in with the hook takes the text in the other tabs. The generated login of lvt does not call the hook if the same user is still logged in. But if his login ran out, the text goes away (read). The docs say that each handler behind a login needs an `Authenticator`.
- **A tab that was open before the update.** It still runs the old client. After a sign-out, core closes its connection, but the old page stays on the screen until its next click or load (ran, Chrome). Its next click works for the person of now.
- **Several people with one user ID.** They are one person for core, also at one browser. This is also so for two `Authenticator`s at one address that give the same ID to two people. The docs say it.
- **Values that are not stored start again in the other tabs of a user who signs in again.** The tab connects again, as after a break of the network. Typed text and fields with `lvt:"persist"` stay.
- **A click in the few milliseconds before the WebSocket closes.** The browser can drop it, as at each other close. The part for the new connection repairs it.
- **A sign-out that ends on a page without the client.** Tab 2 at a second server without a message channel stays open until the next page of core loads (ran). An app without a WebSocket has the same gap, also after the Back button. The page shows its old text until then, or until the next click (ran). The docs say it.
- **The same sign-out, if its answer needs more than 15 seconds.** Tab 2 then stays signed in until the next page of core loads. An app that deletes the login in its store first does not have this gap (read).
- **A WebSocket at a different host than the page.** It gets no session cookie, so core finds the tab only by its login cookie. With it, the tab closes (ran). Without it, the tab stays open until a page of the new session opens (read). The docs say it.
- **One tab at `http` and one at `https`.** These are two sessions, and a sign-out ends only one of them (ran). The docs say it.
- **A logout that deletes all cookies and does not call the hook, in a browser without `localStorage`.** The open tab stays (ran without a browser). With `localStorage`, it loads again (ran, Chrome). In the first 30 seconds of the browser, it stays open there too, without the user (ran, Chrome).
- **A flash that comes late, with two servers that share neither a store nor a message channel.** An action that ends after the sign-out shows its flash to the next person (ran).
- **A session that core forgot.** No page was open here, and the browser never got the answer of the sign-out. After 10 minutes, a request with the old name then works again. The login cookie then decides as always.
- **A page of core in a shared cache.** It has the hash of the first browser, so it connects one second later at each visit (ran). No text of a different person comes. The docs say that a page of core does not go into a shared cache.
- **Late news at a second server.** Two servers have one store and no message channel, and the app gives all guests one group. An `Async` or a kept `Session` of Alice can then still reach the open tab of Bob (ran, 2 of 8 cases).
- **The `HEAD` never arrives, and the server restarts.** The page of Alice then works for the next person of the same browser (ran). Without a restart it is closed.

## Risks

- **A page loads again and again.** An `Authenticator` that gives a new user for each request makes each stamp wrong. A page that never had a connection does not load again (Phase B), and this stops it over a WebSocket. Act: a warning at the second refusal of a new page.
- **An app with its own copy of an old client keeps the page of Alice on the screen.** Act: the release notes say that both versions belong together.
