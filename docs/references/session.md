# Session Reference

Session infrastructure in LiveTemplate handles state storage, connection management, and WebSocket configuration. Below: the state safety guarantees, the session stores, connection management, and what to tune before production.

For pushing updates from server-side code, see [Server Actions Reference](server-actions.md).

## Overview

### Key Concepts

- **Session groups**: Isolation boundaries for shared state. All connections with the same `groupID` share the same state instance.
- **State**: Application state cloned per session group via `AsState()`
- **Connections**: Individual WebSocket connections within a group
- **Session store**: Persistence layer for session groups (in-memory or Redis)

### State Persistence

State persistence is controlled at the field level using the `lvt:"persist"` struct tag. After each successful action (WebSocket, HTTP POST, dispatched, server-initiated), core saves the fields tagged with `lvt:"persist"` to the SessionStore, if one of them changed. Fields without the tag are ephemeral -- they start at their zero value on each page load and are populated by `Mount()` from the database, URL params, or other sources.

The SessionStore is only consulted when at least one field in the state struct has the `lvt:"persist"` tag. If no fields are tagged, the state is fully ephemeral -- equivalent to the old `WithEphemeralState()` behavior -- and no fields are read from or written to the SessionStore.

```go
type TodoState struct {
    // Persisted -- survives page refresh
    Filter string `json:"filter" lvt:"persist"`
    Page   int    `json:"page" lvt:"persist"`

    // Ephemeral -- loaded fresh by Mount()
    Items      []Todo `json:"items"`
    TotalCount int    `json:"total_count"`
}
```

In this example, `Filter` and `Page` survive page refreshes because they are persisted to the SessionStore. `Items` and `TotalCount` are ephemeral -- they start as zero values and are loaded fresh by `Mount()` on every request, ensuring data is always current from the database.

**Why selective persistence?** LiveTemplate supports both WebSocket and HTTP-only modes. In WebSocket mode, state naturally lives in memory for the lifetime of the connection. In HTTP-only mode (progressive enhancement), each request is stateless -- without persistence, form submissions via POST-Redirect-GET would lose UI state like filters and pagination. Selective persistence lets you persist only the lightweight UI state that needs to survive page refreshes, while keeping database-sourced data ephemeral and always fresh from `Mount()`.

**Mount() lifecycle:** `Mount()` is called on every HTTP request (GET and POST) and every WebSocket connect (new and reconnect). It receives the current state (with persisted fields restored, ephemeral fields at zero value) and returns refreshed state. This ensures data is always fresh from the database. Keep Mount cheap -- it runs on every request.

**Mount on POST:** Since Mount runs before actions on HTTP POST, it must populate ephemeral fields (e.g., `state.Items = db.GetItems(state.Filter)`). Persisted fields like `Filter` and `Page` are already restored from the SessionStore before Mount receives the state. Guard side effects with `ctx.IsInitialMount()` (preferred — true only on HTTP GET) or the older `ctx.Action() == ""` (true on GET, internal navigate POSTs, and WS connects/reconnects).

### State Persistence Matrix

Fields tagged with `lvt:"persist"` follow this persistence schedule. Untagged fields are always ephemeral (zero value on load, populated by `Mount()`). If no fields have the `lvt:"persist"` tag, the state never uses the SessionStore.

| Operation | `lvt:"persist"` fields | Untagged fields |
|-----------|----------------------|-----------------|
| Mount() (new session) | Persisted | Zero value, loaded by Mount() |
| Mount() (HTTP GET) | Restored from store, then persisted | Zero value, loaded by Mount() |
| Mount() (HTTP POST) | Restored from store, then persisted | Zero value, loaded by Mount() |
| Mount() (WS reconnect) | Restored from store, then persisted | Zero value, loaded by Mount() |
| OnConnect() (WS connect) | Not persisted | Not persisted |
| HTTP POST action | Persisted on success | In-memory only, discarded after response |
| WebSocket action | Persisted on success | In-memory for connection lifetime |
| Form with a file, on a page with a WebSocket | Persisted on success | As for a WebSocket action. `Mount` runs first and can refuse the form, but its data do not come to the page. If the page reconnects while the form runs, it keeps those that the action changed. If a slow action of the page runs, or if the user signed in as a different person, the fields start as for an HTTP POST |
| Dispatched action | Persisted on success | In-memory for connection lifetime |
| Server action | Persisted on success | In-memory for connection lifetime |
| Page refresh | Restored from store | Zero value, loaded by Mount() |

### Sync Fields Follow the Session's Other Tabs

A field tagged `lvt:"persist,sync"` survives a reload like any persist field. When an action changes it, every other open tab of the same session on the same page follows. The app writes no `Subscribe`, no `Publish` and no extra action:

```go
type ShopState struct {
    Cart   []Item `lvt:"persist,sync"` // the same in every open tab
    Search string `lvt:"persist"`      // each tab keeps its own
}

func (c *ShopController) Add(state ShopState, ctx *livetemplate.Context) (ShopState, error) {
    state.Cart = append(state.Cart, c.Items.Find(ctx.GetString("id")))
    return state, nil
}
```

Open the page in two tabs and add an item in one. Both show the new cart.

Each other tab does three things:

1. It replaces its `lvt:"persist,sync"` fields with the stored ones.
2. It keeps every other field, with or without the `persist` tag.
3. It runs `Mount()` again, so data that `Mount()` loads from a sync field is fresh, and it gets one update.

The rules for what counts:

- An action over WebSocket, a plain HTTP form POST, an upload handler and an `Async` result all count.
- An action that changes no sync field sends the other tabs nothing.
- Only tabs of the same session on the same page take part. Another session, another device and another page get nothing. The page is the URL path in the address bar, also if the WebSocket has a different address.
- A tab that follows does not pass the change on, so one click makes one update per tab.
- With several instances, the change travels over the configured `PubSubBroadcaster`. The instances need a shared `SessionStore`, as persist fields already do.

Each action starts from the state of its own tab. If two tabs change one field, the store has the value of the save that came last. A slow action or an `Async` saves only when it ends, so it can write over a change that a different tab made in the meantime. A `lvt:"persist,sync"` field that the action does not change keeps the value of the other tab.

Fields with `lvt:"persist"` alone belong to one tab. If an action changes a stored field, the save writes all of them together. So a reload shows the fields of the tab that saved last, and never a mix of two tabs. A new tab also starts with them.

An action that gives each stored field the value that its own tab already shows saves nothing. For example, tab A shows `Filter` "open", and tab B then changes it to "all". If the user chooses "open" in tab A again, the store keeps "all". For a field that several tabs change, use `lvt:"persist,sync"`: tab A then also shows "all", and the click changes it.

If the store fails to save a change, the library logs an error and the other tabs keep what they have. They follow again at the next change that is saved.

The library finds a change by comparing the JSON of each persist field with the last one that this tab loaded or saved. A field with its own `MarshalJSON` must give the same JSON for the same value. If not, every action saves the field, and syncs it.

Leave the `sync` word out for a value that belongs to one tab, such as a search, a page number or the row that a delete dialog asks about.

The store has one copy of each persist field for each path, not one for each tab. After a reload, a tab shows the values that the tabs of this path saved last.

For data outside the state, such as rows in a database, and for other users or devices, use [Subscribe and Publish](#explicit-peer-refresh).

### Persistence and Path Navigation

Each path has its own stored fields. They survive a page refresh (F5) and a WebSocket reconnect, and not a visit to a different path. If the user opens `/posts/1`, then `/posts/2`, and then `/posts/1` again, this page starts fresh:

- If a tab still shows `/posts/1`, its fields stay, and a second tab of this path gets them too. A tab whose network broke counts for 30 seconds, or until this browser loads a different page. This is also true with several servers and one store.
- A tab counts only for its own login. If a cookie of the tab changed or is gone, for example after a sign-out, a new page of this path starts fresh.
- This rule covers the handlers of one `SessionStore` that have stored fields.

- `/posts/1` and `/posts/2` have their own values of the same field, also at the same moment in two tabs. `/posts/1/` and `/posts/1` are the same path, and the query does not count.
- A path that the user opens for the first time starts fresh, and `Mount()` runs.
- Two handlers with one `SessionStore` do not see the fields of each other, if their templates have different names or `http.StripPrefix` takes off different prefixes. If a proxy changes the path before your app, give the templates different names.
- One handler behind two prefixes, such as `/en` and `/de`, has separate fields for each. For a value that several pages need, such as the name of the user, use your own store or the [authentication](authentication.md).
- Until v0.39.12, handlers with one `SessionStore` shared the fields with equal names, also by mistake. If a new handler has such a field, the library writes a warning to the log at the start. For the steps of a wizard on several pages, keep the values in your own store, with `ctx.GroupID()` as the key.

The two built-in stores keep at most 50 paths for each session. If there are more, the path that nobody changed for the longest time starts fresh again. This is also true if all paths but the last one together have more than 1 MiB. An open tab of such a path stores its fields again.

**The name of a page.** A WebSocket or a form can have a different address than its page, for example with the option `wsUrl` of the client. It still uses the fields of its page:

- The HTML has a name for the page in the attribute `data-lvt-page`. The client sends it with each request, as `lvt-page` in the address or in the header `X-Lvt-Page`. `Mount` and your `Authenticator` do not see it. Middleware does. If it refuses the address, for example because of a signature over the whole query, the client tries again without the name.
- A form without JavaScript has no name. The library then uses the `Referer`, if it is a page of your app that the session has opened. If your app sends `Referrer-Policy: no-referrer`, this does not work.
- Without both, the library uses the fields of the page that the browser opened last.

The name is no secret, and it gives no access. The library looks only in the session of the request.

### The end of a session

A page belongs to the last person that the library made it for. If a different person comes to the browser, the page loads again. So it does not show him the data of the last person.

A session is one person at one browser, from one sign-in or sign-out to the next. Its random name is in the cookie `livetemplate-session`, or in `__Host-livetemplate-session` over HTTPS. After the end of a session, each open tab asks the library who is at the browser. During this question, the page is hidden and sends nothing:

| Who is at the browser now | What the open tab does |
|---|---|
| The same user, by the ID of your `Authenticator` | It keeps the page, the typed text, the cursor and the scroll position |
| A different user, a guest, or nobody | It loads the page again and starts fresh |
| A user, and the tab was the page of a guest | It loads the page again and starts fresh |

A login that runs out does not end the session. The open tabs stay, and `Mount` and the actions run without a user ID. If the same user signs in again, the tabs are his again and keep the typed text. If a different user signs in, they load again.

These calls end a session:

| The app | What ends the session |
|---|---|
| Uses `CookieAuthenticator` | `SignOut` ends it. `SignIn` ends it for a guest and for a different user. The stored fields stay |
| Signs out in an action | `ctx.EndSession()`. It also removes the stored fields |
| Has its own handler for the login or the logout | `livetemplate.EndSession(w, r)`. It also removes the stored fields, but not those of a user whom the same answer signs in again |

An action that clears its fields clears them for its own path only. When a user signs out, call `ctx.EndSession()`:

```go
func (c *AccountController) SignOut(_ AccountState, ctx *livetemplate.Context) (AccountState, error) {
	return AccountState{}, ctx.EndSession()
}
```

In a handler that is no LiveTemplate action, call the function `livetemplate.EndSession` before you write the answer:

```go
func logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "login", Path: "/", MaxAge: -1})
	livetemplate.EndSession(w, r)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
```

First delete the login, also in your database, and then call the function. Redirect to a page with the LiveTemplate client, because this page tells the other tabs of the browser about the new session.

The end of a session does these things:

- `ctx.EndSession()` and `livetemplate.EndSession(w, r)` remove the stored fields of all paths. `SignIn` and `SignOut` keep them for the next sign-in of the user.
- All open tabs of this browser, in each handler of the process, ask who is at the browser, as the first table says. They wait for the answer of the sign-out, because the browser then has the new cookies. They wait at most 15 seconds, and then the login that the browser sends decides.
- A tab that starts fresh loses the text that the user typed there, but did not send.
- The page of the action always loads again. To show your own page, go to it with `ctx.Redirect`.
- A tab that had no network, or that the browser froze, asks when it wakes. The library refuses its first request and stores nothing of it, also if the next person has signed in by then.
- A page without a WebSocket shows the old text until its next click or load. The library refuses this click, and the page loads again.
- The values of `data-lvt-redact` fields and the flash messages of before go away. A flash that the sign-out action sets stays.
- A click or an upload that the library refused at this moment did not run. If the same user is there, the tab sends it again after the question. For anybody else, it is dropped. The address of a direct upload works on only for the same user.
- In a tab that keeps its page, the values that are not stored start again, as after a break of the network.
- What still runs for the session sends nothing to it from then on, also if the tab keeps its page. The tab connects again, as after a short break of the network, and `Mount` runs again. Each `Async` and `Stream` stops with its tab, `TriggerAction` returns an error, and an action that already runs at this moment stores nothing. Without a user ID, a late `Publish` to `ctx.SelfTopic()` is dropped. With a user ID, that topic is the one of the user, so it still reaches the other devices. A `Publish` to a different topic and `livetemplate.Changed` still work, because they are news for everybody who listens.

**The other devices of the user stay signed in.** Their tabs stay open. If your app calls `EndSession`, the stored fields of the user are gone on all devices. A tab there loads again when it stores a field the next time. To close the pages of a user on all devices, call [`handler.Close`](pubsub.md#handlerclosetopic-reason) with `livetemplate.UserTopic(id)`.

**The login.** `EndSession` does not remove a login cookie. Do this in the same action, before or after it. A cookie needs an action over HTTP, see [Sign in and sign out](authentication.md#sign-in-and-sign-out).

**Errors.** If the `SessionStore` fails, the session is over all the same, and `ctx.EndSession()` returns an error. The user sees "The session ended, but its saved data is not removed yet.", and the log has the cause.

**Where you can call `ctx.EndSession()`.** In an action, in the `Mount` of a link, and in `Mount` when the browser loads a page. In `OnConnect`, in the `Mount` of a new WebSocket, in `OnUpload` or after the method ended, it returns an error. In a unit test without a handler, it does nothing.

**A sign-out page.** A page can sign out in its `Mount`:

```go
func (c *ByeController) Mount(_ ByeState, ctx *livetemplate.Context) (ByeState, error) {
	if ctx.IsInitialMount() {
		if err := c.Auth.SignOut(ctx); err != nil {
			return ByeState{}, err
		}
	}
	return ByeState{}, ctx.EndSession()
}
```

The page belongs to the new session and can stay open. If its `Mount` runs again, `SignOut` and `ctx.EndSession()` do nothing. So the next person can work in a different tab while the sign-out page is still open.

**Several apps on one host.** They share the cookie. A sign-out in one app also ends the session in the others. A user who is signed in there keeps the login and the page. A guest there starts fresh, and his stored fields are gone. On `localhost`, all ports are one host.

**A guest who signs in.** His other tabs load again, and with `EndSession`, his stored fields are gone. Keep a cart in your database, under a cookie of your own.

**The user ID decides.** So two people who share one user ID are one person for the library, also at one browser. If you have two `Authenticator`s, for example one for customers and one for staff, give each person a different ID in both. A handler without an `Authenticator` sees each visitor as a guest, also if your own middleware checks the login. After each sign-in with `EndSession`, its open tabs start fresh. Give each handler behind a login the same `Authenticator`.

**Middleware.** The question of a tab is a `HEAD` request to the address of the page. Let it through as a `GET` request. If middleware answers it, for example with a redirect to the login page, the tab asks again for one second. Then it loads again. After an answer 401, it asks again for 15 seconds, because the login can have a fault. So if your `Authenticator` gives an error for guests, the other tabs are hidden for 15 seconds after a sign-out. Return an empty user ID for a guest, and they load at once.

**Several servers.** With a `PubSubBroadcaster`, the tabs on the other servers close too. Without one, the tabs of the browser tell each other when one of them shows a page of the new session.

**What it does not do.**

- An app with its own login that calls nothing of this keeps the old pages open. The library closes them only if an open page would now show a different user, or if a user comes after the login ran out. If the cookie of an open tab goes away, the library writes one line into the log.
- If your app deletes the login first, no tab is open, and your `Authenticator` gives several people one group, `livetemplate.EndSession` cannot find the stored fields. In such an app, remove them with `store.Delete`.
- If a browser refuses all cookies, the library cannot know that two tabs belong together. If they have a user ID, they still close together.
- If the WebSocket has a different host than the page, it does not get the session cookie. The library then finds the tab only by its login cookie, so set this cookie for both hosts. Without it, the tab hears of a sign-out only from the other tabs or at its next load.
- A page at `http` and a page at `https` have two sessions. A sign-out in one does not close the other.
- In an app without a WebSocket, a tab hears of a sign-out from a page of the new session in a different tab. Else it hears of it when it wakes, or at its next click. If the sign-out ends on a page without the client, no page tells it.
- If a sign-out needs more than 15 seconds and ends on a page without the client, an open tab can stay signed in. It hears of the sign-out when a page of the new session opens. Delete the login in your database first, and this cannot occur.
- With several servers that share neither a store nor a `PubSubBroadcaster`, a flash can show on the next page. This is a flash of an action that ends after the sign-out.
- If a frame on a different site sends no cookie of the library, a sign-out in this frame does not close the other tabs of the browser. A sign-out in the other tabs closes the frame.
- Do not put a page of LiveTemplate into a shared cache. The page belongs to one browser, so a different browser connects about one second later.
- A form that the browser sends without the client names no page, so the library cannot refuse it.
- A tab with an older client connects again after up to 20 seconds, or at its next click. It then shows the fresh state, but a field with the cursor can keep its text. Update the client together with the library.
- An app inside a different page, with `embedded: true` in the client, empties itself and connects again. It does not load that page.

**Without `EndSession`.** `store.Delete(ctx, ctx.GroupID())` still removes the stored fields of a session. But an open tab stores its fields again at its next action, so do not use it for a sign-out.

If an action makes all stored fields of its path empty, the library stores all of them. So a field that a different tab changed in the meantime is gone too.

**Changing a stored field.** Do it in `Mount` or in an action. Core gives each record a version, so do not write into the store yourself.

### What the session store is not for

`lvt:"persist"` and the `SessionStore` provide **session continuity** — carrying UI state across a refresh or reconnect within a session group. They are not a durable application datastore:

- The default `MemorySessionStore` is in-process. A **server relaunch loses every session**; the browser's cookie survives but now misses the fresh empty store, so persist fields fall back to their zero values and `Mount()` repopulates them. `RedisSessionStore` survives a relaunch, but its purpose is shared continuity across instances, not per-user durable storage.
- Persistence is keyed by the cookie-derived `groupID`. State stored there is scoped to *that browser session*, not to a user — the same person on a second device (a different cookie) gets a different group.

So data that must **outlive a process relaunch** or mean the same thing **across a user's sessions and devices** — durable user preferences, saved documents, anything you'd call "app data" — belongs in your own store (a file, your database), loaded in `Mount()`. Keep only genuine session-continuity state (filters, pagination, an in-progress draft) on `lvt:"persist"`. Mixing the two is the trap: a preference parked in the session silently resets on the next relaunch. The framework deliberately owns session continuity and leaves durable app data to the app.

### Explicit Peer Refresh

```go
func (c *TodoController) Mount(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    _ = ctx.Subscribe(ctx.SelfTopic()) // opt in to peer fan-out for this session
    state.Items = c.DB.GetItems(ctx.UserID())
    return state, nil
}

func (c *TodoController) Add(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    c.DB.AddItem(ctx.UserID(), ctx.GetString("text"))
    state.Items = c.DB.GetItems(ctx.UserID())
    ctx.Publish(ctx.SelfTopic(), "RefreshTodos", nil)
    return state, nil
}

func (c *TodoController) RefreshTodos(state TodoState, ctx *livetemplate.Context) (TodoState, error) {
    state.Items = c.DB.GetItems(ctx.UserID())
    return state, nil
}
```

For data that other users change, too, use [`Reads` and `Changed`](controller-pattern.md#run-mount-again-when-data-changes). The store then needs no `Publish`.

**How it works:**
- Each browser gets a unique session ID (via cookie: `livetemplate-id`)
- All tabs in the same browser share this session ID (`groupID`); `ctx.SelfTopic()` resolves to the reserved-namespace topic `lvt:session:<groupID>` for that session
- `Mount` subscribes the calling connection to `SelfTopic()` — this opt-in is what makes the connection a peer-receiver; without it, only a changed `lvt:"persist,sync"` field reaches the tab
- After a successful action, queued `ctx.Publish` calls fan out to every subscriber of the named topic in the group
- Each peer connection runs the named action with its own state, reloading from the database
- If no peer subscribed (or the action did not `Publish`), no cross-tab dispatch occurs

## State Safety

LiveTemplate ensures safe state management through two dimensions: **purity enforcement** (preventing dependency types in state) and **session isolation** (preventing cross-user data leakage). For the full Controller+State pattern, see the [Controller+State Pattern Reference](controller-pattern.md).

### State Purity

State purity is enforced through four layers. Each layer catches different classes of mistakes.

#### Layer 1: Compile-Time Type Separation

Controllers and state are separate types. Action methods receive state by value and return a modified copy:

```go
func (c *Controller) Action(state State, ctx *livetemplate.Context) (State, error)
```

The controller is a singleton holding shared dependencies (DB, Logger). State is pure data cloned per session. Because state is passed by value, mutations in the action body don't affect the original — the framework only applies the returned copy.

#### Layer 2: Runtime Dependency Detection

`AsState[T]()` validates the state type at registration time using `validatePureState[T]()`. This performs a recursive descent through:

- Direct struct fields
- Nested structs and pointer-to-struct fields
- Slice, array, and map element types

If a dependency type is found, `AsState` **panics immediately** with an actionable message:

```
livetemplate.AsState: field DB appears to be a dependency (*sql.DB) - move to controller
```

**Detected Dependency Patterns:**

| Pattern | Category |
|---------|----------|
| `*sql.DB` | Database |
| `*sql.Tx` | Database |
| `*sql.Conn` | Database |
| `*slog.Logger` | Logging |
| `*log.Logger` | Logging |
| `*http.Client` | Network |
| `*redis.Client` | Cache |
| `io.Writer` | I/O |
| `io.Reader` | I/O |

Detection is heuristic — it matches these 9 known dependency patterns by comparing the reflected type string (for example, `*sql.DB`). Struct wrappers that embed these types (e.g., `type AppDB struct{ *sql.DB }`) are still detected because validation descends into nested struct fields. Defined pointer types (e.g., `type AppDB *sql.DB`) and other third-party types (e.g., `*pgxpool.Pool`) are **not** caught by this layer. Layer 4 (the test helper) runs the same validation logic but reports failures as test errors instead of panics.

#### Layer 3: Serialization Boundary

Each new session gets a deep copy of state via JSON marshal/unmarshal. This catches non-serializable fields that pass Layer 2:

- Functions and closures
- Channels
- Unexported fields (ignored by `encoding/json`; data in these fields is not cloned or persisted)
- Circular references

If state contains functions, channels, or circular references, the JSON round-trip fails at runtime when the first session is created; unexported fields are silently omitted from the cloned and persisted state.

#### Layer 4: Test Helper

`AssertPureState[T](t)` runs the same validation as Layer 2 but fails the test instead of panicking:

```go
func TestState(t *testing.T) {
    livetemplate.AssertPureState[TodoState](t)
}
```

Add this to every state type's test file. It catches dependency leakage in CI before the code reaches production.

#### What Happens on Violation

| Violation | When Detected | Outcome |
|-----------|---------------|---------|
| Dependency type in state struct | `AsState[T]()` at handler registration | **Panic** with field name and type |
| Non-serializable field (func, chan) | First session clone at runtime | JSON marshal error |
| Dependency in test | `AssertPureState[T](t)` in test suite | Test failure with field name and type |

### Session Isolation

Session isolation ensures that user A's state is never visible to user B.

#### GroupID as Isolation Boundary

Every request — HTTP and WebSocket — goes through the `Authenticator` to compute a `groupID`:

```
Authenticator.Identify(r)           → userID
Authenticator.GetSessionGroup(r, userID) → groupID
```

The `groupID` is the authorization boundary for all state access. Users cannot specify a `groupID` directly in the URL or headers — the `Authenticator` computes it from the request's identity (cookies, auth headers).

The built-in `AnonymousAuthenticator` generates a random 256-bit `groupID` per browser (base64-encoded with an `anon-` prefix, stored in a `livetemplate-id` cookie). The `BasicAuthenticator` maps `groupID = userID` for authenticated users.

#### Per-Session State Cloning

Each session group gets an independent state clone via JSON serialization/deserialization. No shared pointers exist across sessions. Each WebSocket connection also gets its own template clone (`Template.Clone()`) for independent diff state, preventing one tab's updates from corrupting another tab's tree comparison.

#### SessionStore Keying

State persistence is keyed by `groupID`. No API exists to access another group's state:

- **MemorySessionStore**: Go map with the key `groupID`, and one record for each page
- **RedisSessionStore**: Redis hash at `livetemplate:session:{groupID}`, with fields for each page

State is deserialized fresh on each `Get()`, preventing reference sharing across requests.

#### Broadcast Scoping

`SelfTopic()` resolves to `lvt:session:<groupID>` — scoped to the sender's own `groupID`. A `ctx.Publish(ctx.SelfTopic(), ...)` therefore reaches only connections in that same group (and only those that subscribed). The [ConnectionRegistry](#connection-registry) filters recipients via `GetByTopicExcept(topic, sender)`; different groups receive different `SelfTopic()` strings and are never informed of each other's updates.

#### HTTP Request Isolation

In the HTTP path (non-WebSocket), each session group has a per-group `httpTemplateCacheEntry` with its own mutex. Each POST request clones state, processes the action, and persists the result back to the group's SessionStore entry. The mutex serializes concurrent requests for the same group, preventing data races.

#### Isolation Summary

| Component | Isolation Key | Cross-User Leakage |
|-----------|---------------|-------------------|
| SessionStore | `groupID` | Not possible (keyed by groupID) |
| ConnectionRegistry | `groupID` (dual-indexed) | Not possible (lookup filtered) |
| Template | Per-connection clone | Not possible (independent instances) |
| State | Per-group clone via JSON | Not possible (deep copy) |
| Copy of a page without a WebSocket | Handler, page, tab, `groupID` and user ID | Not possible (separate entries) |
| Broadcast | `groupID` in registry | Not possible (filtered by group) |

## Session Store Interface

A store has one record for each page of a session. The session is the `groupID`, and the page is a short name that core makes from the path and the handler. Each record has a version:

```go
type SessionStore interface {
    // Get returns the record of a page. Version 0 says that there is none.
    Get(ctx context.Context, session, page string) (data []byte, version int64, err error)

    // Set writes the record only if the store still has the version old.
    // With old 0, it writes only if there is no record.
    Set(ctx context.Context, session, page string, data []byte, old, new int64) (saved bool, err error)

    // Delete removes the records of all pages of a session.
    Delete(ctx context.Context, session string) error

    // List returns the sessions that have a record.
    List(ctx context.Context) ([]string, error)
}
```

A usual save is one call of `Set`. If a different tab or server changed the record in the meantime, `Set` returns `false` and changes nothing. Core then reads the record, puts the changed fields onto it, and saves again.

### A store of your own

The rules for your store:

- **One step.** The compare of the version and the write are one step of the database, such as one `UPDATE` with a `WHERE`. A lock in the app is not enough, because a second server does not see it.
- **Fresh data.** `Get` reads what the last `Set` wrote. In PostgreSQL, read from the primary server. In DynamoDB, use `ConsistentRead`.
- **The same bytes.** The data is JSON in UTF-8, and `Get` returns the bytes that `Set` got. In PostgreSQL, use `bytea` or `text`, and not `jsonb`.
- **A copy.** `Set` copies the data that it keeps, because core uses this memory again.
- **Any session name.** It has up to 200 bytes and any characters, also `/` and `..`. A browser can choose a part of it, so do not use it as the name of a file. A page name has up to 30 bytes.
- **24 hours.** Keep each record for 24 hours or more after its last `Set`. If somebody uses the page, core sets the record again, at most each 30 seconds. If `Get` hides an old record, a `Set` with the old version 0 must write over it.
- **An error is an error.** If the database gives no answer, `Get` returns an error. Without one, core takes the record for lost.

Test your store with the real database:

```go
func TestStore(t *testing.T) {
	if err := livetemplate.CheckSessionStore(t.Context(), newStore(t)); err != nil {
		t.Fatal(err)
	}
}
```

This check uses the store as core does, and says which rule it breaks. It cannot find a lock in the app, a `Get` that is late only now and then, and a `Get` that hides old records.

Core keeps other records in the store too. Their session begins with `lvt-`, such as the mark of a sign-out. If a `groupID` has more than 200 bytes, your store gets `lvt-long:` and a hash of it.

Remove old records, for example one time each hour, as `RemoveOld` does in the example. The browser chooses the path of a page. So it can make many records, and a public app must limit its requests.

**Example.** This store works with SQLite and PostgreSQL. `CheckSessionStore` passes for both (`e2e/store`):

```go
// SQLStore is a SessionStore in a table of SQLite or PostgreSQL.
type SQLStore struct{ DB *sql.DB }

// In SQLite, use BLOB in place of BYTEA.
const Schema = `CREATE TABLE IF NOT EXISTS lvt_sessions (
	session TEXT   NOT NULL,
	page    TEXT   NOT NULL,
	version BIGINT NOT NULL,
	data    BYTEA  NOT NULL,
	used    BIGINT NOT NULL,
	PRIMARY KEY (session, page)
)`

func (s SQLStore) Get(ctx context.Context, session, page string) (data []byte, version int64, err error) {
	err = s.DB.QueryRowContext(ctx,
		`SELECT data, version FROM lvt_sessions WHERE session = $1 AND page = $2`,
		session, page).Scan(&data, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	return data, version, err
}

func (s SQLStore) Set(ctx context.Context, session, page string, data []byte, old, new int64) (bool, error) {
	query := `UPDATE lvt_sessions SET data = $3, version = $4, used = $5
		WHERE session = $1 AND page = $2 AND version = $6`
	args := []any{session, page, data, new, time.Now().Unix(), old}
	if old == 0 {
		query = `INSERT INTO lvt_sessions (session, page, data, version, used)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`
		args = args[:5]
	}
	result, err := s.DB.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

func (s SQLStore) Delete(ctx context.Context, session string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM lvt_sessions WHERE session = $1`, session)
	return err
}

func (s SQLStore) List(ctx context.Context) (sessions []string, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT session FROM lvt_sessions`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var session string
		if err := rows.Scan(&session); err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

// RemoveOld removes the pages that nobody used for 24 hours, and all but the 50 newest pages
// of each session. Run it each hour.
func (s SQLStore) RemoveOld(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM lvt_sessions WHERE used < $1 OR (session, page) IN (
		SELECT session, page FROM (
			SELECT session, page, ROW_NUMBER() OVER (PARTITION BY session ORDER BY used DESC) AS n
			FROM lvt_sessions) AS pages
		WHERE n > 50)`, time.Now().Add(-24*time.Hour).Unix())
	return err
}
```

An old row still stops an `INSERT`. So if you add a time to the `WHERE` of `Get`, the `INSERT` must also write over an old row.

**The speed of your own store.** A usual save is one call, and a page load is one or two. If several tabs on one server change the same page in turns, each save is also one call. With many tabs on one page, only one save at a time uses the store. The saves that wait go together in the next one. If a call gives no answer for 5 seconds, core lets the next save start. A save that waits goes on if the browser leaves.

### MemorySessionStore

In-memory session store for single-instance deployments.

**Features:**
- Thread-safe for concurrent access
- Tracks last access time for each group
- Automatic cleanup of inactive groups (configurable TTL)

**Configuration:**

```go
store := livetemplate.NewMemorySessionStore(
    livetemplate.WithCleanupTTL(12*time.Hour),       // Default: 24 hours
    livetemplate.WithCleanupInterval(30*time.Minute), // Default: 1 hour
)
defer store.Close() // Stop cleanup goroutine on shutdown

tmpl := livetemplate.New("app",
    livetemplate.WithSessionStore(store),
)
```

| Option | Default | Description |
|--------|---------|-------------|
| `WithCleanupTTL(ttl)` | 24 hours | Time-to-live for inactive groups |
| `WithCleanupInterval(interval)` | 1 hour | How often cleanup runs |

### RedisSessionStore

Redis-backed session store for distributed/multi-instance deployments.

**Features:**
- Suitable for horizontal scaling
- A session in use stays, and one that nobody uses ends after the TTL
- Connection retry with exponential backoff
- A save of `lvt:"persist"` fields is one call, and two servers do not lose the changes of each other

**Redis Key Schema:** each session is a hash with the key `livetemplate:session:{groupID}`:

| Field | Value |
|-------|-------|
| `_meta` | The version of the schema, and the name, the version and the time of the page that was saved last |
| `state` | The JSON of the persist fields of this page |
| `v:"<page>"`, `d:"<page>"` | The version and the size of each other page, and its JSON |
| `older` | The size of all `d:` fields |

An older version of the library reads `_meta` and `state`. So after a step back, the page that was saved last still has its fields.

**Rights in Redis:** a save runs a Lua script. The user of the app needs these commands: `EVALSHA`, `EVAL`, `HGET`, `HMGET`, `HGETALL`, `HSTRLEN`, `HKEYS`, `HLEN`, `HSET`, `HSETNX`, `HDEL`, `HINCRBY`, `DEL`, `EXPIRE`, `MULTI`, `EXEC`, `WATCH`, `UNWATCH`, `SCAN` and `PING`. If Redis or a proxy refuses the script or one of its commands, core uses `WATCH` for a minute, and the log has a warning. This needs more calls. If Redis refuses `WATCH` too, a save reads and then writes, and two servers that save one session at the same moment can lose a change.

**Large pages:** if the persist fields of a page have more than 64 KB, the script does not move them, because Redis serves nobody else while a script runs. Such a page stays in `state`, also if a different page is saved.

**Configuration:**

```go
client := redis.NewClient(&redis.Options{
    Addr: "localhost:6379",
})

store := livetemplate.NewRedisSessionStore(client,
    livetemplate.WithSessionTTL(24*time.Hour),         // Default: 24 hours
    livetemplate.WithMaxRetries(5),                     // Default: 3
    livetemplate.WithRetryDelay(200*time.Millisecond), // Default: 100ms
)

tmpl := livetemplate.New("app",
    livetemplate.WithSessionStore(store),
)
```

| Option | Default | Description |
|--------|---------|-------------|
| `WithSessionTTL(ttl)` | 24 hours | TTL for sessions in Redis |
| `WithMaxRetries(n)` | 3 | Retry attempts for Redis operations |
| `WithRetryDelay(delay)` | 100ms | Base delay for exponential backoff |

**Health Checks:**

```go
// Check Redis connectivity
if err := store.Ping(); err != nil {
    log.Printf("Redis unhealthy: %v", err)
}

// With context timeout
ctx, cancel := context.WithTimeout(context.Background(), time.Second)
defer cancel()
if err := store.PingContext(ctx); err != nil {
    log.Printf("Redis unhealthy: %v", err)
}
```

## Connection Management

### Connection Type

Represents a single WebSocket connection with metadata:

```go
type Connection struct {
    Conn     *websocket.Conn // The WebSocket connection
    GroupID  string          // Session group ID (shared state boundary)
    UserID   string          // User identity ("" for anonymous)
    Template interface{}     // Per-connection template for tree diffing
    State    interface{}     // Reference to shared state from session group
    Uploads  interface{}     // Per-connection upload registry
}
```

**Key Methods:**
- `Send(messageType, data) error` - Thread-safe async send (non-blocking)
- `Close() error` - Thread-safe graceful shutdown

**Async Send Architecture:**

```
Send(msgType, data) [called from handler]
    |
[Non-blocking] Queue to sendChan (buffered channel)
    |
writePump goroutine (one per connection)
    |
Dequeue from sendChan
    |
conn.WriteMessage (protected by mutex)
    |
WebSocket
```

### ConnectionRegistry

Efficient lookup for broadcasting with dual indexing:

```go
type ConnectionRegistry struct {
    byGroup map[string][]*Connection  // groupID -> connections
    byUser  map[string][]*Connection  // userID -> connections
}
```

| Method | Description |
|--------|-------------|
| `Register(conn, bufferSize)` | Add connection and start writePump |
| `Unregister(conn)` | Remove connection, trigger graceful shutdown |
| `GetByGroup(groupID)` | All connections in a session group (multi-tab) |
| `GetByUser(userID)` | All connections for a user (multi-device) |
| `GetAll()` | All active connections |
| `Count()` | Total connection count |
| `GroupCount()` | Number of session groups |
| `UserCount()` | Number of unique users |

### ConnectionLimits

Resource protection with two-level limits:

```go
tmpl := livetemplate.New("app",
    livetemplate.WithMaxConnections(10000),      // Global limit
    livetemplate.WithMaxConnectionsPerGroup(10), // Per-group limit
)
```

| Option | Default | Description |
|--------|---------|-------------|
| `WithMaxConnections(max)` | 0 (unlimited) | Global connection limit |
| `WithMaxConnectionsPerGroup(max)` | 0 (unlimited) | Per-group limit (prevents single-user DOS) |

## WebSocket Configuration

### Buffer Size

Configure the message buffer per connection:

```go
tmpl := livetemplate.New("app",
    livetemplate.WithWebSocketBufferSize(100), // Default: 50
)
```

Or via environment variable:
```bash
export LVT_WS_BUFFER_SIZE=100
```

**Buffer Size Recommendations:**

| Traffic Level | Buffer Size | Notes |
|---------------|-------------|-------|
| Low/memory-constrained | 10-25 | Minimal memory footprint |
| Normal | 50 (default) | Good balance |
| High/burst-heavy | 100-200 | Handles traffic spikes |

> **Memory Warning:** Buffer size directly affects memory usage per connection. Each buffered message slot reserves memory even when empty. Plan for: `connections × buffer_size × avg_message_size`.

**Memory calculation:**
- Base overhead: ~980 bytes per connection
- Buffer overhead: buffer size × average message size
- Example: 50-buffer at 1KB average = ~50KB per connection
- **1,000 connections with default buffer ≈ 50MB**
- **10,000 connections with 200 buffer ≈ 2GB**

For memory-constrained environments, prefer smaller buffers (10-25) and rely on backpressure to handle slow clients.

### HTTP-Only Mode

Disable WebSocket for HTTP-only operation:

```go
tmpl := livetemplate.New("app",
    livetemplate.WithWebSocketDisabled(),
)
```

### Rate Limiting

Limit message rate per connection using a token bucket algorithm:

```go
tmpl := livetemplate.New("app",
    livetemplate.WithMessageRateLimit(10, 20), // 10 msg/sec, burst of 20
)
```

| Parameter | Description | Default |
|-----------|-------------|---------|
| `messagesPerSecond` (`float64`) | Sustained message rate | `10` |
| `burstCapacity` (`int`) | Maximum burst size above sustained rate | `20` |

Set `messagesPerSecond = 0` to disable rate limiting (not recommended for production).

Messages can wait on the network while an action runs. After a slow action, the
limit also permits the messages that the browser could send in this time at the
sustained rate. So a user who clicks at a permitted speed gets no refusal. After one
second without a message, only the burst is left.

The [ping of the client](navigate.md#related-the-__ping__-reserved-action-liveness-heartbeat)
and the messages of an accepted upload do not count.

### Message Size

A browser can send messages of up to 1 MiB. Without a limit, one visitor can fill the memory of the server. If a form of your app has more text than this, set a higher limit:

```go
tmpl := livetemplate.New("app",
    livetemplate.WithMaxMessageSize(4 << 20), // 4 MiB
)
```

The limit counts the bytes after decompression. When a message is larger, the server closes the WebSocket with the code 1009, and the action does not run. Over HTTP, a larger JSON body gets the status 413. If you use your own WebSocket library, its connections need a `SetReadLimit` method, see `WSConn`.

## Error Handling

### Connection Errors

```go
var (
    // Returned when Send() is called on a closed connection
    ErrConnectionClosed = errors.New("connection closed")

    // Returned when buffer is full (client not consuming fast enough)
    // Connection will be closed automatically
    ErrClientTooSlow = errors.New("client too slow")
)
```

**Handling slow clients:**
- When buffer is full, connection is closed (fail-fast)
- Prevents memory buildup from slow clients
- Monitor `wsBufferFull` and `wsSlowClientCloses` metrics

## Performance Characteristics

| Metric | Value |
|--------|-------|
| Concurrent sends/sec | 165M (lock-free) |
| Queued sends/sec | 54.7M (through buffer) |
| Memory per connection | ~980 bytes base |

**Memory calculation:**
- Base overhead: ~980 bytes per connection
- Buffer overhead: buffer size x avg message size
- Example: 50-buffer at 1KB = ~50KB per connection
- 1000 connections = ~50MB total

## Limitations

- **Dependency detection is heuristic**: Only catches 9 known dependency patterns (stdlib types like `*sql.DB` plus common third-party types like `*redis.Client`). `AssertPureState[T](t)` uses the same `validatePureState` heuristics as `AsState`—it helps you catch the *same* issues earlier in CI / tests without panicking, but it does not broaden detection. Truly unknown custom wrappers or third-party types will not be flagged unless you extend the framework's pattern list or add custom validation.
- **Warning — Session isolation depends on Authenticator**: A custom `Authenticator` that returns the same `groupID` for different users would break isolation. Use the built-in authenticators or ensure `GetSessionGroup` maps distinct users to distinct groups.
- **JSON serialization overhead**: State cloning involves a JSON round-trip per session. Keep state structs small for best performance.

See [Current Limitations](current-limitations.md) for the full limitations reference.

## See Also

- [Controller+State Pattern](controller-pattern.md) - Full pattern reference with lifecycle methods and examples
- [Server Actions Reference](server-actions.md) - TriggerAction API for server-initiated updates
- [Authentication Reference](authentication.md) - User identification and custom authenticators
- [Current Limitations](current-limitations.md) - All known limitations and workarounds
- [Scaling Guide](../guides/SCALING.md) - Horizontal scaling with Redis
