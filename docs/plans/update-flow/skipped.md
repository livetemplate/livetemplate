# Open points

The roadmap does not fix these problems yet. Most points are from our discussion. I found the other points in the code.

## Questions for later

The pages of the steps M3a, M3b, M4 and M5 also have questions at their end.

| Question | When you decide |
|---|---|
| Do I make the folder with my research public? If you say yes, I first remove the names of private projects. | After I release M0, before these pages become public |
| Do core and the client stay two releases, or become one release? | After M1 |
| The server (Go) and the client (TypeScript) both have code that changes a list. A browser can also run Go code, if I compile it to WebAssembly. The page then loads more data. Do I write Merge and Render in Go, so that the server and the browser use the same code? I recommend this only if the two codes continue to give different results. | After M4 |
| Do I make GitHub run the browser tests in problem 5? I recommend yes. | Before M1b |
| Do I add a step for problems 1 to 3 in the next section? | After M5 |
| Does the release of lvt with [Go types for PocketBase](details/m5i.md#pocketbase-with-go-types-after-m5) come out before the runner of core? I recommend yes, if a new attack finds nothing. It also closes the [open point about teams](m5.md#what-stays-open). | After M5 |

## Problems that no step fixes

1. The rules for the data of an app are difficult to learn. They tell which data stays after the user loads the page again, opens a new tab, or loses the connection. The docs need 26 warnings for these rules.
2. The same Go type, `Context`, is for a page load, a click and a message from the server. But each of these permits different functions. The docs need 15 warnings for this.
3. The server can send a message without a click, for example for a new comment. If the connection stops and starts again, the browser can miss such a message, or get it two times.
4. The first page contains all rows of a list. With 10,000 rows, the page is slow in the browser. When one row moves in a sorted list, the server also sends the keys of all rows.
5. GitHub does not run the browser tests of tinkerdown. For a change to core or the client, it also does not run 69 browser tests of lvt.

[The full list for the agent](details/skipped.md) has all points.
