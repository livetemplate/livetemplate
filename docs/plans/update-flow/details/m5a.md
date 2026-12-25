# Plan: M5a, repairs that need no design

M5a repairs faults of the released versions. Each repair is small and does not wait for a different step. The owner's short page is [m5.md](../m5.md).

## State

Done: the audit, and a second agent that tried to refute it (2026-12-25). The owner answered the questions (2026-12-25). Next: Phase A.

| Phase | What | Repos | Status |
|---|---|---|---|
| A | A cancelled click, `data-confirm`, and links with a key | client | ☐ |
| B | The cache of the JSON answer, the files of a field, and the address of a direct upload | core | ☐ |
| C | The login limit, the hover lines, and small faults of the generator | lvt | ☐ |
| D | All suites and the docs | all | ☐ |

The tests of the audit are in the owner's cache folder `livetemplate-m5`, outside the repo.

## Decisions

The owner's rule of 2026-12-25: a decision must be good for every customer of LiveTemplate and for later uses. What the owner's own apps do today only shows what a change can break.

1. The work is on the branches `m5`. They start from `m4b` in core and client, and from `m4a` in lvt and docs. The repairs come out with all of M5, and not in an early release. Owner, 2026-12-25.
   - If M4b Phase A is not complete, Phase C (lvt) goes first, because M4b changes `mount.go` and `dom/event-delegation.ts` now
   - alternative: branches from the released `main`, for an early release | because: the owner did not want one
2. If a script of the page cancelled a `click` or a `submit`, the client sends nothing. The rule reads `event.defaultPrevented`. It does not apply to keys, drags or other events.
   - because: `preventDefault` is the standard way for a page to stop a click, so each developer expects it
   - alternative: only `submit` | because: a button can be outside a form, and a trial with `submit` only still sent the delete
   - alternative: all events | because: `preventDefault` is usual for keys and drags
3. The client's own link code can cancel the click before the action code sees it. This cancel does not count: a link with `lvt-on:click` sends its action as today.
   - because: a trial showed that such links stop to work, if the listeners are connected again
4. `data-confirm="text"` asks with `window.confirm` for a click and for a submit, and not for other events. For a submit, the client reads it from the button that the user clicked, and else from the form. The text is not a part of the data.
   - The question comes at the click, before a delay. It also comes before the client is connected, and No then stops the browser too
   - Without JavaScript there is no question. The docs say it
   - alternative: no new attribute, because `onclick="return confirm()"` works after decision 2 | because: a page with a strict content security policy cannot use `onclick`
5. The link code leaves a click to the browser if Ctrl, Cmd, Shift or Alt is down, if the button is not the first one, or if a script already cancelled the click.
   - alternative: none considered
6. The JSON answer of a page has `Vary: Accept` and `Cache-Control: no-store`.
   - because: the client requests the address of the page as JSON, and Back then shows this answer from the cache
7. The entries of a field end after the reply to an action, if the action read them with `GetCompletedUploads`, succeeded, and the client then emptied the form. The method `Upload<Field>Complete` needs only the first two. This reply still shows the entries.
   - If the form has `lvt-form:preserve`, its inputs and its files stay. So a form with a preview step, or with more than one step, can read the files more than one time
   - The audit of Phase B decides how the server learns that the form was emptied
   - If the action fails, they stay for the next try. If the user then selects a new file, it replaces the files that an action already read. Otherwise `MaxEntries: 1` refuses the new file
   - Core does not delete the file on the disk. A file in `Dir` belongs to the app, and a temporary file goes when the connection ends, as today
   - `Create` and `Update` in lvtpb delete the uploaded files also when the save failed, so the next try has no file. They delete them only after a success
   - alternative: the app calls a function | because: each generated page would need it, and a missing call gives the wrong file with no error
8. The login limit counts four actions: login, register, magic link and forgot password. There are two counts. For one account or email: 5 at once, and then one in 10 seconds. For one address: 50 at once, and then one each second. A page load does not count.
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

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| client | `dom/event-delegation.ts`, `dom/link-interceptor.ts`, `tests/event-delegation.test.ts`, `tests/navigation.test.ts`, `CHANGELOG.md` | 2 to 5 |
| core | `mount.go`, `context.go`, `internal/upload/registry.go`, `internal/upload/protocol.go`, `CHANGELOG.md`, `docs/references/uploads.md`, `docs/references/client-attributes.md` | 4, 6, 7, 11 |
| lvt | `lvtpb/records.go` and its test | 7 |
| lvt | `pkg/ratelimit/`, `internal/generator/auth.go`, `internal/kits/system/multi/templates/app/main.go.tmpl`, the auth templates | 8 |
| lvt | `components/tooltip/`, `components/rating/`, `components/tagsinput/` | 9 |
| lvt | `internal/kits/system/{simple,single}/components/layout.tmpl` (deleted), their `kit.yaml`, `commands/gen.go`, the four resource templates of the kits, `internal/generator/templates/resource/handler.go.tmpl`, `testdata/golden/` | 10 |
| lvt | `e2e/`: `TestBackShowsPage`, the answer No in three places, ten loads of the login page, the tooltip (all new) | 2, 6, 8, 9 |
| docs | `content/reference/client-attributes.md`, `content/reference/uploads.md`, `content/guides/progressive-complexity.md` (the sentence about `saveDraft` is wrong) | 4, 5, 7, 11 |

## Assumptions to verify before building

- What a page loses if it cancels a click and still needs the action. The changelog must show the repair for such a page.
- What occurs with the path of a file that an app stored in its state, after the entry ended (decision 7). The path must still work until the connection ends.
- The released versions have the faults 2 to 6 and the one of decision 11. The tests ran on the local branches, and the released code was only read. For fault 2, the test used the same calls and not a generated page.

## Acceptance criteria

Phase A

- [ ] `/simplify` on the diff.
- [ ] `event-delegation.test.ts`: a refused `onclick`, `onsubmit` and `data-confirm` send nothing, on a button in a form, on a button outside a form, and on an element with `lvt-on:click`. The same tests send the action after Yes. The refused cases fail before the change.
- [ ] A refused `data-confirm` before the client is connected stops the form post of the browser.
- [ ] A link with `lvt-on:click` sends its action, also after the listeners are connected again.
- [ ] `navigation.test.ts`: with Ctrl, Cmd, Shift or Alt, the client does not cancel the click and requests nothing. In Chrome, Ctrl with a click opens a new tab, and the page stays.

Phase B

- [ ] `/simplify` on the diff.
- [ ] `TestBackShowsPage` in Chrome, without a WebSocket: after Back, the type of the page is `text/html`.
- [ ] `TestFilesEndAfterAction`: with `MaxEntries: 1`, two records get two different files, and a third record without a file gets none. With `lvt-form:preserve`, a second action reads the same file. After a refused action, the file is still there, and a new file can replace it.
- [ ] In lvtpb, a record that PocketBase refused is saved with its file at the second try.
- [ ] `TestRfRefFromBrowser` of the audit passes: core refuses an address that it did not give, with and without a WebSocket. The example `upload-modes` still uploads in Chrome. Two servers with one store accept the address of the other one.

Phase C

- [ ] `/simplify` on the diff.
- [ ] In Chrome with a generated app: the answer No keeps the row on the detail page, in the edit dialog and in the table. The app uses the local core and serves the client of Phase A. The test makes sure that the page loaded this client.
- [ ] Ten loads of the login page show the page. 14 requests for a magic link to one mailbox at once send at most 5 mails, over the WebSocket and over HTTP. 30 different people behind one address can log in at the same moment.
- [ ] `git grep -nE 'lvt-on:(mouse|focus|blur)' -- components` finds nothing. In Chrome, the tooltip shows on hover and on focus, and no message goes to the server.
- [ ] `lvt gen resource posts title --with-authz` without `lvt gen authz` stops with a message that names this command.
- [ ] An app of each kit builds, and starts without the warning `Invalid lvt tag`.

Phase D

- [ ] All suites of core, client, lvt and docs pass, with the browser tests.

## Constraints

- Nothing is pushed or released before the owner says so. This plan names faults that the released versions still have, so it also stays local until the release of M5.
- One app of the owner loads the newest client with an old version of lvt. It must have a fixed client version before the client is released. The audit did not look at this again.

## Risk to act on

- **Medium: a page script cancels a click for a different reason, and the action then does not run.** Act: the first line of the changelog names the rule. The tool gets it with the rules `g` in M5e.
