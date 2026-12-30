# M5c: open a page, and lead the user to the right place

After M5c, an action can open a different page. The client moves the cursor to a wrong field and scrolls to a new row, without code in the action. All of this works with and without a WebSocket. This is a proposal for the third step of [M5](m5.md#the-steps).

These words have one meaning on this page:

- The **client** is the JavaScript library, and **core** is the Go library.
- An **action** is a message from the browser that runs a method of your app.
- A **WebSocket** is a connection that stays open. Without it, each action is an HTTP request.
- A **redirect** is an answer of the server that opens a different page.
- `Mount` is the method of your app that prepares a page, at each page load and connection.
- The **message format** is the form of the messages between core and the client. Not each release changes it.
- **lvt** is the generator for the first code of an app.

## What the user sees

| What the user does | What occurs today | After M5c |
|---|---|---|
| Deletes a product, and the app opens the list | With a WebSocket, an error shows | The list opens and shows "Deleted" |
| Loses the right to see an open page. The page then connects again | The connection closes and opens again and again | The sign-in page opens |
| Clicks "Order" again while a page loads | **The order can go out two times** | The form is locked until the page opens. After 5 seconds, a second order is possible |
| Adds a note, and it lands in the middle of a sorted list | The app needs a script to show it | An attribute on the list scrolls to it |
| Sends a form, and the server finds a wrong email | The cursor stays on the button | The client moves it to the email |
| Deletes a record on its page, in an app from lvt | The list opens before the server answers | The list opens after the delete |
| Keeps a page open, and the app gets a new message format | Lists can be wrong, and only the console says it | The page loads again, after unsent text is sent |

Redirects worked in an early test version, but the plan changed. The new redirect worked in a small test, but nobody repeated its server part. I only read the code for the double order, the repeated connections and the old client. Other new rules, such as the 5 seconds and the wait for unsent text, are only a design. Only Chrome was tested.

## What a developer writes

The server does not know where the cursor is or what the user sees. So the client does these two things:

```html
<ul lvt-fx:scroll:on:add:success="added">
	{{range .Notes}}<li data-key="{{.ID}}">{{.Text}}</li>{{end}}
</ul>
```

After the action `add`, the list scrolls to the new note. It does so only in the tab of the user who added it. The value `added` is new. The released client has the value `bottom` in the same place, for a list that grows at its end. It works there only after a form. M5c makes both work after a button outside a form too.

The wrong field needs no code. The client knows the fields with errors from the answer, and it moves the cursor to the first one. A browser does the same today for an empty field with `required`. If the user or the app already moved the cursor, it stays there. It moves only after the user sends the form, and not while an app checks the text during typing.

The server decides which page opens, because only the server knows if the order is saved:

```go
func (c *Shop) Order(state ShopState, ctx *livetemplate.Context) (ShopState, error) {
	id, err := c.store.Order(state.Cart)
	if err != nil {
		return state, err
	}
	return state, ctx.Redirect("/orders/"+id, http.StatusSeeOther)
}
```

`ctx.Redirect` keeps its form, and also works with a WebSocket and in `Mount`. Back skips a page whose `Mount` sent the user away. Otherwise, Back sends the user away again.

For a script on the page, such as a chart, `ctx.Push("sales", "points", data)` sends the event `points` with its data to the element `sales`. It goes only to the tab of the action. If the connection breaks first, it is lost.

Phoenix LiveView divides the work in the same way. Its commands for the focus run in the browser, and the server has one general event, `push_event`. Its server also opens pages, with `push_navigate` and `redirect`. In the pages of its guide that I read, a move to the first wrong field is not named.

## What can break

- Core and the client must come out together. In an open page with the old client, a redirect shows as a failed action.
- `ctx.Redirect` gives no error on a WebSocket. Code for this error does not run.
- A script that sends actions as the client does gets the status 200, not 303. A form without JavaScript still gets 303.
- In each app, the cursor now moves to the first wrong field after a refused form.
- If an action opens a page, its work with `Async` or streams does not start. The log says so.
- If a redirect starts a download, no page opens, so the form stays locked for 5 seconds.
- An app that lvt generated before must change its code. Otherwise its toasts (small notices) do not show with the new client, and its delete keeps the fault.

## Questions

| | Question | Your answer | Reason and cost |
|---|---|---|---|
| 1 | Anna has a page open, and the app gets a new message format. Does her page load again, ask her, or only warn in the console, as today? | It loads again, after her text is sent | She loses no text. The new page has the new format, so it loads only once. The cost: her scroll position is lost, and lists can be wrong while the page waits. A client from before M5 only warns |
| 2 | Ben closes a ticket, and the app sends all viewers to the list. Clara has a comment that is not sent. Does her page open the list at once? | No, it waits until she sends or removes the text | No text of a user is lost. The cost: a person who lost the rights sees the old page until then, without a limit |
| 3 | David clicks "Pay", and the app must open a payment service. Today `ctx.Redirect` gives an error for a different site, so the app needs an HTTP handler. What does it use? | A second method, `ctx.RedirectExternal("https://pay.example.com/7")` | If `ctx.Redirect` takes each address, an address from a form can send users to a false site. The cost: one more method, which carries no `SetFlash` text. The app must know that the site is safe |
| 4 | An app shows a chart with its own script, and an action gives it new points. Does the server get one general method, `ctx.Push("sales", "points", data)`? | Yes, with the name `ctx.Push` | The page state is a bad place for data that a script needs only once. Phoenix LiveView has the same method. The cost: one more method. An app could use it for the cursor, and the attributes are better there |
| 5 | Finn clicks "Copy link", and the server then makes the link. Does the server then copy it for him? | No | A browser can refuse a copy after the answer of the server. The cost: the app shows the link, and Finn copies it. The later step M5e decides about an attribute that copies a text of the page at the click |
| 6 | Eva saves a form, and the server says that her email is wrong. Does the cursor go to the email by itself, in each app? | Yes, in each app | The browser does this today for an empty `required` field. People who use a screen reader find the error at once. The cost: each app changes, and there is no switch to stop it |
| 7 | New, from a test on 2026-12-26. Clara's page waits because of an old draft that she forgot. She does not know that her page is old. Does the page tell her? | Yes, a note with a link | "A new page is ready. Send or copy your text, and then open it." Without it, the page can wait for hours. The cost: one more note on the page |

Question 2 gives one rule for M5c and [M5d](m5d.md): a page change that the user did not start waits for text that is not sent. There is one hard case. Clara's sign-in ends while she types, and the connection breaks. The server then refuses her page, so she cannot send the text any more. Her page stays and shows a note with a link: "This page is not available any more. Copy your text, and then open the new page."

## The next step

Three parts are built: types for all messages to the browser, the code for the new value `added`, and the link "Cancel" on the edit page of lvt. No app uses the code for `added` yet.

The other parts come after the core part of [M5b](m5.md#m5b-one-way-through-the-server) for pages without a WebSocket. You decided one more rule on 2026-12-30. If an action opens the path of its own page and the page has a WebSocket, no page loads. The server sends the page again with its new query. Scripts that the app runs at a page load do not run again. Without a WebSocket, the browser loads the page.

[Details for the agent](details/m5c.md)
