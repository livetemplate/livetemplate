# Plan: M5e, the click in the client

After M5e, one act of the user sends one action or none, and typed text goes out before the click that comes after it. tinkerdown uses the same code and deletes its copy. The owner's short page is [m5e.md](../m5e.md).

The words of [m5.md](../m5.md) apply here. These words are new:

- An act is one thing that the user does, for example a click or a key. The events that the browser makes from it belong to the same act.
- A held save is the save of a field that waits for a pause in the typing.
- A root is the element of the page that one client updates.
- An automatic save is one that an `input` event or `Change()` starts, as in M4b.

Marks: (ran) is a test on the newest local branches or in Chrome. (ran before) is a test of the first trial, on an older client. (read) is only read in the code. (open) depends on something that is not built or not tested.

## State

Done on 2026-12-26: the audit of the client with 61 small tests. Then a second agent tried to refute this plan with 15 tests, with Chrome and with core. Its results changed the decisions 4 to 14, 17, 21 and 22, and the contract. The owner answered the eight questions on 2026-12-26, each as recommended. The plan has the approved changes of 2026-12-28. Done on 2026-12-29: the client uses `events/`, and the old listeners, the auto-wirer and `rate-limit.ts` are gone. Phase B is done, without the button without JavaScript. Done on 2026-12-30: the merge with all of M5, `embedded: true`, the package that connects nothing, and the parts of Phase D in core and client. Done on 2026-12-31: Phase D, with lvt and the docs. Next: Phase E, and the open criteria of Phase C. M5d must be there for some of them.

| Phase | What | Repos | Tool lines | Waits for | Status |
|---|---|---|---|---|---|
| A | The five stages as new files that no page uses | client | 0 | Nothing | Built. Three criteria are open |
| B | Values in core | core | 0 | `bind_coerce.go`: nothing. `formvalidation.go`: the merge of the M5b branches. The button without JavaScript: M5b Phase E | Built, without this button |
| C | The client uses the five stages, and the old code goes | client | 0 | A, M4b Phase G. Not M5c and M5d: their Phases C come after it, on its code | Built. The parts that need M5d are open |
| D | Attributes, kits and docs | client, core, lvt, docs | 0 | C | Built |
| E | tinkerdown deletes its copy | tinkerdown, client | 0 | C | ☐ |
| F | The tool, all suites | all | 2 | B to E, M5d Phases E and F | ☐ |

Phase C comes before the new connection of M5d, because it was ready first. The two share files. So these parts run one after the other:

- `state/change-auto-wirer.ts`: Phase C deletes it. Decision 16 of M5d comes after it, in `events/line.ts`.
- `dom/redact.ts`: M5d Phase F and Phase C both change it. M5d Phase F comes after Phase C.
- `livetemplate-client.ts`: only one phase at a time changes it.
- The code for a submit: M5f Phase E comes after Phase C. In the other sequence, it is written two times.

The tests and their outputs are in `m5e-trial` and `m5e-review` in the owner's cache folder. Use them as a source, not as commits.

## Cases

Each row is a test in Phase A. "Today" is the newest client branch, and all rows ran, except where the row says (read).

| The user or the app | Today | After M5e | Decision |
|---|---|---|---|
| Clicks Delete in a form, in a row with `lvt-on:click` | `open` and `delete` | `delete` | 4 |
| Clicks a submit button with `lvt-on:click="preview"` | `preview`, then `save` | `preview` | 4 |
| Presses Enter in a form whose first button is this Preview button, with a Save button after it | `preview`, then `save` | `save` | 4 |
| Presses Enter in a form whose only submit button has `lvt-on:click="add"`, and nothing names an action | `add`, then `submit` | `add` | 4 |
| Clicks a label with a checkbox, in a row or with its own `lvt-on:click` | The action runs two times | One time | 4 |
| Ticks a checkbox with `lvt-on:change` or `Change()`, in a row with `lvt-on:click` | `open` and `toggle` | `open` and `toggle`, as today | 4, 14 |
| Presses Enter in a field with `lvt-key="Enter"`, in a form | The action without the text, then the submit | One action, with the text | 4 |
| Presses a key that an element and the window name in `lvt-key` | Two actions | The one of the element | 4 |
| Presses Escape in a field that listens to all keys, and the window names Escape | Both | Both | 4 |
| Types in a field with `lvt-on:input`, and the controller has `Change()` | Two actions for each text | One | 14 |
| Presses Enter while he composes a character | The action goes | Nothing | 6 |
| Holds Mod+Enter on a form, or Enter in a plain form | Three and four submits | One | 6 |
| Clicks a second time on Pay, or on a different submit button, outside the locked `<fieldset>` | A submit without fields | Nothing | 7 |
| Clicks Cancel while Save waits with `lvt-form:disable-with` | Both go | Both go | 7 |
| Clicks two times on a button outside a form, with `lvt-form:disable-with` | Two actions, and the text of the button stays | One | 7 |
| Answers No to `data-confirm`, before the connection or with `lvt-form:no-intercept` | The form stays | The form stays | 5 |
| Clicks a throttled button with `data-confirm` | The client asks, and then drops the click | No question for a dropped click | 5 |
| Sends a form to `/search` with GET, or to a different server | The client stops it and sends `submit` | The browser sends it | 9 |
| The same form with a field that has `data-lvt-redact` | Only the sign that there is a value | The same | 9 |
| Sends a form with a private field before the connection | The browser sends the private value | The form waits | 9 |
| Types with `lvt-mod:debounce`, then opens the next record with a click | The save goes last, with the text of the next record | The save goes first, with the typed text | 10, 11 |
| Types with `lvt-mod:debounce`, then submits the form | The submit, then a save with an empty or old text | Only the submit | 11 |
| Types in two fields under one element with `lvt-on:input` and a debounce | Only one save (read) | Two saves | 10 |
| An update removes a private field with a held save | The private value goes out | The sign that there is a value | 10 |
| `disconnect` with a held save | It goes out | It does not go out | 10 |
| Drags a throttled slider to 90 | The server keeps 10 | 90 | 12 |
| Scrolls or clicks five times, with `lvt-mod:debounce` | One action | One. A click has the `data-*` and the value of its element from the last click. All other values are from now | 10, 12 |
| Clears a search field with a debounce (event `search`) | Goes at once | Goes at once | 12 |
| Chooses in a select with `lvt-on:change`, and the server corrects it | The value of the server shows | The same | 13 |
| `data-n="Infinity"`, `data-ok="true"`, `data-zip="90210"` on a button | `null`, a bool, a number | Three texts | 15 |
| Chooses two entries in a select with `multiple` and `lvt-on:change` | One of them | Both | 15 |
| Ticks and unticks a checkbox with `lvt-on:change` | `on` for both | Its value, with and without the tick | 15 |
| `lvt-on:change` on an element around a select | No value | The name and the value of the select | 15 |
| Submits a form with `lvt-on:submit` | The button is missing, and `no-intercept` has no effect | The rules of each other submit | 8 |
| `lvt-on:dblclick`, `paste`, `pointerdown`, `focus`, `blur`, `mouseenter`, `mouseleave` | Nothing, and no error | The action | 3 |
| Clicks in an app inside a different app | Two actions | One | 1 |
| An action ends inside `send` | The form opens again | The form is not locked | 18 |

## Decisions

**One function (Phases A and C)**

1. One function, `attachEvents`, has five stages: find, decide, collect, send, mark. It gets a root and a `send`, and knows no connection. The npm package exports it.
   - alternative: a full client for each block of tinkerdown | because: links, Back and the code for HTTP then run for each block
   - One list has all roots of the page, and the nearest root takes the event
2. The listener for a click and a submit stays on the document, behind those of the page (`listenLast`, decision 2 of [M5a](m5a.md)). Other events keep their place in the bubble phase.
   - alternative: listeners on the root, as in the first trial | because: a page script that adds its listener later can then not cancel the click
   - An event that does not bubble, for example `focus`, asks only its target. The client ignores `input`, `change`, `click` and `submit` that do not bubble.
     - alternative: the client handles such an event too | because: a script sends them to tell only the page. The client then sent an action two times
3. The 13 most used events have a listener from the start. Other events come from the page: the client listens to each event name that it finds in `lvt-on:`. The scan of added elements exists (M4b, Phase C). `delegatedEvents` of a custom attribute has no effect any more.
   - alternative: keep the list | because: `dblclick` then does nothing, without an error (ran)
   - alternative: the client finds all event names in the page | because: a script can add an element and send its event at once

**One act, one action (Phases A and C)**

4. The element nearest to the target wins, and its action is the only one of the act, except `Change()` of a named field (decision 14). An act has all events that the browser makes from it. Examples are the click on a label and on its field, and a click with its `change` or its submit. Enter with its click and its submit is one act too, also on a link.
   - alternative: Enter and the click of a link are two acts | because: Chrome sends the click of a link earlier than a button's. The row around it then acted too
   - A submit button belongs to its form, so the row around it gets nothing
     - alternative: both, as today and in LiveView (read) | because: a click on Delete also opens the row
   - A submit button with its own `lvt-on:click` sends this action, and the form stays. If the submit has the same action, only the submit goes, because it has the fields
   - Enter in a field clicks the first submit button (ran). This click does not count as `lvt-on:click` if the form or the button names an action, or if the form has another submit button that is enabled and has no `lvt-on:click`. The other button can be outside the form, with `form=`. So Enter still saves if the first button is Preview. The client knows this click: it comes from the browser during an Enter, has `detail` 0, and the focus is not on the button (ran in Chrome)
     - If none of this is so, Enter runs the `lvt-on:click` of this button, as the released client does. Decided by the lead on 2026-12-30
       - alternative: the submit goes as `submit` | because: a form such as `<form><input><button lvt-on:click="add">` then showed "This action does not exist"
       - The cost: an app that also has a method `Submit` gets only the action of the button. The released client sent both
   - A select that sends its `change` takes the click from the row. Chrome sends the click of the row first (ran), so the client must look ahead
     - alternative: the row waits for the `change` of a checkbox, a radio button and a select | because: a select's `change` can come much later. A checkbox's `change` comes in the same moment
     - alternative: also a text field, a link or a popover button | because: a click on them is no change. The row reacts today, and an app can need this
   - A click on a label sends its action at once. The click on its field runs only what did not run yet
     - alternative: the click on the label waits for the click on its field | because: a page can stop the second click. Then the action was lost
   - An Enter that a field names in `lvt-key` sends the name and the value of the field, and the form does not go. If the form has the same action, only the submit goes
     - because: today this action has no text (ran). Other keys stay without it, because a text in a message counts as sent (M4b, decision 11), and an arrow key saves nothing
   - A link with `lvt-on:click` sends its action and opens the page, as today (M5a, decision 4)
   - An element takes a key from the window only if its `lvt-key` names this key. An element without `lvt-key` only listens. Its action comes beside the other one only for a listener on the window. In the page, an element around it gets nothing. All elements that listen to the window get the event
     - alternative: each element with an action takes the key, as in LiveView, which asks only the target itself (read) | because: Escape then closes nothing while the cursor is in the autocomplete of lvt
     - alternative: such an action also comes beside the other one | because: a text field with a key listener sends a message at each new line
5. The rules of `decide` have a fixed order, in the [contract](#contract). `data-confirm` asks after each rule that drops the act, and before each rule that gives it to the browser.
   - because: otherwise the client asks for a click that it drops, or a form goes out after the user said No. M5a repaired the second fault
   - Only the question of the button stops the action of the button. The form asks before the browser gets it.
     - alternative: the question of the form also stops a button with its own action | because: this is how it works today
6. While the user composes a character, for example in Japanese, no key sends an action. A held Enter, and a held key on a form, act one time. Other keys still repeat, because arrow keys need this.
   - The submit event does not say that the key is held, so the client notes it at `keydown` (ran in Chrome)
   - Safari possibly ends the composition before the key event, so `keyCode` 229 also counts as composing (open)
7. While a submit waits and its `<fieldset>` is locked, the client drops another submit of this form. It does so only if fields are missing in it, the user typed nothing since, and the values are the same. Its fields would be missing. With only `lvt-form:disable-with`, the client drops a second submit of the same button, and Cancel works.
   - alternative: each click on an element that waits does nothing, as in LiveView (read) | because: fast clicks on "+1" must all count (M5d, Phase E)
   - alternative: the client stops a second submit in each form with a field, and a form with only buttons stays free | because: a second chat message is then refused. The first one has no answer yet. **Owner, question 3.**
   - alternative: the client drops each other submit of this form, also from a button outside the `<fieldset>` | because: a second chat message with the same text was lost
   - `lvt-form:disable-with` also works on a button outside a form
   - A button outside a form gets its focus back after the lock
     - alternative: none considered | because: a keyboard user cannot press it a second time otherwise
   - `lvt-form:disable-with` keeps the nodes of the button, and gives them back after the answer, in a form and outside. It does not if an update or a script wrote in the button during the wait. Patch tells it when an update writes there
     - alternative: compare the text of the button with the text of the wait | because: the server can write the same text, for example "Working"
8. `lvt-on:submit` gets the rules of each other submit: `lvt-form:no-intercept`, the button and its value.
9. The browser sends a form to a different server. It also sends a form without any action name whose `method` is `get` or whose `action` has a different path. `lvt-on:submit` counts as an action name in both cases.
   - alternative: `lvt-form:no-intercept` on each such form | because: a search form of plain HTML then reports a success and does nothing (known gap of M5b)
   - A form with a `data-lvt-redact` field stays with the client, and the console names it. Otherwise the private value goes into the address
   - The `formaction` and `formmethod` of the button come first. The client reads the attributes, because the property `form.method` is `get` also without one

**Held saves (Phases A and C)**

10. An act that waits reads the values when it goes, and not at the event. The pressed element keeps its own `data-*` and value, if they were not empty. If the page shows a different record or a different text, the act sends the values from before. A private value stays private. The client checks only that the element is still in the page. **Owner, 2026-12-28.** A row is a different record only if its `data-key` changed, and a new key makes a new element. One line holds all actions that wait. A newer one replaces an older one with the same action from the same field, or from the same element if there is no field. All checkboxes of one list count as one field. An act with the values of an earlier record goes out first.
    - alternative: the client collects the data at the event | because: after a different record opens, the timer of today reads the wrong record (ran). A new record gets its id from the answer to its first save. With the old values, the second save has no id, and the server makes a second record
    - A save keeps its old version number, so the server can refuse it. **Owner, 2026-12-28.**
    - If the connection ends, the client calls `flush`. The save is then lost with the note "Not sent", as M5d decided (decision 16). Otherwise it goes out later, into the page after the break, which can show a different record
    - Only a save from typing or from a changed field goes away when its field shows a value of the server. It goes away only if no other new text is in it. A submit stays
      - alternative: a save goes away when its field shows a server value, as in M4b | because: the user asked for the submit
11. A click, a submit, or an action of an element with `lvt-key` first sends the held saves. An act that has the value of the field drops the save. The owner decided this in M4b (decision 11), and `Change()` does it today. A held scroll or a held click does not go out early.
    - Another key, hover and scroll send no held save. Otherwise a field with a `keydown` action has no pause any more
    - For a link, the saves go out after the click, and only if the browser opens a page in this tab. The client also sends them before it opens a page itself
      - alternative: the saves go out at pointer down, or at a keyboard click | because: an answer can move the link before the click. A page can also use a link as a button that changes the text
    - `pagehide` is the last chance, before M5d sets the state `off` and before `RequestLine.leave`. A message there arrived 25 of 25 times in Chrome (ran, on one computer without delay)
    - alternative: send at `blur`, as LiveView does (read) | because: a key or a click on the same field needs no `blur`
12. Debounce and throttle work on each element and on the window. A throttle sends the first event at once and the last one at the end of the time. For a click and a submit it drops the others, as today. If an element has both attributes, the debounce wins. The event `search` never waits.
13. `lvt-on:change` is no automatic save, as today. This answers the open point of M5f: its rule k6 is only for `lvt-on:input` and `Change()`, and k5 stays before it.
    - alternative: each `change` is automatic | because: M4b then hides a correction of the server in a select with the focus (ran). A select that opens Bob can also keep the photo of Ann (read)
    - The cost: in a form without `data-key`, such a select can empty a chosen file, if its answer changes something in the form
14. `Change()` gets each named field that has no `lvt-on` of its own for `input` or `change` (**owner, question 5**). These never send it: a password, a field that was a password, a field with `autocomplete="current-password"`, a file, and a private field. A field whose `autocomplete` starts with `cc-` or is `one-time-code` never sends it. Fields of a form with `lvt-form:no-intercept`, or of a form that the browser sends (decision 9), never send it either. A text field with the name of a password is private too, except if it came new and empty. A text waits 300 ms, and `lvt-mod:debounce` changes this. A choice goes at once.
    - alternative: core names the fields | because: this needs a new part in the first message
    - alternative: only the password field itself is private | because: a page can show the password as text
    - A card with a click action and a checkbox in it runs both its action and `Change()`, as today. An app that does not want this writes `lvt-on:change` on the checkbox. **Owner, 2026-12-28.**
      - alternative: only `Change()` runs | because: the app did not name an action for the checkbox
    - A field inside `lvt-ignore` never sends it, because the app gave this part to its script. An `lvt-ignore` around the whole app does not count. Decided by the lead on 2026-12-30
      - alternative: a select there still sends it, as today | because: the server cannot answer into this part, and an editor puts its own fields there
    - `Change()` also gets a custom element with a name. A switch sends its value or `true`, and `false` if it is off
      - alternative: none considered | because: a switch of a component library sent the same value for on and off

**The values (Phases A to C)**

15. One reader makes the data for all ways: WebSocket, HTTP and a form with a file. A text stays a text, also from `data-*` and from buttons (**owner, question 2**). `parseValue` goes.
    - because: the type depends on the digits today. The id `61977923` arrives as a number and `6197a923` as text (ran). `Bind` and `GetString` repair this, but code that reads the raw data does not
    - Fields with one name, and a select with more than one choice, send a list. **Owner, 2026-12-28.** Only fields inside the app, or inside the element that names the action, count for this list. Their edits then count as sent (known gap of M4b)
      - alternative: fields with one name count anywhere on the page | because: the page around the app can have a checkbox with the same name
    - A Go type for one value takes the last value of a list, and an empty list counts as an empty field. So `Bind` sets a string to an empty text, and a number keeps its value. **Owner, 2026-12-30.** This is for `Bind` and for `GetString`, `GetInt`, `GetFloat` and `GetBool`. `Get` gives the list. A type with its own `UnmarshalJSON` gets the list first, and the last value if it refuses the list
      - alternative: `Bind` gives an error | because: a slider with a number field beside it works in the released client
      - `ValidateForm` checks the last value of the list, as `Bind` reads it. An empty list is an error for a required field
        - alternative: it checks each value | because: a form with two fields of one name passed in the released version, and only the last one counted
      - `ValidateForm` checks a value only with rules that can belong to it. A checkbox with the name of a text field sends its own value, so the rules of the text field do not count. The three checks that are new in M5e count only if each field with the name has the rule. These are only spaces, no tick, and no number. `TestRuleOfAnotherField`
        - alternative: count the fields only in one form | because: the message does not say which form sent it
        - The cost: if the value of the checkbox comes from the template, a text with this name keeps only the checks for an empty text, an address of an email and a URL
        - A group of checkboxes without a tick is an error if one of them is required, also if the group is in a different form
      - A hidden field with the name of a `<select multiple>` is for the case without a choice, before or after the select. The list then has its value, or it is empty if the value is empty
        - alternative: the value alone and not in a list, as in the released version | because: a select with `multiple` then has two types. `GetString` and `Bind` read both
16. If two sources have the same name, the clicked button wins over the field, and the field wins over the `data-*` of its form.
    - because: a button with `data-id` in a row says more than a hidden field. It is so today (ran)
17. Core reads what HTML sends without JavaScript:
    - `Bind` makes a list from one text
    - `false` gives an empty text, a zero or an empty list, as a field that is missing does. Today it gives the text "false" in a string, and an error in a number (read)
      - The cost: `false` from `Session.TriggerAction` in a string field changes too
    - For a bool, an empty text, `false`, `0`, `off` and `no` are false, and each other text is true. This is for `Bind`, `GetBool` and `GetBoolOk`
      - alternative: only `true`, `1`, `on` and `yes` are true | because: `GetBool` then gives false for a ticked checkbox with the value `gold` or `2`, without an error
    - A required checkbox that is not ticked is an error
    - A button with a value calls its method. Core knows the names of the buttons from the template, as it knows the fields (`inputNames`, on the branch `m5b-page`). Only a name that is a button, no field, and a method of the controller counts

**The marks (Phases A and C)**

18. `mark` runs after `send`, for each act and for no automatic save. If `send` refuses the act, or if `end(id)` came during `send`, `mark` does nothing. `lvt:pending` fires before `send`, as today. A form gets its lock and `aria-busy`, as today. A button outside a form gets only the states of M5c (decision 20).
    - alternative: `aria-busy` on each clicked button | because: Pico CSS then shows a turning wheel at each fast click
19. `send` can refuse an act, and the browser then does what it does without the client. If `send` answers that the act waits, `events.end(id, result)` ends the wait.
    - because: tinkerdown then keeps its busy rule and its unnamed forms, without an option in the client
    - If an error in the client comes after the action went out, the browser does not send the form
      - alternative: none considered | because: the server gets the form two times otherwise

**The package and an app inside a page (Phase C)**

20. The npm package gets an `exports` field: the library, which starts nothing, and `./browser`, which is the file for the script tag.
    - because: with the usual settings of esbuild, `import { LiveTemplateClient }` is `undefined` today, although the docs show it (ran). The import also connects the first root by itself (ran before)
21. `embedded: true` replaces `updateDocumentTitle: false` (**owner, question 8**). An embedded app changes nothing outside its root: not the title, `<html>` and `<body>`, and also not Back and the part of the address behind `#`.
    - alternative: `updateDocumentTitle: false` gets this second meaning | because: an app that only sets its own title would lose Back
    - alternative: a convention, for example the place of the root | because: the client cannot know who owns the page

**What goes, and what does not come (Phase D)**

22. Two attributes go (**owner, question 6**): `lvt-debounce` and `lvt-form:action`. Each has a second name for the same thing. `lvt-mod:debounce` then also sets the pause of `Change()`, which it does not do today.
    - `lvt-focus-trap` stays. Only a `<dialog>` that `showModal()` opened keeps the cursor inside, and not one with `open` from the server (ran). With one trap in another, the inner one must win. Today the outer one wins (read)
    - `lvt-fx:highlight` stays, because `lvt-fx:animate` runs only one time for each element (read). It flashes at each update today, also without a change (ran before). After Phase D it flashes only if the update changed something in the element, as the docs say
23. The client gets no attribute that copies a text (**owner, question 7**). The browser does it with `navigator.clipboard.writeText`, and a server answer comes too late for it (M5c, question 5).
24. A `contenteditable` element stays as it is. The page script that saves its text also writes `lvt-ignore` on it, and the docs show this.
    - alternative: keep the typed text, as for a field | because: the client does not see a save that a script makes, so it never knows when the text is saved

## tinkerdown

The copy has 249 of the 599 lines of `interactive-block.ts`. Its comment names the reason: the event code of the client needs the client to own the connection. At least 180 lines go (read).

What stays in tinkerdown: the envelope with `blockID`, its busy rule until its own answer, and the search for a button that an update replaced. It sends the key of the row itself, from `closest("[data-key]")` at `act.submitter` or `act.element` (question 4).

These things change for a page of tinkerdown, and its changelog must name them:

- A field sends its value under its name, and no more also as `value`. A field without a name still uses `value`.
- `data-user-id` arrives as `user-id`, and not as `userId`. `data-key` does not arrive as `key`.
- The nearest action wins, and not always the name of a button.
- A ticked checkbox sends `true` or its value, and not `on`. `markdown.go` reads `done` only as a bool, so it must also read the text `true`.
- The browser is not stopped at each click any more. A checkbox with `lvt-on:click` shows its tick at once, and a link with `lvt-on:click` also opens its address (read).

The sequence with the other session, from its message of 2026-12-26: its part for the click starts after our move. So Phase E does not wait for it. Before Phase E starts, read its branch and write to it. Write again when the move is on main.

The move changes nothing in the 22 example folders of the list in the handoff note, because the other session removes most of them later (owner, 2026-12-26, from that note). Read the list again before Phase E.

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| client | `events/attach.ts`, `events/line.ts`, `events/typed.ts`, `events/gesture.ts`, `events/mark.ts`, `events/change.ts`, `events/forms.ts`, `events/keys.ts`, `events/drag.ts`, `events/act.ts`, `tests/events.test.ts` (all new?) | 1 to 16, 18, 19 |
| client | `dom/event-delegation.ts` keeps click-away, the triggers of `lvt-el:`, the focus trap and autofocus. `state/change-auto-wirer.ts`, `utils/rate-limit.ts` and `state/html-scanner.ts` go, if no other code uses them | 3, 10 to 14, 22 |
| client | `livetemplate-client.ts`, `state/form-lifecycle-manager.ts`, `state/open-actions.ts`, `state/origins.ts`, `state/sent-value.ts`, `transport/request-line.ts`, `attribute-registry.ts`, `types.ts`, `dom/cancelled.ts`, `dom/redact.ts`, `dom/form-methods.ts` | 2 to 5, 7, 9 to 11, 15, 18, 19 |
| client | `package.json`, `browser.ts` (new?), `dom/link-interceptor.ts`, `dom/hash-link.ts`, `dom/directives.ts`, `tests/package.test.ts` (new?) | 11, 20 to 22 |
| core | `bind_coerce.go`, `formvalidation.go`, `internal/send/message.go`, `action.go`, `template.go`, `form_values_test.go` (new?) | 17 |
| core | `inspect/stages.json`, `inspect/lines.go`, `inspect/browser.go`, `inspect/exampleapp/data/`, `e2e/inspect/click_test.go` (new?), `docs/design/update-flow-details.md`, `docs/references/client-attributes.md`, `docs/guides/progressive-complexity.md`, `CHANGELOG.md` | all |
| lvt | `e2e/events_test.go` (new?), the browser test of `delegatedEvents` | 3 to 12 |
| docs | `content/reference/client-attributes.md`, `content/reference/api.md`, `content/client/index.md`, `content/guides/custom-attributes.md`, `examples/patterns/` | 3, 4, 14, 20 to 24 |
| tinkerdown | `client/src/blocks/interactive-block.ts` and its test, `client/src/blocks/embed-lvt-block.ts`, `embed_lvt.go`, `vocabulary.go`, `refs.go`, `markdown.go`, the attribute reference | 1, 19 to 22 |

Each file has one job. The sequence of the rules is in `events/attach.ts`.

## Assumptions to verify before building

- Firefox and Safari show the click of decision 4 in the same way as Chrome (open).
- `state/form-lifecycle-manager.ts` can lock a form after `send`, in the same task. Today it takes the number of the action before it.
- The scan of M4b Phase C sees an `lvt-on:` attribute that an update adds to an old element.
- No template of the apps depends on two actions from one act. The audit of Phase C searches for `lvt-on:click` around a form, on a submit button, and around a field with an action.
- No app reads the raw data of a `data-*` attribute as a number or a bool. A search in lvt, docs and tinkerdown on 2026-12-26 found only `done` in `markdown.go` of tinkerdown, which comes from a checkbox (read).
- A save that goes out after the click is stored before the next page runs `Mount`. The two use different connections, so this is a race, also without the prefetch. The test showed an old text (ran on 2026-12-30), so the client opens the link only after the answer to the save, and waits at most one second.

## Phases

Each phase starts with its audit, and changes this plan before the code. At its end, "What this phase showed" records only surprises.

### Phase A: the five stages

- [ ] `/simplify` on the diff.
- [ ] `events.test.ts` has one test for each row of [the cases](#cases), and one for each rule of the lists e and g.
- [ ] The 38 cases of `m5-diff.test.ts` give the values of the column "after the move", with `send` only and without a client.
- [x] A random test makes 10,000 sequences of clicks, keys, inputs and pauses, with rows, labels, checkboxes and forms. It opens a different record at each point of a pause. Each act gives at most one action, except for elements that listen to all keys or to the window, and for `Change()`. The last message for each field has its last text, and its own record.
- [x] A second random test in `tests/events.test.ts` adds a slow server, a second person, new records, and lists with a form in each row. The first random test has no server that answers late, so it cannot find a save with a wrong id.
- [ ] In Chrome: Enter with a Preview button first, a held Enter, a click on Preview with the mouse and with Space, and a select in a row. `TestClickInChrome` has the first three.
- [x] A page script that adds its listener after `attachEvents` can still cancel a click and a submit. So can `onclick="return confirm()"`.
- [x] `git grep "events/"` in the source of the client finds only the new files, and since Phase C the client itself.

### Phase B: values in core

- [ ] `/simplify` on the diff.
- [x] `TestFormValues` (new) sends each field of the [table of values](#contract) as JSON, as a plain form and as a multipart form. `Bind` gives the same Go value for all three, for each Go type in the table, ticked and not ticked.
- [x] `TestRequiredCheckbox` (new): `ValidateForm` and `BindAndValidate` refuse `false` for a required checkbox, on both transports.
- [x] `TestRuleOfAnotherField` (new): `ValidateForm` takes each value that the released version takes, if the rule is of a different field. The exception is a group of checkboxes without a tick, if a box with this name in a different form is required.
- [x] `TestSharedNamesInChrome` (new): Enter with a picture as the submit button, a hidden field beside a `<select multiple>`, and a tick beside a text with a rule, on both transports.
- [ ] `TestButtonWithValueWithoutScript` (new), after M5b Phase E: `<button name="delete" value="5">` calls `Delete` with `value` 5. A field named like a method calls nothing.
- [ ] `TestFuzzUpdateParity` passes (ran, passes). Of the old tests of `Bind`, only those for `false` in a string change.

### Phase C: audit (2026-12-29, read in the client)

M5d is not built, so there is no line of requests and no note "Not sent". Those parts wait for M5d.

What goes, and where its duties go:

| Goes | Duty | In the new code |
|---|---|---|
| `EventDelegator`: the 17 document listeners and the 6 window listeners | cancel and `data-confirm`, orphan button, submit rules, key filter, drag, rate limit | `events/` |
| the same | `message.dialog`, `message.submitter`, a form with files, the start of an upload, the origin of a message | the `send` of the client |
| the same | a button value "undefined" is no value | `events/collect.ts`, new |
| `ChangeAutoWirer` | one save for each field, private fields, pause | `events/change.ts` |
| the same | a half-typed date or number sends nothing | `events/attach.ts`, new |
| the same | `flush` before an act, `forget`, the capability "change" | the client |
| the same | a lost automatic save goes one more time after the next update | the client, `events.repeat` new |
| the same | which tick a template writes (`UserState.clicked`) | `utils/tick-fields.ts`, new |
| `OWN_FORM` and its line in `state/page-hooks.ts` | scan a form that loses `lvt-form:no-intercept` | not needed: `Change()` asks at the event |
| `utils/rate-limit.ts`, `parseValue`, `rateLimitedHandlers`, `delegatedEvents` | decisions 3, 12, 15 | nothing |

`state/html-scanner.ts` stays, because Render uses it.

Found while connecting, each with a test in the client:

- A date or a number that is typed only in part is an edit, and `Change()` does not save it, as in M4b
- A failed request of an automatic save also counts if a new socket is open by then. Each new save can be repeated one time
- A replaced `client.send` can return anything. The return value does not give the act back to the browser
- The client forgets the texts of other records once, at the start of each update, and not at each wrap
- jsdom keeps `selectedOptions` after `form.reset()`, so the reader filters `options`

Open:

- `decided` has no user. The old client sent no rule of a click to the server either
- A lost save that does not go again leaves its text in the field, without a note (M5d)

The four duties of the client:

| Duty | Place |
|---|---|
| `update(run)` | `updateNow`, the `decide` in `useReplies`, `saveEnds` in `actionEnded`. One wrap, never two |
| `isOther` | a map in `dom/user-state.ts`, cleared by `start` and `decide`; the rule in `state/user-edits.ts` |
| `forget` | `FieldHost.wrote` |
| `flush` | `__navigate__`, a page over `fetch`, Back, a new wrapper, a break of the connection |

`holding(on)` has no user, because no early load of a page exists.

The lock comes after `send` (decision 18), so a form has no number when the message goes out. The client now opens the entry of the form inside `send`, and `mark` only locks it. The entry gives the number for the answer, and the number of the first action. Each end of an entry calls `events.end`.

A break of the connection: the client calls `flush`, and the message goes as each other message does. A lost save of `Change()` goes one more time, if nobody else changed the field. Until Phase F with M5d, a lost save of `lvt-on:input` leaves its text in the field, without a note.

### Phase C: the client uses them

- [ ] `/simplify` on the diff.
- [x] `TestClickInChrome` (`e2e/inspect/events_test.go` in core) has each row of "What the user sees" of the short page, with a WebSocket and without one. Over HTTP, the test does not check the sequence of the actions. This needs M5d and has the words "until M5e Phase F".
  - The tests are in core and not in lvt, because core and client can then change together
- [x] `TestSaveBeforeLink` in Chrome: type a text and click a link at once, 25 times with each transport, and with a save that takes 50 ms. The next page shows the full text each time. The same with the keyboard, and with a link that the browser opens. The prefetch does not exist, so this part is not in the test.
- [ ] `TestHeldSaveInABreak` (new) in Chrome: the connection ends during the pause, and the page after it shows a different record. No record gets the text, and the note shows.
- [ ] `event-delegation.test.ts`, `cancelled.test.ts`, `waiting-form.test.ts` and `form-methods.test.ts` pass. The commit names the decision for each changed test. They also cover `method="dialog"`, `lvt-mod:skip-when-typing`, the two keys of a drag, and the start of an upload at the submit.
- [x] Two apps on one page, side by side and one in the other: each click goes to one app one time. After `disconnect` of one, the other works. Back and `#` in the page do not change an app with `embedded: true`.
- [x] `package.test.ts` builds a page with esbuild and its usual settings. The import has the class and connects nothing.
- [x] `read-gate.test.ts` in the client finds no direct read of an element that can be a form, and it finds each of 15 planted ones.
- [x] `TestFormWithEachName` (`e2e/inspect`) in Chrome: forms with a field for each of the 398 names of a form's members send, open again and keep the cursor.
- [x] `git grep -nE 'parseValue|changeAutoWirer|updateDocumentTitle|__lvt_delegated|rateLimitedHandlers'` in the source of the client finds nothing.
- [ ] Each of the four duties has a test: `update`, `isOther`, `forget` and `flush`. The client says nothing about rows, because without `update` a text can go into a different record.
- [x] A test compares the listeners of the page before `connect` and after `disconnect`, also with a held save.
- [ ] The compressed bundle is not larger than before this phase. **This fails**, see below. A page with 10,000 rows is not slower to connect. This is open too: it needs 3% more time, see below.
- [ ] The browser tests of lvt and docs pass, and each changed test names its decision. They ran on 2026-12-30 with this pair, and all pass but one: the case `both` of `TestE2E_CancelledClick` in lvt expected two actions from one click (decision 4). This case has its new result in lvt (b1f4a26). The other changes of Phase D are open.

What this phase showed (2026-12-30):

- **A save and a link race.** The assumption about it was right: with a save that takes 50 ms, each next page came with the old text. The client now opens the link after the answer to the save, and waits at most one second.
- **Over HTTP, a click right after the typing can overtake the save.** The client sends the save first, but these are two requests at the same time. If the click opens the next record before the save arrives, an app that saves into the open record puts the text into the wrong one. The line of requests of M5d closes this, so M5e does not come out without it.
- **A form field can hide a function of its form.** With `<input name="id">`, `form.id` is this input. With a field for each name that a form has, the client threw an error, and the browser loaded the page again. With v0.39.8, the page hung (ran in Chrome). So only `utils/read-node.ts` in the client reads an element that can be a form.
  - A test looks at the types in the source, and fails for a direct read in any other file. In the unit tests, each form is a trap. It also finds a read whose type is `any`
    - alternative: more fields with such names in the tests | because: jsdom does not let a field hide these names, so such a test proves nothing
  - Only a form goes to the prototype. A custom element keeps its own `value` and `focus`
    - alternative: the prototype for each element | because: a component with its own `focus` then loses it
- **The size.** With gzip, the browser file of v0.39.8 has 43.6 kB, the one before M5e has 84.3 kB, and with M5e it has 93.4 kB. M5e adds 9.1 kB. The time to load it on a slow phone is not measured. The criterion stays open until the owner decides.
- **The speed**, in ms of script for each act, in Chrome, in turns with v0.39.8 as the control:

| Act | v0.39.8 | Before M5e | With M5e |
|---|---|---|---|
| A letter in a form of 300 fields, with `Change()` | 0.36 | 0.55 | 0.82 |
| The same, 300 letters (measured one change earlier) | 0.29 | 0.39 | 0.54 |
| The same, with a pause and an answer after each letter | 3.7 | 4.3 | 4.8 |
| A click on a button in 10,000 rows | 7.5 | 7.1 | 7.4 |
| A click on a row in 10,000 rows | 8.3 | 7.7 | 8.5 |
| A key with 500 elements that listen to the window | 1.5 | 1.7 | 1.4 |
| A key in one of 500 fields with `lvt-key` | 0.29 | 0.50 | 0.74 |
| A submit of 300 fields | 11.0 | 5.5 | 5.8 |

The connect of a page with 10,000 rows takes 1,440 to 1,450 ms with v0.39.8, 1,430 ms before M5e and 1,495 ms with M5e. With 500 rows, it takes 155, 190 and 195 ms. The first update no longer searches the full page for `lvt-on:`. Before this change, M5e needed 1,555 ms.

A letter takes the browser 12 ms in this form, so the 0.45 ms are 4% of it. M4b adds 0.2 ms, and M5e the rest.

### Phase D: attributes, kits, docs

- [x] `/simplify` on the diff.
- [x] `git grep -nE 'lvt-debounce|lvt-form:action'` in client, core, lvt and docs finds only these: changelogs, plans and old proposals, the table "Removed attributes" of the docs, old test records, and the warnings with their tests. `New` names one that is still in a template, with its line and its replacement (`TestReplacedAttributesWarn`).
- [x] `TestClickInChrome`: an update of one row flashes this row and a new one, and not the others. With one focus trap in another, Tab stays in the inner one.
- [x] The docs have an example for each: one action for one act, a list of checkboxes, a double click on "Pay", a button that copies text, and the fields that `Change()` gets. Each has a browser test: `TestActs` (the parts `Clickable_Row`, `Pay_Once` and `Autosave`), `TestBulkUpdate`, and the test of `examples/custom-attributes` for the copy button.
    - The copy button is the one that the docs had already
      - alternative: a second page for it | because: it shows the same attribute and the same script
- [x] The docs ask for a `data-key` on each row with a form or an action, and on a form that shows one record. The key must not change when a new record gets its id. Without a key, an act that waits can send the id of a different record. **Owner, 2026-12-28.** The references of core and of the docs have it, in "One click runs one action".

What lvt needs:

- `e2e/cancelled_click_test.go`: done (b1f4a26). The case `both` expects only `on` (decision 4).
- `lvt-debounce` in the test files: done. No test read `e2e/testdata/golden/resource_template.tmpl.golden`, so it is gone. The copy in `testdata/golden/` of core has `lvt-mod:debounce`.
- `e2e/attribute_census_test.go`: done. The event of a custom element reaches its action without `delegatedEvents`.
- The kits: done (read). No kit has `lvt-on:click` around a form, and each row and each form of a record has a `data-key`. The options of the components autocomplete, dropdown and tags input have an action without a `data-key`. They show no record that the user edits, so they stay as they are.

What the docs need:

- `content/reference/client-attributes.md`: `lvt-mod:debounce` works for `Change()`, both old names go, and `lvt-fx:highlight` flashes only after a change.
- `content/guides/progressive-complexity.md` and `content/recipes/ui-patterns/realtime/live-preview.md`: `lvt-mod:debounce` in place of `lvt-debounce`.
- `content/client/index.md`: `embedded`, the import that connects nothing, `attachEvents`.
- `content/client/index.md`: `delegatedEvents` goes.
- The five examples of this phase with their browser tests, `lvt-ignore` on an editor, and the copy button.
- `content/reference/controller-pattern.md`: the fields that `Change()` gets, and how to mark a secret.

What this phase showed (2026-12-31):

- **`data-lvt-redact` is wrong for a secret that the action needs.** The client then sends a placeholder at the submit too. So the docs give two ways: `type="password"` or `autocomplete` for a value that the action reads, and `data-lvt-redact` for a value that the server must never get.
- **An action that waits for a slow service has no page to compare.** `TestInspectVerdicts` clicks at random, so it needs its own click for "Pay Once".

### Phase E: tinkerdown

- [ ] `/simplify` on the diff.
- [ ] The other session has the owner's answers to its eight wishes before the code starts.
- [ ] `interactive-block.ts` has no listener of its own and at least 180 lines less. Its five tests for a busy click pass. Of the tests for fields, only the ones that expect `value` beside the name change.
- [ ] `git grep -l data-lvt-id-pending -- ':!examples'` finds nothing, and two embeds of one app work on one page.
- [ ] `git diff --stat main -- examples` shows none of the 22 folders.
- [ ] In Chrome: Toggle, Delete and Update work for a task whose id has only digits.
- [ ] In Chrome: a row with a form and two buttons `name="Decide"`. The action gets `value`, each field as typed, and the key of the row. A refused action keeps the text.

### Phase F: end

- [ ] `/simplify` on the diff.
- [ ] No test has the words "until M5e Phase F".
- [ ] The rules `e` and `g` are green, and `TestRoadmapTable` passes with 52 of 52.
- [ ] Each line "Not true today" of the section Events in `update-flow-details.md` is gone.
- [ ] All suites of core, client, lvt, docs and tinkerdown pass, with the browser tests.

## Constraints

- Core and client come out as one pair, with all of M5. tinkerdown goes out after them.
- The rules of M4b and M5a stay: `data-confirm` asks one time for one act, a cancelled click sends nothing, and an answer never removes a text that is not sent.
- `redact` runs in `collect`, before `lvt:pending`, before a page script and before each transport.
- The five stages do not import `livetemplate-client.ts`, the transports or `OpenActions`.
- Work is on local branches. Nothing is pushed or released.

## Known gaps

- A click on a text field, a link, a `<summary>` or a popover button in a row also runs the action of the row. It is so today (ran for the text field and the popover button). The app can put the click on a link.
- If a page script stops an event with `stopPropagation`, the client does not see it, as today.
- No test ran in Firefox, in Safari, on a phone or with a screen reader. Phase F runs the Chrome tests of Phase A in Firefox. If no Safari is available, the release notes say so.
- The rows of a list have no `data-key`, and the row above goes while a Delete waits. The Delete then takes the row that the form shows now. A `data-key` on each row closes it. `WithInspect` warns about a row without one, if the row has a field or a hidden `id`. It does not warn about a row that only has a button.
- A form shows one record without a `data-key`, and a different record opens. The act then has the id of the new record. A `data-key` on the form closes it.
- A part has a key that never changes, inside a record with a key. The act then has the id of the new record. The id in the key of the part closes it.
- The user types in a new record, and a second save goes out before the first answer brings the id. The server then makes a second record. The app makes the record when the form opens, which closes it.
- A script empties its editor in the event `formdata`, and an update comes while a save waits. The save then has no text of the editor. The docs say that such a listener only adds values.

- The rows of a list have no `data-key`, and the user goes on in a different row while a save waits. The save can then make one more record with a part of the text. v0.39.8 writes the text into the row of a different person. A `data-key` on each row closes it (random test on 2026-12-30).
- A link outside the app, a search form of plain HTML and a page that a script opens send the save first, but they do not wait for its answer. A slow save can then be missing on the next page. Only a link in the app waits.

## Contract

```ts
attachEvents(root: Element, page: Page): { scan(el), flush(), update(run), forget(field), forgetAll(), repeat(field), end(id, result) }

interface Page {
  send: Send
  signal?: AbortSignal             // ends all listeners, and held saves do not go out
  ready?(): boolean                // false only in the state `connecting` of M5d
  hasChange?(): boolean            // the controller has a method Change()
  decided?(rule: string, e: Event): void   // for the tool
  isOther?(field: Element): boolean | undefined
  holding?(on: boolean): void
}

type Send = (act: Act) => boolean | void   // true: wait for end(). false: the browser does it. Nothing: done
interface Act {
  id: number
  action: string; data: Record<string, unknown>; event: string
  element: Element                 // the element that names the action, or the form
  field?: Element                  // the field whose value is in the data
  submitter?: HTMLButtonElement
  automatic: boolean               // `input` or Change()
}
```

`flush` sends the held saves. The line of requests of M5d replaces a waiting save with the same `field` and `action`. `update(run)` wraps each change of the page, so a text goes only into its own record. `isOther(field)` says if a value comes from a different person or record. `holding(on)` says if a save waits. Only the client knows where a value comes from, and M5d needs `holding` to stop the early load of the next page. If the user chose a file, the client reads it from `act.element` before it locks the form (M5f).

Rules `e`, which element and which action. The client asks each element from the target up to the root, and the first rule that fits decides:

| | When | Then |
|---|---|---|
| e1 | A click that Enter in a field made. Not if no name and no other button says what the submit does, and the button has its own `lvt-on:click` | no action. The submit follows |
| e2 | The element has `lvt-on:` for this event, and its key fits. Not if its form sends the same action with this act | its value. For a key without `lvt-key`, the client also asks on, and this is not the action of the act |
| e3 | A click on a button with a name, outside a form | the name of the button |
| e4 | A submit | the name of the button, of the form, or `submit` |
| e5 | A click on a submit button of a form | no action. The submit follows |
| e6 | A click on a label whose field gets a click next. A disabled field gets none | the action goes at once. The click on the field runs only what did not run yet |
| e7 | A click on a select that sends its `change` | no action. The change follows |
| e8 | None of these | ask the parent. After the root: `Change()` for a named field, or the elements that listen to the window |

Rules `g`, what occurs with the act. Only the nearest root asks them (decision 1). The first rule that fits decides. "Nothing" also stops a submit in the browser:

| | When | Then |
|---|---|---|
| g1 | The page cancelled the event, or this act already has its action | nothing |
| g2 | A drag inside its own element, or an empty drag value | nothing |
| g3 | The user composes a character, or holds Enter or the key of a form | nothing |
| g4 | The `<fieldset>` of the form is locked, the same locked button waits, or the throttle drops a click or a submit | nothing |
| g5 | `data-confirm`, and the user says No. A link and a button with `command` ask too (M5a) | nothing |
| g6 | No action, or a form of the browser: decision 9, `lvt-form:no-intercept`, or a form without a private field during the first try to connect | the browser |
| g7 | A debounce, or a throttle whose time is not over | later, with the data of now |
| g8 | None of these | now, after the held saves |

The values. "Without" is a form that the browser sends without JavaScript:

| Field | With the client | Without | Go types for `Bind` |
|---|---|---|---|
| Text, number, date | the text | the text | string, number |
| One checkbox | `true` or `false` | `on` or nothing | bool |
| One checkbox with a value | its value, also without the tick | its value or nothing | string, number, list, bool |
| More checkboxes with one name, select with `multiple`, fields with one name | a list | one text or a list | list. A type for one value gets the last one |
| The clicked button | `value`, its `data-*`, and `submitter` | its name and value | string, number, after decision 17 |

## Risks to act on

- **High: an app needs two actions from one act, and one of them stops without a sign.** Act: the audit of Phase C searches all templates. The tool shows the rule `g1` with the element that lost, and the first line of the changelog names it.
- **High: a held save goes to a different record.** Act: decision 10 reads the values when the act goes. It ends the wait at a break. It is prevented for each form with a `data-key` of its own for each record, also for a new one. The random test of Phase A and `TestHeldSaveInABreak` prove it.
