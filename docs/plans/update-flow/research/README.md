# Research behind the update-flow plans

These are the studies that the [roadmap](../roadmap.md) and the milestone plans rest on. All of them date from 2026-12-20, so their numbers are for core v0.39.6 to v0.39.8 and client v0.39.5 to v0.39.6.

| File | What it answers | What it found |
|---|---|---|
| [pipeline-inventory](pipeline-inventory/) | Which rules, promises and state does each stage hold today? | Eight digests, one for each part of the code. They are the source of the [design document](../../../design/update-flow-details.md). |
| [client-study.md](client-study.md) | How can the client get simpler? | 41 proposals, each checked by a second reader: 10 hold, 29 hold with changes, 1 does not, 1 was not checked. |
| [app-study.md](app-study.md) | What did the framework's weak points cost handcar, tinkerdown and the docs site? | 121 findings. Up to 71 of the owner's 284 commits in handcar were driven by the framework. One status change sent about 420 KB, and nobody could see it for about five months. |
| [m1-scouts.md](m1-scouts.md) | What does the first milestone need? | The random tests never reach the client's page. The client's saved server messages are 13 months old. |
| [data/m1-review-result.json](data/m1-review-result.json) | Is the M1 plan ready? | Five reviewers found 30 serious problems. A second reader confirmed 17, corrected 12 and rejected 1. All are worked into [m1.md](../details/m1.md) or [m1b.md](../details/m1b.md). |
| [data/roadmap-map-result.json](data/roadmap-map-result.json) | Which refactors land in which repo? | One list for each of the six repos, with places, sizes and what breaks. A second reader checked each list. |
| [data/skipped-check.json](data/skipped-check.json) | What did the roadmap leave out? | Every gap with its source and the second reader's verdict. The merged list is [skipped.md](../details/skipped.md). |

`data/` holds the raw results behind each study, for a reader who wants to check a claim. It is JSON and not meant to be read from top to bottom.

`m0/` holds the probes behind the M0 escaping fix. Its Go files end in `.txt`, so that `go build ./...` does not build them. To run one, copy its folder and remove the `.txt` endings.

`mockup-recorder/recording.json` is the recording of the mockup's trace on v0.39.6, with bug #622. The recorder is now `e2e/inspect :: TestRecordExample`, and its recording on v0.39.10 is `inspect/exampleapp/data/recording.json`.

The mockup pages end in `.htm` for the same reason. `New` reads every `.html`, `.tmpl` and `.gotmpl` file under the folder that it runs in, so a large page there makes each test that calls `New` slower.

A path that starts with `scratch/` names a probe in a session folder that was not kept. The result of the probe is in the text beside the path.

In the studies, "W1" to "W10" name the framework's weak points:

| | Weak point |
|---|---|
| W1 | The number of slots depends on the data |
| W2 | The server's record and the browser can differ |
| W3 | A row key has more than one form |
| W4 | The page patch overwrites state that the browser holds |
| W5 | There are two ways to change a list |
| W6 | The event layer guesses facts that the server knows |
| W7 | The connection state is spread over many fields |
| W8 | The server and the client are released apart |
| W9 | The attribute vocabulary is large |
| W10 | Nothing says why an update had its size or shape |
