# Changelog

All notable changes to LiveTemplate will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Breaking

- **Security: call `EndSession` when a user signs out.** Look at this first. A second tab on a different path now keeps its `lvt:"persist"` fields. Before, a visit to a different path removed them. An action that clears its fields still clears them for its own path only. So without this call, the next person at the same browser can see private fields in the tabs that are still open. Nothing warns your app:

  ```go
  func (c *AccountController) SignOut(_ AccountState, ctx *livetemplate.Context) (AccountState, error) {
      return AccountState{}, ctx.EndSession() // new
  }

  func logout(w http.ResponseWriter, r *http.Request) { // a handler of your own
      http.SetCookie(w, &http.Cookie{Name: "login", Path: "/", MaxAge: -1})
      livetemplate.EndSession(w, r) // new
      http.Redirect(w, r, "/", http.StatusSeeOther)
  }
  ```

  - **Which apps need it:** each app with its own login cookie, or with the login in a stored field. `SignIn` and `SignOut` of `CookieAuthenticator` now end the session themselves. There, `ctx.EndSession()` also removes the stored fields of the user, also for the other devices, which stay signed in.
  - **What it does:** the browser gets a new random name for its session, in the cookie `livetemplate-session` or `__Host-livetemplate-session`. A page belongs to the last person that core made it for. After the answer, all open tabs of this browser load again and start fresh, also the one of the action. Text that the user typed there, but did not send, is gone. Your login cookie stays, so remove it as before.
  - **The same user keeps his tabs.** If he signs in again, his open tabs keep the page, the typed text and the cursor. This is also so if his login ran out. The user ID of your `Authenticator` decides. Without an `Authenticator`, each visitor is a guest, and the tabs start fresh. During the check, a tab is hidden and sends nothing. The check is a `HEAD` request to the page, so your middleware must let it through as a `GET` request.
  - **A login that runs out is no sign-out.** The open tabs stay and work without a user, as before. A tab goes when a different user signs in.
  - **Values that are not stored start again** in the other tabs of a user who signs in again, as after a break of the network.
  - **First delete the login, then call `livetemplate.EndSession(w, r)`.** The answer must lead to a page with the client, because this page tells the other tabs.
  - **All apps on one host share the session.** A sign-out in one app also ends the session in the others. A guest there starts fresh and loses his stored fields. A user who is signed in there keeps his page.
  - **A guest who signs in with `SignIn` gets a new session too.** His other tabs load again. Keep a cart in your database.
  - **A user needs one user ID.** If your `Authenticator` gives a new one for each request, a click without a WebSocket gets the status 410.
  - **Do not put a page into a shared cache.** The page has a hash of the session, so a different browser connects about one second later.
  - **A slow action that ends after it sends nothing to the session.** `TriggerAction` returns an error. Without a user ID, a `Publish` to `SelfTopic` is dropped. `Async` and `Stream` stop with their tab. A flash from before goes away.
  - **If your action calls `store.Delete`, put `ctx.EndSession()` in its place.** `Delete` still works as before, but an open tab stores its fields again at its next action.
  - **A tab that slept or had no network starts fresh too.** Core refuses its first request after the sign-out, with the close code 4001 or the status 410, and stores nothing of it. This also applies if the next person has signed in by then. It needs the new client.
  - **An address for a direct upload from before the sign-out works on only for the same user.** For anybody else, core refuses the end of such an upload.
  - **Update the client too.** An older client connects again after up to 20 seconds, or at the next click. Then a field with the cursor can keep its text.
  - `docs/references/session.md` has more, also for several handlers and servers.

- **If an `Authenticator` cannot check the login, the status is 503 in place of 401.** This applies to an error that wraps `ErrAuthUnavailable`, and to a panic. All other errors stay 401.

- **A `SessionStore` of your own needs new methods.** A store now has one record for each page of a session, and each record has a version. An app that uses `MemorySessionStore` or `RedisSessionStore` and does not call it needs no change:

  ```go
  Get(ctx context.Context, session, page string) (data []byte, version int64, err error)
  Set(ctx context.Context, session, page string, data []byte, old, new int64) (saved bool, err error)
  Delete(ctx context.Context, session string) error
  List(ctx context.Context) ([]string, error)
  ```

  - `Set` writes only if the store still has the version `old`. So two servers do not lose the changes of each other, and a usual save is still one call.
  - Call `livetemplate.CheckSessionStore(ctx, store)` in a test with your real database. It says which rule your store breaks. The rules are in `docs/references/session.md`, with a complete store for SQLite and PostgreSQL.
  - Your store must remove old records, and keep each one for 24 hours or more after its last `Set`.
  - Change stored fields in `Mount` or in an action, and not with `Set`. A line with `store.Delete(ctx, id)` still compiles and works as before. It now returns an error. For a sign-out, use `ctx.EndSession()`.

- **A template and its functions go to `New`.** The methods `Parse`, `ParseFiles`, `ParseGlob`, `ParseFS` and `Funcs` are gone. Use the options `WithParseText`, `WithParseFiles`, `WithParseFS` and `WithFuncs`. For a glob, use `WithParseFS(os.DirFS(dir), pattern)`.

  ```go
  tmpl, err := livetemplate.New("shop",
      livetemplate.WithParseText(`<p>{{money .Total}}</p>`),
      livetemplate.WithFuncs(template.FuncMap{"money": money}))
  ```

- **An app with its own connection uses a `Page`.** `Clone`, `ExecuteUpdates` and `SetUploadRegistry` are gone. `tmpl.NewPage()` gives one open page, and `page.Update(w, state)` writes its next message. Only one goroutine at a time can call `Update` of a page. A message is an object with `tree`, and `title` when the title changed. `ExecuteUpdates` wrote only the tree.
- **An app does not start if a template reads a name that its state does not have.** `Handle` panics with the file, the line and the name. Before, the place stayed empty. A page that `Execute` writes without `Handle`, such as one with `WithStaticPage`, does not have this check at the start: `Execute` returns the error. So write each such page in a test.
- **Core does not add `aria-invalid` to a field with an error.** It did so on a page over HTTP, but not in a live update. Put `{{.lvt.AriaInvalid "title"}}` in the field.
- **A method of the state that returns an error stops the page load or the update.** Before, the place stayed empty.
- **An update runs each action of the template one time.** Before, it ran each one two times. So a method that gives a value only one time works differently. The toast of each `lvt/components` up to v0.15.7 is such a method, and an old toast can show again. Update `lvt/components` together with core.
- **`$` is always the state**, also in a template that calls itself, where it was the argument of the call.
- **A template reads the state itself, not a map of it.** `{{index . "Name"}}`, `{{len .}}` and `{{range .}}` on a struct are errors, as in Go. `{{.}}` shows fields with `json:"-"` too.
- **An HTML comment holds whole blocks.** A block that starts in one comment and ends in another is an error of `New`.
- **`ConnectRequest()` has no form values in an HTTP action.** Use `ctx.GetString`.
- **`WithParseFS` together with `WithParseFiles` is an error of `New`.** Before, `New` did not read the files of `WithParseFiles`.
- **The metrics `livetemplate_build_duration_seconds` and `livetemplate_fingerprint_mismatches_total` are gone.** One run of the template now makes the tree, so `livetemplate_template_duration_seconds` has the time. `livetemplate_full_tree_sends_total` counts the messages with static HTML.
- **`pubsub` no longer sends a finished page.** `PublishGlobal`, `PublishToGroup`, `PublishToUser`, `BroadcastMessage`, `BroadcastScope` and `MessageHandler` are gone, with `SubscribeToGroup`, `SubscribeToUser` and their `Unsubscribe` methods. They showed one state to many browsers, also where it was not the state of that page. Use `ctx.Publish`, `handler.Publish` or `Session.TriggerAction`, which run an action for each page. A broadcaster of your own has `Start() error` in place of `Subscribe(handler)`. The Redis channels `livetemplate:broadcast:*` are gone too, and each server subscribes to `livetemplate:start`. Allow this channel in a Redis ACL, and count the servers with `redis-cli pubsub numsub livetemplate:start`.
- **The value of a form field is text for the handler.** The client sent `10` as a number and `true` as a bool. Now `ctx.Get("qty")` returns the string that the user typed, with its spaces, as in a form post without JavaScript. `GetInt`, `GetFloat`, `GetBool` and `Bind` give the types. A checkbox still arrives as a bool, and several with the same name as a list.
- **For a bool, a text is true, except an empty one, `false`, `0`, `off` and `no`.** This is for `GetBool`, `GetBoolOk` and `Bind`, because the value of a ticked checkbox can be any text. Before, `GetBool` was false for a text such as `yes` or `gold`, and `Bind` gave an error. So `Bind` does not refuse a wrong text for a bool field any more. An empty text now sets a bool field to false, and before, the field kept its value. In a map of bools, an empty text gives an entry with false, and before it gave no entry.
- **An unticked checkbox gives the zero value in `Bind`.** The client sends `false` for it. A string field now gets an empty text, and before it got the text `false`. A number or a list gave an error, and now it is 0 or empty. A pointer is nil, but a `*bool` still points to false. A field whose type has `UnmarshalText` and no `UnmarshalJSON`, such as most types for a UUID, gave an error too. Now it keeps its value, as if the form did not send it. This is also true for `false` in the data of `Session.TriggerAction` and `Publish`.
- **An unticked checkbox is an error for `ValidateForm` in a required field.** Before, it passed, because the client sends `false` or an empty list. It still passes if the template has another single checkbox with this name that is not required.
- **One act of the user sends one action.** This needs the client of this release. A click on a label or on a submit button no longer runs two actions, and only the nearest app on the page takes it.
  - A field with its own `lvt-on:input` or `lvt-on:change` does not go to `Change()`. If your `Change()` reads it, call the same code from both methods. If a script of your page stops the event of such a field, neither method runs, and the text is not saved.
  - `lvt-debounce` and `lvt-form:action` have no effect. Use `lvt-mod:debounce` and the `name` of the button or of the form. `New` writes a warning with the file and the line of each one.
  - `data-*` attributes and the values of buttons arrive as text. Fields with one name and a `<select multiple>` arrive as a list. `Get` gives the list. `Bind` into a type for one value, `GetString`, `GetInt`, `GetFloat` and `GetBool` give the last value, as before. `ValidateForm` also checks the last value. An empty list counts as an empty field, so `Bind` sets a string to an empty text.
  - A field type of your own whose `UnmarshalJSON` takes only a number, for example `*big.Int`, gives an error in `Bind`, because the value of a button or of a `data-*` attribute is text now. Give the type an `UnmarshalText` in place of it, or read the value with `GetString`.
  - `Change()` gets each named field that has no `lvt-on` of its own, also a checkbox with `lvt-on:click`. It never gets a password, a file, a private field or a field inside `lvt-ignore`.
  - `lvt-fx:highlight` flashes only an element that the update changed, or a new one. Before, each update flashed all of them.
  - A client for an app inside another page needs `embedded: true` in place of `updateDocumentTitle: false`.
- **Only spaces do not fill a required field.** `ValidateForm` and `BindAndValidate` refuse them. The state gets the text as typed. `ValidateForm` still takes them if the template has another field with this name that is not required.
- **`ValidateForm` refuses a text that is no number in a field with `min` or `max`.** The error is "must be a number". Before, `abc` and `1,000` passed, and `GetInt` then gave 0. They still pass if the template has another field with this name without `min` and `max`.
- **`ValidateForm` does not check a checkbox with the rules of a different field.** If a checkbox and a text field have the same name, the client sends only the checkbox. A rule such as `minlength` of the text field does not apply to it.
- **`lvt-fx:` takes no trigger.** The next client removes `lvt-fx:highlight:on:click` and the other names with `:on:`. The list of attributes in the page keeps such a name whole, so that this client writes a warning for it.

- **Two handlers with one `SessionStore` do not read the `lvt:"persist"` fields of each other.** Each path of each handler now has its own. Two handlers are different if their templates have different names, or if `http.StripPrefix` takes off different prefixes. So one handler behind `/en` and `/de` has separate fields for each. Before, a page also got the fields of a different handler, if they had the same names. For a value that several pages need, use your own store, with `ctx.GroupID()` as the key. For example, a wizard with a handler for each step loses the name of the first step on the last one. The log has a warning at the start if two handlers have a field with the same name.
- **An action that changes no `lvt:"persist"` field does not always write to the `SessionStore`.** It writes only if the last use of the record is more than 30 seconds ago.
- **An action without a method gives an error.** Before, core reported success, so the client emptied the form and nobody saw the wrong name. Now the user sees "This action does not exist.", the form keeps its text, and the server log has the name.

  ```html
  <form name="filter">…</form> <!-- needs a method Filter -->
  ```

  `submit`, `upload_<field>_complete` and the action of a `Publish` or a `TriggerAction` still need no method. If a method of yours returns `ErrMethodNotFound`, the user now sees it as any other error. If `DispatchWithState` finds no method in your other controller, the user sees the same text as above.
  - **Change a named button that needs no method.** `<button name="cancel" formnovalidate>` in a form of a dialog closed the dialog. Now it shows the error, and the dialog stays open. This is also true for a button that only runs a script. Remove the `name`, and say what the button does:

    ```html
    <button type="button" command="close" commandfor="edit-dialog">Cancel</button>
    <button type="button" onclick="copyLink()">Copy</button>
    ```

    A named button in `<form method="dialog">` needs no change. It closes the dialog as before, and no error shows. Only the console of the browser names a button without a method. This needs the client release that sends `dialog`. With an older client, the page shows the error.

  - **Name the action in a message of your own.** A script or a tool that sends JSON without an `action` ran `Submit`. Now it gets the error. Send `{"action":"submit"}`. A form without a name still runs `Submit`.
- **The user sees an error in the result of an `Async`.** Before, it was only in the log. If `apply` returns an error with internal text, return a text for the user in its place. An error of a `Stream` event is still only in the log.
- **If a method returns an error, nothing that it asked for happens.** This means `Publish`, `Async` and `Stream`, also in `OnConnect`. Before, an `Async` worked on data that core did not keep. `SetFlash`, `ResetField`, `Subscribe` and `TriggerAction` still work.
- **`{{.lvt.Pending}}` is true while at least one `Async` of the page runs.** Before, it was true only in the update of its own action, so a second click ended "Loading" too early.
- **Middleware does not see the panics of an action.** Core now stops them, and writes each one to the server log with its stack. If a tool of yours reports panics from HTTP requests, let it read the log line `Recovered from a panic`. `panic(http.ErrAbortHandler)` in an HTTP request works as before.

- **An action with a file does not get its own `Publish`.** Such an action now runs on its open page, as a click does, so its `Publish` goes only to the other tabs. If only the published action loads the list, the page does not show the new file. Load the list in the method too:

  ```go
  func (c *GalleryController) Save(state GalleryState, ctx *livetemplate.Context) (GalleryState, error) {
      // … store the file …
      state.Photos = c.DB.Photos() // new
      return state, ctx.Publish(ctx.SelfTopic(), "Refresh", nil)
  }
  ```

- **A slow action with a file stops the other clicks of its page.** They wait for the end of the method, as after a slow click. The calls of `TriggerAction` in such a method wait too, so a progress bar shows only its last value. Move slow work, such as the making of a small picture, into `Async`, and send the progress from there. It now works there, see [Temporary files](docs/references/uploads.md#volume--staged-to-the-servers-disk).

### Added

- **`livetemplate.Shutdown(ctx)` closes the pages of the whole program.** It closes all handlers at the same time, and waits until no action runs on their pages. It also finds a handler behind middleware, in a type of your app or in a library. The method `Shutdown` of one handler stays.
  - With `WithPubSubBroadcaster`, the pages of all handlers count together for the groups. So 20 handlers with 50 pages each also close them over 5 seconds.
  - If an action still runs at the end of the time, `errors.Is(err, context.DeadlineExceeded)` is true.
  - A handler that the app makes after the call works as usual. So a test program can start the app again.
  - It closes the pages of all apps in the process. In parallel tests, use the method. If a page connects to a handler that already ended, the log says it one time.
- **A state can have a method `BeforeMount(ctx *livetemplate.Context) error`.** It runs before each `Mount`, on the same state, and its error is an error of `Mount`. A library puts it on a type that your state embeds.
- A POST to a path that ends like a file, such as `/docs/a.json`, now runs `Mount` before the action, as on each other path. So a check in `Mount` also protects it.
- A test of two people at one browser, in `internal/twopeople`. It has a table of what each way to change the person leaves behind.
- **`livetemplate.Reads` and `livetemplate.Changed` keep open pages current.** A store calls `Reads` before a query and `Changed` after a commit. Each page that read this data then runs `Mount` again and gets the difference. An action that writes gets the new data in its answer. `Reads` reports whether it counts for the `ctx`: it does in `Mount` and in the work that `Mount` starts, and not in an action. `docs/references/controller-pattern.md` has a new part, "Run Mount again when data changes".
  - An app without these calls works as before.
  - With `WithPubSubBroadcaster`, a change also reaches the other servers. The message has no value of a row, only its hash.
  - `Changed` does not wait for the other servers. While Redis is away, the server tries again, and `Shutdown` sends what waits.
  - If `Mount` or its work fails after a change, core tries again. It does the same if the first work of a page fails.
  - A tab that the user does not see refreshes at most each 30 s. For this, the client says in each ping that the page is hidden. It needs the client of this release.
  - The action name `__changed__` and the topic `lvt:changed` are reserved.
- **`Async` works in `Mount` and in `OnConnect`.** The browser shows the page at once, and the slow data comes as an update. Before, core ignored the call and wrote a warning. `Mount` runs for the page load and for the connection, but the work runs one time. A robot, `curl` and a browser without JavaScript get the page with the result. It works after a link, a `Remount` and a tab sync too, and the last `Mount` decides. The work has the values of the request. A result shows only if the state is still the one from which the work started. Else core drops it, and runs `Mount` one more time with the work inside. `docs/references/api-reference.md` has a new part, "Async in Mount".
  - If your `Mount` or `OnConnect` already calls `Async`, this work now runs. Look for the warning "Async() calls in Mount" in your log.
  - `Mount` can run again after an action of the same page. So it must not put back a value from the address that an action changed. The new part has the code.
  - Where no result can come later, the work is a part of `Mount`, as the same call directly in `Mount`. This is so for an action over HTTP, the first request of the client without a WebSocket, a robot and a page on plain `http`. An error of the result is then an error of `Mount`.
  - An answer with such a page has `Vary: Sec-Fetch-Dest, Referer, X-Lvt-Page`. Pages without `Async` in `Mount` have the same answer as before.
  - Without JavaScript, the browser loads the page again with `lvt-wait=1` in its address. Your code does not see this parameter. If your middleware checks the whole query, for example a signed address, it can refuse this address.
- **The page of `WithInspect` lists the actions of an app, and times `Mount`.** The link "Show the actions and Mount" opens the list.
  - It has each action method that a browser can send, and says if the handler has `WithActionGuard`.
  - For an action that ran, it says if the page of that browser offered it, for example with a button or a form. A script can send an action that no element names.
  - It shows the time of `Mount`, and marks a time over 100 ms if `Mount` called no `Async`.
- **`WithInspect` warns about a form or a row that does not say which record it shows.** If a different record then takes its place, the text that the user typed for the first one stays, and the next save writes it there. An action that waits can also go to the wrong record. The warning has the file, the line and the attribute to write:

  ```html
  <form name="save" data-key="edit-{{.ID}}">
    <input type="hidden" name="id" value="{{.ID}}">
  ```

  - It looks at each form with a hidden field `id`, and at each row of a list with such a field or a field to fill in. A form for a new record gives no warning.
  - Two elements beside each other need different values. If a list on the page also has the record, write for example `edit-` before the id in the form.
- **An update can use everything that `html/template` can.** `html/template` now runs each update too. A template with `{{break}}`, `{{continue}}`, or a range over a number, a channel or an iterator sent the full page each time, and now sends only the changes.
- **A method of the state can have arguments**: `{{$.Class .ID}}`.
- **The functions of an app work with each source of a page**, also when `New` finds the files itself. `Validate` takes the same options as `New`.
- **`WithInspect` records each update**, and `LVT_INSPECT=log` writes to the log which rule sent each part, with the file and the line of the template. After each update, the server checks its own message. If a stage of the server made the page wrong, the record and the log name this stage, and its rule if there is one.

- **`ctx.EndSession()` and `livetemplate.EndSession(w, r)` end a session**, for a sign-out in an action and in a handler of your own. See the first point of "Breaking". The close code of the tabs is `WSCloseSessionEnded` (4001).
  - `ctx.EndSession()` also works in `Mount`, for a sign-out page. The page belongs to the new session and can stay open. `SignOut` in this `Mount` also runs only one time.
  - If a cookie of an open tab goes away and nobody called `EndSession`, core writes one line into the log.
- **An update can change the attributes of `<html>` and `<body>`.** An action in one of these tags, such as `<html lang="{{.Lang}}">` or `<body class="{{if .Dark}}dark{{end}}">`, now follows the state. Before, it changed only after a reload. A class or an attribute that a script added stays. It needs the client release that knows `tags`.
- **The action `__full__` gives the full page.** The client sends it over the WebSocket after an update that it could not apply. The state and the errors of the fields stay.
- **An update names the action that caused it.** The client sends a number `n` with each action over the WebSocket, and core repeats it as `answers`. The reply has it, and also the result of `Async`, and what the action triggers in its own tab with `Session.TriggerAction` while it runs. An event of a `Stream` has the number of the action that started it.
- **The reply to an action names the fields that the app read.** The client asks for it with `reads` in the message, and the reply has the names in `read`. So the client knows that `Change()` corrected a text. It also knows that a second button of a form did not look at the text, and the text of the user stays. A released client does not send `reads`, and gets no `read`.
- **`ctx.ResetField("note")` makes a field show the value of the server again**, also if this value did not change. A name is the `name` of a field or the `id` of an element. For `<details>`, a dialog or a popover, it sets the open state of the template. Call it after the save, because the names go out also if the action returns an error. It does nothing in `Mount`. It needs the client release that knows `reset`. With an older client, the text of the user stays, and no warning comes.

- **A record of `WithInspect` shows what the action did.** It has the state before and after the method, the reply, and the rules that core used for the message, the result and the send. So a record now also has fields that the template does not show.

### Fixed

- **A `Remount` and a tab sync run `Mount` with the request of the connect.** A value that your middleware put into `ctx` was missing there. A page that the app closed runs no `Mount` any more.
- **`Bind` converts a value for the field that gets it.** If a struct embeds a second one, and both have a field with the same name, `Bind` could convert the value for the hidden field. For example, a text could arrive as `true`. This also occurred for two fields whose names differ only in upper case.
- **`Bind` reads one tick of several checkboxes.** Without JavaScript, the browser sends one tick as one text, and `Bind` gave an error for a list such as `[]string`. Now the text gives a list of one. Of the lists of bytes, only `[]byte` still reads base64. For a type of your own, such as `type Day uint8`, a `[]Day` now reads the text as one element. If your app sends base64 for such a list, use `[]byte` for the field.
- **The errors of a form go only to the user who sent it.** After a form without JavaScript, the next WebSocket of the session group showed its errors. If your `Authenticator` puts several users into one group, a different user could see them for 10 seconds. The usual session group belongs to one browser, so it did not have this fault.
- **An update from a different tab keeps the errors of a form.** A `Publish`, a `TriggerAction` or a tab sync removed them while the user still corrected the text. Now only the next action or link of this page removes them. The end of an upload removes only the errors of its own field. So an error stays beside a result that comes later with `TriggerAction`. For a message about work in the background, use a field of the state or `SetFlash`.
- **The browser hears of an error in the template.** If the update answered no action, only the log had the error, and "Loading" could stay for ever. Now the page gets `lvt:error` with the code `render`, and "Loading" ends. It needs the client release that knows this message.
- **The end of an upload over a WebSocket can start an `Async` or a `Stream`.** Before, core did not start the work and wrote a warning to the log.
- **A form without JavaScript works with one empty field.** Core took the name of an empty input for the name of the action, so nothing was saved. If no method has this name, `Submit` now runs. Core finds the names of the fields in the template. If a `template.HTML` value makes the field, core does not know its name, and the user gets the error for an action without a method. Give the button of such a form a name.
- **A tab does not write old `lvt:"persist,sync"` values over the changes of a different tab.** Each action saved all stored fields of its own tab. Now it saves a field with `sync` only if it changed. Two actions at the same moment that change different fields with `sync` keep both changes. This is also true for two servers. A save is still one call to Redis, because a Lua script compares and writes. The user of the app in Redis needs some new rights, and `docs/references/session.md` has the list. If Redis refuses scripts, core uses `WATCH` and writes a warning to the log. If it refuses this too, two servers that save one session at the same moment can lose a change.
  - Fields with `lvt:"persist"` alone belong to one tab. A save still writes all of them together, so a reload shows the fields of one tab. For a value that all tabs share, such as a cart, use `lvt:"persist,sync"`.
  - A page whose path ends like a file, for example `/files/a.txt`, now has its own stored fields.
  - An action that changes no stored field of its tab saves nothing. The store then keeps the values of the other tab, although this click came last.
- **A second tab on a different path does not remove the `lvt:"persist"` fields of the first one.** They stay while a tab shows the first path. If no tab shows it any more, a visit to a different path still removes them, as before. The two built-in stores keep up to 50 paths for each session. So `ctx.IsReconnect()` is true only if the store has fields of this path.
  - Redis needs no change by hand. The first page that saves takes the fields of the older version. Any other page starts with them until then.
  - After a step back, the older version reads the page that was saved last.
  - A session with many paths needs more memory. With fields of 1 KB, a user who opened 20 paths needs 26 KB, and at most approximately 65 KB with fields of this size. Before, it was 1.6 KB, because the store had only one path.
- **A slow action does not close the connection.** The answer to the ping of the client waited behind an action or a `Mount` that was still running. After some seconds, the client took the connection for dead and connected again. Now the pong comes at once. If several clicks wait for the action, the server sends a pong each second.
- **Clicks during a slow action get no "Too many requests".** The clicks wait on the network and then arrive at one moment. The limit of `WithMessageRateLimit` counted them as a flood, also if the user clicked at a permitted speed. A real flood is still refused. The ping of the client does not count any more.
- **The metric of the send buffer goes back to 0 when a write fails.** A message that came at this moment stayed in the metric.
- **Each start of an upload gets an answer.** Over a WebSocket, core refused some choices of files without one, and the user saw nothing. This occurred for too many files, for a refusal of `WithActionGuard`, and for a field that the app does not declare. It also occurred for the rate limit, and for a message with a fault. Now the answer has one entry with `valid: false` and the reason for all the files, and the page gets `lvt:upload:error`. Without a WebSocket, a refused start gave the status 400. It now has the same answer, with the status 200. For a refusal of `WithActionGuard`, the reason is the text of its error, also of `ErrNotFound`.
- **The page shows why an upload did not start.** Over the WebSocket, `{{.lvt.UploadError "field"}}` shows the reason at once, in each mode. Before, no update came. After a refusal of `WithActionGuard`, and for a refused file of a Proxied or Preview field, a later update did not show the reason either. Now each update shows the error of the same file if several files have one.
- **A panic of your app does not end the page.** Before, the WebSocket closed, or the request got no answer, and the user saw nothing. Now the user sees "An error occurred. Please try again.", and the next action works. The value of the panic is only in the server log. The same is true for a panic in the template, for example in an iterator, and for an error that panics when core reads its text. Before, the result of an `Async` could show it. This is also true for a `SessionStore` and a broadcaster of your own.
- **A panic of the `SessionStore` in the background does not stop the server.** Core reads the list of the sessions at times, to free memory. A panic there stopped the process.
- **An empty file does not stop the other files of a choice.** Core refused all of them. Now only the empty file gets an error, `size: the file is empty`.
- **`len (.lvt.Uploads "photo")` works on the first page.** `.lvt.Uploads` gave nil before the connection was open, so the page had status 500. Now it gives an empty list.
- **Back shows the page, not JSON.** Without a WebSocket, the client asks the address of the page for JSON, and the browser could show this answer after Back. Each JSON answer now has `Cache-Control: no-store`, also when the app sets `Cache-Control` for its page. Each answer has `Vary: Accept`, so a page in a cache is not the answer to the client.
- **`GetInt`, `GetFloat`, `Bind` and `ValidateForm` read a number as the user typed it.** They remove the spaces around it, and read `1e3` as 1000. Before, `max="5"` did not refuse ` 10 `. `GetFloat` no longer reads `inf`, `nan` and hexadecimal text, as `Bind` already did not.

- **Two clicks during a slow action still run if the tab then closes.** Before, core ended the connection at the first answer that it could not send, so the second click could do nothing. The network can still lose the clicks after these two.
- **`Shutdown` also closes a WebSocket that opens at the same moment.** Before, core sent no close message to it, and `Shutdown` waited for it until its time limit. A slow sign-in or a slow network could cause this.
- **A browser that does not answer holds `Shutdown` for 5 seconds at most**, or for 10 seconds if `Shutdown` closes the pages in groups. A laptop that sleeps does not answer the close message. Before, `Shutdown` waited for it until its time limit, or for ever without one. Now core closes such a connection. `Shutdown` still waits for an action that runs.
- **Each call of `Shutdown` has its own time limit.** Before, a second call waited as long as the first one. Then it gave no error, also if a connection was still open.
- **A refused file does not lose the rest of a form post.** Core stopped at the first refused file, for example one that is too large. The action then did not get the fields after the file, so it could save an empty text. If the name of the action came after the file, `Submit` ran in its place. Now the action gets all fields. The error has the name of the upload, also for a file with a wrong type. This concerns apps with a Proxied upload or an upload with `Dir`.
- **A person who has to sign in again sees the login page, also after a form with a large file.** Core answered before it read the file, and `net/http` closed the connection. Chrome then showed an error of the network in place of the redirect, and the form did nothing. Now core reads the rest of the request and throws it away, before each such answer.
  - It reads for 30 seconds at most, or for the `ReadTimeout` of your server if that is shorter. After this time, the connection closes as before.
  - A refusal with status 403 or 500 waits for the upload too. Before, Chrome could show it at once.
- **A form with files that does not arrive whole runs no action.** Before, `Submit` ran without data, or an action ran with a part of the form. Now the answer has the status 400.
- **An app with `Dir` works if core cannot make `.uploads`.** Each WebSocket that closed gave a panic in the log.
- **A result of `Async` always arrives while the connection is open.** When many updates waited for one page, core dropped the result. The page then did not show it, and `{{.lvt.Pending}}` stayed true. Now the result waits for its turn.
- **An update shows what the first page shows.** An update could show a wrong value for a method with a pointer receiver on a row, for `eq .X nil`, and for an inner variable with the name of an outer one. It showed nothing for `{{with .S}}` when all fields of the struct are zero.
- **`.lvt` works in a range, in a `{{with}}` and in a called template.**
- **An app that finds its templates itself starts on another machine.** `New` looks beside the Go file that calls it. Where that folder does not exist, such as in a container, `New` returned an error. It now uses `./templates`, or the working directory.

- **A list with a key such as `data-key="row-{{.ID}}"` keeps its rows when a key holds a special character.** When such a list had keys with and without a special character and was sorted, each row whose key holds `&`, `"`, `'`, `<` or `>` disappeared from the page, and a removed row stayed. A list with `data-key="{{.ID}}"` lost a row whose key holds a carriage return, or is a typed value such as `template.HTML("1&notes")`. A message now names a row by its key as the HTML source has it (`row-a&amp;b`), and the client decodes the key with the browser's parser when it looks for the row.

- **A list keeps a row that has no ID yet.** With an empty key in a sorted list, a later update removed that row from the page. With `data-key="{{if .ID}}{{.ID}}{{end}}"`, one row without an ID was enough to lose or double the other rows.
- **A value that becomes empty in a list row goes from the page.** With `{{if .Show}}<b>{{.Note}}</b>{{end}}` in a row, an update to an empty `Note` was sent without the note, and the page kept the old text. The same held for each value of a row with an `{{if}}` around it.
- **A key of two values stays correct.** With `data-key="{{.A}}{{.B}}"`, a change of both values that gives the same key sent only the second one, so the page got a wrong key.

- **A form opens when the template has an error.** The server sent no answer over a WebSocket, so the form stayed locked. It now gets an answer with `success: false` and a fixed text under `_general`. The server log has the error of the template. Over HTTP, the answer with status 500 has the same kind of fixed text, and no longer the error of Go.
- **Without a WebSocket, a list keeps its order.** If a form and a click got their answers in the wrong order, the page could show an old list. The client now puts the answers of forms in order too.
- **A form opens when the user clicks too frequently.** The answer of the rate limit had `"tree": null`, which stopped the client. It now has an empty tree.
- **The answer to an upload says if it failed.** `lvt:success` fired when the action of an upload returned an error, or when a file did not arrive complete. The answer now has the action, the errors and `success: false`, and the page can show the errors. The errors of a form that the user submitted with the file stay on the page.
- **Without a WebSocket, a page does not miss a change.** Two tabs of one browser shared one copy of the page on the server. So after a change in one tab, the other tab could keep the old text. A lost answer had the same effect. Now each tab has its own copy, and each request says which answer the tab shows. If the copy does not fit, the answer has the full page.
  - This also works with several servers whose clocks differ, and after a restart with a clock that is behind.
  - A client before this version does not say what it shows. Then each answer to an action has the full page.
  - If a fast action of a tab ends while a slow one runs, `Mount` runs one more time for the answer of the slow one. So this answer has the change of the fast one too.
  - All copies of a process need at most 64 MB, for example for 26,000 tabs with 20 rows. Then the oldest one goes, and the next answer to this tab has the full page.
  - The answer of an action that calls `ctx.Redirect` has no update in its body, because the browser does not read it.
- **`Async` works in an action without a WebSocket.** Before, core did not start the work. A page that showed "Loading" kept it for ever, and only the log had a warning. Now the answer to the action waits for the work and has the result.
  - In the result, `ctx.Redirect`, `ctx.SetCookie` and `ctx.SetFlash` work then too.
  - The `WriteTimeout` of the server does not count while the work runs. If middleware hides this from core, the log has a warning.
  - The work ends at `Shutdown`, and 5 seconds after the browser left.
  - A `Stream` still does not start in an action without a WebSocket. This now gives a warning.
- **One click over HTTP runs its action one time.** If a server closes a connection without an answer, for example after its `WriteTimeout`, Chrome sends the same request again by itself. An action then ran up to three times. Now core keeps the answer, and the second request gets it. If the action still runs, the second request waits. It needs the new client, which gives each action a number.
  - Core keeps an answer for one minute at most, and only for the same page with the same cookies.
  - The `WriteTimeout` of the server does not count while an action over HTTP runs. The answer then has the full time. Middleware that wraps the `http.ResponseWriter` needs a method `Unwrap` for this.
  - Two things can still run an action again: a server that stops during the action, and a form without JavaScript.
- **`errors` is always an object in a message.** It was `null` in the first message and in some others, so `Object.keys(event.detail.errors)` could fail.

- **`Close` of a `RedisBroadcaster` stops a start that waits.** If Redis accepted the connection and then gave no answer, `Handle` waited, also after `Close`.

- **A form with a file uses the data of its open page.** If a page has a WebSocket, the client sends a form with a file over HTTP. The action then ran on a new page, so fields without a tag were empty. The next click also wrote the old stored fields over the change of the action. Now the action runs on the page of the WebSocket. If a different action of this page needs more than 0.1 seconds, the form does not wait for it: the method runs at once, after `Mount`, on the plain fields of the page and on the lists that `Mount` loads. The page then takes what it changed. The answer to the form brings the update, as before, and has only what changed. It needs the client release that sends `X-Lvt-Page`. The changes for an app:
  - `Mount` runs before core reads the file, as before, but its data do not come to the page. If `Mount` or `BeforeMount` returns an error, core refuses the form, and neither the method nor `OnUpload` runs. So a check in `Mount` also protects a form of an open page. A click over a WebSocket runs no `Mount`, so a right that can go away needs `WithActionGuard` too.
  - While the file still arrives, other actions of the page run, and the action with the file then sees their changes.
  - The answer over HTTP has the status 200 and the update, so middleware can compress it. The WebSocket gets a short message at the same moment, so no other update comes between. If a time limit ended the request before the method, the WebSocket brings the update. The status is then 204, if the handler can still write.
  - If the cookies of the form are not those of the WebSocket, for example after a login in a different tab, the action runs for the person of the form. `Mount` runs first, and the open page takes nothing. The flash and the cookies of known visitor counters do not count.
  - After `ctx.Redirect` with 301, 302 or 303 to a different page, the status is 200. The body is `{"location":"/new","done":true}`, and the header `X-Lvt-Location` has the address too. `done` says that the method worked, and the client then fires `lvt:success`. The client loads that page, and the page shows the flash. After a redirect to the page itself, core runs `Mount` as for a new load and sends the page. If the app has `OnConnect`, or if the method sets a cookie, the browser loads the page as before. It also does so if the method signed the user in or out. 307 and 308 stay as before. After such a load, `ctx.ConnectRequest()` has the new address. Middleware that counts redirects by their status can look for this header. If the WebSocket closes during the action, the answer has the full page.
  - If such a method and the slow action change the same data, `Mount` runs again on the open page and decides. So `Mount` must load the rows that both change. If it keeps the rows that the page has, only one of the two changes stays.
  - If the page connects again while the action runs, or less than 10 seconds after it, the new WebSocket shows what the action changed. This is also true for fields without `lvt:"persist"`, for errors and for the flash. A newer value that `Mount` loaded stays. A field with a map is not taken over. Core does not see a change in the same list or map, so `Mount` runs one more time after the action. A connection with a different login takes nothing.
  - If the browser sends the same request again, the action does not run a second time. Chrome does this if a server closes the connection without an answer.
  - If the guard returns `ErrNotFound`, the status is 404 in each case.
  - If a different tab calls `ctx.EndSession()` while the action waits, the action does not run, and the status is 410. The client then sends it again if the same person is still there. If the action itself calls it, the tabs load again after the answer.
  - A form that arrived in full counts, also if a time limit of middleware ends the request, or if the user loads the page again while the action waits.
  - While the action waits for its page or runs, the `WriteTimeout` of the server does not end the request. It starts again for the answer.
  - A temporary file stays until the next form with a file of its page, or until the WebSocket closes. A file that an `Async` or a `Stream` of its action uses stays until this work ends.
  - `Async` and `Stream` work in such an action. Their `ctx` lives as long as the page, also in the result of the work. After the method, a value that a router put into the request is the one of the WebSocket, because a router uses its values again for other requests. So read `chi.URLParam` in the method, and give the text to the work.
  - If the WebSocket is on a different server than the request, the action runs on a new page, as before. With a `PubSubBroadcaster`, the open page now takes the stored fields that the action changed.
- **An action does not get a cut file.** If `http.TimeoutHandler` ended a request in the middle of an upload, the method could run with a file whose middle was missing, and nobody saw an error. In a test, this occurred in 6 of 180 uploads. Now no action runs. If other middleware reads the form before core, it must check this itself. Affected: all versions up to v0.39.12.
- **The last `TriggerAction` or `Publish` of an action always arrives.** Each page has a queue for 16 actions. If a method called `TriggerAction` 50 times, the page lost the last calls, and a progress bar stopped at 32 %. Now a busy page keeps the last call of each action, for at most 64 different actions. The calls between can still go away, and `livetemplate_websocket_dispatch_dropped_total` counts them.
- **The WebSocket and a form use the stored fields of their own page.** If the WebSocket has a different address than the page, for example with the option `wsUrl`, it used the page that the browser opened last. So two tabs with different pages could mix their fields, and tab sync went to all of them. Now the HTML has a name for the page in `data-lvt-page`, and the client sends it. In the address of a WebSocket, it is the parameter `lvt-page`. If your middleware checks the whole query, for example a signed address, it refuses this address. The client then opens the plain one, and such a page works as with an older client. If your middleware leaves the parameter out of its check, the page also gets the new rules for forms with a file. For a form without JavaScript, core uses the `Referer`.
- **After a link to a different room, the page no longer gets the news of the old one.** The topic of `Mount` stayed until the connection ended. Now, if the same call of `ctx.Subscribe` in `Mount` asks for a different topic, the page leaves the old one. This is so after a link, a `Changed`, a `Remount` and a tab sync. A `Mount` with an error changes no topic.
  - A call of `Subscribe` that does not run again takes nothing away. So an app that subscribes only one time keeps its news. If a link goes to an address of the same page without a topic, call `ctx.Unsubscribe`, as before.
  - A topic from an action or from `OnConnect` stays until `Unsubscribe`, as before. `docs/references/pubsub.md` has all the rules.
  - If `TopicACL` refuses a topic that the page has, the page loses it, also if the app ignores the error. Before, the page kept it.
  - An `Unsubscribe` in `Mount` has its effect after `Mount` worked, and not at once.
- **Redis keeps a topic if one page leaves it while another one comes.** If both happened at the same moment, the server could lose the messages that other servers sent for it. They came again only after all its pages left the topic. The same fault was possible for a session group and a user.
- **The progress of an upload closes no tab.** Core sent it to each tab of the session. If a tab was too slow to read all messages, core closed its connection. Now only the tab with the upload gets the progress. If its queue is half full, core leaves out the message.

### Changed

- **With several servers, a restart closes many pages in groups.** `Shutdown` of the handler closed all pages at once, so all ran `Mount` on the other servers in the same second. An app with `WithPubSubBroadcaster` has other servers. There, `Shutdown` now closes 100 pages or more over 5 seconds, or over half of its time limit. A page works until its turn. In a test with 1,000 pages, the most `Mount` calls in one second went from 1,000 to 215.
  - In such an app, `Shutdown` can now need 5 seconds more. A grace period of 30 seconds is enough for an app without long actions.
  - An app without a broadcaster closes all pages at once, as before.
  - **Call `livetemplate.Shutdown` before `Shutdown` of your `http.Server`.** The server does not wait for WebSockets. Without this call, a restart cuts all pages and all actions that run, as before. Give the server 5 seconds more than the pages, so that a form over HTTP that comes near the end can finish.

    ```go
    ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
    defer cancel()
    pagesCtx, pagesCancel := context.WithTimeout(ctx, 30*time.Second) // new
    defer pagesCancel()                                               // new
    _ = livetemplate.Shutdown(pagesCtx)                               // new
    _ = server.Shutdown(ctx)
    ```
- An open page needs about 9 KB less memory: 39 KB and not 49 KB, measured with 1,000 pages. After the upgrade, core frees the two buffers of 4 KB that `net/http` keeps. It copies the first request only when the app calls `ctx.ConnectRequest`, or when the connection ends. A middleware whose own `Hijack` gives buffers from a pool gets small buffers back, and must not use them again. A `TopicACL` check now gets its own copy of the request, so what it writes there is gone at the next check.
- An open page needs about 22 KB, and not 49 KB, measured with 1,000 pages, with and without two streams. Shared workers run `Mount`, the actions, the pushes and the streams, and write the messages. So a page without a message has no goroutine for them. A method that waits holds up only its own page. If the queue of a page is full, an update that is no reply now waits 10 ms for room, and then the connection closes as before.
- An open page needs much less memory for a long text. Core keeps a hash of each text over 128 bytes, because it only compares it. A page with a text of 100 KB needs 127 KB, and 383 KB in v0.39.12. If all pages share the text in the app, a page needs 22 KB. Your app needs no change.
- An update of a page whose `<title>` holds a template action makes about 4 KB less garbage. A push to 1,000 pages made 28 KB for each page, and makes 24 KB.

- **`ErrNotFound` and a refused topic from `Mount` load an open page again.** Before, a link showed an error, and a `Remount` or a tab sync kept the old page without a word. Now the browser loads the address again and shows the 404 or the 403. This is so after a link, a `Remount`, a tab sync, a `Changed`, and for the work of these.
  - The `Mount` of a new connection and its work never load the page again, also after a break. The new page could get the same error, without end.
  - If your `Mount` returns one of these for a different reason, return an error of your own.
- **An action over HTTP that `Mount` refuses gets the answer of a page load.** If `Mount` returns `ErrNotFound`, the status is 404, and before it was 500. If it returns the error of `ctx.Redirect`, the browser loads that page, and before the status was 500. The action does not run, as before. `ctx.IsHTTP()` stays false in this `Mount`, and `ctx.SetCookie` still returns `ErrNoHTTPContext`.
- **`Mount` runs after the body of an action over HTTP.** A click can change your data while a large file arrives, and the action with the file then sees the new data. Before, only stored fields were new.
  - For a form with files (`multipart/form-data`), `Mount` also runs before the body, only to check the right. If it returns an error, core refuses the form, and `OnUpload` does not run. So `Mount` runs two times for such a form. This is also so if the page has no WebSocket.
  - For the start of an upload, `Mount` also runs only for the right, so nothing that it asks for happens.
  - A message with an error in its form, for example JSON that core cannot read, gets the status 400 without a `Mount`.
- **A person without the right to a topic gets the status 403 with the text "Forbidden".** This is so if `Mount` returns the error of `ctx.Subscribe` over HTTP. Before, it was the status 500 with "Failed to initialize application state". The log has a warning with the topic, and the metrics count no error. On a WebSocket, the page stays open as before. If the ACL function returns an error, the status stays 500, because a fault of the database is no refusal.
  - If your `Mount` has `if !ctx.IsInitialMount()` around `Subscribe`, remove this guard. The page load then skips the check, so its HTML can show data to a person without the right. The older docs named this guard.
  - If the page must also open without the topic, compare the error with `ErrTopicForbidden` in `Mount`, as before. `docs/references/controller-pattern.md` has the code.
- **An update that is no reply has no `meta`.** Such an update comes from another tab or user, from `Async` or from `Stream`. It had `"meta": {"success": true}`, so the client opened and cleared a form that still waited for its own answer. A script that reads `event.detail.success` of `lvt:updated` gets `undefined` for such an update.
- **An update of a list row has only the values that changed.** It had all values of the row. When one value of a wide row changes, the message is now much smaller. The client does not need a change for this, but exact-format goldens with a `u` operation must be generated again.
- **A page needs less time.** Compared with v0.39.12, a click, a page load, a form and a push need 10% to 74% less time in our tests. A form with a file needs 2% to 23% less. The tests used real connections, with the memory store and with Redis.
- **`TempPath` has no folder with the name of the field.** This is only for a field without `Dir`. The file is still in a folder of its request or its connection, below `.uploads/.tmp`.
- **An open page uses less memory for its lists.** A list of 1,000 rows with four texts keeps about 58 KB on the server.
- **This version needs the client that it names.** With an older client, a list whose keys hold a special character or a `+` can lose rows. A page that loads the client with `{{lvtClientScriptURL}}` gets the correct one. A page that was open during the deploy keeps the old client until the user loads it again. Exact-format goldens with such a key must be generated again: a key in a list operation has its entities, and a `+` in an attribute such as `id` or `data-key` is `&#43;`, as on the first page.

### Security

Update soon if your app takes uploads. The first point is the most serious one, because a visitor without a sign-in can remove folders of the server.

- **A browser cannot remove or write a folder outside the upload folder.** The name of the folder for temporary files came from the session cookie, and a browser without a sign-in can change it. Now the name of the folder is random. Affected: v0.3.1 to v0.39.12.
  - With a changed cookie, a browser could make core remove any folder that the app can write to. This affects each app with an upload field in Volume mode, which is the default, also if the field has `Dir`. An app with `WithWebSocketDisabled` is safe from this.
  - Core could also write an uploaded file into a different folder. This affects apps with an upload field in Volume, Direct or Preview mode. An app whose fields are all Proxied or have `Dir` is safe from this.
- **A form post leaves no file below `.uploads/.tmp`.** Core wrote the files of a form there and removed them only when a WebSocket of the same session closed. In an app without a field in Volume mode, core never removed them. So a visitor could fill the disk of the server, also with an action that your app does not have. Affected: v0.3.1 to v0.6.0 and v0.8.16 to v0.39.12. This concerns apps with a field in Volume mode without `Dir`, or in Direct or Preview mode.
  - Now core removes these files at the end of the request. **If your app uses `TempPath` later, for example in a goroutine or in a later action, you must change it.** Move the file in the action that gets it, or set `Dir`.
    - An action that you start with `ctx.Publish` or `TriggerAction` is also later. Do not give it the path of such a file.
    - Core removes the whole folder of the file. If your app writes other files beside `TempPath`, for example a small preview image, move them too.
  - A file that came over the WebSocket still stays until its connection closes. A tab that closes no longer removes the file of a form post that still runs.
  - A file in a field with `Dir` still stays until your app removes it, also if no action of your app runs. If your app can get such a file from `GetCompletedUploads`, core removes it only in two cases. The browser cancels the upload, or, from this version, core refuses the form. For example, your action guard can refuse it.
  - Old files below `.uploads/.tmp` stay after the update. Remove them when no server with the old version runs.
- **A browser cannot make core remove a different file of your app.** A browser can cancel an upload over the WebSocket, also after its end. Core then removed the file in `TempPath`. If your app had set `TempPath` to a file of its own, core removed that file. In v0.39.11 and v0.39.12, this also happened if such an upload did not arrive complete. Now core removes only a file that it made for the upload. This concerns only apps that change `TempPath`, also in a presigner. Affected: v0.3.1 to v0.39.12.
  - If your app sets `TempPath` to a new file, for example a converted image, and the browser then cancels the upload, core no longer removes the new file. Your app must remove it. With `Dir`, the file that came from the browser also stays, as before.
  - If your app sets `TempPath` to `""`, core still removes nothing at a cancel.
  - A presigner can set `TempPath` of a Direct upload. In v0.39.11 and v0.39.12, core then removed that file at the end of each upload over the WebSocket, and the upload failed. Now the upload succeeds, and the file stays.
  - A browser could also add bytes to the file that a presigner names. Now core refuses them.
- **A form cannot fill the memory of the server.** In an app with a Proxied upload field or a field with `Dir`, core read all text fields and file names of a form. There was no limit for their sum. Now core refuses such a form with the status 413 if they have more than 42 MB together. Affected: v0.12.0 to v0.39.12.
  - Below this limit, the action now gets the whole text of each field. Before, core cut each text there after 1 MB. Other forms with files already have this limit from `net/http`.
- **A large number of files in one upload does not keep the server busy.** Core compared each file of an upload with all files before it. One message of 1 MB over the WebSocket can announce 30,000 files, and it took about 20 seconds. If the field already had as many files as `MaxEntries` allows, it took about 2 minutes. A form of 3 MB with 20,000 empty files for a field with `Dir` took about 10 seconds. Such a form was also slow in an app with a Proxied field. Now each takes less than 2 seconds. Affected: v0.39.11 and v0.39.12.
  - This affects each app with an upload field if `MaxEntries` is not set or is high. Set `MaxEntries` if each visitor can upload files.
- **A large form leaves no file in the temporary folder of the system.** If the files of a form have more than 32 MB, `net/http` writes a file `multipart-*` into this folder. Nobody removed it if a router or middleware gave core a copy of the request, or if an action panicked. So a visitor could fill the disk of the server. Affected: v0.3.1 to v0.39.12.
  - This affects apps behind `http.StripPrefix`, `http.MaxBytesHandler`, `http.TimeoutHandler`, or a router that calls `r.WithContext`, such as chi. It affects each other app if a visitor can make an action panic. An app without an upload field is affected too.
  - Now core removes the file at the end of the request. If your middleware reads the form before core, it must call `r.MultipartForm.RemoveAll()` itself.
- **A browser cannot give your app an address of its own as a Direct upload.** At the end of an upload without a WebSocket, core took any address from the browser as `ExternalRef`. An app that opens this address on its server could read an internal page for an attacker. Affected: v0.14.0 to v0.39.12.
  - This affects each app with an upload field, in each mode, also if its pages use a WebSocket. The app is at risk if a completion action opens or shows `ExternalRef`.
  - Now core takes only an address that it gave to this session and user, on this page, for this field and file name. For any other address, the field gets an error. The address is good for 24 hours, and not after `ctx.EndSession()`.
  - Core does not store these addresses. The browser gets each one as an encrypted text and sends it back at the end. The browser can neither read nor change it.
  - **Update the client at the same time.** A client of before does not send this text. Without a WebSocket, each Direct upload then gives "the upload is not known or too old, upload the file again".
  - **If you run several servers without sticky sessions, use `WithPubSubBroadcaster`.** Without it, an upload over HTTP can end only on the server where it started. After a restart of this server, it cannot end. With `RedisBroadcaster`, all servers share one secret in the Redis key `livetemplate:secret`. Whoever can read this key can make such addresses.
  - A broadcaster of your own can share the secret too, with the new optional interface `pubsub.KeySharer`.
  - A page is the path of its URL. If the user goes to a different path during an upload without a WebSocket, core refuses the file at its end.
  - Core also refuses the file if the session or the user changes during the upload, for example at a sign-in. The same happens if the browser keeps no cookies.
  - Without a WebSocket, the completion action gets the type and the size that the browser sent at the start. It does not get a change that your `Presigner` made to them. Core refuses a file with a type of more than 255 characters, in each mode.
  - Without a WebSocket, one choice can have at most 1,000 files, also if `MaxEntries` is not set.
  - If a Direct upload without a WebSocket runs while you update core, the user must upload the file again.
- **`WithActionGuard` also checks the start of an upload without a WebSocket.** Before, core answered such a start on a page whose guard refuses everything. For a Direct upload, this answer has a signed address that can write to your storage. Affected: v0.37.0 to v0.39.12.
  - This affects each app with `WithActionGuard` and an upload field.
  - The guard now sees the action `upload_start` over HTTP, as over a WebSocket. If your guard allows actions by name, allow `upload_start` for the visitors who can upload.
- **Only the user of the server can open the folder of an upload without `Dir`.** Before, each user of the computer could read these files. The mode of the file is the same, so it does not change for a file that your app moves. If a different program must read `TempPath`, set `Dir`.
- **The user does not see an internal error of your storage.** If a `Presigner` returned an error, the browser got its text, for example with the address of the storage. If core could not create the file of an upload, the text had a path of the server. Now the user sees "the server cannot take this upload now", and the server log has the cause. To show a text of your own, return `livetemplate.NewFieldError(field, err)`. This is also true for the file of a form post. The text of an error from `OnUpload` still shows on the page, as the one of an action does, so do not return an internal error there.

## [v0.39.12] - 2026-12-25

### Added

- **`WithMaxMessageSize` sets the size limit of one message from a browser.** The default is 1 MiB. If an app sends larger messages, for example a long text in a form, set a higher limit.

### Fixed

- **A browser cannot fill the memory of the server with one large message.** Core read each WebSocket message and each JSON body whole, without a limit. Now it stops at the limit. The connection then ends with the code 1009, or the HTTP answer has the status 413. Chunks of an upload always fit.
- **Many small uploads at once all succeed.** About 20 small files at the same time could fill the queue of the connection. Core then closed the connection, and the uploads were lost. Now an answer to the browser waits for room in the queue, for up to 5 seconds.

### Changed

- **An app that brings its own WebSocket library needs a `SetReadLimit` method on its connections.** Without it, the size limit does not work for that app, and core writes a warning to the log. gorilla/websocket has this method.

## [v0.39.11] - 2026-12-24

### Security

- **A browser that takes no more bytes no longer blocks the other browsers.** When its queue was full, core waited for its socket while it held the lock of all connections. Thus, no other browser got a page. A laptop that sleeps could cause this, and also a client on purpose. Now core waits without the lock, and closes the socket after 5 seconds.
- **A file cannot get more bytes than the client announced.** `MaxFileSize` was compared only with the announced size, so a client could announce a small file and send a large one. Now such an upload ends, and its file is removed.

### Fixed

- **A large or fast upload over the WebSocket arrives whole.** The limit for messages per second (`WithMessageRateLimit`, 10 by default) also counted the chunks of a file and dropped some of them. The action then got a shorter file as complete. Now the messages of an accepted upload do not count, up to the number that a file of this size needs.
- **An upload with missing bytes is an error, not a complete file.** Core compares the received size with the announced size. If they differ, core removes the file, the action does not run, and `{{.lvt.UploadError "field"}}` shows the error.
- **A tab that closes no longer removes the upload of another tab.** The uploads of one session shared a folder for temporary files, and core removed this folder when a tab closed. Now each connection has its own folder. A part of a file no longer stays in `UploadConfig.Dir` when the connection ends.
- **A refused file no longer takes a place of `MaxEntries`.** With `MaxEntries: 1`, a file that was too large stopped each later upload to the same field until the next page load. Also, the error now goes away when the user uploads again.
- **A page that missed a message gets no later one.** When the queue of a slow browser was full, core dropped a message and could still send the next one, so the page could show wrong content. Now the connection ends at the first dropped message, and the client connects again.

### Changed

- **`WSConn.Close` can be called while `WriteMessage` runs, and must end that write.** This matters only for an app that brings its own WebSocket library. gorilla/websocket does this.

## [v0.39.10] - 2026-12-21

### Fixed

- **A slot that shows the same rows in one of two lists shows the new list.** For example, `{{if .Grid}}{{range .Tasks}}<b data-key="{{.ID}}">…{{else}}{{range .Tasks}}<i data-key="{{.ID}}">…{{end}}`. When the list changed and the rows kept their keys and values, the update was empty, and the page kept the old list. Now the whole list is sent when its row template changes.

### Changed

- **Pages use client 0.39.8.** It adds the `updateDocumentTitle` option, for a client embedded in a page that it does not own. The default keeps the earlier behavior.

## [v0.39.9] - 2026-12-21

### Security

- **Live updates escape each value for its context, as the first page does.** An update escaped every value as HTML text, and it sent `template.URL`, `JS`, `CSS`, `HTMLAttr` and `HTML` values as they were. So a value in a link, an event attribute, an unquoted attribute, a style, a script, `srcset` or an attribute name could carry script into the page. The first tree on a WebSocket connect had the same problem, so a page was open on load. Now html/template escapes the update program once per template, and each slot runs the escaper chain that html/template chose for it, on the value with its type. A typed value is trusted only in the context its type names.
- **The HTML fallback keeps the escaping of text.** A template that the update program cannot build, for example one with `{{break}}` or `{{continue}}`, is served from html/template's output. Its text was decoded when it was parsed and written back as markup, also in a `<textarea>`. The text is now escaped again.

### Fixed

- **A field marked `data-lvt-redact` keeps its value in the browser in every message (client 0.39.7).** Before, five kinds of message still carried the value. They are an `lvt-on:input` on a field with no `name`, a field tied to its form with `form=`, an upload by `lvt-upload-with`, a message sent before the socket opened, and `client.send`. The client now sends the placeholder in all of them.

### Changed

- **Update bytes change once.** Attribute slots get the entities of the first page (`+` becomes `&#43;`, a space in an unquoted attribute becomes `&#32;`), and JS and CSS comments leave the statics. A slot in a double-quoted attribute whose name `keys.FindKeyAttr` takes for a key (`id`, `key`, `data-id` and others, matched by suffix) keeps `+`. Row keys that are content hashes change once. Exact-format goldens that hold such bytes must be generated again.
- **The update program is built once for each template, when it is first needed.** `Funcs` makes it stale, so it is built again after a change of funcs. `Clone` builds it on the master, so every session shares it. If it cannot be built, the template goes to the HTML fallback without being parsed again on each render, and the reason is logged once, when the build fails. A template that fails later, when its tree is built, as one with `{{break}}` does, is logged once for each session.

## [v0.39.8] - 2026-12-20

### Fixed

- **A checkbox or radio shows the server's change** (client 0.39.6). When another tab or person saved, the open page kept the old state, and its next submit could send that state back. A box that the user has changed still keeps the user's choice.

## [v0.39.7] - 2026-12-20

### Fixed

- **A list shows its new order when rows also come or go.** When one update added or removed rows and also moved the others, the server did not send the new order. The moved rows stayed in their old places until a reload. The order is now sent whenever the rows that stay change places.
- **Lists keep their whitespace, focus and rows in live updates (client v0.39.5).** A row that was added, moved or removed could lose the space to its neighbour. Focus could jump to another field with the same name. Rows could go stale or disappear when a key was on the page twice, and a reorder lost a row whose key has an escaped character such as `a&b`.

### Changed

- **Two lists with the same keys update faster (client v0.39.5).** With 1,000 rows in each, an update of one of them takes about 5 ms instead of 16 ms.

## [v0.39.6] - 2026-12-19

### Fixed

- **A page that is only a list shows its items in live updates.** It was broken for a template that is one `{{range}}` with nothing around it. A full page whose `<body>` is one `{{range}}` had the same problem, with or without line breaks around it. The first load was right, but a live update showed a single empty item. The list is now sent in a slot of the page, as when there is other content around it.
- **A list keeps its place beside other content (client v0.39.4).** This is about a list with `data-key` that shares its parent element with other content. A live update could put new rows after a footer or before a heading. It could also leave the text beside the list unchanged. When two lists had the same keys, an update of the second one emptied it. The client now changes only the list's own rows, and it also updates what is beside them. Because a second list in the same parent is no longer skipped, an update there takes longer than before. Other list updates take about as long as before, or less.

## [v0.39.5] - 2026-12-19

### Fixed

- **The first item of a list replaces the list's `{{else}}` text.** The HTML of a `{{range}}…{{else}}…{{end}}` was merged into the page around it while the list was empty. When the `{{else}}` showed exactly one value, such as `<p class="empty">{{.NoItems}}</p>`, the first item landed inside that `<p>`, and the page stayed broken until a reload. Inside another list, the values of a row with an empty list could move to the wrong place. The `{{else}}` now has its own slot, as with `{{if}}` and `{{with}}`.

## [v0.39.4] - 2026-12-19

### Fixed

- **A link that leads to a redirect shows the right page (client v0.39.3).** When a click on a link was answered with a redirect, the page kept the link's own address. The live connection opens for that address, so the server rendered the page that the redirect had left, and the right page was replaced a moment after it showed. The page now has the address where the redirect ended, with the link's `#fragment`, also after back and forward. An app that calls `ctx.Redirect` in `Mount` needs no change.

## [v0.39.3] - 2026-12-19

### Fixed

- **A list item is no longer left on the page after an update.** A fixed attribute in a `{{range}}` body, such as `data-testid="list"` or `id="list"`, was read as the item's key, because only the text `id="` was looked for. The item was then keyed by the first value after it. When that value was a nested list, the server removed an item the client could not find, and the page showed the old item and the new one. Now only an attribute with a template value, such as `data-key="{{.ID}}"`, is a key.
- **Rows with only a fixed attribute need a `data-key` for small updates.** Some of them were keyed by their first value by accident. They now have no key, like any other row without one, so a change sends the whole row. Add `data-key="{{.ID}}"` to send only what changed.

## [v0.39.2] - 2026-12-19

### Fixed

- **A WebSocket handshake sets the session cookie.** The handler set the `livetemplate-id` cookie before the upgrade, but the upgrade wrote its own response and left the cookie out. A browser whose first request to the app was a WebSocket, as with a page that another server rendered, held no cookie and got a new session on every connect. The handshake now carries the cookies set before the upgrade.

## [v0.39.1] - 2026-12-19

### Fixed

- **A WebSocket connect no longer stalls for 2 seconds when the Redis connection is replaced.** A subscribe that was waiting for Redis to confirm it on the old connection waited the full 2 seconds before it tried the new one, which delayed the first render. It now moves to the new connection at once.

## [v0.39.0] - 2026-12-19

### Added

- **`WithNotFoundHandler` shows your own 404 page.** It answers a Mount that returns `ErrNotFound` on a page load, and an HTTP POST that `WithActionGuard` refuses with `ErrNotFound`, in place of Go's plain "404 page not found". The response stays a 404 whatever status the handler writes, and headers set before it, such as a cookie from Mount, stay. A request that asks for JSON, as the client's fetch calls do, still gets the plain 404.
- **`WithStaticPage()` renders a template as a plain page.** `Execute` leaves out the live wrapper, so the client does not connect. Use it for a page that never updates, such as a 404 page in the app's layout. Without it, the client opens a WebSocket for the missing address and its loading bar never ends.

## [v0.38.0] - 2026-12-18

### Changed

- **Breaking: a field asks for tab sync with `lvt:"persist,sync"`.** From v0.35.0 to v0.37.2 every `lvt:"persist"` field followed the session's other open tabs. Values that belong to one tab followed too, such as a search or the row that a delete dialog asks about. Now `lvt:"persist"` only saves the field, as it did before v0.35.0. Add the word `sync` to each field that must follow. A tab that follows takes only those fields and keeps its own value of the others.
- **An unknown word in the tag no longer drops the field.** `lvt:"persist,snyc"` still saves the field, and one warning in the log shows the tag and the words it accepts.

### Removed

- **Breaking: `WithTabSyncDisabled()`.** Delete the call. No field syncs without the `sync` word.

## [v0.37.2] - 2026-12-18

### Fixed

- **A message published right after a WebSocket connects is no longer lost with Redis.** The Redis broadcaster sent each per-connection SUBSCRIBE without waiting for Redis to confirm it. A server action or broadcast published from another instance in that moment could be dropped. Each subscribe now returns once Redis confirms it. If no confirmation arrives in 2 seconds, it logs a warning and continues as before.
- **A server action delivered through Redis is no longer undone by the user's next action.** It ran outside the connection's event loop. The loop kept the old state, and the next client action started from it. It now runs in each connection's event loop, like group actions, topic actions and an in-process `TriggerAction`. A `ctx.Subscribe` inside such an action no longer stalls the Redis receive loop. As with other dispatched actions, a server action that returns an error leaves the state unchanged and sends no update.

## [v0.37.1] - 2026-12-18

### Fixed

- **A successful submit unticks the checkboxes the user ticked.** The pinned client is now v0.37.0. After a successful submit the form resets, but a checkbox the user ticked stayed ticked and a radio group stayed on the user's choice. They now go back to what the server rendered. A failed submit still keeps them.

## [v0.37.0] - 2026-12-18

### Added

- **`WithActionGuard(func(*Context) error)` checks every action a client sends.** It runs before each WebSocket action, HTTP POST action, and upload start and completion, and only for an action the controller has. A multipart POST passes it before any file part is staged. An error refuses the action: the method does not run and the state stays as it was. `ErrNotFound` answers an HTTP POST with 404; any other refusal shows as the `_general` error, and a WebSocket stays open. Mount, navigation and server-triggered actions are not guarded. See "Checking every action with one guard" in the controller reference.

### Fixed

- **Typed form values survive an element inserted mid-form.** The pinned client is now v0.36.2. When a re-render inserted an element in the middle of a form, such as a warning after a failed submit, the fields after it lost what the user typed. The client now pairs a named field by its name, and a field whose value attribute did not change keeps the user's text. A changed `value` attribute or `data-lvt-force-update` still applies the server's value.
- **A client can no longer run `Mount`, `OnConnect` or `OnDisconnect` by naming it as an action.** They have the action signature, so `{"action":"mount"}` ran Mount. They are now never actions.

## [v0.36.1] - 2026-12-17

### Fixed

- **A variable assigned inside a range or with keeps its value after it.** In `{{$seen := false}}{{range .Items}}{{$seen = true}}{{end}}{{if $seen}}…{{end}}`, the page's live tree treated `{{$seen = true}}` as a new variable inside the loop, so the `if` after it saw `false`, while html/template sees `true`. An assignment now sets the variable where it was declared, as text/template does, and a range whose body assigns builds its items in order. `{{$x := …}}` inside a range still declares a new variable.

## [v0.36.0] - 2026-12-16

### Added

- **Mount on a page load can set cookies, redirect and answer 404.** Its context now carries the HTTP request and response, as an HTTP post action's does, so `ctx.SetCookie`, `ctx.Redirect` and an authenticator's `SignIn` work there. When Mount redirects, the page does not render. A new `livetemplate.ErrNotFound`, returned from Mount on a page load, makes the page answer 404 instead of 500. Mount on a POST and on the WebSocket is unchanged.

### Changed

- **`ctx.IsHTTP()` and `ctx.Request()` now answer for Mount on a page load too.** Code that used them to tell an action from Mount should ask `ctx.Action() != ""` instead.

## [v0.35.0] - 2026-12-16

### Added

- **A `lvt:"persist"` field follows the session's other tabs.** When an action changes a persist field, every other open tab of the same session on the same path takes the new value and runs `Mount` again. An app no longer needs `Subscribe(SelfTopic())`, a `Publish` in each action and a sync action to keep a user's tabs in step. Untagged fields stay in their own tab, and a tab of another session or another path gets nothing. `Subscribe` and `Publish` are unchanged, for other users, other devices and data outside persist fields. See the session reference.
- **`WithTabSyncDisabled()`** turns that off, so each tab keeps its own value until it reloads.

### Changed

- **Two tabs no longer hold different values of a persist field.** Before, a tab kept its own value until it reloaded. An app that relied on that passes `WithTabSyncDisabled()`.
- **Breaking: `SessionStore.Set` returns an error.** A custom store must add the return value: `nil` when the state was stored. The library logs a failed save and does not tell the other tabs to read the store.

### Fixed

- **A Redis write that failed once is now sent again.** `RedisSessionStore` retried with an empty pipeline, so the retry sent nothing and reported success. The state was lost with no log line.
- **A read from Redis no longer sees a half-written session.** `RedisSessionStore.Set` deletes the key and writes it again. Both now run in one transaction.
- **A failed read from Redis is logged.** Before, the session looked empty and nothing said why.

## [v0.34.1] - 2026-12-15

### Fixed

- **A range whose `{{else}}` is itself a range** now switches lists correctly. When the outer list emptied, the update reused the outer list's markup for the inner list's items, so the page showed the new values inside the old markup. The diff now sends the new range whole when the two ranges render different item templates.

## [v0.34.0] - 2026-12-15

### Added

- **The page title updates live.** A full page whose `<title>` holds template actions, such as `<title>({{.Unread}}) Inbox</title>`, now sends the new title text in an update whenever an action or a push changes it, and the client sets `document.title`. A static title is never sent. Needs client 0.33.1, which this release pins. See the tree update specification, section 2.6.

## [v0.33.1] - 2026-12-13

### Fixed

- **Client 0.33.0:** a keyed list no longer loses its rows when one update also adds content before it, such as a new card above a list of orders (livetemplate/client#186).

## [v0.33.0] - 2026-12-13

### Added

- **`CookieAuthenticator.SignIn` and `SignOut`** set and remove the cookie
  that the authenticator reads, so an app writes the cookie name once. The
  cookie is always `HttpOnly`, `SameSite=Lax` and on `Path=/`, and it is
  `Secure` on every HTTPS request. `WithAuthCookieMaxAge` sets its lifetime;
  without it the browser drops the cookie when it closes. `SignOut` expires
  the cookie with the same attributes, so it also removes a cookie whose
  name starts with `__Host-` or `__Secure-`. Both methods return
  `ErrNoHTTPContext` on a WebSocket action, and an error for a cookie name
  or token that is not valid in a cookie.

## [v0.32.0] - 2026-12-11

### Changed

- **`Close(UserTopic(id), reason)` ends every page of that user.** It used
  to reach only pages that called `ctx.Subscribe(ctx.SelfTopic())`, so a
  page that forgot the subscribe stayed open after a sign-out. With a
  broadcaster, each signed-in connection now listens on its user topic's
  channel, so a `Close` on one instance reaches the user's pages on the
  others. Each instance holds one Redis channel for each signed-in user
  it serves. `Publish` and `Remount` on a user topic still reach only
  the pages that subscribed (#588).

### Fixed

- **A normal WebSocket close no longer logs a warning.** The socket was
  closed twice: once when the connection was unregistered, and again by
  the handler, which then logged `use of closed network connection`. The
  handler now closes it only when it returns before registering (#586).
- **"Client disconnected" logs the right count.** It is logged after the
  connection is unregistered, so `remaining_connections` leaves out the
  connection that closed (#585).

## [v0.31.0] - 2026-12-10

### Added

- **`ctx.ConnectRequest()` returns the request that opened the page.** On
  an HTTP request it is that GET or post. Over the WebSocket it is the
  connection's upgrade request, for Mount on connect, every action, a
  remount and a peer action on that connection. It gives the client's
  address, headers and cookies where `ctx.Request()` is `nil`. Its body is
  always empty, so reading it cannot take a form post from the action
  (#587).

### Fixed

- **A full page's trailing `<script>` tags no longer reach live updates.**
  The page wrapper ends before the `<script>` tags at the end of `<body>`,
  but the first WebSocket update included them. The client then added a
  second copy of each tag inside the wrapper. Live updates now stop where
  the wrapper stops (#595).

## [v0.30.2] - 2026-12-10

### Added

- **`SetFlashCookie(w, messages)` gives a page a flash message from a plain
  `http.Handler`.** The handler calls it before it redirects to the page,
  as an action calls `ctx.SetFlash` before `ctx.Redirect`. An OAuth2 return
  route, for example, is a plain handler.

## [v0.30.1] - 2026-12-09

### Fixed

- **A form post's field errors stay on the page when the client connects.**
  A plain form post (for example with `lvt-form:no-intercept`) that failed
  validation re-rendered the page with the errors inline. The page's
  WebSocket then connected and rendered without them, so with JavaScript on
  the errors vanished moments after they appeared. The connect now keeps
  them, as it already kept the flash of a redirect.
- **`ClientScriptURL` serves client v0.30.0**, which warns in debug mode
  when two elements share a key, and no longer lets an unknown
  `lvt-fx:animate` mode block a later correction.

## [v0.30.0] - 2026-12-07

### Added

- **`Context.Request()`** returns the request of an action that arrived as an
  HTTP POST, for the client's address and headers. It is nil on a WebSocket
  action and in `Mount`.

### Fixed

- **A flash set before `ctx.Redirect` shows on the next page** (#589). It was
  lost.
- **`ClientScriptURL` serves client v0.29.3**, which keeps a form's submit
  button locked when a render arrives while the request is still running,
  and unlocks a form that has a control named `reset` (client v0.29.2 left
  such a form locked after its first submit).

## [v0.29.2] - 2026-12-06

### Fixed

- **`ClientScriptURL` serves client v0.29.1.** The pin was still on v0.27.1,
  so pages on the documented `<script>` path missed client v0.29.1:
  `lvt-guard`, and a range insert that adopts a keyed row the page already
  made instead of showing it twice.
- **A plain form post runs its button's action beside an empty input.** With
  JavaScript off, a `<button name="add">` arrives as `add=`. When an input of
  the form was also empty, core could not tell which field was the button, so
  no action ran and the post redirected with no error. Of the empty fields,
  the one that names an action of the controller is now the button.

## [v0.29.1] - 2026-12-04

### Fixed

- **`Remount` works with `WithTopicACL`.** The re-run `Mount` had no HTTP
  request, so a topic ACL refused its `Subscribe` to a developer topic, and
  the remount failed with only a warning in the log. The ACL now gets the
  connection's WebSocket upgrade request, as on connect.

## [v0.29.0] - 2026-12-04

### Added

- **`NewCookieAuthenticator(name, lookup)`** identifies users by a token cookie
  that the app's own sign-in sets. A signed-in user's group is `user:` plus
  their ID; a signed-out request, or a token `lookup` rejects, gets the
  anonymous group. A `lookup` error wrapping the new `ErrAuthUnavailable` fails
  the request with 401 instead.
- **`LiveHandler.Remount(topic)`** runs `Mount` again on every connection
  subscribed to `topic` and sends the diff, so an app whose data changes
  outside livetemplate loads it in `Mount` alone. The connection keeps its
  query params. A full dispatch queue never drops a remount.
- **`LiveHandler.Close(topic, reason)`** ends every connection subscribed to
  `topic` with close code `WSCloseByServer` (4000), and closes the socket
  itself if the client ignores the frame. It never goes through the dispatch
  queue, so a busy page cannot miss it.
- **`livetemplate.Stream(ctx, key, subscribe, apply)`** feeds the events of a
  channel into one connection until it closes. livetemplate runs the read
  loop, waits for room instead of dropping events, and a restarted key
  replaces the old stream.
- **`WithUploadResolver`** changes a declared upload's limits while the app
  runs, from the next page load.

### Changed

- **`New` reads the `LVT_*` environment variables** before the options passed
  in code. A variable that is not set changes nothing; an invalid one makes
  `New` return an error.
- **`LoadEnvConfig` defaults `ShutdownTimeout` to 0**, the same as `New`, not
  30 seconds. Set `LVT_SHUTDOWN_TIMEOUT` to cap `Shutdown`.
- **The `LiveHandler` interface gains `Remount` and `Close`.** A type that
  implements or mocks `LiveHandler` must add both.
- **`Publish` and `ctx.Publish` reject the reserved actions** `__remount__`
  and `__close__`; use `Remount` and `Close`.
- **An action error of type `map[string]error`** becomes field errors, one per
  key, through wrapping too. ozzo-validation's `validation.Errors`, which
  PocketBase returns, is such a type.

## [v0.28.0] - 2026-12-03

### Added

- **`WithShutdownTimeout(d)`** caps how long `handler.Shutdown(ctx)` waits for
  connections to close. An earlier deadline on `ctx` still wins.
  `LVT_SHUTDOWN_TIMEOUT` now sets it through `EnvConfig.ToOptions()`, so a
  template built from the environment gets the documented 30-second default.
- **`WithMetricsDisabled()`** turns metrics off: nothing is recorded and
  `MetricsHandler()` answers 404. `LVT_METRICS_ENABLED=false` now sets it
  through `EnvConfig.ToOptions()`.
- **`EnvConfig.SlogLevel()`** returns `LVT_LOG_LEVEL` as a `slog.Level`. The
  library logs through the default `log/slog` logger and does not set its
  level, so pass this to the handler you install with `slog.SetDefault`.
- **`UploadConfig.ChunkSize` reaches the client.** The reply to the client's
  `upload_start` message carries it as a top-level `chunk_size`, in bytes. The
  field is omitted when `ChunkSize` is 0. Client v0.27.1 reads it.

### Changed

- **Pinned client is now v0.27.1** (`ClientVersion`). It reads `chunk_size`,
  matches a scoped `lvt-el:` or `lvt-fx:` trigger to its action in any casing,
  and no longer reads `lvt-persist`, which had no server handler.
- **An empty string bound to a number or bool field counts as absent.** The
  field keeps its zero value and a pointer stays nil, where `Bind` returned a
  decode error before. An optional number input left empty submits `""`.
- **`GetString` returns a number in the form the client parsed it from.** That
  differs from before only at or above 1e21 and below 1e-6, where it now gives
  `1e+21` and `1e-7` in place of the expanded digits.

### Fixed

- **`SessionStoreHealthChecker` passes on a healthy `RedisSessionStore`.** The
  check had no case for the raw JSON that the Redis store returns, so it always
  failed with `unexpected type []uint8`. It also left its test key behind when
  it failed; the key is now deleted on every exit.
- **The 15 Prometheus metrics that never changed now move.**
  `connections_active`, `groups_active`, `actions_processed_total`,
  `templates_executed_total`, `trees_built_total`, `trees_diffed_total`,
  `errors_total`, `full_tree_sends_total`, `dynamics_only_sends_total`,
  `fingerprint_mismatches_total`, `update_payload_bytes` and the four duration
  summaries are recorded from the connect, dispatch, render and send paths. The
  summaries report real `_sum` and `_count` values, and durations under a
  millisecond no longer read as zero. See
  [What Each Metric Counts](docs/guides/OBSERVABILITY.md#what-each-metric-counts).
- **`IsNewConnect()` and `IsReconnect()` answer inside a `__navigate__`
  re-mount.** Both were false there. They now report how the WebSocket
  connected, as the godoc says. `IsInitialMount()` stays false.
- **`Bind` accepts a form value whatever type it arrived as.** `9.50` typed
  into a number input failed with `readNumberAsString: invalid number`, and
  `90210` typed into a text input failed with `ReadString: expects " or n`. The
  client sends a value as a JSON number only when the number prints back as
  typed, so `9.50` arrived as a string and `90210` as a number, and `Bind`
  decoded both strictly. A form posted without JavaScript sends every field as
  a string, so there every number and bool field failed. `Bind` and
  `BindAndValidate` now convert a scalar to the type of the field it lands in.
  A string is parsed into a number or bool field. A number or bool becomes its
  text in a string field. A string bound to a string field is never changed, so
  `01234` keeps its zero.

## [v0.27.2] - 2026-12-02

### Changed

- **Pinned client is now v0.27.0** (`ClientVersion`), so `ClientScriptURL`
  serves the client fix that renders a value starting with `{{` and ending with
  `}}` as sent.

### Fixed

- **Signing out no longer leaves the browser in the user's session.** The
  handler wrote every session group into the `livetemplate-id` cookie, signed-in
  ones included. So an authenticator that keys signed-in users on their user ID
  and falls back to `AnonymousAuthenticator` put the user ID in the cookie, and
  after sign-out the browser kept that user's state. The handler now skips the
  cookie for a signed-in request unless its group is an anonymous one.
- **An anonymous request can't claim a signed-in user's group.**
  `AnonymousAuthenticator` now mints `anon-` group IDs and ignores a cookie
  value without that prefix. Before, setting `livetemplate-id` to someone's
  user ID joined their group under the same kind of authenticator. Existing
  anonymous sessions start fresh once, because their cookies lack the prefix.
- **A flash message after a full form POST stays on the page.** After the
  POST-redirect-GET, the GET read the `lvt-flash` cookie and deleted it. The
  page's WebSocket then connected with no flash and rendered the slot empty, so
  the message flashed up and vanished. The GET now hands the message to the
  next WebSocket connect for the same session, within ten seconds.

## [v0.27.1] - 2026-11-24

### Fixed

- **A page that uses a recursive template keeps its trailing scripts outside
  the live wrapper.** The `{{define}}` blocks for recursive templates were
  appended after `</html>`, in the same text the wrapper was injected into, and
  their tags reset the scan for trailing `<script>` tags. So the `data-lvt-id`
  wrapper closed after the scripts, and they became part of the region the
  client morphs. The blocks now stay out of the page's text: only the template
  parses get them.

## [v0.27.0] - 2026-11-23

### Changed

- **Breaking: repeated statics are sent once per message.** The live handler
  now puts each statics array that occurs at least twice in a message into a
  top-level `"S"` table. Each repeat becomes `"s": <index>` (spec §2.5).
  A range whose rows are wrapped in a conditional repeated the row's markup in
  every item; in prereview that halves the update data for a file switch. The
  table lasts for one message, so the client keeps no cache. With WebSocket
  compression on, the network saving is smaller (about a quarter).

  **Upgrade the client with the module.** Only `@livetemplate/client` v0.26.0
  or later reads the table; an older one renders a broken page. Apps that load
  the bundled client (`ClientScriptURL`) get the right one. An app that
  self-hosts the client must update it in the same deploy, and tabs left open
  across the deploy need a reload. `Template.ExecuteUpdates` still returns the
  tree without the table; only what the live handler sends changes.

## [v0.26.1] - 2026-11-23

### Fixed

- **An `{{if}}` that flips inside an item of a nested range updates that item
  only.** The whole outer range used to go out again. A nested range's `["u"]`
  carries the flipped slot's statics, and the outer item's diff rejected any
  statics it couldn't explain. In prereview each comment card sits in a code
  line, so editing, closing a box, or an agent's reply resent every line (about
  105 KB of uncompressed update data each on a 420-line diff). Now the outer
  `["u"]` carries the inner one. Statics inside a new node, including a new
  range that appears with it, ride along too.
- **A run of four or more items inserted in one place is one insert.** It used to
  resend the range. Each new item counted its predecessor as an insertion point,
  even a new one, so a contiguous run of four went over the three-point cap. Now
  a run counts once. Scattered inserts at four or more places still resend the
  range.

## [v0.26.0] - 2026-11-23

### Added

- **`WithActionAttributes` declares custom attributes whose value is an action
  name**, such as `lvt-x:rating="SetRating"` whose handler sends its value.
  Their values join the wired-action set, so `ctx.Publish` warns when it
  publishes one of those names, as it already does for `<button name>` and
  `lvt-on:`. Names match case-insensitively, only double-quoted values are
  read, and `New` returns an error for a malformed name or one starting with
  `lvt-on:` (#473 Phase 5).

## [v0.25.15] - 2026-11-23

### Fixed

- **An `{{if}}` that flips inside one range item updates that item, not the
  whole range.** The item's fingerprint covers everything nested in it. So a
  flip failed both range paths: stream mode's same-shape check, then the
  per-item check. Every item then went out again with its markup. In prereview
  each code line is a range item with a cursor conditional, so one ArrowDown
  resent the file: about 490 KB of uncompressed update data per keystroke on 300
  lines, now about 300 bytes.
  The changed item now gets a `["u"]` that carries the flipped slot's new
  statics. A new item of another shape gets an `["a"]` or `["i"]`. An item whose
  own template changes still resends the range.

### Changed

- **A `["u"]` may carry statics inside a nested node** whose shape is new to the
  client, never at the item's own level. The tree-update specification and the
  fuzz `UpdateMinimality` invariant say so. Clients already merge them: the
  TypeScript-oracle fuzz suite finds no divergence.

## [v0.25.14] - 2026-11-22

### Fixed

- **An `{{if}}` that flips inside another conditional sends only itself.** Each
  nested node was compared by a fingerprint of everything below it. So one change
  deep down made all its ancestors look new, and every enclosing branch went out
  again with all its markup, on every flip. A page whose body sits in one
  `{{if}}`/`{{else}}` resent the whole page each time a toast or panel appeared.
  In prereview that was about 40 KB of uncompressed update data per flip on a
  small review and 420 KB on a large one (prereview#273). A nested node is now
  compared by its own markup and filled slots, and a change below it is diffed
  in its own slot. A node holding a range still goes whole when its structure
  changes (#489).

## [v0.25.13] - 2026-11-22

### Fixed

- **A range item whose whole body is another range now renders** (#554).
  Each outer item lost its content, as in
  `{{range $w := …}}{{range $p := …}}…{{end}}{{end}}`. Every item then got
  the same key, and the page showed nothing.
  The inner range is now kept, as it already was when a tag wrapped it.
- **Repeated plain values in a range get their own keys (#554).** Items are
  keyed by a hash of their content. A word that appears twice gave two items
  one key, so every update resent the whole range. The second and
  later copies now get `-2`, `-3` and so on, and every other key is unchanged.
- **A range over a map visits its keys in sorted order**, as Go's
  `text/template` does. The order was Go's random map order, so it could
  differ between the first page and live updates, and every update sent a
  reorder.
- **`and` and `or` stop at the argument that decides them (#554)**, as Go's
  `text/template` does. A later argument is no longer evaluated, so
  `{{if and (ge (len .S) 7) (eq (slice .S 0 7) "http://")}}` no longer
  panics on a short `.S`. A page's own function named `and` or `or` is still
  called with every argument.

## [v0.25.12] - 2026-11-22

### Removed

- **The embedded client is now 0.25.12, which no longer ships prereview's
  attribute handlers.** `lvt-fx:area-select`, `lvt-fx:region-select`,
  `lvt-fx:text-select`, `lvt-fx:viewport-report`, `lvt-fx:proxy-bridge`,
  `lvt-fx:preview-bridge`, `lvt-fx:url-hash`, `lvt-fx:resize`,
  `lvt-fx:auto-click` and `lvt-spy` now live in prereview's own bundle, which
  registers them through `window.lvtAttributes` (#473 Phase 4, client #172).
  `lvt-fx:iframe-autoheight` is gone; nothing used it. The minified bundle is
  31 KB smaller. A page that still uses one of these without a bundle that
  registers it gets the "no attribute handler claims it" warning after `load`.

### Changed

- **A low-level handler that omits `claims` now claims its own `name`**, as the
  built-ins already did (client #172). Before, such a handler claimed nothing
  and the census warned about its attribute. `claims: []` still claims
  nothing.

### Fixed

- **`lvt-fx:scroll="bottom-sticky"` keeps following when one render adds many
  rows** (client 0.25.11, client #173). It used to decide from the position
  after the render, so a list that went from empty to 200 rows stopped
  following. The reader's own scrolling now decides.

## [v0.25.11] - 2026-11-21

### Fixed

- **A range item whose key holds a quote, `&` or `<` now updates in place.**
  Item keys come from the rendered template, where html/template had already
  escaped them, so `data-key="a\"b"` reached the client's range ops as
  `a&#34;b` and matched no item. An update or removal for such an item then
  left a stale row behind. Keys in range ops are now decoded first (#550).
- **The embedded client is now 0.25.10.** Because the focus manager built its
  `#id`, `[name="..."]` and `[data-key="..."]` selectors from raw values, an
  id, field name or key holding a quote, colon or bracket broke focus restore;
  every selector the client builds is now escaped (client #170). A checkbox or
  radio wired with `lvt-on:change` now also shows a change the server makes by
  itself (client #171).

## [v0.25.10] - 2026-11-19

### Fixed

- **A range item's key is the whole `data-key` value, not just its first part
  (#547).** A key with a prefix or several parts used to be cut down to its
  first dynamic: `data-key="row-{{.Old}}-{{.New}}"` became `{{.Old}}`. Items
  whose first part matched then shared a key. A live update to
  one of them was applied to another: in prereview, a comment draft typed on
  one diff line appeared inside another line. The key now includes every
  static and dynamic part, with a nested `{{if}}` written out as text. A key
  that is one plain value, such as `data-key="{{.ID}}"`, is sent as before.
- **Keys that still repeat resend the whole range.** When two items share a
  key, an update now replaces the range instead of patching the first item
  that holds the key.

## [v0.25.9] - 2026-11-18

### Fixed

- **An `lvt-on:*` click before the WebSocket opens is no longer lost.** The
  embedded client is now 0.25.9 (client #169), which sets up the `lvt-on:*`
  and `lvt-on:window:*` delegators before the handshake and queues what they
  send until a transport is chosen. Until then a form submit is left to the
  browser, so with the loading indicator off it still reaches the server as a
  native POST.

## [v0.25.8] - 2026-11-17

### Security

- **HTTP action requests get the same origin check as the WebSocket
  handshake.** This covers any request that can dispatch an action, which is
  every method but GET and HEAD. It gets a 403 when its `Origin` isn't the
  page's own or on `WithAllowedOrigins`. A request with no `Origin` header
  still passes, as on the WebSocket.
- **One origin policy per template, resolved in `New`.** The WebSocket and
  HTTP actions share it. Two combinations behave differently as a result:
  `WithDevMode` now allows any origin even when `WithAllowedOrigins` is set,
  and `WithPermissiveOriginCheck` now wins over a list instead of being
  replaced by it. A check installed with `WithGorillaCheckOrigin` or
  `SetCheckOrigin` is still used as is.

## [v0.25.7] - 2026-11-17

### Fixed

- **`ClientScriptURL` and `ClientStyleURL` now serve `@livetemplate/client`
  0.25.8, up from 0.25.7.** Custom attribute handlers now arm on the
  server-rendered markup before the WebSocket handshake. A click in that window
  is queued and sent once the client has chosen WebSocket or HTTP. Before, the
  page was clickable before any handler listened, so on a slow remote site an
  early click did nothing.

## [v0.25.6] - 2026-11-16

### Fixed

- **A `{{with}}` inside a `{{range}}` no longer shifts an item's values on a live
  update.** `{{with}}` now always yields one wrapped slot, like `{{if}}`. Before,
  its slot shape depended on the data, so in a range (one shared statics array) an
  item whose `with` differed from the first item's had its values land one slot to
  the right and the `with`'s markup dropped. Full renders were unaffected. This
  changes `{{with}}`'s wire shape; the client already handles it.
- **`ClientScriptURL` and `ClientStyleURL` now serve `@livetemplate/client`
  0.25.7, up from 0.25.6.** On a touch screen, the text-selection Comment button
  is pinned bottom-centre, clear of iOS's Copy callout, and it commits the range it
  was shown for, since iOS clears the selection on the tap (livetemplate/client#167).

## [v0.25.5] - 2026-11-16

### Fixed

- **A `<script>` early in `<body>` no longer pushes the page out of the
  wrapper.** The wrapper excluded body scripts by splitting at the first one,
  so everything after a leading or mid-body `<script>` was server-rendered
  outside the `data-lvt-id` wrapper. The first client render then filled the
  wrapper with a second copy of the page, and the stale server-rendered copy
  stayed visible after it. Now only the trailing run of top-level scripts (the
  client bundle at the end of `<body>`, typically) goes after the wrapper; a
  script with content after it stays in place.

## [v0.25.4] - 2026-11-15

### Fixed

- **`ClientScriptURL` and `ClientStyleURL` now serve `@livetemplate/client`
  0.25.6, up from 0.25.5.** That client release adds `ctx.signal` to a
  declarative attribute handler's context, an `AbortSignal` that aborts when
  the element disarms. Before it, a listener added in `onElementAdded`
  outlived the attribute: the element kept reacting after the server removed
  it, and re-adding the attribute stacked a second listener. Pass the signal to
  the listener: `addEventListener(type, fn, { signal: ctx.signal })`
  (livetemplate/client#166).

## [v0.25.3] - 2026-11-15

### Changed

- **`ClientScriptURL` and `ClientStyleURL` now serve `@livetemplate/client`
  0.25.5, up from 0.25.4.** That client release changes how
  `lvt-fx:region-select` handles a box drawn over an HTML preview's empty
  space: when the box touches no content block, the smallest enclosing wrapper
  block answers instead of the selection doing nothing. Preview bridges opt in
  by marking wrapper blocks `wrap: true`. Blocks without the flag behave as
  before (livetemplate/client#165).

## [v0.25.2] - 2026-11-15

### Fixed

- **`ClientScriptURL` and `ClientStyleURL` now serve `@livetemplate/client`
  0.25.4, up from 0.25.3.** That client release fixes an update that switches
  an `{{if}}`/`{{else}}` branch between a range and a non-range at the same
  position. The client used to merge the two nodes, kept the old range data,
  and dropped the new branch's content. It now replaces the node
  (livetemplate/client#164).

## [v0.25.1] - 2026-11-14

### Changed

- **`ClientScriptURL`, `ClientStyleURL` and their template funcs now serve `@livetemplate/client`
  0.25.3, up from 0.20.0.** The pin had stayed at 0.20.0 through v0.21.0 to
  v0.25.0, so apps that load the client through these helpers never got the
  client releases in between. This bump brings them all, including livetemplate#473's
  attribute handlers: registration from inline scripts (`window.lvtAttributes`),
  handlers armed at connect, `delegatedEvents`, and a console warning for
  `lvt-*` attributes nothing handles. Expect that warning to surface dead
  attributes in existing templates, such as `lvt-click` or `lvt-change`. See the
  [client CHANGELOG](https://github.com/livetemplate/client/blob/main/CHANGELOG.md)
  for v0.21.0 through v0.25.3.

## [v0.25.0] - 2026-08-15

### Changes

- docs: rewrite the guide and reference openers (#533) (c922f83a)
- test(census): pin associated-template coverage for separately-parsed sources (#473) (be26cab3)
- feat(census): advertise template lvt-* attributes so unhandled ones can warn (#473) (6f1bb1c1)



## [v0.24.0] - 2026-08-03

### Fixed

- **`ctx.GetBool()` now reads a checkbox on both transports.** It accepted
  `bool` and the strings `"true"`/`"false"` — and neither is what a checkbox
  actually sends. Over the WebSocket the client serializes a lone checkbox as
  `input.checked` (a bool; the `value` attribute is discarded), which worked.
  With the client not running, the browser posts the box's `value` attribute —
  `"1"`, or `"on"` when it has none — and `GetBool` read `false` for a ticked
  box. Since `GetString` does not accept a bool either, no accessor read a
  checkbox correctly on both paths, so a handler could not be written once and
  stay correct across them — the opposite of what the `progressive_enhancement`
  capability promises. `GetBoolOk` now accepts `"1"`/`"on"`/`"true"` as true and
  `"0"`/`"off"`/`"false"` as false (case-insensitive), plus numbers in every
  width `GetFloatOk` accepts — a numeric-looking hidden input is what the
  client's `parseValue()` turns into a number before sending it. `NaN` and
  `±Inf` are rejected rather than read as true, and a string that is neither
  boolean-shaped nor `1`/`0` (say `"2"`) stays unrecognized rather than being
  guessed at. An absent key still reads `(false, false)` — that is how an
  unchecked box arrives on the POST path, where it is not submitted at all.
  `docs/proposals/patterns.md` has documented `ctx.GetBool()` as the way to read
  checkbox state all along.

## [v0.23.0] - 2026-08-02

### Added

- **`LiveHandler.Func()` returns `ServeHTTP` as an `http.HandlerFunc`.** The
  value `Template.Handle()` returns already satisfied `http.Handler`, so
  `http.Handle`/`mux.Handle` worked, but the stdlib entry points that take a
  function — `http.HandleFunc`, and `ServeMux.HandleFunc` with Go 1.22 method
  patterns — required spelling out `handler.ServeHTTP`. `Func()` is that method
  value, so `http.HandleFunc("/counter", handler.Func())` and
  `mux.HandleFunc("GET /counter", handler.Func())` read naturally. It is an
  accessor, not a downgrade: `Shutdown`, `Publish` and `MetricsHandler` stay
  available on the `LiveHandler` it came from.

### Changed

- **A failed WebSocket upgrade now logs a `hint` when the `http.ResponseWriter`
  does not implement `http.Hijacker`.** An upgrade takes over the raw
  connection, so middleware that wraps the writer (logging, gzip, status
  capture) without forwarding `Hijack` breaks it — while GET and POST keep
  rendering, making the symptom "the page renders but never goes live". The
  underlying upgrader error names `http.Hijacker` but not the middleware that
  caused it; the hint does, and points at forwarding `Hijack` or leaving the
  writer unwrapped when `livetemplate.WSIsUpgrade(r)` is true. It is attached on
  the writer's own defect, which need not be what the accompanying error reports
  — an upgrader can reject a handshake earlier (a disallowed `Origin`) and never
  reach the hijack — so it is worded as a second failure the upgrade would have
  hit regardless, rather than as the reported cause.

## [v0.22.0] - 2026-07-26

### Added

- **`Async[S, R](ctx, work, apply)` — run expensive work off the event loop
  with type-safe on-loop state application.** The generic function spawns a
  goroutine for `work`, then dispatches `apply` back on the session's event
  loop when it completes. This replaces the manual two-action pattern
  (action triggers goroutine → goroutine calls `DispatchChan` → second action
  applies result) with a single call that handles goroutine lifecycle,
  panic recovery, and error propagation.

- **`{{.lvt.Pending}}` — framework-provided template variable for
  zero-boilerplate loading indicators.** On the render that registers Async
  work, `.lvt.Pending` is `true`; on all other renders it is `false`. This
  eliminates the need for a manual `Loading bool` field in state and the
  `s.Loading = true / s.Loading = false` bookkeeping across two actions.

## [v0.21.0] - 2026-07-23

### Added

- **`Validate(templateText)` reports template problems as structured
  diagnostics — including the parse and composition errors the live-render path
  silently swallows.** `Execute`/`ExecuteUpdates` catch a first-render failure
  and fall back to an HTML-structure tree, so a malformed template (an unclosed
  `{{range}}`, an unknown function, an unresolved `{{template}}`) renders
  degraded with no error returned — a tool that wants to reject a bad template
  *before* serving had nothing to call. `Validate(templateText string, opts
  ...ValidateOption) ([]Diagnostic, error)` parses the text through the real
  framework function set and any component templates supplied via
  `WithValidateComponents` — the same `ParseFS` path serve uses, so component
  definitions resolve rather than false-positive — and returns a
  `Diagnostic{Line, Severity, Message}` per problem (at most one today — the
  parser stops at the first error). The returned
  `error` is reserved for infrastructure failures (a component set that itself
  fails to parse); a template that does not parse is always a diagnostic, not an
  error, mirroring the shape of a linter. Because unknown functions are checked
  against the framework's own builtins — which a downstream consumer cannot
  enumerate — this check cannot be reproduced outside the module. Data-dependent
  checks (render behaviour against a sample value) are out of scope for now, and
  `SeverityWarning` is reserved for them.

## [v0.20.1] - 2026-07-20

### Fixed

- **The pinned browser client is no longer three releases behind, so the upload
  field-serialization fix actually reaches applications.** `ClientVersion` — the
  constant `ClientScriptURL` is built from, and therefore what every app using
  the documented `<script src="{{ .ClientScriptURL }}">` integration loads —
  still pointed at client 0.18.2 while the client had shipped 0.19.1 and 0.20.0.
  0.18.2 predates the opt-in change to upload form fields, so an application on
  the documented path was still serializing its entire enclosing form into every
  Proxied upload (everything except `type="password"`), including CSRF tokens and
  hidden secrets. Pinned to 0.20.0. Applications that self-host or pin the client
  themselves were unaffected; those following the default were not.
  ([client#150](https://github.com/livetemplate/client/pull/150), #452)

### Documentation

- **`lvt-upload-with` is documented where the docs site actually reads from.**
  The upload reference and the client-attribute tables live here and are mirrored
  into the docs site on release; the opt-in marking contract had been written
  into the mirror instead, where the next sync would have deleted it. The
  `UploadStreamer` godoc also still described the pre-opt-in behaviour, which is
  the copy an `OnUpload` implementer is likeliest to read. (#452, #508)

## [v0.20.0] - 2026-07-20

### Fixed

- **Template auto-discovery no longer fails when a directory disappears while it
  is being searched.** `livetemplate.New()` walks the template directory, and any
  error from that walk aborted it — including a transient directory being removed
  by something else at that moment, which surfaced as
  `template auto-discovery failed: readdirent …: no such file or directory` from
  an unrelated part of the app. A path vanishing underneath the walk is now
  skipped rather than fatal. Deliberately narrow: a missing *base* directory
  still errors, since that means the caller pointed at somewhere that does not
  exist, and non-ENOENT failures such as permissions still surface. `.uploads` is
  also skipped outright, being uploaded files rather than templates. (#502)
- **Range items whose keyed element sits under more than one wrapper keep their
  stable identity.** Nested constructs stack wrappers, so
  `{{if}}{{if}}<li data-key="…">` puts the keyed element two levels below the
  range item; key lookup only looked one level down and fell back to hashing the
  item's content. Because a content hash changes when the content does, editing
  such an item changed its key and the client removed and re-inserted the row
  instead of patching it — the churn `data-key` exists to avoid. Lookup now
  descends through nested wrappers, bounded at four levels. Items with no key at
  any depth still use content hashes, as before. (#505)

### Internal

No behaviour change from these, but they are where the two fixes above came from:
`FlattenTemplate` now hands recursion defines back to its caller rather than
appending them itself (#503), and wrappers carry an explicit kind instead of
being inferred from tree shape (#504) — the inference was whitespace-sensitive,
which is what let #505 through. Release tooling also refuses to bump on top of an
unpublished release (#501) and restores its files when a run aborts (#499).

## [v0.19.1] - 2026-07-18

Documentation-only. No library behavior changes; released so the docs site,
which mirrors this repo's markdown per release tag, stops describing v0.19.0's
headline feature as unsupported.

### Fixed

- **The template support matrix said recursive templates were rejected**, in the
  release that shipped them. The row had been updated to the parse-time-rejection
  wording during C8's first phase and never revised once runtime invocation
  landed. It now records what is actually supported — direct self-recursion,
  mutual recursion, longer cycles, and a self-referential entry point — along
  with a **Recursion depth** section covering the cap and two behaviors that
  differ from a plain error: a finite tree deeper than the cap degrades silently
  on first render, and a build error on first render drops that region to
  HTML-string diffing for the life of the template. (#498)
- `LVT_MAX_TEMPLATE_DEPTH` / `WithMaxTemplateDepth` had no entry in the
  configuration reference at all. (#498)
- `checkFlattenCycle` reported "recursive template invocation is not supported"
  and its comment claimed livetemplate "does not yet evaluate recursive
  invocations at runtime". Neither holds since v0.19.0, and the check is no
  longer reachable through `FlattenTemplate` — `detectRecursiveTemplates` runs
  first over the same invocation edges, so a cycle member is emitted verbatim
  rather than pushed onto the inlining stack. Reworded as the internal backstop
  it now is. (#498)



## [v0.19.0] - 2026-07-18

### Added

- **Recursive `{{template}}` invocation** — self-referential templates (file trees, comment threads, nested navigation) now render. Previously they were rejected at parse time, because `{{template}}` calls are inlined during flattening and a self-referential template cannot be inlined. The parser now detects self-referential invocation cycles, leaves them un-inlined, and evaluates them at build time as nested `TreeNode`s, so the recursive region stays inside the reactive tree rather than degrading to opaque HTML. Dot-rebinding matches `html/template` semantics. (Tier C · C8)
- `WithMaxTemplateDepth(n)` `Option` and the `LVT_MAX_TEMPLATE_DEPTH` environment variable cap how deep recursive `{{template}}` invocations may nest while building the tree, so unbounded recursion (e.g. self-referential data) surfaces a clear error instead of overflowing the stack. Defaults to 128; raise it only if your data is legitimately deeper.

### Changed

- **The differential range path now emits a per-item `["u", key, <recursive diff>]` for kept-but-changed items** instead of replacing the item's whole subtree. This is framework-wide and benefits *every* nested or heterogeneous data-keyed range, not just recursive templates: a deep edit now scopes to a nested `["u"]` chain down to the changed leaf (~24KB → ~200B on a depth-5 tree, ~100× smaller than the previous opaque re-send). No application change is required. The format is backward-compatible with published clients — `@livetemplate/client` has merged nested `"u"` payloads recursively via `deepMergeTreeNodes` since v0.8.2 — and is validated by the TypeScript-oracle fuzz suite running against the real client.
- Recursive range items are keyed by their real `data-key` read through the invocation wrapper, giving stable per-item identity across renders instead of falling back to positional keys.
- `ClientVersion` is bumped `0.16.5` → `0.18.2`, adopting the current published `@livetemplate/client`. Wire-compatible in both directions for this release's format; the bump additionally picks up two client fixes — `lvt-el` preserving client-applied class/attr state across morphs, and bare-key `lvt-on:keydown` shortcuts no longer firing while Ctrl/Meta/Alt is held.

### Fixed

- A **full-HTML-document template using a recursive `{{template}}` silently fell back to HTML-string diffing** instead of taking the reactive tree path. Body extraction dropped `FlattenTemplate`'s trailing `{{define}}` blocks, so the recursive invocation had no definition to resolve against; the trailing blocks are now re-attached during extraction.

### Removed

- `WithStore(store)` `HandleOption` — removed in favor of the existing `WithSessionStore(store)` `New` `Option`. Both set the same `SessionStore` field, just at different phases (per-`Handle` vs per-`New`), and `SessionStore` was the only dependency configurable at both levels — every other dependency (`Authenticator`, `PubSubBroadcaster`, allowed origins, …) binds only at `New`. No app or example used `WithStore`; the session store now binds at construction like everything else. Migrate `tmpl.Handle(ctrl, state, WithStore(s))` to `New(name, WithSessionStore(s))`. (#483)

### Documentation

- Recursive-template design proposal (#493), Tier C dispositions for C2/C3/C5/C6 (#492), serving static assets alongside the app (#491), the arg-method view-helper pattern (#488), and a clarification that a published action is not a re-`Mount` (#490).

## [v0.18.1] - 2026-07-13

### Fixed

- An **unmatched range whose item statics changed** had its update silently dropped: the client kept rendering stale items until a full page load, with no error anywhere. `handleNestedTreeNodes` exempted range-bearing subtrees from the "statics changed → send the full tree" branch, on the assumption that a range's item changes always travel through the range-diff operations. They only do for a **matched** range: `FindRangeConstructMatches` pairs ranges by signature (= the item statics), so a range whose item statics change shape does not match — and the fall-through recursion then finds nothing to send, because a range's content lives in `Range.Items`, not `Dynamics`. An item's statics are data-dependent whenever its body has a slot that can vanish: a nested `{{template}}` that renders nothing for an empty argument contributes no dynamic, so the item's statics differ between the render where it is empty and the one where it is not (the reported case: a comment card whose conversation thread renders only once a reply exists — the reply never reached the open page). The guard is now simply `if structureChanged`, which is what it always meant: if the statics differ, the client cannot render the subtree from its cache, so it needs the whole thing. Matched ranges are unaffected — they never reach this branch — and keep their item-diff operations. This fixes the statics-shape-change case; signature matching itself is unchanged. (#489)
- A **nil `lvt:"persist"` field no longer discards the entire restored state** on reconnect. A field that is nil when the state is saved is written as JSON `null`, and json-iterator decodes `null` into a **zero-length** `json.RawMessage` where `encoding/json` yields the literal `"null"`. `InjectPersistFields` fed those empty bytes to `Unmarshal` and errored (`ReadMapCB: expect { or n, but found \x00`); because it returns on the first error and `restorePersistedState` drops the state when it does, **one** nil field silently reverted **every other** persist field to its zero value — with only a server-log line to show for it. The trigger is ordinary: any persist-tagged map or slice nobody has written to yet. `null` carries nothing to apply, so it is now skipped and the field is left at its zero value, which is exactly what it round-trips to. This regressed in v0.17.0 with the migration of the remaining `encoding/json` callsites to `jsonutil.API` (#231), whose "wire output is unchanged" note held for encoding but not for this decode path. (#489)

### Changed

- Clarified that `WithDevMode(true)` already relaxes the WebSocket origin check to allow **all** origins — so pairing it with `WithPermissiveOriginCheck()` for local development is redundant. This was always the behavior (`createSecureOriginChecker` short-circuits to allow-all when dev mode is on, and `New` installs it on the default upgrader), but the `WithDevMode` godoc, the `DevMode` field/config comments, and the `LVT_DEV_MODE` reference docs previously described it as "uses local client library instead of CDN" — a stale claim that never reflected core behavior and led apps to hand-append `WithPermissiveOriginCheck()`. The godoc now leads with the security semantics ("allows all WebSocket origins, disabling the same-origin/CSRF check — never in production"), notes it also exposes `{{.lvt.DevMode}}` to templates, and `WithPermissiveOriginCheck`'s godoc points local-dev users to `WithDevMode` instead, reserving itself for the disable-origin-check-*without*-dev-mode case. A new `TestWithDevModeWiresPermissiveOrigin` locks the wiring through `New()` (dev mode alone allows cross-origin; no options rejects it). No behavior change. (#483) (#487)

## [v0.18.0] - 2026-07-12

### Added

- `ClientVersion`, `ClientScriptURL`, and `ClientStyleURL` exported constants pin the `@livetemplate/client` browser bundle this LiveTemplate release is wire-compatible with, plus two framework-seeded template functions — `lvtClientScriptURL` and `lvtClientStyleURL` — that render those URLs. Templates can now reference `{{lvtClientScriptURL}}` / `{{lvtClientStyleURL}}` with no per-app wiring (the funcs are seeded into every template's FuncMap in `New`, before any parse path runs, so they resolve in full-HTML documents, fragments, and component templates alike; a user `Funcs` call still overrides them by key). This replaces the previous pattern of hardcoding an unpinned `@latest` CDN URL — which was unsafe because there is no runtime server↔client version handshake, so a client-only release could ship a wire-protocol change to browsers still talking to an older server. Pinning moves the client version only on a deliberate `go get -u`, in lockstep with the compatible server. `ClientVersion` is pinned to the release `@latest` resolves to today, so behavior is preserved. Self-hosters (offline / air-gapped / CSP-strict) vendor `@livetemplate/client@<ClientVersion>` and serve it from their own origin instead. (#483)

## [v0.17.0] - 2026-07-10

### Added

- `WithParseFS(fsys fs.FS, patterns ...string)` `Option` and `(*Template).ParseFS(fsys, patterns...)` parse templates directly from an `fs.FS` (e.g. an `embed.FS`), so an app can ship templates embedded in its binary without staging them to a temp directory first. `WithParseFS` takes precedence over `WithParseFiles` and auto-discovery; the first resolved file is the main template and the rest compose into the same set (same semantics as `ParseFiles`). `ParseFiles` and `ParseFS` now share an internal `parseSources` core, so `ParseFiles` behavior is unchanged. (#483)

### Changed

- Zero-arg State methods are now precomputed only when a template actually references them, instead of on every render regardless. Previously `BuildDataMap` eagerly evaluated **every** exported zero-arg method of the State struct on every render — because the struct is converted to a map, and `html/template` cannot auto-call methods on a map — so an expensive or side-effecting helper method that no template rendered still ran. The render path now computes, once at parse time, the set of identifiers referenced across the templates (a deliberate over-approximation: it unions every field/chain/variable identifier plus every string literal, so a method reached via `{{index . "Name"}}` is still included) and skips precomputing any method whose name is absent. Rendered output is byte-identical for templates that reference the methods they use. Two limits worth knowing: a method referenced only under a false branch (`{{if .Show}}{{.Expensive}}{{end}}`) is still evaluated because its name appears in the text; and a method name that collides with an unrelated field or string literal is still (harmlessly) precomputed. Direct callers of `BuildDataMap`/`ExecuteTemplateWithContext` pass `nil` for the new allow-set to keep the original precompute-all behavior. (#462, #255)
- Migrated the remaining production JSON callsites (`action.go`, `state.go`, `mount.go`, `health.go`, `session_stores.go`, `topic_runtime.go`, `pubsub/redis.go`, `internal/upload/protocol.go`) from `encoding/json` to the shared `jsonutil.API` (json-iterator, `ConfigCompatibleWithStandardLibrary`), so the production paths now go through one JSON library. Wire output is unchanged (same HTML-escaping and `Encoder.Encode` trailing newline). Some callsites deliberately keep `encoding/json` and are **not** migrated: `internal/keys/hash.go` uses it as a canonical byte-exact reference for hash-key stability (its `Wire-stability invariant` forbids any encoder whose bytes could differ), `internal/fuzz/*` (three files) uses stdlib as the oracle it validates json-iterator against — swapping either would defeat its purpose — and `e2e/docker/app/main.go` is a demo/e2e fixture app rather than library code. One behavioral nuance: `state.go`'s `MarshalBinary`/`ExtractPersistFields` serialize arbitrary user application state, and json-iterator does not detect reference cycles the way `encoding/json` does — a cyclic user-state struct that previously returned a marshal *error* now overflows the stack. Such state is already non-persistable under either library; the change is graceful-error → crash for that already-broken edge case. (#231)

### Fixed

- A bare template reference to an argument-requiring method (e.g. `{{.Get}}` where `Get(key string) string`) now errors like `text/template` (`wrong number of args for Get: want 1 got 0`) instead of silently stringifying the uncalled method as a Go func value. A bare reference to a *variadic* method (`{{.Tags}}` for `Tags(...string)`) is now called with no arguments, also matching `text/template`. The with-args method path (`{{.ctx.Get "key"}}`) is unchanged. The fix lives at the eval-node altitude in `internal/parse/eval.go`, where the presence of trailing args is known — `callMethod`/`resolveFieldChain` run before that and so cannot distinguish "awaiting args" from "bare reference". (#203, #459)



## [v0.16.0] - 2026-07-05

### Added

- `__ping__` reserved WebSocket action for a client-driven liveness heartbeat: the event loop replies with a fixed `{"pong":true}` and skips the action/render pipeline (short-circuited after the message rate limiter). Browsers can't send WebSocket ping control frames from JS, so this app-level round-trip lets a client detect a dead — or zombie (reports OPEN while the TCP is gone, fires no close event) — socket by the absence of a pong and reconnect. Non-heartbeat clients see no behavior change. Documented in `docs/references/navigate.md`. (#477)
- Same-origin WebSocket origin checks now recognize the standard RFC 7239 `Forwarded` header (its `proto` parameter) as a fallback for scheme detection when the de-facto `X-Forwarded-Proto` is absent or invalid. `X-Forwarded-Proto` keeps precedence, and both headers remain behind the existing `WithTrustForwardedHeaders` gate, so a direct (unproxied) client cannot forge either to upgrade the detected scheme. Parsing takes the first (client-most) element's `proto`, is case-insensitive on the parameter name, and accepts quoted values. (#198)

### Changed

- Cap the capacity of pooled render buffers so a single large render no longer keeps an oversized buffer retained in the pool for reuse across later (typically smaller) renders. (#226)

### Fixed

- `livetemplate_publishes_sent_total` now actually increments. From v0.11.0 through v0.15.0 the counter (and its predecessor `livetemplate_broadcasts_sent_total`) was defined but never wired to a production call site, so it always reported 0 — a footgun for operators with dashboards or alerts on peer-fan-out rate. It is now incremented once per receiving connection whenever a peer-fan-out dispatch is enqueued, covering `ctx.Publish`, `Session.TriggerAction`, and cross-instance group/topic re-fan-out. The count is per instance (each instance counts only its own local deliveries, so a clustered publish is not double-counted) and is recorded at enqueue time, so a downstream slow-client close can still drop the resulting WebSocket send. (#432)



## [v0.15.0] - 2026-06-29

### Added

- `ctx.Submitter()` returns the name of the control that submitted the form (`SubmitEvent.submitter.name`), mirroring `ctx.Action()`. Under button-name routing it equals the action; under `lvt-on:submit` routing the action is the handler while the submitter is the clicked button. Lets `BindAndValidate` flows branch on the submitter the same way `ValidateForm` honors `formnovalidate`. (#239)
- Action routing now accepts **kebab-case** action names, so a method `SaveDraft` routes from `save-draft` (in addition to the existing `saveDraft`/`save_draft`/`SaveDraft`). This makes the documented progressive-enhancement button-name pattern — `<button name="save-draft">` — route on the no-JS tier, where the button `name` is the action verbatim. (#239)
- `ctx.ValidateForm()` now honors `formnovalidate` on submit controls: when a form is submitted by a button/input carrying `formnovalidate` (e.g. `<button name="save-draft" formnovalidate>`), validation is skipped. The framework records the control's `name` from the template into the form schema (`FormSchema.NoValidateSubmitters`) and matches it against the submission's submitter, so the skip works on every tier — WebSocket, HTTP-fetch, and no-JS native POST — with no client change. Only named submitters are detected; on the no-JS tier the button must not carry a `value` (the submitter is identified by its empty-value field). The skip is client-controlled convenience, not a security boundary. (#239)
- `WithEphemeralSweepTTL(ttl)` `HandleOption` to tune how long idle HTTP template cache entries survive in ephemeral mode (state with no `lvt:"persist"` fields) before the sweep loop evicts them. Defaults to 30 minutes; no effect in persistent mode (eviction follows the SessionStore there). A short TTL also tightens the sweep interval (floored at 1 minute) so the value is actually honored. (#304, #305)

### Changed

- **Breaking (`FormRule`):** unified the optional-bound sentinels. `MinLength`/`MaxLength` no longer use `-1` to mean "not set"; all four numeric bounds are now gated by paired `Has*` booleans — new `HasMinLength`/`HasMaxLength` join the existing `HasMin`/`HasMax`. Code that constructed a `FormRule` with `MinLength: -1` (or read it expecting the `-1` sentinel) must switch to the `Has*` flags. Callers using `ExtractFormSchema`/`ValidateForm` normally are unaffected. (#241)
- **Breaking (pubsub):** renamed broadcaster handler-registration methods to use the `Register*Handler` convention, disambiguating one-time handler registration from the per-entity, reference-counted `SubscribeTo*` subscription methods. Implementers and callers of these `pubsub` interfaces must update:
  - `Broadcaster.SubscribeServerActions` → `Broadcaster.RegisterServerActionHandler`
  - `GroupActionBroadcaster.SubscribeGroupActions` → `GroupActionBroadcaster.RegisterGroupActionHandler`
  - `TopicActionBroadcaster.SubscribeToTopicActions` → `TopicActionBroadcaster.RegisterTopicActionHandler`
- `WSIsUpgrade` now fully validates the RFC 6455 handshake: in addition to the GET method and `Connection: upgrade` / `Upgrade: websocket` headers, it requires a non-empty `Sec-WebSocket-Key` and `Sec-WebSocket-Version: 13`. Requests missing these are routed as plain HTTP (they would have failed at `Upgrade()` anyway); well-behaved WebSocket clients always send them. (#243, #244, #245, #247)

### Fixed

- HTML comments (`<!-- ... -->`) are now stripped from template output, matching `html/template` (which removes them during its escape pass). LiveTemplate builds statics by walking the raw parse tree, which never triggers that pass, so developer/internal comments previously shipped verbatim to the client (visible in view-source) and over WebSocket tree updates. Stripping uses the HTML tokenizer, so comment-like text in attribute values is preserved and comments inside `<script>`/`<style>`/`<textarea>` are left verbatim. See `docs/references/template-support-matrix.md` for residual divergences. (#468)
- Dynamic content (HTML **and** plain text) is no longer minified or whitespace-normalized before being placed in the tree. The minifier (`tdewolff/minify`) is HTML-tag-aware but CSS-blind, so it silently collapsed whitespace inside elements made whitespace-significant by a CSS class (e.g. `white-space: pre-wrap` on `<span class="chroma">`), corrupting syntax-highlighted code, diffs, and ASCII art rendered through the structure-based/diff tree paths; text-only dynamics were likewise trimmed and space-collapsed. Dynamic content now passes through verbatim, matching how statics are already handled. The `internal/render.MinifyHTML` helper and the `github.com/tdewolff/minify/v2` dependency were removed. (#467)
- `NewGorillaUpgrader` now gives each upgrader its own write-buffer `sync.Pool` instead of sharing a package-level global, so upgraders configured with different `WriteBufferSize` values can no longer draw mismatched buffers from a shared pool. (#243)
- `ExtractFormSchema` no longer emits a validation rule for submit controls (`<input type="submit|image|button|reset">`). Such controls carry no payload field, so a `required` (or other validation attribute) on a named submit input previously produced a `FormRule` that could raise a spurious "field is required" error whenever that control was not the submitter. This is a behavior change to a public function, independent of the `formnovalidate` skip. (#239)

## [v0.14.0] - 2026-06-13

### Changes

- feat(upload): WS-disabled fallbacks for Volume(Dir) and Direct completion (#448, #449) (#455) (a238fdfb)
- docs(uploads): note SSR'd lvt-upload inputs bind on connect (#453) (#454) (08a84bad)



## [v0.13.0] - 2026-06-11

### Changes

- chore(changelog): drop Unreleased block ahead of release (615c112e)
- feat(upload): expose preceding form fields to OnUpload (Proxied streaming) (#451) (e5ecb1a6)



## [v0.12.0] - 2026-06-10

### Changes

- feat(upload): four upload modes — Direct/Proxied/Volume/Preview (#447) (#450) (2c6ceef4)
- docs: compare against templ + htmx, tighten the standard-HTML claim (#446) (66a58b9d)



## [v0.11.2] - 2026-06-01

### Changes

- chore(changelog): drop Unreleased block ahead of release (77518d80)
- feat(context): lvt.Redact template helper for Preview-mode field redaction (#445) (baddc874)
- feat(context): support relative redirects so recipes can redirect-to-self under StripPrefix (#443) (b1ff8591)
- docs: TriggerAction reconnect-gap contract — proposal + Option C+ adoption (#441) (5a9f23c3)
- docs(proposals): wasm-target — supersedes #440 (Draft) (#442) (9ef95f78)
- fix(build): tokenizer-based block-tag boundary detection (closes #436) (#439) (3796f69e)
- ci: drop test-examples job (livetemplate/examples repo archived) (#438) (ec88e4bb)
- ci: collapse 5 per-docs-recipe jobs into one test-docs-examples job (#437) (b96a5a27)



## [v0.11.1] - 2026-05-23

### Changes

- fix(build): tokenizer-based body/script detection (closes #414) (#435) (b28a8b08)
- fix(diff): preserve AutoKey in PrepareTreeForClient strip path (5efb576f)



## [v0.11.0] - 2026-05-22

### Changes

- chore(changelog): restructure v0.11.0 entry as subsections for release.sh prepend (86c75e1e)
- feat(observe)!: rename broadcasts_* metric family to publishes_* (v0.11.0) (#431) (e025ab6c)



### Breaking Changes

- **Prometheus metric family renamed**: `livetemplate_broadcasts_sent_total` is now
  `livetemplate_publishes_sent_total`. The rename reflects the post-v0.10.0 `ctx.Publish` /
  `ctx.Subscribe` API and removes the lingering ambiguity between the old `BroadcastAction`
  vocabulary and the new pub/sub vocabulary. The metric's help text now reads
  *"Total number of peer-fan-out publishes sent (ctx.Publish)"*.
- **Alert renamed**: the example alert `BroadcastFailures` in `docs/guides/OBSERVABILITY.md`
  is now `PublishFailures`; the condition expression uses `publish_errors_per_minute`.
- **Internal (unexported) metric API renamed**: callers of `internal/observe` —
  `(*observe.Metrics).BroadcastSent()` → `PublishSent()`, and
  `MetricsSnapshot.BroadcastsSent` → `PublishesSent`. External users importing only the
  public `MetricsHandler()` API are unaffected.

There is no dual-emit period. Operators must update dashboards, recording rules, and alert
configurations in lockstep with the deploy. See the
[Metric Migration section in OBSERVABILITY.md](docs/guides/OBSERVABILITY.md#metric-migration-v010x--v0110)
for the sed one-liners.

### Terminology cleanup

Scrub residual "broadcast" vocabulary from non-history docs/comments where it was
ambiguous next to the new pub/sub API: `WithPubSubBroadcaster` doc comment (which
referenced now-removed `BroadcastTo*` methods), `WithDispatchBufferSize` doc, package
doc comment, `Context.ConnectKind` comment, `CONTRIBUTING.md` directory map,
`docs/guides/SCALING.md`, `docs/guides/OBSERVABILITY.md`, `docs/guides/standard-html-reactivity.md`,
`docs/references/pubsub.md` (the "Broadcast Scopes" heading is preserved because it documents
the literal `livetemplate:broadcast:*` channel namespace), `docs/references/error-handling.md`,
`docs/references/api-reference.md`, `docs/guides/new-contributor-walkthrough.md`, and
`CLAUDE.md`. Public API type/identifier names (`Broadcaster`, `RedisBroadcaster`,
`WithPubSubBroadcaster`, `pubsub.BroadcastMessage`) are unchanged; wire-format Redis
channel names (`livetemplate:broadcast:*`) are unchanged.

## [v0.10.1] - 2026-05-21

### Changes

- Phase 6: scrub BroadcastAction substrings + structured slog key (v0.10.1-prep) (#430) (84c85a36)



## [v0.10.0] - 2026-05-20

### Changes

- feat(broadcast)!: Phase 5 — remove ctx.BroadcastAction; migrate call sites to Subscribe/Publish self-topic (#429) (ad7ff04e)



## [v0.9.2] - 2026-05-20

### Changes

- chore(scripts): bump release.sh test timeout to 300s to match pre-commit (#428) (1718bf5f)
- feat(topics): Phase 4 — keep-open on ACL-denied Subscribe in WS-connect Mount + V14 Tier-1 (#415) (#427) (3986586b)
- feat(topics): Phase 3 — multi-segment wildcards (PSUBSCRIBE + seen-ring dedup) (#426) (6b8d0f2d)
- feat(topics): Phase 2 — cross-instance Redis topic Pub/Sub (#424) (b7b1ab08)
- fix(pubsub): synchronize the subscribeHook test seam (data race, #422) (#423) (cec0d3ea)
- feat(topics): Phase 1 — Context API + topic ACL (single-instance) (#419) (9836d116)
- fix(pubsub): synchronize the reconnectHook test seam (data race, #420) (#421) (1bca9aef)
- test: skip TestRangeBuildLatency_PostPhase7 under -race (pre-existing flake) (#418) (61a44c32)
- feat(topics): Phase 0 — pub/sub registry foundations (#417) (fcaa92b2)
- docs: add per-phase audit + learnings loop to the BroadcastAction redesign plan (#416) (19774be3)
- docs: pub/sub topic model — converged design & implementation specification (#415) (c01d4a23)
- docs: redesign BroadcastAction as a single Publish/Subscribe topic model (#412) (eb0de7e7)
- docs: propose BroadcastAction redesign with implicit peer sync and topics (#411) (124f1d99)



## [v0.9.1] - 2026-05-14

### Changes

- feat: lifecycle/Context/Session ergonomics helpers (closes #339 #340 #341 #345) (#408) (1e812e76)
- ci: add test-docs-login + test-docs-shared-notepad cross-repo jobs (#407) (12509a52)



## [v0.9.0] - 2026-05-12

### Changes

- refactor: remove reserved Sync action (#406) (8fc9467b)
- ci: add test-docs-progressive-enhancement cross-repo job (#403) (f62a44f7)
- ci: add test-docs-todos cross-repo job for todos recipe coverage (#402) (13d5fe66)
- docs(proposals): collapse explicit-submitter to two-phase rollout (#237) (4a22c178)
- ci: add test-docs cross-repo job for patterns e2e coverage (#400) (a65cc9de)
- test(pubsub): migrate time.Sleep to require.Eventually polling (#216) (#398) (9abe2feb)
- refactor(session): typed flashKey to prevent key-space confusion (#347) (#397) (4df7ca6e)
- feat(send): explicit submitter field on the wire (#237 Phase 1) (#396) (d060ead5)
- feat(session): observability log on chained TriggerAction (#337 Option A) (#393) (4ccc3af6)
- feat(capabilities): advertise validate, upload, progressive_enhancement (#252) (#395) (5bbcff52)
- fix(pubsub): refcount channel subscriptions, unsubscribe on disconnect (#214) (#394) (24b22513)
- fix(pubsub): gate handler registrations on Subscribe() success (#357) (#391) (0c999a10)
- docs: P2 cluster — TreeNode breaking change, lvt-submit deprecation, CSRF note (#390) (904a3bbb)
- fix(mount): use r.Context() for WS lifecycleCtx (#303) (#392) (384e043e)
- fix(mount): auto-wire FormSchema into Context (#236) (#388) (4126d285)
- docs(flash): update lifecycle to persist-until-cleared (#343) (#387) (15a9ba5c)
- fix(pubsub): release mutex before Redis network calls (#215) (#389) (e7ce1c9c)
- docs(proposals): livetemplate.css semantic-tag coverage scope (#317) (#384) (b1d2d7fc)
- docs(proposals): lvt-hook scope and elevation assessment (#294, #43) (#383) (03529aa1)
- docs(proposals): explicit submitter on the wire (#237) (#382) (4f6b01ba)
- docs(README): cross-link to https://livetemplate.fly.dev docs site (#381) (b3f7e86f)
- refactor: remove deprecated generateTreeInternalWithErrors wrapper (#373) (#380) (1d96cd9f)
- test: concurrent invalidate+read fingerprint stress + bench helper pool (#206, #374) (#379) (ad82432e)
- test: BroadcastAction inside Mount on __navigate__ path (#346) (#378) (6dbee442)
- chore: Phase 1A cleanup — extract button-name helper, migrate goldens (#327, #323) (#377) (86a33c67)
- ci: dispatch livetemplate/docs sync on release tag (#376) (b0274219)
- chore: enable unparam in pre-commit gate (Phase 2+3 of #367) (#375) (5635ad1e)
- refactor: clean 32 unparam findings (Phase 1 of #367) (#372) (344f7630)
- docs: rewrite README + add standard-HTML guide and navigate reference (#268, #349) (#371) (9465400d)



## [v0.8.23] - 2026-05-02

### Changes

- refactor: streaming range Phase 8.5 — remove dead keyGen plumbing (#370) (2ef24d11)
- perf: streaming range Phase 7 — type-direct hash + parallel build (#369) (24950bf9)
- feat: streaming range Phase 6 — recursive transition + LargeTable demo (#368) (900d1da8)
- feat: streaming range Phase 5 — benchmark gate + measured §7 numbers (#366) (73cff639)
- feat: streaming range Phase 4 — cleanup + spec update (#365) (45756b72)
- feat: streaming range Phase 3 — caller integration (cutover) (#364) (6d46c35e)
- feat: streaming range Phase 2 — diff entry point (callable, unwired) (#363) (c07977d9)
- feat: streaming range Phase 1 — foundational types (no-op) (#362) (2a28b70d)
- docs(proposals): Phase 0 audit for streaming range rendering (#361) (f075d7b5)
- docs(proposals): streaming range rendering (#360) (89688276)
- docs(proposals): record lvt-scroll-away top edge ship + Pattern #10 status (a5a5b4bc)
- docs(proposals): tick Session 7 boxes + Implementation Notes (895865f1)
- docs(proposals): tick Session 6 boxes + Session 6 implementation notes (83226ab2)
- docs(proposals): patterns Session 5 complete + 3 implementation notes (d6efdacc)



## [v0.8.22] - 2026-04-25

### Changes

- chore: ignore .claude/scheduled_tasks.lock (Claude Code transient state) (b6cb4f52)
- fix: prune expired flash before render (not after sendUpdate) (#359) (ad5f1071)
- docs(proposals): patterns Session 4 complete + 6 implementation notes (747aedce)




<a name="v0.8.21"></a>
## [v0.8.21] - 2026-04-22

### Bug Fixes

- eliminate race in Redis pub/sub init and add subscription retry ([#355](https://github.com/livefir/livetemplate/issues/355))

### Documentation

- scroll effect targeting, lvt-scroll-away, and chat recipe ([#356](https://github.com/livefir/livetemplate/issues/356))
- **proposals:** update patterns for v0.8.19 + v0.8.33 ([#358](https://github.com/livefir/livetemplate/issues/358))


<a name="v0.8.20"></a>
## [v0.8.20] - 2026-04-21

### Documentation

- update scroll-sentinel to lvt-scroll-sentinel attribute ([#352](https://github.com/livefir/livetemplate/issues/352))
- automatic client-side state preservation ([#351](https://github.com/livefir/livetemplate/issues/351))


<a name="v0.8.19"></a>
## [v0.8.19] - 2026-04-18

### Documentation

- **proposals:** Session 3 complete + server-push pattern lessons ([#338](https://github.com/livefir/livetemplate/issues/338))

### Features

- __navigate__ action + flash persist-until-cleared lifecycle ([#344](https://github.com/livefir/livetemplate/issues/344))


<a name="v0.8.18"></a>
## [v0.8.18] - 2026-04-14

### Bug Fixes

- wire Session.TriggerAction into lifecycle contexts ([#336](https://github.com/livefir/livetemplate/issues/336))
- **ci:** update [@livetemplate](https://github.com/livetemplate)/client to latest in cross-repo tests ([#328](https://github.com/livefir/livetemplate/issues/328))

### Documentation

- patterns example proposal ([#333](https://github.com/livefir/livetemplate/issues/333))
- update dialog routing with polyfill context ([#331](https://github.com/livefir/livetemplate/issues/331))
- README rewrite proposal ([#268](https://github.com/livefir/livetemplate/issues/268)) ([#332](https://github.com/livefir/livetemplate/issues/332))
- comprehensive documentation overhaul ([#329](https://github.com/livefir/livetemplate/issues/329))
- **proposals:** patterns session 2 tracker ([#335](https://github.com/livefir/livetemplate/issues/335))
- **proposals:** patterns session 1 tracker + implementation notes ([#334](https://github.com/livefir/livetemplate/issues/334))


<a name="v0.8.17"></a>
## [v0.8.17] - 2026-04-10

### Bug Fixes

- parse individual form fields in multipart submissions ([#326](https://github.com/livefir/livetemplate/issues/326))

### Documentation

- update attribute-reduction proposal with Phase 2 completion status ([#324](https://github.com/livefir/livetemplate/issues/324))


<a name="v0.8.16"></a>
## [v0.8.16] - 2026-04-04

### Documentation

- mark Phase 2E complete in attribute-reduction proposal

### Features

- Tier 1 file uploads — HTTP multipart with progress tracking


<a name="v0.8.15"></a>
## [v0.8.15] - 2026-04-04

### Bug Fixes

- unreserve action field, update tests to use lvt-action ([#321](https://github.com/livefir/livetemplate/issues/321))

### Documentation

- mark Phase 1B as complete in progress tracker ([#322](https://github.com/livefir/livetemplate/issues/322))
- update client-attributes reference for action-fix changes
- add lvt-form:action, lvt-nav: group, lvt-on:change to proposal
- mark Phase 1A complete in attribute-reduction proposal
- attribute reduction proposal — design + implementation plan ([#288](https://github.com/livefir/livetemplate/issues/288))


<a name="v0.8.14"></a>
## [v0.8.14] - 2026-04-02

### Features

- add AriaDisabled and FlashTag template helpers ([#318](https://github.com/livefir/livetemplate/issues/318))


<a name="v0.8.13"></a>
## [v0.8.13] - 2026-04-02

### Documentation

- add ephemeral-components guide ([#316](https://github.com/livefir/livetemplate/issues/316))


<a name="v0.8.12"></a>
## [v0.8.12] - 2026-04-01

### Documentation

- add attribute reduction proposal ([#288](https://github.com/livefir/livetemplate/issues/288)) ([#292](https://github.com/livefir/livetemplate/issues/292))

### Features

- selective state persistence via lvt:"persist" tag ([#308](https://github.com/livefir/livetemplate/issues/308))
- simplify error rendering with ErrorTag and AriaInvalid helpers ([#307](https://github.com/livefir/livetemplate/issues/307))


<a name="v0.8.11"></a>
## [v0.8.11] - 2026-04-01

### Features

- add WithEphemeralState() to opt out of state persistence ([#301](https://github.com/livefir/livetemplate/issues/301))


<a name="v0.8.10"></a>
## [v0.8.10] - 2026-03-31

### Bug Fixes

- skip HTTP POST persistence on action error + add multi-tab dedup logging ([#296](https://github.com/livefir/livetemplate/issues/296))
- only create .uploads directory when uploads are configured ([#287](https://github.com/livefir/livetemplate/issues/287))

### Documentation

- add Tier 1 file uploads proposal ([#271](https://github.com/livefir/livetemplate/issues/271)) ([#291](https://github.com/livefir/livetemplate/issues/291))
- state safety, current limitations, and progressive enhancement ([#284](https://github.com/livefir/livetemplate/issues/284))

### Features

- simplify state management and persistence defaults ([#298](https://github.com/livefir/livetemplate/issues/298))
- make state persistence opt-in via WithStatePersistence() ([#295](https://github.com/livefir/livetemplate/issues/295))
- per-connection state persists to session store for page refresh ([#290](https://github.com/livefir/livetemplate/issues/290))


<a name="v0.8.9"></a>
## [v0.8.9] - 2026-03-30

### Bug Fixes

- flash messages not rendered in WebSocket tree-diff mode ([#283](https://github.com/livefir/livetemplate/issues/283))
- pull latest from remote before starting release ([#281](https://github.com/livefir/livetemplate/issues/281))


<a name="v0.8.8"></a>
## [v0.8.8] - 2026-03-29

### Bug Fixes

- AsState panics if state contains dependency types ([#273](https://github.com/livefir/livetemplate/issues/273))

### Features

- per-connection state scoping (LiveView-style socket assigns) ([#275](https://github.com/livefir/livetemplate/issues/275))

### Breaking change


actions no longer auto-broadcast state or persist to SessionStore.

Key changes:
- Remove auto-broadcast and SessionStore persist from WebSocket action loop
- Add ctx.BroadcastAction() API for explicit cross-connection dispatch
- Restructure WS message loop to select-based event loop (readPump + DispatchChan)
- Add GroupActionMessage type and Redis PubSub support for cross-instance broadcast
- Handle BroadcastAction from both WebSocket and HTTP POST paths


<a name="v0.8.7"></a>
## [v0.8.7] - 2026-03-27

### Features

- formless standalone buttons — remove hidden form ([#263](https://github.com/livefir/livetemplate/issues/263))


<a name="v0.8.6"></a>
## [v0.8.6] - 2026-03-26

### Bug Fixes

- use current branch name in release script instead of hardcoded main/master
- preserve struct methods in template data map ([#254](https://github.com/livefir/livetemplate/issues/254))

### Features

- communicate Change() capability to client via initial render metadata ([#253](https://github.com/livefir/livetemplate/issues/253))


<a name="v0.8.5"></a>
## [v0.8.5] - 2026-03-25

### Breaking changes

> Added retroactively — this change shipped in v0.8.5 but was not recorded at the time.

- **`TreeNode` internal API changed in [#220](https://github.com/livefir/livetemplate/pull/220)** (commit `3fe784ca`). The `Dynamics` field type and the helper signatures changed when the internal map was replaced with a slice for ~20% speedup:
  - `Dynamics` field: `map[string]interface{}` → `[]interface{}`
  - `SetDynamic(position string, value interface{})` → `SetDynamic(index int, value interface{})`
  - `GetDynamic(position string)` → `GetDynamic(index int)`
  - New `AutoKey string` Go field replaces the previous `"_k"` map key. The `"_k"` *wire-format* key is unchanged — only the in-memory Go field name moved.

  `TreeNode` lives in `internal/build` and is not part of the public `livetemplate` API surface; the breaking surface is therefore limited to **library forks and downstream modules that vendor or replace `internal/build`**, plus internal test fixtures. Application code that consumes `livetemplate` through its exported API is unaffected. The on-the-wire tree format (numeric string keys: `"0"`, `"1"`, ...) is unchanged; only the in-memory Go API moved.

### Bug Fixes

- session benchmarks fail with 'client too slow' ([#209](https://github.com/livefir/livetemplate/issues/209))
- track dynamic pubsub subscriptions for reconnect and wire into mount ([#213](https://github.com/livefir/livetemplate/issues/213))
- check X-Forwarded-Proto in WebSocket origin checker ([#190](https://github.com/livefir/livetemplate/issues/190))

### Code Refactoring

- move progressive complexity examples to examples repo ([#248](https://github.com/livefir/livetemplate/issues/248))
- deduplicate generateItemHash into shared keys package ([#208](https://github.com/livefir/livetemplate/issues/208))
- rewrite parse package with custom AST evaluator ([#199](https://github.com/livefir/livetemplate/issues/199))

### Documentation

- update perf docs with TreeNode pooling investigation results ([#228](https://github.com/livefir/livetemplate/issues/228))
- update performance docs and baseline for recent optimizations ([#227](https://github.com/livefir/livetemplate/issues/227))
- update performance docs and baseline for recent optimizations ([#217](https://github.com/livefir/livetemplate/issues/217))

### Features

- progressive complexity model for form handling ([#233](https://github.com/livefir/livetemplate/issues/233))
- enhance ValidationToMultiError with friendly names and new tags ([#218](https://github.com/livefir/livetemplate/issues/218))
- add WithTrustForwardedHeaders config option ([#211](https://github.com/livefir/livetemplate/issues/211))

### Performance Improvements

- system card benchmark and per-session memory optimization ([#235](https://github.com/livefir/livetemplate/issues/235))
- replace encoding/json with json-iterator in hot paths ([#229](https://github.com/livefir/livetemplate/issues/229))
- reduce allocations with shared statics, buffer pool, and reflection dedup ([#224](https://github.com/livefir/livetemplate/issues/224))
- replace TreeNode Dynamics map with slice for ~20% speedup ([#220](https://github.com/livefir/livetemplate/issues/220))
- reduce template parsing allocations by 50-57% per render ([#219](https://github.com/livefir/livetemplate/issues/219))
- optimize range diffing with pre-computed context ([#212](https://github.com/livefir/livetemplate/issues/212))
- switch fingerprint hash to FNV-1a; add stress tests ([#205](https://github.com/livefir/livetemplate/issues/205))


<a name="v0.8.4"></a>
## [v0.8.4] - 2026-03-14

### Bug Fixes

- unify divergent expression evaluation paths ([#176](https://github.com/livefir/livetemplate/issues/176)) ([#179](https://github.com/livefir/livetemplate/issues/179))
- use cookie-based flash messages instead of URL query params ([#136](https://github.com/livefir/livetemplate/issues/136))

### Documentation

- refresh benchmark baseline and remove stale references ([#185](https://github.com/livefir/livetemplate/issues/185))
- batch address 9 documentation follow-up issues ([#178](https://github.com/livefir/livetemplate/issues/178))
- update performance docs to reflect current codebase ([#175](https://github.com/livefir/livetemplate/issues/175))
- audit and reorganize proposals directory ([#173](https://github.com/livefir/livetemplate/issues/173))
- replace api-reference.md with Go library API reference ([#164](https://github.com/livefir/livetemplate/issues/164))
- rewrite uploads.md for Controller+State pattern ([#163](https://github.com/livefir/livetemplate/issues/163))
- fix broken links in CONFIGURATION.md and client-attributes.md ([#162](https://github.com/livefir/livetemplate/issues/162))
- fix session.md interface signatures and add missing features ([#161](https://github.com/livefir/livetemplate/issues/161))
- expand server-actions.md with pubsub package details ([#160](https://github.com/livefir/livetemplate/issues/160))
- fix controller-pattern.md phantom methods, add missing APIs ([#159](https://github.com/livefir/livetemplate/issues/159))
- fix authentication.md phantom methods and broken link ([#158](https://github.com/livefir/livetemplate/issues/158))
- update template-support-matrix.md with current codebase state ([#157](https://github.com/livefir/livetemplate/issues/157))
- fix spec inaccuracies found during implementation verification ([#156](https://github.com/livefir/livetemplate/issues/156))
- move lvt-specific guides to lvt repo ([#153](https://github.com/livefir/livetemplate/issues/153))
- improve new contributor walkthrough guide ([#152](https://github.com/livefir/livetemplate/issues/152))
- audit specs, design, performance, and CLAUDE.md (Batch 5) ([#149](https://github.com/livefir/livetemplate/issues/149))
- update configuration and reference docs (Batch 4) ([#147](https://github.com/livefir/livetemplate/issues/147))
- audit and fix guide documentation (Batch 3) ([#146](https://github.com/livefir/livetemplate/issues/146))
- regenerate core architecture docs (Batch 2) ([#145](https://github.com/livefir/livetemplate/issues/145))
- update component import paths in doc comments
- archive 22 completed planning artifacts (Batch 1) ([#144](https://github.com/livefir/livetemplate/issues/144))
- Add comprehensive documentation overhaul plan and update README index ([#138](https://github.com/livefir/livetemplate/issues/138))
- fix metric names to match prometheus.go output
- fix internal/observe imports and document TraceMiddleware removal ([#137](https://github.com/livefir/livetemplate/issues/137))

### Features

- integrate LVT_WS_BUFFER_SIZE into EnvConfig system ([#151](https://github.com/livefir/livetemplate/issues/151))
- support template variable declarations ($c := .) in parser ([#150](https://github.com/livefir/livetemplate/issues/150))
- support template variable declarations ($c := .) in parser


<a name="v0.8.3"></a>
## [v0.8.3] - 2026-02-27

### Bug Fixes

- skip npm tests in pre-commit when client/ directory is absent
- cache HTTP templates per session to enable diff optimization ([#134](https://github.com/livefir/livetemplate/issues/134))
- add component attribute to all remaining slog calls ([#132](https://github.com/livefir/livetemplate/issues/132))
- slog cleanup — error handling, formatting, and component attributes ([#130](https://github.com/livefir/livetemplate/issues/130))
- enable burst mutation fuzz tests and fix KeyStability invariant ([#118](https://github.com/livefir/livetemplate/issues/118))
- handle complex insertion patterns in range differential operations ([#113](https://github.com/livefir/livetemplate/issues/113))

### Code Refactoring

- migrate log.Printf to structured slog logging ([#100](https://github.com/livefir/livetemplate/issues/100)) ([#123](https://github.com/livefir/livetemplate/issues/123))

### Documentation

- document auto-key behavioral change in release notes ([#121](https://github.com/livefir/livetemplate/issues/121))
- document fingerprint-based diff architecture ([#120](https://github.com/livefir/livetemplate/issues/120))


<a name="v0.8.2"></a>
## [v0.8.2] - 2026-02-02

### Features

- comprehensive fuzz testing framework with TypeScript oracle ([#110](https://github.com/livefir/livetemplate/issues/110))


<a name="v0.8.1"></a>
## [v0.8.1] - 2026-01-26

### Bug Fixes

- skip Redis tests gracefully when Docker is unavailable ([#109](https://github.com/livefir/livetemplate/issues/109))
- address Copilot review comments on API accuracy
- correct API references and range operation format in walkthrough

### Features

- auto-generated keys for range items without explicit key attribute ([#108](https://github.com/livefir/livetemplate/issues/108))
- progressive enhancement support for non-JS form submissions ([#102](https://github.com/livefir/livetemplate/issues/102))


<a name="v0.8.0"></a>
## [v0.8.0] - 2026-01-18


<a name="v0.7.12"></a>
## [v0.7.12] - 2026-01-10

### Bug Fixes

- preserve statics for conditional blocks in tree updates ([#84](https://github.com/livefir/livetemplate/issues/84))


<a name="v0.7.11"></a>
## [v0.7.11] - 2026-01-06

### Bug Fixes

- recognize append/prepend patterns to prevent statics resend on load_more ([#83](https://github.com/livefir/livetemplate/issues/83))


<a name="v0.7.10"></a>
## [v0.7.10] - 2026-01-04

### Bug Fixes

- handle range→else transitions in top-level range handling


<a name="v0.7.9"></a>
## [v0.7.9] - 2026-01-03

### Bug Fixes

- invalidate registry when conditional becomes empty ([#81](https://github.com/livefir/livetemplate/issues/81))


<a name="v0.7.8"></a>
## [v0.7.8] - 2025-12-27

### Bug Fixes

- **diff:** detect tree node changes when statics differ
- **mount:** enable flash messages on HTTP redirects with query params


<a name="v0.7.7"></a>
## [v0.7.7] - 2025-12-26

### Features

- add per-connection flash messages ([#79](https://github.com/livefir/livetemplate/issues/79))


<a name="v0.7.6"></a>
## [v0.7.6] - 2025-12-25

### Features

- add query parameter support for Mount and action handlers ([#78](https://github.com/livefir/livetemplate/issues/78))


<a name="v0.7.5"></a>
## [v0.7.5] - 2025-12-24

### Bug Fixes

- handle non-TreeNode to TreeNode transitions in range updates ([#77](https://github.com/livefir/livetemplate/issues/77))
- handle non-TreeNode to TreeNode transitions in range updates


<a name="v0.7.4"></a>
## [v0.7.4] - 2025-12-23

### Bug Fixes

- ensure Range.Statics populated for empty→items transitions ([#76](https://github.com/livefir/livetemplate/issues/76))


<a name="v0.7.3"></a>
## [v0.7.3] - 2025-12-22

### Bug Fixes

- support heterogeneous range items with per-item statics ([#75](https://github.com/livefir/livetemplate/issues/75))


<a name="v0.7.2"></a>
## [v0.7.2] - 2025-12-20

### Bug Fixes

- add type guard in SetDynamic to prevent raw structs in tree dynamics ([#74](https://github.com/livefir/livetemplate/issues/74))

### Features

- action.go updates for livepage ([#73](https://github.com/livefir/livetemplate/issues/73))


<a name="v0.7.1"></a>
## [v0.7.1] - 2025-12-14

### Bug Fixes

- mark range statics path in registry for proper caching ([#72](https://github.com/livefir/livetemplate/issues/72))


<a name="v0.7.0"></a>
## [v0.7.0] - 2025-12-10

### Documentation

- update all documentation for Controller+State API (v0.7.0) ([#70](https://github.com/livefir/livetemplate/issues/70))

### Features

- add component template registration support ([#71](https://github.com/livefir/livetemplate/issues/71))


<a name="v0.6.0"></a>
## [v0.6.0] - 2025-12-04


<a name="v0.5.2"></a>
## [v0.5.2] - 2025-12-03

### Documentation

- update client-attributes reference with reactive attributes and more ([#65](https://github.com/livefir/livetemplate/issues/65))
- add reactive attributes proposal ([#64](https://github.com/livefir/livetemplate/issues/64))

### Features

- store pattern redesign with automatic method dispatch ([#66](https://github.com/livefir/livetemplate/issues/66))


<a name="v0.5.1"></a>
## [v0.5.1] - 2025-11-30

### Documentation

- add authentication and session reference documentation ([#63](https://github.com/livefir/livetemplate/issues/63))


<a name="v0.5.0"></a>
## [v0.5.0] - 2025-11-30

### Documentation

- update documentation for Session API ([#62](https://github.com/livefir/livetemplate/issues/62))
- improve README structure and narrative flow ([#59](https://github.com/livefir/livetemplate/issues/59))

### Features

- add Session API for server-initiated actions ([#61](https://github.com/livefir/livetemplate/issues/61))
- add HTTP methods to ActionContext for authentication (v0.5) ([#60](https://github.com/livefir/livetemplate/issues/60))
- add coverage targets to Makefile ([#57](https://github.com/livefir/livetemplate/issues/57))


<a name="v0.4.2-debug.2"></a>
## [v0.4.2-debug.2] - 2025-11-22

### Bug Fixes

- add log package import for debug logging

### Documentation

- update investigation with breakthrough findings from timing instrumentation


<a name="v0.4.2-debug.1"></a>
## [v0.4.2-debug.1] - 2025-11-22


<a name="v0.4.1"></a>
## [v0.4.1] - 2025-11-22

### Bug Fixes

- use async WebSocket Send() instead of blocking WriteMessage() ([#56](https://github.com/livefir/livetemplate/issues/56))


<a name="v0.4.0"></a>
## [v0.4.0] - 2025-11-22

### Code Refactoring

- **registry:** achieve Grade A code quality for async WebSocket ([#55](https://github.com/livefir/livetemplate/issues/55))


<a name="v0.3.2"></a>
## [v0.3.2] - 2025-11-20

### Bug Fixes

- convert validation error field names to lowercase


<a name="v0.3.1"></a>
## [v0.3.1] - 2025-11-19

### Bug Fixes

- send live tree update after upload completion ([#54](https://github.com/livefir/livetemplate/issues/54))
- send live tree update after upload completion ([#53](https://github.com/livefir/livetemplate/issues/53))

### Features

- Phoenix LiveView-inspired file upload system v0.3.0 ([#52](https://github.com/livefir/livetemplate/issues/52))


<a name="v0.3.0"></a>
## [v0.3.0] - 2025-11-12

### Bug Fixes

- use GOWORK=off in release script to avoid workspace issues
- address minor code review issues
- address code review feedback

### Code Refactoring

- make New() fail-fast on template parsing errors ([#51](https://github.com/livefir/livetemplate/issues/51))

### Documentation

- add optimization task list to performance bottlenecks
- add performance section to README
- add performance characteristics analysis
- add comprehensive benchmarking guide
- document performance bottlenecks from profiling
- add design and implementation plan

### Performance Improvements

- address code review recommendations
- establish performance baseline
- add end-to-end user journey benchmarks
- add end-to-end template benchmarks
- add Phase 4 (Render) and Phase 5 (Send) benchmarks
- add Phase 3 (Diff) benchmarks
- add Phase 2 (Build) benchmarks
- add Phase 1 (Parse) benchmarks


<a name="v0.2.1"></a>
## [v0.2.1] - 2025-11-11

### Bug Fixes

- allow template discovery in internal directories for multi kit support
- template auto-discovery for go run and lvt serve ([#49](https://github.com/livefir/livetemplate/issues/49))
- improve template auto-discovery robustness ([#47](https://github.com/livefir/livetemplate/issues/47))

### Documentation

- remove version-specific references from contributor walkthrough
- create comprehensive contributor walkthrough for 5-phase architecture
- simplify README to focus on core value proposition ([#48](https://github.com/livefir/livetemplate/issues/48))


<a name="v0.2.0"></a>
## [v0.2.0] - 2025-11-09

### Code Refactoring

- improve key generation and fingerprinting robustness
- complete Phase 2 - move 4 functions to internal packages ([#44](https://github.com/livefir/livetemplate/issues/44))
- align template.go with 5-phase architecture ([#43](https://github.com/livefir/livetemplate/issues/43))
- reduce public API surface area from 11 to 7 files ([#46](https://github.com/livefir/livetemplate/issues/46))
- **conditional:** eliminate duplication and improve error handling ([#40](https://github.com/livefir/livetemplate/issues/40))
- **context:** achieve Grade A code quality ([#31](https://github.com/livefir/livetemplate/issues/31))
- **field:** achieve Grade A code quality ([#36](https://github.com/livefir/livetemplate/issues/36))
- **fingerprint:** fix circular detection and improve robustness
- **helpers:** achieve Grade A code quality ([#35](https://github.com/livefir/livetemplate/issues/35))
- **parse:** achieve Grade A code quality ([#38](https://github.com/livefir/livetemplate/issues/38))
- **parse:** achieve Grade A code quality ([#41](https://github.com/livefir/livetemplate/issues/41))
- **prepare:** achieve Grade A code quality ([#34](https://github.com/livefir/livetemplate/issues/34))
- **range:** achieve Grade A code quality ([#37](https://github.com/livefir/livetemplate/issues/37))
- **range_ops:** achieve Grade A code quality ([#33](https://github.com/livefir/livetemplate/issues/33))
- **render:** achieve Grade A code quality ([#42](https://github.com/livefir/livetemplate/issues/42))
- **render:** performance, security, and quality improvements ([#27](https://github.com/livefir/livetemplate/issues/27))
- **template:** achieve Grade A- code quality with 5-phase architecture ([#45](https://github.com/livefir/livetemplate/issues/45))
- **tree_compare:** achieve Grade A code quality ([#32](https://github.com/livefir/livetemplate/issues/32))
- **types:** achieve Grade A quality with comprehensive tests and documentation
- **var_context:** achieve Grade A code quality ([#39](https://github.com/livefir/livetemplate/issues/39))
- **wrapper:** improve security, correctness, and robustness - Grade A ([#29](https://github.com/livefir/livetemplate/issues/29))


<a name="v0.1.3"></a>
## [v0.1.3] - 2025-11-07


<a name="ls"></a>
## [ls] - 2025-11-07

### Bug Fixes

- update release script for Go-only releases
- use absolute paths for replace directives in cross-repo tests
- resolve race conditions in RedisBroadcaster

### Code Refactoring

- API reduction for v0.2.0 - reduce public API surface area ([#23](https://github.com/livefir/livetemplate/issues/23))

### Documentation

- update RELEASE.md for Go-only releases

### Features

- Code review backlog implementation - Issues [#12](https://github.com/livefir/livetemplate/issues/12)-52 ([#24](https://github.com/livefir/livetemplate/issues/24))
- add comprehensive unit tests for internal packages ([#22](https://github.com/livefir/livetemplate/issues/22))

### BREAKING CHANGE


SessionStore methods now require context.Context parameter

This change adds proper context propagation throughout the session store
layer, enabling timeout control, cancellation, and tracing for all Redis
and session operations.

Changes to SessionStore interface:
- Get(ctx context.Context, groupID string) Stores
- Set(ctx context.Context, groupID string, stores Stores)
- Delete(ctx context.Context, groupID string)
- List(ctx context.Context) []string

Implementation updates:

MemorySessionStore:
- Accepts context parameter for interface compliance
- Operations are in-memory so context not used internally

RedisSessionStore:
- Uses provided context for all Redis operations
- getWithRetry and execPipelineWithRetry now respect context
- Context-aware sleep during retry backoff
- Checks for context cancellation before each retry attempt

Benefits:
- Redis operations can be cancelled mid-flight
- Timeouts are properly respected across retry logic
- Trace IDs and request metadata can be propagated
- Better observability in distributed systems
- Prevents resource leaks from hung operations

Migration guide:
- All SessionStore method calls must now pass context
- Use r.Context() in HTTP handlers for request-scoped context
- Use context.Background() for background operations
- Consider using context.WithTimeout() for bounded operations

### Breaking Change


No - added field to struct, backward compatible.

Note: Only one pre-existing test failure (TestTemplateGenerateTreeWithFuncMap)

🤖 Generated with [Claude Code](https://claude.com/claude-code)


<a name="v0.1.2"></a>
## [v0.1.2] - 2025-11-03

### Bug Fixes

- exclude extracted components from test workflow

### Features

- add cross-repository testing and local development workflows


<a name="v0.1.1"></a>
## [v0.1.1] - 2025-11-03


<a name="v0.1.0"></a>
## v0.1.0 - 2025-11-03

### Bug Fixes

- improve binary build and archive naming in release script
- increase test timeout in release script from 30s to 120s
- remove t.Parallel() from e2e tests to prevent timeout deadlocks
- resolve flaky TestConnectionLimits_ConcurrentAccess test
- add LVT_DEV_MODE to todos e2e test and update hardcoded client paths
- set LVT_DEV_MODE=true in test server startup
- correct observability API usage in example
- prevent accidental .golangci.yml restoration
- resolve all golangci-lint issues and enhance CI validation
- **lvt:** prevent auth tests from generating files in commands/internal ([#19](https://github.com/livefir/livetemplate/issues/19))
- **lvt:** move auth command under lvt gen subcommands ([#17](https://github.com/livefir/livetemplate/issues/17))

### Code Refactoring

- Phase 4 - Extract large functions into internal/diff package
- move remaining build functions to internal/build (Phase 3.2)
- move fingerprinting functions to internal/build
- integrate internal/parse package and remove tree_ast.go
- move tree types to internal/build package
- convert TDD tests to maintainable table-driven format

### Documentation

- Update documentation for repository restructuring
- Complete Milestone 2 - Horizontal Scaling Documentation & Implementation ([#20](https://github.com/livefir/livetemplate/issues/20))
- add first principles document and fix pre-commit hook ([#18](https://github.com/livefir/livetemplate/issues/18))
- update all docs to reflect v1.0 internal package architecture
- Phase 5 - Migration guide, observability example, and test fixtures
- mark refactoring as complete and ready to merge
- update REFACTORING_PROGRESS.md for Phase 3 completion
- update REFACTORING_PROGRESS.md for Phase 3.1 completion
- update REFACTORING_PROGRESS.md - Phase 2 complete
- add comprehensive observability guide
- comprehensive documentation audit and API accuracy fixes ([#4](https://github.com/livefir/livetemplate/issues/4))

### Features

- update release script to use GitHub CLI and publish npm package
- add testcontainers for Redis testing
- Add deployment stack generation (lvt gen stack) ([#21](https://github.com/livefir/livetemplate/issues/21))
- create internal/parse package for template parsing
- observability and architecture documentation
- add comprehensive TDD tests for all Go template actions
- implement comprehensive granular fragment support for all template actions
- implement granular range fragment system with CRUD operations
- **lvt:** add lvt gen auth command - Complete (Phases 1-6) ([#15](https://github.com/livefir/livetemplate/issues/15))


[Unreleased]: https://github.com/livefir/livetemplate/compare/v0.8.23...HEAD
[v0.8.23]: https://github.com/livefir/livetemplate/compare/v0.8.22...v0.8.23
[v0.8.22]: https://github.com/livefir/livetemplate/compare/v0.8.21...v0.8.22
[v0.8.21]: https://github.com/livefir/livetemplate/compare/v0.8.20...v0.8.21
[v0.8.20]: https://github.com/livefir/livetemplate/compare/v0.8.19...v0.8.20
[v0.8.19]: https://github.com/livefir/livetemplate/compare/v0.8.18...v0.8.19
[v0.8.18]: https://github.com/livefir/livetemplate/compare/v0.8.17...v0.8.18
[v0.8.17]: https://github.com/livefir/livetemplate/compare/v0.8.16...v0.8.17
[v0.8.16]: https://github.com/livefir/livetemplate/compare/v0.8.15...v0.8.16
[v0.8.15]: https://github.com/livefir/livetemplate/compare/v0.8.14...v0.8.15
[v0.8.14]: https://github.com/livefir/livetemplate/compare/v0.8.13...v0.8.14
[v0.8.13]: https://github.com/livefir/livetemplate/compare/v0.8.12...v0.8.13
[v0.8.12]: https://github.com/livefir/livetemplate/compare/v0.8.11...v0.8.12
[v0.8.11]: https://github.com/livefir/livetemplate/compare/v0.8.10...v0.8.11
[v0.8.10]: https://github.com/livefir/livetemplate/compare/v0.8.9...v0.8.10
[v0.8.9]: https://github.com/livefir/livetemplate/compare/v0.8.8...v0.8.9
[v0.8.8]: https://github.com/livefir/livetemplate/compare/v0.8.7...v0.8.8
[v0.8.7]: https://github.com/livefir/livetemplate/compare/v0.8.6...v0.8.7
[v0.8.6]: https://github.com/livefir/livetemplate/compare/v0.8.5...v0.8.6
[v0.8.5]: https://github.com/livefir/livetemplate/compare/v0.8.4...v0.8.5
[v0.8.4]: https://github.com/livefir/livetemplate/compare/v0.8.3...v0.8.4
[v0.8.3]: https://github.com/livefir/livetemplate/compare/v0.8.2...v0.8.3
[v0.8.2]: https://github.com/livefir/livetemplate/compare/v0.8.1...v0.8.2
[v0.8.1]: https://github.com/livefir/livetemplate/compare/v0.8.0...v0.8.1
[v0.8.0]: https://github.com/livefir/livetemplate/compare/v0.7.12...v0.8.0
[v0.7.12]: https://github.com/livefir/livetemplate/compare/v0.7.11...v0.7.12
[v0.7.11]: https://github.com/livefir/livetemplate/compare/v0.7.10...v0.7.11
[v0.7.10]: https://github.com/livefir/livetemplate/compare/v0.7.9...v0.7.10
[v0.7.9]: https://github.com/livefir/livetemplate/compare/v0.7.8...v0.7.9
[v0.7.8]: https://github.com/livefir/livetemplate/compare/v0.7.7...v0.7.8
[v0.7.7]: https://github.com/livefir/livetemplate/compare/v0.7.6...v0.7.7
[v0.7.6]: https://github.com/livefir/livetemplate/compare/v0.7.5...v0.7.6
[v0.7.5]: https://github.com/livefir/livetemplate/compare/v0.7.4...v0.7.5
[v0.7.4]: https://github.com/livefir/livetemplate/compare/v0.7.3...v0.7.4
[v0.7.3]: https://github.com/livefir/livetemplate/compare/v0.7.2...v0.7.3
[v0.7.2]: https://github.com/livefir/livetemplate/compare/v0.7.1...v0.7.2
[v0.7.1]: https://github.com/livefir/livetemplate/compare/v0.7.0...v0.7.1
[v0.7.0]: https://github.com/livefir/livetemplate/compare/v0.6.0...v0.7.0
[v0.6.0]: https://github.com/livefir/livetemplate/compare/v0.5.2...v0.6.0
[v0.5.2]: https://github.com/livefir/livetemplate/compare/v0.5.1...v0.5.2
[v0.5.1]: https://github.com/livefir/livetemplate/compare/v0.5.0...v0.5.1
[v0.5.0]: https://github.com/livefir/livetemplate/compare/v0.4.2-debug.2...v0.5.0
[v0.4.2-debug.2]: https://github.com/livefir/livetemplate/compare/v0.4.2-debug.1...v0.4.2-debug.2
[v0.4.2-debug.1]: https://github.com/livefir/livetemplate/compare/v0.4.1...v0.4.2-debug.1
[v0.4.1]: https://github.com/livefir/livetemplate/compare/v0.4.0...v0.4.1
[v0.4.0]: https://github.com/livefir/livetemplate/compare/v0.3.2...v0.4.0
[v0.3.2]: https://github.com/livefir/livetemplate/compare/v0.3.1...v0.3.2
[v0.3.1]: https://github.com/livefir/livetemplate/compare/v0.3.0...v0.3.1
[v0.3.0]: https://github.com/livefir/livetemplate/compare/v0.2.1...v0.3.0
[v0.2.1]: https://github.com/livefir/livetemplate/compare/v0.2.0...v0.2.1
[v0.2.0]: https://github.com/livefir/livetemplate/compare/v0.1.3...v0.2.0
[v0.1.3]: https://github.com/livefir/livetemplate/compare/ls...v0.1.3
[ls]: https://github.com/livefir/livetemplate/compare/v0.1.2...ls
[v0.1.2]: https://github.com/livefir/livetemplate/compare/v0.1.1...v0.1.2
[v0.1.1]: https://github.com/livefir/livetemplate/compare/v0.1.0...v0.1.1
