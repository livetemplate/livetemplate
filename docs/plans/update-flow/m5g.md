# M5g: one source of events for all viewers

After M5g, an app has one source of events, for example of prices, and each open page follows it. Today each open page needs its own goroutine (a small thread of Go) for this, also while nothing occurs. M5g comes in [the release after M5](roadmap.md#the-release-after-m5).

These words have one meaning on this page:

- Core is the Go library on the server.
- `Mount` is the method of your app that loads the data of a page.
- `Publish` sends a change to other open pages.
- A stream brings events from outside into a page.
- A room is a part of the source with a name, for example one chat of many.
- A right says who can see a room.
- A trial is a test version. It is not the final code.

**Shared lists leave M5.** The idea was that core builds an equal list one time for all its viewers. But in an attack on the trial, a list whose rows contain rows of their own type stopped the server. And a row of one viewer came into the page of a different one. There, the app used the memory of a text again (`unsafe` in Go). The idea can come back after M5, on the [runner of core](roadmap.md#after-m5-core-runs-the-page-itself).

## What the user sees

| What occurs | Today | After M5g |
|---|---|---|
| A page is open, and no price changes | The server needs a goroutine and 5.3 KB for each stream of each viewer | No goroutine, and less than 0.2 KB |
| One price changes, and 1,000 people look | 8.1 to 10.0 ms. A `Publish` needs 6.9 to 7.7 ms | Not more than a `Publish` |
| The service with the prices hangs or ends | The app must open it again | The pages work, and core opens it again |
| A user clicks from room 1 to room 2. The app names its streams `room1` and `room2` | **The stream of room 1 still runs** | Only the stream of room 2 runs |
| 1,000 rooms have one viewer each, and one room gets a message | 12.7 ms, if the app sorts out the rooms itself | 12 microseconds, because the other 999 pages do nothing |
| A user opens a room of other people | **The app must check the right itself** | Core refuses it, with the status 403 |

I measured the first two lines of "Today" on our branch, and I also ran the line with the click there. The numbers for the rooms come from a trial of 2026-12-25, with one source for each room. The column "After M5g" is the target of the plan. The trial reached the first two lines with 1 and 2 shared sources. The other lines are new work.

## What a developer writes

```go
type Shop struct {
	prices livetemplate.Feed[Price] // c.prices.Send(p) reaches all pages, and never waits
}

func (c *Shop) Mount(s State, ctx *livetemplate.Context) (State, error) {
	err := livetemplate.Stream(ctx, "prices", &c.prices, func(s State, p Price) (State, error) {
		s.Prices[p.Symbol] = p.Value
		return s, nil
	})
	s.Prices = c.currentPrices()
	return s, err
}
```

The app no longer writes its own code to reach all pages. In the example of the docs, this was a file with 58 lines.

A chat has rooms. The app adds `In` with the name of the room, and the rest stays the same:

```go
func (c *Chat) Mount(s State, ctx *livetemplate.Context) (State, error) {
	room := "room/" + ctx.GetString("room")
	err := livetemplate.Stream(ctx, "messages", c.messages.In(room), addMessage)
	if err != nil {
		return s, err // the user cannot see this room: status 403
	}
	s.Messages = c.load(room)
	return s, nil
}

// In the action that saves a message:
c.messages.In(room).Send(message)
```

`addMessage` is a function of the app. It leaves out a message that the list already has.

Core asks the rule that the app already has for `Subscribe`, the `TopicACL`. Without a rule, nobody gets into a room. If the user follows a link to a different room, the page leaves the old one.

A feed without a room, such as the prices, asks for no right, because a browser cannot name it. If only some users can see it, the app gives it a room with a fixed name.

There are two rules:

- **`Mount` loads the current data.** The events bring only what changes after it.
- **The function in `Stream` sets a value.** A page can get an event for a change that `Mount` already loaded. If the function adds to a value, it counts this change two times.

## If a page is too slow

An action of a user takes 2 seconds, and 2,000 events arrive in this time. If more than 256 events or 1 MB wait for one stream of a page, core forgets them. It then runs `Mount` again, so the page shows the current data. Without this limit, one page kept 103 MB in the trial.

Core counts the texts and the slices of an event. It does not count what is behind a pointer, because the app can change this data at the same time. For such events, only the limit of 256 works. If each one has 100 KB, a slow page can keep 25 MB.

The cost: old lines that only the events had are lost, for example the lines of a log. No other page waits, and `Send` does not wait.

## What can break

- **An app that uses `Stream` must change its code.** The old form with a channel goes away, so the old code does not compile. We found two such places: the example stream-ticker and the PocketBase module of lvt.
- **An app with state that comes only from events** must load it in `Mount`.
- **A feed is for one server.** With more servers, each one opens the source, or the app uses `Publish`.

## What M5g does not have

- **One query for many people.** After a change, 100 signed-in people who see the same list make 100 queries, as today. I measure this after M5. If one shared query saves less than 10% of the time of a push, I leave it out. In a live list of the PocketBase module, the pages of one user already share a query.
- **One stream for all rooms.** A page can follow some rooms by name, but not `room/*`. The app can send to a second feed for such a page.
- **Less memory for long lists.** Each viewer still has its own copy of the rows. No step of M5 changes this.

[Details for the build](details/m5g.md)
