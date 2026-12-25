# Plan: M4b, one way to change the page, and one rule for what the user owns

M4b changes how the browser turns its tree into the page. M4a changes how the browser reads a message, up to that tree. The owner's short page is [m4b.md](../m4b.md). The plan of M4a is [m4a.md](m4a.md).

A push is an update that no action of this browser caused. The row path is the code of today that changes only the rows of a list, beside the usual comparison of the page. An edit is a change that the user made in a field. A save is an action whose message has the value of the field.

## State

Done: the audit, with trials in copies of core and the client, a second agent that tried to refute the results, and a review of the rule for edits (2026-12-25). The owner answered the seven questions and approved the plan on 2026-12-25. Phases A and C are done (2026-12-25). Next: Phase B.

| Phase | What | Repos | Lines | Waits for | Status |
|---|---|---|---|---|---|
| A | A number for each action, and form values as text | core, client | 0 | client: nothing. core: M4a Phase E | ☑ |
| B | The rule for what the user owns | client, core | 0 | A, M4a Phase D | ☐ |
| C | Scan only the added elements | client | 0 | nothing | ☑ |
| D | Our own comparison of the page, with the pairing | client | 0 | M4a, C | ☐ |
| E | Render skips equal rows, and the row path goes | client, core | 0 | B, D | ☐ |
| F | The checks of Render and Patch, and their rules | core, client | 5 | E | ☐ |
| G | `updateDOM` becomes four stages | client | 0 | F | ☐ |
| H | All suites, the speed, the docs | all | 0 | G | ☐ |

At the end 45 of 52 lines are green. Work is on local branches `m4b`, which start from `m4a`. After each phase of M4a, `m4a` goes into `m4b`.

The trial patches are in the owner's cache folder `livetemplate-m4b`, outside the repo. Use them as a source, not as commits.

## Decisions

**Scope**

1. Phases A, B and C run beside M4a, but the core part of A starts after Phase E of M4a. Both add an argument to `send.Encode`. The files `state/render.ts` and `state/patch.ts`, with their tests, can also start then. Only their use in `updateDOM` waits for M4a.
   - alternative: start after M4a | because: trial merges of these parts with M4a had zero or one conflict. The number had conflicts in five core files, only with Phase E of M4a. Render had nine, with 609 lines, and all came from Phase D of M4a
2. The changes in tinkerdown, handcar and the other apps are not in M4b. They come in [M1b](m1b.md), when each app moves to the new version.
   - alternative: handcar in M4b, as the brief says | because: handcar uses a client that is many versions old, and one jump is less work than two

**The number of an action (Phase A)**

3. The client sends a number `n` with each action over the WebSocket. Each update that this action causes repeats it as `answers`, beside `tree`: the reply, an Async result, and `Session.TriggerAction` to the calling tab while the action runs. A goroutine that keeps the session and calls it later causes a push. An event of `Stream` is a push too, and so is what a triggered action triggers.
   - alternative: in `meta` for replies | because: an update with `meta` opens and empties a waiting form, so an Async result cannot have it
4. Core reads `n` before the rate limit, so a refusal has it too. Each action of the app has a number, and also `__navigate__` and `upload_complete`. `__ping__`, `__full__`, `__inspect__`, `upload_start`, `upload_chunk` and `cancel_upload` have none.
   - because: a refused ping has the form of a refused action. Without the number, it would count as the answer to the oldest action
5. The messages over HTTP have no number, because `fetch` pairs each request with its answer. The client counts these requests too. An answer that arrives after the answer to a later request does not replace the text of a field that the later request sent.
6. If the socket closes, its open actions count as lost. An action over the socket also counts as lost when the reply to a later action over the same socket arrives. Core gives no reply to a message that it cannot read.
7. The values of a form go to the server as text. `GetInt`, `GetFloat`, `Bind` and the `min` and `max` of `ValidateForm` remove spaces first. They read `1e3` as 1000, because a number field permits it. Whole numbers are read from the text, so they are exact above 2^53. `ValidateForm` refuses a text that is no number in a field with `min` or `max`. A bool reads only the words that `GetBool` reads today, so `10` is not true any more.
   - alternative: keep the guess of the client | because: today `10` arrives as a number, so core must guess the text again, and `GetString` gives an empty text when the user types `true`
8. The text goes as typed, with its spaces. `required` in core refuses a value that has only spaces. For this, `BindAndValidate` validates a copy in which such a text is empty. **Owner, question 5.**
   - because: the validator does not permit a new meaning for `required`
   - All other rules check the text as typed. Otherwise 5,000 spaces pass `max=50`
   - The validator reports only the first rule that fails, so `min=2,required` hides `required`. `BindAndValidate` reads the `validate` tag of the field for this case
   - alternative: the client removes spaces at both ends, as today for numbers | because: a form without JavaScript sends them, and an app cannot get them back
9. The values of `data-*` attributes and of buttons keep the guess in M4b.
   - alternative: all values as text | because: they come from the app and not from the user, and the docs and handcar read many numbers from them

**What the user owns (Phase B)**

10. One rule replaces the special cases of `h2` and `h3`. It has [a table](#contract). It is for text fields, checkboxes, radio groups, selects, `<details>`, dialogs and popovers. A radio group is one value, and so is a select with more than one choice. **Owner, question 2.**
    - alternative: the special case for each type, as today | because: a radio group keeps the old choice after the user saved it, a refused checkbox stays ticked, `<details>` closes by itself, and an open popover shows old content
11. A push does not replace an edit that the user did not send. The answer to an action that the user started after the edit replaces it, for example a button that loads a template. **Owner, question 1.** It changes the decision of 2026-12-20.
    - alternative: replace it, as decided then | because: in random runs with 684 typed letters, the rule of 2026-12-20 lost 68. This one lost none in runs with 671. Today's client lost 135 in runs with 677, all in fields that the user left, because it protects only the field with the focus
    - The open state of `<details>`, dialogs and popovers never goes to the server, so it is not an edit. If the server changes it, the server wins
    - A checkbox with `lvt-on:click` shows the value of the server after its reply, also when this value did not change. Otherwise a refused tick stays
      - alternative: also a checkbox or a select with `lvt-on:change` | because: an app that does not write `checked` or `selected` would then lose each choice of the user
    - An edit counts as sent only if the message contains its value. In the trial, an Enter key with an action but no text counted as sent, and the next push removed the text
    - If the server refuses a save, or a save is lost, the edit counts as not sent again. Otherwise the next push removes a text that the server never stored
12. If the client skips a value of the server because of an edit, it keeps this value back. It writes the value after the successful reply to a save that has the current text of the field, if this reply has no newer value. If the user changed the field after that save, the value waits for the next save.
    - because: an action that does not store the field would leave the page different from the server
13. After a new connection, a text that the server did not accept stays. An accepted text stays if the server again has the value from before the first edit. Otherwise the value of the server wins. **Owner, question 3.**
    - alternative: the server always wins | because: a text that the app does not store goes away each time the connection stops for a moment. Today it stays
    - The client keeps the value from before the first edit until it writes a value that is different from the text of the user. With a save for each key, the value from before the last key would look like a new value of the server
14. The answer to `__full__` is not a new connection, and it answers no action. The client applies it first, as a push, while the held saves still count as open. Then the rule reads each reply that Repair holds, in its sequence, with its `answers`.
    - because: in the trial it counted all sent saves as answered, and a push then replaced the text of a save that was still open
15. `ctx.ResetField(names ...string)` makes a field show the value of the server again, also if this value did not change. A name is the `name` of a field or the `id` of an element. For `<details>`, a dialog or a popover, it sets the open state of the template. The update has the names as `reset`. **Owner, question 4.**
    - alternative: `ctx.SetField(name, value)` | because: the page then shows a value that the state does not have, and the next update does not repair it. The owner decides this in the question on the short page
    - alternative: no command | because: the owner wants one. A form that succeeded still resets its fields, and its dialog closes, without a command
    - In a reply, an edit that started after the action stays. In a push, the command removes each edit of the field, because the app asked for it. While the user composes a character, it waits (decision 16)
    - An update with `reset` goes out also if nothing else changed. A name that is not in the page does nothing, and the client writes a warning in the console
    - A form POST without JavaScript needs no names, because the browser gets a full new page
16. While the user composes a character, for example in Japanese, each write to this field waits.
17. If the client writes a value in the field with the focus, the caret, the selection and its direction stay with their words. The scroll position stays too.
18. The reset of a form after its reply leaves the edits that came after the submit: text, ticks and files.
    - because: today all three go away
19. Rule `z2` goes. It stops all changes of the page while a field with suggestions has the focus.
    - alternative: keep it until M5 | because: with the rule, a change does not touch this field. If the open list of suggestions closes in Chrome, keep the rule for this one field and not for the page
20. If the server changes an attribute that `lvt-el:setAttr` set, the value of the server wins.
    - because: today the server cannot change it again

**The scan (Phase C)**

21. The client looks for `lvt-*` attributes only in added elements and in elements that got a new `lvt-*` attribute. After a failed update it looks at the full page. Handlers with `onElement` still see each element at each update, so the client keeps a list of their elements.
    - alternative: scan the full page each time | because: after each update it reads the whole page. With 10,000 rows with a form, a look at the page took 190 ms and now takes 33 ms. A sort stays at 7 s in this phase, because Chrome moves such rows slowly. In a trial, the new comparison of Phase D repairs it
    - An element that a page script adds is connected at the next update that changes the page, as today. The first plan did not connect it, but five of the ten faults that the attack found came from this. An observer of the browser notes such an element, so no full scan is necessary

**The comparison and the pairing (Phase D)**

22. Our own code compares the page with the new HTML, in place of the library `morphdom`. The row path stays in this phase, and its `morphByKey` calls the new code. So `morphdom` goes in this phase.
    - alternative: keep `morphdom` | because: it reads each element, also in rows that did not change, and it pairs elements only by position or key. The trial has 560 lines for this, and the npm bundle gets 12 kB smaller
    - alternative: one phase together with E | because: the two together are 1,250 new and 2,180 old lines, which is hard to review. With only this part, 1,629 of 1,630 tests of the client pass
    - Rule `z8` goes too, because it is about `morphdom`
23. Render marks only the places of the template whose shape changed. Patch pairs elements without a key by these places. It comes in the same step as decision 22.
    - A mark is never in a tag. If a branch of the template ends in a tag, for example `{{if .A}}<a href="/x"{{else}}<a{{end}} class="c">`, the place has no mark. The trial had marks there, and broke the page. A search in 3,285 files of the apps found no such branch
    - because: without the pairing, a test that passes today fails: text that the user typed goes to a different list
    - alternative: a mark on every element | because: it lost 2,920 of 133,243 elements in a random test and this one lost none. Today's client loses 15,067
    - alternative: marks only when the number of elements differs | because: it lost 4,460
24. No mark is in the page, in `lvt:before-update` or in a record. If a listener reads `detail.to`, it gets all rows.
    - because: handcar's editor reads all rows, and a mark would look like a conflict to it
25. A new row takes the element of a removed row only if the list has keys from the content (`_k`).
    - alternative: also in lists with `data-key` | because: the text that the user typed in the removed row then shows in the new row
26. Patch looks for the row with the focus one time, and not for each row.
    - because: a sort of 10,000 rows took 4.1 s in the trial, and 0.2 s with this change

**Render and the row path (Phase E)**

27. Render is a function without side effects. It gets the old and the new tree, and gives the HTML. Two equal nodes are the same object, because Merge shares them.
28. Render does not write rows that did not change. One empty row with a number stands for each run of them.
    - alternative: one marker for each equal row | because: one changed row then takes 3.3 s with 10,000 rows
29. Patch skips an element that is equal to its new HTML (`isEqualNode`). It does not skip the elements that the rule of decision 10 owns, or an element that refused its last update.
    - because: in the trial, an element that kept old content because of the focus, a guard or a popover stayed old
    - alternative: a step of its own, before Phase D | because: alone it makes a change beside 3,000 rows slower than today, 107 ms and not 93 ms
30. A list whose rows have no end tag gets its last row in full, old and new.
    - because: the parser puts the text after the list into the last row. Today 86 of 360 such pages are wrong
31. If a page script moved rows, Patch finds them and puts them back in the sequence of the server, without a comparison of the full page.
    - because: an update after a drag took 59 ms with 1,000 rows, 21 ms today and 11 ms with this change
32. The row path goes: `state/range-dom-applier.ts`, `state/frame-morph.ts`, `state/row-space.ts` and `utils/repeated-keys.ts`. This comes after Phase B, because only the row path updates a list in an open popover today.
    - alternative: keep it for lists with a key | because: the client then has two ways to do the same work, and the new one is faster in all nine operations
33. The list of the server wins over rows that a page script added, except in an element that refuses the update with `lvt-guard` or that has `lvt-ignore` on its parent. **Owner, question 6.**
    - alternative: keep such rows | because: Patch must then find and protect them, and only handcar's editor adds rows. It already uses `lvt-guard`
34. A change that a page script made in a row stays until the server changes this row.
    - alternative: put it back at each update | because: a change beside many rows is fast only if nobody reads these rows. Today it already stays when a different row changes

**The tool (Phase F)**

35. List `y` stays, with a new question: which rows of this list does Render write? The audit of Phase E decides the names for `w2` and `z3` to `z7`. The number of lines stays 52. List `h` gets the rows of the table below.
    - alternative: delete the list | because: the contract then changes in four places, and decision 28 still needs a rule
36. While the tool records, Render also writes the full HTML without marks. Above the size of one answer, the record has no HTML.
    - alternative: record the short HTML | because: the tool would show an incorrect list, and the check could not compare it with `html/template`

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `context.go`, `reset_field_test.go` (new), `CHANGELOG.md` | 15 |
| core | `action.go`, `mount.go`, `session_impl.go`, `page.go`, `internal/send/message.go`, `internal/send/encode.go`, `internal/send/response.go`, `internal/session/registry.go`, `async.go` | 3 to 6 |
| core | `action.go`, `formvalidation.go` | 7, 8 |
| core | `inspect/stages.json`, `inspect/lines.go`, `inspect/browser.go`, `inspect/page.htm`, `inspect_check.go` | 10, 19, 32, 35, 36 |
| core | `wire_fixtures_test.go`, `testdata/wire/` (the field `inPlace`), `update_parity_test.go`, `inspect_record_test.go`, `internal/fuzz/invariants/ts_oracle.go`, `inspect/browser_test.go`, `inspect/log_test.go`, `inspect/exampleapp/answers_test.go`, `inspect/exampleapp/data/`, `e2e/inspect/wire_test.go` | 32, 35 |
| core | `docs/design/update-flow-details.md`, `docs/specifications/tree-update-specification.md`, `docs/references/client-attributes.md`, `CHANGELOG.md` | all |
| client | `dom/user-state.ts` (new), `dom/client-owned-state.ts`, `dom/focus-manager.ts`, `utils/select-choice.ts`, `state/form-lifecycle-manager.ts`, `state/change-auto-wirer.ts`, `state/repair.ts`, `dom/form-methods.ts` | 6, 10 to 18 |
| client | `livetemplate-client.ts`, `dom/event-delegation.ts`, `types.ts` | 3, 7, 9, 19, 21 |
| client | `dom/reactive-attributes.ts` | 20 |
| client | `attribute-registry.ts`, `state/change-auto-wirer.ts` | 21 |
| client | `state/render.ts` (new), `state/patch.ts` (new), `state/merge.ts`, `state/tree-renderer.ts`, `utils/repeated-keys.ts`, `package.json`, `README.md` and `scripts/release.sh` (`morphdom` goes) | 22 to 31, 33, 34 |
| client | `state/range-dom-applier.ts`, `state/frame-morph.ts`, `state/row-space.ts`, `utils/repeated-keys.ts`, `tests/range-dom-applier.test.ts` | 32 (deleted) |
| client | `state/update-record.ts`, `tests/update-record.test.ts`, `oracle-session.js` | 32, 35, 36 |
| lvt | the two handler templates with the guard of 500 ms, their golden files, `e2e/rendering_test.go`, `e2e/attribute_registry_test.go`, `e2e/escaped_key_test.go` | 21, 32 |
| docs | `content/reference/client-attributes.md` (table "What survives an update"), `examples/patterns/patterns_test.go`, the Large Table example | 10, 11, 21, 32 to 34 |
| docs | `content/reference/api.md`, `content/guides/standard-html-reactivity.md`, `content/recipes/formnovalidate.md` | 7 to 9, 15 |

## Assumptions to verify before building

- An open list of suggestions stays open in Chrome while other parts of the page change (decision 19).
- No trial had `ctx.ResetField` (decision 15). The audit of Phase B builds one first, and finds out if a queued update for a slow browser keeps the names.
- No trial had decisions 11, 12 and 13 in one build, and no random run had an action that refuses a save. The random test of Phase B must have both before the rule counts as correct.
- The trial of decision 11 had random runs only for text. For ticks and choices it has only the single cases in Chrome.
- The trials used the client from before M4a Phase B. That phase notes the ids of all rows at each update. If Render skips a row, its id must still be noted.
- `isEqualNode` sees an attribute that `lvt-el:setAttr` or `lvt-ignore-attrs` changed. Find out what the skip does then.
- No app of the owner needs a number from a form value. tinkerdown makes the column of a new SQLite table from the first value: with text, prices sort as 10, 100, 9.
- No trial has all parts together: the marks of decision 23, the skipping of rows, the repair of decision 29, decision 26 and the rule for the user. Measure one build with all of them before the row path goes.

## Phases

Each phase starts with its audit, and changes this plan before the code.

### Phase A: a number for each action, and form values as text

**Acceptance**

- [x] `/simplify` on the diff.
- [x] A Go test has a reply, a reply without a change, an error, an unknown action, a template error, a refusal of the rate limit, a link, the end of an upload, an Async result and `TriggerAction`. Each has the correct number. A push, a ping, `__full__`, the first tree and HTTP have none.
- [x] The client of M4a on the new core, and the new client on the core of M4a, pass their suites.
- [x] `TestFormValuesAsText`: `007`, `1.50`, `+4412`, a number with 20 digits and `true` arrive as typed. `GetInt` reads `" 10 "`, and `max=5` refuses it. `GetInt` and `Bind` read `1e3` as 1000. The value of a button and of a `data-*` attribute arrives as today.
- [x] `required` refuses three spaces, in `ValidateForm` and in `BindAndValidate`. The state then still has the three spaces.

**Learn**

- `TestTwoTabs` of the docs examples failed one time with the client of M4a on the new core. Its log is lost. After that it passed 55 repeats and one more full run. Phase H must keep the log if it fails again.
- The number of an action ends when the action returns. Before that change, a goroutine that called much later still had it.
- A page can send one message object again, for example from a throttled event. So each send takes a new number.
- An app can keep a session in its controller. The session held its connection, and with it the page of a closed browser. Now it has only the number of the connection.
- A `required` behind another rule is not found for a validator with an alias or a different tag name.

### Phase B: what the user owns

**Acceptance**

- [ ] `/simplify` on the diff.
- [ ] Each row of the table is a test in the client and in Chrome with a real server, for each type of field.
- [ ] A random test in Chrome counts the letters of the user. Its actions include one that refuses, one that does not store, one that changes a field that was not sent, and a closed socket. It loses no letter, except where the table says so. At the end, each field whose last save was accepted is equal to the server. The test fails with today's client.
- [ ] The same random test in the client, with failed updates and `__full__` between the messages.
- [ ] A new connection: an accepted save and a lost save, each with the old value and with a third value. The old value comes also after a save for each key.
- [ ] In Chrome: an Enter key whose action has no text, an Async result that comes while text is not sent, a goroutine that pushes later, a refused tick with `lvt-on:click`, and two answers over HTTP in the wrong sequence. At the end, each field whose last save was accepted is equal to the server.
- [ ] A select with `lvt-on:change` keeps the choice of the user if the app does not write `selected`.
- [ ] A field with a list of suggestions: the list stays open while another part of the page changes.
- [ ] A field in a long text keeps its scroll position. After the server changes an attribute that `lvt-el:setAttr` set, the value of the server shows.
- [ ] One changed row in 10,000 rows with radio buttons takes at most 5% more than with the client of M4a. The trial read all groups at each update, and took 263 ms and not 160 ms.
- [ ] `TestResetField` in Go, and in Chrome with a real server. A button outside the form empties a field that is already empty on the server. It also closes a dialog that the user opened, and sets a checkbox, a radio group and a select back. Text that the user types after the click stays. A push with the command replaces an edit. An action that changes only this sends an update.
- [ ] `TestResetField` also runs over HTTP, and with two fields that have the same name.
- [ ] Text composition in Chrome: a push changes nothing during the composition, and the composed text stays.
- [ ] The caret: 19 named cases and 20,000 random pairs.
- [ ] After a submit, new text, a new tick and a new file stay when the reply arrives.
- [ ] The nine tests of `preserve.test.ts` that have the old rule change, and the commit message names them.

### Phase C: scan only the added elements

**Acceptance**

- [x] `/simplify` on the diff.
- [x] A handler with `onElement` still runs for each element at each update.
- [x] After a failed update, an element that the update added has its handlers.
- [x] An element that gets a new `lvt-*` attribute in an update has its handler.
- [x] A test counts the elements that a scan reads after one changed row of 1,000. It fails before the change.

**Learned**

- A sort adds no element, so this phase does not make it faster. The time is in the comparison and in Chrome, which moves elements slowly after a script held each form.
- Phase D must call `changes.patch()` before it starts, `changes.add()` for each new element, and `forgetChanges()` if it stops halfway (`state/changes.ts`).
- A script that added an element since the last look keeps the observer on during the next update. A sort of 10,000 rows then takes 0.1 s longer.
- With `Change()` on, the trial of Phase D sorted 10,000 rows in 6.9 s, and without it in 0.36 s. The cause is not known. Phase D must find it.

### Phase D: our own comparison, with the pairing

**Acceptance**

- [ ] `/simplify` on the diff.
- [ ] The 18 pairing cases in Chrome keep all elements, the text and the focus. This includes a banner, a text that appears, and one element before while one goes after.
- [ ] A branch that ends in a tag, in an attribute value, in `<noscript>`, `<svg>` or `<select>` gives the same page as `html/template`, first and after an update.
- [ ] A random test with 300 seeds, page scripts, guards and a focused field in a row: no incorrect page after any step. Without scripts and guards, no element is lost if rows are one element. With them, fewer are lost than with the client of M4a. The trial lost 340 of 126,719 with scripts and 137 of 139,871 with guards.
- [ ] Two lists with `data-key` and the same values: a list of links appears before a list of cards with inputs, and the text stays. This closes the known gap of M4a.
- [ ] handcar's editor test in the client: `detail.to` has all rows, and no false conflict comes.
- [ ] `TestLargeList` with 1,000 and 10,000 rows, in turns with the client of M4a: no operation is more than 5% slower.
- [ ] A new row in a list with `data-key` does not get the text that the user typed in a removed row.
- [ ] `git grep morphdom` in the client finds nothing in the source, `package.json`, `README.md` and `scripts/`.
- [ ] The browser tests of lvt and docs pass.

### Phase E: Render skips equal rows, and the row path goes

**Acceptance**

- [ ] `/simplify` on the diff.
- [ ] A row with a focused field, with an open popover and with a guard gets its new content when the reason ends.
- [ ] A new row in a list in an open popover shows at once.
- [ ] 360 pages with rows without an end tag are correct.
- [ ] A list with keys in `id` keeps its elements after two updates that change other rows.
- [ ] The random test of Phase D passes, and it compares the full page after each step.
- [ ] `TestLargeList` with 1,000 and 10,000 rows, median of 10, in turns with the client of M4a: no operation is more than 5% slower, also with a focused field in a row and after a drag. The script for a sort of 10,000 rows takes less than 1 s, and for a change beside them less than 100 ms.
- [ ] The first removal of a row in a new page with 10,000 rows takes no longer than with the client of M3b, in balanced runs. M3b needs 55 ms and M4a 66 ms.
- [ ] After a drag, the next update shows the rows in the sequence of the server. A row that a page script added goes, and with `lvt-guard` it stays. A class that a script gave to a row stays until the server changes the row.
- [ ] A small page, such as the counter, is at most 5% slower than with the client of M4a, median of 10, in turns.
- [ ] The four files of the row path are gone, and no source file has their names.

### Phase F: the tool

**Acceptance**

- [ ] `/simplify` on the diff.
- [ ] A test flag breaks Render, and only the check of Render and the checks after it fail. The same for Patch.
- [ ] The value, the rules and the check of Render, and the rules `h` and the check of Patch, are green. `TestRoadmapTable` passes.
- [ ] The view of a list with skipped rows shows all rows.
- [ ] With 10,000 rows, a record stays under the limit of one answer.

### Phase G: four stages

**Acceptance**

- [ ] `/simplify` on the diff.
- [ ] `updateDOM` calls Merge, Render and Patch, and has no other work on the page. Its commit only moves code, and the suites pass with no changed test.
- [ ] `stages.json` names the file and the function of each rule.

### Phase H: end

**Acceptance**

- [ ] All suites of core, client, lvt and docs pass, with the browser tests.
- [ ] The benchmarks of core against M4a, in turns.
- [ ] The docs table "What survives an update" is the table of this plan in other words, and a test in Chrome has each row.
- [ ] Large Table in the docs shows 10,000 rows, and its browser test passes.
- [ ] A new reader of the docs finds how to keep or replace the text of the user.

## Constraints

- `updateDOM(element, tree, meta)` keeps its arguments, because tinkerdown calls it without `meta`. Its updates then count as pushes.
- Core goes out before the client. The new client on an old core can lose text to a late Async result.
- Client and core change in one step in Phases B, D, E and F, because a test of the client compares its rule names with `stages.json`.
- Nothing is pushed or released.

## Known gaps

- The server brings back a value that it already has only after a form succeeded, or with `ctx.ResetField`. An example: `Change()` saves `a `, and the server keeps `a`. The field then shows `a ` until the app uses the command.
- A refused tick or choice stays if the element has `lvt-on:change` and not `lvt-on:click`. The docs say it.
- If each row is two elements, such as `<dt>` and `<dd>`, elements without a key can still be made again. The trial lost 477 of 74,322, and today's client loses 5,260.
- `contenteditable` is not in the rule. A page script that sets a value without an `input` event is not visible to it.
- After the client writes in a field, undo does not bring the text back.

## Contract

The message of an action: `{"action":"save","data":{…},"n":7}`. The updates that it causes have `"answers":7` beside `"tree"`. An update after `ctx.ResetField("note")` also has `"reset":["note"]`.

The page keeps the value of the server in the attribute: `value`, `checked`, `selected`, or the text of a `<textarea>`. Each update writes the attributes at once, also in the field with the focus. "Changed" compares with this attribute, and not with the tree. The table decides only what the field shows. If a new attribute changes the choice of the user, the client puts the choice back.

An edit ends when the field is equal to the value of the server and no save of it is open. If the update names the field in `reset`, decision 15 decides, before the table. Otherwise the first row that fits decides:

| | When | The client |
|---|---|---|
| 1 | The first tree of a new connection | does what decision 13 says |
| 2 | The reply to `lvt-on:click` of this checkbox, with no later edit | shows the value of the server, also if it did not change |
| 3 | The successful reply to a save with the current text, with no newer value, and the client kept a value back | writes the value that it kept back |
| 4 | The value did not change | writes nothing |
| 5 | Changed, and there is no edit | writes it |
| 6 | Changed by the answer to the action that sent the edit, or to an action that started after the edit | writes it |
| 7 | Changed, and the edit is not sent, or its save is open, refused or lost | keeps the edit, and keeps the value back |
| 8 | Changed, and the server accepted the save | writes it |

For the open state of `<details>`, dialogs and popovers: a change by the server wins, and no change writes nothing.

## Risks to act on

- **High: text of the user goes away in a case that the table does not have.** Act: the random test of Phase B runs with each later phase, and it counts letters and not only errors.
- **High: a skipped element stays old.** Act: the check of Patch compares the full page with the full HTML in each random step, not only at the end.
- **Medium: our own comparison replaces a library that many projects use.** Act: the random tests with page scripts run in Phase D, and the browser tests of lvt and docs run at the end of Phase D and not only in Phase H.
