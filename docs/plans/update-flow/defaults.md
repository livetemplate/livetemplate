# Good defaults: the traps of LiveView, and what LiveTemplate does

A developer must not need to know a trap to get a fast and safe app. The owner made this rule on 2026-12-27. Phoenix LiveView is a similar library for Elixir, and its developers learned many such traps in production. This page lists them. Each line has an answer in LiveTemplate, or a step that makes one.

These words have one meaning on this page:

- `Mount` is the method of your app that loads the data of a page.
- The state is the data that your app keeps for one open page.
- A viewer is one person with one open page.
- `Publish` tells other open pages that something changed.

I read the articles and our code for this list. "Measured" marks what I tested. The other answers are from the code, the docs and the plans.

## Memory

| Trap | What a LiveView developer does | LiveTemplate | Step |
|---|---|---|---|
| Each viewer keeps a full copy of a long list | Uses `stream` in place of a normal list | Core keeps only keys and hashes of most lists. **The rows in the state stay in full**: 1,000 rows need 184 KB for each viewer | Open, not in M5. A trial that shared the rows made each push slower for pages that gain nothing |
| A list grows with each "Load more" | Uses `stream` with a limit | **The rows stay in the state** | Open, not in M5 |
| A large text stays in memory after it was shown | Uses `temporary_assigns` | Core keeps a hash of it. The text in the state stays, once for all pages if the app shares it | Built in M5b, Phase F |
| An idle page needs memory | Sets `hibernate_after` | Measured: 22 KB for a page with 20 rows. In v0.39.12 it was 74 KB | Built in M5b, Phase F |
| Memory stays high after many updates | Sets `fullsweep_after`, or starts the garbage collector by hand | Measured: a page keeps 0.8 KB more after 100 updates, and 10,000 updates do not make it larger. Go frees the rest after about 2 minutes | Nothing to do |
| A laptop closes, and its page stays on the server | Relies on a timeout | **Core does not find this by itself.** The page stays for 1 to 16 minutes, and longer behind a proxy that does not test its connections. After M5d, core closes it after about 3 minutes | M5d, Phase D |
| Work in the background holds old data | Copies single values before the work | Core gives `Async` no state, and a test checks it. A function of the app can still hold it | Built in M5b, Phase F |
| The program does not know the memory limit of its container | Sets many options of the Elixir runtime | **An app from lvt gets a limit in Kubernetes, but Go does not know it** | After M5, in the [release after it](roadmap.md#the-release-after-m5) |

## Speed

| Trap | What a LiveView developer does | LiveTemplate | Step |
|---|---|---|---|
| `Mount` runs two times, so a slow query runs two times | Asks `connected?` before each query | **The same trap** for a fast query. A slow query in `Async` runs one time | Open, not in M5 (owner, 2026-12-27) |
| A slow query holds the first page | Uses `assign_async` | The app puts the query into `Async` in `Mount`. The page shows at once, and the data comes as an update. On plain `http`, the page waits ([M5h](details/m5h.md), decision 11). Without `Async` the query still holds the page, and the tool marks a `Mount` over 100 ms | Done: `TestAsyncInMount`, and `TestSlowPage` in Chrome |
| After one change, each viewer runs the same query | Adds a cache, and must clear it at each change | **The same trap**, if `Mount` or the method after `Publish` reads the database. Only in a live list of the PocketBase module, the open pages of one user share the query | Done for live lists: `TestLiveList_PagesShareOneRead`. For `Mount` with PocketBase: the [release of lvt after M5](details/m5i.md#pocketbase-with-go-types-after-m5). For different users, a measurement comes first ([M5g](details/m5g.md#known-gaps)) |
| After a restart of the server, all viewers load at the same moment | Sets `drainer`, and changes the wait times | The client waits at most 1 second, a time of chance. With a PubSub broadcaster, the server closes 100 pages or more in groups. With one server, all pages load at the same moment, within 1 second | M5d for the client. The server is done: `TestShutdownInGroups` |
| A small mistake in the template sends too much | Follows rules for the use of `assigns` | No rules, because core compares the results. The price: each update runs the whole template | [After M5](roadmap.md#after-m5-core-runs-the-page-itself): in a trial, core ran the page itself, and an update was 2.8 to 6 times faster |
| One changed row sends the whole list | Gives each row a component or a `:key` | Only the changed values go. An `id` or `data-key` makes it cheaper, but it is not necessary | Done |
| Each letter in a field sends a message | Adds `phx-debounce` | The client waits by default | Done |

## Correct and safe

| Trap | What a LiveView developer does | LiveTemplate | Step |
|---|---|---|---|
| Typed text goes away after a break | Gives each form an `id` and a `phx-change` | The text stays, if its field is still on the page | M4b and M5d |
| Data of the page goes away after a break | Moves it to the address, to the database or to a library | **The same trap.** Today, only fields with an `lvt` tag stay. After M5i, only what is in the address or in the database stays | Open in M5. In the [release after M5](roadmap.md#the-release-after-m5), the page goes on if `Mount` gives the same data as before (owner, 2026-12-30) |
| `subscribe` runs two times | Asks `connected?` first | No check is necessary. A refused topic at the first page load gives "Forbidden" with the status 403 | Done: `TestRefusedTopic`, and `TestRefusedTopicAfterABreak` in Chrome |
| The page and the connection check the user in two places | Writes the check two times | One `Authenticator` is for both | Done |
| After a sign-out, other tabs stay open | Sets `live_socket_id` and sends a message | `ctx.EndSession()` closes them. **The sign-out of the PocketBase module does not call it yet** | M5b, and M5k for this module |
| A person sends an action without a button for it | Checks the rights in each method | `WithActionGuard` checks all actions in one place. **No warning reminds a developer who forgets it**, but the page of `WithInspect` lists each action and says if there is a guard | Built in M5h, Phase D |
| Rows appear two times or in the wrong place | Follows a contract of `id` and `phx-update` | No contract. A list without keys works | M4b |
| A menu or a dialog asks the server | Uses `Phoenix.LiveView.JS` | HTML and `lvt-el` do this in the browser | Done |

## What core cannot decide

- **Rights.** Only the app knows who can do what. Core can show which actions have no check. A page that is already open can keep data after a lost right, until `Mount` runs again. [M5](m5.md#what-stays-open) names the open case with PocketBase.
- **Old data.** If core loads data one time for two uses, the data can be some seconds older. Only the live lists of the PocketBase module do this, for the open pages of one user. If a page joins an old list, the list reads again (`TestLiveList_StaleListIsCorrectedOnJoin`).
- **The memory limit of the program.** A library must not change it for a full program without a sign. So the generator will do it for new apps, in the release after M5. The docs then show the lines for other apps.

## How this page is used

- Each plan names the lines of this page that it changes. A line is done only with a test.
- A new option or a warning in the docs does not close a line.
- M6 adds the size of the state of each page to the tool, so that a developer sees a heavy page early.

## Sources

- [Twelve patterns for LiveView in production](https://sublimecoding.com/blog/phoenix-liveview-patterns-production)
- [LiveView: deployments and recovery](https://phoenix-live-view.hexdocs.pm/deployments.html)
- [LiveView: security](https://phoenix-live-view.hexdocs.pm/security-model.html)
- [LiveView: assigns and templates](https://phoenix-live-view.hexdocs.pm/assigns-eex.html)
- [Three common mistakes with assigns](https://blog.appsignal.com/2022/06/28/liveview-assigns-three-common-pitfalls-and-their-solutions.html)
- [Mistakes that send too much](https://dockyard.com/blog/2022/08/18/liveview-rendering-pitfalls-and-how-to-avoid-them)
- [The problem of reconnects](https://swmansion.com/blog/the-problem-of-reconnects-in-phoenix-live-view)
- Forum: [memory of a connection](https://elixirforum.com/t/how-do-i-reduce-ram-usage-with-phoenix-liveview-socket/45663), [many viewers of one list](https://elixirforum.com/t/how-to-scale-liveview-for-a-social-site-like-hacker-news/47226), [restarts](https://elixirforum.com/t/dealing-with-server-load-from-liveview-reconnects-on-rolling-restarts/65789)
- [Less memory on small devices](https://mrpopov.com/posts/elixir-beam-vm-embedded-optimisation/)
