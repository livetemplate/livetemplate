# M3a: one engine, and one function for an update

After M3a, a template that works when the browser loads the page also works in an update. The server code for an update is in one function that you can read from top to bottom.

You approved a shorter version of this page earlier. After that, I made seven trial versions of the code, and they showed a simpler solution. This page is different from the approved one in these points:

- **One engine.** Go's `html/template` also makes the updates. Our own engine goes. The earlier page kept the two engines.
- **`{{break}}`, `{{continue}}` and fields with the tag `json:"-"` work.** The earlier page said that such an app does not start.
- **A wrong field name stops the app at the start**, if the Go types show the mistake. Today, the page shows an empty place.
- **handcar and tinkerdown change after the release of M3a.** The earlier page had them in this step.

## The problem

Today, core has two engines for the same template. `html/template` of Go makes the first page. Our own code makes the updates. Our code must do all that `html/template` does. It does not.

This is an example. A page shows a summary with two numbers:

```html
{{with .Summary}}<p>{{.Added}} added, {{.Removed}} removed</p>{{end}}
```

When the two numbers are 0, the first page shows "0 added, 0 removed". The next update removes the text, because our engine thinks that `.Summary` is empty. handcar has this bug. M3a repairs it with no change in handcar.

The trials found more than 30 types of template with a difference. For some of them, the server sends the full page in each update. Our engine also had to escape each value in the same way as `html/template`. In v0.39.8 it did not, and that was the security bug.

There are two more problems:

- The template does not read the state of your app. Core first copies the state into a map, and the template reads the map. Thus, a wrong name gives an empty place, a method cannot have a value, and a field with `json:"-"` is not there.
- The steps of one update are in 12 different functions, and many tests use only some of them. Thus, a test can miss a bug.

## Your decisions

You decided these seven points on 2026-12-23. The points 2, 3 and 7 are the rules of Go, and they come from one change: the template reads the state itself.

1. `html/template` with marks makes the updates.
2. A wrong field name stops the app at the start.
3. A method with an error stops the page or the update.
4. `$` is always the state of the page.
5. The options of `New` replace the seven functions that change a template later.
6. Core stops adding `aria-invalid`, and the template does it.
7. The `json` names of fields stop working in templates.

## The code after this step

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

| What the template or the app has | Today | After M3a |
|---|---|---|
| `{{break}}`, `{{continue}}`, a loop over a number | The full page in each update, or an error | A normal update |
| A method with a value, `{{.Hint "save"}}` | An error | The value |
| A field with the tag `json:"-"` | An empty place | The value |
| A name that does not exist, `{{.Titel}}` | An empty place | The app does not start. The error gives the file and the line. |
| A method that gives an error | An empty place | The full page or the full update stops, and not only this place |
| The `json` name of a field, `{{.title}}` for `Title` | The value | The app does not start. The error gives the correct name. |
| `$` in a template that another template calls | The state of the page. In a template that calls itself, the value that the call gives. | Always the state of the page |
| A form field with an error | Core adds `aria-invalid` to the first page only | The template adds it with `{{.lvt.AriaInvalid "name"}}`, on the page and in updates |
| `tmpl.Funcs(…)` after `New` | Works | An option of `New`: `WithFuncs(…)` |

- **Wrong names.** Core cannot find each wrong name at the start. For example, the Go types say nothing about a field of the type `any`. Then the error comes when that part of the template operates. A key that a map does not have stays an empty place.
- **Methods with an error.** The user of the app sees a short fixed text and not the Go error. The server log has the Go error. An update that stops sends nothing, and the next good update sends all the changes.
- **The meaning of `$`.** In Go, `$` is the value that the call gives. LiveTemplate is different today, and handcar uses this in 23 calls. I keep our rule, and I remove its one exception.
- **The functions that go.** These are `Funcs`, `Parse`, `ParseFiles`, `ParseGlob`, `ParseFS`, `Clone` and `SetUploadRegistry`. The first five change a template after `New` examined it. The last two are not necessary with `p`. tinkerdown, four docs examples and the generated apps of lvt call them, and I change these. handcar calls none of them.
- **`aria-invalid`.** 21 files in docs and lvt use the helper now. Three pages show form errors without it, and I add it there.

## The speed

I measured a trial version with pages of handcar on this computer on 2026-12-23. The time is for one update:

| Page | Today | After M3a |
|---|---|---|
| A small page | 3.5 ms | 2.3 ms |
| Changes in a file of 1,000 lines | 170 ms | 110 ms |
| A Markdown page of 300 blocks | 30 ms | 26 ms |

The start of handcar takes less than 0.1 seconds more. An open page with 1,000 rows keeps 24 KB on the server. Today, it keeps 236 KB.

## The work

1. **The tests.** I write tests with 175 types of template, and with approximately 200 templates from core, lvt and the docs. I also repair the generated apps of lvt, which start a page handler for each request.
2. **The engine.** The old engine stays until the two engines make the same messages, apart from the changes in the list below. Then I delete approximately 2,600 lines and add approximately 700.
3. **The state.** The template reads the state of the app directly.
4. **One function.** All updates and all tests use it.
5. **The names.** The log and the visualizer show the text, the file and the line of each changed location, for example `page.tmpl:2 {{range .Todos}} in <ul>: 48 bytes`. Four more checks of the visualizer become green, 27 of 52.
6. **The functions for apps and the docs.** I also rewrite the guide for new contributors.

All this work stays on branches on your computer. The release is a separate step, and it waits for you. After it, handcar removes 26 workarounds from its templates, and tinkerdown prepares each template one time for all connections.

## What can break

- **An app can stop on an error that was an empty place before.** A program compared the templates of handcar and the docs with their Go types, and it found no wrong name. I examine all apps again before the release.
- **Some messages change.** Most of them belong to templates with an incorrect or slow update today. Some templates work today and will give an error: a `json` name, `{{len .}}` or `{{index . "X"}}` on the state itself, and a template that calls itself more than 128 times. I found none of these in your apps. The [full plan](details/m3a.md#messages-that-change) has the list. For all other templates, each message is the same, byte for byte. A test compares them with the saved messages of M1.
- **Go can change.** Core finds a mark by its address in memory, and this works only if Go writes the text of a template without a copy. Go does not promise this. If a new Go version changes it, the app does not start. Thus, it cannot show incorrect data. A test with the next Go version finds this early.
- **A loop over a number such as 5,000,000,000 fills the memory.** Go has the same problem today on the first page. The docs give a warning.

[Details for the agent](details/m3a.md)
