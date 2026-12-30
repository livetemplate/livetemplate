# Plan: M5f, files over HTTP

After M5f, a click does not wait behind an upload, and an action gets only the files that its own form shows. The owner's short page is [m5f.md](../m5f.md).

These words have one meaning here:

- A **field** is a name that the app declares with `WithUpload`.
- A **start** is the question of the client before the bytes: is this file permitted, and where does it go?
- A file is **kept** if it arrived and the server still has it for a later submit.
- The **page id** is the random id of one open page (M5b, decision 12). The **turn** of a page is its queue in the server: one action after the other.

Marks: (ran) is a test of 2026-12-25, (read) is only read in the code, (open) waits for a phase that nobody built yet. (ran, 2026-12-30) is a test of the second audit, with the code of that day. This page names functions and no lines.

## State

The owner answered the five questions on 2026-12-26, each as recommended (a). The owner approved the page on 2026-12-26. Done: the code of Phases A to C. `form-files.ts`, `file-rule.ts` and `progress.ts` are from 2026-12-30 (client `5b808fa`). No app uses the code of Phase A yet, because `handleHTTP` still has the old readers. A second audit on 2026-12-30 corrected decisions 1, 3, 5, 8, 10, 11 and 14, mostly because no field is stored after [M5i](m5i.md). Next: Phase D.

| Phase | What | Repos | Waits for | Status |
|---|---|---|---|---|
| A | One reader for all requests with files | core, only new files in `internal/upload/` | nothing | ☐ built, `/simplify` is open |
| B | The client modules: the request with progress, which files a form sends, the rule for the input | client, only new files | nothing | ☐ built. The four modules wait for a page that uses them. `/simplify` is open for `file-request.ts` |
| C | The generator and lvtpb | lvt | nothing | ☐ built, `/simplify` is open |
| D | The Chrome tests with the results of today. Then the server uses the reader and keeps files for a page | docs, core, client | A, and the core part of M5b Phase E | ☐ the sealed record of direct uploads is built, the rest is open |
| E | The client sends all files over HTTP. The old way goes | client, core, lvt, docs | B, D, M5d Phases C and E, [M5e](m5e.md) Phase C, because both change the code for a submit | ☐ |
| F | The rule for the input | client | E | ☐ |
| G | All suites, the speed, the docs | all | F | ☐ |

Today core answers a refused start on both transports, and M5f deletes the WebSocket half.

## What the audit found

| Fact | Mark |
|---|---|
| With 6 MB on a slow line, a click waited 7.8 s behind the parts in the WebSocket, and 9 ms with HTTP | ran |
| An app from the generator stops a request after 15 s (`ReadTimeout`). This never cut a WebSocket, but it cuts a file over HTTP. Core can move this limit, but only if each middleware has `Unwrap`. The middleware in the kits `multi` and `single` does not have it. The kit `simple` has no such middleware | ran, read |
| With HTTP/2, the write limit also ends a request in the middle of its body. A slow `OnUpload` ends it too, if the read limit goes on while core does not read | ran |
| If a file changes on the disk after the choice, Chrome cannot read it any more. The request fails like a broken network, each time | ran |
| Six uploads at once stop a click over HTTP until one ends, because Chrome opens six connections to a server. With two uploads, the click took 1 ms | ran |
| If a server refuses a file of 30 MB before it read all of it, Chrome shows the answer only with status 403 or 500. A redirect with 303 gave `ERR_CONNECTION_RESET` in 20 of 20 tries, because the server closed the connection. So core reads the rest first, for 30 s at most (`readRest`). This was on one computer, without a proxy | ran, 2026-12-30 |
| Without a WebSocket, core runs `Mount` before it reads the body. After a slow body, `takeChanges` puts the newer stored fields into the state. After M5i there are none, so the action starts from old data (`handleHTTP`) | read |
| If a middleware reads the form first, for example a check of a CSRF token, `MultipartReader` gives an error. The files are then in `r.MultipartForm` | ran |
| The streaming reader cuts a text of more than 1 MB without an error, and it has no limit for the number of fields (`StreamMultipart`) | read |
| PocketBase refuses a request of more than 32 MB, also for the pages of lvtpb. Its router also keeps a copy of each body: 16 MB in memory, and the rest in a file | read |
| The entries of a field have a random sequence, so `uploads[0]` can be each of two files (`GetEntries`) | read |

The attack on M5a has 24 findings (ran). M5a changed after it, and its tests now cover many of them (read). Four upload faults are still in the code (read): `MaxEntries: 1` after a file that arrived, a start over HTTP before the WebSocket opens, a submit before the answer, and a replacement before the answer. M5f replaces this code, so [the cases](#cases) test these and the repaired findings again.

## What the user sees

The progress moves, the page stays usable, and an error names its file:

```
+-----------------------------+   +-----------------------------+
| New record                  |   | New record                  |
| Name   [Miller          ]   |   | Name   [Miller          ]   |
| Photo  [house.jpg       ]   |   | Photo  [no file selected]   |
|        [######----] 62%     |   |        house.jpg: larger    |
| [ Save ]                    |   |        than 5 MB            |
+-----------------------------+   | [ Save ]                    |
                                  +-----------------------------+
```

## Decisions

**The way of a file**

1. All messages of an upload go over HTTP, with and without a WebSocket. The WebSocket has no upload message any more. This removes `ChunkSize`, the parts, their budget in the rate limit, `cancel_upload`, and the progress that goes to all tabs.
   - alternative: only the bytes over HTTP | because: over the WebSocket, an answer can go to the wrong start (ran). `fetch` knows the answer of each request
   - A file that the user chooses before the WebSocket opens waits for it, but only if the server must keep it for the page. The page id is already in the HTML. Without a WebSocket, and for a direct upload, nothing waits
2. A file goes whole, and not in parts. At the choice, each file has its own request. A submit has all files that are not kept in one request, so the limit of a proxy is for their sum. The client sends at most two requests with files at once.
   - alternative: parts of 1 MB over HTTP | because: the server must then keep parts, and it cannot do this for a page without a WebSocket
3. A start keeps nothing in the server. It gives the mode, or the reason of a refusal. For a direct upload, it also gives the address and its record (decision 11).
   - because: today an entry exists before its file. This entry takes the place of the next file, for example with `MaxEntries: 1` (ran)
   - One start has all new files of one choice, and the number of all files in the input. So core counts kept files too. Core gives one result for each file, in the same sequence. One empty file does not stop the others. This replaces the one refused entry of M5b, decision 8
   - A refused start is an action that failed: the page shows the reason in `.lvt.UploadError` on both transports
4. The markup says when a file goes. `lvt-upload="doc"` sends it at the choice. A usual input with `name="doc"` sends it with the submit. The option `AutoUpload` goes.
   - because: with `AutoUpload: false`, the action today runs before its file arrives (ran)
   - Without a WebSocket, the server cannot keep a file without `Dir`. If the app also has no `Upload<Field>Complete`, the file goes with the submit, so it does not go two times
   - Both inputs use the same start, the same checks and the same progress. A usual input for a direct upload also sends its bytes to the storage
   - If the app did not declare the field of a file input, core refuses the file, and the log names the field. A file that a middleware of the app already read belongs to the app, and core leaves it alone
     - because: today the file is lost, and the action reports success | alternative: only a line in the log
5. A request with a file reads its body before it takes the turn of the page (built, `postedAction`). Without a WebSocket, core runs `Mount` after the body (open: M5b Phase E). `takeChanges` and `quickBody` then go.
   - because: otherwise each click waits for the bytes again. This is a condition for M5b, decision 13
   - `OnUpload` runs while the bytes arrive, so it is also outside the turn. It has no state today, and this stays (read). It sees the texts and the files that came before its file
   - If the body breaks after the file, `OnUpload` ran, but the action does not (ran). The docs say it
   - The cost: without a WebSocket, a `Mount` that refuses the user does this only after the upload. `WithActionGuard` still runs before the first byte
   - alternative: none considered
6. While core waits for bytes, it has a read limit of its own: each 64 KB must arrive in 30 seconds. The time in which `OnUpload` works does not count. The write limit is off while the body arrives and while the action runs. Just before the answer, core sets the write limit of the server, or none if the server has none. This also replaces a write limit that a middleware set for the route, and the docs say it.
   - because: with HTTP/2, a write limit ends the request during the body, also one that moves, if `OnUpload` stops for a moment. A read limit that goes on during this stop loses the file (ran). HTTP/1 hides these faults. If the limit starts again before the action, a slow action loses its answer, also in a route whose middleware gave it more time (ran)
   - The function is `LimitAnswer`. Decision 15 of [M5b](m5b.md) uses the same one
   - The limit is for 64 KB and not for one byte, because one byte each 29 seconds can otherwise hold a request for ever
   - If a middleware has no `Unwrap`, core cannot do this. It writes one warning with the repair. The generator writes a middleware with `Unwrap`
   - alternative: the docs ask for a longer `ReadTimeout` | because: each customer then finds this fault in production, with a user on a slow phone

**The files of an action**

7. A submit names its files. For each input of its form, it sends the ids of the kept files, and the file itself for all others. `GetCompletedUploads` returns only these files, in the sequence of the page.
   - Only a submit sends files and waits for them. A different action gets the kept files: those of its form, or those of the inputs in no form. So a like button never waits for an upload
   - A file of the mode Preview never goes. The submit has its name, type and size, and core does its checks again. Without this line, decision 3 loses the entry that core makes at the start today
   - `MaxEntries` counts the files of one field in one action, and not those of the connection. So two forms with one field both work, and a file that arrived or failed takes no place
   - A submit waits for the starts and the uploads of its own form. The form is locked, and other clicks go on. So a submit before the answer loses no file
   - If a new choice comes before the answer, the client ignores the old answer and stops the old request
   - alternative: core finds the files by the name of the field, as today | because: all forms of a page then share them, and record 2 gets the photo of record 1
8. If the server does not have a kept file any more, it runs nothing and names the id. The client then sends the file again in the way of its mode, with the submit, one time (open). A direct upload goes to the storage again, and not to core.
   - This repairs a restart, a new connection, a second server and the limit of decision 10
   - After a lost answer, the client sends nothing again, because the action possibly ran
   - After a new WebSocket, the client treats the files that only the page kept as not sent
   - alternative: the action runs without the file, as today | because: the user sees a success, and the record has no photo
9. If a file of the form cannot arrive, the action does not run. The form shows the error at the field and keeps the file. The next submit sends it again.
   - If a submit gets no answer, the client cannot know if the action ran. Then the note "No answer" of [M5d](m5d.md), decision 14, shows, and the form also keeps the file
   - If core refuses a file because of its size, its type or the number of files, the client takes it out of the input. The error stays beside it. A submit that already waits does not run, and the next one runs without this file
     - because: Chrome has no way to remove a file from an input. Otherwise the user cannot save the form any more, also if the photo is optional
     - A file that the browser cannot read any more is the same case. After a failed request, the client reads one byte of the file to find this out, but not if the browser said that the full body went out. Each other failed request counts as "No answer". The error says "This file changed. Choose it again."
   - A form post without JavaScript follows the same rule: one refused file, and the action does not run
10. The page keeps the files (open: Phase D). An id ends in one of these cases, and no later action gets its file:
    - A submit named it, and the action worked
    - A different action read it with `GetCompletedUploads` and worked. An action that does not read it ends nothing
    - The input is in no form, and `Upload<Field>Complete` worked
    - The user replaced it. The next start names the old ids. Core deletes only a file that this page still keeps
      - because: a record of decision 11 says nothing about its use. If the answer to a Save got lost, the file already belongs to the app, and core must not delete it
    - The WebSocket of the page closed
    - The bytes stay in the folder of the page until the WebSocket closes. So an Async and a later step can still open `TempPath`. A file in `Dir` stays, as today
      - Today it is different: `keepFiles` in `posted.go` removes the folder of the last action at the next action with a file (read). Phase D changes it, with the limit of the next line. The limit does the same work, because one visitor then cannot fill the disk
    - For one field, this folder has at most 10 times `MaxEntries` files, and 1,000 if there is no `MaxEntries`. Files with an ended id go first, but not while their action or its Async runs. Then the oldest go, and decision 8 repairs this
      - because: today `MaxEntries` limits all files of a connection. Without a new limit, one browser can fill the disk. In M5b, a file stays until the WebSocket closes, so M5f makes this shorter for old files
    - `.lvt.Uploads` has the kept files of the field, and the refused ones with their reason until the next start. `ctx.HasUploads` is true if this action has a file
    - alternative: all files of a field end after each action | because: a like button would then remove the photo that waits in a form
11. A file in the storage (Direct, Proxied) or in `Dir` can be kept without a WebSocket. The browser keeps its record as a sealed text, and no server stores it. The field of this text is `sealed`, beside the address. For `Dir`, core makes sure that the file exists on this server.
    - because: otherwise a refused form sends the file again, and `OnUpload` runs two times for one file. The session store goes away with M5i Phase F
    - The text has the id, the name, the type, the size, the place and an end after 24 hours. It is encrypted (AES-GCM), because the place in a storage can be private
    - Its key comes from a secret and from the session, the user, the template, the path and the field. So the text of one person, page or field is of no use to a different one (ran, 2026-12-30)
    - The secret is random for each process. With a broadcaster, all servers share one in Redis, through the optional interface `pubsub.KeySharer`. So an upload can end on a different server and after a restart (ran, 2026-12-30)
      - If Redis is away, each server has its own secret. Core asks again at the next start, or at an end that it cannot open, but at most each 10 seconds. It also accepts the two secrets before the last one. Ends that arrive during a question wait for its answer, for 2 seconds at most
      - Without a broadcaster, an upload that ends after a restart or on a different server is "missing", and decision 8 sends the file again
    - The speed over HTTP, against the code before (ran, 2026-12-30, with addresses of 500 letters):
      - A start for one file: 50 microseconds, as before. For 100 files: 1.96 and not 1.92 ms. The answer for 100 files has 159 KB and not 72 KB
      - An end for one file: 59 and not 56 microseconds. For 100 files: 1.1 and not 1.6 ms
    - A text that comes two times is accepted two times, as today. The client can thus repeat a request whose answer got lost
    - alternative: a signature on the address itself | because: the storage signs the address, and a change breaks it. An app can also have its own uploader that reads it
    - alternative: a table in the memory of the server | because: it needs limits for each browser, and it fails with two servers
    - The client sends one end for each file, so no message gets too large for `MaxMessageSize` (ran, 600 files in jest)
    - An end after `ctx.EndSession()` is refused: the text has the time of its start, and core compares it with the mark of the sign-out (`TestEndSession_AddressOfBefore`)
    - The page in the key is the template name and the path of the request (`uploadScope`). A hash of the session can go there too (open)
    - If the connection of the start is lost, the client ends the upload over HTTP with the text. A new WebSocket does not change this. Before, this end got lost
    - An open page with the released client sends no text. It gets "upload the file again", and nothing is saved (ran in Chrome)
12. A field with `lvt-upload-with` goes with the file in each mode, also to `Upload<Field>Complete`. The client reads it at the choice. This ends issue 508.
    - because: today the client reads it when the bytes go (read). An update between the two gives the file to a different record
13. `Upload<Field>Complete` gets only the file of its own request. With three files, it runs three times, each time with one file.

**When an input keeps its file**

14. The client decides by the cause of an update, and not by the look of the page. The first line that fits decides. The owner accepted the last line in question 2.

    | | What occurs | The input |
    |---|---|---|
    | k1 | `ctx.ResetField` names it | empty |
    | k2 | It comes into a different row or a different form. M4b decides which rows and forms are the same | empty |
    | k3 | An action used its file and worked: a submit of this form, a different action that read it, or `Upload<Field>Complete` for an input in no form. The line does not count with `lvt-form:preserve`, or if the user chose the file after the action started | empty |
    | k4 | The update answers a refused submit of this form. Or the form itself has a `data-key`, and it is the same as before. For an input in no form, the key of its row counts | stays |
    | k5 | The `id` of the form or a sent value changes from one value to a different one. The name of the form does not count | empty |
    | k6 | The update answers an automatic save or an upload of this form | stays |
    | k7 | A sent value changes in a different way, for example from nothing to a value. Or the update answers a different action of this user, and it changes anything in the form | empty |
    | k8 | None of these | stays |

    - k3 and k4 changed on 2026-12-30. Before, each answer to a submit kept a later file. If "Save and next" saved Ann and opened Bob, a photo that the user chose during the save went to Bob. A program compared the two tables with 576 cases. With the old one, a file went into a wrong record in 18 cases that the client can see. With the new one, in none (ran). The code gives the same result as the table in all 576 cases (ran, client `5b808fa`)
      - The cost: 21 more cases now empty the input, because nobody can be sure that the record is the same. An example is a form without `data-key` that gets its first id, and the user chose the next photo during the save. This is also so with `lvt-form:preserve`. With `data-key` the photo stays (owner, 2026-12-30)
    - In the answer to an automatic save, a visible field that the user changed does not count for k5. Otherwise the first save of a new name removes the photo. A hidden field, the `id` of the form and a button do count
    - A `data-key` around the form is not sufficient for k4, because one panel with a fixed key can show each record in turn
    - Each form and each row of `lvt` that shows a record has a `data-key`. The form in the edit window has `update-` before the id, because the row in the table has the id alone. The form for a new record saves only with a button, so it has no key
      - The button X of the edit window now sends `cancel_edit`. Before, it only hid the window in the browser, so the next edit opened an invisible window with the old text
      - `TestRecordKeys` in `lvt` reads each template that `lvt` writes, and fails if a key is missing. `TestRecordKey` checks two records with an equal value in Chrome
    - `WithInspect` warns about a form with a hidden `id`, and about a row with such a field or a field to fill in, that has no key
      - alternative: also a row with only a button | because: on 727 templates this gave 64 more warnings. Many were choices such as a day, a tab or an option
      - On 721 templates with 352 forms and 242 lists, the rule gave 16 warnings. Each is for a form or a row that shows a record without a key. In 12 of them the user can only press a button. Typed text cannot go wrong there, but an action that waits can (known gap of [M5e](m5e.md))
    - A form that saves a new record while the user types gets its own random `data-key`. It stays after the first save, and each new record gets a different one. Then the text and the photo stay in the form, and a form that opens a different record is empty (ran, with the client of today)
      - The random text is in the address: the button "New" is a link to `/?new=x81k`, and `Mount` reads it. An app can also make the record at the click on "New", and use its id
      - because: a key that `Mount` makes, without the address, changes each time `Mount` runs on an empty state. In Chrome, the typed text went away at each break of the WebSocket, and without a WebSocket at each click. With the key in the address it stayed (ran, 2026-12-30)
      - A fixed key such as `new` is wrong here: after "New", the old text stood in the form of the next record (ran, 2026-12-30)
      - A form that saves only with its button needs no random key, because k3 empties it. The generator writes only such forms (read). So the edit form gets the id of its record, and the form for a new record needs no key. So lvt writes no random key, and the docs show it. The lead told the owner (2026-12-30)
    - If the key goes from `new`, `0` or an empty one to an id, it is a different record, as for each other change of a key. The console gives a warning if text or a file went away. The owner decided it on 2026-12-26
      - because: the client cannot know if the save made the record or opened an existing one. In a test with 17 pages in Chrome, a rule that always keeps the text put it into a wrong record on 9 of 9 pages. The best rule that compares values was wrong on 1 page, and lost text on 2 (ran)
    - k6 is after k5, because a `<select>` in the form can save by itself and open a different record
    - An automatic save is one that an `input` event or `Change()` starts. A `<select>` with `lvt-on:change` is a usual action ([M5e](m5e.md), decision 13)
    - An Async result counts as the answer to its action, because it has the same number (M4b, decision 3). For this, `OpenActions` also remembers the form of an action that ended, and if core refused it. Today it remembers only if the action was automatic (read)
    - because: the attack broke each rule that compares only the page (ran). After a refused submit, core keeps the old data, so the record is the same
    - A sent value is a hidden field, or the value from the server in a different field. The name, value and `data-*` of a submit button count too. A value that the user typed does not count
      - The `data-*` and the address of the form count too, and the `formaction` of a button
      - A visible field that already shows the new value does not count | because: otherwise `lvt-form:preserve` loses the photo at each Save of a typed name
    - k5 and k7 do not read rows in which the input is not, for example a list of attachments. A new or a removed row there empties nothing
    - A doubtful case empties the input, because the user sees an empty input but not a wrong record. `data-key` on the form repairs each of these cases, and the docs show it first:
      - A new CSRF token, or a form `id` that goes from `step-0` to `step-1` (ran)
      - A submit was refused, and a click at a different place then removes its error. The client cannot see the difference to a different record without an error, because both change only a class or a text
    - alternative: the rule of M5a, which empties the input after each change | because: a refused form then loses the file, and the user must choose it again
15. Patch notes a change only in a form with a chosen file. No update reads a form before it starts.
    - because: a trial that read the forms first needed 436 ms and not 12 ms, with 2,000 rows and 20 files (ran)
16. If the user chooses the same file again, Chrome sends `cancel` and no `change` (ran). The client listens to both. It sends the file again if it failed, or if its size or its time changed. The input then has a new file object with the new bytes (ran).

**What the page shows**

17. The client shows the progress itself. The template has `{{.lvt.UploadProgress "doc"}}`, or its own element with `data-lvt-upload-progress="doc"`. A `<progress>` gets its `value`, and each other element gets the CSS variable `--lvt-upload-progress`. The variable is a percent value, for example `40%`. The client writes it again after each update.
    - because: for a direct upload, and behind a proxy that collects the request, only the browser knows the progress (read). It also costs the server nothing, and it works without a WebSocket
    - `Progress` and `BytesRecv` of `UploadEntry` go. Today a bar with `{{.Progress}}` shows 0% and then 100% (ran)
    - The client owns the value, as it owns a class of `lvt-el:`, so an update does not take it away
    - alternative: the client reports to the server, and the server sends updates | because: it needs a WebSocket and one update of the page for each step
18. If a proxy refuses the size (status 413), the field shows an error: "This file is too large for the server." The console names the usual cause.

**One reader**

19. Core has one reader for all modes. It writes a file one time, and it never loads a file into memory. `ParseMultipartUpload` and `needsStreaming` go.
    - If a middleware already read the form, core takes the files from `r.MultipartForm`
    - If a middleware read only a part of the body, core refuses the form. `FormValue` gives no error for more than 1,000 fields, and the rest looked like a whole form (ran). Core compares the bytes with `Content-Length`. Without it, the body must start with the boundary
    - The names of a field and of its file come from net/http (`Part.FormName`, `Part.FileName`), and a part without a name is skipped | alternative: `mime.ParseMediaType` | because: newer versions of Go read `filename*0=` and `name*=` in two ways. The version of Go that builds the app decides (ran with five versions)
    - Core removes only a file that it made. If the app moves it and changes `TempPath`, the new file stays. If the app clears `TempPath`, the file of core stays too
    - The buffers of a request grow from 4 KB to 64 KB. So a request that waits for bytes holds about 30 KB, and not 138 KB (ran)
    - All texts of a request together have the limit `MaxMessageSize`, as each other message. More than 1,000 texts give an error. With a fixed size, one long text passes without a file and fails with one
    - lvtpb removes the body limit of PocketBase from its own routes (`Unbind`), and sets one from the file fields of the page. Then it can take the first body out of `RereadableReadCloser`, so no copy is made (read)
    - The limit of 100 MB for a field without `MaxFileSize` goes. Only one of the two ways has it today, and the docs say "no limit" (read)
    - alternative: keep the way through `ParseMultipartForm` for small forms | because: the speed then depends on the mode that the app chose
20. A new choice in an input with `multiple` replaces the old one, as the browser shows it.

## Questions for the owner

| | Example | Options | Answer |
|---|---|---|---|
| 1 | A user adds a second record without a photo. Today it gets the photo of the first one. A different user saves while the network is bad, and the photo is missing without a word | a) An action gets only the files that its form shows. If one cannot arrive, nothing is saved. A file that core refuses goes out of the input. b) The same, but a refused file stays and stops the save | a. In m5.md, the proposal keeps each failed file |
| 2 | A user chose a photo for Ann and then opens Bob. Only the title outside the form changes | a) The file stays, and the docs ask for `data-key`. b) Each update that answers a click elsewhere empties all file inputs | a. With b, a click on a like button removes a photo. The cost of a: in a form without `data-key`, each click outside a submit that changes something in the form empties the input. Examples are a button that adds a row to a total, or a click that removes an error |
| 3 | A user chooses two photos, opens the dialog again and chooses a third | a) The third replaces the two, as the input shows. b) Core adds it, as today | a |
| 4 | A developer wants the photo to go with "Save", and not before | a) `name="photo"` does this, and `lvt-upload` sends at the choice. The option `AutoUpload` goes. b) The option stays | a |
| 5 | A user sends a photo of 5 MB, and the proxy of the app accepts 1 MB. Today this works over the WebSocket | a) The field shows a clear error, and the docs name the setting. b) Core also accepts files in parts, but only with a WebSocket | a. The files of one submit count together |

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `internal/upload/request.go`, `internal/upload/streaming.go` (deleted), `internal/upload/registry.go`, `internal/upload/validate.go`, `internal/upload/multipart.go` (deleted), `internal/upload/progress.go` (deleted) | 6, 7, 10, 13, 19 |
| core | `kept_files.go` (new?), `direct_uploads.go`, `posted.go`, `run.go`, `mount.go`, `connection.go`, `page_id.go`, `upload.go`, `template.go`, `context.go`, `pubsub/types.go`, `pubsub/redis.go` | 3 to 13, 19 |
| core | `internal/upload/protocol.go`, `testdata/wire.ts` (made by `TestWireTypes`), `internal/send/message.go`, `internal/uploadtypes/`, `internal/context/context.go` | 1, 3, 4, 17 |
| core | `internal/parse/records.go`, `internal/parse/program.go`, `template.go`: the warning about a missing `data-key` | 14 |
| lvt | the forms of the kits, `components/datatable`, `components/dropdown`, `record_key_test.go`, `e2e/record_key_test.go` | 14 |
| core | `inspect/stages.json` (the rules for a part and a reply of an upload), `docs/references/uploads.md`, `docs/references/client-attributes.md`, `docs/design/update-flow-details.md`, `docs/specifications/tree-update-specification.md`, `CHANGELOG.md` | all |
| client | `upload/form-files.ts`, `upload/file-request.ts`, `upload/file-rule.ts`, `upload/progress.ts` | 2, 7 to 9, 14 to 17 |
| client | `upload/upload-handler.ts`, `upload/types.ts`, `utils/chosen-files.ts` (deleted), `events/collect.ts` and `events/attach.ts` (from M5e), `dom/form-methods.ts`, `dom/client-owned-state.ts`, `livetemplate-client.ts`, `state/wire.ts`, `state/decode.ts`, `state/open-actions.ts`, `state/patch.ts`, `CHANGELOG.md` | 1, 4, 7 to 9, 12, 14 to 18 |
| lvt | the `main.go.tmpl` of the kits `multi` and `single`, `internal/serve/server.go`, the resource templates of the kits, `lvtpb/records.go`, `lvtpb/register.go`, `e2e/files_test.go` (new?) | 4, 6, 10, 20 |
| docs | `e2e/files_test.go` (new?), `examples/patterns`, `examples/avatar-upload`, `examples/upload-modes`, `examples/upload-autoupload`, `examples/upload-limits`, `content/reference/uploads.md`, `content/recipes/ui-patterns/forms/file-upload.md`, `content/recipes/apps/` | 4, 14, 17, 18 |

lvtpb loses its own test for a refused file, because decision 9 does this for each app. It still deletes a file after a success, because PocketBase then has its own copy.

## Assumptions to verify before building

- A refusal over HTTP becomes an update of the page. With a WebSocket, a start finds this page by its page id. Without one, this needs M5b Phase E.
- `OpenActions` can remember the form of an ended action without holding a removed page in memory.
- Patch pairs an input with its own place if a form in front of it goes or comes. A row that takes the element of a removed row counts as new (M4b, decision 25).
- `New` or `Handle` names a template that still reads `.Progress` of an upload. Core possibly does not see the type of these entries, and then it needs a check of its own.
- Firefox and Safari send `cancel` for the same file. If not, the comparison at the submit is sufficient.
- On a real network, Chrome shows the answer to a refused file, and not only a network error.

## Phases

Each phase starts with its audit, and changes this plan before the code. It ends with what it showed. The browser suites run away from the computer that measures the speed.

### Phase A: the reader

Built in `internal/upload/request.go`. The tests of this phase passed on 2026-12-30. Their boxes stay empty until `/simplify` ran.

- [ ] `/simplify` on the diff.
- [x] `TestReadNamesAsNetHTTP` (new): core takes 14 rare forms of a name with the same texts and files as net/http. It ran with Go 1.26.1, 1.26.12, 1.27.0, 1.27.5 and 1.28rc1. The old code fails with each of them.
- [ ] `TestReadRequest` (new): each mode, two files with one name, a file before the text, and an empty file. Also an undeclared field, a Preview, and a form that a middleware already read. The files have the sequence of the request.
- [ ] `TestReadLimits` (new): too large, wrong type, too many files, texts above `MaxMessageSize`, 1,001 texts. Each gives one error, and no file stays on the disk.
- [ ] `TestReadDeadline` (new), with HTTP/1 and HTTP/2, and with a write limit of 1 s and of 0: with a read limit of 1 s, a body of 3 s arrives. So does one whose `OnUpload` stops for 1.5 s in the middle. A sender of one byte each second ends. Without `Unwrap`, the log has one warning. An action that is slower than the write limit gives its answer, also if a middleware set a limit for the route. An answer that the browser does not read ends.
- [ ] `TestReadLargeFile`: a file of 200 MB raises the memory by less than 5 MB, and core writes it one time. `TestReadHeldMemory`: 200 requests that wait hold less than 50 KB each.
- [ ] `TestReadAfterHalfAForm`: core refuses a form of which a middleware read a part. `TestReadDiscardsOnlyItsFile`: no file of the app goes away.

### Phase B: the client modules

Built. The four modules wait for a page that uses them. The rule and the progress also ran in Chrome, in a scratch copy of the client with real files (23 checks, client `5b808fa`).

- [ ] `/simplify` on the diff. Done for the three modules of 2026-12-30, open for `file-request.ts`.
- [ ] `file-request.test.ts` (new): two at once and the third waits, progress, stop, and the status 413. Also a text in place of JSON, a redirect to a different page, and a file that the browser cannot read.
- [x] `form-files.test.ts` (ran, client `5b808fa`): kept, running, not sent, failed, replaced and Preview. An input with `form="…"`, an input in no form, an input of a different form.
- [x] `file-rule.test.ts` (ran, client `5b808fa`): one case for each line k1 to k8, the "Save and next" case of decision 14, and all cases of the table below that name decision 14.

### Phase C: the generator and lvtpb

Built (read): `Unwrap` in both kits, and `lvtpb/bodylimit.go`. The three tests exist. Core must send the status 103 as [M5b](m5b.md), decision 14 says, because the innermost writer alone is not safe.

- [ ] `/simplify` on the diff.
- [ ] `TestGeneratedAppUnwrap` (new): in an app of each kit, `http.NewResponseController` can set a read limit behind all middleware.
- [x] `TestRecordKey` in `lvt` (Chrome): the user types for one record and opens a different one with the same value, also after the X of the edit window. The text is not in the second form. `TestRecordKeys` finds no form and no row without a key.
- [ ] `TestLargeBody` (new) in `lvtpb/`: a page accepts 40 MB if its fields permit this, and refuses it if not. PocketBase makes no copy of the body, and no temporary file stays after the answer.
- [ ] `TestEarlyStatus` (new) in `lvtpb/`: after the status 103 on the innermost writer, the browser still gets a redirect and an error.

### Phase D: the server

The first commit is the sealed record of decision 11 for direct uploads, in core and client. It is built (2026-12-30), and Phase F of [M5i](m5i.md) needs it before the session store goes.

- [ ] `/simplify` on the diff.
- [ ] First, `TestFiles` (new, Chrome) has each line of the table below, on both transports. Where the result of today is wrong, the test expects it and has the words "until M5f". Phases D to F change each one, so nobody skips a test.
- [ ] `TestGeneratedAppSlowUpload` (new): a file that needs 20 s arrives, in an app from each kit.
- [ ] `TestClickDuringUpload` (new): while a body or `OnUpload` waits, an action of the same page gets its answer. This runs with and without a WebSocket, and with `-race`.
- [ ] `TestStateAfterBody` of M5b Phase E still passes with the new reader.
- [ ] The sealed record: `TestSealedForged` for each changed byte and a cut record, and `TestSealedScope` for a different session, user, page, field or handler. `TestSealedEnds` for one that is too old. `TestSealedOnOtherServer` has two servers with one Redis and a restart, and `TestSealedSecretComesBack` a Redis that is away or lost the key. `TestDirectUploadInChrome` runs each way in Chrome. None runs the action (open: over HTTP, `Upload<Field>Complete` still runs with no file, as before).
- [ ] `TestKeptFiles` (new): each case of decision 10, also a start that replaces a file that an action already used. The file of the app stays. An Async that reads the file after the action still finds it. A field with `MaxEntries: 1` has at most 10 files on the disk.
- [ ] `TestKeptFileOfOther` (new): an id from a different session, page or field gives "missing", and the action does not run.
- [ ] `TestActionGuard_UploadStartOverHTTP`, `TestDirectUpload_CompleteOverHTTP` and `TestDirectUploadsAtTheSameMoment` still pass. The tests about a store that is slow, behind or full go with it.

### Phase E: the client

This phase also changes the generated code: the templates of a resource have `AutoUpload: true`, and they do not compile after the option goes (read). An app that lvt made earlier with a file field must remove this line. The changelog says so.

- [ ] `/simplify` on the diff.
- [ ] `TestM5SlowUpload` of the trial passes: a click during an upload gets its answer in less than 200 ms, over the WebSocket and over HTTP. The progress has more than three steps.
- [ ] `git grep -nE 'upload_chunk|chunk_size|cancel_upload|AutoUpload|ChunkSize'` finds only changelogs, `docs/plans`, `docs/archive` and `docs/proposals`, in all four repos.
- [ ] The cases of the table with decisions 3 to 13 pass in Chrome.
- [ ] The network breaks in the middle of a file: `lvt:upload:error` fires, and no page fires `lvt:upload:complete`. The next submit sends the file.

### Phase F: the rule for the input

- [ ] `/simplify` on the diff.
- [ ] `git grep -n 'until M5f' -- '*_test.go' '*.test.ts'` finds nothing in all four repos. The commit names the new value of each of these tests.
- [ ] All cases of the table with decision 14 pass in Chrome with Go templates.
- [ ] The random test of the attack runs with 3,000 pages. An input never shows a file in a row or a form with a different key.
- [ ] An update beside 2,000 rows with 0, 1 and 20 chosen files is not slower than in M4b Phase E. The scratch copy of Phase B needed up to 0.4 ms more if 100 rows went or came. The update takes about 7 ms with layout (ran).

### Phase G: end

- [ ] `/simplify` on the diff.
- [ ] All suites of core, client, lvt and docs pass, with the browser tests.
- [ ] `docs/references/uploads.md` has a form for a new record, a form with `data-key` for an existing one, and the settings of a proxy. A fresh reader builds both forms with only this page.
- [ ] The benchmarks of M5b are not slower. The bundle of the client is smaller than before M5f.

## Cases

"M5a" in the last column means that the attack on M5a found the case. Each line is a test in Chrome.

| Case | What must occur | Decision |
|---|---|---|
| Two records with two files, then a third record without a file. Also with a refused form between them | Each record has its own file, and the third has none | 7, 10 |
| The same with `lvt-form:preserve` | The input still shows the file, so the third record gets it | 14 (k8) |
| `MaxEntries: 1`, and a second photo after the first one arrived or failed. Also two forms with this field | Each photo arrives, and an action gets only the one that its form shows | 7, M5a |
| The file is chosen before the WebSocket opens, and the submit comes after it | The file arrives one time | 1, 8, M5a |
| A submit before the answer to the start | The record has its file | 7, M5a |
| A small photo replaces a large one before the answer | Only the small one arrives, without an error | 7, M5a |
| The guard refuses `image.jpg` for row 1, and then permits `image.jpg` for row 2 | Row 2 gets its own bytes, and row 1 shows the reason | 1, 3, M5a |
| 30 files at once, and one is empty | 29 arrive, and the field has a reason for the empty one | 1 to 3, M5a |
| A form with a usual input and one with `lvt-upload` | Each file arrives one time | 4, 7 |
| The connection stops, or the server starts again, between choice and submit | The submit sends the file itself | 8 |
| The storage refuses the file | The action does not run, and the file stays. The next submit sends it again | 9 |
| The file is too large | The input is empty with a reason. The same file can be chosen again | 9 |
| The user changes the file on the disk and chooses it again | The new bytes arrive | 16 |
| The user changes the file on the disk and submits | The input is empty, and the error says why. If the file is kept, the record gets the bytes of the choice | 7, 9 |
| A Preview in a form, on both transports | The action gets its name, type and size, and no byte leaves the browser | 7 |
| A click on a like button while a photo in no form is on its way | The answer comes at once, without the photo | 7 |
| "Next" in a form with steps, and the last step opens `TempPath` of the first | The file is there, with a WebSocket | 10 |
| Without JavaScript: too many files | One error at the field, and the action does not run, in each mode | 9 |
| A photo without a form, with `lvt-upload-with`, and the record changes before the start has its answer | The photo goes with the record of the choice | 12 |
| A submit is refused, and the input gets a class, `aria-invalid` or an error in front of it | The file stays | 14 (k4) |
| A form was refused. Then a click at a different place removes its error | With `data-key`, the file stays. Without it, the input is empty | 14 (k4, k7) |
| A click opens Bob, and his data comes later through `Async` | The input is empty | 14 (k7) |
| The user chooses the next file after a submit that worked, and the `Async` of this submit then ends | The next file stays | 14 (k8) |
| "Save and next" saves Ann and opens Bob, and the user chose a photo during the save. Also with `lvt-form:preserve` | The input of Bob is empty | 14 (k5) |
| A new customer saves by itself with a key in the address. Then the WebSocket breaks, or the user clicks on Like without a WebSocket | The text and the photo stay | 14 (k4) |
| A `<select>` in the form saves by itself and opens Bob | The input is empty | 14 (k5) |
| Ann to Bob in one pane, also inside an element with a fixed `data-key`. The hidden id, an email, a select or a button value changes, also with a different element in front | The input is empty | 14 (k5), M5a |
| The user opens Bob, and only a title in the form, the text of a button or the class of the input changes | The input is empty | 14 (k7), M5a |
| Several forms or inline edits, and only one is open. The user opens Bob, also in a list without keys | The input of Bob is empty | 14 (k2), M5a |
| Cards without a form, and a new card comes in front | Each file stays in its own card, or goes away | 14 (k2), M5a |
| The user removes an old attachment, or a different person adds one | The new file stays | 14 (k8), M5a |
| An automatic save makes the record, so the form gets its first id and a different name | With a key that stays, the file and the text stay. Without a key, the file stays | 14 (k4 with a key, k6 without), M5a |
| A `<select>` in the form for a new record saves by itself and opens Bob | The input and the text of Bob are his own | 14 (k2) |

## Constraints

- An action never runs without a file that its form shows. The only exception is a file whose refusal the page shows.
- No bytes of a direct upload go through core, and no bytes of a preview leave the browser.
- `WithActionGuard` runs before core reads a file, as today.
- The app sees no new option. The numbers of decisions 2, 6, 10 and 19 are constants.
- M4b has the test "No update empties a file input". The lines k2, k5 and k7 change this test on purpose.
- Core reads the body before it takes the turn of the page, as today (`TestClickDuringUpload`).
- M5d must keep its rule that a request with a file goes beside the line of actions. Its rule `s2` names only inputs without `lvt-upload`, so M5f must also add the files of the other inputs. A submit whose files are all kept goes in the line.

## Known gaps

- Without a WebSocket, a click and a form with a file can run at the same moment. Both start from their own `Mount`, and the app writes to its database as with two tabs.
- A record of decision 11 can arrive two times. If the app must save a file one time only, it compares `ExternalRef`, as today.
- Without JavaScript, `OnUpload` already ran for the first files when core sees that there are too many.
- For a file, a hidden id also names the record. For a typed text, only `data-key` does (M4b). So a form without `data-key` can protect the photo and not the comment. `WithInspect` warns about such a form, and the forms of `lvt` have the key.
- `.lvt.UploadError` belongs to the field. If each row of a list has the same field, each row shows the error. This is as today.
- If a click opens Bob and a goroutine of the app brings his data later, the update has no number. k5 still works, and k7 does so only for a sent value.
- A `<select>` opens Bob while an automatic save of the typed name runs. If no hidden id changes, the photo stays. `data-key` prevents it.
- A file in `Dir` or in a storage stays there if the user leaves before the save. It also stays if a second server gets it again. The app must remove it, as today.
- Without a WebSocket, a file reaches no action if its input is in no form and its field has no `Dir` and no `Upload<Field>Complete`. This is as today. The log has a warning.
- `http.TimeoutHandler` around the app stops a long upload, and core cannot change this. The docs say it.

## Contract

The markup of the app:

```html
<form method="POST" data-key="{{.ID}}">
  <input type="hidden" name="id" value="{{.ID}}">
  <input type="file" lvt-upload="photo">
  {{.lvt.UploadProgress "photo"}}
  <button name="save">Save</button>
</form>
```

| Message | Way | Content |
|---|---|---|
| Start | JSON, header `X-Lvt-Upload: start` | `field`, `files` with name, type and size, and `replaces` with old ids |
| Answer to it | status 200 | For each file: `mode`, `now` (send it at the choice, or with the submit), and the `error`, or the address and `sealed` |
| One file at the choice | multipart | `lvt-action`, the fields with `lvt-upload-with`, and then the file |
| End of a direct upload | JSON, header `X-Lvt-Upload: complete` | `sealed` for each file, its name for an error, and the fields with `lvt-upload-with` |
| Submit | As each action. Multipart only if a file must go with it | `files`: for each input the field and its ids, and for a Preview its name, type and size. An id can also be the sealed record. An empty id stands for the next file of this field in the body. In a multipart request, `files` is the first part, with the name `lvt-files` |
| Answer to an action | As in M5b | `kept` and `ended` with ids in the `meta` of the update, so status 204 of M5b stays. `missing` with ids in the answer to the request itself, because then nothing ran |

The page id is in the header `X-Lvt-Page` of each of these requests.

## Risks to act on

- High: an app behind a proxy or on two servers loses uploads that work today.
  The default limit of nginx is 1 MB for one request. A part of today has 256 KB. Two servers without fixed sessions send the file to a server that does not have the page. The action then sees only what `Mount` loads. Act: decisions 8 and 18, question 5, and a line at the top of the changelog.
- High: the rule for the input still has a case that puts a file into a wrong record. The code of the rule passed its tests, but no page uses it yet.
  Act: a second agent attacks Phase F with the 24 old findings and new pages before the phase ends.
