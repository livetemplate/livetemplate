# Plan: M5a, repairs that need no design

M5a repairs faults of the released versions. Each repair is small and does not wait for a different step. The owner's short page is [m5.md](../m5.md).

## State

Done: the audit, and a second agent that tried to refute it (2026-12-25). The owner answered the questions and approved the plan (2026-12-25). Phases A to E are complete (2026-12-26). The last commits with code are `cc6589d3` in core, `b8b0858` in client and `57e6447` in lvt, on the branches `m5`. The larger repair of file inputs moved to M5f. The owner agreed on 2026-12-25. Next: [M5b](m5b.md).

| Phase | What | Repos | Status |
|---|---|---|---|
| A | A cancelled click, `data-confirm`, and links with a key | client | ✅ |
| B | The cache of the JSON answer, the address of a direct upload, and the guard of an upload | core | ✅ |
| C | The login limit, the hover lines, and small faults of the generator | lvt | ✅ |
| D | A file does not go to a different record, and each upload gets an answer | core, client, lvt | ✅ |
| E | All suites and the docs | all | ✅ |

The tests of the audit are in the owner's cache folder `livetemplate-m5`, outside the repo.

## Decisions

The owner's rule of 2026-12-25: a decision must be good for every customer of LiveTemplate and for later uses. What the owner's own apps do today only shows what a change can break.

1. The work is on the branches `m5`. They start from `m4b` in core and client, and from `m4a` in lvt and docs. The repairs come out with all of M5, and not in an early release. Owner, 2026-12-25.
   - If M4b Phase A is not complete, Phase C (lvt) goes first, because M4b changes `mount.go` and `dom/event-delegation.ts` now
   - alternative: branches from the released `main`, for an early release | because: the owner did not want one
2. If a script of the page cancelled a `click` or a `submit`, the client sends nothing. The rule reads `event.defaultPrevented`. It does not apply to keys, drags or other events.
   - because: `preventDefault` is the standard way for a page to stop a click, so each developer expects it
   - A listener that the page adds later on `document` can cancel too. A listener on `window` can cancel only in the capture phase
   - alternative: only `submit` | because: a button can be outside a form, and a trial with `submit` only still sent the delete
   - alternative: all events | because: `preventDefault` is usual for keys and drags
3. The client's own link code can cancel the click before the action code sees it. This cancel does not count: a link with `lvt-on:click` sends its action as today.
   - because: a trial showed that such links stop to work, if the listeners are connected again
4. `data-confirm="text"` asks with `window.confirm` for a click and for a submit, and not for other events. For a submit, the client reads it from the button that the user clicked, and else from the form. The text is not a part of the data.
   - The question comes at the click, before a delay. It also comes before the client is connected, and No then stops the browser too
   - It also asks for a link and for a button with `command`. After No, the dialog of the command does not open or close. One act of the user gets one question
   - The text went to the server as the value `confirm` before. An app that reads it must use a different name
   - Without JavaScript there is no question. The docs say it
   - alternative: no new attribute, because `onclick="return confirm()"` works after decision 2 | because: a page with a strict content security policy cannot use `onclick`
5. The link code leaves a click to the browser if Ctrl, Cmd, Shift or Alt is down, if the button is not the first one, or if a script already cancelled the click.
   - alternative: none considered
6. The JSON answer of a page has `Vary: Accept` and `Cache-Control: no-store`.
   - because: the client requests the address of the page as JSON, and Back then shows this answer from the cache
7. The second record gets the photo of the first one (A2 of the short page). The repair moves to M5f, with [the rule for files](m5.md#m5f-files-over-http). The owner approved it for M5a first, and agreed to the move on 2026-12-25.
   - because: M5f sends files over HTTP. The parts for a new connection, for the wait of a submit and for a page without a WebSocket would then be built two times. All of M5 comes out together, so no customer gets the repair later
   - Until M5f, the client empties each file input that it empties today, and a few more. It never keeps a file that it takes out today:
     - An update that changes an attribute of the input empties it, also if only the `class` changes. An update that makes the input again also empties it. So after a refused form, the user can have to select the file again
     - New: the input is also empty if the key of a row around it changes. `utils/chosen-files.ts` compares these keys before and after each update
     - because: the page does not always say for which record a file is, so the client cannot know it. The first text of this decision kept the file if only the look of the input changed. For this, the client compared the form: its `id`, `name`, `action`, buttons and hidden fields. Two versions predicted the change from the new HTML, and one compared the real page. An attack on each version found about 10 new cases in which a file went into the wrong record or was lost. For example, only an email field or the text of a button named the record, or the fields had no form around them
     - An input that does not change keeps its file as today, also if its form shows a different record. An `id` with the record on the input prevents this. An `lvt-upload` input without a name can still take its file to the next form, if its own form goes away
     - alternative: repair the comparison for the new cases | because: after each repair, the next attack found new ones
   - These repairs stay in M5a, because they are correct with each rule:
     - A file that core refused, or that did not arrive, goes out of the input. Otherwise the browser reports no change when the user selects the same file again. M5f decides this again, because its proposal keeps such a file
     - Core answers each start of an upload, on both transports. If it refuses the start, the answer is one refused entry with the reason for all files. The form is the one of [decision 8 of M5b](m5b.md). It also applies to the rate limit, and to a message that core cannot read
       - because: the client takes the next answer for the oldest start that waits. Without an answer, a file went to a different record
       - An empty file is refused alone. Before, it stopped all files of the choice
       - M5b still does two parts: `.lvt.UploadError` on the page at once, and the text of a presigner error
     - A submit finds each input of its form, also one with `form="..."` outside it
     - Each choice of files has its own record in `upload/upload-handler.ts`, and a submit sends a file only if its input still shows it. Before, a submit with `AutoUpload: false` sent a file that the user had replaced, and the file of a different record or form
     - The client starts each file one time. A second `change` event for one choice, or a submit during an upload, does not start it again. Before, `OnUpload` ran two times for one file
     - An update that empties an input also stops an upload that did not start yet. An upload that runs goes on. If a reset or a script empties the input, an automatic upload goes on
     - A new choice cancels a file that waits for the submit of an input that is gone. Before, this file kept the place with `MaxEntries: 1`
     - A submit starts its uploads before the client locks the form. Before, `OnUpload` did not get the fields of a `<fieldset>`, for example the `id` of the record
     - If `OnUpload` returns an error, the page gets `lvt:upload:error`. Before, it got `lvt:upload:complete`
     - After a success, the file input is empty, also if the update made its form again
     - A field with a name such as `matches` or `parentNode` hides this member of its form. The client reads the members that it needs from the prototype. Otherwise a click failed, or the tab stopped
     - A text field can become a file input. Before, the client copied the typed text into it, and the update failed
8. The login limit counts four actions: login, register, magic link and forgot password. There are two counts. For one account or email: 5 at once, and then one in 10 seconds. For one address: 50 at once, and then one each second. A page load does not count.
   - For a password, the count of 5 is for the email at one address. All addresses together have 50 at once, and then one each second. Otherwise one computer can lock a person out for ever
   - For mails, each kind has its own count of 5, from all addresses. So requests for a new password do not stop the login mails
   - A token from a mail counts only if it is wrong. This includes the link that confirms an email
   - The query for a token also asks for its kind. Today, the token of a mail link also works as a login cookie
   - A new password from the mail logs the person in. Otherwise an attack on the password form also stops a person who has just set a new password
   - because: many people can share one address, for example in an office, a school or a mobile network. The count of today, 5 for each address, stops all of them. The count for the account protects the person whose mailbox or password is the target
   - The limit moves from the middleware in `main.go` to a function in `pkg/ratelimit`. The four methods call it, so it is the same on both transports. It uses the rule for proxies of today
   - The pages of a magic link and of a new password keep their limit for a request with a token
   - For three actions, the refusal is an error in the form. Login is a usual form post, so its refusal stays a redirect. This is safe, because the page load does not count
   - alternative: a page with status 429, and the limit as today | because: two people behind one address then still block each other, and mails over the WebSocket have no limit
9. Tooltip, rating and tagsinput lose their hover and focus attributes. CSS and `lvt-el:` do this work. Their Go methods for it go. The tooltip gets a text for its trigger, because its template has none today.
   - because: these events never fire today. Each one would be a request, and from M5b an action without a method shows an error
10. Two copies of the page layout in lvt go, because no code reads them. `lvt gen resource --with-authz` asks for `lvt gen authz` first, because the app does not compile without it. The templates lose the tag `lvt:"transient"`, which does not exist.
11. For a direct upload, core accepts only an address that it gave to this session before, and for this field. An address that is not known gives an error at the field. Owner, 2026-12-25: repair it in M5a.
   - because: today the browser sends the address after the upload, and core believes it. This also occurs on a page with a WebSocket, and without a start message. Only a comment in the code says it, and the docs do not. An app that opens the address on the server can then read an address of its own network
   - The addresses are in the session store, so a second server knows them too. The messages and the client do not change. The audit of Phase B decides the form in the store, and how long an address stays there
   - alternative: only a warning in the docs, and the repair in M5f | because: the warning then describes a fault that everyone still has
12. The start of an upload over HTTP runs the action guard of the app, as over the WebSocket. The store keeps a hash of each address and not the name of the file. One session has room for 1,000 addresses.
    - because: the attack got an address of the storage from an app whose guard refuses each action. It also made the server keep 179 MB with 200 requests. The hash makes this 1 KB for a file. There is still no limit over all sessions, and the docs name the guard as the way to limit it
    - Two servers that write at the same moment lose no address, because each file has its own key in the store
    - alternative: none considered

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| client | `dom/event-delegation.ts`, `dom/link-interceptor.ts`, `dom/cancelled.ts` (new), `dom/hash-link.ts`, `dom/invoker-polyfill.ts`, `utils/rate-limit.ts`, `tests/cancelled.test.ts` (new), `tests/navigation.test.ts`, `CHANGELOG.md` | 2 to 5 |
| core | `mount.go`, `direct_uploads.go` (new), `session_stores.go`, `internal/upload/registry.go`, `internal/upload/protocol.go`, `internal/send/message.go`, `CHANGELOG.md`, `docs/references/uploads.md`, `docs/references/client-attributes.md`, `docs/specifications/tree-update-specification.md` | 4, 6, 11, 12 |
| core | `mount.go`, `internal/upload/protocol.go`, `upload_start_test.go` (new), `docs/references/uploads.md`, `docs/references/controller-pattern.md` | 7 |
| client | `upload/upload-handler.ts`, `dom/event-delegation.ts`, `livetemplate-client.ts`, `utils/chosen-files.ts` (new), `utils/node-key.ts`, `dom/form-methods.ts`, `tests/file-input.test.ts` (new), `tests/file-input-records.test.ts` (new), `tests/upload-files.test.ts` (new), `tests/upload-client.test.ts` (new) | 7 |
| lvt | `e2e/file_input_test.go` (new) | 7 |
| lvt | `pkg/ratelimit/`, `internal/generator/auth.go`, `internal/kits/system/multi/templates/app/main.go.tmpl`, the auth templates | 8 |
| lvt | `components/tooltip/`, `components/rating/`, `components/tagsinput/` | 9 |
| lvt | `internal/kits/system/{simple,single}/components/layout.tmpl` (deleted), their `kit.yaml`, `commands/gen.go`, the four resource templates of the kits, `internal/generator/templates/resource/handler.go.tmpl`, `testdata/golden/` | 10 |
| lvt | `e2e/`: `TestBackShowsPage`, the answer No in three places, ten loads of the login page, the tooltip (all new) | 2, 6, 8, 9 |
| docs | `content/reference/client-attributes.md`, `content/reference/uploads.md`, `content/guides/progressive-complexity.md` (the sentence about `saveDraft` is wrong) | 4, 5, 11 |

## Assumptions to verify before building

- What a page loses if it cancels a click and still needs the action. The changelog must show the repair for such a page.
- The released versions have the faults 2 to 6 and the one of decision 11. The tests ran on the local branches, and the released code was only read. For fault 2, the test used the same calls and not a generated page.

## Acceptance criteria

Phase A

- [x] `/simplify` on the diff.
- [x] `cancelled.test.ts`: a refused `onclick`, `onsubmit` and `data-confirm` send nothing, on a button in a form, on a button outside a form, and on an element with `lvt-on:click`. The same tests send the action after Yes. The refused cases fail before the change, except `onclick` on the submit button of a form.
- [x] A refused `data-confirm` before the client is connected stops the form post of the browser.
- [x] A link with `lvt-on:click` sends its action, also after the listeners are connected again.
- [x] `navigation.test.ts`: with Ctrl, Cmd, Shift or Alt, the client does not cancel the click and requests nothing. In Chrome, Ctrl with a click opens a new tab, and the page stays.

Phase B

- [x] `/simplify` on the diff.
- [x] `TestBackShowsPage` in Chrome, without a WebSocket: after Back, the type of the page is `text/html`.
- [x] `TestRfRefFromBrowser` of the audit passes: core refuses an address that it did not give, with and without a WebSocket. The example `upload-modes` still uploads in Chrome. Two servers with one store accept the address of the other one, also when both write at the same moment.
- [x] `TestActionGuard_UploadStartOverHTTP` passes. It fails before the change.

Phase C

- [x] `/simplify` on the diff.
- [x] In Chrome with a generated app: the answer No keeps the row on the detail page, in the edit dialog and in the table. The app uses the local core and serves the client of Phase A. The test makes sure that the page loaded this client.
- [x] Ten loads of the login page show the page. 14 requests for a magic link to one mailbox at once send at most 5 mails, over the WebSocket and over HTTP. A flood of other emails does not empty the count of one email. 30 different people behind one address can log in at the same moment.
- [x] `git grep -nE 'lvt-on:(mouse|focus|blur)' -- components` finds nothing. In Chrome, the tooltip shows on hover and on focus, and no message goes to the server.
- [x] `lvt gen resource posts title --with-authz` without `lvt gen authz` stops with a message that names this command.
- [x] An app of each kit builds, and starts without the warning `Invalid lvt tag`.

Phase D

- [x] `/simplify` on the diff.
- [x] No file stays where the client of commit `2158803` empties the input. A comparison of both clients with 12,000 random pages of each kind shows it, also for `updateDOM` on an element with a `data-key`.
- [x] A file is lost only where the key of a row around the input changed. One exception is allowed: an update that fails in `2158803`, because it writes typed text into a file input.
- [x] `TestFileInputThatChanges` in Chrome: a refused form sets `aria-invalid` and a class on its file input, and the input is empty. The user selects the file again, and it arrives. An upload that runs also arrives.
- [x] `TestFileInputOfDifferentRecord` in Chrome: the file of record 1 does not go into record 2, if the update changes the input.
- [x] `file-input-records.test.ts`: the input is empty if the key of a row around it changes. It fails before the change.
- [x] `TestSameFileAgain` in Chrome: the user can select the same file again after a refusal.
- [x] An update of a list with 2,000 rows and one file input in each row is not slower than before the change. The test has four forms of the list, each with and without a selected file. The new client is between 12% faster and 5% slower, and 5% is 0.2 ms here. This is within the spread of the test.
- [x] A submit sends a file from an input with `form="..."` outside the form, and starts its upload with `AutoUpload: false`.
- [x] `file-input-records.test.ts` in the client: 400 random pages get a random update. No changed input keeps its file, and no file is in a row with a different key.
- [x] `upload-files.test.ts` in the client: two choices before the first answer, two files with one name, and a submit after the input shows a different file.
- [x] `TestSubmitDuringUpload` in Chrome: a submit during a Proxied upload runs `OnUpload` one time.
- [x] `TestUploadAndReset`, `TestUploadWithFieldset` and `TestRefusedUpload` pass in Chrome. They fail before the change.
- [x] Core answers each start: `TestEachUploadStartGetsAnAnswer`, `TestRateLimitAnswersUploadStart`, `TestUploadStartWithTooManyNames` and `TestUploadStartInAnAppWithoutUploads`. They fail before the change.
- [x] `TestEmptyFileIsRefusedAlone` passes for the four modes, on both transports. It fails before the change.

Phase E

- [x] All suites of core, client, lvt and docs pass, with the browser tests. This includes `lvtpb` and `e2e/inspect`.
- [x] The upgrade check: the released docs apps, the released tests of lvt and the released tests of `lvtpb` run with the core and the client of M5a. Only the versions change. Each difference is planned or has a repair (see Learned).

## Constraints

- Nothing is released before the owner says so. The branches are in the public repos as a backup, without a pull request. The owner asked for this on 2026-12-25. So the faults that this plan names are public before their release.
- The client must not come out before this core. A core of today does not answer some refused starts. The client can then send the refused file in place of the next one, if both files have the same name. The client of today sends the right file there.
- One app of the owner loads the newest client with an old version of lvt. It must have a fixed client version before the client is released. The audit did not look at this again.

## Risk to act on

- **Medium: a page script cancels a click for a different reason, and the action then does not run.** Act: the first line of the changelog names the rule. The tool gets it with the rules `g` in M5e.

## Learned

- The upgrade check needs a layer with the old methods of core (`Parse`, `ParseFiles`, `Funcs`, `Clone`, `ExecuteUpdates`). A build overlay adds them for the check only, so the released tests stay as they are.
- An app that updates core also needs the new `lvt/components`. The toast of `components` v0.10.0 counts on two runs of the template for each update. Core now runs it one time, so an old toast can show again. In the to-do app of the docs, it covered the Cancel button. The changelog of core says it.
- A page with 10,000 rows needs 582 MiB in Chrome, and 512 MiB with the released versions. M4b replaces this code of the client, so its speed check measures the memory again.
- Two released tests read `window.__lvtTargetedHits`, which is gone. The event `lvt:updated` now names the rules of each update.
- jsdom does not hide a member of a form behind a field with the same name, and a browser does. So some tests of such names could not fail. In Chrome, a click in a form with a field named `parentElement` stopped the page for good. Tests of these names now run in Chrome.
- With 100 selected files, a changed row takes up to 1 ms more. The client looks at each selected file before the update.
