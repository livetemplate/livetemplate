# Core runs the template itself

Core will run the prepared template of a page itself, in place of Go's `text/template`. An update then takes about a third of the time or less, and no app changes its code.

**State:** Done: a trial on 2026-12-30, in a copy. Its code is in no branch. Next: Phase 0, after M5 is released.

The owner decided on 2026-12-30: "next release", and not M5. Each page of each app goes through this code. In a release of its own, a fault is easy to find.

## What the trial showed

In this table, a row of the simple page has fields and one condition. A row of the mixed page also has methods, functions of the app, `printf` and a list. Each page has 100 rows, and each test used one processor. "Today" is the code of M5 on 2026-12-30.

| | v0.39.12 | Today | Trial | Gain |
|---|---|---|---|---|
| Whole update, simple page | not measured | 0.67 ms | 0.11 ms | 6.0 |
| Whole update, mixed page | not measured | 2.58 ms | 0.92 ms | 2.8 |
| A click, mixed page | 7.47 ms | 2.64 ms | 0.96 ms | 2.8 |
| One change for 100 viewers, mixed page | 968 ms | 282 ms | 105 ms | 2.7 |
| Go 1.28rc1: whole update, simple page | not measured | 0.60 ms | 0.18 ms | 3.3 |
| Go 1.28rc1: whole update, mixed page | not measured | 2.55 ms | 1.48 ms | 1.7 |

The change for 100 viewers had no control measurement. All others had one, and it differed by at most 6%.

- **Speed limit:** the part that runs the template must be two times faster. It is with Go 1.26 (3.0 and 6.5 times). With Go 1.28rc1 the mixed page gets only 1.74, because Go itself became faster.
- **Equal results:** about 1.4 million comparisons with `text/template`, errors included, gave no real difference. They ran on Go 1.26.1, 1.27.4 and 1.28rc1.
- **Faults:** the tests found five faults in the trial in one day. One gave a wrong page: a `{{break}}` in the `{{else}}` of an inner list. All five are repaired.
- **Memory:** a page needs the same or up to 5% less. A template needs 37 KB and not 22 (simple), or 83 KB and not 41 (mixed). This is for each template, and not for each page.

## Decisions

1. Core walks the parse tree that `html/template` escaped. It does not escape by itself.
   - alternative: an escaper of our own | because: a fault there is a security hole
2. Each word of the template keeps the way to its value for the last type that it saw.
   - alternative: search the name at each run | because: this search is a large part of the time today
3. `text/template` stays as the fallback. Core uses it if it cannot read a private field of Go.
   - alternative: refuse to start | because: an app must start with a new Go
   - No option turns the runner on or off. A log line and the tool say when a page uses the fallback
4. Results and error texts are equal to `text/template`. Two differences stay: the stack lines of a panic, and some pointers that Go 1.28 prints and Go 1.26 refuses.
   - The second one is only read in the source of Go, and no test met it
5. The equality tests run in CI with the oldest Go that core supports, the newest one, and its release candidate.
   - because: the fallback does not notice a change in the behavior of Go
6. If one difference stays and nobody finds the cause, the runner does not come out.
   - alternative: a list of exceptions | because: each exception is a page that can be wrong
7. The list for many viewers is not part of this plan. See [the last section](#the-list-for-many-viewers).

## Files

| File | What | Decisions |
|---|---|---|
| `internal/parse/run.go` (new?) | the steps, the loops, fields and methods | 1, 2, 4 |
| `internal/parse/run_code.go` (new?) | makes the steps from the tree, reads the private fields | 1, 3 |
| `internal/parse/run_value.go`, `run_builtin.go` (new?) | values, and the functions of Go such as `eq` and `index` | 2, 4 |
| `internal/parse/program.go`, `recorder.go` | call the runner, or the fallback | 3 |
| `internal/parse/run_same_test.go` (new?) | the equality tests | 4, 5, 6 |
| `.github/workflows/test.yml` | the equality tests with three versions of Go | 5 |
| `inspect/`, `CHANGELOG.md`, `docs/design/` | the fallback in the tool, and the docs | 3 |

The trial has 1,707 lines in the four files of the runner. No code goes away while the fallback stays.

## To make sure before the build

- The code of M5 that calls the template is still in `internal/parse/program.go`.
- The final Go 1.28 is out, or its date is known.
- The gain is still there. Measure the update again with the final code of M5 and the newest Go. If the mixed page gains less than 1.5 times, ask the owner again.

## Phases

### Phase 0: measure again

- Audit: compare the trial with the code of the released M5. Read what changed in `exec.go` and `funcs.go` of Go since 1.27.4.
- Implementation: move the trial to a branch, and write its test files again with clear names.
- [ ] `/simplify` on the diff.
- [ ] The update benchmarks run in turns: the release, the runner, and the release again as a control.
- [ ] The owner sees the new numbers.
- Learn.

### Phase 1: the runner

- Audit: list each kind of step and each function of `text/template`, and mark which test compares it.
- Implementation: decisions 1 to 4.
- [ ] `/simplify` on the diff.
- [ ] The three tests of the trial pass: Go's own table of templates, each word in each place, and random pages with nested lists.
- [ ] `TestRunFallback` (new?): with a changed private field, each page is right, and the log line comes one time.
- [ ] 13 planted faults, and a test fails for each that can change a page. The case `gt` with NaN, which the trial missed, is one of them.
- [ ] `go test -race ./...` passes with the runner.
- [ ] No form of a template is slower than before: the benchmark of 17 forms from the trial.
- Learn.

### Phase 2: the browser

- Audit: find each test that counts how often a template function runs.
- Implementation: CI with three versions of Go (decision 5), the tool and the docs.
- [ ] `/simplify` on the diff.
- [ ] `e2e/inspect` of core, all browser suites of lvt and lvtpb, and the docs examples pass with the runner. In the trial, the browser got the pages of `text/template`.
- [ ] Changes of lists in Chrome: a list that starts empty, one directly in `<body>`, and one beside a heading.
- [ ] A change for 1,000 viewers with 8 processors is not slower than the release.
- [ ] CI is red if the runner and `text/template` differ. Show it with a planted fault.
- Learn.

### Phase 3: the attack

- An agent that did not write the code searches for a page that is wrong or not safe. It also attacks the apps of the owner.
- [ ] No difference from `text/template` is left, except the two of decision 4.
- [ ] The full suites of core, client, lvt and docs pass one more time.
- Learn.

## Constraints

- A slot is escaped as on the first page: `TestEscapeParity` and `TestEscapeParityLive` pass without a change.
- A template function runs as often as today, and in the same order.
- The messages to the browser do not change: the golden files stay as they are.

## Risks

- **Go changes a private field.** Core then uses the fallback, and updates are as slow as today. Act: the CI job with the release candidate shows it before the release of Go.
- **Go changes a behavior.** A page can then differ from the one that `text/template` makes. Act: the same job finds it. A person must read each change in `exec.go` and `funcs.go`.

## The list for many viewers

If 100 people see the same list, core can make it one time for all of them. This idea left M5, because an attack stopped the server with it and showed one viewer the row of a different one.

On the runner, each viewer runs the list on their own data, and core compares the result with the list of a different viewer. If they are equal, the viewer shares it. All seven faults of the attack were then gone in a small proof of about 180 lines.

| One change for 100 viewers, 100 rows, without connections | Today | Runner | Runner and shared list |
|---|---|---|---|
| The lists are equal | 70.3 ms | 14.4 ms | 6.4 ms |
| Each row shows if it is "mine" | 87.2 ms | 17.4 ms | 9.9 ms |
| Nothing is equal | 71.2 ms | 14.3 ms | 13.5 ms |

It needs a plan of its own after the runner was in a release. One point is open: how long core keeps the list of a different viewer. The proposal is only while one change goes out.
