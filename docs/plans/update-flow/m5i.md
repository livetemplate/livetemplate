# M5i: where the data of an app lives

After M5i, the data of an app lives in its database, and each open page shows it fresh. The tags `lvt:"persist"` and `lvt:"persist,sync"` go away. This is a proposal, and it changes [M5](m5.md).

These words have one meaning on this page:

- `Mount` is the method of your app that loads the data of a page.
- Core is the Go library on the server. lvt is its generator for new apps.
- PocketBase is a database with users, rules and a dashboard, in one program. lvtpb serves live pages from it.
- A break is a short loss of the connection, for example in a tunnel.
- A signal tells core that data in the database changed.

You were right about both tags. `persist` stores data that belongs in the database, and `sync` replaces a signal from it. With `sync`, core never writes to the database of the app.

## What the user sees

Each line of this table occurred in a test. "After M5i" comes from a trial, which is a test version and not the final code.

| What the user does | What occurs today | After M5i |
|---|---|---|
| Opens a row, and the train goes into a tunnel | The row closes, if its field has no tag | The row stays open, and the data is fresh. Today this takes up to 20 seconds. M5d makes it fast |
| Adds a task in one tab | A second tab shows it only if the app has code for it | Each open page with this list shows it |
| Changes a record in the dashboard of PocketBase | Only live lists of lvtpb show it | Each page that reads the record shows it |
| Signs out, and the next person opens the app in the same browser | Fields with a tag go away only if the app ends the session in the right way | The next person gets none of them. The app does nothing for it |
| Fills a form with three steps without JavaScript, and goes back one step | Two tabs share one form | Each tab and each step has its own form |
| Reloads the page | Fields with a tag stay | The page starts from its address and the database |

The last line is a loss for some users. A text that was typed and not saved goes away at a reload, as in most web pages.

## What a developer writes

This is a full page. It has no tag, no `Publish`, and no code that loads the list again:

```go
type State struct {
	List  string       // which list shows is in the address
	Tasks []store.Task // Mount loads it, and core loads it again when it changes
	Open  string       // the open row: a plain field, and it survives a break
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

func (c *Tasks) Show(s State, ctx *livetemplate.Context) (State, error) {
	s.Open = ctx.GetString("id")
	return s, nil
}
```

lvt writes `store.Task` from the collection in PocketBase. If you write `store.Tasks.Titel`, the program does not compile.

There is one rule: **`Mount` reads, and an action writes.** Which list shows is in the address, so a link to it works.

An app with SQL writes the same page with its own queries. It opens its database with a function of lvt, and changes nothing more. Core gets two functions for this, `Reads` and `Changed`. Only a store calls them.

## What can break

- **An app with the tags does not start.** The message names each field and its new place. Our apps have 117 such fields. For 50 of them, only the tag goes away.
- **An app that keeps data only in the tags needs a database.** This is true for 45 of the 117 fields, for example the counter in our docs.
- **Data that an action loads can get old.** If `Show` loads the order into the state, core cannot load it again. The tool shows such an action.
- **A query without the `ctx` of the page is not seen.** The code of lvt does this today in 52 places. The generator changes, and the tool shows such a query.
- **A private value in a plain field** goes to the store of the app after a break. Core encrypts it, and only the open page has the key.
- **One gap stays.** If the server changes the person but the cookie stays the same, an open tab keeps its own fields. A reload or a new tab gets nothing.

## The questions

| | Question | What I recommend | The cost |
|---|---|---|---|
| 1 | Do both tags go away in M5, or in a later release? | In M5. Otherwise apps change two times, and we repair six faults of a part that then goes away. | M5 comes out later. The work of M5b on fields with a tag is lost, about 1,200 lines and their tests. |
| 2 | Anna has an app with its own database code and no signal. She adds a task. Does core refresh her other tabs after each click? | No. The signal is the only way. With 1,000 open pages, each click otherwise costs 1,000 queries, and the pages of other users stay old. | An app without SQL and PocketBase calls `Changed` itself, or its other pages stay old. |
| 3 | PocketBase runs on one server, and its docs do not recommend it for critical apps yet. Is it still the default for new apps? | Yes, as you decided. The page code stays the same with SQL and Postgres. | An app that moves writes its queries, its users and its rules again. |
| 4 | Ben reloads the page in the middle of a long text. Is the text gone? | Yes, if the app did not save it. An app that wants drafts saves them in the database. | Our review tool has two such fields, and its developer must move them. |

On question 2: the rule "not if only fields changed that `Mount` never sets" lost a change in the trial. "Save" closes its dialog and writes to the database, so it looks like a click that changes no data.

## Speed

| One user adds a row | Signal of PocketBase | Signal of SQL | Refresh after each click |
|---|---|---|---|
| 3 open pages, queries | 1 | 3 | 3 |
| 1,000 open pages, queries | 1 | 1,000 | 1,000 |
| A click that opens a row, 1,000 pages | 0 | 0 | 1,000 |

With PocketBase, a page wakes only for its own list. With 1,000 lists open, one new row woke one page.

## The next step

Your answers to the four questions. The first two decide what M5b still builds, so it should wait for them. After that, one agent attacks this plan before any code goes in.

[Details for the agent](details/m5i.md)
