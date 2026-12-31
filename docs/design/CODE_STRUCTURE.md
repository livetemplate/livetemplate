# Code structure

This page lists each Go file of the library and what is in it. A test reads the table: a file that is missing here, or a name that no longer exists, fails `TestCodeNamesInDocs`.

To see how the files work together, read the [contributor walkthrough](../guides/new-contributor-walkthrough.md). The stages of an update are in [How an update works](update-flow.md).

## The library

These files are the package `livetemplate`, which an app imports.

### Templates and pages

| File | What is in it |
|---|---|
| `template.go` | `Template`, all options of `New`, `Execute` for a page of HTML, and `Handle` |
| `template_files.go` | Reads the files of a page and of the component libraries |
| `page.go` | `Page`: what the server keeps for one page of one browser, and the one path of each update |
| `validate.go` | `Validate`: the errors of a template as data, for a tool |
| `formvalidation.go` | The rules that a form has in its HTML, such as `required` and `max` |
| `attribute_census.go` | The `lvt-` attributes in a template, so that the client can warn about one that it does not know |
| `topic_wired_actions.go` | The actions that a template names, to warn when a topic uses the same name |
| `client_assets.go` | The address and the version of the client, for `{{lvtClientScriptURL}}` and similar functions |

### Handler, state and actions

| File | What is in it |
|---|---|
| `mount.go` | The handler: an HTTP request and its action, and the actions of the server |
| `http_page.go` | The answer to an action over HTTP |
| `http_tabs.go` | What the server keeps of each tab without a WebSocket, so that its answers have only the changes, and the limit for all of them |
| `shutdown.go` | `Shutdown`: how the handler ends its connections |
| `connection.go` | One WebSocket: how it opens, its loop, and how it closes |
| `run.go` | The table of the causes of an update, and the one function that runs each cause on both transports |
| `page_id.go` | The name and the id of a page, and how core reads them from a request |
| `http_work.go` | The work of an `Async` that an action over HTTP asked for |
| `kept_answers.go` | The last answers to the actions over HTTP, because a browser can send the same request again |
| `posted.go` | An action over HTTP that runs on the page of the WebSocket, its files, and the progress of an upload |
| `redirect.go` | `Context.Redirect` and `RedirectExternal`, and the one place that sends a redirect on both transports |
| `push.go` | `Context.Push`: an event with data for a script of the page |
| `takeover.go` | What a form with a file changed, for a new WebSocket that opens while the form runs, and for the page if the form ran beside a slow click |
| `state.go` | `AsState`, and the fields that stay after a reload (`lvt:"persist"`) |
| `opened_pages.go` | Which page a session loaded last, and which pages have an open tab on each server. So a page starts fresh after a visit to a different one |
| `stored_fields.go` | What a tab knows about its stored fields, which record a request reads, and what a save does with the record that it finds |
| `stored_record.go` | The record of one page in the `SessionStore`: its version, its origin, and the mark that a sign-out leaves |
| `stored_save.go` | A save writes the `persist,sync` fields that changed, and all other stored fields of its tab. The saves of one page that wait go to the store together (`saveQueue`) |
| `dispatch.go` | Finds the method of the controller for an action, and calls it |
| `lifecycle.go` | Calls `Mount`, `OnConnect` and `OnDisconnect` |
| `panic.go` | Makes an error of a panic of the app, and writes it to the log |
| `context.go` | `Context`: what an action gets |
| `action.go` | The data of an action, `Bind`, and field errors |
| `bind_coerce.go` | Changes the text of a form to the Go type of a field |
| `async.go` | `Async`: work in the background that ends in a new update |
| `mount_work.go` | `Async` in `Mount`: which work runs on a connection, and which request runs it in `Mount` |
| `reads.go` | `Reads` and `Changed`: what each page reads, and the index that finds the pages of a change |
| `stream.go` | `Stream`: events from outside, for as long as a connection is open |
| `testing.go` | `AssertPureState`, for the tests of an app |

### Sessions, topics and connections

| File | What is in it |
|---|---|
| `auth.go` | `Authenticator`: which user a request has, and which session |
| `session_stores.go` | The interface `SessionStore`, and the store in memory |
| `session_redis.go` | The store in Redis: one script compares and writes a page (`swapScript`) |
| `end_session.go` | `Context.EndSession`: the end of a session, and the tabs that close after it, in each handler and on each server |
| `check_store.go` | `CheckSessionStore`, for the test of a store of an app |
| `session_impl.go` | `Session`: an action that the server starts |
| `topics.go` | The names of topics, and who can use one |
| `topic_context.go` | `Subscribe` and `Publish` of a `Context` |
| `topic_runtime.go` | The topics of a connection |
| `page_topics.go` | Which topics of a page stay after `Mount` ran again |
| `ws.go` | The WebSocket interfaces that the handler uses |
| `ws_gorilla.go` | These interfaces with gorilla/websocket |

### Operation

| File | What is in it |
|---|---|
| `config.go` | The `LVT_*` environment variables |
| `health.go` | The endpoints that say if the app is alive and ready |
| `upload.go` | The types of an upload |
| `upload_messages.go` | The messages of an upload over a WebSocket, and the answer to its start on both transports |
| `upload_http.go` | An upload over HTTP: its start, its end, and the files of a form |
| `direct_uploads.go` | Direct uploads without a WebSocket: the sealed file that the browser keeps, and the secret of the servers |
| `upload_init.go` | Connects the types to `internal/upload` |
| `inspect_record.go` | `WithInspect`, and the record of an update while it runs |
| `inspect_app.go` | What a page offers, and the time of `Mount`, for the tool |
| `inspect_check.go` | Checks the results of Diff and Encode after the write, and names the rule of a fault or of extra data |
| `inspect_verdict.go` | Compares the page in the browser with the correct page |

## The stages of an update

| File | What is in it |
|---|---|
| `internal/parse/program.go` | `Compile`, `Program`, and the marks that Compile puts into a page |
| `internal/parse/inline.go` | Picks the file that is the page, and writes each `{{template}}` call out |
| `internal/parse/comments.go` | Removes HTML comments and keeps the line numbers |
| `internal/parse/brackets.go` | Writes the short form of an `lvt-` attribute with several actions out |
| `internal/parse/bind.go` | Changes each name of the state to a read of `context.Data` |
| `internal/parse/region.go` | Finds the part of the page that updates can change |
| `internal/parse/names.go` | Finds the names in a page that the type of the state does not have |
| `internal/parse/errors.go` | An error with its file and line |
| `internal/parse/visit.go` | Visits and copies the nodes of a template |
| `internal/parse/recorder.go` | Makes the tree from what `html/template` writes |
| `internal/parse/list.go` | Makes a list from its rows, and picks the rule for the keys |
| `internal/parse/keys.go` | Reads the key of a row |
| `internal/parse/keyless.go` | Finds the lists whose rows only seem to have a key, for the warning of `New` |
| `internal/parse/records.go` | Finds the forms and rows that do not say which record they show, for the warning of `New` with `WithInspect` |
| `internal/parse/lists.go` | The rules that each list used, for a record |
| `internal/parse/origin.go` | The file, the line and the action of each slot, for a record |
| `internal/parse/check.go` | Compares the HTML of a tree with the text of `html/template` |
| `internal/parse/types.go` | Short names for the types of `internal/build` |
| `internal/context/data.go` | `Data`: the state and the `lvt` helpers of one update |
| `internal/context/context.go` | The `lvt` helpers: errors, flash messages and uploads |
| `internal/build/types.go` | `TreeNode` |
| `internal/build/encode.go` | Writes a tree as JSON. HTML that repeats in a message goes only one time |
| `internal/build/sum.go` | The sum that the server copy has in place of a long text |
| `internal/build/size.go` | About how much memory a tree needs, for the limit in `http_tabs.go` |
| `internal/build/wrapper.go` | The random ID of the `<div>` around the live part |
| `internal/diff/compare.go` | `Compare`: the slots that changed |
| `internal/diff/list.go` | The operations of a list |
| `internal/diff/small.go` | The small form of a list, with hashes in place of its rows, and how Diff compares with it |
| `internal/diff/helpers_compare.go` | Compares two values |
| `internal/diff/transition.go` | Makes the server copy of a list smaller |
| `internal/diff/rules.go` | The rules of Diff, with their text |
| `internal/diff/recorder.go` | The decisions of one comparison, only for a record |
| `internal/diff/types.go` | Short names for the types of `internal/build` |
| `internal/send/message.go` | Reads an action from HTTP or a WebSocket |
| `internal/send/response.go` | The fields of a message to the browser |
| `internal/send/encode.go` | Writes the bytes of a message |
| `internal/send/parts.go` | Cuts a long message into parts |
| `internal/send/sizes.go` | The bytes of each slot, only for a record |
| `internal/send/apply.go` | Reads a message as a browser does, only for a check |
| `internal/send/same.go` | Finds the first difference of two trees, only for a check |

## Other internal packages

| File | What is in it |
|---|---|
| `internal/keys/generator.go` | Finds the attribute that is the key of a row |
| `internal/keys/hash.go` | The key of a row without such an attribute |
| `internal/keys/step.go` | A key as text in the path of a slot |
| `internal/session/registry.go` | The open connections, their send queues, and which session, user and topic each one has |
| `internal/session/workers.go` | The goroutines that run the pages and write the messages of all connections |
| `internal/session/limits.go` | The largest number of connections |
| `internal/observe/metrics.go` | The counters and times of the library |
| `internal/observe/prometheus.go` | Writes the metrics for Prometheus |
| `internal/observe/doc.go` | Explains the package |
| `internal/upload/registry.go` | The uploads of one connection |
| `internal/upload/protocol.go` | The messages of an upload |
| `internal/upload/request.go` | Reads a form with files in one pass, in each mode. No page uses it yet |
| `internal/upload/multipart.go` | Uploads in a form |
| `internal/upload/streaming.go` | Uploads that go on to a different place while they arrive |
| `internal/upload/progress.go` | Counts the bytes that arrived |
| `internal/upload/tempfile.go` | The files on disk, and when they go |
| `internal/upload/validate.go` | The limits of an upload |
| `internal/uploadtypes/types.go` | The types that the library and `internal/upload` share |
| `internal/discovery/discovery.go` | Finds the template files of an app |
| `internal/codeplace/codeplace.go` | The file, function and line of a rule, for a record |
| `internal/jsonutil/jsonutil.go` | The JSON encoder that all packages use |
| `internal/util/strings.go` | Two functions for text |

## Other packages

| File | What is in it |
|---|---|
| `pubsub/types.go` | The interfaces for messages between instances of an app |
| `pubsub/redis.go` | These interfaces with Redis |
| `inspect/contract.go` | The record of one update |
| `inspect/recorder.go` | Keeps the last records |
| `inspect/app.go` | The actions and the Mounts of each handler |
| `inspect/handler.go` | Serves the page that shows the records |
| `inspect/browser.go` | What the browser sends back for a record |
| `inspect/log.go` | Writes the records for `LVT_INSPECT` |
| `inspect/text.go` | A record as text |
| `inspect/stages.go` | Reads `stages.json`, which has all stages and rules |
| `inspect/lines.go` | Which parts of a record work, and which milestone adds the others |
| `inspect/judge.go` | Compares a record with the correct one, for `inspect/lines.go` |
| `inspect/exampleapp/app.go` | The to-do list that the tool shows as an example |
| `inspect/exampleapp/data.go` | The saved record of the example |
| `inspect/exampleapp/recording.go` | The form of the saved record |
| `cmd/inspect-example/main.go` | Starts the example |

## Code for tests

| Folder | What is in it |
|---|---|
| `internal/fuzz` | Random templates, states and changes, and what must be true after each update |
| `internal/testutil` | Redis for a test, and a reader for metrics |
| `internal/benchharness` | A connection for benchmarks that has no network |
| `testdata` | Templates, expected output, and the client code that the tests run |

The tests of a package are next to its code. `update_parity_test.go` is the most important one for Build and Diff: it compares the page after random updates with the page that `html/template` makes. The tests in a browser are in `e2e/inspect` and in the repository of [lvt](https://github.com/livetemplate/lvt). The tests of the store with v0.39.12 and with databases are in `e2e/store`, a module of its own.
