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
- The server closes a page after about 3 minutes without a sign of its browser, for example after a laptop closes. Today it keeps the page for up to 16 minutes, or longer. When the user comes back, the page starts again. A tab in the background is not closed for this reason. I decided this on 2026-12-30.
- A browser can fetch a page before the click by itself, or by a rule of your app (`<script type="speculationrules">`). Core refuses this fetch, and `Mount` does not run. The browser then loads the page at the click, so such a rule does not make a LiveTemplate page faster.
- After a link with a new query, Back loads the page again. An open dialog and typed text go away, as today. The lead decided this on 2026-12-31.
- A form with a file stops, if it is on its way when the user clicks a link to a different path. Today its request goes on (read).
- The last column of questions 2 to 5 shows more changes.

## The questions

| | Question | Your answer | The cost |
|---|---|---|---|
| 1 | A user clicks Delete in a train tunnel. What shows: a note with two texts, with one text, or only an event for the app? | A note with two texts. With an event, most apps show nothing. After "No answer" to a payment, a second click can pay two times. | An app in a different language translates two texts. |
| 2 | A user selects a row, reads a mail in a different tab, and comes back. If the connection is good, does the page stay as it is? | Yes. Today the page starts again after 3 seconds away, and the selection can go away. It still does this after a break, or if the server is silent for 2 seconds. | `Mount` does not run at each return. A change of data without `Publish` shows only after the next action. |
| 3 | A user types a comment, opens a link, and clicks Back. Does the browser load links to other paths in the usual way? | Yes. In a trial (a test version), Back then showed the text and the scroll position. Today the client exchanges the page. Both are lost, and scripts of the new page do not run. | A music player stops at each link, and no option prevents this. A small page also shows [up to 35 ms later than today](#the-speed-of-links). |
| 4 | Without a WebSocket, a user clicks "Make the report", which runs 20 seconds in `Async`, and then a filter. Does the filter work at once? | Not in M5. You said yes, and moved it to [the release after M5](roadmap.md#the-release-after-m5) on 2026-12-30. In M5, one answer comes with the report. | The filter waits 20 seconds, and "Loading" does not show. Today the filter works at once, but the report never comes. |
| 5 | A user types the last sentence of a comment, and the connection stops. Does the client send the text again by itself? | No. The text and the note stay, and the next key sends the full text. In a trial, the app did not store which record was open. The page then showed a different record, and the text went into it. | A user who closes the tab loses the sentence. **Without `data-key`, the next key can save it in a wrong record.** |
| 6 | The server is away for 30 seconds, and the user only reads. Does the page say that its data can be old? | No, only after a click. The note for a database that does not answer stays: "New data did not arrive. This page can show old data." You decided it in [M5i](m5i.md). | During a break, a user can read old data and not know it. |

Question 4 has two time limits. Many lvt apps have a `WriteTimeout` of 15 seconds, which stops a report of 20 seconds. Core takes this limit away while the report runs, as M5f does for a slow upload. The log middleware in existing apps from the lvt kits `multi` and `single` prevents this (read). These apps must change this code.

The second limit is a proxy. nginx ends a request after 60 seconds without data, so a longer report does not arrive. The answer in two pieces repairs this in the release after M5. Core has none of this yet.

Question 5: this answer does not fully obey your rule that no text is lost or goes into a wrong record. A third way sends the text again only in forms with `data-key`. It can come later, but users then see two behaviors.

No trial used a phone or Safari.

## The speed of links

**The browser loads a page at the click, and it fetches nothing before it.** So a link is a normal link, as on each other website. Most pages show later than today: 3 to 9 ms on one computer, and about 30 ms on a second one.

The table shows the time from the click until the page shows. After the slash, it shows the time until the page has its connection. All times are in milliseconds (ms).

| Page | Network delay | Chrome 159: today | After M5d | Chromium 147: today | After M5d |
|---|---|---|---|---|---|
| Small | none | 23 / 11 | 25 / 24 | 26 / 24 | 61 / 52 |
| Small | 50 ms | 120 / 414 | 125 / 424 | 128 / 426 | 158 / 450 |
| 1,530 links | none | 137 / 177 | 154 / 169 | 355 / 459 | 257 / 503 |
| The server needs 2 seconds | none | 2,021 / 2,015 | 2,030 / 2,028 | 2,029 / 2,028 | 2,059 / 2,060 |

The delay is for each direction. The two browsers ran on two different computers. A second copy of the version of today differs from the first one by at most 7 ms. The large page shows 17 ms later on the first computer, and 97 ms earlier on the second one.

- **Why it is later:** the browser starts the new page from zero and runs its scripts. Today, the client does not run the scripts of the new page.
- **A page with many files can lose more.** In the trial of 2026-12-26, a page with 5 style sheets and 5 scripts showed about 50 ms later. I did not measure it again.
- **Back is much faster:** in the trial, the old page showed in 11 ms after 50 ms delay. Today it needs 119 ms.
- **The earlier fetch is gone.** A test version fetched the page when the mouse button went down, and links were faster than today on a slow network. This function could show an old page, so I removed it on 2026-12-31.
- **The limits of the test:** I measured in Chrome on a computer. I did not test Firefox, Safari or a phone.

## The next step

The code that no page uses yet knows the messages of today. The browser loads the links to other paths since 2026-12-31, on a local branch. The note comes next, as a file of its own. The new connection follows after M5b and [M5c](m5c.md).

[Details for the agent](details/m5d.md)
