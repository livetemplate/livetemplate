# M0b: the tool with example data, and its list of lines

M0b makes a debug page in core, the root `livetemplate` module, from the [mockup](../mockup/index.htm). `mockup/build.py` makes that file from `mockup/index.src.htm`. The page gets records of updates from an HTTP API. A record holds the data of one update, from the click to the changed page. The owner's short page is [m0b.md](../m0b.md). The brief is the earlier version of this file, at tag v0.39.10.

A line is one row of the contract table, and it names one field of a record. The answer is the value that the field must have. A green line must get all its data from core, equal to the answer. A red line passes with no data or a part of it, and fails with all of it as expected. M0b makes 4 lines green. The milestones M2, M3a, M3b, M4 and M5 of [roadmap.md](roadmap.md) make the other 48 lines green.

The example app is a to-do list. The recorder is a Go test that operates the example app in Chrome through five updates: the first page and four clicks. It saves the WebSocket frames and the page after each update. On v0.39.6, bug [#622](https://github.com/livetemplate/livetemplate/issues/622) sent a wrong page, and #623 repaired it. A fault is the stage and the rule that sent a wrong page.

The switch is the option that turns recording on (Q2). A producer is core code that writes a part with the source `core`. The judge, `inspect/judge.go`, marks each line green or red. A planted case is a fault that a test puts into core, so that the judge must find it. The scouts were five short trial runs on core v0.39.10.

The goal has two parts. A person opens one page and sees the records that main of core makes on that day. A test marks each line green or red. Success is `TestContract` in CI, with 4 green lines and 48 red lines, and the same page on the always-on dev machine.

## State

Done: the brief, and the scouts on 2026-12-21. Next: the owner answers the questions under [Questions for the owner](#questions-for-the-owner). Phase A can start before the answers.

| Phase | What | Waits on | Status |
|---|---|---|---|
| A | The example app, the recorder in Go, and the five updates recorded again on v0.39.10 | nothing | ☐ |
| B | The types, the table of 52 lines, the expected answers, the saved record of #622 | Q1 | ☐ |
| C | The store, the API, the page and the command that starts the example app | Q1, Q4 | ☐ |
| D | The first real data, the switch, `TestContract`, CI, and the speed check | Q2, Q3, Q4, Q5 | ☐ |
| E | The always-on copy on the dev machine | Q7 | ☐ |

Each phase is one pull request into main. No message on the wire changes. Thus no client branch is necessary. `cross-repo-test.yml` takes branches with the same name only from lvt and docs.

## Questions for the owner

The recommended option is first.

- Q1. Where does the data of a stage go?
  - (a) Only in `Stages[id].Data`. Remove the record fields `Message`, `Reply` and `Connection` of the brief. Add a `Catalogue` type that holds the stages, the rule lists and the rules. `GET /contract` gives it. A rule list is the ordered rules of one choice in a stage, for example `l`, the list operations of Diff.
  - (b) Keep the record fields of the brief as well, and a test makes sure that both copies agree.
  - (c) Option (a), but with no `Catalogue` type. The page then carries the rule lists as fixed example data.
  - Why (a): these three fields have no line of their own. The mockup shows them inside the values of the stages Send the click, Run the action and Encode. Two copies can disagree. The page cannot draw a rule list without its rules. In M2, code writes the rule lists into the same `Catalogue` type.
- Q2. How does an app turn the tool on and show the page?
  - (a) An option `WithInspect(rec *inspect.Recorder)` on `New`. The recorder is an `http.Handler` that the app mounts on its own mux. M2 adds to this option a callback that gets each record, and no second option.
  - (b) A `HandleOption`, plus a method on `LiveHandler` as `MetricsHandler` is.
  - Why (a): `inspect` then imports no root package, and `LiveHandler` stays the same size. `details/m2.md` also plans one option on `New`.
- Q3. Which send paths does the first real data cover?
  - (a) All WebSocket sends: the first tree on connect, the reply to an action, and every push through `sendUpdate`. HTTP JSON waits for M2.
  - (b) WebSocket and HTTP JSON. Core then keeps the request body, and copies the bytes that `mount.go :: liveHandler.encodeUpdate` writes when the switch is on. Today it counts these bytes only when metrics are on.
  - Why (a): the example app and `TestContract` use WebSocket. Core keeps no raw body for an HTTP click, so HTTP adds code that no test in M0b uses.
- Q4. How do the browser tests start the app and Chrome?
  - (a) The test builds the command and runs it as a child process on a free port. It keeps the stdout and stderr of the command as the server log. It reads records only through the API. Chrome is local through `chromedp.NewExecAllocator`, with the path from `CHROME_PATH`. CI installs Chrome.
  - (b) The app runs in the test process, with `slog.SetDefault` on a buffer for the server log. Chrome as in (a).
  - (c) As (a), but Chrome in Docker (`chromedp/headless-shell`) on a free port, as lvt does.
  - Why (a): the page that a person opens and the page that the test reads are then one program. Core logs only through the global `slog`, so (b) cannot run two tests in parallel. A scout ran a local Chrome with all four streams in 1.5 s. On the dev machine, lvt's cleanup removes a Docker Chrome whose name starts with `chrome-e2e-test-`.
- Q5. When do the planted cases come: #622 put back, one broken stage for each check, and one rule that sends a full row?
  - (a) M0b ships the judge and the two tests that plant a wrong table. Each planted case comes with the milestone that turns its line green.
  - (b) All planted cases in M0b.
  - Why (a): in M0b, each line that a planted case examines is still red. A red line passes when its data is missing, so the planted case proves nothing yet. To put #622 back, the Diff code of core needs a switch for tests, and no code uses it before M2. `details/m2.md` already has a test that brings #622 back.
- Q6. Is the new CI job a required check on main? Only the GitHub setting changes, and the owner changes it.
  - (a) Yes. Then GitHub refuses a change that turns a green line red (rule 2 of the test rules in m0b.md, under "From red to green").
  - (b) No, it only informs.
- Q7. Which client does the always-on copy use, and what happens when a build fails after a merge?
  - (a) Client main. The update script builds it with `npm ci && npm run build` in its own clone, and gives the bundle to the command with `--client-bundle`. If a build fails, the old binary stays, the log shows the failure, and the page shows "behind: <commit>".
  - (b) Client main, and the old binary stays with the log only.
  - (c) The released client at core's `ClientVersion`.
  - Why (a): the brief asks for main of both repos and their two commits on the page. With the log only, the page shows commits that look current but are not.

## Decisions

The brief's decisions of 2026-12-20 stay. M0b is its own step after M0, and the tool is a debug page in core. A copy runs all the time on the dev machine. Docs, lvt, handcar and tinkerdown do not change, and M6 owns the docs page. Each answer to Q1 to Q7 becomes a decision here.

- The 52 lines are one fixed table in Go, `inspect/lines.go`. The page and the tests read it.
  alternative: compute the lines from the data, as the mockup's `PARTS` does.
  because: v0.39.10 has the repair of #622, so the new recording has no fault. A list made from the data then has no Fault line, and has only 51 lines.
- Each line has exactly one `Part` (a value with its source, see [Contract](#contract)), and no two lines share one. The brief's `Message` splits: the message bytes go to the value of Encode, and the sizes become `Sizes`. The brief's `Extra` splits into `Unchanged` and `Extra` on the record.
  alternative: the brief's types, where `Message` holds a line of M0b and a line of M2.
  because: one `Source` cannot make one line green and the other red.
- `Stage.Rules` is a map from the id of a rule list to its decisions.
  alternative: a slice, as in the brief.
  because: each of the 23 lines of a rule list finds its list by id. An index into a slice changes when a list is added or removed.
- `Because` must not be empty when `Applied` is false. It can be empty when `Applied` is true. The judge finds a line "as expected" when these are equal: the slot, the rule id, `Applied`, the values, the pages and the code function.
  alternative: write a reason for the 7 rules that have none, and keep the brief's rule.
  because: in the example, 8 applied rules have no reason (c4, p2, u1, u2, w2, w4, w5, w6). The lists `l` and `v` (Merge) let each rule apply, and have no rule "None of these".
- `ID` is the key of a record in the store. It comes from one `atomic.Uint64` in package `inspect`, so two handlers in one process never share a number. It counts only when a recorder is on. `Number` is the line "update number", which M2 makes green.
  alternative: one counter for each recorder.
  because: two handlers in one process, each with its own recorder, then both make `/updates/4`.
- The verdict values are `correct`, `wrong` and `too-large`. The page shows "too large".
  alternative: `waste`, as in the mockup's data file `mockup/trace.json`.
  because: the owner's pages say "too large".
- The four lines of M0b, which the mockup marks `since: "today"`, are the values of Click, Send the click, Encode and Send. They hold what the server sees. Click: the action name and its data. Send the click: the bytes that came in and the transport. Encode: the bytes of the message. Send: the bytes that went out. M5 adds to Click and Send the click the event of the browser, the button text and the connection states.
  alternative: the mockup's full values, with the parts of the browser.
  because: the server cannot see the DOM event, the button text or the connection states of the browser. The brief says that a line with only a part of its value stays red, so with the full values all four lines stay red. The brief also says "the click and the message as the server sees them".
- The recorder moves from `research/mockup-recorder/main.go.txt` to a new Go module, `e2e/inspect`, with `replace github.com/livetemplate/livetemplate => ../..`. The browser tests also live there, with a new workflow `.github/workflows/inspect-e2e.yml`. The recorder adds its `MutationObserver` one time.
  alternative: repair `research/mockup-recorder/gen.py`, and copy `e2e/docker` for the browser tests.
  because: `gen.py` reads and writes paths in another working folder, and it hard-codes each answer to an update index. The old recorder adds the observer again at each step, so a later step records one change more than one time. No workflow runs `e2e/docker`, and its app loads client 0.8.7, older than v0.26.0, the first client that reads the statics table.
- The expected answers come from what the recorder saw in Chrome: the WebSocket frames, the DOM and its own `html/template` page. They never come from the producer that the test examines.
  alternative: none considered.
- The answers that a person writes are in `inspect/exampleapp/data/answers.json`, in the contract types. Each change to an answer is its own commit, with the reason.
  alternative: none considered.
- `bug-622` keeps the v0.39.6 recording. Phase B converts it one time into the contract types. The example app embeds it, saves it with `Recorder.Save`, and shows it as a saved record. It survives a restart.
  alternative: none considered.
- A code location names the function, and its URL points to the release tag of the recording. Encode points to `mount.go :: liveHandler.sendUpdate` and `liveHandler.handleWebSocket`, which call `jsonutil.API.Marshal(response)`. It does not point to `renderUpdateTree`, which gives a decoded map, or to `internal/build/types.go :: MarshalJSON`. Rule `l4` reads "The rows that stay changed order", as `internal/diff/range_ops.go :: GenerateRangeDifferentialOperations` does after #623.
  alternative: none considered.
- Package `inspect` is public and imports only the standard library. The example app is `inspect/exampleapp`, and the command is `cmd/inspect-example`. They import the root package, and `inspect` never imports them. The template of the example app is a Go string constant, never an `.html` file.
  alternative: an internal package.
  because: in M6, lvt, handcar and tinkerdown read records.
- A recorder keeps the last 100 records.
  alternative: keep all records.
  because: the always-on copy runs for weeks, and a record holds whole pages.
- `POST /updates/{id}/browser` ships in M0b, with no browser caller until M2. It accepts only an `Origin` equal to the scheme and host of the request, and a body of at most 1 MiB.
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
  because: a person forgets a manual update, and the page then shows old commits. The timer uses HTTPS because it has no SSH agent. Its clones are outside the code folder of the owner, because that folder holds other worktrees and a `go.work`.

## Files

**livetemplate** (each entry starts with the phase that adds it)
- (A) `e2e/inspect/go.mod`, `go.sum` (new?): chromedp, and the replace to `../..`. `record_test.go :: TestRecordExample` (new?) is the recorder, run with `-record`. Phase A removes each file of `docs/plans/update-flow/research/mockup-recorder/` but `recording.json`, which Phase B converts.
- (C) `e2e/inspect/streams_test.go :: dumpOnFailure` (new?): console, server log, WebSocket frames and HTML for each browser test, printed when it fails. It copies the helpers of lvt `testing/console.go` and `testing/websocket.go`.
- (C, D, E) `e2e/inspect/saved_test.go :: TestSavedBug622`, `contract_test.go :: TestContract, TestRunningCopy` (new?).
- (B) `inspect/contract.go` (new?): the types under [Contract](#contract).
- (B) `inspect/lines.go`, `lines_test.go` (new?): the table, `TestLinesHaveOneField`, `TestDoneMilestoneHasNoRedLine`, `TestRoadmapTable`.
- (D) `inspect/judge.go`, `judge_test.go` (new?): green or red for each line, `TestJudgeCatchesLostValue`, `TestJudgeCatchesUnmarkedGreen`.
- (C) `inspect/recorder.go`, `handler.go`, `handler_test.go` (new?): the store, the counter, `Recorder.Save(name string, recs []Record)` and the API.
- (C) `inspect/page.htm` (new?): copied from `docs/plans/update-flow/mockup/index.src.htm`. That file, `build.py` and `trace.json` do not change.
- (A, B) `inspect/exampleapp/app.go` (A, new?): the controller, the state and the template. In B: `answers_test.go :: TestAnswersMatchRecording, TestCodeLocationsExist, TestRulesReached`, and `data/` with `answers.json`, `catalogue.json`, `bug-622.json` (new?). Phase A writes `data/recording.json`.
- (D) `inspect_off_test.go :: TestInspectOffSendsSameBytes` (new?), package livetemplate, with an inline copy of the example app, because `inspect/exampleapp` imports the root package. It reads `inspect/exampleapp/data/recording.json` as a file, which is the golden of v0.39.10.
- (C) `cmd/inspect-example/main.go` (new?): flags `--addr`, `--client-bundle`, `--client-commit`, `--status-file`.
- (D) `template.go :: Config` (a new field) and `WithInspect` (new?): the switch (pending Q2).
- (D) `mount.go :: liveHandler.handleWebSocket` (the incoming frame, the first tree, the reply to an action) and `liveHandler.sendUpdate`. Each hook comes after `jsonutil.API.Marshal(response)`, on a field that is nil when the switch is off. The hooks are not in `recordUpdateSent` or `recordSend`. Both run only when metrics are on, and neither gets the bytes.
- (C) `.github/workflows/inspect-e2e.yml` (new?).
- (B) `docs/plans/update-flow/details/roadmap.md`: the progress table shows M0 as done with a full plan, and M0b with a full plan. "Only M1 has a full plan" goes. `TestRoadmapTable -update` writes the table of lines between `<!-- lines:start -->` and `<!-- lines:end -->`.
- (D) `docs/plans/update-flow/details/m2.md`: M0b adds the first producer and the option. M2 adds the callback to the same option.
- (A, B) `docs/plans/update-flow/research/README.md` (A): the recorder is in `e2e/inspect`. `docs/plans/update-flow/m0b.md` (B): the API list adds `GET /saved/{name}`, and the four lines of M0b hold the view of the server.

**The always-on dev machine** (outside every repo, because the files hold the private network address)
- (E) `update-flow-example.service`, `update-flow-example-update.service`, `update-flow-example-update.timer`, and the update script `update-flow-example-update.sh`.

## Assumptions to verify before building

- `go list -deps ./inspect` shows no package of the root module, and the root package can import `inspect`.
- `New` in `inspect/exampleapp` discovers no template file through `internal/discovery/discovery.go :: DiscoverTemplateFiles`, also when the command starts in the repo root.
- On a GitHub Linux runner, a Chrome install step works, and that Chrome loads the pinned client from jsDelivr.
- Two recordings on the same core give byte-equal frames. The scouts saw no random wrapper id and no session id in the frames.
- A binary that `go build` makes in a clean clone has `vcs.revision`, and `vcs.modified` is false.

## Acceptance

**Phase A: the recorder on v0.39.10**
- Audit: list the steps in `research/mockup-recorder/main.go.txt :: main`. The frame sizes in the criteria that follow are the result of the scouts' recording.
- [ ] `/simplify` on the diff.
- [ ] With `CHROME_PATH` set to a local Chrome, `cd e2e/inspect && GOWORK=off go test -run TestRecordExample -record` writes `inspect/exampleapp/data/recording.json`. A second run gives the same bytes.
- [ ] `TestRecordExample` asserts the frame sizes: update 1, 711 bytes out. Update 2, 42 in and 122 out. Update 3, 35 in and 128 out. Update 4, 27 in and 102 out, with the ops `["r","2"]` and `["o",["3","1"]]`. Update 5, 28 in and 144 out.
- [ ] `TestRecordExample` asserts the page after each of the five updates. It is equal to the page that the recorder makes with `html/template` from the same state.
- [ ] `TestRecordExample` adds the observer one time with `page.AddScriptToEvaluateOnNewDocument`, and asserts that update 2 adds exactly one `<li data-key="3">`.
- [ ] `TestRecordExample` reads Chrome from `CHROME_PATH`, and the client from `LVT_CLIENT_BUNDLE` or else the pinned `ClientScriptURL`.
- [ ] `ls docs/plans/update-flow/research/mockup-recorder` prints only `recording.json`, and `grep -c 'e2e/inspect' docs/plans/update-flow/research/README.md` prints 1 or more.
- Learn, Phase A:

**Phase B: the types, the table and the answers.** Waits on Q1.
- Audit: map each of the 52 lines of the mockup to one field. Read the decisions of the lists `l` and `j` (the values of a changed row) in updates 2, 3 and 4 against the new recording. Updates 2 and 3 go through `GenerateRangeStreamOperations` and `generateStreamRemovalOps`, and update 4 through `GenerateRangeDifferentialOperations`.
- [ ] `/simplify` on the diff.
- [ ] `GOWORK=off go test ./inspect -run TestLinesHaveOneField` passes: 52 lines, each with one field path that exists in `Record`, and no path used twice. A field that is not a line, such as `Title`, has no row. The table has 13 stage values (`Stage.Data`), 23 rule lists, 6 stage checks (Build, Diff, Encode, Merge, Render, Change the page) and 10 other lines.
- [ ] `TestLinesHaveOneField` also asserts M0b 4 lines, M2 18, M3a 4, M3b 8, M4 11 and M5 7.
- [ ] `TestDoneMilestoneHasNoRedLine` fails on a copy of the table where M0b has `Done: true` and one line of M0b is red.
- [ ] `TestRoadmapTable` fails when the block in `details/roadmap.md` differs from the table, and `-update` writes it.
- [ ] `TestAnswersMatchRecording`: each recorded value in `answers.json` equals `recording.json`.
- [ ] `TestCodeLocationsExist`: each function that the catalogue names exists in its file on this commit.
- [ ] `TestAnswersMatchRecording` asserts the answers of update 4 after #623. The verdict is `correct`, with no fault, and the Diff check is OK. `l1` is at `generateRemovalOps`, `l4` applies at `GenerateRangeDifferentialOperations`, and Merge rule `v4` applies. Update 5 has no `startNote`. `git show --stat` of the commit that changes them lists only `answers.json`.
- [ ] `GOWORK=off go test ./inspect/exampleapp -run TestRulesReached -v` asserts and prints that the five updates get to 45 of the 120 rules, and the count for each list. The scouts' trace has 43. After #623, update 4 also reaches `l4` and `v4`.
- [ ] `TestAnswersMatchRecording` loads `bug-622.json` into `[]Record`, with the fault at stage `diff`, rule `l4`.
- [ ] `grep -c 'Only M1 has a full plan' docs/plans/update-flow/details/roadmap.md` prints 0, and `grep -c 'GET /saved' docs/plans/update-flow/m0b.md` prints 1.
- Learn, Phase B:

**Phase C: the store, the API and the page.** Waits on Q1 and Q4.
- Audit: in `index.src.htm`, list each read of `T`, the data of `trace.json`. List each call of `vis(since)`, the function that hides a part by milestone.
- [ ] `/simplify` on the diff.
- [ ] `GOWORK=off go test ./inspect -run TestHandler` passes: `GET /updates`, `GET /updates/{id}` and `GET /contract` give JSON, and a record that `Recorder.Save` keeps comes back from `GET /saved/{name}`. An unknown id gives 404. The store keeps the last 100 records.
- [ ] `TestHandler/browser_post`: another `Origin` gives 403, and a body over 1 MiB gives 413. A good post sets the source `client` on each part that it writes.
- [ ] `TestSavedBug622` opens `/saved/bug-622` at 1280 by 800 and at 390 by 844, and the rendered HTML has "The fault starts at Diff".
- [ ] `TestSavedBug622` reads the core commit and the client commit in the page, from `GET /contract`. With `--status-file` set, it reads the first line of that file.
- [ ] `grep -c '{{' inspect/page.htm` prints 0, and `GOWORK=off go test ./...` in the root passes.
- [ ] `INSPECT_FORCE_FAIL=1 GOWORK=off go test -run TestSavedBug622` in `e2e/inspect` fails, and `dumpOnFailure` prints the console, the server log, the WebSocket frames and the HTML.
- [ ] `inspect-e2e.yml` runs `GOWORK=off golangci-lint run` with the list of `scripts/pre-commit.sh`, and `go test` in `e2e/inspect`, on each pull request. It passes.
- Learn, Phase C:

**Phase D: the first real data.** Waits on Q2, Q3, Q4 and Q5.
- Audit: list each place in `mount.go` that sends an update. Also list each place that sends a different message: pong, rate-limit error, upload progress and close frames.
- [ ] `/simplify` on the diff.
- [ ] `TestContract` prints 4 green and 48 red lines, and passes. Each red line prints its milestone and what is missing.
- [ ] `TestContract` asserts `None: true` for Click and Send the click on update 1 and on each push through `sendUpdate`. `grep -c 'M2 adds the first real producer' docs/plans/update-flow/details/m2.md` prints 0.
- [ ] `TestJudgeCatchesLostValue`: a green line that loses its value fails. `TestJudgeCatchesUnmarkedGreen`: a red line with the expected answer fails with "turn this line green".
- [ ] With the switch off, `GOWORK=off go test -run TestInspectOffSendsSameBytes .` sends the same frames as `inspect/exampleapp/data/recording.json`, which Phase A recorded on v0.39.10.
- [ ] On the dev machine, `go test -c` builds two test binaries for each version: the root package, and `internal/parse` for `BenchmarkBuildTree`. They run in turns, ten rounds, with nothing else running. `benchstat` shows no slower `sec/op` for `BenchmarkCompositeUpdate`, `BenchmarkWideTableAction`, `BenchmarkTopicFanout_FullPipeline`, `BenchmarkChatAppendFanout` and `BenchmarkTriggerActionFanout`. `BenchmarkBuildTree` is the control: the change does not touch it, so its time shows the noise.
- [ ] `python3 scripts/bench_gate.py <the CSV of these runs>` prints `status=pass`.
- [ ] `GOWORK=off go test -race ./inspect` passes.
- [ ] If the owner answers Q6 with (a): `gh api repos/livetemplate/livetemplate/branches/main/protection` lists the job of `inspect-e2e.yml`.
- Learn, Phase D:

**Phase E: the always-on copy.** Waits on Q7.
- Audit: on the dev machine, `systemctl --user list-units --type=service` names the existing demo unit. Copy its `Restart` and `RestartSec` settings.
- [ ] `/simplify` on the update script.
- [ ] `systemctl --user is-enabled` prints `enabled` for the service and the timer, and `loginctl show-user` prints `Linger=yes`.
- [ ] `ss -ltn` shows the port 8091 only on the private network address, and no `*:8091` or `0.0.0.0:8091`.
- [ ] On the dev machine, after `systemctl --user restart update-flow-example.service`, `cd e2e/inspect && CHROME_PATH=<chrome> INSPECT_URL=<the address> GOWORK=off go test -run TestRunningCopy` reads the merged core and client commits in the rendered page. With no `INSPECT_URL`, the test skips, so CI skips it.
- [ ] After a merge into main, `TestRunningCopy` reads the new commit within 10 minutes. Run the update script on a test branch with a build error. Then `journalctl --user -u update-flow-example-update` shows the failure, and `TestRunningCopy` reads "behind" and the old commit.
- Learn, Phase E:

## Constraints

- Never write the private network address, a host name, a home folder path or the name of the demo service. This applies to a repo, a commit, a pull request and a log that CI keeps.
- Never `--no-verify`. Pre-commit needs `export PATH="$(go env GOPATH)/bin:$PATH"`. Every go command uses `GOWORK=off`.
- Work in `.worktrees/m0b`. Each push and merge waits for the owner's yes.
- With the switch off, an update sends the same bytes and makes no extra allocation.
- No new package path contains `/cmd/lvt`, `/examples` or `/client`, because `test.yml` removes such paths from `go list ./...` with no warning.
- A page file has the extension `.htm`, because tests read each `.html` file under the repo. Its JavaScript writes `{` as `\u007b`, because `release.sh` failed on `{{` in M0.
- One browser suite at a time. A Docker Chrome never uses the name prefix `chrome-e2e-test-`, because lvt's cleanup removes such containers.

## Known gaps

- If Q3 is (a), an HTTP JSON update makes no record until M2.
- The new workflow uses the released client only. M1 adds a step that builds the client branch with the same name. No workflow in core does that today.

## Contract

```go
// package inspect, new?
const Version = 1

type Record struct {
	Version   int                          // Pending Q1: with (b), Message, Reply and Connection stay here as in the brief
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

`Catalogue` (pending Q1) holds `Template`, the template of the example app. For each stage, it holds the id, name, side (server or client), code location and promise. The promise is what the stage must give. The check says what the stage compares, and with what. For each rule list, it holds the id, title, mode and rules (id, when, then, code). In the mode `first`, one rule applies. In the mode `all`, each rule can apply.

The API: `GET /updates`, `GET /updates/{id}`, `POST /updates/{id}/browser`, `GET /saved/{name}`, and `GET /contract`. `GET /contract` gives the version, the lines with milestone and state, the catalogue, the two commits and the status line.

Defaults: 100 records, 1 MiB for a post, port 8091, a timer every 5 minutes.

## Risks you would act on

- **High: the always-on copy is open to the internet.** The machine has a public interface, and the scouts did not get its firewall rules. Act: bind only to the private network address, and the `ss -ltn` line in Phase E.
- **Medium: the contract freezes the wrong shape.** We write it before the stages exist in code. Act: it has a version. The full plan of each milestone names its changes to the contract, and the green lines whose answer it changes.
- **Medium: an answer written by hand is wrong.** `details/m6.md` says that 22 of the 120 rules were wrong or in the wrong order when they first came from the design document. Act: the answers of update 4 change in their own commit. Each later milestone examines its answers against the code when its plan is written.
