# M3a: one engine, and one function for an update

After M3a, a template that works when the browser loads the page also works in an update. The server code for an update is in one function that you can read from top to bottom.

You approved a shorter version of this page earlier. After that, I made seven trial versions of the code, and they showed a simpler solution. This page is different from the approved one in these points:

- **One engine.** Go's `html/template` also makes the updates. Our own engine goes. The earlier page kept the two engines.
- **`{{break}}` and `{{continue}}` work.** The earlier page said that such an app does not start.
- **A field with the tag `json:"-"` works.** The earlier page said that such an app does not start.
- **A field name that does not exist stops the app at the start.** Today, the page shows an empty place.
- **handcar and tinkerdown change after the release of M3a**, because they need the new functions. Before the release, I test them only on temporary branches.

## The problem

Today, core has two engines for the same template. `html/template` of Go makes the first page. Our own code makes the updates. Our code must do all that `html/template` does. It does not.

This is an example. A page shows a summary with two numbers:

```html
{{with .Summary}}<p>{{.Added}} added, {{.Removed}} removed</p>{{end}}
```

When the two numbers are 0, the first page shows "0 added, 0 removed". The next update removes the text, because our engine thinks that `.Summary` is empty. handcar has this bug. M3a repairs it, and handcar does not have to change.

The trials found more than 30 types of template with a difference. For some of them, the server sends the full page in each update. Our engine also had to escape each value in the same way as `html/template`. In v0.39.8 it did not, and that was the security bug.

The second problem: the steps of one update are in 12 different functions, and many tests use only some of them. Thus, a test can miss a bug.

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
| A method that gives an error | An empty place | The page or the update stops with this error |
| The `json` name of a field, `{{.title}}` for `Title` | The value | The app does not start. The error gives the correct name. |
| `{{$.Title}}` in a template that calls itself | `$` is the value that the call gives | `$` is the state of the page, as in all other templates |
| A form field with an error | Core adds `aria-invalid` to the first page only | Core adds nothing. The template uses `{{.lvt.AriaInvalid "name"}}`, which works on the page and in updates. |
| `tmpl.Funcs(…)` after `New` | Works | An option of `New`: `WithFuncs(…)` |

Core can find a wrong name at the start only when the Go type shows it. In other locations, for example a field of the type `any`, the error comes when that part of the template operates. A key that a map does not have stays an empty place.

When a method gives an error, the user of the app sees a short fixed text and not the Go error. The server log has the Go error. An update that stops sends nothing, and the next good update sends all the changes.

These functions go, because each of them changes a template after `New` examined it: `Funcs`, `Parse`, `ParseFiles`, `ParseGlob`, `ParseFS`, `Clone` and `SetUploadRegistry`. `WithFuncs` and `WithParseText` are new options of `New`. `ExecuteUpdates` becomes `page.Update`. Only tinkerdown, one docs example and tests use it.

The log of M2 then shows the text, the file and the line of each slot. A slot is a location in the template for a value:

```text
update 2: add, 133 bytes
  The page is correct.
  page.tmpl:2 {{range .Todos}} in <ul>: 48 bytes
    l3 sent: add the row
```

## The speed

I measured a trial version with pages of handcar on this computer on 2026-12-23. The time is for one update:

| Page | Today | After M3a |
|---|---|---|
| A small page | 3.5 ms | 2.3 ms |
| Changes in a file of 1,000 lines | 170 ms | 110 ms |
| A Markdown page of 300 blocks | 30 ms | 26 ms |

A second trial version was faster: approximately 25% on lists of 10,000 rows, and 2 to 10% on the pages of handcar. But it reads private parts of Go and contains a copy of the code that escapes values, so I did not select it.

The start of handcar takes less than 0.1 seconds more. An open page with 1,000 rows keeps 24 KB on the server. Today, it keeps 236 KB.

## The work

1. **The tests.** I write tests with 175 types of template, and with approximately 200 templates from core, lvt and the docs. Before the new engine, I also repair two things in lvt: the messages that close by themselves, and the generated apps.
2. **The engine.** The old engine stays until the two engines make the same messages, apart from the changes in the list below. Then I delete approximately 2,600 lines and add approximately 650.
3. **The state.** The template reads the state of the app directly.
4. **One function.** All updates and all tests use it.
5. **The names.** Four more checks of the visualizer become green. Then 27 of 52 are green. The other checks belong to later steps, mainly in the client.
6. **The functions for apps and the docs.** I also rewrite the guide for new contributors.

All this work stays on branches on your computer. The release is a separate step, and it waits for you.

## What changes in the other projects

- lvt: the data table, the breadcrumbs and the timeline send only their changes. For a table of 50 rows, one changed row sends less than 1 KB. Today, it sends 17 KB.
- lvt: the generated apps start their page handler one time, and not for each request.
- lvt: the messages that close by themselves (toasts) work when a page reads them one time or many times.
- Docs site: four examples use `WithFuncs`. The page about templates loses most of its warnings.
- handcar: 26 workarounds in its templates go, after the release.
- tinkerdown: it prepares each template one time for all connections, after the release.

## What can break

- **An app can stop on an error that was an empty place before.** A program compared the templates of handcar and the docs with their Go types, and it found no such name. I examine all apps again before the release.
- **Go can change.** The marks work because Go writes the HTML of a template without a copy. The documents of Go do not promise this. If a new Go version changes it, the app does not start. Thus, it cannot show incorrect data. A test with the next Go version finds this early.
- **Some messages change.** Most of them belong to templates with an incorrect or slow update today. But some templates work today and will give an error: a wrong field name, a `json` name, a method with an error, `{{len .}}` or `{{index . "X"}}` on the state itself, and a template that calls itself more than 128 times. I found none of these in your apps. The [full plan](details/m3a.md#messages-that-change) has the list. For all other templates, each message is the same, byte for byte.
- **A loop over a number with many zeros fills the memory.** Go has the same problem today on the first page. The docs give a warning.

## Tests

- 27 checks of the tool are green.
- The saved messages of M1 are the same, byte for byte.
- The random test of M1 also uses `{{break}}`, `{{continue}}` and loops over numbers.
- The tests of lvt, tinkerdown and the docs site pass, with the log off and with the log on. The visualizer shows one known error, which is older: the `upload-limits` page.
- No update is slower than in M2.

## Your decisions

The review has a card for each question, with my recommendation:

1. Do we use one engine, or do we repair our own engine?
2. Does a wrong field name stop the app at the start?
3. Does a method with an error stop the page?
4. Is `$` always the state of the page?
5. Do the options of `New` replace the seven functions that change a template later?
6. Does core stop adding `aria-invalid`?
7. Do the `json` names of fields stop working in templates?

[Details for the agent](details/m3a.md)
