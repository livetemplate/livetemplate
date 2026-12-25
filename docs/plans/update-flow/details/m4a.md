# Plan: M4a, one reader for a message, the right key for a row, and a way back after a failure

M4a changes how the browser reads a message, up to the new tree of the client. M4b changes how the browser changes the page. The owner's short page for both is [m4.md](../m4.md). The brief of M4b is [m4b.md](m4b.md).

A line is one row of the [contract](m0b.md#contract). A push is an update that no action of this browser caused.

## State

Done: the audit of the brief, with trials in copies of core and the client, and a second agent that tried to refute the results (2026-12-24). The owner agreed to decisions 1, 2, 5, 6, 8, 12 and 18 on 2026-12-24. Phase A is done (2026-12-24), and Phases B, C, D, E and F (2026-12-25), but for one box of Phase F: core uses a little more memory than M3b, and `Parse` takes more time. The owner decides if this is good enough. Next: M4b. To land M4a waits for the owner.

| Phase | What | Repos | Lines | Status |
|---|---|---|---|---|
| A | Delete what nothing uses | client, core, lvt, docs | 0 | ☑ |
| B | One list of key attributes, and rule `x8` goes | core, client, lvt, docs | 0 | ☑ |
| C | Decode: one function reads each message | client, core | 2 | ☑ |
| D | Merge gives a new tree, and a failed update asks for the full tree | client, core | 4 | ☑ |
| E | The attributes of `<html>` and `<body>` | core, client, docs | 0 | ☑ |
| F | All suites, the speed, the docs | all | 0 | ☑ but for the speed box |

At the end 40 of 52 lines are green. Work is on local branches `m4a`, which start from `m3b`.

## Decisions

**Scope**

1. M4 becomes two steps. M4a has the messages, the keys and the recovery. M4b has Render, the rule for what the user owns, the pairing of elements without a key, and the deletion of the row path.
   - alternative: one plan for all of M4 | because: the audit found 26 decisions and 10 commits in the client, which is more than one review can hold. M4a needs none of M4b
2. The new wire form of a list with fixed slots does not come.
   - alternative: build it, as M3b planned | because: the trial repairs no bug, removes 33 lines of core and none of the client, and rule `x2` stays

**What goes (Phase A)**

3. These parts of the client go: the second list interpreter, the reads of `else`, `sm`, `<root>` and arrays, `data-lvt-force-update`, `lvt-mounted`, `lvt-updated`, `lvt-destroyed`, `lvt-fx:*:on:*`, the hydration of a shadow root, `lvt-scroll-away`, `lvt-form:emit-submitter`, `lvt-no-intercept` and `utils/testing.ts`. The names `lvt-form:no-intercept` and `lvt-nav:no-intercept` stay.
   - alternative: keep them deprecated | because: no app template uses one of them, and the owner decided before that names go without a phase of deprecation
   - The list of attributes that core puts in the page keeps the names with `lvt-fx:` whole. Otherwise, core cuts `:on:click`, and the client writes no warning for a name that went
4. `lvt-debounce` stays until M5.
   - alternative: delete it here | because: it is the only setting for the wait of `Change()`, and the docs have a recipe with it
5. These public names of the npm package go: `loadAndApplyUpdate`, `compareHTML`, `applyUpdate`, `applyUpdateToHTML`, `reset`, `getStaticStructure`. These stay: `getTreeState`, `send`, `isReady`, `ws`, `connect`, `disconnect`, `updateDOM` and the names for page handlers.
   - alternative: keep all until version 1.0 | because: a search in all apps on this computer found no user

**Keys (Phase B)**

6. The key of a row comes from `data-key`, and else from `id`. The name must be exact, the value must have an action in it, and the attribute must be on the first tag of the row. Core and the client have the same list, and a test compares them. `data-lvt-key` goes too. A template with another key attribute moves to `data-key`, and names that only end with one of the old names count as other.
   - In the client, `id` is a key only for the rows of a list. Render knows the rows, so it remembers their ids. An element outside a list pairs as today. Otherwise, an element whose `id` changes is made again, and the text in it goes away. A trial of this rule passes all tests of the client but one, which is about `data-lvt-key`
   - The build found two more parts of this rule. A row by `id` and a row by `data-key` with the same value have different keys, because two lists of one page can show the same items. An `<option>` has the key of its row in its own key, so it does not move to the select of another row
   - A row whose `id` changes while the user types in it is made again, and the text goes. Before, the browser paired such a row by its position. The docs say to use a `data-key` that does not change
   - alternative: only `data-key` | because: one list in the docs has only an `id`
   - alternative: the client accepts all eight names of core | because: a button with `data-id` in a row would become a row key, and an attribute that is not unique can win over `data-key`
7. Core makes the key of a row one time, in Build. Diff and Retain read it from the list.
   - alternative: leave it | because: it removes 77 lines, and decision 6 changes the same code
8. Rule `x8` goes, with `holdsHTML`. The one function for all static HTML does not come.
   - alternative: one function, as the brief says | because: today there are four small functions with 37 lines, and two answer other questions
   - because: five new inner rows cost 958 bytes and not 82,821, and today's client shows the right page

**Decode (Phase C)**

9. `state/decode.ts` turns the text of a message into one of these: a page, an error, an upload message, a pong. The WebSocket, an HTTP answer, an upload answer and the first state all use it. Then one function acts on the result, and it also gets the submission and the address of an HTTP answer.
   - alternative: only move the checks of the WebSocket | because: the WebSocket and HTTP have different checks for the same messages today
10. The reply to a cancelled upload gets a `type`, and is no page. The client accepts the form without a `type` too.
    - alternative: none considered | because: today it fires `lvt:updated`
11. Each message with a full tree has `"wire": 4`. The client sends its number as `data.wire` of `__ping__`, and the server writes one warning for each connection with another number or none. The client writes one warning to the console. A person raises the number by hand when a message changes.
    - alternative: compare the versions of core and the client | because: most releases do not change the messages, so the warning would be wrong most of the time
12. The Go file that makes the types of the client moves to M5, where the messages of the way back get their form.
    - alternative: make it here | because: the audit found no wrong type except the list of key attributes, and a test holds that list equal

**Merge (Phase D)**

13. Merge returns a new tree, and shares each node that did not change. It changes neither the message nor the old tree, and the state that `TreeRenderer` has beside the tree follows the same rule. The row path and the fallbacks get the new tree as an argument, because they read the stored tree today. `state/merge.ts` returns the new tree, whether it changed, and for each changed list the old list and the old place of each row. The client stores the new tree when the page changed, when nothing had to change, and when rule `z2` puts the change off. It does not store it after an error.
    - The old places have no user in M4a. Render in M4b needs them, and `merge.ts` is then written one time. A trial of M4b ran the row path of today on this form, and all saved updates passed
    - alternative: a copy of the full tree before each update | because: that costs more on a page with 10,000 rows
    - because: a trial of the audit shares 9,999 of 10,000 rows. It still changes the message. It also accepts an unknown change, list changes for a slot without a list, and an insert after an unknown key, all without an error. So decisions 13 and 14 need more than the trial
14. An unknown change, or a change to a list that the client does not have, is an error of Merge.
    - alternative: a warning in the log, as today | because: the page would then stay wrong without a sign
15. After an error in Merge, Render or Patch, the client asks for the full tree one time. Over the WebSocket it sends `__full__`. The server forgets its copies of this page, also the one for HTTP, and answers with the state that it has. This does not clear the errors of the form. Over HTTP the client makes a GET for JSON, which runs Mount as a reload does. `updateDOM` returns `ok` beside the rules that it returns since M2, so tinkerdown can ask through its own connection.
    - An answer without the full HTML counts as a failure, because an older core ignores `__full__` and sends a normal update
    - alternative: connect again | because: a new connection runs Mount and loses the fields of the state that no store has
16. Until the full tree arrives, the client applies no other tree, because the server's copy is already ahead. Today the next update can skip the part that failed, and that part then stays old with no error. It keeps the `meta` of the failed update and of each message in between. After the full tree it uses them in their sequence, so a waiting form opens with its own result. An answer over HTTP on a page with a WebSocket comes from another copy on the server, so the client applies its tree one more time after the full tree.
    - alternative: use each `meta` at once | because: the form would open on a page that does not show the change
17. When the full tree fails too, the client fires `lvt:error` with the code `update_failed` on the wrapper, and opens the waiting forms with the result that the server gave. Until the next action of the user, it applies no update and does not ask again, because its tree is too old for a change. A refusal by the rate limit is no failure: the client asks again after one second.
    - alternative: load the page again | because: a page with a fault in its template would load again without end

20. The client parses the HTML of an update in a document that is not shown. HTML with a `<noscript>` stays in the shown document, because it parses differently there.
    - alternative: wait for M4b | because: one line takes a change beside 10,000 rows from 25 s to 0.5 s. When a script has read the form of each row, Chrome parses slowly in the shown document

**The page around the wrapper (Phase E)**

18. A changed attribute of `<html>` or `<body>` goes in the message field `tags`, for example `"tags":{"html":{"lang":"de"}}`. `null` removes the attribute. A message with a full tree has all attributes of a tag that has an action. The wrapper of the first page has them too, in `data-lvt-tags`. So the client knows the old value of the server, and removes only the classes that came from it. It does not read them from the page at its start, because a script in the `<head>` can change the tags before.
    - alternative: `New` refuses an action in these tags | because: the layout of lvt and three templates of other apps have one, and handcar has its theme on an extra element because of this gap
19. After a link to another page of the app, both tags get the attributes of the new page. The client saves the attributes when it starts, and treats these as the server's. What a script adds later stays. This is a bug of today, and Phase C repairs it also without decision 18.
    - alternative: replace all attributes | because: a theme that a script set would go away

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| client | `state/tree-renderer.ts`, `state/statics-table.ts`, `state/decode.ts` (new), `state/merge.ts` (new), `oracle-server.js` | 3, 9, 13, 14 |
| client | `livetemplate-client.ts`, `event-spec.ts`, `types.ts` | 3, 5, 9 to 11, 15 to 20 |
| client | `dom/directives.ts`, `dom/event-delegation.ts`, `dom/scroll-away.ts`, `dom/builtin-handlers.ts`, `dom/focus-manager.ts`, `dom/client-owned-state.ts`, `dom/link-interceptor.ts`, `state/change-auto-wirer.ts`, `attribute-census.ts`, `utils/testing.ts`, `utils/legacy-attr.ts` | 3 |
| client | `state/range-dom-applier.ts` | 3, 6, 13 |
| client | `utils/node-key.ts`, `utils/repeated-keys.ts`, `utils/control-key.ts`, `dom/duplicate-keys.ts`, `state/frame-morph.ts` | 6 |
| client | `state/update-record.ts`, `CHANGELOG.md` | 9, 13, 15 |
| core | `internal/keys/generator.go`, `internal/parse/keys.go`, `internal/parse/list.go`, `internal/build/types.go`, `internal/diff/helpers_keys.go`, `small.go`, `transition.go` | 6, 7 |
| core | `internal/diff/list.go`, `payload.go`, `rules.go`, `recorder.go` | 8 |
| core | `mount.go`, `action.go`, `page.go`, `internal/upload/protocol.go` | 10, 11, 15 |
| core | `internal/parse/region.go`, `program.go`, `recorder.go` | 18 |
| core | `internal/send/encode.go`, `response.go`, `apply.go`, `sizes.go` | 11, 18 |
| core | `inspect/stages.json`, `inspect/lines.go`, `inspect/lines_test.go`, `inspect/browser.go`, `inspect_record.go`, `inspect_verdict.go`, `inspect_check.go`, `inspect/page.htm` | 1, 3, 6, 8, 9, 13, 18 |
| core | `internal/parse/brackets_test.go`, `attribute_census.go`, `inspect_verdict_test.go` | 3 |
| core | `internal/fuzz/` | 3, 6, 7 |
| core | `docs/design/update-flow-details.md`, `docs/specifications/tree-update-specification.md`, `docs/references/client-attributes.md`, `docs/references/progressive-complexity-reference.md`, `CHANGELOG.md` | all |
| lvt | `e2e/attribute_registry_test.go`, `lvtpb/templates/layout.tmpl` and the other template that the warning of decision 6 names | 3, 6 |
| docs | `content/reference/client-attributes.md`, `content/guides/progressive-complexity.md`, the pages about `data-key`, one example for decision 18 | 3, 6, 15, 18 |

In M1b, tinkerdown moves 25 lists to `data-key`, removes the names of decision 3 from `vocabulary.go`, and asks for a full tree when `updateDOM` fails. handcar moves 4 lists, and other apps 5. `docs` moves 1 list and lvt 2 in Phase B.

## Assumptions to verify before building

- `__full__` has no trial yet, and it is the largest part without one. Build it one time over the WebSocket and one time over HTTP before the other code of Phase D. Show that the server forgets both copies, that the state and the errors of the form stay, and what a push does that comes between.
- The four patches of the audit for Phase A apply on the client head of M3b. The core patches for decisions 7, 8 and 18 do not, because the changes of a row have a new type. Write them again.
- What each rule of list `o` must show. Only an update with a number has a record today, so errors, pongs and upload messages have none.
- What a row does after rule `x8` goes, if its change has no value.
- A page script that replaces `client.send` still sees each action after Phase C.
- A JSON GET gives the full tree for a page that has a query in its address, and its Mount has no effect that a reload does not have.
- No app of the owner reads a reply to a cancelled upload.
- The random test makes lists inside rows that go in full. Today it never does, so extend it before decision 8.

## Phases

Each phase starts with its audit, and changes this plan before the code.

### Phase A: delete

`inspect/lines.go` also gets the milestones M4a (6 lines) and M4b (5 lines) in place of M4.

**Acceptance**

- [x] `/simplify` on the diff. Render lost its slot paths and one function. Two reviewers read the diff, and their findings are repaired.
- [x] A test of the client has the list of names in decisions 3 and 5. It finds none of them in the source, the exports and the attribute census. `tests/public-api-surface.test.ts` has the names that stay.
- [x] `git grep` for the attributes of decision 3 finds only changelogs, plans, proposals and archives, in core, client, lvt and docs. Two places name them on purpose: the tests that look for them, and the table "Removed attributes" of the docs.
- [x] The full suite of the client passes with core's saved updates (1,630 tests). The eight tests `Test*_TSOracle` in core run, and none is skipped.
- [x] The minified bundle is smaller than 140,000 bytes. It had 150,507 before this phase, and has 137,366 after it.

**Learn**

- The audit patches deleted tests of behavior that stays: `lvt-form:no-intercept`, the attributes of an element that comes beside the rows, and focus that a script moves during an update. New tests check these, and each fails when its code is broken.
- The eight tests with the client skip without a word when only the browser bundle was built. They need `npm run build`, and `LIVETEMPLATE_ORACLE_REQUIRED=1` makes a skip an error.

### Phase B: keys

**Acceptance**

- [x] `/simplify` on the diff. Four reviewers read the diff, and their confirmed findings are repaired. The key stays in two places: the list that Build makes and the list that Retain stores.
- [x] A test in core and a test in the client read the same saved list of key attributes. Each fails when one side changes.
- [x] In a browser: the user types in row one of a list with `id` as its key, and a new row comes on top. The text stays in its row. `TestRowIDsInChrome` has six lists of this kind, and all six fail with the client of Phase A.
- [x] In a browser: an `<input>` outside a list has the focus and text, and its `id` changes. The element and the text stay.
- [x] `TestKeyAttributes` (new): a row that starts with text, with a comment or with `{{if}}`, a fixed `id`, and `data-testid` before `data-key`. One changed text in 1,000 rows costs less than 200 bytes.
- [x] `git grep -n 'keyPosition\|rowKey' internal/diff` finds nothing: Diff reads the key from the list.
- [x] `TestApplyRandom` and `TestFuzzUpdateParity` first make lists inside rows that go in full. They pass with `-rapid.checks=5000` and the seeds 11 and 22, before and after rule `x8` goes.
- [x] `git grep -wE '"x8"|holdsHTML'` finds nothing in the Go code and in `stages.json`.
- [x] `TestOldKeyAttribute` (new): `New` gives no error for a template with an old key attribute, with a name such as `data-user-id`, or with a key without double quotes. The log has one warning with the file and the line.
- [x] The Chrome suites of docs and lvt pass. Do not wait for Phase F, because a key changes how a page is compared.

**Learn**

- A client that remembers the ids of the rows must do this only when it applies the tree. When an update waits for a hidden tab or for the user, the page still has the old rows.
- One list can have its key attribute in different places, when the row starts with an `{{if}}`. So the client looks for it in each row, and core looks for it in each shape of the row.
- A planted fault names a line of the source. When that line changes, the test plants nothing and fails. The commit hook does not run this test, so run `e2e/inspect` also after a change that keeps all messages.

### Phase C: Decode

Core accepts the rules of Decode and Merge from the browser first. Otherwise `inspect/browser.go` drops the full answer of the browser.

**Acceptance**

- [x] `/simplify` on the diff. Two reviewers read the diff, and their confirmed findings are repaired.
- [x] One table of messages runs over the WebSocket and over HTTP, and gives the same events: an error, a refusal, a cancelled upload, a pong, a page. The start of an upload gives the same value to the upload code (`tests/decode.test.ts`).
- [x] A cancelled upload fires no `lvt:updated` (`tests/decode.test.ts`).
- [x] `TestWireNumber` (new): a client with another number, or with none, gives one warning in the server log. A client with the right number gives none. A test of the client does the same for the console.
- [x] In a browser: a hidden tab connects again, and then an update keeps the focus and the selection in a text field, and a list with infinite scroll loads more. `TestHiddenTabConnectsAgain` fails with the client of Phase B.
- [x] In a browser: after a link to a page with another `lang` and `class`, both tags have the new values. A theme that a script set after the start stays. `TestLinkChangesPageTags` fails with the client of Phase B.
- [x] The lines `value` and `rules o` of Decode are green.

**Learn**

- Only a message with a page has a record. So the visualiser shows one rule of list `o`, and `tests/decode.test.ts` checks the others.
- A new field in a message changes the recording, the answers and the saved updates of the tool. Record them again in the same commit.
- The redirect stays in the code that sends an action over HTTP, because it is an answer without a message.
- `updateDocumentTitle: false` now also leaves the attributes of `<html>` and `<body>` to the page around the app.

### Phase D: Merge and the repair

**Acceptance**

- [x] `/simplify` on the diff.
- [x] After each saved update and each random update, the old tree and the message are unchanged, and an unchanged row is the same object in both trees.
- [x] An unknown change, and a change to a list that the client does not have, are errors of Merge. This includes list operations deeper in a part that Merge stores as sent: after Phase A they stay in the tree with no error.
- [x] A test flag of the client breaks Merge. The check of Merge fails, and no other check before it.
- [x] In a browser, over the WebSocket and over HTTP: Patch fails one time while a form waits, and a push arrives before the full tree. The page is right without a click of the user, the form opens, and `lvt:done` fires one time with the right `success`. Over the WebSocket, the state on the server keeps a field that has no `lvt:"persist"`, and the page keeps the errors of the fields. Text that the user typed in a different field stays.
- [x] In a browser: Patch fails one time on a row, and the next updates change only other rows. The missed row gets its new value. The test fails before the change.
- [x] With a core that does not know `__full__`, the page gets one `lvt:error`, and does not wait without end.
- [x] A template that always fails in the browser makes one request and one `lvt:error` for each action of the user, also when pushes arrive.
- [x] A page with a WebSocket posts a file over HTTP after a repair, and no second error comes.
- [x] `updateDOM` returns `ok: false` after an error and `ok: true` otherwise, and a caller that sends the full tree then gets a correct page.
- [x] The record of a failed update arrives at the tool, with the stage that failed.
- [x] Merge for 10,000 rows, median of 15 in Chrome, with the row path on: one changed, added or removed row takes less than 2 ms more than on `m3b`. A change of all rows takes less than a fifth of the time. The script of the measurement is in `e2e/inspect`.
- [x] In Chrome, a change beside 10,000 rows with a form in each row takes less than 1 s, median of 3. HTML with a `<noscript>` and with a custom element gives the same page as before.
- [x] The four lines of Merge are green.

**Learn**

- An answer over HTTP changes another copy on the server than the WebSocket has. The full tree of the WebSocket does not have this change, so the client keeps the answer and applies it again. A reviewer found this, not the tests of the plan.
- Merge marked a removed row as a hole, and it read all holes as rows with one key. So it was slow for each removed row: 2,000 of 10,000 rows took 11 to 14 s. A test now counts how often Merge reads a key.
- Merge in Chrome with 10,000 rows, for M3b and for M4a: one changed row 0.5 and 1.8 ms, one added row 1.0 and 2.6 ms, one removed row 0.5 and 1.8 ms, all rows 1,380 and 15 to 38 ms. The whole update of all rows takes 1.1 s and not 4.0 s, because the browser still reads and compares each row. M4b removes this work.
- The first removal in a new page takes 11 ms more than with M3b, for the whole update of 10,000 rows. Four runs in turns gave 56 and 55 ms for M3b, and 67 and 66 ms for M4a. Each later removal takes 10 and 11 ms. A profile shows no function of Merge in this difference. M4b replaces the code that changes the page, so M4b measures this again.
- The parts of an upload are actions of the client, and not acts of the user. They opened the way for a new request each time, so a page that always fails sent one request for each part.
- A check in core can end after the browser is right again. It then named an older fault for a later update. The page now has a new place for the fault after each full tree.
- Core compares the tree of the browser only if it is not much larger than its own, because a small message can stand for a large tree.

### Phase E: the attributes of the page

**Acceptance**

- [x] `/simplify` on the diff.
- [x] In a browser, an action changes `lang` of `<html>` and `data-theme` of `<body>`, removes one class of the server, and removes one attribute. A class that a script set stays.
- [x] A page without an action in these tags has no `tags` in its messages.
- [x] `TestEscapeParityLiveTags` has these attributes: a value with a quote and an entity arrives as on the first page.
- [x] A planted fault in `tags` turns the check of Encode red.

**Learn**

- A script in the `<head>` runs before the client. The client took a class of this script for a class of the server, and the first update removed it. So the server now writes on the wrapper what it gave.
- One action can hold more than one tag, for example `{{template "head" .}}` with `<html>`, `<title>` and `<body>` in it. A mark thus has a list of tags, and the live title works in these templates too.
- A record of a page needs the tags of each message. Otherwise the check of Encode compares two pages with one of them missing.

### Phase F: end

**Acceptance**

- [x] All suites of core, client, lvt, lvtpb and docs pass on the final code, with the tool's own Chrome suite. In core only `TestRunningCopy` does not run, because it needs the running copy. In lvt and docs, the tests that need Fly.io, a real deployment, an app that you start by hand or an outside AI service do not run.
- [ ] The benchmarks of core against M3b, six runs in turns: bytes and allocations do not grow. The time grows by less than 5%, or the difference is not significant.
  Not met as written. The owner decides if this is good enough. The mean time is the same, and Diff takes 9 to 47% less time in most tests, and 2% more in one.
  - A list has one slice with its keys now. So Build uses 16 bytes more for each row, and an update of a list uses 1 to 3% more bytes.
  - The limit for a message costs 1 allocation of about 22 bytes for each message.
  - `Parse` takes about 20 µs (13 to 23%) and 13 KiB more for each template, because it looks for `<html>`, `<title>` and `<body>`. This happens one time, when the app starts.
  - `GetByGroupExcept` takes 6% more time (64 ns) in 20 runs. Its code did not change.
- [x] A scan of all app templates on this computer gives the list of rows whose key changes, and the count agrees with the owner's page. The scan found 37 lists: 25 in tinkerdown, 4 in handcar, 2 in lvt, 1 in docs and 5 in other apps. It could not read 3 pages of tinkerdown.
- [x] No "Not true today" line of the design document is left under Decode and Merge. Under Build, only the two forms of a list stay ([decision 2](#decisions)), and the text says that they stay. Under Diff, only the line about the three functions stays ([known gaps](#known-gaps)).
- [x] A fresh reader of the changed docs pages answers three questions correctly: which attribute is the key of a row, what the page does after a failed update, and what `<html>` can change.

**Learn**

- In the tests that send without a pause, more connections close as too slow: 120 and not 25 in `ConcurrentSend`. The cause is that `Send` is about 25% faster since the repair for uploads, so a queue of the same size is full sooner. A trial with the old `select` gave the old numbers. Fewer messages were lost than before.
- The browser suite of `lvtpb` builds the `lvt` program in a second step. That step used the released core, and the pages used the released client. A run for a milestone must give both to each build.
- `go test` without `-v` prints no skipped test. A run with `-v` found two: one browser test of docs needs a second setting, and one test of lvt always skipped, because it never made the Go code of the queries. Both run now.
- A program from a worktree has the commit of the main checkout in it, because Go looks for a `.git` folder. In a copy outside of the repository it has none.
- A new reader answered the three questions, but had to guess what happens to text in a field after a failed update. The page now has a section for this.

## Constraints

- `updateDOM(element, tree, meta)` keeps its arguments, because tinkerdown calls it. It must accept a tree with the table `S`.
- handcar's editor cancels updates with `lvt-guard` and `lvt:before-update`. Both keep their behavior in M4a.
- Core's Chrome suite in `e2e/inspect` is a module of its own, and the commit hook does not run it. Run it after each phase that changes a message.
- A test that builds an app with `go build` takes the released core. Give it the local core with `GOFLAGS=-overlay`.
- Nothing is pushed or released.

## Known gaps

- Three functions of Diff answer the question if the browser needs the static HTML again, one for each form of a value. The design wants one function. The owner agreed on 2026-12-24 that they stay, because no bug comes from this. An own type for the record and for the patch has no milestone.
- Text in a field can still go away when an update replaces its element. M4b owns this.
- The number arrives with the first ping, after 20 seconds. The server does not see the version of a client that leaves before, that has no ping, or that uses HTTP. The console of the browser shows the warning at once.
- A theme that a script in `<head>` sets before the client starts can go away after a link, because the client takes it for the server's. This is only for a page whose `<html>` and `<body>` have no action. The others name the attributes of the server in `data-lvt-tags`.
- Two lists with `data-key` and the same values can lose an input when one of them appears before the other. This is an older fault, and the pairing of M4b must repair it. Its proof is a list of links that appears before a list of cards with inputs.
- After `class="a{{if .B}} b"{{else}}"{{end}}`, core finds no key attribute, because the quote closes in a block. `New` writes the warning.
- A row without an end tag goes in the wrong place when text follows the list. M4b owns this, because Render changes there.

## Contract

The message that asks for the full tree, from the browser: `{"action":"__full__"}`. No method of the controller can have this name, and `Publish` and HTTP refuse it. The answer has the full tree and `"meta":{"success":true,"action":"__full__"}`. Its number of the message format is in `"wire"`.

The key attributes, best first: `data-key`, `id`.

## Risks to act on

- **High: a wrong copy in Merge.** A shared node that a later update changes in place would change the old tree too. Act: the test build freezes each stored tree with `Object.freeze`, so such a write throws.
- **High: the repair hides the result of an action, or applies a change to an old tree.** Act: decision 16, and the test in Phase D with a waiting form and a push in between.
- **Medium: a list loses its key in an app template.** Act: the warning of Phase B names the file and the line, and Phase F scans all app templates on this computer.
