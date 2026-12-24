# M3b: correct replies, small messages, and checks for each stage on the server

The code of M3b is ready on local branches, and nothing of it is on GitHub. It repairs five faults in the replies of the server, and parts of two more. For most lists, the message for a changed value contains only this value, and not the full row. The tool that shows each update has its last two checks on the server. You do not have to change a template of an app.

This plan is new, and it is smaller than the plan of 2026-12-20. You decided three things about it on 2026-12-24. They are at the [end of this page](#your-decisions-of-2026-12-24).

## Why the plan is smaller

The primary subject of the old plan was a new form for the message of a list. The old plan said that the form of today causes bugs, and it gave four examples. All four have a repair now.

I tested if more such bugs exist. A random test made approximately 100,000 updates of templates with many lists of this type. Each page was correct. I left out one bug of the client that has a different cause, and M4 repairs it.

Thus, the new form repairs no bug that we know. It also stops a fast part of the client for some lists, until M4 changes the client.

## The faults that M3b repairs

"Today" on this page is the code of M3a, which is not released. I saw faults 1 to 4, 6 and 7 in trials with this code and a simulated browser. I found fault 5 when I read the code. M3b tests faults 1 to 5 in Chrome.

A page usually has a WebSocket, which is a connection that stays open. If that is not possible, the page sends usual HTTP requests. Faults 5 to 7 occur only when a page sends such requests.

| | What occurs | The user sees today | After M3b |
|---|---|---|---|
| 1 | A template has an error after a click | The form stays locked, and no message comes | The form opens, and the app can show an error |
| 2 | An upload arrives, but the action of the app fails | The app reports a success | The app shows its error |
| 3 | The user clicks too frequently, and the server refuses the click | The form stays locked | The form opens, and the app can show an error |
| 4 | A change from a different person arrives while a form waits for its reply | The form opens too early, and the text in it is gone | The page changes, and the form continues to wait |
| 5 | The server or the network fails | The form stays locked | The form opens, and the text stays in it |
| 6 | The user loads the page again | The next change can be missing | The next change is correct, if the app is open in one tab |
| 7 | A reply does not arrive | The next change can be missing | The server sends the full data, if it sees that the connection stopped |

Three parts stay until M5:

- **Two tabs.** Without a WebSocket, a change in one tab can be missing in the other.
- **A small reply that does not arrive.** The server frequently cannot see this. In M5, the browser tells the server the number of the last message that it got.
- **Other replies.** The reply to an upload, or to a text that the user types, can still open a waiting form too early.

I also remove the core functions `PublishGlobal`, `PublishToGroup` and `PublishToUser`. They send the same finished page to more than one browser, and that page can be incorrect. No app calls them.

## Smaller messages

Most lists have rows of one type, and each row has a `data-key`. When you change one value in such a list, the server sends all values of the row today. After M3b, it sends only the changed value.

This is the result of a trial. The list had 1,000 rows with four texts in each row:

| | Today | After M3b |
|---|---|---|
| The data in the message, for one changed text | 89 bytes | 38 bytes |
| The data in the message, for one changed text in each row | 85,567 bytes | 31,897 bytes |

A full message has approximately 65 more bytes, which do not change. If a row has more texts, the difference is larger. If a row has one text, there is no difference. A row without a key is still removed and added again.

The server needs more memory for this. Decision 2 has the numbers.

## One message for all apps

tinkerdown sends the messages through its own connection. It calls the core function `page.Update`, which returns an older form of the message. This form repeats the same HTML for each row. For a table of 200 rows, the first message is approximately 174,000 bytes.

After M3b, `page.Update` returns the same form that all other apps get. For this table, the message now has 20,157 bytes. I change tinkerdown when it moves to the new core.

## The checks for the tool

After M3b, the tool shows which stage on the server has the bug. There are two new checks:

- **Diff.** The old copy plus the changes must be equal to the new data.
- **Encode.** Core reads the message again, and it must be equal to the changes.

The checks operate only in tests, and when you start the tool or its log. The tool has a list of 52 lines that must become green. Today, 27 are green. After M3b, 34 are green, and M4 and M5 do the others. Some example answers of the tool change, and I show you each one.

## What moves to M4

M4 writes the code of the browser again. These six parts of the old plan are useful only together with that code. If I do them now, I do them two times.

| Part | What you do not have until M4 |
|---|---|
| The new form for the message of a list | Nothing that you can see |
| One Go file for the messages, which makes the types of the client | A person can change a message in core and forget the client. The tests find most of these errors |
| One list of attributes that can be the key of a row | Core accepts eight attributes, and the client accepts two. Rows with the other six are correct, but the client frequently changes more of the page than necessary |
| One function that decides which HTML the browser has, and one key for each row that core makes one time | Nothing that you can see. This makes the code simpler |
| Changes to the `<html>` and `<body>` tags in an update | handcar keeps its own code for the theme |
| The warning when core and the client do not agree | No warning. The messages of M3b also operate with the client of today |

The warning moves to M4, because M4 is the step where an old client can stop working correctly.

## What can break

- **An app that listens to each update.** Core tells the script of the page if an update was a success. After M3b, only the first message and the reply to an action have this result. A change from a different person, a timer or background work has no result. The layouts of lvt use it, but only for their own form. I examined your apps on 2026-12-24, and none uses the result of a message that is not a reply.
- **An app with its own code for Redis.** Redis connects two or more servers of the same app. Two Go interfaces for this code lose functions, and one gets a new function. I found no app that has such code.
- **The speed.** An update must not be slower than after M3a. I compared 173 speed tests. None uses more memory, 75 are faster, and none is slower by more than the limit of 5%.

## Your decisions of 2026-12-24

1. **The size of M3b.** The six parts in the table move to M4. This includes the warning for different versions.
2. **Memory for smaller messages.** The server keeps a long number for each text of a row. This is one page with 1,000 rows:

   | | Memory, 4 texts in a row | Memory, 11 texts in a row | Changed data, 4 texts |
   |---|---|---|---|
   | Before | 40 KB | 40 KB | 89 bytes |
   | After M3b | 65 KB | 122 KB | 38 bytes |

3. **The release.** All work stays local, and M4 comes after M3b. Your apps stay on the old versions until you decide on a release. The last part of M6 needs handcar and tinkerdown on the new core, so the release must come before that part.

[Details for the agent](details/m3b.md)
