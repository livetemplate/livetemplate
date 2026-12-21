# M3a: one function for the server stages

M3a puts the server stages into one function that reads from top to bottom, and moves every check of a template to startup. It changes nothing on the wire. This is a brief. Its full plan is written when M2 lands.

After it, the server side of an update reads like this:

```go
data   := Data(state)
tree   := Build(program, data)
patch  := Diff(record, tree)
bytes  := Encode(patch)
record  = Retain(tree)
```

## Refactors

**core**
- Put stages 2 to 6 in one function, and make the live handler, every test and every fuzz loop call it. This is design step 3: 13 functions and 327 lines today, with 16 test files that reach past them.
- Cut the part of the page that updates once, in Compile. This is design step 5. Today the same cut is made four times, in `template.go` and `internal/build/wrapper.go`.
- Keep the template text, file and line of each slot in the compiled program, down to the slots inside a row. The record of M2 names slots by it. Today a slot has only a number after the parse.
- Check the update program at startup. Today a template that updates cannot run still starts, and then sends the whole page each time. Delete that fallback: `internal/build/html_diff.go`, `html_segmentation.go` and their tests, about 445 lines.
- Give the compiled template its own type, apart from the state of one connection. `Clone` copies 16 of 25 fields by hand today.
- Let Build read the state directly and call a method when a slot needs it. A method in a hidden branch is then never called, and a method can take an argument. This is new work: the design document needs a step for it.
- Give an error at startup when a template uses a field that the framework leaves out, such as one tagged `json:"-"`. Today the page shows an empty value. Two features of handcar's editor have never worked because of this.
- Build the data once for the first page. Today it is built twice, and each method runs twice.
- Give the update program the functions of component templates. Today it does not know them, so lvt's data table, breadcrumbs and timeline send their whole HTML on every update. Without this, an app that uses one of them would not start after M3a.
- Teach Build to loop over a number, a channel and an iterator. Only the fallback covers these today, and a check at startup cannot find them, because they depend on the data.
- Let `New` take template text, not only files.
- Compare decisions: the same inputs give the same M2 record before and after the move.
- Delete 34 functions that only tests call, about 421 lines.
- Rewrite the docs that teach the five-phase model: `CLAUDE.md`, `ARCHITECTURE.md`, `CODE_STRUCTURE.md`, `CONTRIBUTING.md`, `docs/README.md`, the performance page and the contributor walkthrough.

**client**
- No change.

**lvt**
- Add a test of a live update for the data table, the breadcrumbs and the timeline.
- The toast component hands out its text for exactly two calls in one render. Change it, because Build will call it once.
- The debug skill's test checks only exported names, and runs in CI. Today it pins 8 core files, and no CI job runs it.

**handcar**
- Call methods with an argument in templates: `{{$.KeyHint "markUnread"}}` in place of `{{index $.KeyHint "markUnread"}}`. That replaces 26 lookups at once, and up to 65 more later. 34 methods that return a map exist for this reason.
- Remove the early returns, and most of 59 comment lines, that exist because the framework calls a method on a page that does not use it.

**tinkerdown**
- Delete the second registration of template functions (25 lines and a test file). A function missing from it turns a block into one HTML string today, with no error.
- Compile each block once for a page. Today every connection compiles every block again.

**docs**
- Rewrite the template support page: six caveats about the fallback become "the app does not start".
- Drop three caveats about methods in templates.

## What it breaks

- A template with `{{break}}` or another construct that updates cannot run now fails at startup. Today its first page works and a later update can fail.
- Lowercase `json` names at the top level of the state may stop working in templates. Each app is searched before the change.
- The cut of the live region can move for a page with no `</body>` tag.

## Done when

- core: `grep -rn 'CreateHTMLStructureBasedTree\|ShouldIncludeStatics' --include='*.go' .` finds nothing. A test calls a method with an argument in the page and in an update, and counts zero calls for a method in a hidden branch.
- handcar: `grep -rn 'index \$.KeyHint' templates` finds nothing, and no HTML golden changed.
- tinkerdown: `grep -n 'getComponentFuncs\|fstest.MapFS' internal/server/websocket.go` finds nothing.
- docs: the suite on port 8080 passes on the new core.
- All: every wire fixture of M1 is byte for byte the same.

## Questions for you

- Does `$` inside a called template mean the page state, as LiveTemplate does today, or the argument, as `html/template` does? handcar depends on today's rule in 29 calls. I suggest keeping it, and writing it down.
- Where does `html/template` still run on an update, as a check of Build? I suggest tests and development mode, because M6 needs the comparison. In production it stops, and the title then needs another source. Today its output gives the title and the fallback.
