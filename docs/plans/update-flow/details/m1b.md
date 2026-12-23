# M1b: the apps on the current versions

M1b moves handcar, tinkerdown and the docs site to the core and client that M1 releases, and cleans up lvt. From then on their test suites check every later milestone. It comes after the releases of M1 and M2, so the apps also get the log of [M2](m2.md). This is a brief. Its full plan is written when M1 lands.

## Where each app is today

| App | Core | Client | After M1 without this milestone |
|---|---|---|---|
| handcar | v0.27.1 | 0.29.1, in its own files | Works, but its tests check an old framework |
| tinkerdown | v0.39.10 | 0.39.8, in its own files | Core and client from before M1 |
| docs site | v0.39.10 | The client that core names | Core and client from before M1 |

## Refactors

**core**
- Build rows in parallel again when a row only changes its own variables (`internal/parse/vars.go :: assignsVars`, about 50 lines). Since v0.36.1 such a list is built in order. That makes a 2,000-line diff in handcar about 25% slower: 450 ms for an update, against 350 ms.
- The same change fixes a race: `{{range $e = .L}}` with 256 rows or more builds in parallel today and loses the last value.
- [M3a](m3a.md) deletes this code, and an update of a 1,000-line diff then takes 35% less time. So do this item only if M1b is released a long time before M3a.
- It changes nothing on the wire. If it merges before M1's core release, it needs no release of its own.
- The rule: rows are built in parallel when every variable a row assigns is declared inside that row. The plan needs a test with 300 rows under `-race` for each way to declare a variable, because one natural reading of the rule races.

**handcar**
- Move core and client in one pull request: `go.mod`, `go.sum`, `handlers/package.json`, `handlers/package-lock.json` and the bundle under `internal/assets/client`. A trial on core `m2` showed that the code compiles and that none of the 74 render goldens move. One Go test fails: `TestRunPage_SocketGate`, because core v0.27.2 and later sets the session cookie also in the answer that opens a WebSocket (`46dd021e`). The wrapper `noGroupCookie` cannot remove it there, because the upgrade does not use the `http.ResponseWriter`. The repair is one line in `internal/runpage/live.go`: `oneGroup.Identify` gives the user `"run"`. Core then sets no session cookie. With this line, all tests of `internal/runpage` pass on core `m2`.
- Write the byte budgets (`e2e/testdata/wire-budgets.json`) twice on the old versions, then once on the new ones. Only the last difference is reviewed.
- Add `BenchmarkDiffViewUpdate`, because handcar has no benchmark.
- Run handcar as a guard in the CI of core and client: its Go tests, its 215 jest tests and 23 chosen browser tests on each pull request, and all 415 before a release. One file in handcar lists the 23. From then on a framework change that breaks handcar is seen before it is released.
- Remove the `-composing` suffix from the key of a diff row. It replaces the whole row when a comment box opens, and the bug it worked around no longer shows.
- Fix two editor features that have never worked. Undo is not cleared after handcar writes an accepted suggestion, and a switch to Editing loses the place. Both fields (`EditWrites` and `EditScrollID` in `internal/review/state.go`) are tagged `json:"-"`, and core leaves such a field out of the template without an error.
- All browser tests use the one shared failure log, and 23 copies of it go. The first run on the new versions needs good logs.
- Delete two browser tests that guard core's rules (174 lines), once core has a page fixture for each: a `{{with}}` in a list, and a key made of two values. Their bugs are fixed in core already.
- Read the log of M2 in the tests. The wire audit reads `LVT_INSPECT=json`, and `parseWireFrame` goes. `TestBlockListsUpdateOneBlock`, `TestFileTreeUpdateOneRow` and `TestE2E_EditWireBudget` read the record, and do not search the message for text. The three saved update messages go (11,601 bytes), because almost each change of the HTML writes them again.
- Add a test that the client in the bundle is the one that core names. It would fail today.

**tinkerdown**
- Take M1's core and rebuild the bundle in the same pull request. The large jump from v0.25.13 happens in M0.
- Put `data-key` on the rows of the 7 generated lists (`auto_tables.go`, `auto_tasks.go`, `page.go`). An Edit click in a generated table of 200 rows then sends 1,520 bytes in place of 176,408.
- Put `data-key` in the templates, guides and skill that authors copy: 45 Markdown files hold a list with no key.
- End a failed action with an error. Today it ends with a success event, so a failed Add clears the form.
- Use the `server.debug` setting. Today the server logs every full message, with the page's data, and no setting turns it off. With the setting on, it prints the log of M2, and the line `[WS] Sent` goes.
- Write the six calls of `sawOp` in the browser tests as Go tests with a WebSocket that read the record. M3b changes the list messages, and these calls break then.
- Send the page of the browser back to the recorder, because tinkerdown has its own socket. Core gets the function for this here, with its first user.
- Add a test that the client in the bundle is the one that core names. It would fail today.
- Release a tinkerdown version, because the docs site loads the client through it.

**docs**
- Move core, lvt and the tinkerdown version in one pull request: `go.mod`, `Dockerfile` and `examples/pocketbase-todos/go.mod`.
- Make the two tests run that skip today without a hand-built client (`redacted-form`, `upload-autoupload`).
- Check the messages printed on the landing page and on "How a page updates" against real ones. They are typed by hand today.
- Add a row key made of text and a value to the sortable list example, with a browser test.
- Make core's CI load the new client in the docs tests. It builds that client today, and no page uses it, because the job sets a variable that nothing reads.

**lvt**
- Delete the second copy of the page templates (`internal/generator/templates/`, 32 files, 2,950 lines). No code reads it.
- Delete 12 more template files that no code loads (1,348 lines).
- Delete the 12 saved wire messages and the tests that write them (about 1,700 lines), once core's fixtures cover the same two pages. M3b and M5 then rewrite nothing here.

## Done when

- handcar: `make e2e` ends with every shard ok and none of the 415 browser tests skipped. `BenchmarkDiffViewUpdate` is no slower than on the old versions, with `templates/diffview.tmpl` unchanged.
- tinkerdown: `go test -run 'TestAutoTasks_|TestLvtSourceMarkdownToggle|TestAutoTables_' .` passes in Chrome after `make build`, and then the whole suite passes. A new test fails when a generated row with an Id has no `data-key`.
- docs: `go test ./e2e/... -count=1` passes against the Docker image on port 8080.
- lvt: `git grep client@latest -- internal testing` finds nothing.
- core: `go test -race ./internal/parse -run 'TestRangeAssignsOwnVars|TestAssignsVars'` passes.

## Order

1. Core releases the parallel build fix, with M1 if it is ready.
2. handcar and tinkerdown move. They do not wait for each other.
3. tinkerdown releases.
4. The docs site moves.

## Risks

- **High: handcar's browser result is unknown.** Nobody has run its 415 tests on the new client, which changed 1,964 lines since handcar's version. Act: run the suite on the old versions first. Each framework bug it finds gets a fixture, a fix and a release, so this milestone can grow.
- **Medium: handcar's CI is not always green.** 9 of its last 40 runs failed. Act: run a failed test again alone before it counts as a framework bug.
- **Medium: the demos inside the docs pages jump twelve minor client versions at once.** Act: the suite on port 8080 runs before the pull request merges.
