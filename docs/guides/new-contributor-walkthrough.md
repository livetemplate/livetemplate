# Contributor walkthrough

This page follows one update through the code of LiveTemplate, from a click in the browser to the message that changes the page. After it, you know which file to open for a bug or a new feature.

The page is for people who change the library. If you want to use LiveTemplate in an app, start with the [README](../../README.md).

## Set up

You need Go 1.26 or later. For the browser tests you also need Docker.

```bash
git clone https://github.com/livetemplate/livetemplate
cd livetemplate
go test ./...
```

[`CONTRIBUTING.md`](../../CONTRIBUTING.md) has the hook that runs before each commit, the form of a commit message, and the review.

## The example

This template shows a list of tasks. A task that is done has a note:

```html
<h1>{{.Title}}</h1>
<p>{{len .Tasks}} tasks</p>
<ul>
  {{range .Tasks}}
  <li data-key="{{.ID}}">{{.Name}}{{if eq .Status "done"}} (done){{end}}</li>
  {{end}}
</ul>
```

The app has a state and a controller. The state is the data of one user. The controller has one method for each action:

```go
type Task struct{ ID, Name, Status string }

type State struct {
	Title string
	Tasks []Task
}

type Controller struct{}

func (c *Controller) Add(s State, ctx *livetemplate.Context) (State, error) {
	s.Tasks = append(s.Tasks, Task{ID: "t3", Name: ctx.GetString("name"), Status: "open"})
	return s, nil
}
```

`main` compiles the template and makes an HTTP handler:

```go
tmpl := livetemplate.Must(livetemplate.New("tasks"))
http.Handle("/", tmpl.Handle(&Controller{}, livetemplate.AsState(&State{Title: "My tasks", Tasks: tasks})))
```

`New` finds the file `tasks.tmpl` in the folder of the app.

## What the browser gets

The browser first loads the page as usual HTML. Then the client opens a WebSocket, and the server sends the page again as a tree. With two tasks, of which the first is done, the tree is:

```json
{
  "s": ["<h1>", "</h1>\n<p>", " tasks</p>\n<ul>\n  ", "\n</ul>"],
  "0": "My tasks",
  "1": "2",
  "2": {
    "s": ["\n  <li data-key=\"", "\">", "", "</li>\n  "],
    "d": [
      {"0": "t1", "1": "Write docs", "2": {"s": [" (done)"]}},
      {"0": "t2", "1": "Review PR", "2": ""}
    ],
    "m": {"idKey": "0"}
  }
}
```

`s` is the HTML of the template, cut at each place where a value goes. Such a place is a slot, and `0`, `1` and `2` are the values of the slots. Slot `2` is the list: `d` has the rows, and `m` says that slot `0` of a row is its key.

The user then adds a task. The client sends the name of the action and its data:

```json
{"action": "add", "data": {"name": "Deploy app"}}
```

The server answers with only the changes. Slot `1` has a new number, and `a` adds a row to the end of the list:

```json
{"1": "3", "2": [["a", [{"0": "t3", "1": "Deploy app", "2": ""}]]]}
```

The [specification](../specifications/tree-update-specification.md) has all fields and all list operations.

## Where the code does this

### When the app starts

| Step | What it does | Code |
|---|---|---|
| Read | Finds the files of the page and of the components. | `template_files.go :: Config.readPage`, `template_files.go :: Config.readComponents` |
| Compile | Makes one program from the files. It writes each `{{template}}` call out, finds the slots, and puts marks around each part. | `template.go :: New`, `internal/parse/program.go :: Compile` |
| Compare the names | Stops the app if the page reads a name that the state does not have. | `template.go :: Template.Handle`, `internal/parse/program.go :: Program.Prepare` |

The program is an `html/template` with marks in it. No one sees a mark. It tells the code where a part of the page starts and ends.

### When an action arrives

| Step | What it does | Code |
|---|---|---|
| Read the message | Reads the message of the WebSocket. | `mount.go :: liveHandler.handleWebSocket`, `internal/send/message.go :: ParseActionFromWebSocket` |
| Run the action | Calls the method of the controller. `add` calls `Add`. | `mount.go :: liveHandler.dispatchFromClient`, `dispatch.go :: DispatchWithState` |
| Make the message | Does the five stages below, in this sequence. | `page.go :: Page.update` |
| Send | Puts the bytes into the queue of the connection. | `internal/session/registry.go :: Connection.Send` |

`page.go :: Page` is what the server keeps for one page of one browser. Each update of each page goes through `Page.update`, also an update over HTTP and one that the server starts itself:

| Stage | What it does | Code |
|---|---|---|
| Data | Puts the state and the `lvt` helpers together. | `internal/context/data.go :: NewData` |
| Build | Runs the program. A recorder reads what `html/template` writes: a mark, HTML of the template, or a value for the next slot. The result is the new tree. | `internal/parse/recorder.go :: Program.Update` |
| Diff | Compares the new tree with the copy of what the browser has. | `internal/diff/compare.go :: Compare`, `internal/diff/list.go :: compareList` |
| Encode | Writes the changes as JSON. | `page.go :: Page.encode` |
| Retain | Keeps the new tree as the copy. For most lists, it keeps the key of each row and a hash of each text, and no rows. | `page.go :: Page.retain`, `internal/diff/transition.go :: TransitionToStreamMode` |

The first page load uses the same program. `mount.go :: writePage` runs it and writes the HTML to the browser. So the first page and an update always agree on a value and how it is escaped.

In the browser, the [client](https://github.com/livetemplate/client) merges the message into its own tree, makes HTML from the parts that changed, and changes the page.

[How an update works](../design/update-flow.md) explains the stages in both parts. [The details](../design/update-flow-details.md) have the rules of each stage and what a stage promises to the next one.

## See an update of your app

Start your app with `LVT_INSPECT=log`. For the action `add` in the example, the log has these lines:

```text
update 2 of tasks: add, 129 bytes
  The page is correct.
  tasks:4 {{range .Tasks}} in <ul>: 44 bytes
    l3 sent: add the row
       because row "t3" is not in the old list
  tasks:2 {{len .Tasks}} in <p>: 3 bytes
    c8 sent: the new value
       because the value changed
```

Each part has the line in the template, the size, and the rule that sent it. `l3` is the name of a rule. [`inspect/stages.json`](../../inspect/stages.json) has all rules, with the file and the function of each one.

With the option `WithInspect` you see the same on a page, next to the template and the trees. To try it with an example app, run this command and open the address that it prints:

```bash
go run ./cmd/inspect-example
```

## Where to make a change

| You want to | Start here |
|---|---|
| Change how a template becomes slots | `internal/parse/program.go :: marker.body` |
| Change what a value looks like in the tree | `internal/parse/recorder.go :: recorder.Write` |
| Change how a row gets its key | `internal/parse/list.go :: buildList` |
| Change what an update sends | `internal/diff/compare.go :: compareSlot`, `internal/diff/list.go :: compareList` |
| Change a field of the message | `internal/send/encode.go :: Encode`, `internal/send/response.go :: UpdateResponse`, and the client |
| Add an option of `New` | `template.go :: Config` |
| Add a helper to `{{.lvt}}` | `internal/context/context.go :: TemplateContext` |
| Change how a session or a tab gets its state | `mount.go :: liveHandler`, `internal/session/registry.go :: ConnectionRegistry` |
| Change how instances of an app talk to each other | `pubsub/redis.go :: RedisBroadcaster` |
| Add a metric | `internal/observe/metrics.go :: Metrics` |

If a rule changes, change it in `inspect/stages.json` too. A test compares the two.

## Test a change

| Command | What it runs |
|---|---|
| `go test ./...` | All tests. The hook runs them before each commit. |
| `go test -race ./...` | The same, and it finds two goroutines that use one value at the same time. |
| `go test -run TestFuzzUpdateParity .` | Random templates and random changes. After each update it compares the page with the page that `html/template` makes from the same data. |
| `go test ./internal/diff -run '^$' -bench . -benchmem` | The benchmarks of a package. |

`TestFuzzUpdateParity` finds most errors in Build and Diff. If you change one of them, run it first.

Some errors show only in a browser. The browser tests use chromedp and Docker, and they are in [`e2e/inspect`](../../e2e/inspect) and in the repository of [lvt](https://github.com/livetemplate/lvt) under `e2e/`.

## Read more

- [`docs/design/CODE_STRUCTURE.md`](../design/CODE_STRUCTURE.md) lists all files.
- [`docs/design/ARCHITECTURE.md`](../design/ARCHITECTURE.md) gives the reasons for the design.
- [`docs/references/controller-pattern.md`](../references/controller-pattern.md) explains state and controller for apps.
- [The runnable examples](https://github.com/livetemplate/docs/tree/main/examples) start with `counter`.

For a question, open a [discussion](https://github.com/livetemplate/livetemplate/discussions) or an [issue](https://github.com/livetemplate/livetemplate/issues). Issues with the label `good-first-issue` are a good start.
