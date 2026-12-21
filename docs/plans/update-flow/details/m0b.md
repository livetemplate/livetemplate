# M0b: the visualiser's contract and skeleton

M0b turns the [mockup](../mockup/index.html) into a running tool that reads records through an API. The records are the example at first. The contract's list of lines is the progress tracker of M2 to M5. This is a brief. Its full plan is written when M0 lands.

The shape is not new. [`trace.json`](../mockup/trace.json) already holds one record for each update, and `since` already names the milestone that owns each part. M0b makes that shape a Go type with a version.

## Contract

```go
// package inspect, new?
const Version = 1

type Record struct {
	Version    int
	ID         int              // one number per app process, set by the recorder
	Number     Part[Number]     // the number in the message, and the one the browser sent back
	Connection string           // the state when the update started
	Slots      Part[Slots]      // name from the template, kind
	Stages     map[string]Stage // by stage id
	Message    Part[Message]    // bytes, and the size of each part
	Reply      Part[Reply]
	Before     Part[Page]       // from the browser
	After      Part[Page]       // from the browser
	Correct    Part[Page]       // from core
	Verdict    Part[Verdict]    // correct, wrong or too large
	Fault      Part[Fault]      // stage, rule, what it sent and did not send, why
}

type Stage struct {
	Data  Part[Data]       // in and out, as JSON
	Rules []Part[RuleList] // the decisions of each list
	Check Part[Check]      // ok, got, want, or "follows" an earlier stage
	Extra Part[Extra]      // bytes that did not change, and the rule; 0 is a value
}

type Part[T any] struct {
	Source string // "core", "client" or "example"; empty when not recorded
	None   bool   // does not apply, such as the click of the first page
	Value  *T
}

type Decision struct {
	Rule    string // an id that the code prints
	At      string // the slot
	Applied bool
	Because string // empty only for the last rule of a list, "None of these"
	Code    Location
}
```

- **Every part says where it came from**, because one record mixes a server half, a browser half and, in the example app, example data.
- **The rules are not in the contract.** It fixes the form of a decision. The ids and the words come from the lists that the code prints (M2). Until a stage prints its list, the example brings one.
- **The number of an update** is one count for the app process, so two tabs never share one and `/updates/4` is enough. The line "update number" is green only when the server and the browser have the same number. The browser's half joins by it from M2. While that half is missing, the tool says "waiting for the browser".
- **The 52 lines.** A line is one thing that the tool must show from the real code, for example "the data of Diff" or "the rules of Diff". The mockup lists them in `PARTS` in `mockup/index.src.html`. There are four kinds:
  - 13 lines for the data that goes into and comes out of a stage.
  - 23 lines for a list of rules, with the decision of each rule.
  - 6 lines for the check of a stage.
  - 10 other lines. Four are about the page: the page before, the page after, the correct page and the verdict. Six are about the update: the slot names, the sizes, the update number, the bytes that did not change, the reason of a fault and the reason of extra data.

  A test makes sure that each line has a field in the types above, so that each line has a place for its data.

## How a line turns green

One table holds each line with its milestone and its state. `TestContract` runs the example app through the live handler and a real browser. The driver clicks and compares. It supplies no value: the recorder of the mockup does render the correct page and read the DOM itself, so that part does not move in.

A line is judged over all five updates and the planted cases. A part with the source `example` counts as nothing:

| Table says | The run gives | Test |
|---|---|---|
| red | nothing, or only a part | passes, and prints "expected red, M3b" with what is missing |
| red | all of it, as expected | fails: "turn this line green" |
| red, its milestone is open | all of it, but not as expected | passes, and prints the difference |
| green | all of it, as expected, with `None` where the answer has `None` | passes |
| green | anything else | fails |

- A second test fails when the table marks a milestone as done and one of its lines is red.
- What "as expected" means: the slot, the rule id and `Applied` are equal. Values and pages are equal. `Because` is not empty, and its words are not compared. The code location is compared by function name.
- **Planted cases**: #622 put back, one broken stage for each of the six checks, and one rule that sends a full row. A check line is green only if the check passes on good data and fails on its planted case. "Unchanged bytes", "reason of extra data" and "reason of a fault" use these cases too, because M3b removes the extra bytes of update 3 and the current code has no fault.
- Each rule list shows how many of its rules a run reached ("5 of 9"). The five updates reach 43 of 120. The milestone that owns a list adds a small case for each other rule, or deletes the rule.
- The table is printed into the progress table of `details/roadmap.md`, so no box is ticked by hand.

**Who owns an answer.** M0b records the five updates again on the version that it ships on, and corrects the hand-written answers of update 4. Only `bug-622` keeps the v0.39.6 recording. The answers of a later milestone are a picture until its full plan replaces them, and the owner approves them with that plan. A plan also lists the green lines whose answer it changes: M2 adds a number to the message, M3b changes the messages, and M5 gives each message a kind and a reference.

**A line can go away.** A milestone that deletes the code behind a green line removes or replaces the line in its full plan, and the totals change on every page. One case is known: M2 makes the list "Can the client change only these rows?" green, and M4 deletes that path.

**Update 3 gets its full answer in M3b.** In M2 its verdict is "correct", and its size has two parts: the changes and the reply. M3b adds "too large" and the unchanged bytes.

Two sets of data exist, because #622 is fixed in v0.39.7:

- `example`: the five updates on the version of the day. The test uses it.
- `bug-622`: today's recording on v0.39.6. The tool shows it as a saved record.

## Refactors

**core**
- Record the five updates again on the version of the day, and correct the answers of update 4.
- Add the package with the types above, the table, the example and the requests of the debug page. Off by default.
- Add the first real producer: the click and the message as the server sees them. It fills 4 lines (the data of Click, Send the click, Encode and Send), and proves the way from the code to the tool.
- Add a command that starts the example app with the tool on. `TestContract` runs the same app, so the page that a person opens and the page that the test checks are one.
- Move `mockup/index.src.html` in as the page. It reads `GET /updates` in place of the embedded file.
- Put the browser test in a module of its own with its own CI job, as `e2e/docker` does, because `go test ./...` runs in the pre-commit hook. It uses the released client, and from M1 the client branch with the same name. Three planted errors sit in client stages (Merge, Render, Change the page), so the client gets a switch that only its test build has. M4 adds it, with the checks of those stages. Until then their lines are red and need no planted error.
- The table lives in core. So M4 and M5 each have a small core change, on the branch with the same name, that marks the client's lines as green.

**client, lvt, handcar, tinkerdown, docs**
- No change.

**devbox**
- Run the example app as a systemd user service that starts again after a reboot. It listens on the private network address only, at a fixed port, and never on `0.0.0.0`.
- Update it after each merge into core or the client, from main of both. The page shows the two commits that it runs.

## Done when

- The running copy answers at its fixed address after a restart of the service, and shows the merged commits.
- `TestContract` passes and prints 4 green and 48 red lines.
- Two planted changes make it fail: a green line that loses its value, and a red line that gets the expected one.
- A chromedp test opens the saved record of #622 and reads "The fault starts at Diff". It runs at phone width too.
- With the option off, `scripts/bench_gate.py` shows no slower update.

## Risks

- **Medium: the contract freezes the wrong shape.** It is written before the stages exist in code. Act: it has a version, and the full plan of each milestone names its changes to the contract.
- **Medium: an answer written by hand is wrong.** 22 of the 106 rules that came from the design document were. Act: an answer is checked against the code when its milestone's plan is written, and it changes in its own commit with the reason.

## Decisions

You decided all three on 2026-12-20.

- M0b is a step of its own, right after M0.
- The tool is a debug page in core. The API keeps a command in lvt or a separate app possible.
- A copy of the example app with the tool runs all the time on the devbox.
