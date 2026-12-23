# M3b: fixed shapes, one record and one encoder

M3b makes the server's record always equal to what the browser holds, and gives each slot one fixed place. It is the large wire change of the roadmap, so it ships as one release of core and client together. This is a brief. Its full plan is written when M3a lands.

This is the problem it removes. Today the number of slots depends on the data:

| Template | List has rows | List is empty |
|---|---|---|
| `<ul>{{range .A}}…{{end}}</ul>` | the list takes the place of its parent | the parent has one slot with no list |

After M3b the list always has one slot of its own. The bugs #542, #555, #619 and #621 came from this.

## Refactors

**core**
- Remove the two cases in which a template body does not take one slot each: a list alone in its body, and a call that passes `.`. [M3a](m3a.md) already fixes each body's static HTML and slot count in Compile. This is the rest of design step 7, and it changes the wire.
- Make each row key once, in Build, with one list of key attributes for server and client. This is the rest of design step 6. `internal/diff/helpers_keys.go` mostly goes.
- Answer "does the browser have this static HTML?" in one function. Today 12 functions, 376 lines, answer it.
- Send only the changed values of a changed row. [M2](m2.md) already makes one copy of the list rules, with the same bytes, and counts the bytes that did not change.
- Make a slot value one of a closed set of kinds. A benchmark compares a sealed interface with a struct that has a kind field, and the owner chooses.
- Add a build check that fails when a second function answers "does the browser have this static HTML?".
- Give the record its own type, and write the function that applies a patch to it. Tests and dev mode check after each update that record plus patch equals the new tree. This is design step 8.
- Generate the client's contract from Go. One Go file defines the list operations, the kinds of value, the reasons for giving up on a list and the key attributes. A command writes the TypeScript types and constants from it, and CI fails when the written file is old.
- Warn when the client's version does not match core's. The first message carries the version that core names, and the browser console and the server log both say when they differ.
- Name the rule that sends values that did not change (the line `reason of extra data`). M2 already keeps the full old tree with the record on, and splits the size of a message.
- Give the patch its own type and encode it once. Today each update is encoded, decoded and encoded again. This is design step 9.
- Build and send every message in one place. Today there are 6 copies in `mount.go`. A push then no longer looks like the reply to a form.
- Let an update change the attributes of `<html>` and `<body>`. Today the live part starts inside `<body>`, and a change there sends nothing. The message needs a new field for it.
- Delete `PublishGlobal`, `PublishToGroup` and `PublishToUser`. They render a page with the message in place of the app's state, and only tests call them.
- Offer the same path to an app that has its own socket, so that it gets the same bytes as the live handler.

**client**
- Read the new shape in the same release (`state/tree-renderer.ts`, `state/row-space.ts`, `state/range-dom-applier.ts`). The wire fixtures check it.
- Build the new way to change a list here, and not in M4: a row that did not change becomes an empty marker, and the patch leaves that row alone. The fixed slots put a list inside a `{{template}}` call one level deeper, and today's fast path sees only top-level lists. Without this, handcar and the large table example get slow. The old path stays until M4.
- Set the attributes of `<html>` and `<body>` from the new field.
- Use the generated types and constants in place of the client's own copies. The key attributes are the first case: core knows eight today, and the client two (`data-key` and `data-lvt-key`). The full plan decides the one list for both sides.

**lvt**
- Add a test with an empty and a filled list for the data table and the searchable dropdown. No component template has a list alone in its parent, so their messages may not change.
- The browser wire test reads core's patch type, if core exports it. Its own two walkers go (about 50 lines).

**handcar**
- Move core and client together.
- Put theme and mode on the `<body>` tag. One wrapper goes. The hidden element beside it holds the Escape key, and goes in M5.
- Give three lists a real `data-key`: the markers and boxes in `htmlview.tmpl`, and the entries in `toc.tmpl`. Core takes their `data-id` as a key today, and the browser does not.
- Write one part of the diff view the natural way again. Two kinds of row share a branch today, only to keep updates small.

**tinkerdown**
- Send what the live handler sends, in place of the bare tree. The first message for a generated table of 200 rows falls from 173,612 bytes to about 19,000.
- End a failed action with an error event. Today it ends with a success event.
- Server and bundle move in one pull request.

**docs**
- Capture the printed server messages again, and fix one test that reads slots by number.

## Known bug, found 2026-12-20

Fixed in core v0.39.10 (#628): `dispatchStreamMode` compares the item template of the old list (`rangeItemStatics`) with the new one and falls back when a non-empty list changes it. `TestRangeTemplateSwap` and lvt's `TestE2E_RangeTemplateSwap` cover it. The text below records the bug as found.

A list that changes to another row template, with the same keys and values, sends `{}`. In `GenerateRangeStreamOperations` the shape check compares each new row with the fingerprint of the old rows, but rows from Build carry no static HTML of their own, so the check never sees a new template. Run on v0.39.8 with `{{if .Grid}}{{range}}<b …>{{else}}{{range}}<i …>{{end}}{{end}}`: the second and third update are `{}`, and a later row change sends only `["u","2",{"1":"c"}]`. The differential path compares the list's own statics and is right. The fix is to keep the list's statics, or their fingerprint, in `RangeStreamState`. It needs a failing test first, and a benchmark, because this is the path of large lists.

## What it breaks

- **The wire.** A list alone in its parent changes shape. An old client on a new core shows wrong lists, so core and client are one release pair. Every app then moves both.
- Rows keyed by `id` or `data-id` may fall back to a hash, if the list of key attributes gets shorter. tinkerdown's lists get `data-key` in M1b, for this reason.
- Delete the raw push over Redis (`PublishGlobal`, `PublishToGroup`, `PublishToUser`), and then the lock of `Page`. No app uses it, topics replaced it, and it updates a page from the wrong state.
- `Page.Update`, which was `ExecuteUpdates` before M3a, returns the whole message in place of the bare tree.

## Done when

- core: the random test of M1 runs with the dev-mode check on, and covers a lone list, `{{else}}` and lists in lists. No **Not true today** line is left under stages 1 to 6 of the design document.
- core: one state gives the same bytes through the live handler and through the library call.
- core and client: a CI step writes the generated TypeScript file again and fails when it differs from the one in the repo. The client holds no second list of key attributes: `grep -n 'KEY_ATTRIBUTES = ' utils/node-key.ts` finds nothing.
- client: `npx jest wire-fixtures` passes on the fixtures that the core branch writes, and a list inside a `{{template}}` call skips its unchanged rows.
- handcar: `make e2e` passes, and `BenchmarkDiffViewUpdate` is no slower.
- tinkerdown: the first message for the 200-row table is under 25,000 bytes.
- docs: `go test ./e2e -run TestReadingListOnLanding` passes with the new message on the landing page.

## Risk

- **High: the order inside the milestone.** The new list path in the client lands before the fixed slots in core. Act: the client releases it first, on today's wire.

## Questions for you

- Decided on 2026-12-20: the bug of two lists in one slot gets its own small release after M0 and before M0b, if the benchmark stays green. If it does not, the owner decides again.
- Do you accept the wire change for a list that is alone in its parent?
