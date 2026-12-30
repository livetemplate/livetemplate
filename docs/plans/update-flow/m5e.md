# M5e: the click in the client

After M5e, one click runs one action, and the client sends typed text before the click that comes after it. Today, one click can run two actions, and a fast click can lose text. This is a [step of M5](m5.md#the-steps), and the parts in client and core are built. The kits, the docs and tinkerdown are open. You answered the [eight questions](#the-questions) on 2026-12-26.

These words have one meaning on this page:

- The client is the JavaScript library in the browser, and core is the Go library on the server.
- An action is a message, for example a click, that runs a method of your app.
- A field that saves by itself sends its text while the user types, after a short pause. The user clicks no button.
- A row is one element of a list. Its id is in the attribute `data-key`.
- `Bind` copies the data of an action into a Go struct. `GetInt`, `GetString` and `GetBool` read one value.
- `Change()` is a method that an app can have. It gets the text of a field while the user types.
- LiveView is a similar library for the language Elixir.
- M4b is the step before M5. In it, typed text stays when the server updates the page. M5d is the step that repairs the connection to the server.
- lvt is our generator for new apps, and tinkerdown is our tool that makes live pages from Markdown.

## What the user sees

I found the faults with "(read)" only in the code. The others occurred in a test in Chrome or without a browser, with our newest code. I did not repeat them with the released versions, and I did not test Firefox, Safari or a phone.

| What the user does | What occurs today | After M5e |
|---|---|---|
| Types the last words of a note, and clicks on the next note at once | **The words are lost.** The save goes out after the click, and it has the text of the next note | The save goes first, with the typed words |
| Clicks Delete in a row. A click on the row itself opens it | The row opens too | Only the delete |
| Ticks a checkbox in such a row | The row opens too | Only the action of the checkbox |
| Clicks the label of a checkbox that turns a task on or off | The action runs two times, so the task goes on and off again | It runs one time |
| Writes a Japanese word, and presses Enter to accept the characters | The message goes out too early | Enter accepts the characters. The next Enter sends |
| Holds Enter a moment too long | The form goes out many times | It goes out one time |
| Sends a search form of plain HTML that opens a different page | Nothing opens, and the page reports a success | The page opens |
| Drags a slider that sends its value while it moves | The server keeps an old value | The server gets the last value |
| Selects two tags in a select that permits more than one, and that saves at each change | The server gets one tag | It gets both |
| Ticks the only row of a table, and clicks "Delete selected" | The server gets only "yes", so it does not know the row (read) | It gets the id of the row (question 1) |

If the next note opens with a link, one point is open. The text goes out first, but it uses a different connection than the new page. A test must show that the text is always saved before the new page shows. If not, the link waits for the save, for at most one second.

M5e adds nothing new to look at, so this page has no picture of a screen.

## What a developer writes

No new attribute is necessary. Today, the first two examples do not work, and the third one needs JavaScript in the browser:

```html
<!-- Each event of the browser works, also a double click, hover and focus -->
<li data-key="{{.ID}}" lvt-on:dblclick="edit" data-id="{{.ID}}">{{.Name}}</li>

<!-- A list of checkboxes. In Go: Tags []string, also for one tick or none -->
<input type="checkbox" name="tags" value="{{.ID}}">

<!-- This also calls Delete in a browser without JavaScript -->
<form method="POST"><button name="delete" value="{{.ID}}">Delete</button></form>
```

## What can break

Before I change the pages, I search our own apps, the docs and the generator for each of these cases. An app gets no warning at its start, except for question 6. The changelog names each case.

- An app that needs two actions from one click gets only one. The action of the element nearest to the click wins. A link with an action still runs the action and opens its page.
- A submit button with its own `lvt-on:click` runs only this action, and does not send the form. Enter in a field still sends the form, if one of these is true: the form or this button has a name for its action, or the form has another submit button without `lvt-on:click`. If not, Enter runs only the action of the button.
- A field with its own `lvt-on:input` or `lvt-on:change` does not go to `Change()` any more. An app whose `Change()` reads it must call the same code from both methods.
- `Change()` gets no field from an element with `lvt-ignore`. Today it gets a select there, and a field whose value the template writes.
- A Go type of your own that reads only a JSON number, for example `*big.Int`, gives an error for the value of a button. It gets text (question 2).
- If a field has its own action for Enter, Enter runs only this action, and the action now gets the text of the field. Today Enter also sends the form, and only the form has the text.
- Go code that reads the value of a button with `Get`, and expects a number or a bool, gets text (question 2).
- A required checkbox without a tick is an error on the server, also in a browser with JavaScript.
- If Go code reads a checkbox as a string, an unticked one gives an empty text. Today it gives the text "false".
- A project that imports the npm package must now call `connect` itself. Without this call, the page shows, but no button works. Nothing changes for the script tag, which our docs and generator use.
- An app can add its own attributes with `registerAttribute`. Their setting `delegatedEvents` has no effect any more, because each event works without it.
- A page script can replace `liveTemplateClient.send` and drop a message. Then no answer comes, so a button with `lvt-form:disable-with` outside a form stays locked too. Such a page must not use `lvt-form:disable-with` for this message.
- A click on a link waits for a save that is not finished. If the user presses Back during this wait, the browser can go one page further back than today. The save arrives.
- The questions 1, 5, 6 and 8 show more changes.

## The questions

| | Question | Your answer | The cost |
|---|---|---|---|
| 1 | A table has one row with a checkbox, and its value is the id of the row. The user ticks it and clicks "Delete selected". What arrives: the id, or only "yes"? | The id. Without a tick, `false` arrives. Today a single checkbox sends only `true` or `false`, but two checkboxes with one name send their ids. A checkbox without a value stays as it is. | Go code that reads such a checkbox with `Get` or `GetString` gets the id, and not `true`. `GetBool` and `Bind` still give true for a ticked box. For this, core counts each text as true, except an empty one, `false`, `0`, `off` and `no`. So a row with the id `0` looks unticked to `GetBool`. |
| 2 | A row has the id `61977923`, and a button sends it. Does the value of a button always arrive as text? | Yes. Today the client guesses from the characters: this id arrives as a number, and `6197a923` as text. A typed text already arrives as text in our local code. | Go code that reads the value of a button with `Get`, and expects a number or a bool, must change. `GetInt`, `GetString`, `GetBool` and `Bind` work as before. |
| 3 | A user clicks "Pay" two times, fast. Does the client stop the second click while the first one has no answer? | Not by itself, as today. An app stops it with `lvt-form:disable-with` on the button, or with a `<fieldset>` around the fields. Forms from our generator have the first one. | **If an app forgets both, the user can pay two times.** The other way is to stop it in each form that has a field. Then a user of a chat who sends two short messages fast must send the second one again. A form with only buttons, for example "+1" in our first tutorial, must stay free, because you decided in [M5d](m5d.md) that each click there counts. No way protects a payment after the first answer came. For that, the server must know the payment, and the docs say this. |
| 4 | A user clicks "Keep" in a row. Does each action tell the server by itself which row it was? | No. An app writes `value="{{.ID}}"` on the button, and this also works without JavaScript. An automatic row key is empty without JavaScript, so an app cannot trust it. tinkerdown needs the key, and it can add the key itself. | The developer still writes the id on each button. |
| 5 | An app has a method `Change()`. Does it get every field with a name? | Yes. Today it gets only a select, and a field whose value the template writes, for example `value="{{.Name}}"`. All others are missing, without an error. | **Text that the user typed but did not send goes to your server**, from more fields than today. An example is a comment that the user then deletes. The client sends it after a pause of 0.3 seconds in the typing. It never sends a password, a file, a card number (`autocomplete="cc-number"` and similar) or a field with `data-lvt-redact`. The developer must mark each other private field, for example a diagnosis, or the form. |
| 6 | Two old attributes have a newer way. Can we remove `lvt-debounce` and `lvt-form:action`? | Yes. [The old way and the new way](#the-new-way-for-question-6) are below. | An app that keeps one of them starts, and the log names the place. The first one then has no effect, so the pause has its usual length. Without the second one, the form can call a different method, or show the error "This action does not exist". In our repositories, three pages of the docs and the attribute list of tinkerdown use the first one. No app uses the second one. |
| 7 | A user clicks "Copy link". Does the client get an attribute that copies a text of the page? You moved this question here from [M5c](m5c.md). | No. The browser needs one line of script for it, and the docs show this line. | Each app writes this line itself. If its security policy forbids scripts in the page, the line goes into a file. |
| 8 | An app shows inside a different page, for example a live block in the docs. How does it say that the page is not its own? | With one option, `embedded: true`. It replaces `updateDocumentTitle: false`, which you chose earlier. The app then does not change the title or the address of the page, and it does not react to the Back button. | An app with the old option must change one line. TypeScript shows an error, but plain JavaScript shows nothing, and the app then changes the title of the page. In our repositories, only tinkerdown uses it. |

### The new way for question 6

The client sends the text of a field to `Change()` after a pause of 300 milliseconds. An app can set a different pause:

```html
<!-- old -->
<input name="title" value="{{.Title}}" lvt-debounce="500">

<!-- new -->
<input name="title" value="{{.Title}}" lvt-mod:debounce="500">
```

`lvt-mod:debounce` already sets the pause for `lvt-on:input`. Today it does nothing for `Change()`, so a developer must know two attributes for one thing. After M5e, it works for both.

A form can say which method runs:

```html
<!-- old -->
<form method="POST" lvt-form:action="save">
  <input name="title"> <button>Save</button>
</form>

<!-- new: the name of the button is the method -->
<form method="POST">
  <input name="title"> <button name="save">Save</button>
</form>
```

The new form exists already, and our docs and generator use it. It also works in a browser without JavaScript, and the old one does not. If more than one button runs the same method, each button has the same name and its own value, for example `<button name="vote" value="yes">`.

## tinkerdown

tinkerdown has a copy of 249 lines of the click code, and at least 180 of them go. A different work session changes tinkerdown at this time, and it asked for eight things:

| Wish | Answer |
|---|---|
| The value of the clicked button arrives, also outside a form (two wishes) | M5e does this |
| The key of the row arrives apart from the fields | tinkerdown adds it, with the button that M5e gives it (question 4) |
| All fields arrive as typed, for example `007` | Our local code does this already for typed text. M5e does it for buttons (question 2) |
| `data-confirm` ("Are you sure?") asks on the button of a form | Our local client does this already |
| A refused action keeps the typed text | M4b does this |
| A change of a different row keeps the text and the cursor | M4b does this |
| The button stays busy until its own answer | tinkerdown keeps its own code for this, and M5e permits it |

I move tinkerdown to the new click code first. After that, the other session changes its click part. I write to it before I start. The example folders that you excluded stay as they are.

## The next step

- **After your approval:** I write the new files of the client, which no page uses yet, and the part of core that reads lists and checkboxes.
- **Before the new connection of M5d:** the pages use the new files. The connection comes later, on this code, because both steps change some of the same files.
- **After that:** tinkerdown, and the client part of the step that sends files over HTTP ([M5f](m5f.md)). That part waits, because it changes the same code for a submit.

[Details for the agent](details/m5e.md)
