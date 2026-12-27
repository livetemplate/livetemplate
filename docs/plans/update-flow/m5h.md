# M5h: good defaults for the first page

After M5h, a page loads its data one time, and slow data does not hold the page. This is a proposal for the last step of [M5](m5.md). It closes five lines of [Good defaults](defaults.md), and a part of a sixth one.

These words have one meaning on this page:

- `Mount` is the method of your app that loads the data of a page.
- Core is the Go library on the server.
- The connection is the WebSocket that opens after the page shows. Without it, each click is an HTTP request.
- A topic is a name for news, for example `room/7`. `Subscribe` follows a topic, and `Publish` sends news to it.
- `Async` starts slow work in the background and brings its result to the page later.
- An action is a message from the browser that runs a method of your app.
- A robot is a program that reads pages, for example for a search engine.

## What the user sees

Today, `Mount` runs for the page and again for the connection. Each line of this table occurred in a test. "After M5h" comes from a trial, which is a test version and not the final code.

| What the user does | What occurs today | After M5h |
|---|---|---|
| Opens a page whose data needs 300 ms | The query runs two times. The page is connected after 663 ms | It runs one time. The page is connected after 367 ms |
| Opens a page with a report that needs 1 second in `Async` | **"Loading" shows for ever** | The page shows after 0.2 seconds, and the report after 1 second |
| Opens the same page without JavaScript | "Loading" shows for ever | The browser loads the page again by itself, and the report shows |
| Opens a room without the right to see it | "Failed to initialize application state", status 500 | "Forbidden", status 403 |
| Sends an action by hand, without a button for it | The action runs, if the app has no check | **The same.** Core cannot know who has which right |

Two more defaults have no test yet:

- **A restart of the server.** Today, all pages lose their connection at the same moment, and all load their data again together. After M5h, the server sends them away in small groups, over at most 5 seconds. With fewer than 100 pages, nothing changes.
- **The memory limit of a container.** Go does not know it, so the system can stop an app that has much old data in memory. A new app from our generator reads the limit at its start, and Go then removes old data in time.

LiveView 1.2.18 still runs `mount` two times. Its authors propose to keep the first one for the connection, as this plan does, but this is not released.

## What a developer writes

For the first line, nothing. For slow data, the developer writes `Async` in `Mount`, exactly as in an action:

```go
func (c *Shop) Mount(s ShopState, ctx *livetemplate.Context) (ShopState, error) {
	order, err := c.store.Order(ctx, ctx.ConnectRequest().PathValue("id"))
	if err != nil {
		return s, livetemplate.ErrNotFound // before the page starts, so the status is 404
	}
	s.Order = order
	livetemplate.Async(ctx,
		func(ctx context.Context) (*Report, error) { return c.store.Report(ctx, order.ID) },
		func(s ShopState, r *Report, err error) (ShopState, error) { s.Report = r; return s, err })
	return s, nil
}
```

The template shows `{{with .Report}}...{{else}}Loading{{end}}`. The same code works for the first page, the connection and a link. In LiveView, `assign_async` does this, but its work starts only after the connection. A robot there gets "Loading". With M5h, a robot gets the full page.

**What core cannot do:** a slow query in `Mount` without `Async` still holds the page. Core does not know the status, the cookies or the redirect before `Mount` ends. The tool will show each slow `Mount`.

## What can break

- **An app that counts on the second `Mount`.** If `Mount` calls `IsInitialMount`, `IsNewConnect` or `IsReconnect`, all stays as today. The same is true for `Publish`, `Stream`, `ctx.Session()`, `IsHTTP()` and a cookie. Core sees these calls.
- **Core cannot see one case:** `Mount` looks for the header `Upgrade` in `ctx.ConnectRequest()`. Such an app loses the work of its second `Mount`. None of the 50 `Mount` methods in our apps does this.
- A test of an app that expects two calls of `Mount` fails.
- Middleware that compares the bytes of a page finds a new value in each page. So it cannot answer "not changed" any more.
- An app that calls `Async` in `Mount` today gets its result for the first time.
- An app that watches for the status 500 after a refused topic gets 403.
- The stop of a server with many pages takes up to 5 seconds longer.

## The questions

| | Question | What I recommend | The cost |
|---|---|---|---|
| 1 | Anna opens an order. The page loads the data, and a moment later the connection opens. Can the connection use the same data, if it comes in 10 seconds? | Yes, in each app and without an option. Otherwise each app loads its data two times. | A change without `Publish` in these seconds shows later than today. The server keeps waiting pages for 10 seconds, at most 64 MB. |
| 2 | Ben opens a page with a slow report. Does the page show at once with "Loading", while a robot waits for the full page? | Yes. Ben sees the page at once, and a robot never stores "Loading". | Without JavaScript, the page loads two times. On an address without HTTPS, browsers do not say what they are, so the page waits for the report. |
| 3 | Clara opens a room that she has no right to see. Does she get "Forbidden", or the page without news? | "Forbidden". Many apps use the topic as their only check, so a page could show data that she must not see. | An app that wants the page without news handles the error in `Mount`. This works today too. |
| 4 | David has no Delete button, but he sends the action by hand. Does core refuse each action that his page never offered? | Not in M5h. The tool shows each action, if a check exists, and if the page offered it. | A developer who forgets the check and does not open the tool still has the hole. A refusal can also stop good clicks, for example from a script. |

On question 1: the connection checks again who the user is, each topic, the cookies and the stored data. If one is different, `Mount` runs as today. It also runs with a second server, after a restart, and after Back. No news between the two is lost: in the trial, 3,750 pages got all of them.

On question 4: a warning at the start of the app would be wrong nearly always. Of 454 actions in our apps, 46 are only behind an `if`. I read the names of 40 of them, and they are dialogs, lists, joins and sign-in forms.

## Speed and memory

| | v0.39.12 | Our branch today | With the trial |
|---|---|---|---|
| Page load, 20 rows | 0.61 ms | 0.21 ms | 0.21 ms |
| Page load, connection and first data, 20 rows | 3.3 ms | 1.7 ms | 1.7 ms |
| Memory of an idle viewer in this test | 53.8 KB | 49.7 KB | 50.1 KB |

The memory includes the test client. The 0.4 KB more come only if `Mount` gives its context to a query. 24,000 page loads without a connection kept 72 MB, and 11 seconds later 1 MB.

One page load can get slower than in v0.39.12: a small page with a topic that nobody else follows, in an app with Redis. It needed 0.22 ms and not 0.07 ms. The connection then has this work less.

## The next step

This plan needs M5b and M5d first. Only the refused topic and the memory limit can start now. No second agent attacked the trial yet. This occurs before the code goes in, and also the browser tests of our apps run with it.

[Details for the agent](details/m5h.md)
