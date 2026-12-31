# Plan: M4b, one way to change the page, and one rule for what the user owns

M4b changes how the browser turns its tree into the page. M4a changes how the browser reads a message, up to that tree. The owner's short page is [m4b.md](../m4b.md). The plan of M4a is [m4a.md](m4a.md).

A push is an update that no action of this browser caused. The row path is the code of today that changes only the rows of a list, beside the usual comparison of the page. An edit is a change that the user made in a field. A save is an action whose message has the value of the field.

## State

Done: the audit, with trials in copies of core and the client, a second agent that tried to refute the results, and a review of the rule for edits (2026-12-25). The owner answered the seven questions and approved the plan on 2026-12-25. Phases A and C are done (2026-12-25). The audit of Phase B is done, and a second agent attacked it (2026-12-25). It changed decisions 5, 6, 11 to 13 and 15 to 19, and the contract. The owner answered the two new questions with the recommended options (2026-12-25, decisions 11 and 17). The first step of Phase B is done in core, client and lvt: `ctx.ResetField`, a form that waits for its own reply, and the rule without a page. Phase D is built, attacked by two agents and repaired (2026-12-26). It changed decisions 17, 22, 25 and 32, and added decisions 37 to 39. Its open criteria are the comparisons with M4a and the random test with 300 seeds. Phase B and Phase E are built, and they are joined on one branch (2026-12-26). One rule decides about each field, also in a row. Two agents attacked the joined code, and their findings are repaired (2026-12-26). It changed decisions 11, 12, 17, 24 and 34. A second attack with 19 findings is repaired too, except two that wait for the owner (2026-12-27). It changed decisions 3, 11, 12, 17, 24 and 34, and added decision 40. A third and a fourth attack are repaired too (2026-12-27). The fourth had 9 findings, and it changed decisions 11, 12, 17, 34 and 41. The repair of the sixth attack made the rule for the focus and for a menu smaller (2026-12-27). It changed decisions 11 and 17. The repair of the seventh attack changed decisions 17, 25 and 34 (2026-12-28). Phase F is built (2026-12-29). Phase G is built in part. A sort in a scrolled page and nested custom elements are faster, and `/simplify` ran on Phases D and G (2026-12-30). Next: Phase H.

| Phase | What | Repos | Lines | Waits for | Status |
|---|---|---|---|---|---|
| A | A number for each action, and form values as text | core, client | 0 | client: nothing. core: M4a Phase E | ☑ |
| B | The rule for what the user owns | client, core | 0 | A, M4a Phase D | ☑ |
| C | Scan only the added elements | client | 0 | nothing | ☑ |
| D | Our own comparison of the page, with the pairing | client | 0 | M4a, C | ☐ |
| E | Render skips equal rows, and the row path goes | client, core | 0 | B, D | ☐ |
| F | The checks of Render and Patch, and their rules | core, client | 5 | E | ☑ |
| G | `updateDOM` becomes four stages | client | 0 | F | ☐ |
| H | All suites, the speed, the docs | all | 0 | G | ☐ |

At the end 45 of 52 lines are green. Work is on local branches. Since 2026-12-26 they contain M5a: `m4b-end` in core and lvt, and `m4b-render` in the client. Phase E came from `m4b-rows` in core and the client.

The trial patches are in the owner's cache folder `livetemplate-m4b`, outside the repo. Use them as a source, not as commits.

## Decisions

**Scope**

1. Phases A, B and C run beside M4a, but the core part of A starts after Phase E of M4a. Both add an argument to `send.Encode`. The files `state/render.ts` and `state/patch.ts`, with their tests, can also start then. Only their use in `updateDOM` waits for M4a.
   - alternative: start after M4a | because: trial merges of these parts with M4a had zero or one conflict. The number had conflicts in five core files, only with Phase E of M4a. Render had nine, with 609 lines, and all came from Phase D of M4a
2. The changes in tinkerdown, handcar and the other apps are not in M4b. They come in [M1b](m1b.md), when each app moves to the new version.
   - alternative: handcar in M4b, as the brief says | because: handcar uses a client that is many versions old, and one jump is less work than two

**The number of an action (Phase A)**

3. The client sends a number `n` with each action over the WebSocket. Each update that this action causes repeats it as `answers`, beside `tree`: the reply, an Async result, and `Session.TriggerAction` to the calling tab while the action runs. A goroutine that keeps the session and calls it later causes a push, and so does what a triggered action triggers. Each event of a `Stream` has the number of the action that started it, but not if a page load or a link started it.
   - because: a button lets a helper write a text in a field with unsent text. As a push, the text did not show. The released client shows it after the user left the field
   - alternative: in `meta` for replies | because: an update with `meta` opens and empties a waiting form, so an Async result cannot have it
4. Core reads `n` before the rate limit, so a refusal has it too. Each action of the app has a number, and also `__navigate__` and `upload_complete`. `__ping__`, `__full__`, `__inspect__`, `upload_start`, `upload_chunk` and `cancel_upload` have none.
   - because: a refused ping has the form of a refused action. Without the number, it would count as the answer to the oldest action
5. The messages over HTTP have no number, because `fetch` pairs each request with its answer. The client counts these requests too. An answer that arrives after the answer to a later request does not change the page, and the client asks for the full page. This answer still ends its action, opens its form and has its names of `reset`. The audit did not run this version. The full page has no validation errors, because core keeps them only for the one answer. So the client takes from the late answer the slots whose whole text is one of the errors in `meta`, and puts them into the full page.
   - Since [M5b](m5b.md), core gives each answer over HTTP a number. For the end of an upload, this number decides. If its answer or the answer of its form is late, the client applies both again in the order of core. For two actions of the user, the rule above stays. An older core sends no number, and then the last answer about an upload wins, as in the release
   - If a socket opened after the request, a late answer ends its action and changes nothing. The socket and HTTP have different states in core
   - alternative: only the fields of the later request keep their text | because: core made the later update after the older one, so it does not send the other parts again. In a test, the full page went back to the older state
6. If the socket closes, its open actions count as lost. An action over the socket also counts as lost when the reply to a later action over the same socket arrives. Core gives no reply to a message that it cannot read.
   - A reply that arrived and waits for the full page keeps its own result, also if the socket then closes
   - If a connect fails, the actions in its queue count as lost
   - The form of a lost action opens again and keeps its text
   - A core without `answers`: a reply with a name in `meta.action` ends the oldest open action with this name. A reply without a name ends nothing. If it is a refusal and core never gave a number, the form that waits opens and keeps its text. No option is necessary
7. The values of a form go to the server as text. `GetInt`, `GetFloat`, `Bind` and the `min` and `max` of `ValidateForm` remove spaces first. They read `1e3` as 1000, because a number field permits it. Whole numbers are read from the text, so they are exact above 2^53. `ValidateForm` refuses a text that is no number in a field with `min` or `max`. A bool reads only the words that `GetBool` reads today, so `10` is not true any more.
   - alternative: keep the guess of the client | because: today `10` arrives as a number, so core must guess the text again, and `GetString` gives an empty text when the user types `true`
8. The text goes as typed, with its spaces. `required` in core refuses a value that has only spaces. For this, `BindAndValidate` validates a copy in which such a text is empty. **Owner, question 5.**
   - because: the validator does not permit a new meaning for `required`
   - All other rules check the text as typed. Otherwise 5,000 spaces pass `max=50`
   - The validator reports only the first rule that fails, so `min=2,required` hides `required`. `BindAndValidate` reads the `validate` tag of the field for this case
   - alternative: the client removes spaces at both ends, as today for numbers | because: a form without JavaScript sends them, and an app cannot get them back
9. The values of `data-*` attributes and of buttons keep the guess in M4b.
   - alternative: all values as text | because: they come from the app and not from the user, and the docs and handcar read many numbers from them

**What the user owns (Phase B)**

10. One rule replaces the special cases of `h2` and `h3`. It has [a table](#contract). It is for text fields, checkboxes, radio groups, selects, `<details>`, dialogs and popovers. A radio group is one value, and so is a select with more than one choice. **Owner, question 2.**
    - alternative: the special case for each type, as today | because: a radio group keeps the old choice after the user saved it, a refused checkbox stays ticked, `<details>` closes by itself, and an open popover shows old content
    - If the option or the button that the user chose goes away, the edit goes too, and the field shows the value of the server
    - A select without a mark has no value of the server, because the browser chooses the first option itself. If the server then marks this option, it is the same choice, and an edit of it stays
11. A push does not replace an edit that the user did not send. The answer to an action that the user started after the edit replaces it, for example a button that loads a template. **Owner, question 1.** It changes the decision of 2026-12-20.
    - alternative: replace it, as decided then | because: in random runs with 684 typed letters, the rule of 2026-12-20 lost 68. This one lost none in runs with 671. Today's client lost 135 in runs with 677, all in fields that the user left, because it protects only the field with the focus
    - The open state of `<details>`, dialogs and popovers never goes to the server, so it is not an edit. If the server changes it, the server wins
      - A `<details>` that the user opened, and that is closed in the template, closes after a choice in it. A choice is an action or a link, also if the form is around the menu, or if a script or a radio button sends it
        - because: with the released client, a menu made with `<details>` closes at each update. Apps have such menus, and a menu that covers the page after a choice looks broken
        - It closes at the next update that changes the page, as in decision 17. This can also be the update of a different person
        - It stays open if the user did something else since the choice
        - An automatic save, an action in its `<summary>` and an error do not close it, because the menu can show the error. The released client closes it in these cases
        - If the user is in a text field or a select in it, it stays open. This is also so if the focus goes back to such a field after a click on Save
          - because: the user would lose their place in a form that adds one entry after another. The released client closes it
        - alternative: only `ctx.ResetField` closes it | because: each such app would need a change
    - A write in the field with the focus keeps the caret and the marked text, also before the first letter of the user. The browser gives no caret for a number and an email field. There, a value waits until the user leaves the field, but not the answer to an action of the user
      - A number field shows `1.`, and its value is `1`. Spaces in an email or a URL are the same. So the client never writes the value of such a field back after the first letter
        - because: a push then took the dot away and moved the caret, and `1.05` became `051`
      - A popover has no attribute for its open state. An update changes only its content, and only `ctx.ResetField` closes it
      - If the user closes a dialog that the server opened with `open`, a second click on the button of the app does not open it. The app then needs `ctx.ResetField` with the id of the dialog. The docs say it
      - The client notes what the user opened with an observer on `open`. It does not read the page for it
      - `lvt-el:toggleAttr` with `open` counts as an open state too, and not as an attribute of decision 20
    - A checkbox or a radio button with `lvt-on:click` shows the value of the server after its reply, also when this value did not change. Otherwise a refused tick stays
      - alternative: also a checkbox or a select with `lvt-on:change` | because: an app that does not write `checked` or `selected` would then lose each choice of the user
    - An edit counts as sent only if the message contains its value. In the trial, an Enter key with an action but no text counted as sent, and the next push removed the text
      - The client compares the values, and not only the names. If the event of the field itself started the action, the edit counts as sent without a comparison, because a checkbox sends `on` for both states
      - A select with more than one choice, and fields with one name, send only the last value today. Such an edit counts as not sent. [M5e](m5.md) repairs the message
    - If the server refuses a save, or a save is lost, the edit counts as not sent again, except if the last save that the server accepted has this text. Otherwise the next push removes a text that the server never stored
    - At the first connect, a field can show a different value than its HTML, because the user typed before the script was loaded, or because of Back or a reload. It counts as an edit that is not sent. The client compares with a new element from the same HTML, and only if the user was active or the page came from Back or a reload. After Back, Chrome can put the text in the field later than this. Such a text does not count ([known gaps](#known-gaps))
      - because: a browser changes the value of some fields itself. For example, `value="1,000"` in a number field shows an empty field
    - An automatic save that waits goes out before a click or a submit sends its action. If the submit has the same field, the save does not go out
      - because: today the client sends the submit first. In a chat, the app empties the draft, and the late save fills it again
      - Phase B does this for `Change()`. [M5e](m5.md) does it for `lvt-mod:debounce`
    - If the socket closes or the request fails before the answer to a save of `Change()`, the client sends the field again after the next update. This is usually the first tree of a new connection. It does so one time for each save, and only if the page does not have the text
      - Not if a different person changed the value after the last letter of the user, and not if a later submit has the field. The old text would replace the newer one without a sign. The field still shows the text of the user
      - because: the text stayed in the page, but the server got it only at the next letter
      - alternative: also for `lvt-on:input` | because: this is an action of the app, and it can do more than save
      - One time only, because the server can have closed the socket for this message
    - A date or a time that the user typed only in part is an edit, although the browser sends no event for it (`validity.badInput`). The client does not save it
    - While the user is in a date or a time, the client writes no value from a push, and no `min`, `max` or `step`. For a number, this is only so while it is typed in part
      - because: in Chrome, a write of `min` or of the same empty value removes the part that the user typed
      - alternative: only until the date is complete, as planned first | because: Chrome gives a complete date after the first digit of the year. A write at this moment starts the year again
    - The answer to an automatic save (`Change()` or `lvt-on:input`) does not write in the field with the focus. The client keeps the value back, and writes it when the field loses the focus, if the user typed nothing new. **Owner, question 8.** It changes row 6 of the table
      - If the server refuses an automatic save, the text of the user stays, also when the field loses the focus. The error shows beside it, and `ctx.ResetField` is the way for an app that wants its own value back
        - because: after an error, core keeps the old data. So the reply has only the old text, and to show it removes the text that the user must correct
      - An automatic save counts only for the text that it sent, and never as a later action for a different field. Otherwise the user types in B, its save starts, and the answer replaces the unsent text in A
      - because: an app can clean the text during the typing. The user types `John `, waits, and types `Smith`. The result is `JohnSmith`
      - The answer to a click or a submit writes at once, and `ctx.ResetField` too
12. If the client skips a value of the server because of an edit, it keeps this value back. It writes the value at the reply that ends a save, if the server accepted the current text and no save of it is open. If the text of the field is not the accepted one, the value waits for the reply to the next save.
    - The server accepted a text if the last save that it accepted has this text. So the text counts as accepted if the user sends it two times and only the second save is refused
    - An automatic save without an error is no proof, because `Change()` can check a field and not store it. Its text counts as accepted only if the page shows exactly this text, or if the answer to it brought a value that nobody had before. Otherwise the save counts as possibly stored
      - because: a field for a number stores "12" and leaves "12,50" out. An earlier stored save says nothing about the next one. If the client counted it, the page went back to "12", and Save stored it
      - An accepted automatic save still leaves the text in the hands of the user. If the server then has the value from before the edit again, the app had the text only in its state, and the text stays
        - The protection ends when the page gets a different value while the user is not in the field. If the value from before comes after that, somebody set it. It shows as soon as the user is not in the field
        - After an update, the released client gave the focus back to the last field. So a field that the user left counts as "in the field" after an update, up to the next key or click
        - alternative: keep each value that the server had in between, as built first | because: an undo, a "-" button or a new record did not show
      - because: in Chrome, the push of a different person then replaced a text in the field with the focus, and the released client keeps it
      - The client asks with `reads` in each message that has fields. Core then answers with `read`, the names of the fields whose value the app read, also if there is none. For such a field, a later change of a different person shows, but only when the user is not in the field and no save of it is open
        - because: an app that corrects a text to the value from before sends nothing back. The field then never showed a change of a different person again
        - alternative: count each answer without an error | because: an app can have `Change()` for one field only. Then a text of a different field goes away
        - A value counts as one of a different person only if the user did not send it. Otherwise an app that stores a field only at the submit gets the text of an earlier submit back in the field
        - The text also stays if a later save was refused or got lost with the connection, or if the app then read a different text. Then nobody knows what the server has
        - An older core sends no `read`. The text then stays until a submit or `ctx.ResetField`
      - A submit whose action did not read the field is no save of it, for example a second button of the form
      - The client keeps at most 8 saves without a proof, because each one has the full text of the field
    - A lost action writes nothing. A lost save with a different text, after the last accepted one, counts as possibly stored. Then the text of the user counts as not accepted
    - The first tree keeps a value back only if it is not the value from before the first edit. Such a value came from a push or from a different person
    - because: an action that does not store the field would leave the page different from the server
13. After a new connection, a text that the server did not accept stays. An accepted text stays if the server again has the value from before the first edit. Otherwise the value of the server wins. **Owner, question 3.**
    - alternative: the server always wins | because: a text that the app does not store goes away each time the connection stops for a moment. Today it stays
    - The client keeps the value from before the first edit until it writes a value that is different from the text of the user. With a save for each key, the value from before the last key would look like a new value of the server
    - If the client keeps a text at the first tree, this text counts as not sent from then on. Otherwise the next push removes it, and the server does not have it any more
    - If the answer to a save brings a different text, for example `abc` for `ABC`, the record stays, and the new text takes the place of the text of the user. This applies only to the answer to a save of this field, also if it waited for the full page or for the first tree. After a value from a push or from a different action, the record goes
    - If a first tree has the text of the field, this text is now the last one that the server accepted
    - The results of the replies that Repair holds count before row 1 reads the first tree
14. The answer to `__full__` is not a new connection, and it answers no action. The client applies it first, as a push, while the held saves still count as open. Then the rule reads each reply that Repair holds, in its sequence, with its `answers`.
    - because: in the trial it counted all sent saves as answered, and a push then replaced the text of a save that was still open
15. `ctx.ResetField(names ...string)` makes a field show the value of the server again, also if this value did not change. A name is the `name` of a field or the `id` of an element. For `<details>`, a dialog or a popover, it sets the open state of the template. The update has the names as `reset`. **Owner, question 4.**
    - alternative: `ctx.SetField(name, value)` | because: the page then shows a value that the state does not have, and the next update does not repair it. The owner decides this in the question on the short page
    - alternative: no command | because: the owner wants one. A form that succeeded still resets its fields, and its dialog closes, without a command
    - In an update with `answers`, an edit that started after the action stays. In an update without it, the command removes each edit of the field, because the app asked for it. This is so also if the text is equal to the value of the server. While the user composes a character, it waits (decision 16)
    - Core sends each update today, also an empty one. The client uses the names after the change of the page, also if nothing changed. It looks only at fields, `<details>`, dialogs and popovers, and ignores an empty name. For a name that is not in the page, it writes a warning in the console
    - The names go out also if the action returns an error, except for an action from `Publish` or `TriggerAction`. Such an action sends no update after an error. A refused login can empty the password this way. The docs say: call it after the save, because otherwise a failed save also removes the text
    - Names from `Mount` and `OnConnect` do not count, and core writes a warning. `Mount` also runs after a change in a different tab, and this must not remove a text
      - alternative: they count for a link | because: a form that changes its record needs `data-key`, and then no command is necessary
    - A form POST without JavaScript needs no names, because the browser gets a full new page
16. While the user composes a character, for example in Japanese, each write to this field waits. At the end, the client reads the table again, and does not repeat the write.
    - because: a phone composes each word, also in English. In a test, a write that waited changed `Hello` to `hel`
17. If the client writes a value in the field with the focus, the caret, the selection and its direction stay with their words. The scroll position stays too. The client does not write a value that the field already shows, because this removes the point of `1.`.
    - The rule also keeps the ticks of a radio group when a row goes, and makes the first choice of a new `<select>`. A ticked button that goes to a row with a different form shows what the server says
    - The client gives the focus back only if the update took it away and nothing else has it. **Owner, question 9.**
      - because: today it also takes the focus from a button or an editor. In Chrome, the next letters of the user then went into a different field
      - If the update removes or hides the element with the focus, the text field gets it from which the user came to this element. `tagsinput` of `lvt/components` needs this: the user clicks a suggestion, and the list goes
    - When a form goes out, the client remembers the last text field or select of this form in which the user was. The field gets the focus back at the next update that changes the page. **Owner, question 10.**
      - because: in a chat, the user goes on typing. The released client does the same, but it also does it after a push without an action
      - It does not matter who sends the form, or where the Send control is: a button, a custom element, a `<div>` outside of the form, or a script
        - because: the seventh attack lost a note, since the client asked if the control was near the form
      - The field counts also if it just lost the focus, because Chrome sends `change` before `blur`. Then a form that saves itself does not give the focus to the field before the last one
      - If the user pressed a field to come there, this press is no Send, and nothing is remembered
      - A form without a field of the user, which a script sends, does not replace the memory
      - Many apps store something, answer with the same page, and push the change after it. Examples are lvtpb, `lt.Async` and `handler.Publish`. So an answer without a change does nothing, and the client still remembers
      - The next update can be the one of a different person. It then moves the focus one time, as with the released client. An update without an action before it never moves the focus
      - Only what the user does ends the memory: a press or a trusted click on something else, Tab, an arrow, Escape, Enter, the space bar or a key that scrolls. A focus event does not end it, because a script can move the focus
        - alternative: the focus on another element ends it, as built first | because: a menu whose script gives the focus back to its `<summary>` stayed open
      - The focus goes back only if it is not in a different field at that moment
        - because: a random test lost letters. The change came while the user typed in the next field, and the focus went back to the old one
      - A letter does not end it and does not move the focus. The page can have a shortcut for it
        - alternative: the letter moves the focus to the field, as built first | because: shortcuts of a page did not work after a click on Send. With the released client, they work
      - A new element with `autofocus` gets the focus if the field is gone, locked or hidden, for example in the next step of a form. It can come with a later update than the one that took the field away
        - because: the released client put the focus there. Otherwise the next letters of the user are lost
      - alternative: a different rule for each result of the action, or for each place of the control, as built first | because: three attacks found cases in which it was wrong. Each repair made it longer
      - If the user presses a button with `lvt-on:click` that sends no form, a new element with `autofocus` gets the focus. Otherwise the focus stays on the button. If a script clicks such a button, for example for a shortcut, this does not count. The released client moves it to the last field, and question 9 decided against it
    - An element that is locked or hidden for some time gets the focus back when it opens, if the user went nowhere else. This is for `disabled` of the server, a locked `<fieldset>`, `lvt-form:disable-with` and `hidden`. One place decides it (`dom/focus.ts`)
    - `disabled`, `readonly`, `hidden` and `inert` of the server wait until the first update after the user left the text field or the select. Otherwise the letters that the user types in this moment go away
      - because: if they come when the user leaves the field, the field is locked before the click on Save. The save is then without its text
    - On the field with the focus, the client writes only the attributes that the server changed. What a script or the user changed stays, for example the height of a `<textarea>`, `type="text"` of a password, and `aria-expanded`. After the user left, the next update removes it, as the released client does
      - alternative: the same rule for each element | because: a button with the text "Adding..." or with a class then stays so for good
    - If the element with the focus is made again, the new one gets the focus. It is the one with the same `id`, the only one with its name in the form with the same `id` or name, or the one at the same place among the fields with its name. If the other fields changed too, nothing gets the focus. The field from which the user came follows the same rule, for example when an editor closes in one row and opens in a different one
    - In `dom/focus-manager.ts`, the rule that skips a field and the search by index go
18. Only the reply to the submit itself opens and resets the form. The reset leaves the edits that came after the submit: text, ticks and files.
    - because: today all three go away, and the reply to a different action also empties the form
    - The number of the reply finds the action first. A message that a page script sends in place of the message of the form belongs to the form, also with a different name. If the page sends nothing, the form opens at the next reply to an action and keeps its text. `updateDOM(element, tree, meta)` still opens it too
    - If such an edit exists, the client resets the other fields one by one
19. Rule `z2` goes. It stops all changes of the page while a field with suggestions has the focus.
    - alternative: keep it until M5 | because: with the rule, a change does not touch this field. In Chrome, the open list stays when a different part of the page changes, and also when a class of the field changes
    - The same test looks at an open select and a date picker, because the rule for the focus also protects them today. All three stay open, and close with the released client. The test needs a Chrome with a window
20. If the server changes an attribute that `lvt-el:setAttr` set, the value of the server wins.
    - because: today the server cannot change it again
    - The same applies to `toggleAttr`. A class of `addClass`, `removeClass` or `toggleClass` stays, because the server changes the other classes of the element

**The scan (Phase C)**

21. The client looks for `lvt-*` attributes only in added elements and in elements that got a new `lvt-*` attribute. After a failed update it looks at the full page. Handlers with `onElement` still see each element at each update, so the client keeps a list of their elements.
    - alternative: scan the full page each time | because: after each update it reads the whole page. With 10,000 rows with a form, a look at the page took 190 ms and now takes 33 ms. A sort stays at 7 s in this phase, because Chrome moves such rows slowly. In a trial, the new comparison of Phase D repairs it
    - An element that a page script adds is connected at the next update that changes the page, as today. The first plan did not connect it, but five of the ten faults that the attack found came from this. An observer of the browser notes such an element, so no full scan is necessary

**The comparison and the pairing (Phase D)**

22. Our own code compares the page with the new HTML, in place of the library `morphdom`. The row path stays in this phase, and its `morphByKey` calls the new code. So `morphdom` goes in this phase.
    - alternative: keep `morphdom` | because: it reads each element, also in rows that did not change, and it pairs elements only by position or key. The trial has 560 lines for this
    - The bundle gets larger, and not 12 kB smaller as the first plan said: 58.0 kB compressed, and 46.3 kB before this phase. After Phase E it is 56.6 kB, and 62.7 kB with the rule for what the user owns. The repairs after the last review add 0.8 kB. The code that finds the places in the HTML and the partner of each element is larger than `morphdom` and the row path were
    - alternative: one phase together with E | because: the two together are 1,250 new and 2,180 old lines, which is hard to review. With only this part, 1,629 of 1,630 tests of the client pass
    - Rule `z8` stays with a new meaning: the client compares the full page a second time. It does this if the browser dropped a mark or a row, or if an error stopped the first change. Phase E changes its text in `stages.json`
    - Rule `z6` also covers a new case: the elements beside the rows can be other ones. The client then compares the full page after it changed the rows
23. Render marks only the places of the template whose shape changed. Patch pairs elements without a key by these places. It comes in the same step as decision 22.
    - A mark is never in a tag. If a branch of the template ends in a tag, for example `{{if .A}}<a href="/x"{{else}}<a{{end}} class="c">`, the place has no mark. The trial had marks there, and broke the page. A search in 3,285 files of the apps found no such branch
    - because: without the pairing, a test that passes today fails: text that the user typed goes to a different list
    - alternative: a mark on every element | because: it lost 2,920 of 133,243 elements in a random test and this one lost none. Today's client loses 15,067
    - alternative: marks only when the number of elements differs | because: it lost 4,460
24. No mark is in the page, in `lvt:before-update` or in a record. If a listener reads `detail.to`, it gets all rows, in their place in the new page. What it writes or removes there comes in the page if the update does. If the listener cancels, it gets a new copy of the same HTML the next time.
    - because: handcar's editor reads all rows, and a mark would look like a conflict to it
25. A new row takes the element of a removed row only if the list has keys from the content (`_k`).
    - alternative: also in lists with `data-key` | because: the text that the user typed in the removed row then shows in the new row
    - A new row in a list with `data-key` is always a new element. A row without a key can still get the typed text of a removed row, but not if a hidden field `id` says that it is a different record
    - In a list without a key, the client compares the content of the old and the new rows, and does not follow the operations of core. Equal rows pair from the start and from the end of the list, and between rows whose content is there one time. Core sends "remove one blank line, add an equal one at the end", but the user sees that the second line got a text
    - because: the text of the user, a tick, the focus or a listener went to a different blank line. The third attack found this
    - A row in which the user typed goes with its record, also if a new row is equal to its old content. The new row is its record in two cases. It has the same id in a hidden field, such as `id` or `item_id`. Or the row had no id yet, and the new row shows a text that an automatic save of this row sent. In the answer to this save, the only new row with an id is it too, because the app can store a different text
      - because: in a table with an empty last row, the first save gives the row an id, and a new empty row comes after it. The element of the user went to the empty row. The next save then had no id, and a second record came. The released client sends the id
      - This is also so for a row with an empty `data-key` that gets a value, and for one form outside of a list. The released client makes a new element there, and the second record comes
      - It does not apply to the answer to a click or a submit, because the user can go to the next record with it
    - alternative: core sends the place of the row | because: core knows such a row only by its content, and the client has both lists
26. Patch looks for the row with the focus one time, and not for each row.
    - because: a sort of 10,000 rows took 4.1 s in the trial, and 0.2 s with this change

**Render and the row path (Phase E)**

27. Render is a function without side effects. It gets the old and the new tree and the lists that Merge changed, and gives the HTML. Two equal nodes are the same object, because Merge shares them.
28. Render does not write rows that did not change. One empty row with a number stands for each run of them. This is so for each list whose rows are one element, also in a `<select>`, also without keys, and also if each row has its own text beside the element.
    - alternative: one marker for each equal row | because: one changed row then takes 3.3 s with 10,000 rows
    - alternative: only lists with a key | because: Merge knows the old place of each row, so a key adds nothing
    - alternative: a second path for lists in a `<select>` or for special rows | because: the client then has two ways again
    - Other lists are written with all their rows. Examples are a row with two elements, and a `<div>` in a row inside a `<p>`: the `<div>` ends the `<p>`, and the parser splits the row
29. Patch finds a row that stays by its place, and does not read it. It compares all other elements with their new HTML (`isEqualNode`), and skips the equal ones. It does not skip an element that did not take its last update.
    - because: in the trial, an element that kept old content because of the focus, a guard or a popover stayed old
    - alternative: also read each row in which the client set a class | because: the row has this class already. With 3,000 rows and a class on each, a change of every second row was 40% slower than before
    - alternative: a step of its own, before Phase D | because: alone it makes a change beside 3,000 rows slower than today, 107 ms and not 93 ms
30. A list whose rows have no end tag gets its last row in full, old and new.
    - because: the parser puts the text after the list into the last row. Today 86 of 360 such pages are wrong
31. If a page script moved rows, Patch finds them, without a comparison of the full page. It puts them back in the sequence of the server if the server adds, removes or moves a row.
    - because: an update after a drag took 59 ms with 1,000 rows, 21 ms today and 11 ms with this change
    - The order of a script stays while the server adds, removes and moves no row of this list. **Owner, question 11.** The released client keeps it only if the update changes nothing but rows of lists that are directly in the page
      - Not in a list in a row, for example the cards in the columns of a board. There, each update brings the order of the server, as today
      - Not if the text between the rows is different from row to row, if a script took a row out, or after an update that the page refused
      - In a list without a key, a row that changes counts as a new one, because core knows it only by its content. The order of the server then comes back
    - A refused drag goes back. **Owner, 2026-12-28: "Back in To do".** A row is dragged if a script moves an element that holds the target of the last press. A press is a `pointerdown`, or a `keydown` for a row that a key moves. Tests: `script-moves.test.ts`, and `a refused drag` in `TestPageScripts`
      - An action that goes out before the next press takes the list that the row left and the list that it came to. If its answer is an error, or an HTTP status of 4xx, these lists get the order of the server. The client has it in its tree
      - Moves of all other elements do not count: a sort, a timer, a carousel, or a filter during the typing
      - The next press ends this memory, so a drag without an action stays when a later action is refused. Several keys on one element are one press
      - If another open action has one of these lists, they wait for its answer. A list that an update put into the order of the server needs nothing more
      - While the pointer is down on a dragged row, an update does not move this row, and its lists keep the order of the user. It writes texts, new rows and removed rows. The lists get the order of the server with the answer, or with the next press if no action went out
      - While the pointer is down on a row that no script moved, an update does not sort its list. The browser makes a click only if the same element is under the pointer at the press and at the release. The list gets the order of the server 50 ms after the release, because the click of a touch comes a little later. If the page does not hear the release, a move of the mouse without a button ends the wait. Test: `TestSortDuringAClick`
        - alternative: move the scroll position with the row | because: a list without a scrollbar cannot move. The released client loses the click there too
        - alternative: only the row stays, and the others move | because: the row is then at a wrong place in the new order
      - A list with the order of the server also loses a sort by the page, and an accepted drag that the app did not store
      - alternative: undo each move of the script | because: the client then guesses which moves belong to the action. The eighth attack found eight faults with this one source
      - alternative: a drag without an action waits for the next one | because: a refused form then moves panels that the user arranged
    - The client knows this from a `MutationObserver`. It also counts how often an update itself changed the children of an element. If the observer saw more changes, a script ran in the middle of the update, and the client does not trust the places in this element
    - alternative: check the place of each row in each update | because: this reads 10,000 rows for one change
    - Before the first update of a page, the client has noted no rows. Then the key says which element a row is, if each key is there one time. With keys that come twice, or without keys, the client writes all rows and compares them
    - With more than 50 moves in one update, the observer stops, because it adds 100 ms to a sort of 10,000 rows. The next update then checks the places
    - A new element comes after those that go at the same place, and these go at the end of the update. If one of them had the focus, Tab then leads to the new element, as in the released client
32. The row path goes: `state/range-dom-applier.ts`, `state/frame-morph.ts`, `state/row-space.ts` and `utils/repeated-keys.ts`. It did not wait for Phase B. The content of an open popover now changes at once, and the popover stays open.
    - alternative: keep it for lists with a key | because: the client then has two ways to do the same work
    - Its helpers go too: `changeRows`, `planMorph`, the placeholders in `UpdateResult`, and `html`, `rowIds` and `noteRowIds` in `state/tree-renderer.ts`. The rules `z4` to `z6` are gone
    - After the first tree, when the browser has time, the client notes which element is which row (`state/note-rows.ts`). So it finds the rows of a list without a key too. It only reads the page, and it does nothing if a script changed the page before
41. If a message changes only texts, and the client knows their text nodes, it writes them directly (`state/direct-text.ts`). It learns the text node of a slot from an update that compared the page and wrote only texts.
    - It learns only if no script changed the page since the update before, and if each text that changed has one write. A text in an element with `lvt-ignore` has none
    - because: with one write for two equal texts, both slots got the same text node, and one of the two texts stayed old
    - If texts change from the same text to the same text, nobody knows which node is which. The client then writes them directly only if all of them get the same text again
    - alternative: Patch gives the slot of each write | because: it compares the page and not the tree, so it does not know the slot
    - because: a new text on a small page took 0.28 ms, and 0.18 ms with the released client. Now it takes 0.09 ms
    - It compares the page as before if a script changed anything since the last update, if a field waits for a write, if an update was refused or stopped, or if the page has an `lvt-guard`. The `MutationObserver` of decision 31 says what scripts changed
    - Not for a text with HTML or an entity, for an empty text, or for one in a `<select>`, `<textarea>`, `<pre>` or `<title>`. The parser can make something else of them
    - Each update that changes more than texts makes the client forget all text nodes. So does each change of a script
33. The list of the server wins over rows that a page script added, except in an element that refuses the update with `lvt-guard` or that has `lvt-ignore` on its parent. **Owner, question 6.**
    - alternative: keep such rows | because: Patch must then find and protect them, and only handcar's editor adds rows. It already uses `lvt-guard`
34. An update puts back what a page script changed on the page: children, texts and attributes. One case is different. A row stays as the script left it if its list is directly in the template of the page, its rows are known by their `data-key`, no list is in them and no text between them, no `lvt-guard` is around it, and this update itself says which of its rows changed. The client keeps the note, so an update of something else puts the row back.
    - because: this is what the released client does in each case of the second and the third attack. It changes such a list only by its operations, and compares the full page for all else. A button that a script set to "Adding..." goes back. A script that formats a price after each update gets the text of the server each time. A card in an empty column goes back. A translated row stays when a new row comes
    - alternative: a row without a list always keeps the change of the script, as decided before | because: it broke three usual kinds of page script
    - alternative: always compare each row that a script changed | because: a new row in a list then brings back the old text of a translated row
    - A row that is known by an `id` is compared, also if a `data-key` with a different value comes after the `id`. The released client does the same
    - A script can take a row, a list or a section out of the page and put it back. Nobody saw what it did there, so the next update compares all of it
    - What the user typed in an element with `contenteditable` counts as a change of a script as soon as the user left the element
    - An observer notes the changed elements, so an update reads only these rows. While nothing updates the page, it lets go of elements that are not in the page any more
    - A custom element runs in the new HTML before the client compares it. So its drawing is in the new HTML too, and the element keeps it
      - because: the released client reads the new HTML in the shown page, where each element draws itself from its attributes. The hidden document runs none, so elements lost their text, children and attributes
      - alternative: remember which elements drew their content, as decided before | because: it guessed, it was wrong in four kinds of pages, and it was slow. These rules are gone
      - The client moves the new HTML into the shown page only if it has such an element that differs. It then runs only the elements that differ. If they are 10 or more, or if it is the first tree, one call runs them all. Those with rows that stay still run one by one
      - When a class comes in the new HTML for the first time, all elements of the class run with all of their rows. The client notes if one of them draws something in itself or beside itself
        - because: the seventh attack had elements that draw nothing without rows, or without an attribute. The client then took the class for one that draws nothing, and the next update removed what it drew
      - Later, if nothing says yet that the class draws something, an element with rows that stay runs without its rows. If it draws nothing, the client leaves the rows out of the new HTML. More children in the page than the old tree says are also a sign that the class draws something
      - A class that draws something beside itself runs before the client reads the children around it. The client also learns it from the page, when new attributes of an element bring a new neighbor
        - alternative: run each custom element before its neighbors are read | because: an update of one row then runs all of them
      - If only rows of a list at the top of the template change, the elements outside these rows do not run, as with the released client
      - If the new attributes make the element in the page draw itself again, the client compares its content again. It does this only if the update does not write all that the code changed
        - alternative: do not watch the code, and compare all elements one time at the end | because: a trial saved only 10 to 35 ms with 1,000 elements. It is also a second way to find changes
      - An element that draws itself only in `connectedCallback`, or later, loses its content at the first tree. It needs `lvt-ignore`, as with the released client
    - If an update changes the sequence of elements, the scroll positions stay. Otherwise the browser follows one of the moved rows
      - From before the change until the next frame, an animation sets `overflow-anchor: none` on the elements that the user scrolled. The client reads no layout after the change
        - It starts before the change, because a script of the page can read the layout during it. Examples are `attributeChangedCallback`, `connectedCallback` and a handler for `blur`
        - The plan tells if a row above the user goes below. If not, the browser follows the row at the top, as with a new row
        - A second sort before the next frame keeps the hold and looks at nothing. So ten sorts at once make 3 layouts, and not 10
          - Ten sorts at once of 1,000 rows, all work of the browser: released client 78 ms, before this repair 164 ms, now 97 ms. With 200 rows: 27, 44 and 29 ms. Medians of 7 in turns
        - alternative: start it for each list whose rows move, and stop it after the change if it was no sort | because: if a script reads the layout during the change, a row that comes to the top moves the page
        - alternative: read the scroll position after the change and write the old one | because: in a long list, this layout takes most of the time of a sort
40. A page can replace `updateDOM`, also with an async function, with one that gives nothing back, or with one that never calls the client. The client does not read its result. It pairs the cause of an update with the tree, or with the call that runs.
    - because: a page that only measured the time of an update broke its forms

**The sequence of updates, and errors (Phase D)**

37. If a script starts an update while another one changes the page, the new one waits. It runs after the first one, its `lvt:updated` and its reply, also if the first one fails. All updates run in the sequence in which they came (`state/turns.ts`).
    - alternative: run it at once, as `morphdom` did | because: Patch works by a plan, and the plan is wrong if the page changes in the middle. The code before this phase gave wrong pages in this case
    - After 100 updates that each started the next one, the browser gets its turn. Otherwise an app with this error blocks the tab
    - `updateDOM` returns at once for an update that waits. Its result has no rules, and `ok` says nothing
    - Each message of the server goes through `client.updateDOM`, because a page can replace this method. `TestRecordExample` of core checks it in Chrome
38. If an error stops a change, the client compares the full page at once, in the same update. If this fails too, the old tree stays, and each later update compares the full page until one succeeds.
    - alternative: only ask core for the full page | because: in a random test with errors, the page then stayed wrong more often than before this phase
39. An element that did not take its last update gets it with the first update after the reason ends. Only `lvt-guard` is such a reason, because a field with the focus and an open popover take each update. An equal message is enough: the client asks the page again at each message. An element that loses its `lvt-ignore` gets it with the next change.
    - because: before, the element stayed old until the server changed it again

**The tool (Phase F)**

35. List `y` stays, with a new question: which rows of this list does Render write? Its rules are `y1` (all rows, because the client cannot count them), `y2` (all rows, because their template changed) and `y3` (only the rows that changed). `w2` is the empty row, `z3` a page that the client does not know, `z8` a second comparison with all rows, and `z7` all other updates. The number of lines stays 52. List `h` has the rows of the table below since Phase B: 12 rules in place of 4.
    - alternative: delete the list | because: the contract then changes in four places, and decision 28 still needs a rule
36. While the tool records, Render also writes the full HTML without marks. Above the size of one answer, the record has no HTML.
    - alternative: record the short HTML | because: the tool would show an incorrect list, and the check could not compare it with `html/template`

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `context.go`, `lifecycle.go`, `async.go`, `stream.go`, `mount.go`, `internal/session/registry.go`, `internal/send/response.go`, `internal/send/encode.go`, `inspect/contract.go`, `reset_field_test.go` (new), the tests of `Encode` and of the records, `docs/references/api-reference.md`, `docs/references/controller-pattern.md` | 15 |
| core | `action.go`, `mount.go`, `session_impl.go`, `page.go`, `internal/send/message.go`, `internal/send/encode.go`, `internal/send/response.go`, `internal/session/registry.go`, `async.go` | 3 to 6 |
| core | `action.go`, `formvalidation.go` | 7, 8 |
| core | `inspect/stages.json`, `inspect/lines.go`, `inspect/browser.go`, `inspect/page.htm`, `inspect_check.go` | 10, 19, 32, 35, 36 |
| core | `wire_fixtures_test.go`, `testdata/wire/` (the field `inPlace`), `update_parity_test.go`, `inspect_record_test.go`, `internal/fuzz/invariants/ts_oracle.go`, `inspect/browser_test.go`, `inspect/log_test.go`, `inspect/exampleapp/answers_test.go`, `inspect/exampleapp/data/`, `e2e/inspect/wire_test.go` | 32, 35 |
| core | `docs/design/update-flow-details.md`, `docs/specifications/tree-update-specification.md`, `docs/references/client-attributes.md`, `CHANGELOG.md` | all |
| client | `dom/user-state.ts` (new), `dom/controls.ts` (new), `dom/open-state.ts` (new), `state/open-actions.ts`, `state/frame-morph.ts`, `state/range-dom-applier.ts`, `state/update-record.ts`, `types.ts`, `dom/client-owned-state.ts`, `dom/focus.ts` and `dom/caret.ts` (from `dom/focus-manager.ts`), `dom/radio-groups.ts`, `state/form-lifecycle-manager.ts`, `state/change-auto-wirer.ts`, `state/repair.ts`, `dom/form-methods.ts` | 6, 10 to 18 |
| client | `livetemplate-client.ts`, `dom/event-delegation.ts`, `types.ts` | 3, 7, 9, 19, 21 |
| client | `dom/reactive-attributes.ts` | 20 |
| client | `attribute-registry.ts`, `state/change-auto-wirer.ts` | 21 |
| client | `state/render.ts` (new), `state/patch.ts` (new), `state/merge.ts`, `state/tree-renderer.ts`, `state/row-nodes.ts` (new), `state/row-element.ts`, `state/changes.ts`, `state/page-memory.ts`, `state/direct-text.ts` (new), `state/note-rows.ts` (new), `utils/select-choice.ts` (deleted), `package.json`, `README.md` and `scripts/release.sh` (`morphdom` goes) | 22 to 31, 33, 34 |
| client | `state/range-dom-applier.ts`, `state/frame-morph.ts`, `state/row-space.ts`, `utils/repeated-keys.ts`, `tests/range-dom-applier.test.ts` | 32 (deleted) |
| client | `state/update-record.ts`, `tests/update-record.test.ts`, `oracle-session.js` | 32, 35, 36 |
| lvt | the two handler templates with the guard of 500 ms, their golden files, `e2e/rendering_test.go`, `e2e/attribute_registry_test.go`, `e2e/escaped_key_test.go` | 21, 32 |
| docs | `content/reference/client-attributes.md` (table "What survives an update"), `examples/patterns/patterns_test.go`, the Large Table example | 10, 11, 21, 32 to 34 |
| docs | `content/reference/api.md`, `content/guides/standard-html-reactivity.md`, `content/recipes/formnovalidate.md` | 7 to 9, 15 |

## Assumptions to verify before building

- An open list of suggestions, an open select and an open date picker stay open in Chrome while other parts of the page change (decision 19).
- The core part of `ctx.ResetField` had a trial, and all tests of core passed. A queued update for a slow browser keeps the names. No trial had the client part.
- The audit had decisions 11 to 13 in one build, with 400 random pages without a browser. This test had only typed text: no deleted letter, no tick and no choice. The attack then changed the rule, and no build has the last form of it.
- The trials used the client from before M4a Phase B. That phase notes the ids of all rows at each update. If Render skips a row, its id must still be noted.
- `isEqualNode` sees an attribute that `lvt-el:setAttr` or `lvt-ignore-attrs` changed. Find out what the skip does then.
- No app of the owner needs a number from a form value. tinkerdown makes the column of a new SQLite table from the first value: with text, prices sort as 10, 100, 9.
- No trial has all parts together: the marks of decision 23, the skipping of rows, the repair of decision 29, decision 26 and the rule for the user. Measure one build with all of them before the row path goes.

## Phases

Each phase starts with its audit, and changes this plan before the code.

### Phase A: a number for each action, and form values as text

**Acceptance**

- [x] `/simplify` on the diff.
- [x] A Go test has a reply, a reply without a change, an error, an unknown action, a template error, a refusal of the rate limit, a link, the end of an upload, an Async result and `TriggerAction`. Each has the correct number. A push, a ping, `__full__`, the first tree and HTTP have none.
- [x] The client of M4a on the new core, and the new client on the core of M4a, pass their suites.
- [x] `TestFormValuesAsText`: `007`, `1.50`, `+4412`, a number with 20 digits and `true` arrive as typed. `GetInt` reads `" 10 "`, and `max=5` refuses it. `GetInt` and `Bind` read `1e3` as 1000. The value of a button and of a `data-*` attribute arrives as today.
- [x] `required` refuses three spaces, in `ValidateForm` and in `BindAndValidate`. The state then still has the three spaces.

**Learn**

- `TestTwoTabs` of the docs examples failed one time with the client of M4a on the new core. Its log is lost. After that it passed 55 repeats and one more full run. Phase H must keep the log if it fails again.
- The number of an action ends when the action returns. Before that change, a goroutine that called much later still had it.
- A page can send one message object again, for example from a throttled event. So each send takes a new number.
- An app can keep a session in its controller. The session held its connection, and with it the page of a closed browser. Now it has only the number of the connection.
- A `required` behind another rule is not found for a validator with an alias or a different tag name.

### Phase B: what the user owns

**Acceptance**

- [x] `/simplify` on the diff. One pass by the author, without other agents.
- [x] Each row of the table is a test in the client and in Chrome with a real server, for each type of field. Tests: `tests/user-edits.test.ts` and `tests/user-state.test.ts`, and `TestUserEditsTable`, `TestUserEditsOfABox` and `TestOpenState` in lvt.
- [x] A random test in Chrome counts the letters of the user. Its actions include one that refuses, one that does not store, one that changes a field that was not sent, one that cleans the text, the same text two times, a closed socket, and a server that lost its state. The user also deletes letters, sends less than 300 ms after a letter, and changes ticks and choices. It loses no letter, except where the table says so. At the end, each field whose last save was accepted is equal to the server, except if the value on the server did not change since the edit. The test fails with today's client. Test: `TestUserEditsRandom` in lvt. It ran with 700 random users and 35,000 changes. After the join with Phase E, it ran with 480 other ones, and found one lost choice in a select (seed 1082, repaired). The released client loses text with each of the first five.
- [x] The same random test in the client, with failed updates and `__full__` between the messages. It has its own log of the typed text and of the accepted saves, and does not read the record of the rule. Its list of permitted losses repeats the table, so a wrong sentence of the plan passes. It prints how many times each permitted loss occurred. Test: `tests/user-state.random.test.ts`, run with 2,500 random users.
- [x] The rule is a module without a page. The random test passes on it before the client uses it. The faults of the audit are named cases: a deleted letter while a save is open, `a`, `ab`, `a` with a refusal, the same text two times, a closed socket while a second save is open, a lost state and then a push. The test fails if one of the four rejected sentences of the audit is in the rule. Tests: `tests/user-edits.test.ts` and `tests/user-edits.random.test.ts`. No file lists the four sentences, so the trial used the lines of this plan that the audit changed. Both tests fail with each of these six:
  - an edit ends when the field is equal to the server
  - a refused save makes an accepted text unsent again
  - a value that waits comes only after a success of the last reply
  - a push replaces the text after any accepted save
  - a push replaces an edit that is not sent
  - an automatic save is a later action for each field
- [x] The user types in one field, and its automatic save brings a change of another person for a different field. The unsent text in this field stays. Test: `TestUserEditsWithKeys` in lvt.
- [x] A change of the tab in the browser, and a locked `<fieldset>`, do not write the value that was kept back. Tests: `TestUserEditsInAWindow` and `TestUserEditsWithKeys` in lvt.
- [x] A new connection: an accepted save and a lost save, each with the old value and with a third value. The old value comes also after a save for each key. Tests: `tests/user-edits.test.ts`, and row 1 of `TestUserEditsTable` in lvt.
- [x] In Chrome: an Enter key whose action has no text, an Async result that comes while text is not sent, a goroutine that pushes later, a refused tick with `lvt-on:click`, and two answers over HTTP in the wrong sequence. At the end, the full page is equal to the server, with the same exception. Tests: `TestUserEditsWithKeys`, `TestUserEditsOfABox` and `TestUserEditsWithLateAnswers` in lvt.
- [x] A select with `lvt-on:change` keeps the choice of the user if the app does not write `selected`. Test: `TestUserEditsOfABox` in lvt.
- [x] A field with a list of suggestions, a select and a date picker: the list stays open while another part of the page changes. In a Chrome with a window. Test: `TestUserEditsInAWindow` in lvt, with `LVT_CHROME_WINDOW`. It fails with the released client.
- [x] A partly typed date, time and number stay in Chrome when a push changes the field, `min` or a class. Test: `TestUserEditsWithKeys` in lvt.
- [x] The user deletes a letter while the save of the longer text is open. The letter does not come back. Test: `TestUserEditsWithKeys` in lvt.
- [x] A chat with `Change()`: Enter comes less than 300 ms after the last letter, and the reply is slow. The sent text does not come back. Test: `TestUserEditsWithKeys` in lvt.
- [x] A form with `data-key` changes to a different record. The text for the first record is not in the form. Test: `TestUserEditsWithKeys` in lvt.
- [x] A held reply and a closed socket, a connect that fails, and a reply to a different action: the form opens at the right moment and keeps its text. Tests: `TestUserEditsWithLateAnswers` in lvt, and `tests/action-end.test.ts`.
- [x] A field in a long text keeps its scroll position. After the server changes an attribute that `lvt-el:setAttr` set, the value of the server shows. Test: `TestUserEditsWithKeys` in lvt.
- [x] One changed row in 10,000 rows with radio buttons takes at most 5% more than with the client of M4a. The trial read all groups at each update, and took 263 ms and not 160 ms. Measured in Chrome with the client that has Phase E too, five rounds in turns, with 0, 1 and 100 choices of the user. In a list, the change takes 3.8 to 5.1 ms, and 171 to 173 ms with the client from before Phase D. In a list in an `{{if}}`, it takes 3.7 to 5.0 ms and 536 to 555 ms. The rule itself needs time only for fields that the user changed: 1.4 ms with 100 choices. With 2,000 of them in 3,000 rows, one changed row takes 19 ms. Phase E without the rule takes 3 ms, and the client from before Phase D 71 ms.
- [x] `TestResetField` in Go, and in Chrome with a real server. A button outside the form empties a field that is already empty on the server. It also closes a dialog that the user opened, and sets a checkbox, a radio group and a select back. Text that the user types after the click stays. A push with the command replaces an edit. An action that changes only this sends an update. Tests: `TestResetField` in core, and `TestUserEditsTable` and `TestOpenState` in lvt.
- [x] `TestResetField` in Go: a reply, an error, a later result, a push, an upload and HTTP have the names. The first tree, a link, `Remount`, tab sync, `Mount` and `OnConnect` have none. In the client: two fields with one name, an unknown name and an empty name. Tests: `TestResetField`, `TestResetFieldOverHTTP`, `TestResetFieldOfAnUpload` and `TestResetFieldInMountWarns` in core, and `tests/user-state.test.ts`.
- [x] Text composition in Chrome: a push changes nothing during the composition, and the composed text stays. Also a word in three steps with an answer in the middle. Test: `TestUserEditsWithKeys` in lvt.
- [x] The caret: 19 named cases and 20,000 random pairs. Test: `tests/map-caret.test.ts`.
- [x] After a submit, new text and a new tick stay when the reply arrives. A file input keeps the rules of M5a: an update that changes the input empties it, and a successful submit too. [M5f](m5.md#m5f-files-over-http) decides which file belongs to which record. The code for file inputs comes from M5a as one commit. Tests: `TestUserEditsTable` in lvt ("an edit after the submit stays"), `tests/user-state.test.ts`, and `tests/file-input.test.ts`, which did not change.
- [x] The tests that have the old rule change, and the commit message names them. The signature of `send` stays, so the tests of `event-delegation` do not change. The commits of the client name them. The full tests of the client and core passed, and so did the browser tests of lvt and of the docs. `tests/event-delegation.test.ts` did not change.

### Phase C: scan only the added elements

**Acceptance**

- [x] `/simplify` on the diff.
- [x] A handler with `onElement` still runs for each element at each update.
- [x] After a failed update, an element that the update added has its handlers.
- [x] An element that gets a new `lvt-*` attribute in an update has its handler.
- [x] A test counts the elements that a scan reads after one changed row of 1,000. It fails before the change.

**Learned**

- A sort adds no element, so this phase does not make it faster. The time is in the comparison and in Chrome, which moves elements slowly after a script held each form.
- Phase D must call `changes.patch()` before it starts, `changes.add()` for each new element, and `forgetChanges()` if it stops halfway (`state/changes.ts`).
- A script that added an element since the last look keeps the observer on during the next update. A sort of 10,000 rows then takes 0.1 s longer.
- With `Change()` on, the trial of Phase D sorted 10,000 rows in 6.9 s, and without it in 0.36 s. The cause is not known. Phase D must find it.

### Phase D: our own comparison, with the pairing

**Acceptance**

- [x] `/simplify` on the diff. One pass by the author, without review agents.
- [x] The 18 pairing cases in Chrome keep all elements, the text and the focus. This includes a banner, a text that appears, and one element before while one goes after. Test: `TestPatchKeepsElements` in lvt.
- [x] A branch that ends in a tag, in an attribute value, in `<noscript>`, `<svg>` or `<select>` gives the same page as `html/template`, first and after an update. Test: `TestPatchSpecialPlaces` in lvt.
- [ ] A random test with 300 seeds, page scripts, guards and a focused field in a row: no incorrect page after any step. Without scripts and guards, no element is lost if rows are one element. With them, fewer are lost than with the client of M4a. The trial lost 340 of 126,719 with scripts and 137 of 139,871 with guards.
- [x] Two lists with `data-key` and the same values: a list of links appears before a list of cards with inputs, and the text stays. This closes the known gap of M4a. Test: `does not give a list of links the cards of another list with the same keys`.
- [x] handcar's editor test in the client: `detail.to` has all rows, and no false conflict comes. Tests: `on a text editor and on each of its rows` in `guard.test.ts`. They use the rule of handcar's editor, and not its code.
- [ ] `TestLargeList` with 1,000 and 10,000 rows, in turns with the client of M4a: no operation is more than 5% slower. Not run against M4a after the repair of 2026-12-30. The acceptance of Phase E has the times against the released client.
- [x] A new row in a list with `data-key` does not get the text that the user typed in a removed row. Test: `gives a new row with data-key a new element, and not the one of a row that went`.
- [x] `git grep morphdom` in the client finds nothing in the source, `package.json`, `README.md` and `scripts/`.
- [x] The browser tests of lvt and docs pass, also with M5a (2026-12-26).

**Learned**

- A form gives its fields as its properties. When a script reads any property of a form, Chrome keeps a list of the fields and looks at it at each later change. This was the cause of the slow sort in Phase C. So code that can get a form uses `utils/read-node.ts`.
- When a list became empty, Chrome needed 11.6 s for 10,000 rows, in both clients. It now needs 0.15 s. The parser makes a `<tbody>` for rows in a `<table>`, and it stayed when the last row went. It now goes too.
- Rows that the parser drops, such as `<tr>` in a `<div>`, stopped each update of the page. `isEqualNode` does not compare the content of a `<template>`, so that content stayed old.
- Patch keeps an input when a new element comes in front of it. If the input has no name, its file could then go to a different record. So `utils/chosen-files.ts` empties it, as M5a did. An input with a name keeps its file. M5f decides the final rule.
- What the client notes about the page must be collected one time for each update, and not for each row. Otherwise the time grows with the square of the rows.
- Two cases are slower than before this phase: 1,000 lists in rows that each get a row, and 500 `{{if}}` side by side that all change. The known gaps have the numbers after Phase E.

### Phase E: Render skips equal rows, and the row path goes

**Audit first**

The trial was slower than the client before Phase D in the operations of this table. Each number says how many times longer an operation takes than with that client. "Now" is the client at the end of this phase, on the same computer, in turns.

| Operation | Trial | Now |
|---|---|---|
| 10,000 rows: one changes, one moves | 1.19, 1.36 | 0.29, 0.29 |
| 1,000 rows: one moves, one goes | 1.28, 1.12 | 0.60, 0.52 |
| 50 messages of raw HTML in a list | 1.63 | 0.89 |
| 1,000 lists in rows, all change | 1.90 | 1.18 |
| 10,000 rows, a guard refuses one, and an equal message comes | 5.7 (Phase D without the trial: 67) | 0.10 |

**Acceptance**

- [x] `/simplify` on the diff.
- [x] A `<select>` in which all options change their sequence keeps them, also if rows with the same keys change beside it. Tests: `a select keeps its options when they change places, and rows with the same keys beside it too` and the saved update `found-options-move-beside-rows-that-swap`.
- [x] Two rows with the same `data-key` in one parent, with a field in the second one: the field stays, and it is the same element. Test: `a field in the second of two rows with one key keeps its element`.
- [x] `stages.json` has the new meaning of `z8`, and no rule without code. Tests: `TestContract`, and `update-record.test.ts` in the client.
- [x] A row with a focused field and with a guard gets its new content when the reason ends. A row with an open popover gets it at once (decision 32). Tests: `a row that does not take its update`, `TestOpenPopoverInChrome`.
- [x] A new row in a list in an open popover shows at once. Test: `TestOpenPopoverInChrome`.
- [x] 360 pages with rows without an end tag are correct. Test: `rows without an end tag`.
- [x] A list with keys in `id` keeps its elements after two updates that change other rows. Test: `a list with its keys in id keeps its elements after two updates that change other rows`.
- [x] The random test of Phase D passes, and it compares the full page after each step. Tests: `random pages`, and 18,556 pages in Chrome with `moveBefore` and 19,066 without it. `TestFuzzUpdateParity` compared 375,260 updates, and passed 15 times in a row. With the rule of Phase B in the same client: 62,870 pages in Chrome, 375,077 updates, and 15 times in a row.
- [ ] `TestLargeList` with 1,000 and 10,000 rows, median of 10, in turns with the client before Phase D. No operation is more than 5% slower, also with a focused field in a row and after a drag. The sort with a focused field in a scrolled page was slower until 2026-12-30, because the update read the layout again after the change. The sort after a drag was slower because a moved row counted as a new element.
  - Now, script time in Chrome, released client and this client. The sort with a focused field: 31 ms and 21 ms with 1,000 rows, 390 ms and 174 ms with 10,000 rows. The sort after a drag: 16.5 ms and 17.1 ms with 1,000 rows, 154 ms and 111 ms with 10,000 rows. Medians of 15 with 1,000 rows, and of 5 and 7 with 10,000 rows.
  - Still slower: the sort of 1,000 rows after a drag. Measured again with the last build, in turns, with the released client two times as a control. In a page that ran the code before, it takes 17.7 ms and not 15.9 ms, median of 15. In a new tab it takes 33.7 ms and not 26.5 ms, median of 11. With the work of the browser, it is 110 ms and not 97 ms there. In a profile, 30% to 40% of the update is the move of the rows. A trial that moves them with `insertBefore` was not quicker. The rest is in many small functions. With 10,000 rows, the script takes 136 ms and not 169 ms, median of 5.
  - In the test, `TestLargeList` fails with the client from before the repair (1.5 s, the limit is 1 s). `TestScrollAfterMovedRows` checks that the page and a box with a scrollbar keep their position. `TestScrollWhenScriptsReadTheLayout` checks this for scripts that read the layout, for a form with a field `animate` and for `column-reverse`. Seven of its ten cases fail with the client before 2026-12-30.
  - Measured again with the rule of Phase B in the same client. All operations but one meet this. Most take 0.2 to 0.8 of the time. A sort of 10,000 rows takes 0.23 s and not 0.30 s. A change beside them takes 16 ms and not 89 ms, median of 31. After a drag, it takes 148 ms and not 223 ms.
  - The exception is a change of one row after a script moved another one. It takes 6.7 ms and not 4.8 ms with 1,000 rows. With 10,000 rows it takes 145 ms and not 108 ms, median of 21. The client before Phase D is quicker because it leaves the moved row at the wrong place.
  - The rule of Phase B adds 2 to 4 ms with 10,000 rows, if the user changed no field. This is from three operations that were measured again: a change beside the rows, a removal, and one row after a drag.
- [x] The first removal of a row in a new page with 10,000 rows takes no longer than with the client of M3b, in balanced runs. It takes 12 ms, M3b needs 55 ms, and the client before Phase D 54 ms.
- [x] After a drag, the next update that adds, removes or moves a row shows the rows in the sequence of the server. Before it, a change of a value leaves them as they are. A row that a page script added goes, and with `lvt-guard` it stays. A class that a script gave to a row stays until the server changes the row. Tests: `after a page script changed the rows`, `scripts-in-an-update.test.ts`.
- [x] A small page, such as the counter, is at most 5% slower than with the client before Phase D. It takes 0.78 of the time, median of 10, in turns.
- [x] The 19 breaks of the second attack: each repaired one has a test that fails without the repair. Tests: `script-changes.test.ts`, `replaced-update-dom.test.ts`, `focus.test.ts`, `guard.test.ts`, `user-edits.test.ts` and `user-state.test.ts` in the client, `TestReadFields`, `TestActionNumber` and `TestResetField` in core. A row that a script changed: `goes back when something else on the page changes`, and `stays, as a translated text does, while only other rows of its list come, go or change`.
- [x] The breaks of the third attack: each repaired one has a test that fails without the repair. The client has them in `user-edits.test.ts`, `user-state.test.ts`, `map-caret.test.ts`, `open-state.test.ts`, `rows-in-the-page.test.ts` and `script-changes.test.ts`. The tests in Chrome are `TestUserEditsWithKeys`, `TestOpenState` and `TestPageScripts` in lvt.
- [x] The 9 breaks of the fourth attack: each has a test that fails without the repair. The client has them in `user-edits.test.ts`, `focus.test.ts`, `open-state.test.ts`, `direct-text.test.ts` and `script-changes.test.ts`. The tests in Chrome are `TestUserEditsWithKeys`, `TestOpenState` and `TestPageScripts` in lvt.
- [x] An app that answers first and changes the page later: the focus, `autofocus` and a `<details>` work as with an answer that has the change. Tests: `if the change comes after the answer` in `focus.test.ts` and `open-state.test.ts`, and the cases with `post` in `TestPageScripts` and `TestOpenState`.
- [x] The findings of the sixth attack: each repaired one has a test that fails without the repair. The client has them in `script-changes.test.ts`, `focus.test.ts` and `open-state.test.ts`. The tests in Chrome are in `TestPageScripts` in lvt.
- [x] The findings of the seventh attack about the focus and a menu: each repaired one has a test that fails without the repair. The client has them in `focus.test.ts`, `open-state.test.ts` and `event-delegation.test.ts`. The tests in Chrome are in `TestPageScripts` in lvt.
- [x] What a custom element draws for its rows, in itself or beside itself, stays when something else changes, also if the first element of its class draws nothing. Tests: `from its rows, or beside itself, and only something else changes` in `script-changes.test.ts`, and the case with `x-foot` and `x-nav` in `TestPageScripts`.
- [x] The first save of a new row gives it an id, and the next save has this id. Tests: `each row has a form with the id of its record` in `rows-in-the-page.test.ts`, and the case with `row` in `TestPageScripts`.
- [x] Pages in which only a list changes, with two elements in a row, a row from an `{{if}}`, or a list in an attribute. Test: `if only a list changes` in `script-changes.test.ts`, also with random pages.
- [x] The work of an update with many custom elements grows only as much as their number. Before the repair, 4,000 elements with a list in each took 11 s. Test: `in many rows with a list in each, and the work grows only as much as the rows` in `script-changes.test.ts`.
- [x] A custom element that draws itself from its attributes keeps its text, children and attributes: beside a text, in an `{{if}}`, with a content in the template, in 80 new rows, and around a list. Tests: `a custom element that draws itself from its attributes` in `script-changes.test.ts`, and the cases with `x-price`, `x-host` and `x-bar` in `TestPageScripts`.
- [x] A change in a list of 1,000 rows without a key is not slower than with the released client, script time in Chrome, in turns, median of 7. One row: 11 ms and not 29 ms. A new row at the top: 5 ms and not 82 ms. A sort: 24 ms and not 74 ms. A blank line of 500 equal ones gets a text: 27 ms and not 35 ms.
- [x] A new text on a small page and the update after a drag are not slower than with the released client. Script time in Chrome, in turns, medians of 21, 9 and 3. The counter: 0.09 ms and not 0.18 ms. After a drag: 5.0 ms and not 6.7 ms with 1,000 rows, and 15 ms and not 40 ms with 10,000 rows. Tests that nothing of a script or a user is lost: `direct-text.test.ts`, with 6,000 random updates, and `after a script moved rows` in `rows-in-the-page.test.ts`.
- [x] The four files of the row path are gone, and no source file has their names. The check is `git grep` for the names, without the changelog.

**Learned**

- The first update after a script moved a row was slower than before, and only `TestLargeList` after a drag showed it. The client has no list of the rows before the first update, so it wrote and compared all of them. Now their keys say which element each one is.
- To write the value of a number field again is not harmless. The field shows `1.`, its value is `1`, and the write takes the dot away. Only the cases of the second attack found this, after the repairs of the third one.
- A script that runs in the middle of an update is hard to see. The client counts how often it changes the children of each element itself, and compares this with what the observer saw.
- A row must be read in the elements that are around it. A `<div>` in a row is content in a `<ul>`, but in a `<p>` it ends the paragraph.
- The browser makes a new choice in a `<select>` each time that an option comes or goes. So the client chooses one time, when a new `<select>` has all its options.
- Chrome needs about 500 MB for 10,000 rows, with each client. The peaks of twelve runs are 487 to 566 MB with this client, and those of four runs 476 to 505 MB with the released one. Measured again in turns on 2026-12-30, three runs each: 488 to 512 MB, and 475 to 535 MB with the released client. With a limit of 512 MB, the test fails in most runs with all of them, so the tests of lvt and of `e2e/inspect` give Chrome 1 GB. Before that, `TestLargeList` waited until its limit on some computers, because the kernel had killed the tab. It now also collects the garbage before each page. The elements of rows that went leave the memory.
- Chrome makes an object for each attribute that an XPath query reads, and keeps it as long as the element. The client used such a query to find `lvt-el:` attributes. A page with 10,000 forms then had 110,000 nodes and not 60,000. Now the client asks each element for the names of its attributes. For 40,000 elements this takes 60 ms, and 139 ms in the way of the released client. The memory test with a table did not show the fault. Test: `TestNodesOfALargePage` in core.
- A field in a row that Render leaves out still gets the value that waited for it. The value is in the record of the field, so Render and Patch need no list of such rows. Test: `a field in a row that Render leaves out`.
- Two options with one value have different marks. The first client of the join compared only the values, and showed the wrong option. Only `TestFuzzUpdateParity` found it.
- An observer of the browser makes each move of an element slower, also if nobody reads its notes. The one for `open` now stops during an update. The script of a sort of 10,000 rows then takes 102 ms and not 113 ms, as long as in Phase E without the rule.
- A `<select>` without a mark shows its first option. The client took it for the choice of the browser, also when the user had chosen it. After the server lost its state, a push then replaced the choice. Only the random test in Chrome found it. Test: `a select keeps the first option that the user chose, also after each mark went`. A reset of the form still ends the choice. The page looks the same before and after such a reset, so the client listens for the event.
- Whether rows may be left out decides if the page is right. After each change of this rule, the parity test must run again with many cases. It found faults that no other test found.

### Phase F: the tool

**Acceptance**

- [x] `/simplify` on the diff. One pass by the author, without review agents.
- [x] A test flag breaks Render, and only the check of Render and the checks after it fail. The same for Patch. `TestRenderFaultInTheBrowser` builds a client with a fault in `fullHTML`. `TestFaultInTheBrowser` changes what the browser writes.
- [x] The value, the rules and the check of Render, and the rules `h` and the check of Patch, are green. `TestRoadmapTable` passes.
- [x] The view of a list with skipped rows shows all rows. The test of the client is `the HTML from Render with all rows`.
- [x] With 10,000 rows, a record stays under the limit of one answer. `TestLargeRecord` sends 1 MB.

The record has the HTML of the whole tree, and not the HTML that Patch read. So a fault only in the writer of left out rows shows as a fault of Patch.

### Phase G: four stages

**Acceptance**

- [x] `/simplify` on the diff. One pass by the author, without review agents.
- [ ] `updateDOM` calls Merge, Render and Patch, and has no other work on the page. Its commit only moves code, and the suites pass with no changed test. The three calls are there, one after the other, and the tests did not change. Two other works on the page stay: the short way for a message that changes only texts, and the work after an update for redacted fields and uploads.
- [x] `stages.json` names the file and the function of each rule. The test `the code of each rule of the client is there` passes.

### Phase H: end

**Acceptance**

- [ ] All suites of core, client, lvt and docs pass, with the browser tests.
- [x] The benchmarks of core against M4a, in turns. Run on 2026-12-29: 102 benchmarks of the root package, five rounds, without those that need Redis. The geometric mean is 0.99 of M4a, and the slowest one is 1.09.
- [ ] The docs table "What survives an update" is the table of this plan in other words, and a test in Chrome has each row.
- [ ] Large Table in the docs shows 10,000 rows, and its browser test passes.
- [ ] A new reader of the docs finds how to keep or replace the text of the user.

## Constraints

- `updateDOM(element, tree, meta)` keeps its arguments, because tinkerdown calls it without `meta`. Its updates then count as pushes.
- Core goes out before the client. The new client on an old core can lose text to a late Async result.
- Client and core change in one step in Phases B, D, E and F, because a test of the client compares its rule names with `stages.json`.
- Nothing is pushed or released.

## Known gaps

- The server brings back a value that it already has only after a form succeeded, or with `ctx.ResetField`. An example: `Change()` saves `a `, and the server keeps `a`. The field then shows `a ` until a different person changes the value, or until the app uses the command.
- With an older core, the field in this example also does not show the change of a different person, before a submit or the command.
- The connection fails before the answer to an automatic save, and a different person changes the field. The page then still shows the text of the user, and does not send it. The released client shows the text of the other person.
- A refused tick or choice stays if the element has `lvt-on:change` and not `lvt-on:click`. The docs say it.
- The client counts a move as a drag only if the moved element holds the target of the press. In these cases a refused action leaves the order of the script:
  - A button "Move down" moves the row below up, and not its own row.
  - A button outside the list moves the selected row.
  - The focus is on the list, and arrow keys move rows.
  - A drop opens a dialog, and the click on OK sends the action.
- The user holds a row without a `data-key` over another list, and an update adds a row there. The client takes the held row away and draws it again in its old list.
- In a list without a key, the app stores a different text for a new row, and the row does not come with the answer to its save. Or two such rows come at once. If a new empty row comes too, the next save has no id. Upper case and spaces at the ends do not count as different. The released client finds the row by its place. The client cannot repair this. If a row of a different person comes there, it gets the same messages. The released client then puts the text into that row, and the next save writes over it. **Owner, decided: keep the second record.**
- A new custom element with `autofocus` can have an error in `focus()`, because it did not draw its field yet. The client tries one more time, one task after the element drew (`updateComplete`, as in `sl-input`). It does not try if the page scrolled or the user did something since. An element that draws later than that does not get the focus. A new element with `autofocus` also does not take the focus from an element that a script focused, except from what sends.
- If each row is two elements, such as `<dt>` and `<dd>`, elements without a key can still be made again. The trial lost 477 of 74,322, and today's client loses 5,260.
- A page script that sets a value without an `input` event is not visible to the rule. For a hidden field, each update writes the value of the server again, as with the released client. Such a widget needs `lvt-ignore`, or it sends an `input` event.
- After Back, Chrome can put a text in a field that is in no form, after the client looked for edits. The next push that changes this field replaces the text, as with the released client.
- The user clicks on Send, and the change comes later. Letters that the user types before the change do not go to the text field, as with the released client.
- The user presses a button in an open popover, and at this moment an update gives its form a new `data-key`. The click is lost, and the released client sends it. The docs say that a key must not come from the number of rows.
- While the client locks the `<fieldset>` of a form, the letters of the user go away, as with the released client. The focus comes back after it. A form without a `<fieldset>` takes them.
- In a chat, the user sends `one` and types `two` before the answer. The next message is then `onetwo`. The released client loses `two`.
- In a browser without `moveBefore`, an update that puts an element around a field ends a composition. The first letter can then come two times, as with the released client.
- If a `blur` handler takes a list out of the page during an update, the list can be wrong until the next update.
- A custom element in a row that does not change does not run at an update. An element that draws the time from its attribute then shows the old time until its row changes. The released client runs all elements of the page at each update that changes more than rows.
- A class of custom elements draws nothing in its first tree, for example because its attribute is empty. Later, an element writes only its own attributes or texts from the number of its rows, for example `aria-label="3 items"`. If the rows stay, the next update writes this for no rows. `lvt-ignore-attrs` helps for attributes.
- A custom element reads the rows of a list beside it, outside the rows, for example to count them. Such an element can show the wrong number after an update. If only rows change, it does not run again. If it runs for its own new attribute, the client can leave out the rows that it reads. A trial drew these rows before the element ran. One changed row beside such an element then took 14 ms and not 3 ms with 1,000 rows. The released client shows the first row of an empty list right. It is also right if only the attribute changes. A second trial drew the rows only while the code of an element runs (2026-12-29). The same update took 10.5 ms, so the trial is not taken. `lvt-ignore-attrs` helps if the element writes only attributes.
- A custom element draws itself from its text, for example `*bold*`, and its class drew nothing before. If the update before wrote only its text, the client writes the next one directly. The page then shows `*bold*` until something else changes. The released client draws it. To close this, a small update of a text in a custom element takes 0.37 ms and not 0.10 ms. It takes 0.20 ms with the released client.
- A custom element that replaces itself, in a list without a key, or that hides itself, can be wrong after an update. This was so in 2 of 4,600 random pages in Chrome, where the released client was right. In about 135 of them only the released client was wrong.
- A script that changes an attribute on the page during an update is not noted. The change stays until the server changes this element, or until a script changes it again.
- Raw HTML with several formatting elements or a `<select>` that are not closed can give an element a different parent than a new page has. In a random test of broken HTML, 2 of 64,000 updates did this. The text was right.
- Raw HTML with a `<table>` that is not closed can have its spaces at a different place. In a random test, 3 of 3,000 such pages were wrong only with the new code.
- With 2,000 texts and choices of the user that are not sent, each update takes longer, because the client looks at each of these fields. One changed row in 3,000 rows then takes 19 ms, and 3 ms in Phase E without the rule. The client from before Phase D needs 71 ms.
- Four operations take longer than before Phase D. The first is the change of one row after a script moved another one (acceptance of Phase E). If each of 1,000 lists in rows gets a row in one update, the script takes 116 ms and not 98 ms. If 500 `{{if}}` side by side all change, it takes 13 ms and not 10 ms. If a script adds two elements between 950 others that have no key, the next update takes 29 ms and not 27 ms. The client marks each place, so that the elements beside it stay. Nobody sees this difference in time.
- A sort of 1,000 rows takes 80 ms and not 74 ms with the work of the browser. The script takes the same time, 21 ms.
- A sort of 10,000 rows with a field in each row needs more memory than with the released client. The page has 396 MB at its highest point and not 356 MB, and in a different Chrome 394 and 384 MB. After six such pages in one tab, the browser has about 695 MB and not 645 MB. After a garbage collection the page itself keeps only 2 to 3 MB more. The client plans all changes before it writes the first one, and Chrome does not give this memory back at once. With a form in each row, one page needs 302 MB and not 343 MB. After six such pages in one tab, the browser has about 540 MB and not 335 MB, until Chrome collects the garbage. It does not grow more after the second page.
- Three more operations take longer than with the released client, script time in Chrome, in turns. Each occurs one time after the page loads:
  - The first tree of a page. In a test on a rented computer, it takes 5.2 ms and not 2.8 ms for the counter, and 14 ms and not 12 ms for 1,000 rows. The browser reads more code of the client for the first time then.
  - An update after a script moved a row in the same moment in which the first tree came. It takes 8.3 ms and not 6.9 ms with 1,000 rows. After a real drag, it takes 5.0 ms and not 6.7 ms.
  - The first drag in a page. The next update takes 9.1 ms and not 7.0 ms on a rented computer, because the browser reads code for the first time. No single function takes the time. Later drags are not slower.
  - The first tree with custom elements that draw themselves takes 6 ms and not 5 ms with 1,000 of them.
  - The repairs after the second attack add at most 5%, or less than 0.5 ms, to an operation. Most operations take the same time as before them.
- An update that changes all of many custom elements that draw themselves can take longer than with the released client. Each element draws in the new HTML and in the page. Times are script time in Chrome, released client and now, medians of 3 to 5:
  - 1,000 elements, each with a list with keys: 118 ms and 151 ms if the class writes an attribute. If it draws inside, 136 ms and 170 ms. With 4,000 it was quicker on 2026-12-29: 676 ms and 552 ms, 765 ms and 636 ms. The client parses the rows of all elements together, after the tenth
  - 1,000 elements with 3 nested, without a key: 165 ms and 222 ms. Before 2026-12-30 it was 352 ms, because the client compared the inner elements again after each outer one. If one element is around such a list, 157 ms and 236 ms. 1,000 `sl-badge` without a key: 56 ms and 75 ms
  - In 11 kinds of updates, the code of the elements ran never more often than with the released client. Mostly it ran much less
  - A lower bound for 1,000 elements is one parse and two draws, about 40 ms. The rest is work of the client for each element: it compares, and it watches what each element changes. To draw only one time, the client needs another design
  - If only one of the elements changes, the client is much faster than the released one
  - The client looks for custom elements in the new HTML of each update. On a page without any, a list of 1,000 rows without a key pays about 0.3 ms for this. The script then takes 10 ms, and 28 ms with the released client.
  - An element that writes one child takes 22 ms and not 21 ms. With 4,000 of them it takes 92 ms and not 133 ms.
  - A change of one text or one row of these pages takes less than 3 ms. The released client needs 2 ms to 78 ms.
- A page that enforces Trusted Types without a policy cannot update, as with the released client.
- `contenteditable` is not in the rule. In a row, the typed text stays while the user is in the element and the row does not change. Everywhere else, an update removes it, as today. A small addition repairs this. But if a page script saves the text itself, the client does not know it, and no push shows any more. M5e decides this case.
- The user has unsent text and clicks a button that has nothing to do with it. If the answer also has a change of another person for this field, the change replaces the text. The client cannot know which part comes from the action.
- One form shows a different record after a link or a push. The unsent text then stays in the form, and the next save writes it to the wrong record. With `data-key` on the form it goes. The docs say it. Each form that `lvt` generates has the key, and `WithInspect` warns about a form or a row without one (`internal/parse/records.go`).
- In a row with `data-key`, a field whose `name` changes is a new field, and an unsent text goes. An example is `items[2].name`, when a row comes before it. The released client does the same. A name with the id of the row has no such fault.
- After a new connection, the client cannot know if the server lost the text or if a different device emptied the field. The text stays.
- If the browser needs the full page for the answer to a button that loads a text, an unsent text stays, and the loaded text shows after a second click.
- If the template returns an error, the names of `ctx.ResetField` are lost. An app that calls `updateDOM` itself has no such command.
- An answer over HTTP from before a new connection, which is not late, can put an older value over a newer one. The released client does the same.
- While one request over HTTP hangs and a socket is open, the client keeps each answer of a form with a file in memory. The list ends with the request.
- An error that the page shows without its text, for example only with a class, does not come back after a late answer over HTTP. The app still gets it in `lvt:error`.
- An automatic save is open, the user composes a word, and `ctx.ResetField` arrives from a push. If the user empties the field then, the answer to the save brings the old letters back. A random test found this one time in about 150,000 runs.
- In a list without a key, the client keeps the rows that the user sees in their place when rows come or go above. With the released client, the content moves. After a mix of all rows of a list with a key, the page keeps its scroll position. The released client jumps.
- The user composes a word, and a push with `ctx.ResetField` arrives. At the end of the composition, the full word goes, also the letters from after the push.
- After the client writes in a field, undo does not bring the text back.
- The user changes a field and changes it back before `Change()` starts, so within 0.3 seconds. This is no edit, so a value from a different person shows at once. The released client keeps the field while the user is in it. Its `Change()` then writes the older value over the newer one.
- The user types in a field, `Change()` saves it, and nothing else comes. If a button then sets the field back to the value from before the first letter, the text of the user stays, as with the released client. An example is an amount of 1: the user types 2 and clicks on "-". The client cannot know it from an app that kept the text only in its state. The app needs `ctx.ResetField`, or a `data-key` on a form that shows a different record.
- The user changes a field after the new socket opens and before its first tree. No save starts then, and the change goes out with the next input or submit.

## Contract

The message of an action: `{"action":"save","data":{…},"n":7}`. The updates that it causes have `"answers":7` beside `"tree"`. An update after `ctx.ResetField("note")` also has `"reset":["note"]`, after `answers` and before `number`. The first tree, a refusal and the answer to `__full__` never have it. The format number stays 4, because an older client ignores the names.

The page keeps the value of the server in the attribute: `value`, `checked`, `selected`, or the text of a `<textarea>`. Each update writes the attributes at once, also in the field with the focus. There are two exceptions. For a date or a time that the user is in, and a number that is typed only in part, the client keeps `value`, `min`, `max` and `step` back in the record. For a text field with the focus, it keeps `disabled` and `readonly` back. "Changed" compares with the attribute, or with the value in the record if there is one. It does not compare with the tree. The table decides only what the field shows. If a new attribute changes the choice of the user, the client puts the choice back.

The record of an edit has the value of the server from before the first edit, the text of the last save that the server accepted, and the value that the client kept back. It also has the value that the server had after the last save that the user asked for, and whether the page went on from this value while the user was not in the field. If the field is equal to the value of the server, and no save of it was open when the update arrived, the edit protects nothing. The record stays for a new connection. It goes when the client writes a value that is different from the text of the user (decision 13 has one exception).

"Accepted" means that a click or a submit with this text ended without an error and the app read the field, or that decision 12 has a proof for an automatic save.

Three values say who has the last word: the value of the server from before the edit, the text of the user, and the value that the server sends now.

- The server sends the text of the user: it has the text.
- The server sends the value from before the edit: nobody wrote something new, so the text of the user stays. This is so after automatic saves, up to the next save that the user asks for, and until the page had a different value while the user was not in the field.
- The server sends a third value: somebody else or the app made it. The table says when the user sees it.

The app of `Change()` can store the text, keep it only in the state, or leave it out. The rule is the same for all three. This table says what a text field or a select shows. "Before" is the value from before the edit, and "third" is a value that nobody had yet.

| The user | The server sends | Released client | This client |
|---|---|---|---|
| typed, an automatic save has an answer, and the user is in the field | before, or third | the text | the text |
| the same, then the user left the field | before | the text | the text |
| the same, then an update came, and then the user clicked somewhere | before, for example an undo | the new value | the new value |
| the same, then the user left the field | third | the third value | the third value. If the app left the text out: the text, until the app read it or a save stores it |
| typed, and was in a different text field when an answer with this text came | before, or third | the new value | the new value |
| typed, and sent nothing | before, or third | the text in the field, the new value outside | the text (question 1) |
| pressed Save, and the app read the field | before, or third | the text in the field, the new value outside | the new value |
| pressed a second button of the form, and the app did not read the field | before, or third | the text in the field | as before the button |
| pressed Save, and got an error | before, or third | the text in the field, the new value outside | the text |
| clicked on a button for something else | before | the text | the text, but the value for a checkbox or a radio button |
| clicked on a button for something else | third | the new value | the new value |
| the action called `ctx.ResetField` | each value | no such call | the new value |
| gets a new connection, in the field | before, or third | the text | the text. After a Save, the third value |
| gets a new connection, not in the field | before | the new value | the text (question 3) |
| gets a new connection, not in the field | third | the new value | the new value, if the server had the text or the app read it |

Over HTTP, all lines are the same. A checkbox and a radio group have no protection of the field with the focus, as in the released client.

If the update names the field in `reset`, decision 15 decides, before the table. Otherwise the first row that fits decides:

| | When | The client |
|---|---|---|
| 1 | The first tree of a new connection. The answer to an HTTP action is none, also if its tree is full | keeps the edit if the value is the one from before the first edit, or if the server never accepted this text and never sent it back. Otherwise it writes the value |
| 2 | The reply to `lvt-on:click` of this checkbox or radio button, with no later edit, if the action is not lost. The `input` and `change` of the same click are no later edit | shows the value of the server, also if it did not change. If the template never writes `checked` or `selected` for it, it keeps the choice, except after a refusal |
| 3 | The reply ended a save of the field, the server accepted the text of the field, no save of the field is open, the update has no newer value, and the client kept a value back | writes the value that it kept back |
| 4 | The value did not change | writes nothing |
| 5 | Changed, and there is no edit | writes it |
| 5a | Changed to the value from before the edit, after an automatic save whose text the server had. The page had no other value while the user was not in the field | keeps the edit. The next different value shows |
| 6 | Changed by the answer to the action that sent the edit, or to an action that started after the edit. The answer to a button for something else does not count in the case of row 5a | writes it. If the action is an automatic save and the field has the focus, it keeps the value back. An automatic save is not a later action for a different field. The answer to a refused automatic save counts in row 7, because over HTTP it can bring an older text of the user. So does the answer to a refused Save, if it brings such a text |
| 7 | Changed, and the edit is not sent, or its save is open, refused or lost. An automatic save that the app read is no such case when the user is not in the field. The edit is also not sent if the app refused an automatic save and the user then went back to the text of the server | keeps the edit, and keeps the value back |
| 8 | Changed, and the server accepted the text of the field in a save that the user asked for. Or the app read it in an automatic save, and the user is not in the field | writes it |

These events ask the rule. No other code writes in a field:

| Event | What applies |
|---|---|
| An update | all rows |
| The end of a save | row 3 |
| The first tree of a new connection | row 1 |
| The user leaves the field | writes the value that the client kept back, if the user typed nothing after it came. This is only for a value that an automatic save brought, and for a value that was typed in part |
| The end of a composition | all rows again, for the values that waited |
| A name in `reset` | decision 15 |

The user leaves a field only if a different element has the focus or no element has it. A change of the window or of the tab, and a form that locks its `<fieldset>`, also send `blur`, but the user did not leave the field.

For the open state of `<details>`, dialogs and popovers: a change by the server wins, and no change writes nothing. A `<details>` also closes at the next change after a choice inside it (decision 11).

## Risks to act on

- **High: text of the user goes away in a case that the table does not have.** Act: the random test of Phase B runs with each later phase, and it counts letters and not only errors.
- **High: a skipped element stays old.** Act: the check of Patch compares the full page with the full HTML in each random step, not only at the end.
- **Medium: our own comparison replaces a library that many projects use.** Act: the random tests with page scripts run in Phase D, and the browser tests of lvt and docs run at the end of Phase D and not only in Phase H.
