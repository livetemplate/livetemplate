# M5d: the connection in the client

After M5d, no click is lost without a sign. The page shows a small message for each one. No page uses the new code of this [step of M5](m5.md#the-steps) yet.

These words have one meaning on this page:

- The client is the JavaScript library in the browser, and core is the Go library on the server.
- An action is a message, for example a click, that runs a method of your app.
- A WebSocket is a connection that stays open. Without it, each action is an HTTP request.
- A break is the time without a connection. A dead connection looks open, but nothing arrives.
- The note is the message after a lost action.
- `Mount` loads the data of a page. `Publish` sends a change to other open pages.
- A field without a tag is a value that the server does not store, for example a selected row.
- A page starts again when the client connects again and `Mount` runs. Fields without a tag lose their values, so an opened row closes. After [M5i](m5i.md), no field has a tag. Typed text stays if its field is still on the page.

## What the user sees

I found the faults with "(read)" only in the code. The others occurred in a test.

| What the user does | What occurs today | After M5d |
|---|---|---|
| Clicks Delete, and the connection stops before the answer | Nothing shows | "No answer came. Look at the page before you try again." |
| Clicks during a break | The click goes away, or **it acts on new data** while the page shows the old data | "Not sent, because there is no connection. Try again." |
| Types a comment that saves by itself, during a break | Nothing says that the text is not saved (read) | The text stays, and the note shows (risk in question 5) |
| Types while the page connects for the first time | **The typed letters go away** | They stay |
| Opens a large page on a slow network | The page never shows, because the client closes good connections | The page arrives |
| Waits while the server starts again | The client can wait 20 seconds (read) | The first try comes after at most 1 second. Later waits grow to 30 seconds |
| Clicks on a network that blocks the WebSocket | The click can wait 10 seconds (read) | At most 3 seconds, only on the first page of a tab |
| Clicks "+1" two times, without a WebSocket | One click can be lost | Both count |
| Opens a page with a slow report from a link, without a WebSocket | The old page stays until the report is there, and the report loads two times | "Loading" shows at once, and the report loads one time |
| Clicks a link to the page that is open, such as "Try again" | Nothing occurs (read) | The page loads its data again |
| Clicks "Pay" one time without a WebSocket, and the server stops before its answer | **The payment can run two times.** Chrome sends the request again by itself | It runs one time, and "No answer" shows |

The test of the large page had short time limits. With the usual limits, this occurs in two cases (read). The first page needs more than 30 seconds to arrive, or a later message needs more than 10 seconds.

On a dead WebSocket, the note shows after at most 12 seconds. Over HTTP, it waits until the browser stops the request.

## What a developer writes

The note is on by default and needs no code. It stays until the user closes it or a later action works. You decided on 2026-12-30 that the app controls its text, its look, and if it shows.

An app replaces the English texts with its own elements. The generator lvt writes these two into new apps:

```html
<div data-lvt-lost="unsent" hidden>Nicht gesendet, keine Verbindung.</div>
<div data-lvt-lost="unknown" hidden>Keine Antwort. Bitte zuerst die Seite ansehen.</div>
```

An element without content turns the note off for its case. Normal CSS changes the look and the place:

```html
<div data-lvt-lost="old" hidden></div>
<style>[data-lvt-note] { background: navy; color: white; }</style>
```

There are five cases:

| Name | When the note shows |
|---|---|
| `unsent` | A click did not go out |
| `unknown` | A click went out, and no answer came |
| `old` | The page can show old data, because the database does not answer (question 6) |
| `waits` | A new page waits until the user sends the text ([M5c](m5c.md), question 7) |
| `moved` | The page is not available any more, and text is not sent |

In each case the page gets the event `lvt:lost`, also if the note is off. So an app can show its own message.

A form can name its record: `<form data-key="{{.ID}}">`. If the page then shows a different record, the typed text goes away.

## What can break

- A page script that listens to `lvt:connected`, `lvt:disconnected` or `lvt:reconnected` gets nothing. `lvt:connection` replaces them, with `from`, `to` and `because`.
- The client options `autoReconnect` and `reconnectDelay` go away. The client always connects again.
- Without a WebSocket, actions run one after the other, so a slow action holds the next click. This is also so for slow work in `Async`.
- Core sends messages over 16 KB in pieces, so the client sees that a slow connection works. A browser test that reads messages must join them.
- If the server refuses the page after a break, for example after a sign-out, the page loads again. If text is not sent, the page waits and shows a third note: "This page is not available any more. Copy your text, and then open the new page." You decided this wait in question 2 of [M5c](m5c.md).
- If the record of a page goes away during a break, the page loads again and shows 404. Today it stays open with the old record.
- The browser runs `Mount` when the user presses a link, also at the start of a scroll on a phone. A link that changes data by GET must have `rel="nofollow"`. The client leaves out addresses with `logout` or `signout` itself (question 7), and links with `data-confirm` or `onclick`.
- The server closes a page after about 3 minutes without a sign of its browser, for example after a laptop closes. Today it keeps the page for up to 16 minutes, or longer. When the user comes back, the page starts again. A tab in the background is not closed for this reason. I decided this on 2026-12-30.
- Over https, the server gets no request at the click, if the browser fetched the page before. Code that counts page views and leaves out `Sec-Purpose: prefetch` misses these clicks. The fetch has the tag `lvt`, and the analytics of lvtpb count it. An app must update lvtpb at the same time as the client.
- With a strict Content Security Policy without a nonce, the browser does not fetch links early.
- An app with its own sign-in or sign-out handler must send the header `Clear-Site-Data: "prefetchCache"`. The browser then forgets the pages that it fetched for the user before. The client drops such a page at the end of each press too, so the header is a second protection. `ctx.EndSession()` over HTTP, `CookieAuthenticator` and new lvt apps send it themselves.
- A page with stored fields (`lvt:"persist"`) is not fetched early. The browser loads it at the click, because a fetch that nobody opens could clear these fields.
- A form with a file stops, if it is on its way when the user clicks a link to a different path. Today its request goes on (read).
- The last column of questions 2 to 5 shows more changes.

## The questions

| | Question | Your answer | The cost |
|---|---|---|---|
| 1 | A user clicks Delete in a train tunnel. What shows: a note with two texts, with one text, or only an event for the app? | A note with two texts. With an event, most apps show nothing. After "No answer" to a payment, a second click can pay two times. | An app in a different language translates two texts. |
| 2 | A user selects a row, reads a mail in a different tab, and comes back. If the connection is good, does the page stay as it is? | Yes. Today the page starts again after 3 seconds away, and the selection can go away. It still does this after a break, or if the server is silent for 2 seconds. | `Mount` does not run at each return. A change of data without `Publish` shows only after the next action. |
| 3 | A user types a comment, opens a link, and clicks Back. Does the browser load links to other paths in the usual way? | Yes. In a trial (a test version), Back then showed the text and the scroll position. Today the client exchanges the page. Both are lost, and scripts of the new page do not run. | A music player stops at each link, and no option prevents this. You decided the speed too: the browser fetches the page [when the mouse button goes down](#the-speed-of-links). |
| 4 | Without a WebSocket, a user clicks "Make the report", which runs 20 seconds in `Async`, and then a filter. Does the filter work at once? | Not in M5. You said yes, and moved it to [the release after M5](roadmap.md#the-release-after-m5) on 2026-12-30. In M5, one answer comes with the report. | The filter waits 20 seconds, and "Loading" does not show. Today the filter works at once, but the report never comes. |
| 5 | A user types the last sentence of a comment, and the connection stops. Does the client send the text again by itself? | No. The text and the note stay, and the next key sends the full text. In a trial, the app did not store which record was open. The page then showed a different record, and the text went into it. | A user who closes the tab loses the sentence. **Without `data-key`, the next key can save it in a wrong record.** |
| 6 | The server is away for 30 seconds, and the user only reads. Does the page say that its data can be old? | No, only after a click. The note for a database that does not answer stays: "New data did not arrive. This page can show old data." You decided it in [M5i](m5i.md). | During a break, a user can read old data and not know it. |
| 7 | A person scrolls on a phone, and the finger starts on "Sign out". The app signs out with a usual link (GET). The browser fetches the link and ends the session. Does the client leave out links that look like a sign-out? | I decided yes, and you can change it: addresses with `logout`, `signout`, `log-out` or `sign-out`, and links with `rel="nofollow"`. The apps that lvt generates have such a link today. New ones get a form. | A short list of words in the client. An address with a different name needs `rel="nofollow"`. |

Question 4 has two time limits. Many lvt apps have a `WriteTimeout` of 15 seconds, which stops a report of 20 seconds. Core takes this limit away while the report runs, as M5f does for a slow upload. The log middleware in existing apps from the lvt kits `multi` and `single` prevents this (read). These apps must change this code.

The second limit is a proxy. nginx ends a request after 60 seconds without data, so a longer report does not arrive. The answer in two pieces repairs this in the release after M5. Core has none of this yet.

Question 5: this answer does not fully obey your rule that no text is lost or goes into a wrong record. A third way sends the text again only in forms with `data-key`. It can come later, but users then see two behaviors.

No trial used a phone or Safari.

## The speed of links

**The browser fetches the new page when the mouse button goes down.** It does not wait until the user releases the button. You chose this addition, because without it the usual way is slower than today for most pages. With it, links are faster than today on a normal network.

The table shows the time from the click until the page shows. After the slash, it shows the time until the first click on the new page works. All times are in milliseconds (ms).

| Page | Network delay | Today | The usual way | With the addition |
|---|---|---|---|---|
| Small, 2.7 KB | none | 29 / 28 | 58 / 50 | 47 / 42 |
| Small, 2.7 KB | 50 ms | 129 / 428 | 158 / 453 | 62 / 261 |
| 5 style sheets, 5 scripts | none | 43 / 44 | 93 / 96 | 84 / 86 |
| 5 style sheets, 5 scripts | 50 ms | 145 / 446 | 197 / 497 | 97 / 282 |
| Large, 360 KB | none | 388 / 526 | 264 / 604 | 227 / 550 |
| Large, 360 KB | 50 ms | 453 / 774 | 339 / 878 | 248 / 678 |

The delay is for each direction. With a delay of 150 ms, the addition is also faster than today on all three pages.

- **Why the usual way is slower:** the browser starts the new page from zero and runs its scripts. Today, the client does not run the scripts of the new page.
- **Back is much faster:** after 50 ms delay, the old page shows in 11 ms. Today it needs 119 ms.
- **The cost of the addition:** `Mount` runs when the button goes down, also if the user then moves away and does not open the link.
- **The limits of the test:** I measured in Chrome on a computer, and I held the button for 80 ms. A browser without this function uses the usual way. I did not test Firefox, Safari or a phone.

## The next step

The code that no page uses yet knows the messages of today. The browser loads the links to other paths since 2026-12-31, on a local branch. The note comes next, as a file of its own. The new connection follows after M5b and [M5c](m5c.md).

[Details for the agent](details/m5d.md)
