# Plan: M5g, a feed for `Stream`

One `Feed` of the app serves all pages, and a page needs no goroutine for it. A page that is too far behind loads its data again. The owner's short page is [m5g.md](../m5g.md).

These words have one meaning in this plan:

- The **loop** of a page runs its messages, one at a time.
- An **entry** is one place in the queue of a page. It says that events of a stream wait.
- The **mark** of a page is `pageReads.dirty`. `Changed` sets it, and the loop then runs `Mount` again.
- A page is **behind** if too many events of one stream wait.
- A **refresh** is a `Mount` that runs because of the mark.
- The **trial** is the test version of 2026-12-25, with an attack on it. Nobody built its corrections.

Each statement has a mark. (ran): a test or a measurement shows it. (read): only the code shows it. (open): nobody tested it.

## State

Done: the trial of the feed, the attack on it, and the audit against the code of 2026-12-30. No code is on a branch. Next: Phase A.

| Phase | What | Repos | Waits for | Status |
|---|---|---|---|---|
| A | The feed and the queue, without a change for the app | core, new files | nothing | ☐ |
| B | The new `Stream`. The old one goes | core | A | ☐ |
| C | A source that opens, hangs or ends | core | B | ☐ |
| D | The PocketBase module, the example and the docs | lvt, docs | B, and the end of the store work of [M5i](m5i.md) in lvt | ☐ |
| E | The attack, the speed and all suites | all | C, D | ☐ |

B breaks the compile step of lvt and docs. So core, lvt and docs join the main line together, after D.

## The audit of today's code

This is the result for the code on `m5-join`, 7e01af5d:

| Where | What it does today | What follows |
|---|---|---|
| The queue: `registry.go :: DispatchChan`, `EnqueueDispatchMerged`, `hold` | A Go channel with 16 places. If it is full, `hold` keeps one request for each action name, and a newer one moves to the end (read) | A sender cannot see the end of the queue, so decision 3 uses numbers. Requests of streams have no action name today, so each stream needs its own. Else two streams replace the entry of each other |
| `internal/session/workers.go` | One worker runs the loop of a page at a time. `Wake` never waits (read) | `Send` needs no new code here. But the workers belong to one handler, and a feed can serve more. So `Open` runs in a goroutine of the feed |
| `stream.go :: startStreams` | The key alone decides. A refresh keeps the stream of a key, also if `Mount` asks for a different source (ran) | Decision 7 |
| The same | After a link from room 1 to room 2 with the keys `room1` and `room2`, both streams run (ran) | Decision 6. `page_topics.go` repaired the same fault for `Subscribe` on 2026-12-30 |
| `page_topics.go` | A topic belongs to its call of `Subscribe`. An error of `Mount` changes nothing (read) | `Stream` gets the same rule and the same code |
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
   - A Go channel does not show its end, so the connection counts its requests. A request counts after it is in the queue or in `hold`, and before the function returns. Entries of streams do not count
     - because: if it counts before, a `Send` of a different goroutine can put its entry in front of this `Publish`. A later event then goes into this entry (read)
   - `Send` reads the count before it puts an entry into the queue, and keeps it with the entry. The entry is the last one only while the count is the same
   - The loop takes an entry under the lock with which `Send` raises its number. Else an event can be lost
   - The entry goes through `EnqueueDispatchMerged`, with one reserved action name for each stream. So a full queue holds at most one entry for each stream
   - alternative: a new queue with a lock in place of the channel | because: it changes the way of each click and each `Publish`, for a gain that no test asks for
4. A page follows the feed at the moment of the call of `Stream`, and its events wait until the method ends. After an error of the method, the new streams end and the old ones stay.
   - because: a change between the call and the end of `Mount` is then not lost. The trial did this (ran)
   - If the app loads its data before it calls `Stream`, a change between the two is lost. So the feed keeps the time of its last `Send`. If this is after the start of `Mount`, the page gets the mark (open). This is only for a feed that the page did not follow before under this key. Else a busy feed makes `Mount` run without end
5. An entry applies all its events and makes one update. If the function of the app returns an error, the state stays as before this event, and the next event comes. | alternative: none considered

**Which stream a page has**

6. A call of `Stream` in `Mount` has the rule of a call of `Subscribe` in `page_topics.go`. If the same call runs again with a different key, the old stream ends. A call that does not run changes nothing.
   - because: today, the stream of room 1 still runs on the page of room 2 (ran)
   - alternative: each stream ends that the new `Mount` did not ask for | because: an app can call `Stream` one time only, as with `Subscribe`
7. For the same key, the new call decides. If the feed is the same, nothing opens again, and only the function of the app is new. There is one exception: a refresh leaves a stream that an action started.
   - because: today, a refresh that asks for source B leaves the page at source A (ran)
   - because: in the trial, a page followed room A again after a burst in room B, which its action had chosen (ran)
   - A feed that `Mount` makes is new each time, so it opens again at each refresh. The mark after `Open` has the depth of its `Mount` plus one, and stops after `maxRefreshes`, which is three (open). Today only `Changed` looks at this limit. The log names the stream, and the docs say that a feed belongs to the controller

**A page that is behind**

8. A page is behind with more than 256 events or 1 MB for one stream. Core forgets them, writes one warning with the key, and gives the page the mark.
   - because: one stuck page kept 103 MB in the trial (ran). The two limits were decided on 2026-12-30, and no test measured them
   - The events that the loop applies now do not count. One event always has room, also if it is larger than 1 MB
   - `Send` measures an event one time: the size of its type, its texts and its slices, also behind pointers
   - alternative: the source waits, as today | because: one slow page then stops all others
9. From this moment until the next `Mount` starts, the stream takes no events. Later events wait as usual.
   - because: this `Mount` reads the data after each forgotten event. A page that is stuck for an hour then keeps nothing more (open)
   - If this `Mount` fails, core tries again with the pauses of `due`, and the stream goes on with new events

**The source**

10. `Open` is optional, for a source that must know when somebody listens. It runs outside `Mount`, in one goroutine for each feed that opens. The pages work in this time.
    - because: in the trial it ran in `Mount`, and a source that hung stopped 5 of 5 pages (ran)
    - After it opened, each page that already followed the feed gets the mark. So `Mount` reads what came before
11. If `Open` fails, or the source reports its end, core opens it again, as long as a page follows the feed. The pauses go from 100 ms to 30 s, as in `reads.go`.
    - because: in the trial, a source that ended never opened again (ran)
12. After the last page leaves, core calls `stop`. If the source is still opening, `stop` runs directly after it. | alternative: none considered
13. A feed is for one server | alternative: send it through Redis | because: `Publish` does this

## Files to modify

| Repo | Files | Decisions |
|---|---|---|
| core | `internal/session/feed.go` new, `internal/session/registry.go` | 2, 3, 8, 9 |
| core | `stream.go`, `context.go`, `connection.go`, `run.go`, `reads.go`, `page_topics.go`, `topic_runtime.go` | 1, 4 to 9 |
| core | `feed.go` new | 1, 8, 10 to 13 |
| core | `stream_example_test.go`, `e2e/connmem/server.go`, and 16 more test files that call `Stream` with a channel | 1 |
| core | `docs/references/server-actions.md`, `docs/references/controller-pattern.md`, `docs/design/CODE_STRUCTURE.md`, `CHANGELOG.md` | 1, 4, 7, 8, 13 |
| lvt | `lvtpb/live.go`, `lvtpb/livelist.go`, `e2e/user_edits_app_test.go` | 1, 7 |
| docs | `examples/stream-ticker`, `content/recipes/server-push.md`, `content/reference/server-actions.md`, `e2e/recipe_stream_remount_test.go` | 1, 4 |

## Assumptions to verify before building

- `stream.go`, `registry.go`, `reads.go`, `page_topics.go` and `run.go` did not change after 7e01af5d. If they did, the audit runs again for this file.
- A mark for a page that never calls `Reads` runs `Mount` one time, with the pauses of `due` (read).
- The list of lvtpb that the pages of one user share can hold one feed. Then no page makes a feed in `Mount` (read, `livelist.go :: join`).

## Phases

Each phase ends with a line "Learn" for surprises.

### Phase A: the feed and the queue

- Audit: write `TestFeedOrder` first, and run it on the trial. It must fail there.
- Implementation: decisions 2, 3, 8 and 9 in `internal/session`, with a counter in each function that puts a request into the queue. No function for apps changes.
- [ ] `/simplify` on the diff.
- [ ] `TestFeedOrder`: four goroutines each make 1,000 random calls of `Publish` and `Send`, with a short and with a full queue. For each goroutine, no event comes before an older `Publish` that arrived. The events of a feed keep their order, and none is lost. With `-race`.
- [ ] The test finds two planted faults: a request counts before it is in the queue, and the loop takes an entry without the lock. A hook between the two steps, as `afterHeldSend`, makes this certain.
- [ ] `TestFeedTwoStreams`: two streams of a page with a full queue. A noisy feed takes no event away from a quiet one.
- [ ] `TestFeedBehind`: 256 events wait and all come. With 257, or with 1 MB and one byte, all go, and the page gets one mark. After 1 million more events, the page keeps no event.
- [ ] `TestFeedManySends`: 8 goroutines send while 100 pages come and go, with `-race`. No page stays in the feed.
- [ ] A click and a `Publish` are not slower than before, in turns with a control.
- Learn:

### Phase B: the new `Stream`

- Audit: list each test that calls the old `Stream`, and what it proves. No proof goes away. The trial removed one: a page closes, and a different one still gets events.
- Implementation: decisions 1 and 4 to 7. `runStream`, `runningStream`, `errStreamSuperseded` and the wait of a stream in `EnqueueDispatchWait` go away.
- [ ] `/simplify` on the diff.
- [ ] `TestStreamFollowsLink`: after a link from room 1 to room 2 with two keys, the page gets no event of room 1. Also with one key and two feeds, and after a `Mount` with an error, which changes nothing.
- [ ] `TestStreamRefresh`, three cases: `Mount` asks for a different feed and gets it. `Mount` asks for the same feed, and nothing opens again. An action chose a feed, and it stays after a burst (from `TestAtk_BurstSwitchesFeedBack`).
- [ ] `TestStreamNoGap`: a change comes before `Mount` reads, after it, and between the load and a late call of `Stream`. Each page shows the last value. With a busy feed and a late call, `Mount` runs at most two times for a new page.
- [ ] `TestStreamSlowAction`: an action takes 1.5 seconds while 2,000 events arrive. The page then shows the current data, `Mount` ran at most two more times, and the log has one warning.
- [ ] `TestStreamAfterClose`: a call with a kept `ctx` after the page closed or after a sign-out leaves no page in the feed.
- [ ] These tests of today pass on the new `Stream`: `ResetField`, the number of an action, a panic, `Async` beside a stream, and `EndSession`.
- [ ] `TestStreamInChrome`: three tabs. The events change a list that starts empty, one directly in `<body>`, and one beside a heading. Typed text stays.
- Learn:

### Phase C: a source that opens

- Audit: the programs of the attack print their results and check nothing. Give each one a check first.
- Implementation: decisions 10 to 12.
- [ ] `/simplify` on the diff.
- [ ] `TestFeedOpen`, from the attack: a source that needs 2 seconds, hangs, fails, panics or ends. All pages answer a click in less than 100 ms, and a source that ended opens again.
- [ ] `TestFeedOpenGap`: a change before the source opened shows on the page after it.
- [ ] `TestFeedLastPageLeaves`: `stop` runs one time, also if the last page leaves while the source opens. No goroutine stays.
- [ ] `TestFeedMadeInMount`: `Mount` runs at most four times, and the page then works.
- Learn:

### Phase D: lvt and docs

- Audit: read `live.go` and `livelist.go` after the store work joined. Find the goroutine and the channel of each page that go away.
- Implementation: a feed in the shared list of lvtpb, stream-ticker with a feed, and the pages of the docs.
- [ ] `/simplify` on the diff.
- [ ] The browser tests of lvtpb and stream-ticker pass. One page closes, and a second one still gets events.
- [ ] A change between the first read of a list and its registration shows on the page (`TestLive_ChangeBeforeRegisterIsRead`).
- [ ] One change of a plain list in lvtpb is not slower with 100 viewers, in turns with a control. In the trial it was slower in 3 of 3 rounds.
- [ ] The docs show a feed, say that `Mount` loads the current data, and show `Subscribe` with `Publish` for rooms.
- Learn:

### Phase E: the attack and the end

- [ ] `/simplify` on the full diff.
- [ ] An agent that did not write the code attacks it: the order, a page that follows the wrong feed, memory without a limit, and two handlers with one feed.
- [ ] An event needs no more time and allocations than a `Publish`, in turns with a control. This is so with 1, 100 and 1,000 viewers, on 1 and on 8 processors.
- [ ] An event with 1,000 viewers and 20 rows is not slower than with the old `Stream`, on 8 processors. In the trial it was 22% slower, and most of this came from a different patch.
- [ ] An idle stream has no goroutine and needs at most 200 bytes, with one shared feed. The trial needed 145.
- [ ] The suites of core, client, lvt, docs, handcar and tinkerdown pass, with the browser tests.
- [ ] The changelog names the new `Stream` and both rules of the short page.
- Learn:

## Constraints

- `Send` never waits for a page, a browser or `Open`.
- No lock of a feed is held while code of the app runs.
- A click, a `Publish` and an `Async` keep their code and their speed.
- No option for the limits, and no second way to follow a source.

## Known gaps

- **Rooms.** The trial had none. An app uses `Subscribe` and `Publish`, or one feed for each room in a map of its own. A map took 12 microseconds for one event, `Publish` 11, and a filter in one feed 12.7 ms (ran). The app must check the right to a feed itself, because `Stream` asks no `TopicACL`. The docs of Phase D say both.
- **One query for different users** is not in M5. The first step is a measurement: the queries after one `Changed` with 100 signed-in users on one list. If they need less than 10% of the push, nobody builds it.
- **Shared lists** left M5. The [roadmap](roadmap.md#after-m5-core-runs-the-page-itself) has the reason and the way back.

## Contract

```go
type Feed[E any] struct {
	// Open is optional. ended reports that the source is over.
	Open func(send func(E), ended func(error)) (stop func(), err error)
}

func (f *Feed[E]) Send(event E)

func Stream[S, E any](ctx *Context, key string, feed *Feed[E], apply func(S, E) (S, error))
```

- The zero value of a `Feed` is ready.
- `apply` sets a value or compares a version, because `Mount` can have read the change before.
- `apply` does not change what an event points to, because all pages have the same event.
- Without a WebSocket, `Stream` does nothing.

Defaults: 256 events, 1 MB, and pauses from 100 ms to 30 s.

## Risks to act on

- **High: a page gets the events of a room that the user left.** This occurs today. Act: decision 6, `TestStreamFollowsLink`, and the attack of Phase E.
- **Medium: an app has a source with only events, and a slow page misses some.** Act: the log names the stream, and the docs say that `Mount` loads the current data.
- **Medium: the numbers of the entries have a race.** Act: `TestFeedOrder` with `-race` comes before the code. If the numbers cannot give this order, the audit of Phase A looks at the queue with a lock.

## Sources

The trial and the attack are in the owner's cache folder `livetemplate-m5/one-path`: `news.md`, `news-attack.md`, and their patches and tests.
