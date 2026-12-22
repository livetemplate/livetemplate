# M0b: the tool with example data, and its list of lines

M0b makes a debug page in core, the root `livetemplate` module, from the [mockup](../mockup/index.htm). `mockup/build.py` makes that file from `mockup/index.src.htm`. The page gets records of updates from an HTTP API. A record holds the data of one update, from the click to the changed page. The owner's short page is [m0b.md](../m0b.md). The brief is the earlier version of this file, at tag v0.39.10.

A line is one row of the contract table, and it names one field of a record. The answer is the value that the field must have. A green line must get all its data from core, equal to the answer. A red line passes with no data or a part of it, and fails with all of it as expected. M0b makes 4 lines green. The milestones M2, M3a, M3b, M4 and M5 of [roadmap.md](roadmap.md) make the other 48 lines green.

The example app is a to-do list. The recorder is a Go test that operates the example app in Chrome through five updates: the first page and four clicks. It saves the WebSocket frames and the page after each update. On v0.39.6, bug [#622](https://github.com/livetemplate/livetemplate/issues/622) sent a wrong page, and #623 repaired it. A fault is the stage and the rule that sent a wrong page.

The switch is the option `WithInspect`, which turns recording on. A producer is core code that writes a part with the source `core`. The judge, `inspect/judge.go`, marks each line green or red. A planted case is a fault that a test puts into core, so that the judge must find it. The scouts were five short trial runs on core v0.39.10.

The goal has two parts. A person opens one page and sees the records that main of core makes on that day. A test marks each line green or red. Success is `TestContract` in CI, with 4 green lines and 48 red lines, and the same page on the always-on dev machine.

## State

Done: the brief, the scouts on 2026-12-21, the owner's answers to seven questions and the owner's approval on 2026-12-22, Phase A (#631), Phases B, C, D and E, on the local branch `m0b`. Open: the merge into main, the first run of `inspect-e2e.yml` in CI, and the required check. Next: M1.

| Phase | What | Waits on | Status |
|---|---|---|---|
| A | The example app, the recorder in Go, and the five updates recorded again on v0.39.10 | nothing | ☑ #631 |
| B | The types, the table of 52 lines, the expected answers, the saved record of #622 | A | ☑ |
| C | The store, the API, the page and the command that starts the example app | B | ☑ CI not run |
| D | The first real data, the switch, `TestContract`, CI, and the speed check | C | ☑ CI not run |
| E | The always-on copy on the dev machine | C | ☑ |

Phase A went into main as #631. From Phase B on, the work stays on the local branch `m0b`, because the owner decided on 2026-12-22 that unfinished work must not load main and CI. The owner says when it goes to main. No message on the wire changes. Thus no client branch is necessary. `cross-repo-test.yml` takes branches with the same name only from lvt and docs.

## Decisions

The brief's decisions of 2026-12-20 stay. M0b is its own step after M0, and the tool is a debug page in core. A copy runs all the time on the dev machine. Docs, lvt, handcar and tinkerdown do not change, and M6 owns the docs page. The owner answered seven questions on 2026-12-22. The first seven decisions record the answers.

- The data of a stage is only in `Stages[id].Data`. The record has no `Message`, `Reply` or `Connection`. A `Catalogue` type holds the stages, the rule lists and the rules, and `GET /contract` gives it. A rule list is the ordered rules of one choice in a stage, for example `l`, the list operations of Diff.
  alternative: keep the record fields of the brief too, and a test that makes sure that both copies agree.
  because: these three fields have no line of their own, and two copies can disagree. The page cannot draw a rule list without its rules.
- The switch is `WithInspect(rec *inspect.Recorder)` on `New`. The recorder is an `http.Handler` that the app mounts on its own mux. M2 adds to this option a callback that gets each record.
  alternative: a `HandleOption`, plus a method on `LiveHandler` as `MetricsHandler` is.
  because: `inspect` then imports no root package. `details/m2.md` also plans one option on `New`.
- The first real data covers the WebSocket sends: the first tree on connect, the reply to an action, and each push through `sendUpdate`. HTTP JSON waits for M2.
  alternative: WebSocket and HTTP JSON.
  because: the example app and `TestContract` use WebSocket. Core keeps no raw body for an HTTP click.
- A browser test builds the command and runs it as a child process on a free port. It keeps the stdout and stderr of the command as the server log, and reads records only through the API. Chrome runs in Docker (`chromedp/headless-shell`) on a free port, as lvt does. Chrome reaches the command at `host.docker.internal`, so in a test the command listens on all interfaces.
  alternative: a local Chrome through `chromedp.NewExecAllocator`. Also: the app in the test process.
  because: the owner chose Chrome in Docker. CI and the dev machine then use the same Chrome image as lvt.
- M0b ships the judge and the two tests that plant a wrong table. Each other planted case comes with the milestone that turns its line green, and the full plan of that milestone lists it.
  alternative: all planted cases in M0b.
  because: in M0b each line that a planted case examines is still red, and a red line passes when its data is missing. `details/m2.md` already has a test that brings #622 back.
- The job of `inspect-e2e.yml` is a required check on main. The owner sets it in GitHub when Phase C lands.
  alternative: a job that only informs.
  because: GitHub then refuses a change that turns a green line red.
- The always-on copy uses client main. The update script builds it with `npm ci && npm run build` in its own clone, and gives the bundle to the command with `--client-bundle`. If a build fails, the old binary stays, the log shows the failure, and the page shows "behind: <commit>".
  alternative: the released client at core's `ClientVersion`. Also: the log only.
  because: the brief asks for main of both repos and their two commits on the page. With the log only, the page shows commits that look current but are not.

- The 52 lines are one fixed table in Go, `inspect/lines.go`. The page and the tests read it.
  alternative: compute the lines from the data, as the mockup's `PARTS` does.
  because: v0.39.10 has the repair of #622, so the new recording has no fault. A list made from the data then has no Fault line, and has only 51 lines.
- Each line has exactly one `Part` (a value with its source, see [Contract](#contract)), and no two lines share one. The brief's `Message` splits: the message bytes go to the value of Encode, and the sizes become `Sizes`. The brief's `Extra` splits into `Unchanged` and `Extra` on the record.
  alternative: the brief's types, where `Message` holds a line of M0b and a line of M2.
  because: one `Source` cannot make one line green and the other red.
- `Stage.Rules` is a map from the id of a rule list to its decisions.
  alternative: a slice, as in the brief.
  because: each of the 23 lines of a rule list finds its list by id. An index into a slice changes when a list is added or removed.
- `Because` must not be empty when `Applied` is false. It can be empty when `Applied` is true. The judge finds a line "as expected" when these are equal: the slot, the rule id, `Applied`, the values, the pages and the code function. The words of a reason can differ, but a rule that did not apply must have one.
  alternative: write a reason for the 7 rules that have none, and keep the brief's rule.
  because: in the example, 8 applied rules have no reason (c4, p2, u1, u2, w2, w4, w5, w6). The lists `l` and `v` (Merge) let each rule apply, and have no rule "None of these".
- `ID` is the key of a record in the store. It comes from one `atomic.Uint64` in package `inspect`, so two handlers in one process never share a number. It counts only when a recorder is on. `Number` is the line "update number", which M2 makes green.
  alternative: one counter for each recorder.
  because: two handlers in one process, each with its own recorder, then both make `/updates/4`.
- The verdict values are `correct`, `wrong` and `too-large`. The page shows "too large".
  alternative: `waste`, as in the mockup's data file `mockup/trace.json`.
  because: the owner's pages say "too large".
- The four lines of M0b, which the mockup marks `since: "today"`, are the values of Click, Send the click, Encode and Send. They hold what the server sees. Click: the action name and its data. Send the click: the bytes that came in and the transport. Encode: the bytes of the message. Send: the bytes that went into the queue of the connection. If the socket fails later, the record does not say so. M5 adds to Click and Send the click the event of the browser, the button text and the connection states.
  alternative: the mockup's full values, with the parts of the browser.
  because: the server cannot see the DOM event, the button text or the connection states of the browser. The brief says that a line with only a part of its value stays red, so with the full values all four lines stay red. The brief also says "the click and the message as the server sees them".
- The recorder moves from `research/mockup-recorder/main.go.txt` to a new Go module, `e2e/inspect`, with `replace github.com/livetemplate/livetemplate => ../..`. The browser tests also live there, with a new workflow `.github/workflows/inspect-e2e.yml`. The recorder adds its `MutationObserver` one time.
  alternative: repair `research/mockup-recorder/gen.py`, and copy `e2e/docker` for the browser tests.
  because: `gen.py` reads and writes paths in another working folder, and it hard-codes each answer to an update index. The old recorder adds the observer again at each step, so a later step records one change more than one time. No workflow runs `e2e/docker`, and its app loads client 0.8.7, older than v0.26.0, the first client that reads the statics table.
- The expected answers come from what the recorder saw in Chrome: the WebSocket frames, the DOM and its own `html/template` page. They never come from the producer that the test examines.
  alternative: none considered.
- The answers that a person writes are in `inspect/exampleapp/data/answers.json`, in the contract types. Each change to an answer is its own commit, with the reason.
  alternative: none considered.
- `bug-622` keeps the v0.39.6 recording. Phase B converts it one time into the contract types. The example app embeds it, saves it with `Recorder.Save`, and shows it as a saved record. It survives a restart. The file is an `inspect.Saved`: the records, and the catalogue of v0.39.6.
  alternative: the records only, with the rules of today.
  because: #623 changed the text of rule `l4`. With the text of today, the page contradicts the reason of the fault.
- A code location names the function, and its URL points to the release tag of the recording. Encode points to `mount.go :: liveHandler.sendUpdate` and `liveHandler.handleWebSocket`, which call `jsonutil.API.Marshal(response)`. It does not point to `renderUpdateTree`, which gives a decoded map, or to `internal/build/types.go :: MarshalJSON`. Rule `l4` reads "The rows that stay changed order", as `internal/diff/range_ops.go :: GenerateRangeDifferentialOperations` does after #623.
  alternative: none considered.
- Package `inspect` is public and imports only the standard library. The example app is `inspect/exampleapp`, and the command is `cmd/inspect-example`. They import the root package, and `inspect` never imports them. The template of the example app is a Go string constant, never an `.html` file.
  alternative: an internal package.
  because: in M6, lvt, handcar and tinkerdown read records.
- The recorder answers only when the `Host` of the request is an IP address, `localhost`, or a name in `Info.Hosts`. Each other host gets 403.
  alternative: only the `Origin` check on a post.
  because: a website can point its own name at the address of the tool (DNS rebinding), and then read the records through the browser of the developer. An automated security review found this on 2026-12-22.
- A recorder keeps the last 100 records.
  alternative: keep all records.
  because: the always-on copy runs for weeks, and a record holds whole pages.
- `POST /updates/{id}/browser` ships in M0b, with no browser caller until M2. [M2](m2.md#decisions) replaces it by a message on the connection of the app. It accepts only an `Origin` equal to the scheme and host of the request, so a post with no `Origin` gets 403. A request body is at most 1 MiB.
  alternative: no protection, because it is a debug page.
  because: `details/m6.md` says that M2 and M4 send the record of the browser through this API, and the always-on copy takes writes from a browser.
- The page goes to `inspect/page.htm` and reads only the API. Remove the step control of the mockup, the slider that shows the lines of each milestone. Each part shows its source, and an example part says "example". A saved record shows all its parts. The page reads `T.template` from `Catalogue.Template` and the title of an update from `Record.Title`. It makes "written by hand" from the source `example`, and the note of an update from the verdict, the fault and `Unchanged`. It does not read `stepInfo`, `connectionStates`, `user`, `clickBytes` or `startNote`. M5 adds the view of the browser, Send the click holds the bytes, and the new update 4 has no fault.
  alternative: keep the step control.
  because: the brief says that the tool shows what the code of that day records. The step control hides the fault of `bug-622`, because the table gives the Fault line to M3b.
- The table tests and the judge are unit tests in package `inspect`, so the pre-commit hook runs them. Only the browser runs are in the nested module.
  alternative: all of `TestContract` in the nested module.
  because: two of its checks need no browser, and the pre-commit hook runs no test in a nested module.
- Commit `e2e/inspect/go.sum` with `git add -f`, because `.gitignore` lists `go.sum`.
  alternative: `go mod tidy` in CI, as the `e2e/docker` Dockerfile does.
  because: CI then uses the reviewed dependencies.
- With the switch off, use the speed check of M0. Test binaries of v0.39.10 and of the branch run in turns for ten rounds. `benchstat` and `scripts/bench_gate.py` then read the CSV of these runs.
  alternative: `bench_gate.py` alone, as the brief says.
  because: `bench_gate.py` measures only B/op and allocs/op. A nil check adds no allocation, so the gate passes and says nothing about time.
- The command `cmd/inspect-example` shows two commits on the page: the core commit from `runtime/debug.ReadBuildInfo` (`vcs.revision`), and the client commit from the flag `--client-commit`. The flag `--status-file` names a file that the update script writes, and the page shows its first line, such as "behind: <commit>". The command gives the two commits and the status line to the recorder. The service runs a built binary.
  alternative: none considered.
  because: `go run` writes no `vcs.revision`.
- The always-on copy is a systemd user service with `Restart=always`, as an existing demo service on the same machine does. It listens only on the private network address, at port 8091. A timer looks at main of core and the client every 5 minutes with `git ls-remote` over HTTPS, and rebuilds when a commit changed.
  alternative: update by hand after each merge.
  because: a person forgets a manual update, and the page then shows old commits. While the work stays local, the timer looks at the local branch `m0b` in place of main of core (the owner's yes of 2026-12-22). Two variables at the top of the update script change this back. The timer uses HTTPS because it has no SSH agent. Its clones are outside the code folder of the owner, because that folder holds other worktrees and a `go.work`.

## Files

**livetemplate** (each entry starts with the phase that adds it)
- (A) `e2e/inspect/go.mod`, `go.sum` (new?): chromedp, and the replace to `../..`. `record_test.go :: TestRecordExample` (new?) is the recorder, run with `-record`. Phase A removes each file of `docs/plans/update-flow/research/mockup-recorder/` but `recording.json`, which Phase B converts.
- (A) `e2e/inspect/chrome_test.go :: startChrome`: Chrome in Docker on a free port, as lvt `testing/chrome.go :: StartDockerChromeOnFreePort` does, with the name prefix `inspect-e2e-chrome-`. It removes only its own container.
- (A) `e2e/inspect/streams_test.go :: streams`: it keeps the console lines and the WebSocket frames of a tab, less ping and pong. `dumpOnFailure` prints them, the server log and the HTML when a test fails. The server log is a `func() string`, so Phase C passes the output of the child process.
- (C) `e2e/inspect/saved_test.go :: TestSavedBug622, TestLivePage, TestStagesShowTheirOwnValue, TestClientBundle`.
- (D, E) `e2e/inspect/contract_test.go :: TestContract` (D), `TestRunningCopy` (E).
- (B) `inspect/contract.go`: the types under [Contract](#contract).
- (D) `inspect/stages.go`, `stages.json`: `Stages()`, the 13 stages and 120 rules of core and the client. They were in `inspect/exampleapp/data/catalogue.json` until Phase D. `NewRecorder` uses them when the app gives none, so the page works for each app.
- (B) `inspect/lines.go`, `lines_test.go`: the table, `TestLinesHaveOneField`, `TestDoneMilestoneHasNoRedLine`, `TestRoadmapTable`.
- (D) `inspect/judge.go`, `judge_test.go`: green or red for each line, `TestJudgeCatchesLostValue`, `TestJudgeCatchesUnmarkedGreen`.
- (C) `inspect/recorder.go`, `handler.go`, `handler_test.go`: the store, the counter, `Recorder.Save(name string, s Saved)` and the API.
- (C) `inspect/page.htm`: copied from `docs/plans/update-flow/mockup/index.src.htm`. That file, `build.py` and `trace.json` do not change.
- (A, B) `inspect/exampleapp/app.go` (A): the controller, the state and the template. `recording.go` (A): the types `Step` and `Frame` of `data/recording.json`, which the recorder writes and Phase B reads. In B: `answers_test.go :: TestAnswersMatchRecording, TestCatalogueMatchesLines, TestCodeLocationsExist, TestRulesReached`, and `data/` with `answers.json` and `bug-622.json`. Phase A writes `data/recording.json`.
- (D) `inspect_off_test.go :: TestInspectOffSendsSameBytes, TestInspectRecordsUpdates, TestInspectRecordsUpload, TestInspectFailedSend`, package livetemplate, with an inline copy of the example app, because `inspect/exampleapp` imports the root package. It reads `inspect/exampleapp/data/recording.json` as a file, which is the golden of v0.39.10.
- (C) `inspect/exampleapp/data.go :: Saved`: the embedded sets `example` and `bug-622`.
- (C) `cmd/inspect-example/main.go`: flags `--addr`, `--host`, `--client-bundle`, `--client-commit`, `--status-file`.
- (D) `inspect_record.go :: WithInspect, liveHandler.recordUpdate`: the switch, and the record of one update. `template.go :: Config` has the new field `Inspect`.
- (D) `mount.go :: liveHandler.handleWebSocket` (the incoming frame, the first tree, the reply to an action) and `liveHandler.sendUpdate`. Each hook comes after the send, on a field that is nil when the switch is off. If the send fails, the record has the value of Encode and no value of Send. The hooks are not in `recordUpdateSent` or `recordSend`. Both run only when metrics are on, and neither gets the bytes.
- (C) `.github/workflows/inspect-e2e.yml`.
- (B) `docs/plans/update-flow/details/roadmap.md`: the progress table shows M0 as done with a full plan, and M0b with a full plan. "Only M1 has a full plan" goes. `TestRoadmapTable -update` writes the table of lines between `<!-- lines:start -->` and `<!-- lines:end -->`.
- (D) `docs/plans/update-flow/details/m2.md`: M0b adds the first producer and the option. M2 adds the callback to the same option.
- (A, B) `docs/plans/update-flow/research/README.md` (A): the recorder is in `e2e/inspect`. `docs/plans/update-flow/m0b.md` (B): the API list adds `GET /saved/{name}`, and the four lines of M0b hold the view of the server.

**The always-on dev machine** (outside every repo, because the files hold the private network address)
- (E) `update-flow-example.service`, `update-flow-example-update.service`, `update-flow-example-update.timer`, and the update script `update-flow-example-update.sh`.

## Assumptions to verify before building

- `go list -deps ./inspect` shows no package of the root module, and the root package can import `inspect`.
- `New` in `inspect/exampleapp` discovers no template file through `internal/discovery/discovery.go :: DiscoverTemplateFiles`, also when the command starts in the repo root.
- On a GitHub Linux runner, Docker runs `chromedp/headless-shell`. That Chrome reaches the command at `host.docker.internal` and loads the pinned client from jsDelivr.
- Two recordings on the same core give byte-equal frames. The scouts saw no random wrapper id and no session id in the frames.
- A binary that `go build` makes in a clean clone has `vcs.revision`, and `vcs.modified` is false.

## Acceptance

**Phase A: the recorder on v0.39.10**
- Audit: list the steps in `research/mockup-recorder/main.go.txt :: main`. The frame sizes in the criteria that follow are the result of the scouts' recording. Done: serve the page and the client, start Chrome, keep the frames and the console, then do five steps. Each step does the action and waits for one frame to the browser and two animation frames. Then it reads the h1, p and ul and the DOM changes. Last, it renders the same state with `html/template` and with a new live template, and saves the step.
- [x] `/simplify` on the diff. Four reviews: the capture moved to `streams_test.go`, the file types to `recording.go`, the template is parsed one time and cloned for each step, and Chrome starts with no separate pull.
- [x] With Docker running, `cd e2e/inspect && GOWORK=off go test -run TestRecordExample -record` writes `inspect/exampleapp/data/recording.json`. A second run gives the same bytes.
- [x] `TestRecordExample` asserts the frame sizes: update 1, 711 bytes out. Update 2, 42 in and 122 out. Update 3, 35 in and 128 out. Update 4, 27 in and 102 out, with the ops `["r","2"]` and `["o",["3","1"]]`. Update 5, 28 in and 144 out.
- [x] `TestRecordExample` asserts the page after each of the five updates. It is equal to the page that the recorder makes with `html/template` from the same state.
- [x] `TestRecordExample` adds the observer one time with `page.AddScriptToEvaluateOnNewDocument`, and asserts that update 2 adds exactly one `<li data-key="3">`.
- [x] `TestRecordExample` starts Chrome with `startChrome`, and reads the client from `LVT_CLIENT_BUNDLE` or else the pinned `ClientScriptURL`.
- [x] `ls docs/plans/update-flow/research/mockup-recorder` prints only `recording.json`, and `grep -c 'e2e/inspect' docs/plans/update-flow/research/README.md` prints 1 or more.
- Learn, Phase A: the commit hook runs `go test ./...` in the root module, so it does not run `e2e/inspect`. CI does not run it either until the `inspect-e2e.yml` job of Phase C. Until then, run the recorder by hand before each commit that changes the example app or the wire format. The recording on v0.39.10 has the same frame sizes as the scouts' recording, with client 0.39.8 from the CDN, which is the pinned version, and from a local build.

**Phase B: the types, the table and the answers.**
- Audit: map each of the 52 lines of the mockup to one field. Read the decisions of the lists `l` and `j` (the values of a changed row) in updates 2, 3 and 4 against the new recording. Updates 2 and 3 go through `GenerateRangeStreamOperations` and `generateStreamRemovalOps`, and update 4 through `GenerateRangeDifferentialOperations`.
- [x] `/simplify` on the diff, plus a review of the tests and of the data. The skeptics confirmed 17 findings, and all are fixed.
- [x] `GOWORK=off go test ./inspect -run TestLinesHaveOneField` passes: 52 lines, each with one field path that exists in `Record`, and no path used twice. A field that is not a line, such as `Title`, has no row. The table has 13 stage values (`Stage.Data`), 23 rule lists, 6 stage checks (Build, Diff, Encode, Merge, Render, Change the page) and 10 other lines.
- [x] `TestLinesHaveOneField` also asserts M0b 4 lines, M2 18, M3a 4, M3b 8, M4 11 and M5 7. M2 later moved one line from M3b, so it has 19 and M3b has 7.
- [x] `TestDoneMilestoneHasNoRedLine` fails on a copy of the table where M0b has `Done: true` and one line of M0b is red.
- [x] `TestRoadmapTable` fails when the block in `details/roadmap.md` differs from the table, and `-update` writes it.
- [x] `TestAnswersMatchRecording`: each recorded value in `answers.json` equals `recording.json`.
- [x] `TestCodeLocationsExist`: each core function that the catalogue and the answers name exists in its file on this commit. The client is another repo, so for a client function the test examines only the URL.
- [x] `TestAnswersMatchRecording` asserts the answers of update 4 after #623. The verdict is `correct`, with no fault, and the Diff check is OK. `l1` is at `generateRemovalOps`, `l4` applies at `GenerateRangeDifferentialOperations`, and Merge rule `v4` applies. Update 5 has no `startNote`. `git show --stat` of the commit that changes them lists only `answers.json`.
- [x] `GOWORK=off go test ./inspect/exampleapp -run TestRulesReached -v` asserts and prints that the five updates get to 45 of the 120 rules, and the count for each list. The scouts' trace has 43. After #623, update 4 also reaches `l4` and `v4`.
- [x] `TestAnswersMatchRecording` loads `bug-622.json` into `Saved`, with the fault at stage `diff`, rule `l4`.
- [x] `grep -c 'Only M1 has a full plan' docs/plans/update-flow/details/roadmap.md` prints 0, and `grep -c 'GET /saved' docs/plans/update-flow/m0b.md` prints 1.
- Learn, Phase B: the workflow that examined the 120 rules against core v0.39.10 and client v0.39.8 found the code paths of updates 2, 3 and 4 correct. It corrected the texts of 18 rules in the catalogue, which is `inspect/stages.json` now. 16 of them were already not exact on v0.39.6. The other two changed because the code changed: `l4` in #623 and `x2` in #628.
- Learn, Phase B: the mockup's trace had wrong decisions, which the answers and `bug-622.json` now have correct. In update 4, `x9` and `l2` pointed at functions that did not run. List `h` had no decision for the list element in updates 2 to 5, and none for row 2 in update 3.
- Learn, Phase B: the first version of the tests passed with 112 of 132 decisions deleted. A test of hand-written data needs planted faults too.
- Learn, Phase B: these cases have no rule. The full plan of the milestone that owns the list adds the rule, and then the 120 changes.
  - M2, list `p`: Build fails on a later update, and `html/template` does not (`template.go :: Template.generateDiffBasedTree`).
  - M2, list `c`: the filled slots of the page change, so Diff sends the full tree before it compares a slot. No longer needed since M1, because Build always gives the same slots for one template. Phase B of [M2](m2.md) deletes that code.
  - M4, list `h`: the element is already equal, so the client does not change it.
  - M4, list `o`: an error with no code. The client writes it to the log and drops it.
  - M5, list `g`: a `search` event ignores the throttle and the debounce.

**Phase C: the store, the API and the page.**
- Audit: in `index.src.htm`, list each read of `T`, the data of `trace.json`. List each call of `vis(since)`, the function that hides a part by milestone.
- [x] `/simplify` on the diff, with a review of the server, the page and the tests. The skeptics confirmed all 29 findings, some of them two times. All are fixed.
- [x] `GOWORK=off go test ./inspect -run TestHandler` passes: `GET /updates`, `GET /updates/{id}` and `GET /contract` give JSON, and a record that `Recorder.Save` keeps comes back from `GET /saved/{name}`. An unknown id gives 404. The store keeps the last 100 records.
- [x] `TestHandler/browser_post`: another `Origin` or no `Origin` gives 403, and a body over 1 MiB gives 413. A good post sets the source `client` on each part that it writes.
- [x] `TestSavedBug622` opens `/saved/bug-622` at 1280 by 800 and at 390 by 844, and the rendered HTML has "The fault starts at Diff".
- [x] `TestSavedBug622` reads the core commit and the client commit in the page, from `GET /contract`. With `--status-file` set, it reads the first line of that file, from `GET /updates`.
- [x] `grep -c '{{' inspect/page.htm` prints 0, and `GOWORK=off go test ./...` in the root passes.
- [x] `INSPECT_FORCE_FAIL=1 GOWORK=off go test -run TestSavedBug622` in `e2e/inspect` fails, and `dumpOnFailure` prints the console, the server log, the WebSocket frames and the HTML.
- [ ] `inspect-e2e.yml` runs `GOWORK=off golangci-lint run` with the list of `scripts/pre-commit.sh`, and `go test` in `e2e/inspect`, on each pull request. It passes.
- Learn, Phase C: `go build` in a git worktree writes the commit of the main checkout into the binary, so the test reads `vcs.revision` from the binary. A clean clone, as in Phase E, has the correct commit.
- Learn, Phase C: chromedp searches the text of the whole document by default, with the styles and scripts. A wait needs `chromedp.ByQuery`, and a test must read the HTML without `<script>`, or it finds its words in the source of the page.
- Learn, Phase C: the first live test had only complete updates. These cases broke the page: an update with no click, more than ten updates, a restart of the app, and another app. `TestLivePage` now has them. It also draws the page with the parts of M0b and M2 only, so M2 does not have to change the page for the slots.

**Phase D: the first real data.**
- Audit: list each place in `mount.go` that sends an update. Also list each place that sends a different message: pong, rate-limit error, upload progress and close frames. Done: `handleWebSocket` sends the first tree and the reply to an action, and `sendUpdate` sends each push: a dispatched action, an async result and a pub/sub message. The end of an upload answers a message of the browser through `answerWithUpdate`, so its record has a click. These places send no update and make no record: the rate-limit error and the pong in `handleWebSocket`, four places for upload progress and upload replies, `topic_runtime.go` for a refused topic, and three places for close frames.
- [x] `/simplify` on the diff, with a review of core, the judge and the plan. The skeptics confirmed 10 of 18 findings, and all 10 are fixed.
- [x] `TestContract` prints 4 green and 48 red lines, and passes. Each red line prints its milestone and what is missing.
- [x] `TestContract` asserts `None: true` for Click and Send the click on update 1, and `TestInspectRecordsUpdates` on a push through `sendUpdate`, because the example app sends no push. `grep -c 'M2 adds the first real producer' docs/plans/update-flow/details/m2.md` prints 0.
- [x] `TestJudgeCatchesLostValue`: a green line that loses its value fails. `TestJudgeCatchesUnmarkedGreen`: a red line with the expected answer fails with "turn this line green".
- [x] With the switch off, `GOWORK=off go test -run TestInspectOffSendsSameBytes .` sends the same frames as `inspect/exampleapp/data/recording.json`, which Phase A recorded on v0.39.10.
- [x] On the dev machine, `go test -c` builds two test binaries for each version: the root package, and `internal/parse` for `BenchmarkBuildTree`. They run in turns, ten rounds. Another session used one core at that time, and the turns give both versions the same noise. `benchstat` shows no slower `sec/op` for `BenchmarkCompositeUpdate`, `BenchmarkWideTableAction`, `BenchmarkTopicFanout_FullPipeline`, `BenchmarkChatAppendFanout` and `BenchmarkTriggerActionFanout`. `BenchmarkBuildTree` is the control: the change does not touch it, so its time shows the noise.
- [x] `python3 scripts/bench_gate.py <the CSV of these runs>` prints `status=pass`.
- [x] `GOWORK=off go test -race ./inspect` passes.
- [ ] After the owner sets the required check: `gh api repos/livetemplate/livetemplate/branches/main/protection` lists the job of `inspect-e2e.yml`.
- Learn, Phase D: the ten rounds ran on 2026-12-22, while another program used one core. No benchmark is slower, `B/op` and `allocs/op` are the same, and the gate prints `status=pass`. The control `BuildTree` moved by up to 6% with no change behind it.
- Learn, Phase D: a test that gives the hook a made-up error proves nothing about the hook. The tests now close the connection before the first tree, a reply and a push. Each hook was broken on purpose in a copy, and a test failed each time.
- Learn, Phase D: the judge tests planted one wrong value, which was wrong in each field. `TestJudgeComparesEachValue` changes more than 3,000 values, one at a time.

**Phase E: the always-on copy.**
- Audit: on the dev machine, `systemctl --user list-units --type=service` names the existing demo unit. Copy its `Restart` and `RestartSec` settings. Done: `Restart=always`, `RestartSec=5`, and `StartLimitIntervalSec=0`, because the private address appears only some seconds after a boot. The machine has a public address, so the bind address matters. Chrome in Docker finds the machine by its name.
- [x] `/simplify` on the update script.
- [x] The service starts the command with `--host` and each name that the owner uses for the machine, because the page refuses other names. `TestRunningCopy` opens the page with such a name, and not with the IP address.
- [x] `systemctl --user is-enabled` prints `enabled` for the service and the timer, and `loginctl show-user` prints `Linger=yes`.
- [x] `ss -ltn` shows the port 8091 only on the private network address, and no `*:8091` or `0.0.0.0:8091`.
- [x] On the dev machine, after `systemctl --user restart update-flow-example.service`, `cd e2e/inspect && INSPECT_URL=<the address> GOWORK=off go test -run TestRunningCopy` reads the merged core and client commits in the rendered page. `INSPECT_WANT` gives the commits, and `INSPECT_WAIT` the time to wait. With no `INSPECT_URL`, the test skips, so CI skips it.
- [x] After a new commit on the branch that the timer looks at, `TestRunningCopy` reads the new commit within 10 minutes. Run the update script on a test branch with a build error. Then `journalctl --user -u update-flow-example-update` shows the failure, and `TestRunningCopy` reads "behind" and the old commit.
- Learn, Phase E: a commit that does not compile and a commit that stops at start were both tested in a temporary clone. In both cases the old copy ran again, the log named the failure, and the page showed "behind" with the old commits. After a failure, the script tries the same commits again only after an hour.

## Constraints

- Never write the private network address, a host name, a home folder path or the name of the demo service. This applies to a repo, a commit, a pull request and a log that CI keeps.
- Never `--no-verify`. Pre-commit needs `export PATH="$(go env GOPATH)/bin:$PATH"`. Every go command uses `GOWORK=off`.
- Work in `.worktrees/m0b`, on the local branch `m0b`. No push, no pull request and no merge until the owner asks for it.
- With the switch off, an update sends the same bytes and makes no extra allocation.
- No new package path contains `/cmd/lvt`, `/examples` or `/client`, because `test.yml` removes such paths from `go list ./...` with no warning.
- A page file has the extension `.htm`, because tests read each `.html` file under the repo. Its JavaScript writes `{` as `\u007b`, because `release.sh` failed on `{{` in M0.
- One browser suite at a time. A Docker Chrome never uses the name prefix `chrome-e2e-test-`, because lvt's cleanup removes such containers.

## Known gaps

- An HTTP JSON update makes no record until M2.
- The page draws the page of an app from its `h1`, `p` and `li[data-key]`, as the to-do app has them. M2, which records the pages, must draw the page of another app.
- The new workflow uses the released client only. M1 adds a step that builds the client branch with the same name. No workflow in core does that today.

## Contract

```go
// package inspect, new?
const Version = 1

type Record struct {
	Version   int
	ID        uint64                       // the key in the store, one count for the process
	Title     string                       // the name of the update, such as "Add Ship it". Not a line.
	Number    Part[int]                    // in the message, and sent back by the browser (M2)
	Slots     Part[[]Slot]
	Stages    map[string]Stage             // by stage id: click (Click), up (Send the click), action (Run the action), data (Data), build (Build), diff (Diff), encode (Encode), retain (Retain), down (Send), decode (Decode), merge (Merge), render (Render), patch (Change the page)
	Sizes     Part[[]Size]                 // the parts of the message, in order
	Unchanged Part[int]                    // bytes that did not change, and 0 is a value
	Before    Part[string]                 // the page, from the browser
	After     Part[string]                 // the page, from the browser
	Correct   Part[string]                 // the page, from core
	Verdict   Part[string]                 // correct, wrong, too-large
	Fault     Part[Cause]                  // the stage and rule that sent a wrong page
	Extra     Part[Cause]                  // the stage and rule that sent bytes that did not change
}

type Stage struct {
	Data  Part[json.RawMessage]            // in and out
	Rules map[string]Part[[]Decision]      // by rule list id
	Check Part[Check]
}

type Part[T any] struct {
	Source string // "core", "client" or "example". Empty when not recorded.
	None   bool   // does not apply, such as the click of update 1
	Value  *T
}

type Decision struct {
	Rule, At string   // At is a slot, an element or "Page"
	Applied  bool
	Because  string   // not empty when Applied is false
	Code     Location // file and function, and a URL pinned to a tag
}

type Check struct {
	OK        bool
	Got, Want json.RawMessage
	Follows   string // the id of an earlier stage whose check failed
}

type Cause struct {
	Stage, Rule, Because string
	Sent, NotSent        string // a fault: what the stage sent, and what it did not send
	Code                 Location
}

type Size struct {
	Label string
	Bytes int
}

type Slot struct{ ID, Name, Source string }
type Location struct{ File, Func, URL string }
```

`Stage.Data` is a JSON object. `inspect/contract.go :: Stage` names its fields for each stage.

`Catalogue` holds `Template`, the template of the example app. For each stage, it holds the id, name, side, work, code locations and promise. The side is `browser`, `connection` or `server`, because the page groups the stages by these three. The promise is what the stage must give. `Keeps` names the side whose copy the stage changes. The check says what the stage compares, and with what. A stage with no check can have a note that says why. `Saved` holds a catalogue and the records that were made with it. For each rule list, it holds the id, title, mode and rules (id, when, then, code). In the mode `first`, one rule applies. In the mode `all`, each rule can apply.

The API: `GET /updates`, `GET /updates/{id}`, `POST /updates/{id}/browser`, `GET /saved/{name}`, and `GET /contract`. `GET /contract` gives the version, the lines with milestone and state, the names of the saved sets, the catalogue and the two commits. `GET /updates` gives the list, the status line, and `Start`, which differs for each `Recorder`. The page asks for it every two seconds, and loads itself again when `Start` changes. `GET /saved/{name}` gives the page when `Accept` has `text/html`. A post must have the `Version` of the server, and a part that the server recorded gives 409.

Defaults: 100 records, 1 MiB for a post, port 8091, a timer every 5 minutes.

## Risks you would act on

- **High: the always-on copy is open to the internet.** The machine has a public interface, and the scouts did not get its firewall rules. The debug API has no auth, so the bind address is its only protection. The check of the host name stops only a website in the browser of the developer. Act: bind only to the private network address, and the `ss -ltn` line in Phase E.
- **Medium: the contract freezes the wrong shape.** We write it before the stages exist in code. Act: it has a version. The full plan of each milestone names its changes to the contract, and the green lines whose answer it changes.
- **Medium: an answer written by hand is wrong.** `details/m6.md` says that 22 of the 120 rules were wrong or in the wrong order when they first came from the design document. Act: the answers of update 4 change in their own commit. Each later milestone examines its answers against the code when its plan is written.
