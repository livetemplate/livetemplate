# M5h and M5i, corrected: the data of an app and its first page

This page replaces two plans: M5i, which you approved on 2026-12-27, and M5h, which you did not answer yet. Two attacks found faults in the part that keeps an open page during a break. No code of it is in our branches.

**The main idea stays.** The data of an app lives in its database, and the tags `lvt:"persist"` and `lvt:"persist,sync"` go away. The parts around it get smaller. You answered the six questions on 2026-12-27.

These words have one meaning on this page:

- `Mount` is the method of your app that loads the data of a page.
- Core is the Go library on the server. lvt is its generator for new apps.
- PocketBase is a database with users, rules and a dashboard, in one program.
- A break is a short loss of the connection, for example in a tunnel.
- A signal tells core that data in the database changed.
- `Async` starts slow work in the background and brings its result to the page later.
- `Publish` tells other open pages that something changed. Such a message is called news here.
- A robot is a program that reads pages, for example for a search engine.
- An attack is a test by an agent that did not write the code and tries to break it.

## What changed

| Part | The older plans | This page | Why |
|---|---|---|---|
| A page after a break | It goes on, from a record in a store | It goes on only from the memory of the server, for 3 minutes, and only if `Mount` gives the same data as before (question 1) | In the first design, the next person at the browser could get the page. In the second one, pages showed old rows or got no news |
| `Mount` runs one time for page and connection (M5h) | Yes | Not in M5 (question 2) | Five faults came only from this part. In one of them, 1,500 page loads held 1.5 GB of memory |
| A form with steps without JavaScript | Core keeps the steps | The app keeps them (question 3) | With Back, after a restart or with a second server, the steps were lost |
| The signal for SQL | In M5 | Later (question 4) | With 1,000 people who each have their own list, a click took 107 to 320 ms, and not 3 ms |
| PocketBase, its typed code, and its signal | In M5 | The same, with repairs | The idea held |

The test with 1.5 GB used large pages, with 1 MB for each one. Core cannot measure each page without a risk for the app.

## What the user sees

| What the user does | What occurs today | After M5 |
|---|---|---|
| Opens a row, and the train goes into a tunnel for a minute | The row closes, if its field has no tag | The row stays open, if `Mount` gives the same data as before. If not, the page starts again |
| Adds a task in one tab, in an app with PocketBase | A second tab shows it only if the app has code for it | Each open page with this list shows it |
| Changes a record in the dashboard of PocketBase | Only live lists of lvtpb show it | Each page that reads the record shows it |
| Signs out, and the next person opens the app in the same browser | Fields with a tag go away only if the app ends the session in the right way | The next person gets none of them. One gap is in [What can break](#what-can-break) |
| Opens a page with a slow report in `Async` | **"Loading" shows for ever** | The page shows at once, and the report comes when it is ready |
| Opens a room without the right to see it | "Failed to initialize application state", status 500 | "Forbidden", status 403 (question 6) |
| Reloads the page | Fields with a tag stay | The page starts from its address and the database |

Typed text in a field stays after a break in each case, because the browser keeps it.

## What a developer writes

This page of an app with PocketBase has no tag, no `Publish`, and no code that loads the list again:

```go
type State struct {
	List  string       // which list shows is in the address
	Tasks []store.Task // Mount loads it, and core loads it again when it changes
	Open  string       // the open row: a plain field
}

func (c *Tasks) Mount(s State, ctx *livetemplate.Context) (State, error) {
	var err error
	s.List = ctx.GetString("list")
	s.Tasks, err = store.Tasks.Find(ctx, store.Tasks.List.Is(s.List), store.Tasks.Title.Up())
	return s, err
}

func (c *Tasks) Add(s State, ctx *livetemplate.Context) (State, error) {
	_, err := store.Tasks.Create(ctx, store.Task{Title: ctx.GetString("title"), List: s.List})
	return s, err // "Cannot be blank." shows beside the field title
}
```

There is one rule: **`Mount` reads, and an action writes.** For slow data, `Mount` calls `Async`, exactly as an action does.

## Your answers

You took my recommendation in each line.

| | Question | Your answer | The cost |
|---|---|---|---|
| 1 | Anna opened a row. Her train is in a tunnel for a minute, and nothing else changed. Is the row still open? | Yes, if `Mount` gives the same data as before. In each other case, the page starts again, as a page without a tag does today. | This is the third design, and two gaps stay: data of a lost right, and an app that finds the person only inside `Mount`. If the next attack finds a leak or wrong data, this part goes away, and each page starts again. |
| 2 | Each page runs `Mount` two times, for the page and for its connection. Do we repair this in M5? | No. Slow work in `Async` runs one time, because only the connection starts it. | A query without `Async` still runs two times, as today and in LiveView. A developer with a slow query must know `Async`. |
| 3 | The company of Ben blocks WebSockets, or he has no JavaScript. Then each click is an HTTP request. Who keeps his open row, his filter and the first steps of his form? | The app: in the address, in hidden fields or in the database. | Core keeps nothing between two clicks of Ben. A plain field works in the tests of the developer, but not for Ben. Today a field with a tag works for him. The tool must show this to the developer. |
| 4 | Clara has an app with SQL. Does her second tab show a change by itself? | Not in M5. She calls `Publish`, as today. | An app that uses `sync` must add `Publish` in M5. A developer who forgets it has an old second tab. With the signal, a click with many open pages would be slow. The signal for SQL gets its own plan after M5. |
| 5 | David opens a page with a slow report. Does the page show at once with "Loading", while a robot waits for the full page? | Yes. David sees the page at once, and a search engine never stores "Loading". | Without JavaScript, the page loads two times. |
| 6 | Emma opens a room that she has no right to see. Does she get "Forbidden", or the page without news? | "Forbidden". Many apps use this check as their only one, so a page could show data that she must not see. | An app that wants the page handles the error in `Mount`. This works today too. |

On question 1: core runs `Mount` on an empty page after each break, as it does today, and compares the result with the last one. This exact rule did not run yet. A larger form of it passed the tests of the attack.

On question 3: core could keep the page between two clicks. In the test, this failed with two servers, after a restart, and if a proxy adds a new header to each request. Then each click started from zero.

## What can break

- **An app with the tags does not start.** The message names each field and its new place. Our apps have 117 such fields. For 50 of them, only the tag goes away.
- **An app that keeps data only in the tags needs a database.** This is true for 45 of the 117 fields, for example the counter in our docs.
- **A plain field goes away** at a reload, at a restart of the server, and after 3 minutes without a connection. A field with a tag stays for 24 hours today.
- **Data that an action loads can get old.** Core cannot load it again. If the user loses a right during a break, such data can also stay on the page. Today it goes away.
- **An app that finds the person only inside `Mount`** has a gap. If the cookie stays the same and `Mount` gives the same data for both persons, the next person sees the open page. Today a break empties it. An app with an `Authenticator` does not have this gap.
- **An app with its own session store** removes it, because nothing uses it any more.

## What stays from M5h

These parts had no fault, or no attack looked at them. They stay in M5:

- With 100 pages or more, the server sends them away in small groups when it stops, over at most 5 seconds.
- A new app from the generator reads the memory limit of its container.
- The tool shows each action, if a check of rights exists, and if the page offered it. Core refuses no action by itself.

## The next step

I build the parts in this order: `Async` and "Forbidden", then PocketBase, then the end of the tags, and the page after a break last. A new attack tests that last part before it goes into a branch.

[Details of the data](details/m5i.md), [details of the first page](details/m5h.md)
