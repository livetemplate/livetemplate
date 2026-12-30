# M4b: an update keeps the work of the user, and large lists are fast

M4b is the second step of [M4](m4.md). After it, an update from the server does not remove what the user types, selects or opens. Most changes of a list with 10,000 rows show in less than half a second. You answered the questions of this plan and approved it on 2026-12-25. [Your answers](#your-answers) are in it, and one of them adds [a new command](#the-new-command-for-a-field). Two parts are done: the numbers and the form values, and the search for new elements after an update.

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
| 8 | The user types the word `true` in a text field | `ctx.GetString` gives an empty text | It gives `true` |

## Large lists

After M4b, sorting a list of 10,000 rows takes about 2 seconds, and not almost 9. These are the times in Chrome until the page shows the change:

| Change in a list of 10,000 rows | Today | After M4a | After M4b (trial) |
|---|---|---|---|
| Change one row | 0.38 s | 0.12 s | 0.09 s |
| Add a row at the start | 0.69 s | 0.68 s | 0.08 s |
| Remove a row | 0.38 s | 0.36 s | 0.09 s |
| Sort the list | 8.8 s | 8.6 s | 2.1 s |
| Change all rows | 5.1 s | 1.9 s | 1.3 s |
| Change a text beside a list with a form in each row | 25.6 s | 0.4 s | 0.02 s |

"Today" is the client before M4a. The trial had an earlier version of the way that elements keep their place. It also did not have the rule for the text of the user. So Phase F measures again.

In the first four rows, most of the time that stays is the layout. That is the work of the browser itself, and M4b does not change it.

If the new row has the longest text of a column, adding it takes 0.38 s after M4b. The browser then makes the column wider and calculates the layout of all 10,000 rows again. An app can prevent this with the CSS rule `table-layout: fixed`, because the columns then keep their width.

## How it works

- **The browser knows which value is newer.** Each action gets a number, and its reply has the same number. If the user typed after action 7, the reply to action 7 does not replace the text.
- **Elements keep their place.** Today, the browser compares elements by their position, so a new banner moves all of them by one. After M4b, it uses the place in the template that made them.
- **Rows that did not change are skipped.** The browser does not write them and does not compare them. The special code for lists goes away.

## What can break

- **An app that needs a number from a form.** Form values become text. `ctx.GetInt` and `ctx.Bind` still give numbers. I found one app with a problem: tinkerdown sorts the prices of a new table as text. I repair it when it moves to this version.
- **A page script that changes the page.** If a script adds a row to a list of the server, the next change of the list removes it (question 6). If a script changes a row, for example the text of its button, the next update takes this back, as today. Also as today, a row stays as it is while an update only changes other rows of its list. So a translated row stays. If a script sorts a table, the table stays sorted until the server adds, removes or moves a row (question 11). If the user drags a row and the app refuses this, the row goes back (owner, 2026-12-28). If a script adds an element with an `lvt-` attribute, the client connects it at the next update, as today.
- **A listener of `lvt:before-update` that changes the page.** The client sends this event for an element with `lvt-guard`, while it plans the update. If the listener removes a row, the text that the user typed there can go away. If it writes a text, the text can stay. Today, the update repairs both. A listener can still cancel the update, or change the new element in `event.detail.to`.
- **A new client with an old core.** A late reply can remove text. So core goes out first. An old client works with the new core as today.

The changes in handcar and tinkerdown come when each app moves to the new version, not in M4b.

## Your answers

| | Question | Your answer |
|---|---|---|
| 1 | A push has a new value for a field in which the user typed. What shows? | The text of the user stays. This changes your decision of 2026-12-20 |
| 2 | Is this rule the same for checkboxes, radio buttons, selects, `<details>`, dialogs and popovers? | Yes. But if the server opens or closes a `<details>`, dialog or popover, the server always wins |
| 3 | The connection stopped, and the server lost a text that the user saved. What shows? | The saved text of the user |
| 4 | Do we need a command that sets one field? | Yes, a command in core. See the next section |
| 5 | Do spaces at the start and the end of a text go to the app? | Yes, as typed. A required field still refuses a text with only spaces |
| 6 | Does a row go away if a page script added it and the server does not know it? | Yes. An app can protect such a row with the attribute `lvt-guard` |
| 7 | How does the command look in the code? | `ctx.ResetField("note")` |
| 8 | An app saves a field while the user types, and changes the text, for example it removes a space at the end. When does the new text show? | When the user leaves the field. The reply to a click or to a sent form writes at once |
| 9 | The user is on a button or in a text editor, and an update comes. Where does the cursor go? | It stays where the user put it, with the exception of answer 10. In M5c, an app gets a command that puts the cursor in a field |
| 10 | The user types in a form and clicks on Send. Where does the cursor go after the answer? | Back to the text field of this form, as today. An update that comes from a different person or from the server never moves the cursor. Your answer of 2026-12-27 |
| 11 | A page script sorted a table, and only values change. Which order shows? | The order of the script stays. The order of the server comes back only when the server adds, removes or moves rows. Your answer of 2026-12-27 |

One loss stays possible. The user has text in a field that is not saved, and clicks a button for something else. If the reply also has a change of another person for this field, this change replaces the text. The browser cannot know which part of a reply comes from the click.

## The new command for a field

The command makes a field show the value of the server again. An example: a button outside the form empties the field `note`. The field on the server is already empty, so without a command the browser changes nothing.

```go
func (c *Notes) Clear(state NotesState, ctx *livetemplate.Context) (NotesState, error) {
	state.Note = ""
	ctx.ResetField("note")
	return state, nil
}
```

The command has no value of its own, because the template already gives the field its value from the state. So the page and the state cannot be different. The name is the `name` of the field or the `id` of an element. With the `id` of a dialog, the command closes a dialog that the user opened.

If the user types in the field after the click, this new text stays.

I did not build this command yet. Phase B builds and tests it.

[Details for the agent](details/m4b.md)
