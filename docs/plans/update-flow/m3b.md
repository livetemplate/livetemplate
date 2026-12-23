# M3b: the server has a correct copy of the page data

M3b makes sure that the server knows which data the browser has. It changes the messages more than the other steps.

## The problem

The server sends only the changes. To find them, the server has a copy of the data that it sent to the browser. If this copy is incorrect, the server sends an incorrect change, and the user sees incorrect data.

Lists are the primary cause. This is an example:

```html
<ul>{{range .Tasks}}<li>{{.Text}}</li>{{end}}</ul>
```

The message has two forms:

| | What the message contains |
|---|---|
| With tasks | One list. It contains the `<ul>` and the rows. |
| Without tasks | Only HTML: an empty `<ul>`. The message does not tell that a list belongs there. |

When the first task arrives, or when you remove the last task, the form changes. The server and the browser each had bugs at this moment. We fixed four of them: #542, #555, #619 and #621. But the cause is still there.

There is a second cause. 12 functions decide what the browser already has, and they do not always agree.

I found a new bug of this type on 2026-12-20, when I compared the rules in the [mockup](m6.md#what-you-see) with the code. This template shows the same tasks in one of two lists:

```html
{{if .Grid}}{{range .Tasks}}<b data-key="{{.ID}}">{{.Text}}</b>{{end}}
{{else}}{{range .Tasks}}<i data-key="{{.ID}}">{{.Text}}</i>{{end}}{{end}}
```

When `.Grid` changes, the server sends an empty message, and the page does not change. This is the cause: the copy on the server contains only the keys and a short code for the data of each row. The data of each row is the same as before. Only the HTML is different, `<b>` or `<i>`, and the copy does not contain the HTML. Thus, Diff finds no change.

Core v0.39.10 fixes this bug (#628). Before v0.39.10, a developer can give the two lists different keys, for example `data-key="grid-{{.ID}}"`. The update is then correct.

## The code after this step

- A slot is a location in the template for a value. Core finds all slots when the app starts. After that, the data can fill a slot, but it cannot add or remove one. Thus, the message of a list has one form: the `<ul>`, with the list in it. The list can be empty.
- A slot can contain one of three things: a text, a part of the page, or a list. Today, the code must guess which one it is.
- One function decides what the browser already has. A test fails if a person adds a second function for this.
- The copy on the server gets its own type, and it contains the HTML of the rows of each list. It changes only after core writes the message.
- Core makes the key of a row one time, in Build.
- Core writes each message one time, in one location. Today, six locations do this work.

Build, Encode, Diff and Retain then have the [seven kinds of part](roadmap.md#the-parts-of-each-stage), for example rules, decisions and promises.

## The contract for the messages

One Go file defines the messages. It contains the changes to a list, the kinds of value, the reasons and the names of the key attributes. A command makes the types for the client from this file. If a person changes the Go file and does not run the command, a test on GitHub fails.

## What changes for an app

- If the versions of core and the client do not agree, the browser console and the server log show a warning. The app does not stop, and its users can see incorrect lists. Only the console and the log show the warning.
- An update can change the `<html>` and `<body>` tags. handcar needs this for its theme.
- The client does not examine rows that did not change.
- An app with its own connection, such as tinkerdown, can use the same code for an update. Today, the messages of tinkerdown repeat the same HTML for each row. For a table of 200 rows, the target for the first message is less than 25,000 bytes. Today, it is approximately 174,000 bytes.

## What can break

- A page with an old client shows incorrect lists. Thus, I release the new client and the new core on the same day, and each app moves to the two versions together.
- High risk: large lists can become slow. Today, the list is the first item in the message. In the new message, the `<ul>` is first and the list is in it. The fast code of the client examines only the first item. Thus, it does not find the list.

  I prevent this with an earlier release of the client. With the old messages, it skips all rows without changes. A speed test must pass before I change the messages.
- Today, core accepts many attributes as the key of a row, for example `id`, `data-id` and, by error, `data-testid`. After M3b, fewer attributes can be the key of a row. `data-key` always stays, and the full plan gives the full list. All other rows need a `data-key`. Without it, an update can replace the full row, and the user can lose text in it. Three lists in handcar need a `data-key`, and I add it.
- After M3a, the core function `Page.Update` returns only the data. After M3b, it returns the full message. tinkerdown uses this function, and I change it at the same time.
- I delete the core functions `PublishGlobal`, `PublishToGroup` and `PublishToUser`. They send an incorrect page today, and only tests call them.
- After M3b, an old client gets no security fixes, unless I prepare a way for this before M3b. Question 4 is about this.

## Tests

- The 8 lines of this step in the [list of the tool](m0b.md#from-red-to-green) are green.
- In tests and in development, core applies each change to its copy and compares the result with the new data. If they are different, it reports an error. The random test from M1 runs with this comparison. This is the check of Diff.
- Core reads each message again and compares it with the changes. This is the check of Encode.
- All browser tests of the apps pass on the new versions.
- An update of a large list is not slower than before.
- The [four conditions](roadmap.md#the-parts-of-each-stage) are true for Build, Diff, Encode and Retain: the document is true, each rule records its decision, each promise has a test, and an update is not slower.

## Known bug that comes before M3b

You decided on 2026-12-20 that the bug of the two lists gets a small change with its own release, after M0 and before M0b. Core v0.39.10 has this change (#628). When the row HTML of a list changes, the server now sends the whole list. The copy on the server did not need the HTML of the rows, because it already kept the HTML of the list. The speed test found no slower list.

## Questions for later

You can answer later. I ask these questions in the full plan. Question 4 needs an answer before M3b starts:

1. Do you agree to one form for the message of a list? An open page with an old client can show incorrect lists until the user loads the page again. I recommend yes. With two forms, the same type of bug can occur again.
2. Go has two ways to write the three things that a slot can contain: an interface, or a struct with a field for the kind. I measure the speed of the two ways first, and then you select one.
3. When a hidden part of a page opens again, core sends all of it. For the Library in handcar, this is approximately 69 KB. Does M3b change this? I have no recommendation yet.
4. Do you want security fixes for an old client after M3b? If you say yes, I must prepare a way to release them before M3b starts. I recommend no, because all your apps move in M3b.

[Details for the agent](details/m3b.md)
