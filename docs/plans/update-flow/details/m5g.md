# Plan: M5g, a feed for `Stream`

One `Feed` of the app serves all pages, and a page needs no goroutine for it. A feed can have rooms, and core checks the right to each one. A page that is too far behind loads its data again. M5g comes in [the release after M5](roadmap.md#the-release-after-m5). The owner's short page is [m5g.md](../m5g.md).

These words have one meaning in this plan:

- A **room** is a named part of a feed. A page that follows one room gets no event of a different one.
- The **loop** of a page runs its messages, one at a time.
- An **entry** is one place in the queue of a page. It says that events of a stream wait.
- The **mark** of a page is `pageReads.dirty`. `Changed` sets it, and the loop then runs `Mount` again.
- A page is **behind** if too many events of one stream wait.
- A **refresh** is a `Mount` that runs because of the mark.
- The **trial** is the test version of 2026-12-25, with an attack on it. Nobody built its corrections.

Each statement has a mark. (ran): a test or a measurement shows it. (read): only the code shows it. (open): nobody tested it.

## State

Done: the trial of the feed, the attack on it, the audit against the code of 2026-12-30, and Phase A on the branch `m5-feed`. Next: Phase B.

| Phase | What | Repos | Waits for | Status |
|---|---|---|---|---|
| A | The feed with its rooms, and the queue. No change for an app | core | nothing | ☑ |
| B | The new `Stream`, and the right to a room. The old `Stream` goes | core | A | ☐ |
| C | A source that opens, hangs or ends, for each room | core | B | ☐ |
| D | The PocketBase module, the example and the docs | lvt, docs | B. Not at the same time as the [Go types for PocketBase](m5i.md#pocketbase-with-go-types-after-m5), because both change `lvtpb/livelist.go` | ☐ |
| E | The attack, the speed and all suites | all | C, D | ☐ |

A can join the main line alone. B breaks the compile step of lvt and docs, so B and C stay on the branch `m5-feed`. The main line keeps the old `Stream` until B, C and D join it together.

## The audit of today's code

This is the result for the code on `m5-join`, 7e01af5d:

| Where | What it does today | What follows |
|---|---|---|
| The queue: `registry.go :: DispatchChan`, `EnqueueDispatchMerged`, `hold` | A Go channel with 16 places. If it is full, `hold` keeps one request for each action name, and a newer one moves to the end (read) | A sender cannot see the end of the queue, so decision 3 uses numbers. Requests of streams have no action name, so `hold` must compare the stream too. Else two streams replace the entry of each other |
| `internal/session/workers.go` | One worker runs the loop of a page at a time. `Wake` never waits (read) | `Send` needs no new code here. But the workers belong to one handler, and a feed can serve more. So `Open` runs in a goroutine of the feed |
| `stream.go :: startStreams` | The key alone decides. A refresh keeps the stream of a key, also if `Mount` asks for a different source (ran) | Decision 7 |
| The same | After a link from room 1 to room 2 with the keys `room1` and `room2`, both streams run (ran) | Decision 6. `page_topics.go` repaired the same fault for `Subscribe` on 2026-12-30 |
| `page_topics.go` | A topic belongs to its call of `Subscribe`. An error of `Mount` changes nothing (read) | `Stream` gets the same rule, the same list and the same check of the right |
| `reads.go :: due`, `failed` | The pause between two refreshes, a longer one after errors, and 30 s for a hidden page. It needs no call of `Reads` (read) | A page that is behind needs no code of its own for this |
| `run.go :: runMethod`, `takeWork` | An event is a turn with the cause `causeStream`, and can call `ResetField`. A stream of an action gives its number to its events (read) | Phase B keeps `from`, `Answers` and the call through `called` |
| `connection.go :: start` | Streams start after the first message goes out (read) | Decision 4 |

## Decisions

**The feed**

1. `Stream` gets a `*Feed` in place of a function that returns a channel. All pages get the same event, and `Send` never waits for a page.
   - because: a stream of today needs a goroutine and 5.3 KB more than a topic. With 1,000 viewers, its event took 8.1 to 10.0 ms, and a `Publish` 6.9 to 7.7 ms (ran). The trial had no goroutine (ran)
   - alternative: keep the function too | because: only the fastest way must be available (owner, 2026-12-25)
2. The events wait with the stream of the page, and not in its queue. Each stream has its own limit.
   - because: with one list for all streams of a page, a noisy feed removed 78 of 100 events of a quiet one (ran)
3. The queue gets an entry with the number of the last event that it can apply. A `Send` makes a new entry only if a different request came after the last one. Else it raises the number of the entry that waits.
   - because: in the trial, an event came before an older `Publish` (ran). With the number, an event can come later than a newer `Publish`, but never before an older one (open)
   - A Go channel does not show its end, so the connection counts its requests. A request counts after it is in the queue or in `hold`, and before the function returns. Entries of streams do not count. If a request counts two times, this is no fault, because it can only make one more entry
     - because: if it counts before, a `Send` of a different goroutine can put its entry in front of this `Publish`. A later event then goes into this entry (read)
   - `Send` reads the count before it puts an entry into the queue, and keeps it with the entry. The entry is the last one only while the count is the same
   - The loop takes an entry under the lock with which `Send` raises its number. Else an event can be lost
   - If the queue is full, `hold` keeps at most one entry for each stream. It compares the stream, so no stream needs a name in the queue
   - alternative: a new queue with a lock in place of the channel | because: it changes the way of each click and each `Publish`, for a gain that no test asks for
4. A page follows the feed at the moment of the call of `Stream`, and its events wait until the method ends. After an error of the method, the new streams end and the old ones stay.
   - because: a change between the call and the end of `Mount` is then not lost. The trial did this (ran)
   - If the app loads its data before it calls `Stream`, a change between the two is lost. So the feed keeps the time of its last `Send`. If this is after the start of `Mount`, the page gets the mark (open). An empty room goes away, so the feed keeps these times in a small table of a fixed size, by the hash of the room. Two rooms in one place cost at most one more `Mount`. This is only for a feed that the page did not follow before under this key. Else a busy feed makes `Mount` run without end
5. An entry applies all its events and makes one update. If the function of the app returns an error, the state stays as before this event, and the next event comes. | alternative: none considered

**Which stream a page has**

6. A call of `Stream` in `Mount` is an ask in `page_topics.go`, as a call of `Subscribe`. If the same call runs again with a different key or room, the old stream ends. A call that does not run changes nothing.
   - because: today, the stream of room 1 still runs on the page of room 2 (ran)
   - alternative: each stream ends that the new `Mount` did not ask for | because: an app can call `Stream` one time only, as with `Subscribe`
   - A stream is no subscription. A `Publish` to the name of a room does not reach the pages that only follow this room
7. For the same key, the new call decides. If the feed and the room are the same, nothing opens again, and only the function of the app is new. There is one exception: a refresh leaves a stream that an action started.
   - because: today, a refresh that asks for source B leaves the page at source A (ran)
   - because: in the trial, a page followed room A again after a burst in room B, which its action had chosen (ran)
   - A feed that `Mount` makes is new each time, so it opens again at each refresh. The mark after `Open` has the depth of its `Mount` plus one, and stops after `maxRefreshes`, which is three (open). Today only `Changed` looks at this limit. The log names the stream, and the docs say that a feed belongs to the controller

**A page that is behind**

8. A page is behind with more than 256 events or 1 MB for one stream. Core forgets them, writes one warning with the key, and gives the page the mark.
   - because: one stuck page kept 103 MB in the trial (ran). The two limits were decided on 2026-12-30, and no test measured them
   - The events that the loop applies now do not count. One event always has room, also if it is larger than 1 MB
   - `Send` measures an event one time: the size of its type, its texts and its slices. It reads nothing behind a pointer or inside a slice
     - because: the app can change this memory under its own lock. If core reads it, the app gets a data race that core made
     - The cost: core does not see a large value behind a pointer. The limit of 256 events still holds, and all pages have the same event
   - alternative: the source waits, as today | because: one slow page then stops all others
9. From this moment until the next `Mount` starts, the stream takes no events. Later events wait as usual.
   - because: this `Mount` reads the data after each forgotten event. A page that is stuck for an hour then keeps nothing more (open)
   - If this `Mount` fails, core tries again with the pauses of `due`, and the stream goes on with new events

**The source**

10. `Open` is optional, for a source that must know when somebody listens. It gets the name of the room, or "". It runs outside `Mount`, in one goroutine for each room that opens. In decisions 11 and 12, each room is a feed of its own. The pages work in this time.
    - because: in the trial it ran in `Mount`, and a source that hung stopped 5 of 5 pages (ran)
    - After it opened, each page that already followed the feed gets the mark. So `Mount` reads what came before
11. If `Open` fails, or the source reports its end, core opens it again, as long as a page follows the feed. The pauses go from 100 ms to 30 s, as in `reads.go`.
    - because: in the trial, a source that ended never opened again (ran)
12. After the last page leaves, core calls `stop`. If the source is still opening, `stop` runs directly after it. | alternative: none considered
13. A feed is for one server | alternative: send it through Redis | because: `Publish` does this

**Rooms**

14. A feed has rooms: `c.messages.In("room/" + id)`. `Stream` and `Send` take a room as they take a feed. An event for a room reaches only the pages of this room, and its cost depends only on these pages.
    - because: for one event in one of 1,000 rooms, a filter in the app took 12.7 ms, and one feed for each room took 12 microseconds (ran)
    - `c.messages.Send` and `c.messages.In(room).Send` never reach the pages of each other. So a forgotten `In` shows nothing, and never the events of a different room
    - alternative: the app has a map of feeds | because: the app then fills it, cleans it and checks the right itself
    - alternative: the key of `Stream` is the room, and `Send(room, event)` | because: it saves the name `In`. But then each stream asks for a right, also one with public prices or a list of lvtpb, and the default answer is no
    - In Phoenix, a page subscribes to a [topic](https://phoenix-pubsub.hexdocs.pm/Phoenix.PubSub.html) by its name. The docs have no check of the right and no step that leaves the old topic after a link, so the app does both
15. The name of a room is the name of a topic. Core asks what it asks for `Subscribe`, in `mayRead`: the grammar, the own `SelfTopic`, and then `TopicACL`. Without a rule, the answer is no.
    - because: the name can come from the browser. A room without a check is then open to each user
    - `Stream` returns the error, also without a WebSocket. If `Mount` returns it, the browser gets the status 403
    - Core asks again at each call. If the answer is now no, the page loses the stream at once, and its subscriptions with this name too. This is so also if the app ignores the error. A check that failed for a different reason takes nothing away
    - Two feeds with a room of the same name have one right | alternative: the check gets the feed too | because: the name says what the page reads, and `TopicACL` of today stays. An app with two rights uses two names, such as `chat/7` and `audit/7`
16. A room with an empty name or with `*` is an error, and never the feed without a room.
    - because: a name from the browser can be empty
    - alternative: `room/*` follows all rooms | because: nobody needs it now. The app can send to a second feed for such a page
17. A feed without a room asks for no right, because a browser cannot name it. Only the code of the app has the value. If it needs a right, the app gives it a room with a fixed name: `c.audit.In("audit")`.
18. A feed forgets a room when its last page leaves. A `Send` to a room without a page keeps nothing but its time (decision 4, Phase B). | alternative: none considered

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `internal/session/feed.go` new, `internal/session/registry.go` | 2, 3, 8, 9, 14, 18 |
| core | `stream.go`, `context.go`, `connection.go`, `run.go`, `reads.go`, `page_topics.go`, `topic_runtime.go`, `topic_context.go` | 1, 4 to 9, 15, 16 |
| core | `feed.go` new | 1, 8, 10 to 14, 16, 17 |
| core | `stream_example_test.go`, `e2e/connmem/server.go`, and 16 more test files that call `Stream` with a channel | 1 |
| core | `docs/references/server-actions.md`, `docs/references/controller-pattern.md`, `docs/design/CODE_STRUCTURE.md`, `CHANGELOG.md` | 1, 4, 7, 8, 13 to 17 |
| lvt | `lvtpb/live.go`, `lvtpb/livelist.go`, `e2e/user_edits_app_test.go` | 1, 7 |
| docs | `examples/stream-ticker`, `content/recipes/server-push.md`, `content/reference/server-actions.md`, `e2e/recipe_stream_remount_test.go` | 1, 4, 14 to 17 |

## Assumptions to verify before building

- `stream.go`, `registry.go`, `reads.go`, `page_topics.go` and `run.go` did not change after 7e01af5d. If they did, the audit runs again for this file.
- A mark for a page that never calls `Reads` runs `Mount` one time, with the pauses of `due` (read).
- `runtime.Callers` finds the same places for the generic `Stream` as for `Subscribe` (open). Phase B looks at this first.
- The list of lvtpb that the pages of one user share can hold one feed. Then no page makes a feed in `Mount` (read, `livelist.go :: join`).

## Phases

Each phase ends with a line "Learn" for surprises.

### Phase A: the feed and the queue

- Audit: the trial does not take a room, and its patch is on an old commit. `TestAtk_Overtake` already failed on it (ran). So its rule for the queue comes back as a planted fault.
- Implementation: decisions 2, 3, 8, 9, 14 and 18 in `internal/session`, with a counter in each function that puts a request into the queue. No function for apps changes. The right to a room is not here, but in Phase B.
- Each room has its own lock. A `Send` holds it until each page of the room has the event, so all pages have one order, and a large room does not stop a small one.
- [x] `/simplify` on the diff, in one pass by one agent.
- [x] `TestFeedOrder`: four goroutines each make 1,000 random calls of `Publish` and `Send`, with a short and with a full queue. For each goroutine, no event comes before an older `Publish` that arrived. The events of a feed keep their order, and none is lost. With `-race`.
- [x] The tests find three planted faults. A hook between two steps, as `afterHeldSend`, makes this certain (`TestFeedSteps`, `TestFeedOrder`). 19 more planted faults are found too.
  - A request counts before it is in the queue
  - The loop takes an entry without the lock
  - An event always goes into the entry that waits, as in the trial
- [x] `TestFeedTwoStreams`, `TestFeedTwoStreamsHeld`: two streams of a page with a full queue. A noisy feed takes no event away from a quiet one.
- [x] `TestFeedBehind`: 256 events wait and all come. With 257, or with 1 MB and one byte, all go, and the page gets one mark. After 1 million more events, the page keeps no event.
- [x] `TestFeedRooms`: an event for a room reaches each of its pages and no other page. The same for the feed without a room. Two feeds with one name of a room stay apart.
- [x] `TestFeedManySends`: 8 goroutines send while 100 pages come and go in 10 rooms, with `-race`. `TestFeedEmptyRoom`: a page comes while the last one leaves. A page gets each event that was sent while it followed. No page and no room stays in the feed.
- [x] One event for one of 1,000 rooms costs the same as with one room, in turns with a control (`BenchmarkFeed`). Each time is from the source to the loop of the page, without the work of the app:

  | 1,000 open pages | An event | A `Publish` |
  |---|---|---|
  | All follow one room | 1.52 ms, 1,003 allocations | 1.67 ms, 1,025 |
  | One page follows one room | 1.54 microseconds, 2 | 2.16 microseconds, 4 |
  | 1,000 rooms with one page each | 1.62 microseconds, 2 | 2.28 microseconds, 4 |

  The last two lines are equal within the noise, which is up to 8%.
- [x] A `Publish` is not slower than before and needs no more memory, in turns with a control. The full way to 1 and up to 10,000 pages is equal within the noise. The counter costs 6 ns for each request in the queue.
- [x] A stream needs 113 bytes for each page in one room (`BenchmarkFeedMemory`). With a room for each page it needs 219 bytes. A topic needs 256 and 334. Phase B adds the function of the app and the place in the list of `page_topics.go`.
- Learn:
  - The numbers of the entries give the order, so the queue stays a Go channel.
  - Nobody read the kind of a request, so it is gone. The entry of a stream took its place, and a request and a connection are as large as before.
  - `Send` must not read behind a pointer (decision 8). The first plan said the opposite.
  - A feed does not see that a connection closes. So Phase B needs a mark in `pageTopics` that the page is closed, before it calls `Leave`. Else a late `Stream` leaves a page in the feed.
  - `Connection.Reload` is the way to the mark of a page. Nobody sets it yet, so Phase B does.
  - In a full queue, the entries of streams count for the 64 places of `EnqueueDispatch`. A page with 64 streams that all wait can lose a `Publish` there. Phase B must keep the two apart.

### Phase B: the new `Stream`

- Audit: list each test that calls the old `Stream`, and what it proves. No proof goes away. The trial removed one: a page closes, and a different one still gets events.
- Implementation: decisions 1, 4 to 7 and 14 to 17. The table of times of decision 4 goes into `internal/session/feed.go`. `runStream`, `runningStream`, `errStreamSuperseded` and the wait of a stream in `EnqueueDispatchWait` go away.
- [ ] `/simplify` on the diff.
- [ ] `TestStreamFollowsLink`: after a link from room 1 to room 2 with two keys, the page gets no event of room 1. It fails on the `Stream` of today. Also with one key and two rooms, with one key and two feeds, and after a `Mount` with an error, which changes nothing.
- [ ] `TestStreamRight`: `TopicACL` refuses a room. The answer to the first request is 403, and a page with a WebSocket gets `topic_forbidden` and no event. Also without a rule, and with the `SelfTopic` of a different user.
- [ ] `TestStreamLostRight`: the right ends, and `Mount` runs again. The page gets no more events of the room, also if the app ignores the error, and also no `Publish` with this name. A check with a different fault takes nothing away.
- [ ] `TestStreamRoomName`: with an empty name or `*`, `Stream` returns an error, and the page does not follow the feed. A `Publish` to the name of a room does not reach a page that only has the stream.
- [ ] `TestStreamRefresh`, three cases: `Mount` asks for a different feed and gets it, which fails on the `Stream` of today. `Mount` asks for the same feed, and nothing opens again. An action chose a feed, and it stays after a burst (from `TestAtk_BurstSwitchesFeedBack`).
- [ ] `TestStreamNoGap`: a change comes before `Mount` reads, after it, and between the load and a late call of `Stream`. Each page shows the last value. Also in a room that had no page until then. With a busy feed and a late call, `Mount` runs at most two times for a new page.
- [ ] `TestStreamSlowAction`: an action takes 1.5 seconds while 2,000 events arrive. The page then shows the current data, `Mount` ran at most two more times, and the log has one warning.
- [ ] `TestStreamAfterClose`: a call with a kept `ctx` after the page closed or after a sign-out leaves no page in the feed.
- [ ] These tests of today pass on the new `Stream`: `ResetField`, the number of an action, a panic, `Async` beside a stream, and `EndSession`.
- [ ] `TestStreamInChrome`: three tabs. The events change a list that starts empty, one directly in `<body>`, and one beside a heading. Typed text stays.
- Learn:

### Phase C: a source that opens

- Audit: the programs of the attack print their results and check nothing. Give each one a check first.
- Implementation: decisions 10 to 12.
- [ ] `/simplify` on the diff.
- [ ] `TestFeedOpenRooms`: each room opens one time with its name, and ends alone. A room that hangs does not stop a different one.
- [ ] `TestFeedOpen`, from the attack: a source that needs 2 seconds, hangs, fails, panics or ends. All pages answer a click in less than 100 ms, and a source that ended opens again.
- [ ] `TestFeedOpenGap`: a change before the source opened shows on the page after it.
- [ ] `TestFeedLastPageLeaves`: `stop` runs one time, also if the last page leaves while the source opens. No goroutine stays.
- [ ] `TestFeedMadeInMount`: `Mount` runs at most four times, and the page then works.
- Learn:

### Phase D: lvt and docs

- Audit: read `live.go` and `livelist.go` again. The Go types for PocketBase change them, if they come out first. Find the goroutine and the channel of each page that go away.
- Implementation: a feed in the shared list of lvtpb, stream-ticker with a feed, and the pages of the docs.
- [ ] `/simplify` on the diff.
- [ ] The browser tests of lvtpb and stream-ticker pass. One page closes, and a second one still gets events.
- [ ] A change between the first read of a list and its registration shows on the page (`TestLive_ChangeBeforeRegisterIsRead`).
- [ ] One change of a plain list in lvtpb is not slower with 100 viewers, in turns with a control. In the trial it was slower in 3 of 3 rounds.
- [ ] The docs show a feed, a chat with rooms and its `TopicACL`, and say that `Mount` loads the current data. They show no filter in the function of `Stream`.
- Learn:

### Phase E: the attack and the end

- [ ] `/simplify` on the full diff.
- [ ] An agent that did not write the code attacks it. It looks at the order, at two handlers with one feed, and at memory without a limit. It also looks for a page that follows a wrong feed or room, or a room without a right.
- [ ] One event for one of 1,000 rooms with one page each needs no more time than a `Publish` to this room.
- [ ] An event needs no more time and allocations than a `Publish`, in turns with a control. This is so with 1, 100 and 1,000 viewers, on 1 and on 8 processors.
- [ ] An event with 1,000 viewers and 20 rows is not slower than with the old `Stream`, on 8 processors. In the trial it was 22% slower, and most of this came from a different patch.
- [ ] An idle stream has no goroutine and needs at most 200 bytes, with one shared feed. The trial needed 145.
- [ ] The suites of core, client, lvt, docs, handcar and tinkerdown pass, with the browser tests.
- [ ] The changelog names the new `Stream` and both rules of the short page.
- Learn:

## Constraints

- `Send` never waits for a page, a browser or `Open`.
- No lock of a feed is held while code of the app runs. This is so also for `TopicACL` and for the handler of the log.
- A click, a `Publish` and an `Async` keep their code and their speed.
- No option for the limits, and no second way to follow a source.

## Known gaps

- **A filter in the function of `Stream`.** Core cannot see that an app follows a feed without a room and then ignores most events. This is slow, but the docs show only rooms (decision 14).
- **One query for different users** is not in M5. The first step is a measurement: the queries after one `Changed` with 100 signed-in users on one list. If they need less than 10% of the push, nobody builds it.
- **Shared lists** left M5. The [roadmap](roadmap.md#after-m5-core-runs-the-page-itself) has the reason and the way back.

## Contract

```go
type Feed[E any] struct {
	// Open is optional. room is "" for a feed without a room. ended reports that the source is over.
	Open func(room string, send func(E), ended func(error)) (stop func(), err error)
}

func (f *Feed[E]) In(room string) *Feed[E]

func (f *Feed[E]) Send(event E)

func Stream[S, E any](ctx *Context, key string, feed *Feed[E], apply func(S, E) (S, error)) error
```

- The zero value of a `Feed` is ready.
- `apply` sets a value or compares a version, because `Mount` can have read the change before.
- `apply` does not change what an event points to, because all pages have the same event.
- Without a WebSocket, `Stream` only checks the right to the room.
- `In` of a room gives a room of the same feed, so `f.In("a").In("b")` is `f.In("b")`.

Defaults: 256 events, 1 MB, and pauses from 100 ms to 30 s.

## Risks to act on

- **High: a page gets the events of a room that the user left, or that he must not see.** The first one occurs today. Act: decisions 6 and 15, `TestStreamFollowsLink`, `TestStreamRight`, `TestStreamLostRight`, and the attack of Phase E.
- **Medium: an app has a source with only events, and a slow page misses some.** Act: the log names the stream, and the docs say that `Mount` loads the current data.
- **Medium: the numbers of the entries have a race.** Act: `TestFeedOrder` and `TestFeedSteps` with `-race`. Phase A has both, and they find the planted faults.

## Sources

The trial and the attack are in the owner's cache folder `livetemplate-m5/one-path`: `news.md`, `news-attack.md`, and their patches and tests.
