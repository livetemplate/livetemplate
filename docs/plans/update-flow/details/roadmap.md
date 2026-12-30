# Roadmap: an update pipeline you can read and watch

The goal is a tool that shows one update on its way from the action, through the server and the browser, to the element that changed. If that picture is clean, the code behind it is clear, and bugs have few places to hide. So the tool comes first with example data, right after the security fix, and each milestone replaces a part of that data with real records. The lines of a [contract](m0b.md) turn from red to green.

This page says what changes in each repo, milestone by milestone. The [design document](../../../design/update-flow-details.md) says how an update flows and what is wrong today. The [research](../research/README.md) says where the claims come from.

## Progress

The owner approved this roadmap and the plans of all milestones in one review on 2026-12-20. Each milestone after M0 still gets its full plan, and the owner approves it, before its branch starts.

| Milestone | What you get | Wire changes | Plan | Status |
|---|---|---|---|---|
| [M0](m0.md) | Live updates escape values like the first page does. A security fix. | no | full | ☑ v0.39.9 |
| [M0b](m0b.md) | The visualiser with example data, and the contract with 52 lines that M0b to M5 turn green | no | full | ☑ on the local branch `m0b` |
| [M1](m1.md) | Tests that compare the browser's page with `html/template`, and one form for a row key | yes, small | full, new version of 2026-12-22 | ☑ local, Phase D waits |
| [M1b](m1b.md) | handcar, tinkerdown and the docs site on the current versions | no | brief | ☐ |
| [M2](m2.md) | A readout of why an update was sent, and how large each part is | no | full | ☑ on the local branches `m2`. Phase F, land it, waits for the owner |
| [M3a](m3a.md) | One template engine, the server stages in one function, and template errors at startup | no | full, new version of 2026-12-23 | ☑ on the local branches `m3a`. Phase G, land it, waits for the owner |
| [M3b](m3b.md) | One reply for each action, changed values only, and the checks of Diff and Encode | yes, small | full, new version of 2026-12-24 | ☑ on the local branches `m3b`. Phase G, land it, waits for the owner |
| [M4](m4.md), step [M4a](m4a.md) | One reader for a message, the right key for a row, and a way back after a failure | yes, small | full, new version of 2026-12-24 | ☑ on the local branches `m4a`. To land it waits for the owner |
| [M4](m4.md), step [M4b](m4b.md) | One way to change the page, and one rule for what the user owns | yes, small | full | ☐ |
| [M5](m5.md) | Replies, one-time messages, and one model for events and the connection | yes | brief | ☐ |
| [M6](m6.md) | The finished visualiser: rule colours, smallest failing cases, the docs page | no | brief | ☐ |

M0, M0b, M1, M2, M3a, M3b and M4a have a full plan. Each other plan is written when the milestone before it lands, because each one changes what we know.

These are the 52 lines of the [contract](m0b.md#contract). `inspect/lines.go` holds them, and `go test ./inspect -run TestRoadmapTable -update` writes this table:

<!-- lines:start -->
| Milestone | Green | Red |
|---|---|---|
| M0b | 4. click: value. up: value. encode: value. down: value | 0 |
| M2 | 19. build: value. diff: value, rules c, rules x, rules l, rules j. retain: value, rules p, rules q. patch: value, rules y, rules z. page before. page after. correct page. verdict. sizes. update number. unchanged bytes | 0 |
| M3a | 4. data: value, rules d. build: check. slot names | 0 |
| M3b | 7. build: rules n, rules k. diff: check. encode: rules i, check. reason of a fault. reason of extra data | 0 |
| M4a | 6. decode: value, rules o. merge: value, rules u, rules v, check | 0 |
| M4b | 5. render: value, rules w, check. patch: rules h, check | 0 |
| M5 | 4. action: value, rules m, rules r. down: rules t | 3. click: rules e, rules g. up: rules s |
<!-- lines:end -->

## Order

Each arrow means "needs".

```mermaid
%%{init: {"theme": "base", "themeVariables": {"primaryColor": "#FFFFFF", "primaryBorderColor": "#CED6DF", "primaryTextColor": "#0F1A2B", "lineColor": "#5A6472", "fontSize": "15px"}}}%%
flowchart LR
    m0["M0 escaping fix"] e0@--> m0b["M0b tool with example data"]
    m0b e1@--> m1["M1 tests and row keys"]
    m1 e2@--> m1b["M1b apps on current versions"]
    m1b e3@--> m2["M2 readout"]
    m2 e4@--> m3a["M3a one server function"]
    m3a e5@--> m3b["M3b replies and checks"]
    m3b e6@--> m4["M4 browser stages"]
    m4 e7@--> m5["M5 events and connection"]
    m5 e8@--> m6["M6 visualiser"]
    e0@{ animate: true }
    e1@{ animate: true }
    e2@{ animate: true }
    e3@{ animate: true }
    e4@{ animate: true }
    e5@{ animate: true }
    e6@{ animate: true }
    e7@{ animate: true }
    e8@{ animate: true }
    classDef server fill:#FBF1DC,stroke:#A8741A,stroke-width:2px,color:#0F1A2B
    classDef browser fill:#E3EAF2,stroke:#2F5D8A,stroke-width:2px,color:#0F1A2B
    classDef both fill:#E4F0E6,stroke:#3B7A4A,stroke-width:2px,color:#0F1A2B
    class m0,m3a,m3b server
    class m4 browser
    class m0b,m1,m1b,m2,m5,m6 both
```

- M1 comes before any refactor, because a refactor that is checked only against today's output keeps today's bugs.
- M2 comes before the large refactors, because the readout shows whether each of them made an update smaller or larger.
- M2 also starts by deleting the code in Diff that no update reaches. Then nobody writes a reason for code that goes.

## What every stage gets

Each stage is built from the seven kinds of part that the [design document](../../../design/update-flow-details.md#stage-by-stage) defines: value, transformer, hydrator, rule, decision, promise and state. This was agreed on 2026-12-20. The short pages tell the owner which step does which stage, and this table is the same list for the agent.

| Milestone | Stages it brings into this form | Its checks for the visualiser |
|---|---|---|
| M1 | none; the first promise test compares the page with `html/template` | none, because it tests the whole path |
| M2 | Diff and Retain: every rule returns a decision, also when it says no | the whole path: the page in the browser equals `html/template`'s page |
| M3a | Compile and Data | Build: the tree's HTML equals `html/template`'s output |
| M3b | Build, Encode, and what is left of Diff and Retain | Diff: record plus patch equals the new tree. Encode: the message read back equals the patch |
| M4 | Decode, Merge, Render and Patch DOM | Merge: the client tree equals the server's new tree. Render: the client's HTML equals `html/template`'s output. Patch DOM: the page equals the client's HTML |
| M5 | Events, Send, Connection and Replies | none |
| M6 | draws them | shows all six |

The [details of M6](m6.md#worked-back-from-the-mockup) list each thing the tool shows, what data it needs, and which milestone supplies it.

M3a, M3b, M4 and M5 are done only when all of this holds for their stages:

1. The code has these parts under the names in the design document. The rules of a stage are one ordered list in one short function. There is no generic rule engine, because a loop over rule objects hides the order and costs allocations on the hot path.
2. Every rule returns its decision, with the rule, the place and the reason.
3. Every promise that the design document lists for the stage has a test that fails the build. A document alone did not hold after the review of January 2026.
4. `benchstat` against the last release shows no rise in sec/op, B/op or allocs/op.
5. No **Not true today** line is left under the stage.

A fault that was only read in the code gets a failing test before its fix. After each milestone the blog notes get a row, and the contributor walkthrough is brought up to date from M3a on. M6 ends with a draft of the post.

## How the work ships

The owner decided on 2026-12-22 that the work stays on local branches for now. From M0b Phase B on, each milestone starts on the local branch of the one before it. Nothing is pushed, merged or released until the owner says so. In this time M2 comes after M1, and M1b waits, because it needs the releases of M1. The table shows what happens after that.

Everything that you use keeps working while the roadmap runs: handcar, tinkerdown, the docs site and lvt. Older released versions get no patches once every app has moved.

| Work | Where it happens |
|---|---|
| No change to the messages: M0, M0b, M2, M3a, M6, and the larger part of M1, M4 and M5 | Small pull requests into main, with normal releases. M0 goes through a private advisory first. |
| A change to the messages: parts of M1, M3b, M4 and M5 | One branch with the same name in each repo that changes. They merge together at parity, and the client and core release as a pair. |
| An app | Its own pull request, after its full browser suite passes on the new pair. Until then it stays on its pinned versions. |
| A security patch | Main, then a patch release |

A branch is at parity when:

- M1's checks pass in core and in the client.
- The browser tests of lvt and the docs site pass with both branches.
- handcar's and tinkerdown's suites pass against both branches.
- No update is slower.

Two things come before the first change to the messages, in M1. CI learns to test two branches together, and apps made by lvt stop loading the newest client.

### The order of the releases

A change to the wire passes through these releases, in this order. M1, M3b, M4 and M5 do it. In M1 it stops at lvt, and M1b brings it to the apps.

```mermaid
%%{init: {"theme": "base", "themeVariables": {"primaryColor": "#FFFFFF", "primaryBorderColor": "#CED6DF", "primaryTextColor": "#0F1A2B", "lineColor": "#5A6472", "fontSize": "15px"}}}%%
flowchart LR
    client["client release"] e1@--> core["core release, names that client"]
    core e2@--> lvt["lvt release"]
    core e3@--> handcar["handcar: core and client together"]
    core e4@--> tinkerdown["tinkerdown: core and client together, then a release"]
    tinkerdown e5@--> docs["docs site: core, lvt and tinkerdown together"]
    lvt e6@--> docs
    e1@{ animate: true }
    e2@{ animate: true }
    e3@{ animate: true }
    e4@{ animate: true }
    e5@{ animate: true }
    e6@{ animate: true }
    classDef server fill:#FBF1DC,stroke:#A8741A,stroke-width:2px,color:#0F1A2B
    classDef browser fill:#E3EAF2,stroke:#2F5D8A,stroke-width:2px,color:#0F1A2B
    classDef app fill:#E4F0E6,stroke:#3B7A4A,stroke-width:2px,color:#0F1A2B
    class core,lvt server
    class client browser
    class handcar,tinkerdown,docs app
```

From M1b on, each app moves once for each milestone, as the last step of that milestone. Releases in between do not force a move.

## Refactors by milestone and repo

The details, sizes and tests are in each milestone's own page.

### M0: escaping

| Repo | Refactor | Goes away |
|---|---|---|
| core | Escape each value for the place it stands in, as the first page does | One escaping rule for every place |
| lvt | A browser test for a link, an event attribute and an attribute without quotes. A release on the fixed core, so that new apps get it. | |
| tinkerdown | Move core from v0.25.13 to the fixed release, and release | |
| docs | Take the fixed core and the new tinkerdown | |
| client | Do not send the value of a private form field. Its own release. | |
| handcar | No change until M1b. A search found no place where the hole can be reached. | |

### M1: tests and row keys

| Repo | Refactor | Goes away |
|---|---|---|
| core | Save real messages in files. Compare random templates with `html/template`. Send a row key as it is written. | The decoding of keys in Diff |
| client | Apply core's messages to a real page in a test. Compare keys as text, and decode one only to find a row in the page. | 33 old saved messages and their test |
| lvt | A browser test with keys that hold quotes and `&`. Its tests and generated apps load the client that core names. | Tests and apps on whatever client is newest |

### M1b: the apps catch up

| Repo | Refactor | Goes away |
|---|---|---|
| core | Build rows in parallel again when a row only changes its own variables | A 25% slower diff view in handcar, and a race |
| lvt | Delete what nothing loads | About 4,300 lines of templates that nothing loads, and about 1,700 lines of old wire tests |
| handcar | Move core from v0.27.1 and the client from 0.29.1. Its tests run in the CI of core and client. Fix two editor features that have never worked. | A key trick for open comment boxes, 23 copies of the failure log, and 2 browser tests that guard core |
| tinkerdown | Take M1's core and client. Give generated rows a key. End a failed action with an error. | 99% of the bytes of an Edit click in a table of 200 rows |
| docs | Move all its versions. Run two tests that always skip. Check the printed server messages. | Two different clients on one site |

### M2: the readout

| Repo | Refactor | Goes away |
|---|---|---|
| core | Every rule says what it decided and why, with the bytes of each slot. One copy of the list rules, with the same bytes on the wire. One environment variable gives each app the log. | About half of `internal/diff`, and 19 silent give-ups |
| client | `updateDOM` returns what it did and why | A test-only global counter |
| lvt | The debug skill reads the readout, not raw frames | One of two copies of a 694-line skill |
| handcar, tinkerdown | No change. [M1b](m1b.md) gives them the readout, when they move to the new core. | |
| docs | A page on reading an update, with an example | |

### M3a: one server function

| Repo | Refactor | Goes away |
|---|---|---|
| core | `html/template` also makes the updates. One function for the server stages. One cut of the live part of a page. Templates are checked at startup. Templates read the state itself, and can call a method with an argument. Updates know the functions of component templates. | Our own template engine, about 2,600 lines. The fallback that sends the whole page, 29 functions that only tests call, and the five-phase docs |
| client | No change | |
| lvt | Live-update tests for three components: data table, breadcrumbs, timeline. Generated apps call `Handle` once. | Whole-HTML updates from those three |
| handcar, after the release | Call methods with an argument in templates | 26 map lookups |
| tinkerdown, after the release | Compile each block once for a page | Its second list of template functions |
| docs | Rewrite the template support page | 9 caveats |

### M3b: replies, changed values and checks

| Repo | Refactor | Goes away |
|---|---|---|
| core | One reply for each action. A hash for each text of a row. One encode. The checks of Diff and Encode. | The second encode of every update, and the raw push over Redis (about 340 lines) |
| client | A failed request opens the form that waits for it | |
| lvt | New saved messages | |
| docs | Capture the printed server messages again | |
| tinkerdown, after the release | Send the same message as the live handler | About 150 KB of the first message for a table of 200 rows |

### M4: the browser stages

The audit of 2026-12-24 divided M4 into [M4a](m4a.md) and [M4b](m4b.md). Their plans have the reasons for what does not come.

| Repo | Refactor | Goes away |
|---|---|---|
| core | One row key, made once. One list of key attributes. Updates can change `<html>` and `<body>`. A warning when client and server versions do not match. The full tree when the client asks for it. A number for each action, in M4b. Mark the lines of M4 as green in the contract table. | Rule `x8`, which sends a list in a row again in full |
| client | Decode, Merge, Render and Patch as four stages. Skip the rows that did not change. One rule for what the user owns. A switch in the test build that breaks a stage on purpose. | About 2,400 lines: the second list interpreter, the in-place row path, and features with no user |
| lvt | Thirteen still-page tests become live ones. Tests for two components with an empty and a filled list. | The 500 ms sort guard in generated pages, and two walkers over raw JSON |
| handcar | Page handlers that the framework starts and stops. A comment count opens its row at once. Four lists get a real `data-key`. Theme and mode on the `<body>` tag. | Up to 759 lines of handler upkeep, up to 184 lines of page repair, 3 wrappers and up to 31 fixed keys. One branch of the diff view that two kinds of row share. |
| tinkerdown | Call the new entry, and ask for a full tree when an update could not be applied | 3 attribute names |
| docs | Show the real stages. Measure the large table again. | About 8 caveats, and the table's push code if it is fast enough |

### M5: events and the connection

| Repo | Refactor | Goes away |
|---|---|---|
| core | One function for a message from WebSocket or HTTP. A reply belongs to its action. A one-time message. One reason for each `Mount`. | Success replies to actions that nobody handles, and messages parked between two connections |
| client | Events as lists of rules. The connection as one value. One way to send. | The code that guesses bound fields, a connection spread over 27 fields, and names that never worked |
| lvt | Toasts as one-time messages. The server names the next page after a delete. | 150 lines of script in generated pages, and the hidden JSON of toasts |
| handcar | One-time messages for scroll, focus and pulse. The reply confirms an edit. | 9 state fields that meant "do this once", and the numbers that guard the editor and the draft |
| tinkerdown | Use the framework's events, replies and connection | Its copy of the event layer, about 220 lines, and up to 161 lines of connection code |
| docs | An example for every attribute, one-time message and reply | 14 caveats |

### After M0: a small release for lists

| Repo | Refactor | Goes away |
|---|---|---|
| core | The server's copy of a list also holds the HTML of its rows, so a switch to a second template is seen ([M3b](m3b.md)). Released only if the benchmark stays green. | |

### M0b: the visualiser with example data

| Repo | Refactor | Goes away |
|---|---|---|
| core | The contract, the page, the example recorded again on the current version, the test of the 52 lines, and the first real data: the click and the message ([M0b](m0b.md)) | |

### After M5: core runs the page itself

This is the first change of the release after M5. M6 does not need it. The trial and the attack are of 2026-12-30.

| Repo | Refactor | Goes away |
|---|---|---|
| core | A runner walks the parse tree that `html/template` escaped, in place of `text/template`. It prepares the way to each value one time for each type. The trial has 1,707 lines | Nothing, while `text/template` stays for the case that a field of Go changes |

100 rows, one processor, in turns with a control that differed by at most 6%. A row of the mixed page also has methods, functions, `printf` and a list. All numbers are from the trial (ran):

| | v0.39.12 | Today | Runner | Gain |
|---|---|---|---|---|
| Template part, mixed page | | 2.59 ms | 0.85 ms | 3.0 |
| Template part, simple page | | 0.65 ms | 0.10 ms | 6.5 |
| Whole update, mixed page | | 2.58 ms | 0.92 ms | 2.8 |
| Whole update, simple page | | 0.67 ms | 0.11 ms | 6.0 |
| Push to 100 viewers, mixed page, no control | 968 ms | 282 ms | 105 ms | 2.7 |
| Go 1.28rc1: template part, mixed page | | 2.45 ms | 1.40 ms | **1.74**, the limit was 2 |
| Go 1.28rc1: whole update, mixed page | | 2.55 ms | 1.48 ms | 1.72 |
| Go 1.28rc1: whole update, simple page | | 0.60 ms | 0.18 ms | 3.3 |

- **Memory:** a page needs the same or up to 5% less. A template needs 37 KB and not 22, or 83 and not 41. This is for each template and not for each page.
- **Equality:** 649,738 comparisons with `text/template` on Go 1.27.4 gave no difference, and 129,292 on Go 1.28rc1. All tests of core pass with the runner alone.

Open points, which its plan must close:

- **Private fields of Go.** The runner reads `text`, `common` and `execFuncs` with `unsafe`. If a field changes, core falls back to `text/template`. A test must force this fallback.
- **Go 1.28.** `exec.go` and `funcs.go` changed in 1.28rc1, and a person must read each such change. A change of behavior does not start the fallback. So the equality tests run in CI with the newest Go and its release candidate. The speed is measured again with the final Go 1.28.
- **All browser suites on it.** Only the docs suite ran, and there the browser got the page of `text/template`.
- **List changes in Chrome.** A list that starts empty, one directly in `<body>`, and one beside a heading.
- **8 processors, and `-race` on the full suite.** Neither ran for a push.
- **One planted fault** was not found: `gt` with NaN. The tests need this case.

**Shared lists, later and on the runner.** They left M5 by the stop rule. The attack on the trial of 2026-12-30 had these results, and no release has this code:

- A row type that contains itself ended the process.
- One viewer got the row of a different viewer. A text of the app pointed into a buffer that the app used again (`unsafe`).
- A list with 2,000 hidden comments in each row was 24.8 times slower than today.

The cause: `text/template` does not say what a run reads. So core copied and compared each value that the text names. With the runner, each viewer runs the list on its own data, and core compares the result with the list of a different viewer. All seven findings of the attack were then right in a proof of about 180 lines.

| One push to 100 viewers, 100 rows | Today | Runner | Runner and shared lists |
|---|---|---|---|
| Lists are equal | 70.3 ms | 14.4 ms | 6.4 ms |
| `eq .Author $.Me` in each row | 87.2 ms | 17.4 ms | 9.9 ms |
| Nothing is equal | 71.2 ms | 14.3 ms | 13.5 ms |

- Open: how long core keeps the list of a different viewer. The proposal is only during a push.
- Open: `internal/diff` writes into the new tree in `compareInside` and `updateRows`. These writes must go first.
- It needs a new attack, after the runner was in a release.

### M6: the visualiser

| Repo | Refactor | Goes away |
|---|---|---|
| core | Rule colours from the random test. The smallest failing case opens in the tool. | |
| client | No change | |
| lvt | No change, except a link in the debug skill | |
| handcar | A short guide to reading an update. The first real test of the tool. | |
| tinkerdown | The same page when `server.debug` is on | |
| docs | A live visualiser on a page of its own | "Open the DevTools" as the way to watch an update |

## Questions for you

The smaller questions are at the end of each milestone's page. These change the roadmap itself. Parts of the discussion that the roadmap skipped are in [skipped.md](skipped.md).

| | Question | My suggestion | Severity | Status |
|---|---|---|---|---|
| 1 | M0 goes first, and this plan stays out of the public repo until that fix is released. Agreed? | Yes | High | Decided: yes |
| 2 | M3 was one milestone. It is two here, because it held seven design steps and two risky moves. Agreed? | Yes | Medium | Decided: yes |
| 3 | The apps get their own milestone, M1b, because nobody has run handcar's 415 browser tests on the new client. Agreed? | Yes | Medium | Decided: yes |
| 4 | Does the warning about a client and server mismatch ship in M3b or in M5? | M4, as a warning | Medium | Decided: M3b, and moved to M4 on 2026-12-24 |
| 5 | Where does the work happen while everything keeps working? | Main, with a branch for each change to the messages | High | Decided: yes |
| 6 | What has to keep working? | Your own apps | High | Decided: yes |

## What no milestone fixes

The studies found these too. Each one needs a place, or a decision to leave it out.

| What | Who feels it | Where it could go |
|---|---|---|
| Rules about sessions and state: which field survives a reload, a new tab or a new connection. The docs need 26 caveats to explain them. | Every app | A milestone after M5 |
| One `Context` type serves a page load, a click and a push, and each allows other calls. 15 caveats. | Every app | M5, or a milestone after it |
| A pushed action can be lost, or arrive twice, around a reconnect. 27 caveats. | docs examples | A milestone after M5 |
| Elements with no key are paired by position, so a new banner rebuilds what stands below it. It is the reason for most of handcar's extra wrappers. | handcar | M4b, by the place in the template |
| One rule for a change that the page makes before the server answers | handcar's editor | Half in M4, half in M5. It needs its own design. |
| The first page holds every row of a list, and 10,000 rows are slow in the browser. No code in core sends only the rows in view. | docs | Its own item after M4 |
| tinkerdown's own CI runs none of its browser tests ([#297](https://github.com/livetemplate/tinkerdown/issues/297)) | tinkerdown | M1b |
| A branch that opens again is sent whole, about 69 KB for handcar's Library | handcar | Nothing now. It is 10 KB compressed (M3b, decision 1). |
| The 69 browser tests of lvt's PocketBase module run in no core or client job | lvt | M1b |

## Risks

| | Risk | What we do | Severity | Status |
|---|---|---|---|---|
| 1 | Another session releases core or the client in the middle of a pair. Core moved twice while this was written. | Hold other releases while a pair ships | High | Open |
| 2 | handcar stops working for daily use after a move | Its suite runs on the old and the new versions first, and the old release stays installed | High | Open |
| 3 | A refactor makes updates slower | Every milestone ends with the benchmark gate, which checks memory only, and a `benchstat` comparison of time on one machine | Medium | Open |
