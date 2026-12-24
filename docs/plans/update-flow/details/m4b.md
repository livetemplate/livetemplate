# M4b: one way to change the page, and one rule for what the user owns

M4b changes how the browser turns its tree into the page. This is a brief. Its full plan is written when M4a is on the local branches. The owner's short page is [m4.md](../m4.md).

The facts here come from the audit of 2026-12-24, with trials in copies of core and the client.

## State

Done: the audit. Next: M4a lands locally, then the full plan of M4b.

M4b makes five lines green: the value, the rules `w` and the check of Render, and the rules `h` and the check of Patch. At the end 45 of 52 lines are green.

## Refactors

**client**, in this order

1. Make Render pure: a tree goes in, HTML comes out. It skips the rows that are equal in the old and the new tree. One empty row, with the number of rows, stands for each run of such rows.
2. Scan only the new elements for `lvt-*` attributes, and not the full page.
3. Compare equal parts of the page with `isEqualNode`, and do not read each element. The rule below still runs for the elements that the user can change.
4. Add the rule for what the user owns, below.
5. Pair the elements that have no key by the place in the template that made them.
6. Delete the row path when the new path is as fast as today in all nine operations of the table below. In the trial, 890 lines replaced 2,237.
7. Split what is left of `updateDOM` (716 lines) into the stages.

**core**

- The client sends a number with each action. The reply repeats it in `meta`, and an update from an Async result repeats it beside `tree`.
- The values of a form go to the server as text. This was in M5, and the rule for text fields needs it.

**apps**

- handcar removes the wrappers and the fixed keys that only keep elements in their place, and most of the code that puts the page back after a render. That code has 212 lines, and 136 of them are in the editor.
- In handcar, a tap on a comment count opens its row at once, and menus use the popover of the browser.
- In lvt, generated pages drop the guard that ignores a second sort within 500 ms. Thirteen browser tests with a page that never gets an update become live tests.
- docs measures the Large Table example with 10,000 rows. If the client is fast enough, its limit and its push code go. About eight warnings become one rule, with an example.
- docs and tinkerdown release together with the client.
- `ServeClientLibrary` in lvt serves the version of the client that core names. One private app loads the newest client with an old core. It must get a fixed version before the client is released.

## Large lists

The trial has steps 1 and 3 and no row path. These are the times of the script in Chrome for 10,000 rows with a form in each row, median of 10:

| Operation | Today | Trial |
|---|---|---|
| Change one row | 71 ms | 31 ms |
| Add a row at the start, in the middle, at the end | 388, 376, 379 ms | 365, 351, 333 ms |
| Remove a row | 59 ms | 29 ms |
| Move a row | 69 ms | 38 ms |
| Sort all rows | 6.7 s | 0.23 s |
| Change all rows | 4.8 s | 1.3 s |
| Change a text beside the list | 25.6 s | 0.02 s |

- A marker for each equal row, as the first brief said, is slower than today: 3.3 s for one row.
- The gain of the sort comes only from step 3. The trial has a shorter form of it, which breaks one test of the client. Without it, the sort takes 6.7 s as today. The form above is not measured yet.
- The trial has no step 2. Thus, a sort after an added row takes 6.3 s again. Measure this case too.
- No trial has the four stages, the rule for the user, the pairing and these steps together. Measure one build that has all of them before the row path goes.
- Measure 1,000 rows too, because a new cost shows there first.

## The rule for what the user owns

It is for text fields, checkboxes, radio groups, selects, `<details>`, dialogs and popovers.

| The server's value | It comes with | What the client does |
|---|---|---|
| Did not change | any update | Writes nothing |
| Changed | the reply to action `n` | Writes it, but not if the user edited the field after action `n` |
| Changed | a push | Writes it, but not while a save of this field waits for its reply |

- A comparison with the last value that the box sent is not sufficient. In a trial it lost 1,032 of 2,829 letters. The number of the action lost none.
- A radio group is one value.
- While the user composes a character, for example in Japanese, the write waits.
- An element with `contenteditable` stays outside the rule.

## The pairing of elements without a key

The client pairs elements by position today. A new banner thus rebuilds what stands below it. With the place in the template, all 16 trial cases keep their elements.

Beside a list with 3,000 rows this costs 121 to 147 ms, against 71 to 80 ms today. Thus, it comes only after the client skips equal rows. Client pull request #176 is a different try and does not go in.

## Known traps

- The marker of an equal row must not arrive at `lvt:before-update`. handcar's editor would read it as a conflict.
- The client skips an open popover today, so its content does not update.
- These tests expect the row path, and they change: `TestLargeTable` and `TestLargeTable_DeleteLatency_10k` in docs, `TestE2E_EscapedItemKeys` in lvt, and in core the saved updates, `wire_fixtures_test.go`, `update_parity_test.go`, `e2e/inspect/wire_test.go` and `inspect/exampleapp/answers_test.go`. A check that unchanged rows are skipped must exist before.

## Decisions for the owner, with the full plan

1. Does a push replace text that the user typed and did not send?
2. Is the rule the same for checkboxes, radio groups and selects?
3. How does the server close a dialog or empty a field, when `data-lvt-force-update` is gone?
4. Does the server's list always win over rows that a page script added, except inside `lvt-guard` or `lvt-ignore`? Only handcar's editor adds such rows.

## Known gaps

- A row without an end tag, such as `<li>`, goes in the wrong place when text follows the list. Render repairs it.
