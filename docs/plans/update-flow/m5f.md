# M5f: files go over HTTP, and stay with their form

After M5f, other clicks do not wait behind an upload, and an action gets only the files that its own form shows. If a file cannot arrive, the user sees an error, and the action does not run. This is step six of [M5](m5.md). No app uses it yet. The new reader of forms in core, the modules of the client and the change in the lvt generator are built.

These words have one meaning here:

- The client is the JavaScript library in the browser, and core is the Go library on the server.
- An action is a message from the browser that runs a method of your app.
- A WebSocket is a connection that stays open. Today, files go through it in small parts.
- An HTTP request is one message with one answer. After M5f, files go this way, and not in parts.
- A proxy is a server in front of the app, such as nginx.
- `data-key` is an attribute that names a record, such as its id.

## What the user sees

Faults with "(read)" were only read in the code. The others occurred in a test.

| What the user does | What occurs today | After M5f |
|---|---|---|
| Chooses a photo on a slow line and clicks a button | The click waits 7.8 seconds, with a file of 6 MB | 9 milliseconds |
| Adds a record with a photo, and then one without | **The second record gets the photo of the first one** | The second record has no photo |
| Clicks Save while the network is bad | The page reports success, but the photo is missing (read) | If the photo does not arrive, nothing is saved. The form shows an error and keeps the photo for the next Save |
| Chooses a photo and clicks Save immediately | The record can be saved without the photo (read) | This Save waits for the photo. Other clicks do not |
| Chooses a new photo in a field for one photo | Core can refuse it, because it counts the first one (read) | The new photo replaces the first one |
| Looks at the progress | It goes from 0% to 100% in one step | It moves while the client sends the file |

The last column is only a design, except the 9 milliseconds from a trial (a test version).

## What a developer writes

A form gets `data-key`, and one line shows the progress:

```html
<form method="POST" data-key="{{.ID}}">
  <input type="hidden" name="id" value="{{.ID}}">
  <input type="file" lvt-upload="photo">
  {{.lvt.UploadProgress "photo"}}
  <button name="save">Save</button>
</form>
```

`UploadProgress` is new. As today, the app declares `photo` in Go with the option `WithUpload`.

A form that saves a new record while the user types gets a random key, which stays after the first save (question 6). The key is in the address, for example `/?new=x81k`, so it also stays after a break of the network. The client empties the input after each successful Save.

With `lvt-upload="photo"`, the file goes when the user chooses it. With `name="photo"`, it goes with Save.

## What can break

- An app behind a proxy: a photo that arrives today can fail (question 5).
- An app that the lvt generator made: it stops each HTTP request after 15 seconds, also a slow upload. Core can give more time only if the middleware (code around each request) has the method `Unwrap`. Existing apps from the kits `multi` and `single` must add it, or slow uploads fail with a warning in the log.
- An app on two servers: only one has the data of the open page. If the file arrives at the other one, the action sees only what `Mount` loads. The proxy must send each user to one server.
- Code with `AutoUpload`, `ChunkSize`, `Progress` or `BytesRecv`: these go away, and the app does not compile until the line goes. This is also so for an app from the lvt generator with a file field. `UploadProgress` replaces the last two.
- A button that does not belong to the form: its action gets no files of the form.
- A file input without `WithUpload`: core refuses the file. Today the file is lost, and the action reports success.
- `Upload<Field>Complete`, which runs after a file arrives: it gets only this file. Today it can also get earlier ones.

Without a WebSocket, a click and a form with a file can run at once. Each starts from its own `Mount`, as two tabs do.

## The questions

| | Question and example | Your answer | The cost |
|---|---|---|---|
| 1 | Is this the rule: an action gets only the files of its form, and nothing is saved if one cannot arrive? If core refuses a large optional photo, does it stay in the input? | Yes to the rule. The client removes a refused photo from the input and shows the reason. A Save that waits does not run. If the photo stayed, it would stop each Save, because Chrome has no button to remove it | The next Save works without the photo. If the photo is necessary, the app must refuse this |
| 2 | A user chooses a photo for Ann and then opens Bob. Only a title outside the form changes. Does the input keep the photo? | Yes. It becomes empty if `data-key` changes, or without it, a hidden id. A click on Like must not remove a new photo | **A form without these can put the photo of Ann into Bob**. Also, a click elsewhere that changes something in a form without `data-key` empties the input |
| 3 | A user chooses two photos, and then a third one in a new dialog. What does the record get? | Only the third photo, as the input shows it | The user must choose all three together. Today core adds the third one |
| 4 | A photo must go with Save, and not before. Does `name="photo"` decide this, and not the option `AutoUpload`? | Yes. The HTML then shows when a file goes | `AutoUpload` is off by default, so `lvt-upload` alone waits for Save today. After M5f, only `name` waits |
| 5 | A user sends a photo of 5 MB, but the proxy accepts 1 MB, the default of nginx. Today it arrives in parts. Do the parts stay? | No, show an error. The field shows "This file is too large for the server", and the docs name the setting. Parts would be a second way, only with a WebSocket | Large photos fail until someone raises the limit, and the log of the app does not show it. With `name`, all files of one Save count together |
| 6 | New, from a test on 2026-12-26. A form for a new customer saves by itself while the user types. The key goes from `new` to 7. Does the typed text stay? | No, and the docs show a random key for each new form. The client cannot see if the save made customer 7 or opened an existing one. A guess put text into a wrong record in the test. With a random key, nothing is lost. A form that lvt generates saves only with its button, so it needs no such key | Letters typed during the first save go away, if the app does not use a random key. The console then gives a warning |
| 7 | New, 2026-12-30. A form without `data-key` changes from Ann to Bob while the user chooses a photo. Does the photo stay? | No, the field becomes empty. The photo can never go to the wrong person | The user chooses the photo again. With `data-key` on the form, the photo stays if the record is the same |

Question 2 touches your rule that nothing goes into a wrong record. If nothing in the form changes, the client cannot see that the record changed. The docs will ask for `data-key`, but nothing warns if it is missing. Generated edit forms have a hidden id. The progress and the error of a refused Save do not empty the input.

The rules of question 2 passed in a test version in Chrome. No test ran with a proxy.

## The next step

The next part is the server. The change of all uploads to HTTP waits for [M5b](m5.md#m5b-one-way-through-the-server), [M5d](m5d.md), [M5e](m5e.md) and [M5i](m5i.md).

[Details of M5f](details/m5f.md)
