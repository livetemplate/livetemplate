# M4b: an update keeps the work of the user, and large lists are fast

M4b is the second step of [M4](m4.md). After it, an update from the server does not remove what the user types, selects or opens. Most changes of a list with 10,000 rows show in less than half a second. The plan needs your answers to [six questions](#questions-for-you), and this page describes the result with the answers that I recommend.

These words have one meaning on this page:

- The **client** is the JavaScript library in the browser, and **core** is the Go library on the server.
- An **action** is a message from the browser that runs a method of your app, for example after a click. The **reply** is the update that it causes.
- A **push** is an update that this user did not cause, for example a change by another person.
- A **trial** is a test version that I built to measure the idea. It is not the final code.

## What the user sees

These faults occur in Chrome with the code of today.

| | What occurs | Today | After M4b |
|---|---|---|---|
| 1 | A banner appears above a text field | The text, the focus and the scroll position can go away | They stay |
| 2 | The user types in a field and goes to the next one. Then a push changes the first field | The text goes away | The text stays (question 1) |
| 3 | A tick in a checkbox starts an action. The server refuses it | The tick stays, but the server does not have it | The value of the server shows (question 2) |
| 4 | The user saved a choice of a radio button. A push then selects a different one | The old choice stays | The new choice shows (question 2) |
| 5 | The user opens a `<details>` element, and an update changes a different part | It closes | It stays open (question 2) |
| 6 | An update changes the content of an open popover | The old content stays | The new content shows (question 2) |
| 7 | The user types a new text while a form waits for its reply | The reply empties the form | The new text stays |
| 8 | The user types `007` in a form | The app gets the number 7 | The app gets `007` |

## Large lists

After M4b, sorting a list of 10,000 rows takes about 2 seconds, and not almost 9. These are the times in Chrome until the page shows the change:

| Change in a list of 10,000 rows | Today | After M4a | After M4b (trial) |
|---|---|---|---|
| Change one row | 0.38 s | 0.12 s | 0.09 s |
| Add a row at the start | 0.82 s | 0.79 s | 0.39 s |
| Remove a row | 0.38 s | 0.36 s | 0.09 s |
| Sort the list | 8.8 s | 8.6 s | 2.1 s |
| Change all rows | 5.1 s | 1.9 s | 1.3 s |
| Change a text beside a list with a form in each row | 25.6 s | 0.4 s | 0.02 s |

"Today" is the client before M4a. The trial had an earlier version of the way that elements keep their place. It also did not have the rule for the text of the user. So Phase F measures again. In the first four rows, most of the time that stays is the layout. That is the work of the browser itself, and M4b does not change it.

## How it works

- **The browser knows which value is newer.** Each action gets a number, and its reply has the same number. If the user typed after action 7, the reply to action 7 does not replace the text.
- **Elements keep their place.** Today, the browser compares elements by their position, so a new banner moves all of them by one. After M4b, it uses the place in the template that made them.
- **Rows that did not change are skipped.** The browser does not write them and does not compare them. The special code for lists goes away.

## What can break

- **An app that needs a number from a form.** Form values become text. `ctx.GetInt` and `ctx.Bind` still give numbers. I found one app with a problem: tinkerdown sorts the prices of a new table as text. I repair it when it moves to this version.
- **A page script that changes the page.** If a script adds a row to a list of the server, the next change of the list removes it (question 6). If a script sets a class on a row, the class stays until the server changes the row. Today, both depend on the type of the update. If a script adds an element with an `lvt-` attribute, the client does not see the attribute. The docs will say how to add it.
- **A new client with an old core.** A late reply can remove text. So core goes out first. An old client works with the new core as today.

The changes in handcar and tinkerdown come when each app moves to the new version, not in M4b.

## Questions for you

### 1. Does a push replace text that the user typed and did not send?

An example: the field has `red`. Anna types `blue` and does not save. Ben saves `green`.

- **No, the text of Anna stays** (I recommend this). Anna sees `blue`, and no sign of `green`. When she saves, `blue` replaces `green`. If her action does not store this field, she then sees `green`.
- **Yes, the push wins,** as you decided on 2026-12-20. Anna sees `green`, and `blue` is gone. Undo does not bring it back.

If Anna did not change the field, she sees `green` in both cases. If she starts an action herself after she typed, for example with a button that loads a template, the answer can always replace her text.

I tested this in Chrome with random clicks, letters and pushes, and about 680 typed letters for each rule. Your rule of 2026-12-20 lost 68 letters. The rule that I recommend lost none. Today's client lost 135, because it protects only the field that has the focus.

### 2. Is this rule the same for checkboxes, radio buttons, selects, `<details>`, dialogs and popovers?

- **Yes, one rule for all** (I recommend this). It repairs faults 3 to 6. For `<details>`, dialogs and popovers there is one difference. If the server opens or closes one, the server always wins. The reason is that the browser does not send what the user opened.
- **No, only for text.** The special code for each type stays, with its faults.

### 3. The connection stopped and came back, and the server lost the text that the user saved. What shows?

This occurs if the app does not keep the field with the tag `lvt:"persist"`. An example: the field has `red`, and Anna saves `blue`. The connection stops for a moment. The server starts with a new state, and it has `red` again.

- **`blue` shows** (I recommend this). Today it is the same. The page then shows a text that the server does not have, and nobody tells Anna. Her next save sends it again. If the server has a third value, such as `green`, then `green` shows. A text that the server did not accept always stays.
- **`red` shows.** The page is always equal to the server, but a short stop of the connection removes a saved text.

### 4. Do we need a command that sets one field?

A form becomes empty after its action succeeded, and its dialog closes. This does not change. For all other cases, the browser writes a field only when its value on the server changes. So a button outside the form cannot empty a field that is already empty on the server. It also cannot close a dialog that the user opened. Today it cannot do this either.

- **No command now** (I recommend this). The plan has these cases as a known gap. M4a removed an old attribute for them, `data-lvt-force-update`, and no app of yours used it.
- **A command in core,** for example to empty a field from an action. It is a new public function, and I did not build or test it.

### 5. Do spaces at the start and the end of a text go to the app?

Today the client removes them. A form without JavaScript sends them.

- **Yes, as typed** (I recommend this). An app gets the same text with and without JavaScript. The cost: `"Anna "` and `"Anna"` are two names, so an app that compares names must remove the spaces. I also change the check for a required field in core, so that a text with only spaces is still refused.
- **No, the client removes them, as today.** No app changes, but an app cannot get such spaces.

### 6. Does a row go away if a page script added it and the server does not know it?

You asked me to find the apps first. Only the text editor of handcar adds such rows. It protects them with the attribute `lvt-guard`. With this attribute, an app can refuse an update of one element.

- **Yes, the list of the server wins** (I recommend this). An app can protect its rows with `lvt-guard`, or with `lvt-ignore` on the element around the list. With `lvt-ignore`, the client does not change what is in the element.
- **No, such rows stay.** The new code must then find and keep them. The list on the page can then be different from the list on the server.

[Details for the agent](details/m4b.md)
