# Plan: M3a, one engine and one function for the server stages

M3a gives the server one template engine, `html/template`, and one function for the stages from Data to Retain. A template then works in an update when it works on the first page. This plan is the version of 2026-12-23. The brief is the earlier version of this file, on branch `m2`. The owner's short page is [m3a.md](../m3a.md).

A line is one row of the [contract](m0b.md#contract), and the judge marks it green or red.

## State

Done: M2 on the local branches `m2` (core `d6503270`, client `9d6fa5b`, lvt `6ea8447`, docs `a0014b2`), and seven trials on 2026-12-23. The owner approved this plan on 2026-12-23. Phase A is done (core `169fb322`, lvt `1fd2ff1`). Phase B is done (core `502bcce5`, lvt `3017882`). Phase C is done (core `d02f56a5`, lvt `0117f39`, docs `e28c873`). Phase D is done (core `3eb8d1a1`, lvt `d30bc99`, docs `23873dc`). Phase E is done (core `bb76eb87`, lvt `fc9a6f7`, docs `5e47d9e`). Phase F is done (core `651a1ffc`, lvt `e5e01ae`, docs `e3b467e`). The owner answered five questions on 2026-12-24, and the answers are built (decisions 27 to 31). Next: the plan for M3b, on local branches. Phase G waits for the owner.

| Phase | What | Repos | Lines that turn green | Status |
|---|---|---|---|---|
| A | The tests that judge the new engine, and the repairs in lvt that it needs | core, lvt | 0 | ☑ |
| B | One engine: `html/template` also makes the updates | core, lvt | 0 | ☑ |
| C | The template reads the state itself | core, lvt, docs | 0 | ☑ |
| D | One function for the stages, and one type for an open page | core, lvt, docs | 0 | ☑ |
| E | Names of slots, the rules of Compile and Data, the check of Build | core, lvt, docs | 4 | ☑ |
| F | The public functions, the docs, all suites | core, lvt, docs | 0 | ☑ |
| G | Land it: GitHub, releases, handcar and tinkerdown | all | 0 | ☐ waits for the owner |

At the end 27 of 52 lines are green. Work is on local branches `m3a`, which start from `m2`. The client gets one repair, on its branch `fix-row-gap`: see Learn of Phase B.

## Decisions

The alternatives and reasons are in [Alternatives](#alternatives), under the same numbers. The owner decided 1, 9, 10, 12, 16 and 19 on 2026-12-23, and 27 to 31 on 2026-12-24, each as written here.

```mermaid
%%{init: {"theme": "base", "themeVariables": {"primaryColor": "#FFFFFF", "primaryBorderColor": "#CED6DF", "primaryTextColor": "#0F1A2B", "lineColor": "#5A6472", "fontSize": "15px"}}}%%
flowchart LR
    files["Template files"] e1@--> compile["Compile, once"]
    compile e2@--> program["Program: html/template with marks"]
    state["State of the app"] e3@--> data["Data"]
    program e4@--> build["Build: html/template runs, a recorder makes the tree"]
    data e5@--> build
    build e6@--> diff["Diff"]
    diff e7@--> encode["Encode"]
    encode e8@--> retain["Retain"]
    program e9@--> first["First page: the same run, without a tree"]
    e1@{ animate: true }
    e2@{ animate: true }
    e3@{ animate: true }
    e4@{ animate: true }
    e5@{ animate: true }
    e6@{ animate: true }
    e7@{ animate: true }
    e8@{ animate: true }
    e9@{ animate: true }
    classDef once fill:#E3EAF2,stroke:#2F5D8A,stroke-width:2px,color:#0F1A2B
    classDef server fill:#FBF1DC,stroke:#A8741A,stroke-width:2px,color:#0F1A2B
    class files,compile,program once
    class state,data,build,diff,encode,retain,first server
```

**Build (Phase B)**

1. `html/template` executes the page one time for each update. Compile puts marks of one byte between the parts of the template. A recorder gets the output, cuts it at the marks and makes the tree. Our evaluator goes (`eval.go`, `escape.go` and ten more files).
2. No code of ours escapes a value, and no code reads a private field of `html/template`.
3. Compile knows the static HTML and the number of slots of each template body. The recorder counts the slots and gives an error when the number is wrong. Two cases with a different number stay until M3b, because they change the messages: a list alone in its body, and a call that passes `.`.
4. `{{break}}`, `{{continue}}` and a loop over a number, a channel or an iterator work in updates. When a row starts with `{{if …}}{{continue}}{{end}}`, Compile puts the mark of the row after it. Thus a skipped row does not start, and the other rows keep their `data-key`. In other locations, the parts after the `{{continue}}` are one slot, which is empty in a skipped row.
5. The fallback that sends the full page goes. The depth of a template that calls itself has the same limit on the page and in an update.
6. The old engine stands in `internal/oldparse` until both give the same JSON. A test hook runs both on the same data, outside the pre-commit hook. The last commit of Phase B deletes the old engine and the test hook, because Phase C removes the map that it reads.

**Compile (Phases B and C)**

7. `New` parses and escapes each template, and returns each error with its file and line. `Handle` finishes the program for the type of the state, one time for each type. All pages share it.
8. Compile cuts the live part one time, on the parse tree, with the rules `a` under [Contract](#new-rules). A document with no `<body>`, or with `<body>` in an action, is an error. A variable that is set before `<body>` and read inside it is an error too.
9. `$` is the state of the page in each template, also in a template that calls itself. `.lvt` works in each place.
10. The name of a field that the state does not have stops `Handle` with the file, the line and the type. Core examines a name only when the Go types show it. The other names give an error when that part runs. A missing key of a map stays empty, as in Go.
11. A called template is still written in place of its call. A call with an empty value still shows nothing. A struct is never empty, as in Go. A call that passes `$` runs also when the state is an empty map.

**Data (Phase C)**

12. The template reads the state itself, and not a map. Thus a method can take an argument, a `json:"-"` field shows its value, and a `json` name does not work. An error or a panic of a method stops the page or the update.
13. A method of the state without arguments runs at most one time for each update. It does not run when no part that runs names it.
14. An HTTP error page shows a fixed text and not the Go error. The server log has the Go error.
15. The toast of lvt gives the same text on each call until the next `Add`. This is in Phase A, because one engine calls it only one time.
16. Core does not add `aria-invalid` to the first page. A form uses `{{.lvt.AriaInvalid "name"}}`, which also works in updates.

**One function (Phase D)**

17. `Page.update` is the only function that makes an update. Actions, pushes, HTTP, `Page.Update` and all tests call it. Its lines are Data, Build, Diff, Encode and Retain.
18. Three types, each with one owner: `parse.Program` is shared and never changes, `Template` is the program with the configuration, and `Page` is one open page of one browser. Retain runs after Encode, which moves this part of design step 9 from M3b.

**The public functions (Phase F)**

19. `New` gets the options `WithFuncs` and `WithParseText`. The methods `Funcs`, `Parse`, `ParseFiles`, `ParseGlob` and `ParseFS` go. `Clone`, `ExecuteUpdates` and `SetUploadRegistry` go in Phase D, because `Page` replaces them. An app with its own connection uses `tmpl.NewPage()` and `page.Update(w, state)`.
20. The handlers that lvt generates use `WithParseFiles`, and call `Handle` one time and not for each request. The login page reads its flash cookies in `Mount`. An lvtpb page is parsed when its route is registered. This is in Phase A, because the check of names in `Handle` must not run in a request.

**The record (Phase E)**

21. Each slot gets its source, its file and its line from Compile. The log starts a slot with them, for example `page.tmpl:2 {{range .Todos}} in <ul>`. `Slot.Name`, which a person wrote, goes.
22. The check of Build compares the HTML of the tree with the text that `html/template` wrote in the same run. It runs in core's tests and when the log or the tool is on. It proves the recorder, because values and escaping come from one engine. The verdict "The page is correct" of M2 compares with the same text, and never with the tree. The space that a skipped row wrote is not part of the text.
23. Compile records its rules one time for each template: `a`, `b` and `f`. Data has the rules `d1` to `d3`. The record has the names that the template read, and never calls a method.
24. The tool shows a template file at the line of a slot, through `GET /templates/{name}`. The answer of the recorder has the rules of Compile too.

**Process**

25. Each commit and each suite runs in its own systemd scope with a memory limit. The fuzz seed `{{range 5555555555555555}}` goes before the new engine arrives, because the new engine can execute it.
26. A bug that the new check finds is repaired in the same phase, unless a later milestone owns it.

**After the review of the end (2026-12-24)**

27. M3b comes next, and all work stays local. Phase G lands core first, and lvt on the same day.
28. `handleHTTP` makes one copy of the request for all its contexts. The copy has no body and no form values. Then the baseline of `bench_gate.py` is saved again.
29. A place in a record is `Place{File, Line}`: `Slot.Place`, `Slot.Calls` and the new `Decision.Place` for the rules of Compile. The log, the text and the page of the tool show `page.tmpl:2` as before.
30. The metrics `livetemplate_build_duration_seconds` and `livetemplate_fingerprint_mismatches_total` go, and the structure hash of a page goes with them. The hash of the shape of a row stays.
31. Rule `f0` looks only at the files of the page. `WithParseFS` with `WithParseFiles` is an error. A CI job runs all tests on the newest Go, release candidates included.

## What a developer sees

```go
tmpl, err := livetemplate.New("page",
	livetemplate.WithParseFiles("page.tmpl", "row.tmpl"),
	livetemplate.WithFuncs(template.FuncMap{"money": money}))
```

```html
{{with $.KeyHint "toggleFiles"}} ({{.}}){{end}}
{{range .Rows}}{{if .Hidden}}{{continue}}{{end}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}
```

```text
livetemplate.New("page"): templates/page.tmpl:7: no template has the name "crad"
update 2: add, 133 bytes
  The page is correct.
  page.tmpl:2 {{range .Todos}} in <ul>: 48 bytes
    l3 sent: add the row
```

## Files to modify

The number in brackets is the decision. The letter is the phase. The code of the trials, their 175, 29 and 7 cases and the reports are in `.worktrees/m3a-trials/`, which git ignores. Delete that folder at the end of Phase E.

**livetemplate**
- B: `internal/parse/program.go`, `recorder.go`, `region.go`, `inline.go`, `list.go`, `visit.go` (1, 3, 4, 7, 8, 11). `keys.go` (4). `template.go`, `validate.go` (7).
- B, these go (1, 2, 5): `api.go`, `conditional.go`, `escape.go`, `eval.go`, `fast_escape.go`, `field.go`, `helpers.go`, `invoke.go`, `range.go`, `vars.go`, `walker.go`, `with.go` in `internal/parse`. Also `internal/build/html_segmentation.go`, `internal/render`, `internal/compat`, `build.Context` and the part of `internal/build/wrapper.go` that put the wrapper into HTML. The names that tests call stay until D as short functions in a test file.
- C: `internal/parse/bind.go`, `names.go`, `errors.go` (9, 10). `internal/context/data.go` (12, 13), where the type `Data` replaces the map. `internal/parse/refs.go`, `internal/build/aria_inject.go` and `FindBodyNode` in `internal/build/wrapper.go` go (12, 16). `mount.go` (14).
- D: `page.go` (new?) (17, 18), `template.go`, `mount.go`, `internal/session/registry.go` (18, 19). About 25 test files that call a stage directly (17). Functions that only tests call (18): these went: `Clone`, `UnmarshalJSON` and `FromMap` of `TreeNode`, `GetItemKey`, `GenerateItemHash`, `MarshalValue`, `PrepareUpdate`, `SerializeUpdate`, `PrepareAndSerialize`, `RegistryAccessor`, `SerializeUploadStartResponse` and `SerializeUploadCompleteResponse`. `ParsePrometheusMetrics` is now in `internal/testutil`. `deadcode` found them with a `main` that calls each public function.
- E: `inspect_record.go`, `inspect_verdict.go`, `inspect/contract.go`, `text.go`, `log.go`, `handler.go`, `page.htm`, `inspect/exampleapp/data/answers.json` (21 to 24).
- F: `config.go` (19), and about 400 test lines that call `Parse`.
- Each of B, C and D: `inspect/stages.json` and its tests, when a rule or a function goes. `TestCodeLocationsExist` and `TestRulesReached` fail without this.
- Tests, A: `parity_table_test.go`, `template_corpus_test.go`, `testdata/templates/` (new?), `testdata/fuzz/FuzzParseTemplateToTree` (25), `fuzz_diff_test.go`, `fuzz_ts_oracle_test.go`.
- Docs, F: `docs/guides/new-contributor-walkthrough.md`, `docs/guides/ephemeral-components.md` (15), `docs/guides/OBSERVABILITY.md`, `docs/design/ARCHITECTURE.md`, `docs/design/CODE_STRUCTURE.md`, `docs/design/update-flow-details.md`, `docs/references/template-support-matrix.md`, `docs/references/controller-pattern.md`, `docs/performance/`, `CLAUDE.md`, `CONTRIBUTING.md`, `docs/README.md`, `CHANGELOG.md`.

**lvt**
- A: `components/toast/` (15). `internal/kits/system/`, `internal/generator/parent_injector.go`, `lvtpb/register.go` (20).
- C: `components/toast/templates/container.tmpl` gets a `data-key`: see Learn of Phase C. `embedded_template.tmpl.tmpl` in both kits reads its own section and not `$` (9). The kits write `aria-invalid` themselves, and `tickets.tmpl` has no field that can have an error.
- B: `components/datatable`, `breadcrumbs`, `timeline` (1), one test each. `e2e/escaping_test.go` (4), which uses `{{break}}` to get the fallback.
- D: about 50 test lines that call `ExecuteUpdates` (19). E: the skill `debug-rendering` with its test (21).
- F: `commands/parse.go`, `docs/guides/lvt-cli-guide.md` (19). `internal/generator/templates/` goes, because no code reads it. M1b can delete it first.

**docs**
- C: `examples/patterns/templates/forms/preserve-inputs.tmpl` and `examples/upload-limits/upload.tmpl` get the helper of decision 16.
- D: `examples/update-readout/controller.go` (19). F: `examples/patterns/handler.go`, `redacted-form`, `upload-modes`, `upload-autoupload`, `content/getting-started/install.md` (19). `content/reference/`, `content/guides/read-an-update.md` (4, 10, 12, 21).

**handcar and tinkerdown**, in Phase G: the lists under [Phase G](#acceptance-criteria).

## Assumptions to verify before building

- [x] High, B. `text/template` writes the bytes of a text node itself, without a copy. Compile runs a probe: a small page whose HTML and values are known. If one differs, the program does not start. It ran on Go 1.26.1 and 1.27.
- [x] High, A. The login page of a generated app can read and clear its flash cookies in `Mount`. Nobody tried it, and `Mount` also runs for a POST and for each WebSocket. Try it first, with the message after the page load and after the WebSocket connects. If it fails, this one handler makes a second program at its start for a page with a message, and keeps one `Handle` call for each program.
- [x] High, B. This engine works with the cut and the inlining on the parse tree. The trials had them only with another engine, and the last trial cut the text. Do this first in Phase B, with the 29 cases. If it fails, stop and ask the owner: cutting the text loses the file and the line of an error, and the green line `slot names`.
- [x] High, B. No template of the apps calls itself inside an attribute, a script or a title. Such a call becomes one text. A search of all repos on 2026-12-23 found three templates that call themselves: the trees of files in handcar, in the docs example and in a test of lvt. Each call is between tags.
- [x] High, C. No method that a template names needs more than one call. A script looked at each method that a template of an app names, in all repos, for a change of its own value, a counter or the time. It found only the toast, which Phase A repaired.
- [x] Medium, C. The check of names can read the template before core rewrites `$` and `.lvt`. It ran only as a separate program, and not in `Handle`. Go's error text has the rewritten name (`$.State.Titel`), so core must write the original name.
- [x] Medium, E. The source and the place of a slot can come from the shape of its body. The trials had this only with two other engines. An empty list needs no static HTML of its own: the recorder keeps the action that made each list.
- [x] Medium, D. The tests of handcar and lvt that call `Execute` and then `ExecuteUpdates` need only the full tree. There are 2 calls in handcar and 55 in lvt. Each test now makes a page and gives it the first state. Its golden files did not change.
- [ ] Low, each phase. `git log m3a..origin/main` is empty in each repo after the rebase that starts the phase.

## Acceptance criteria

**Phase A: the tests first**
- **Audit:** each new test runs on today's engine, and the commit names each case that fails there. The root tests take 186 of the 300 seconds of the hook, so the corpus and the run with two engines get their own command in CI.
- [x] `/simplify` on the diff.
- [x] `TestParityTable` (new) has the 175 cases of the trial. Each case compares the page of `html/template`, the first tree and an update. The 51 cases that today's engine fails are marked, and a marked case that passes is an error. Ten cases differ from Go because of the decisions 9 and 11, so they have their own expected values.
- [x] `TestTemplateCorpus` (new) reads copies of the templates of lvt, of the docs examples and of core in `testdata/templates/`: 155 files, which make 154 pages. The test makes 12 values of data for each page from the names in it, and at least 6 of them must make the page. The HTML of the tree must be the whole live part of the page of `html/template`. The test fails when a file is not there. Today's engine fails four pages, and they are marked.
- [x] `TestRangeOperationGranularity` and `TestSpecificationCompliance/range_insert_granular` use names that exist, and fail when an operation is wrong. Before this phase, both ignored an error and tested nothing.
- [x] `ls testdata/fuzz/FuzzParseTemplateToTree` does not show the seed of decision 25.
- [x] `TestPendingJSONSameText` (new, in lvt): three calls give one text, and `Add` starts a new one.
- [x] `TestGeneratedAppKeepsState` (new, in lvt): a generated app counts 1, 2, 3 in three requests, and does not have more goroutines after 50 requests. A wrong password shows its message one time on the login page. `TestBrokenPageStopsRegister` (new, in lvtpb) stops at the route.
- [x] `TestAnswersMatchRecording`: the value of Data has `Title` and `Todos`, and not `Next`, which the template never reads. `TestContract` still shows 23 green lines.
- **Learn:**
  - The first form of `TestTemplateCorpus` passed with an empty tree, because it only searched for the HTML in the page. A test that compares needs a trial with a planted fault.
  - `New("page")` shows a template that has the name `page`, so the layout of the 24 pages of lvtpb was not in the test. The test now uses a name that no file has.
  - `New` without a source finds each `.tmpl` file under its folder. So the copies have the extra ending `.txt`.
  - Made data has no methods. In the copies of the components, `or` stands for 26 method calls that have arguments.
  - A file that has only `{{define}}` shows a random template, and the updates of three components of lvt do not get their functions. Phase B repairs both.

**Phase B: one engine**
- [x] `/simplify` on the diff.
- [x] `TestParityTable` passes, and `TestTemplateCorpus` passes. 13 cases stay marked for Phase C, because they need the state itself.
- [x] `TestWireFixtures` passes with no changed file. The hook of decision 6 finds only differences that are in [Messages that change](#messages-that-change), in the root suite, in the corpus and in `LIVETEMPLATE_ORACLE_REQUIRED=1 go test -run TestFuzzUpdateParity -rapid.checks=2500`. The commit that deletes the old engine has the counts. They are from before the repairs of the last search for faults, and the two engines did not run together again after them.
- [x] `TestFuzzUpdateParity` also draws `{{break}}`, `{{continue}}`, loops over a number and an iterator, and `{{with $x := …}}`.
- [x] `TestMarkValues` (new): a value that is equal to a mark, an empty value and a value of 128 KB are correct in each kind of slot.
- [x] `TestSlotCount` (new): a body with one mark too few or too many gives an error and no tree. `TestSkippedRowKeepsKeys` (new) has the seven forms of the trial. An update of one row sends only that row, and a skipped row is in no message. `TestDepthLimit` (new): the page and the update stop at the same depth.
- [x] `TestLivePart` (new) has the 29 cases of the trial, with the rule for each. It covers a page with no `</body>`, a script in an `{{if}}` and `<html` in a string.
- [x] `TestVerdictReadsTheText` (new): a recorder that loses one value makes the page `wrong`. It fails when the verdict reads the tree.
- [x] `TestNewReportsEachError` (new): an unknown function, a template that is not there, branches that end at different places, a document with no `<body>`, and a variable from before `<body>`. Each error has a file and a line, and `Validate` gives the same line.
- [x] `TestComponentFuncs` (new, in lvt): one changed item of a data table, of breadcrumbs and of a timeline sends less than 1 KB. Today the data table sends 17,222 bytes.
- [x] `TestDefineOnlyPage` (new): a page file that has only `{{define}}` shows its first template, 50 times of 50, with components too. Today it shows a random one.
- [x] `git grep -nE 'CreateHTMLStructureBasedTree|ShouldIncludeStatics|oldparse' -- '*.go'` and `git grep -n '"unsafe"' -- internal/parse` find nothing.
- **Learn:**
  - The two engines ran on the same data until the last commit. `TestFuzzUpdateParity` then found a bug in the client: the page stopped when the only row of a list moved to the next list in the same element. The released client has it too. The repair is on the client branch `fix-row-gap`.
  - `TestSlotCount` found that a row with one value too few got an empty value and no error. Now only a body with a `{{break}}` or a `{{continue}}` can be short.
  - Inside an attribute, a script or a title, `html/template` uses its own copy of a template that calls itself. Our limit of the depth does not see that copy. Go's own limit stops the page and the update.
  - `html/template` prints the address of a pointer. So the corpus test hides addresses.
  - The suite in `e2e/inspect` is a module of its own, and it needs `LVT_CLIENT_BUNDLE`.
  - A second agent that only searched for faults found 15 of them after all suites passed. Seven were new. The random test missed them, because it draws no open tags, no comments and no title. Each repaired fault has a test.
  - `m2` shows the first of two files when no file has a `{{define}}`. The plan had only the rule for files with a `{{define}}`, so the engine showed the last file. The review of a changed comment found it. The rule f0 and a test now keep what `m2` does.
  - A test program that has `GOWORK` in its environment gives it to the apps that it builds. Build the test with the workspace, and run it with `GOWORK=off`.

**Phase C: the state itself**
- [x] `/simplify` on the diff.
- [x] `TestPageAndUpdateReadTheSame` (new): 87 templates with a pointer, a nil pointer, a struct, a map, an empty map, a slice, a number and nil as state. The page and the update agree, and both agree with `html/template` where it can execute the template.
- [x] `TestStateMethodRunsOnce` (new): a method that 1,000 rows name runs one time on the first page and one time in an update. In a hidden branch it runs zero times. A method with an argument works on both.
- [x] `TestStateErrorStopsTheUpdate` (new): an error, a panic and a nil pointer give no message and keep the server copy. The next good update has all changes. The HTTP answer does not have the text of the error.
- [x] `TestHandleReportsMissingName` (new): a wrong name in a hidden branch, a `json` name with a hint, and a name behind `any`, which passes. The text has the name that the developer wrote. A state type without methods is examined too.
- [x] `TestDollarIsThePage` (new) covers a called template and one that calls itself. `TestNoOtherDollar` (new): a template that gives `$` another value stops at `New`. `TestFuncsWhileAPageRuns` (new, with `-race`). `TestOneProgramForEachType` (new): 50 requests that each call `Handle` compile one time, with `-race`.
- [x] `TestAriaInvalidHelper` (new): `{{.lvt.AriaInvalid "name"}}` gives the attribute on the page and in an update, and core adds none by itself.
- [x] handcar's root package passes in a scratch copy on core `m3a`, with its goldens. An update of its 1,000-line diff has at most 475,000 allocations. It has 440,565, and it had 781,348 at the end of Phase A. The time went from 156 ms to 105 ms.
- **Learn:**
  - The new toast of Phase A showed each toast two times when a dialog opened before it on the page. The browser library pairs elements without a key by position, so it made a new element, and the client showed the old text again. The docs example `todos` found it. Phase A ran only the suites of lvt. From now on, a change in lvt's components also runs the docs examples.
  - `Handle` first compiled the page for a pointer to the state, but each update reads a copy of the state. For a struct both have the same type. For a map or a number they differ, and `TestHandleOfOtherStates` covers this.
  - The check of names found a real bug in lvt. The edit form of an embedded resource never opened, because its template used `$` for the argument of the call, and `$` is the page. No error showed it. The browser test now edits a comment.
  - The search for faults found seven more after all suites passed, and each repaired one has a test. `Handle` refused `{{with 0 | index .Rows}}`. A method ran for each row after `{{$root := .}}`. `Funcs` during a first page could stop the process. The random test drew none of these, so `TestFuzzVariables` (new) draws variables, brackets and scopes.
  - A template that calls itself took 36 more allocations for each row, because each name in it asked for the value of the call again. Now it asks one time. `BenchmarkRecursiveUpdate` has 14,631 allocations, and Phase A had 20,591.
  - A new parse node without a file gives an error with a wrong line. So Compile copies each new node from a small text that it adds to the file of the call.

**Phase D: one function**
- [x] `/simplify` on the diff.
- [x] `TestUpdateIsTheOnlyPath` (new): an action, a push, an HTTP post and `Page.Update` give the same tree for the same states. `git grep -nE '\b(ParseTemplateToTree|executeUpdates|generateDiffBasedTree)\(' -- '*.go'` finds nothing.
- [x] `TestPagesShareNothing` (new, with `-race`): two pages of one template get only their own changes. `TestExecuteKeepsNothing` (new): a page load between two updates changes no byte. `TestParseKeepsOpenPages` (new): `Parse` does not change an open page.
- [x] `TestIdlePageKeepsNoRows` (new): after the first update of 1,000 rows, the server copy has no rows. The trial went from 236 KB to 24 KB for each open page, probably without the text of the keys. Measured again on 2026-12-24, with that text: 221 KB and 38 KB.
- [x] `TestInspectServerLines` shows the same rules and reasons as at the end of Phase C, without the rule p5, which cannot occur. The rule p1 went with the fallback in Phase B.
- [x] `deadcode` finds no function in production code that only tests call, except the two test hooks in `pubsub/redis.go`.
- [x] No benchmark is slower than at the end of Phase C, in ten rounds in turns. A page load has 18 allocations and had 27. A small update has 29 and had 31. `BenchmarkRecursiveUpdate` has 14,687 and had 14,631, because the first message now also makes the short form of the server copy. `testdata/wire` did not change. The suites of lvt, the docs examples and the root package of handcar pass.
- **Learn:**
  - A function of `OnRecord` can make a recorded update itself. The old update closed its record while it held the lock of the page, so the two waited for each other. Now `update` closes the record after the lock.
  - Old tests of the message format could not fail. They looked for a Go type that decoded JSON never has, or read golden files without a call of the library. `TestSpecificationCompliance` and `TestBranchChanges` now compare each message exactly. `TestLiveHandler_MetricsMoveOnRealTraffic` compares exact numbers too.
  - A planted fault in `compare.go` failed 61 of 859 tests before the tests moved to `Page`. After this phase it fails 63 of 839. Each test that no longer fails went, or got another name.
  - The allocation gate selects its critical benchmarks by name. The new names `BenchmarkPage_Update` and `BenchmarkPageUpdate` were not in its pattern, nor in that of `make bench-quick`. Both patterns have them now.
  - The review of the diff found an open page that followed a later `Parse`. The browser then got values in the wrong places. A page now keeps the program that it started with. A race of an Async call and a push over Redis was older. `TestPushDuringAsync` finds it with `-race`.
  - The review also found four costs, and this phase leaves them. One metric needs a hash of the page. Two other metrics are now always equal. Each message becomes JSON two times. Diff and Retain both compute the hash of a changed row.

**Phase E: names, rules and the check**
- [x] `/simplify` on the diff.
- [x] `TestContract` shows green: `data: value`, `data: rules d`, `build: check`, `slot names`. It prints 27 green and 25 red lines. `Milestones()` has M3a with `Done: true`.
- [x] `TestAnswersMatchRecording`: each slot has `ID`, `Source` and `Place`, also `2[].0` to `2[].3` in the updates 1 to 4.
- [x] `TestRecordCallsNoMethod` (new): the log on or off, a method of the state runs the same number of times.
- [x] `TestToolShowsTemplate` (new, in Chrome): a click on a slot opens `page.tmpl` at its line, on a screen of 390 pixels too.
- [x] `TestPlaces` (new) has a page of three files, with a slot in a row, in an `{{else}}`, in a called template and in a component. Each slot has the correct file and line, also after an HTML comment of several lines.
- [x] `TestCheckFindsAPlantedBug` (new): static HTML that lost a space makes the check of Build red, and names the slot.
- [x] `TestCompileRules` (new): one template for each rule of the lists `a`, `b` and `f`. It compares each rule, with the file and the function of its code, with `inspect/stages.json`. `TestSlotsOfLists` (new) has the names in lists without rows, in `{{else}}` and after a `{{break}}`. `TestInspectRandomUpdates` drew 6,000 templates: each decision of Diff finds a slot with a source and a place, and the check of Build is OK.
- [x] With the option off, no update benchmark is slower than at the end of Phase D, in ten rounds in turns. The allocations and the bytes of an update are the same.
- [x] `TestLogHoldsNoPageText` and `TestInspectPrivate` pass with the new text. `TestDebugRenderingSkill` in lvt passes. The browser and HTTP suites of lvt and lvtpb and the docs examples pass too.
- **Learn:**
  - The first recorder wrote the path of each slot while it made the tree. A list can take the place of the block around it, so the recorder needed an exception for each such case. Now it keeps the body of each node and the action of each list, and one walk of the finished tree gives all names.
  - Two rows with different branches put two actions in one slot. A record then has two slots with one ID, and the log joins the names with "or".
  - A page keeps the program that it starts with, and the random test called `NewPage` before `Parse`. The new names showed it: the test had examined the empty default template and not the random one.
  - The review of the diff found that the page of the tool looked for a heading and one list, as the example app has them. It now takes the values of each slot from the record. The views of a passed check in Patch, Merge and Render still read `li[data-key]`, and M4 replaces them.
  - The review also found that a record held each value of the state in full, with no limit. A value of more than 64 KB now shows only its size.
  - Two templates with one name in one recorder share one entry of `GET /templates/{name}`. The last one stays.
  - A new release of `sqlc` on 2026-12-23 stopped the Docker build of each new lvt app, because the app named no version of it. lvt v0.15.6 names one, released on 2026-12-23 before the rest of M3a.

**Phase F: public functions, docs, suites**
- [x] `/simplify` on the diff.
- [x] `go doc -all . | grep -cE '\) (Funcs|Parse|ParseFiles|ParseGlob|ParseFS|Clone|ExecuteUpdates|SetUploadRegistry)\('` prints 0.
- [x] The design document has no **Not true today** line under Compile and Data. The walkthrough follows one update through the code, and `TestCodeNamesInDocs` also reads its file and function names.
- [x] The suites of lvt, tinkerdown and the docs site pass on the local pair, with the log off and with `LVT_INSPECT=json`. tinkerdown and handcar need a scratch branch for the new functions. No page is `wrong` except `upload-limits`, which M2 lists.
  - Each repo ran with the log off and on: lvt with 75 HTTP and 58 browser tests, the docs examples, the docs site with 46 tests, and tinkerdown with 2,042 tests and subtests. `lvtpb` ran with the log off. The browser compared 197 updates in lvt and 246 in the docs site, and all are correct.
  - 14 tests of `lvtpb` and tinkerdown build a program that names the released core. They pass with the local core in its place.
  - The Docker test of core passes, with two servers, Redis and Chrome (`e2e/docker`). No make target and no hook runs it, and one unused line of its image is gone.
  - handcar fails only in `TestRunPage_SocketGate`, which [M1b](m1b.md) repairs. Its HTML goldens did not change.
- [x] Ten rounds in turns on a quiet machine, option off: `m2`, `m3a`, and `m2` again as a control. No update benchmark is slower than the control, also with `GOMAXPROCS=1`. `CompositeUpdate` has at most 88 allocations (96 on `m2`, 83 after Phase D).
  - None of the 48 benchmarks is slower than `m2`. With 8 cores, 46 are faster and two show no clear difference. With 1 core, all are faster. Most updates take 15 to 40% less time. The control differs from `m2` by at most 6%.
  - `CompositeUpdate` has 83 allocations.
- [x] `scripts/bench_gate.py` prints `status=pass` for a second run against the new baseline: 170 rows on 2026-12-24. This shows that the numbers are stable, not that nothing got slower.
- [x] The old baseline (its rows are from 2026-07-30 to 2026-12-23) against the new one, 102 rows with the same name: one warning, `Upload_Preview` with 21 allocations and not 19 (+10.5%). M3a did not add it: when the benchmark runs alone, it gives 20 on `m2` and 20 on `m3a`. The full run gives 21. All benchmarks that are missing in the new file are no longer in the code.
- **Learn:**
  - The review of the diff found a real fault. Discovery looked for the caller of `New` by a count of the calls between them, and Phase F put one more call there. `New` then searched the folder of the library and not of the app. No test in core could see it, because the tests are in the folder of the library. `New` now finds its caller, and `TestNewFindsTemplatesBesideCaller` calls it from another package.
  - The new test of the search order found an older fault. If the folder of the source is not on the machine, such as in a container, `New` gave an error and did not try `./templates`. The released core has this fault. It is repaired here.
  - The old walkthrough showed a form of message that core never sent. `TestWalkthroughMessages` now makes each message of the walkthrough with its template. `TestCodeNamesInDocs` replaces `TestCodeLocationsExist`. It reads the names of files and functions in four documents, and `CODE_STRUCTURE.md` must list each Go file.
  - Two documents described the old HTML fallback, and nothing else. Both are gone.
  - The functions of an app did not work with auto-discovery before. With options, one rule covers all sources of a page.
  - `Validate` had an option type of its own, and could not get the functions of an app. It now takes the options of `New`.
  - `BenchmarkRecursiveRender`, `BenchmarkRecursiveUpdate` and `BenchmarkSpecificationCompliance` measured only a part of an update on `m2`, and all of it here. `RecursiveRender` looked 1.9 times slower for this reason. The comparison used a copy of the `m2` tests that does the same work.
  - Most of the extra allocations of an upload come from `Context.ConnectRequest` (#600). One upload copies its request three times, with 18 allocations, also if the app never asks for it.
  - Go 1.27 prints a node with the delimiters of its own parse. Compile copies nodes from a text with private delimiters, so `Program.Text` had them. `New` reads the form fields and the action names from this text. No released core has the fault. The tests found it when they ran on Go 1.27.5 for the first time, and `composedText` repairs it.
  - Only a metric read the structure hash of the page. The hash had 20 tests and 7 benchmarks of its own.
  - The review of these changes found that `exampleapp.Compiled` is a copy by hand, and that no test compared it with Compile. `TestCompiledExample` does it now.
  - For the new functions, tinkerdown gets 6 lines and loses 11, with a file system in memory. handcar changes only in two test files.

**Phase G: land it.** It starts when the owner says that work goes to GitHub again. M0b, M1, M2 and M1b must be in main first. Then these repos move to the new release:
- [ ] A new app of the released lvt still compiles after the release of core. Three ways bring the new core into such an app, and its generated pages call `Clone` and `ParseFiles`:
  - The kits `single` and `simple` have `livetemplate latest` in `go.mod.tmpl`. Only the pages of `lvt gen resource`, `view` and `auth` call the two functions, so an app of `simple` still compiles.
  - `lvt gen auth` runs `go get github.com/livetemplate/lvt@latest`, and that lvt names a version of core. So an app of the kit `multi` gets the new core after the next release of lvt, and not after the release of core. An older app gets it in the same way.
  - `go mod tidy` takes the latest `lvt/testing` and `lvt/components` for a generated app.

  The owner decided the order (27): first core, then lvt on the same day. The new lvt writes its own version and the version of core at these three places. The pages of lvt v0.15.6 do not compile with the new core, until the user updates lvt.
- [ ] The job `next-go` in `.github/workflows/test.yml` passes on GitHub. On 2026-12-24, `go test ./...` of core passes on this computer with Go 1.27.5 and 1.28rc1. The browser tests in `e2e/inspect` ran only with Go 1.26.
- [ ] lvt and docs: `go.mod` names the new release. Until then, the tests of lvt with the tags `browser` and `http`, `lvtpb` and the docs example `update-readout` compile only with the local core.
- [ ] handcar: `grep -rn 'index \$.KeyHint' templates` finds nothing, the five early returns are gone, and no HTML golden changed. `tmpl_render_golden_test.go` and `tmpl_update_test.go` make their updates with `NewPage`.
- [ ] tinkerdown: `grep -n 'getComponentFuncs' internal/server/websocket.go` finds nothing. 10 connections compile a block one time. A broken block shows its error on the page. The two calls of `ExecuteUpdates` in that file use a `Page`.

## Constraints

- No push, no pull request, no CI and no release before Phase G. The branches `m0b`, `m1` and `m2` stay as they are.
- A message changes only for a template in [Messages that change](#messages-that-change). The files of `testdata/wire` do not change.
- No update is slower than on `m2`, and no update allocates more.
- `New` returns errors. Only `Handle` can panic, because it returns no error.
- One browser suite at a time, and no heavy work while a hook or a benchmark runs.
- No text for the public repos has a private path, host name or address.

## Known gaps

- A loop over a number such as 5,000,000,000 can fill the memory, as in `html/template`. Core sets no limit. The docs tell the developer not to use a number from a user.
- An update reads a channel to its end, so the next update gets an empty list. The docs tell the developer to use a slice.
- `{{.}}` of the full state now also shows the fields with `json:"-"`. The docs warn about it.
- The raw push over Redis (`PublishGlobal`, `PublishToGroup`, `PublishToUser`) updates a page from another goroutine, and with a JSON map in place of the state. No app uses it. `Page` keeps its lock for it until M3b. Two such pushes at the same time can arrive in the wrong order, as before, because the lock ends before the message is in the queue.
- A row that `{{continue}}` ends inside an open tag gives an update that differs from the page. The template has an open tag with no end, and nothing reports it. Core cannot know which tags the browser closes.
- A `{{define}}` that is only JavaScript or only the text of an attribute loses the text between `<!--` and `-->`. Core removes comments before it knows where a template is called.
- The space around a row that `{{continue}}` skips is on the page and not in the update (decision 22). Between inline elements a user can see it: `A B` on the page is `AB` after an update.
- A `<title>` in a string of a script is no title, but only if the script has no action before the string.
- `WithStaticPage` has no limit for a template that calls itself, other than the limit of Go.
- A template that calls itself and gets the full state as its argument runs a method of `.` again in each call. `$.List` in it runs one time.
- The check of names passes a method with a pointer receiver on a value that Go cannot change, such as a row of a map. The page then stops with Go's error, as before.
- `Handle` refuses a shared template that asks for the type of its value, such as `{{if eq (typ .) "app.User"}}{{.Name}}{{end}}`, when a call gives it another type. Go shows such a page, because it reads the name only for the correct type. No app has one.
- A state method that gives a `reflect.Value`, and a function that takes one for `.`, do not get the same value as in Go.
- Over HTTP, all tabs of one session share one server copy. M5 owns this.
- Two slots can have one `ID`, when the rows of a list show different parts of the template. `Slot.Source` starts with `after` for the slot that holds the rest of a row, after an action that can end the row.
- Five packages write or read the path of a slot (`2["3"].1`), each with its own code. M3b, which changes the forms of a list in a message, can give it one owner.
- The boxes for Build, Retain and Merge in the tool show only the first list of a page. M4 replaces these views.
- A component library can have files only from an `embed.FS`, but a page can have them from each `fs.FS`.
- lvt has its own list of the functions of core, in `internal/corefuncs`. A new function of core is an error in `lvt parse` until this list has it.
- 13 docs examples copy their templates to the disk before `New`. `WithParseFS` makes this unnecessary.
- `LVT_INSPECT` makes the values of the state as JSON, and the log does not use them. This costs time only when the log is on.

## Contract

```go
type Data struct { State any; Lvt *TemplateContext }       // what a template reads
func (d *Data) Call(name string) (reflect.Value, error)   // a method of the state, once for each update
func (d *Data) CallFor(name, field string) (reflect.Value, error) // the same, for a name of a value that can be nil

func (p *Program) Write(w io.Writer, data *Data) error           // the first page, no tree
func (p *Program) Update(data *Data, record bool) (Output, error) // the tree and the title; for a record also the page and the slots

func (t *Template) NewPage() *Page
func (p *Page) Update(w io.Writer, state any, messages ...map[string]string) error

type Place struct { File string; Line int }
type Slot struct { ID, Source string; Place Place; Calls []Place } // "2[].1", "{{.Text}}"
type Check struct { OK bool; At string; Got, Want json.RawMessage; Follows string } // At: the slot of the first difference
```

In `Program`, `.lvt` becomes `$.Lvt`, `$` becomes `$.State`, and a method of the state becomes `($.Call "Name")`. The developer sees the original text in each error, log line and slot.

### New rules

| Rule | When | Then |
|---|---|---|
| a0 | `WithStaticPage` | no live part and no updates |
| a1 | the text has no doctype, `<html>`, `<head>` or `<body>` | all of it is live |
| a2 | the text has a `<body>` | its content is live, up to the scripts at its end. With no `</body>`, up to `</html>` or the end of the text |
| b1 | the template can call itself | keep the call |
| b2 | the call passes a value other than `.` or `$` | an empty value shows nothing |
| b3 | none of these | write the body in place of the call |
| f0 | no page file has a `{{define}}` | the first page file with text is the page |
| f1 | a file has a `{{define}}`, and a page file has text outside it | the last such page file is the page |
| f2 | no page file has such text | the first `{{define}}` of the page files is the page |
| d1 | there is no state, or a nil pointer | use an empty one |
| d2 | the state is a struct and not a pointer | copy it, so that its pointer methods work |
| d3 | none of these | read the state itself |

### Messages that change

For all other templates, each message is the same, byte for byte.

| Template | Today | After M3a |
|---|---|---|
| `{{with .S}}` or a call with `.S`, when all fields of the struct are zero | an update shows nothing, the first page shows the body | both show the body |
| `{{break}}`, `{{continue}}`, a loop over a number, a channel or an iterator, `{{if $x := …}}` | the full page on each update, or an error | a normal update |
| a component that uses its own functions | its full HTML on each update | only its changes |
| a pointer method on a row, `eq .X nil`, an inner variable with the name of an outer one | an update shows a wrong value | the value of the first page |
| `json:"-"` fields, and `.lvt` in a loop, a `{{with}}` or a called template | empty, or an error | the value |
| a template that calls itself in an attribute, a script or a title | a tree in the slot | one text |
| `$` in a template that calls itself | the argument of the call | the state of the page |
| a name that a struct does not have, or a method of the state with an error | an empty place | no message, and an error |
| `{{index . "X"}}`, `{{len .}}` or `{{range .}}` on a state that is a struct | works, because the state was a map | an error, as in Go |
| `<body>` with no `</body>`, `<body>` with no doctype, or `<html` in a string | no updates, or the live part at a wrong location | updates, with the live part from the rules `a` |
| `{{print (.P).Name}}`, `{{index .S 1}}`, `{{lt 1 .U64}}`, or `{{with $x = 2}}` | an error, or a wrong value in an update | the value of the first page |
| two variables whose names differ only by the character ʹ | a wrong value on the page too | the correct value |
| an SVG with a `<title>` | its text can become the title of the page | only the title in `<head>` counts |
| a block that starts in one HTML comment and ends in another, or an `{{else}}` alone in a comment | the condition is lost, and the content always shows | the app does not start |
| `<!--` in a `<script>` or `<textarea>` whose tag has an action, or an HTML comment beside `{{-` | text is lost | the page of `html/template` |
| `<body` or `<head` with an action directly after the name | no wrapper, or the wrapper at a wrong location | the live part from the rules `a` |
| a second `<title>` in the head, for example in an `{{else}}` or in a string of a script | a wrong title in an update | the title that the browser shows |
| the first of several page files is empty, and no file has a `{{define}}` | an empty page | the first file with text |
| `{{$ := .X}}`, or `$` as the variable of a `{{with}}` or a `{{range}}` | `$` is the new value | the app does not start, with a clear message |
| `{{template "a" $y := .X}}` | the app does not start | the app does not start, with a clear message |
| a loop over a map with keys of different types | our sequence | the sequence of Go |
| a template that calls itself more than 128 times | the page loads and has no updates | an error on the page too |

## Risks you would act on

- **High: an app stops on an error that was an empty place before.** Act: the check of names in `Handle`, the search of all apps, and the owner's answer to decision 10.
- **High: a new Go version changes how `text/template` writes.** Act: the probe in Compile stops the app at the start, and the CI job `next-go` runs all tests on the newest Go.
- **Medium: a long list builds on one core now.** Rows were built in parallel from 256 rows. The trial was faster on all pages, for example 94 ms and not 109 ms for 10,000 rows. Act: the benchmark of Phase F, and stop for the owner if one page is slower. Result: no page is slower. With 8 cores, a chat of 10,000 messages takes 82 ms and took 108 ms, and `WideTableAction` takes 11.2 ms and took 15.0 ms. A chat of 1,000 messages takes 10.8 ms and took 14.0 ms. A document of 100 files with 500 lines takes 430 ms and took 514 ms.
- **Medium: `New` and the first `Handle` compile.** With handcar's templates, `New` takes 315 ms and took 238 ms, and `New` with `Handle` takes 420 ms and took 229 ms. `m2` did a part of this work at the first update. From the start to the second update, handcar takes 450 ms and took 388 ms. This happens one time, when the app starts. Act: `TestOneProgramForEachType`.
- **Medium: four branches stand on each other, and main moves.** Act: rebase at the start of each phase, and ask the owner about a release at the end of M3a.

## Alternatives

1. alternative: our evaluator, with the missing parts added. because: it differs from `html/template` in more than 30 kinds of template, and each new one is a bug. alternative: `text/template` with our escape functions. because: it is 2 to 10% faster on handcar's pages, but it reads private fields of Go and keeps a copy of the escape functions. Such code made the security bug that v0.39.9 fixed. On three pages of handcar, the chosen engine takes 14 to 35% less time than today. On long lists in core's benchmarks, the rejected engine is about 25% faster than the chosen one: 71 against 94 ms for 10,000 rows, where today is 109 ms.
2. alternative: none considered.
3. alternative: fix the two cases here. because: it changes the messages, and M3b ships that with a new client.
4. alternative: an error at the start, as in the brief. because: the engine gives it with about 45 lines, and a rule would need an explanation.
5. alternative: keep it for errors that depend on the data. because: the page and the update now fail for the same data.
6. alternative: replace it in one commit. because: the same method found faults in Phase B of M2.
7. alternative: `New` only parses, and `Handle` finds each error. because: `tinkerdown validate` and tests call only `New`. alternative: compile again for each connection. because: it takes 85 ms for a large page.
8. alternative: guess, as today. because: such a page gets no updates, and nobody sees why. No app has one.
9. alternative: the argument, as in Go. because: handcar reads the page through `$` in many templates. The trial changed 23 calls. alternative: today's two rules. because: no app uses the second one.
10. alternative: an error only when that part runs. because: a wrong name in a hidden part is then found late. alternative: an empty place, as today. because: nobody sees it.
11. alternative: real calls, and Go's rule for an empty value. because: pages of today change, and the messages need new rules. M3b can decide it.
12. alternative: keep the map, and add calls with arguments. because: the map needs its own rules for fields, methods and names, 370 lines. alternative for `json:"-"`: an error at the start, as in the brief. because: the field works, and two features of handcar need it. alternative for `json` names: keep them. because: only tests of core use them. alternative for errors: an empty place and a log line. because: the same error in a nested value stops the page today.
13. alternative: each time, as in Go. because: one update of handcar's 1,000-line diff then has 3.3 million allocations, and has 0.45 million with this decision.
14. alternative: none considered.
15. alternative: count the calls, as today. because: the number of calls depends on the template.
16. alternative: keep it. because: it parses and writes the full page again, and the next update does not have the attribute. A form without the helper loses the attribute when JavaScript is off.
17. alternative: a test that compares the paths. because: 12 functions between the state and the message stay.
18. alternative: keep `Clone`. because: it copies 16 of 25 fields by hand, and a forgotten field was a bug (#503). alternative for Retain: wait for M3b. because: it is the natural sequence of the function, and an open page keeps a tenth of the memory.
19. alternative: keep the methods next to the options. because: each one is a way around the check of `New`, and a program that can change needs a lock.
20. alternative: core repairs the leak. because: `Handle` starts one goroutine for each handler, and it is made for one call.
21. alternative: the source without the place. because: a page can have `{{.Title}}` many times.
22. alternative: a second page from `html/template` in development, as in the brief. because: it has the same engine, so it proves nothing more, and nested methods would run two times. alternative: also in `WithDevMode`. because: that option turns off the origin check, and must not get a second meaning.
23. alternative: rules of Compile in each update. because: they never change after the start.
24. alternative: open an editor. because: the tool can be on another machine.
25. alternative: a request to be careful. because: a trial filled the memory two times on 2026-12-23, and each time the full session stopped.
26. alternative: none considered.
27. alternative: release M0b to M3a now. because: the owner wants no work on GitHub that is not useful yet. alternative: an lvt release with fixed versions before core. because: it is one more release, and lvt has no other users today.
28. alternative: save new numbers and keep three copies. because: the copies cost 13 allocations in each upload, and no app needs them.
29. alternative: one text. because: each reader must cut it, and the type becomes public with the release.
30. alternative: keep both. because: one has the time of another metric, and the other one takes 7% of a small update.
31. alternative: the last file wins with components. because: a component library must not change which file is the page. alternative: only the tests of `internal/parse` in the job. because: the other packages use Go internals too, and the full suite finds more.
