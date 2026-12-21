# M3a: the server code for an update in one function

M3a puts the server code for an update into one function. Core also examines each template when the app starts.

## The problem

The code is in 13 functions, and many tests use only some of them. Thus, a test can miss a bug.

There is also a second problem. Some templates work when the browser loads the page, but not in an update. Examples are a template with `{{break}}` or `{{continue}}`, and a loop over a number. If core cannot use a template from the start, the server sends the full page for each update. If the bad part runs only later, for example in an `{{if}}`, that update fails. The app starts without an error, and the developer finds the problem late.

## The code after this step

One function contains the server stages from Data to Retain, in their sequence. M5 does the stage Send.

```go
data    := Data(state)            // read the data of the app
tree    := Build(program, data)   // put the data into the template
changes := Diff(serverCopy, tree) // find the changes
message := Encode(changes)        // write the message
serverCopy = Retain(tree)         // keep the new copy
```

`program` is the prepared template. `tree` is the template with its values. `serverCopy` shows the data that the browser has.

The stages Compile and Data also get the [seven kinds of part](roadmap.md#the-parts-of-each-stage), for example rules, decisions and promises. Compile prepares the template when the app starts.

Today, core finds the live part of the page in four locations. The live part is the part that updates can change. After M3a, only Compile finds it.

## What changes for a developer

- If a template works for the first page but not for an update, the app does not start. The error gives the reason. This includes a template with `{{break}}` or `{{continue}}`. A loop over a number works in an update after M3a.
- If a template uses a field with the tag `json:"-"`, the app does not start. Today, the page shows an empty location and no error.
- A template can give a value to a Go method, for example `{{.Hint "save"}}`. Today, this does not work in an update.
- The log of M2 shows the name of each slot from the template, for example `{{range .Todos}}`, and not a number.

The guide for new contributors is not correct: it explains five phases that the code does not have. I write it again. M3b, M4 and M5 then each add their stages.

## What changes in the other projects

- handcar replaces 26 workarounds in its templates with direct calls of a Go method.
- tinkerdown prepares each template one time for a page, and not for each connection.
- Three components of lvt send only their changes: the data table, the breadcrumbs and the timeline. Today, they send all their data.
- The docs site deletes three warnings about templates. Six other warnings change. They tell the developer that the app does not start.

## What can break

- Some apps that start today do not start after M3a. There are two causes: a template that does not work in an update, or a field with the tag `json:"-"`. The full plan gives the list of such templates.
- Today, a template can use the `json` name of a field, for example `{{.title}}` for the field `Title`. After M3a, this can stop, and the developer must then write `{{.Title}}`. I decide this in the full plan, after I examine your apps.
- If a page has no `</body>` tag, core can select a different live part. A part of the page then starts or stops to update.
- Core calls a Go method in a template one time for the first page. Today, it calls the method two times. The short notices of lvt need the two calls today, and I change them.

Before the release, I examine all your apps for these cases.

## Tests

- The 4 lines of this step in the [list of the tool](m0b.md#from-red-to-green) are green.
- M1 saves a set of example messages. M3a must write the same messages, byte for byte. Only the cases in this document can be different.
- For the same data, the log of M2 gives the same decisions before and after M3a.
- All browser tests of the apps pass.
- Core always does the check of Build in tests and in development. Question 2 is only about production. It compares the HTML of the new tree with the page from `html/template`.
- Compile and Data are complete: the document is true, each rule records its decision, each promise has a test, and an update is not slower. These are the [four conditions](roadmap.md#the-parts-of-each-stage).

## Questions for later

You can answer later. I ask these two questions in the full plan:

1. Template A calls template B with `{{template "B" .User}}`. In B, our `$` is the data of the full page. In the templates of Go, `$` is only `.User`. Do we keep our meaning? I recommend yes, with an explanation in the docs. handcar uses our meaning in 29 locations.
2. Today, core makes the page two times for each update: with our code, and with `html/template` of Go. We use the second page as the correct page.

   Before core makes it, core puts template B into template A. Thus, `$` has our meaning in the two pages. An exception is a template that calls itself, and the full plan decides this case.

   Today, core does not compare the two pages. It uses the second page for the title, and when our code fails. After M3a, core uses it only to find bugs. I recommend to make it in tests, in development and when the log of M2 is on. In production, I recommend to stop it, because it uses time. You lose no protection that you have today. Do you agree?

[Details for the agent](details/m3a.md)
