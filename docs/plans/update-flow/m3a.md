# M3a: one engine, and one function for an update

The code of M3a is ready on local branches, and nothing of it is on GitHub. A template that works when the browser loads the page now also works in an update. The server code for an update is in one function that you can read from top to bottom. Your answers of 2026-12-24 are in the code too. The next step is the plan for M3b.

## The problem

Before M3a, core had two engines for the same template. `html/template` of Go made the first page. Our own code made the updates. Our code had to do all that `html/template` does. It did not.

This is an example. A page shows a summary with two numbers:

```html
{{with .Summary}}<p>{{.Added}} added, {{.Removed}} removed</p>{{end}}
```

When the two numbers were 0, the first page showed "0 added, 0 removed". The next update removed the text, because our engine thought that `.Summary` was empty. handcar has this bug until it moves to the new core.

The trials found more than 30 types of template with a difference. For some of them, the server sent the full page in each update. Our engine also had to escape each value in the same way as `html/template`. In v0.39.8 it did not, and that was the security bug.

There were two more problems:

- The template did not read the state of your app. Core first copied the state into a map, and the template read the map. Thus, a wrong name gave an empty place, a method could not get an argument, and a field with `json:"-"` was not there.
- The steps of one update were in 12 different functions, and many tests used only some of them. Thus, a test could miss a bug.

## What you decided

You decided these seven points on 2026-12-23. The points 2, 3 and 7 are the rules of Go, and they come from one change: the template reads the state itself.

1. `html/template` with marks makes the updates.
2. A wrong field name stops the app at the start.
3. A method with an error stops the page or the update.
4. `$` is always the state of the page.
5. The options of `New` replace the seven functions that change a template later.
6. Core does not add `aria-invalid`. The template does it.
7. The `json` names of fields do not work in templates.

On 2026-12-24, you decided five more points:

1. **The next step.** I plan M3b, and all work stays on local branches. Your apps do not get the repairs of M0b to M3a until these branches are released.
2. **Pages from an older lvt.** The new lvt follows the new core on the same day. The pages that lvt v0.15.6 makes do not compile with the new core. The new lvt writes a fixed version of itself and of core into each new app, so this cannot occur again.
3. **The speed check of uploads.** Core now makes one copy of a request, and not three. Then I saved new numbers for the check. One thing is different: `ctx.ConnectRequest()` in an action has no form values. No app of yours reads them, and `ctx.GetString` has them.
4. **The location of a slot.** A slot is a location in the template for a value. `inspect.Slot` now gives the location in two fields, `File` and `Line`.
5. **Metrics.** `livetemplate_build_duration_seconds` and `livetemplate_fingerprint_mismatches_total` are gone. With them goes a hash of the full page that only the second one used. The hash took 7% of the time of a small update.

I also made the three small repairs that I told you about:

- **Which file is the page.** If no file of the page has a `{{define}}`, the first file is the page. A component library does not change this now.
- **Two sources for one page.** `WithParseFS` together with `WithParseFiles` is an error, and the app does not start.
- **A test with the newest Go version.** It found a small fault immediately: Go 1.27 prints a `{{with}}` differently, and one internal text of core was wrong. No page was incorrect. It is repaired. All tests except the browser tests pass with Go 1.27 and with the test version of 1.28. The browser tests pass with Go 1.26.

## The code of an update

```go
data    := p.data(state)     // the state of the app
tree    := p.build(data)     // html/template puts the state into the template
changes := p.diff(tree)      // find the changes
message := p.encode(changes) // write the message
p.retain(tree)               // keep the tree, to compare it with the next one
```

`p` is one open page in one browser. `tree` is the template with its values.

This is how one engine makes the page and the updates:

1. When the app starts, core puts small marks into the template, between the HTML and the values.
2. `html/template` writes the page with these marks.
3. For the first page, core removes the marks.
4. For an update, core cuts the text at the marks. The parts are the tree.

Thus, `html/template` escapes each value, and no code of ours does.

## What changes for a developer

| What the template or the app has | Before | After M3a |
|---|---|---|
| `{{break}}`, `{{continue}}`, a loop over a number | The full page in each update, or an error | A normal update |
| A method with an argument, `{{.Hint "save"}}` | An error | The value |
| A field with the tag `json:"-"` | An empty place | The value |
| A name that does not exist, `{{.Titel}}` | An empty place | The app does not start. The error gives the file and the line. |
| A method that gives an error | An empty place | The full page or the full update stops, and not only this place |
| The `json` name of a field, `{{.title}}` for `Title` | The value | The app does not start. The error gives the correct name. |
| `$` in a template that another template calls | The state of the page. In a template that calls itself, the value that the call gives. | Always the state of the page |
| A form field with an error | Core adds `aria-invalid` to the first page only | The template adds it with `{{.lvt.AriaInvalid "name"}}`, on the page and in updates |
| `tmpl.Funcs(…)` after `New` | Works | An option of `New`: `WithFuncs(…)` |

- **Wrong names.** Core cannot find each wrong name at the start. For example, the Go types say nothing about a field of the type `any`. Then the error comes when that part of the template operates. A key that a map does not have stays an empty place.
- **Methods with an error.** When a page load stops, the user of the app sees a short fixed text and not the Go error. The server log has the Go error. An update that stops sends nothing, and the next good update sends all the changes.
- **The meaning of `$`.** In Go, `$` is the value that the call gives. LiveTemplate is different, and handcar uses this in many of its templates. M3a keeps our rule and removes its one exception.
- **The functions that go.** These are `Funcs`, `Parse`, `ParseFiles`, `ParseGlob`, `ParseFS`, `Clone` and `SetUploadRegistry`. The first five change a template after `New` examined it. The last two are not necessary with `p`. An eighth function, `ExecuteUpdates`, is gone too, because `page.Update` does its work. On the local branches, the docs examples and the pages that lvt makes do not call these functions. tinkerdown and two test files of handcar still call them, and I change these after the release.
- **`aria-invalid`.** All forms in docs and lvt that show errors add it, on the page and in updates.

## The speed

I compared 48 speed tests of M2 and M3a on this computer, in ten rounds. No update is slower. Most updates take 15 to 40% less time:

| Update | M2 | M3a |
|---|---|---|
| A chat with 1,000 messages | 14.0 ms | 10.8 ms |
| A chat with 10,000 messages | 108 ms | 82 ms |
| 100 files with 500 lines each | 514 ms | 430 ms |
| Changes in a file of 1,000 lines, in handcar | 156 ms | 105 ms |

**The start of an app is slower.** handcar takes 450 ms from its start to its second update, and it took 388 ms. This occurs one time, when the app starts. A larger part of the work is now before the first person opens the page: `New` and `Handle` together take 420 ms, and they took 229 ms. M2 did the other part at the first update.

**An open page needs less memory.** An open page with 1,000 rows, with one text in each row, keeps 38 KB on the server. With full rows, as before M3a, it is 221 KB. This page said 24 KB and 236 KB before 2026-12-24, but that trial probably did not count the text of the keys. A test makes sure that the server keeps no rows.

## What is done

- **Core is smaller.** The code without tests has 3,300 lines less than after M2.
- **The tests.** A test compares approximately 180 types of template with Go's `html/template`. Ten of them are different because of your decision about `$` and because an empty value in a call shows nothing. A second test uses the templates of core, lvt and the docs. The tests of core, lvt, the docs site and tinkerdown pass with the new core. For tinkerdown and handcar, I used a temporary copy with the necessary changes. In handcar, one test fails. M1b, the step that moves your apps to the new versions, will repair it.
- **The names.** The log and the tool show the text, the file and the line of each changed location, for example `page.tmpl:2 {{range .Todos}} in <ul>: 48 bytes`. In the tool, 27 of 52 checks are green. The other 25 belong to M3b, M4 and M5.
- **Bugs in lvt apps.** A short message showed two times, and the edit form in a list of a parent page did not open. Both are repaired on the local branch.
- **The docs.** I wrote the guide for new contributors again, and a test compares its messages with the code.

These parts wait for the release: handcar removes 26 workarounds from its templates, and tinkerdown prepares each template one time for all connections.

## What can break

- **An app can stop on an error that was an empty place before.** A program compared the templates of handcar and the docs with their Go types, and it found no wrong name. I examine all apps again before the release.
- **A shared template that asks for the type of its value.** If two calls give it two different types, the app does not start. Go shows such a page. I found no app with this.
- **Some messages change.** Most of them belong to templates that had an incorrect or slow update. Some templates worked before and give an error now: a `json` name, `{{len .}}`, `{{range .}}` or `{{index . "X"}}` on the state itself, `{{$ := .X}}`, and a template that calls itself more than 128 times. I found none of these in your apps. The [full plan](details/m3a.md#messages-that-change) has the list. For all other templates, each message is the same, byte for byte. A test compares them with the saved messages of M1.
- **Go can change.** Core finds a mark by its address in memory, and this works only if Go writes the text of a template without a copy. Go does not promise this. If a new Go version changes it, the app does not start. Thus, it cannot show incorrect data. A test with the newest Go version, test versions included, finds this early. It starts to run when this work goes to GitHub.
- **A loop over a number such as 5,000,000,000 fills the memory.** Go has the same problem on the first page. The docs give a warning.

[Details for the agent](details/m3a.md)
