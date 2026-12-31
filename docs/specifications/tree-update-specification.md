# LiveTemplate Tree Update Specification

Version: 1.0.0
Last Updated: 2026-03-07
Status: Final

## 1. Introduction

This document provides the formal specification for LiveTemplate's tree-based update generation system. It defines the exact structure, rules, and behaviors that all LiveTemplate implementations must follow to ensure correct and efficient template updates.

## 2. Core Concepts

### 2.1 Tree Node Structure

A tree node represents the separation of static and dynamic content in templates.

**Go Representation (Server-side):**
```go
type TreeNode struct {
    Statics     []string                // Static HTML parts (key: "s")
    Dynamics    map[string]interface{}  // Dynamic content (keys: "0", "1", etc.)
    Range       *RangeData             // Range operation data (key: "d")
    Metadata    *TreeMetadata          // Additional metadata (key: "m")
}

type RangeData struct {
    Items   []interface{}  // Range items or operations
    Statics []string       // Shared static HTML for rendering items
}

type TreeMetadata struct {
    IDKey string  // Dynamic position used as unique item identifier
}
```

**TypeScript Representation (Client-side):**
```typescript
interface TreeNode {
  // Static content array (template structure), or an index into the
  // message's statics table (§2.5)
  "s"?: string[] | number;

  // Dynamic content slots (indexed by numeric strings)
  [key: `${number}`]: any;

  // Range data array (for iteration constructs)
  "d"?: any[];

  // Reserved. The server does not send it
  "f"?: string;

  // Metadata (for item key identification)
  "m"?: { idKey: string };

  // Row of a list only: the key, when no single slot holds it (§3.4)
  "_k"?: string;
}
```

**Wire Format (JSON):**
```json
{
  "s": ["<div>", "</div>"],
  "0": "Dynamic content",
  "1": { "s": ["<span>", "</span>"], "0": "Nested" },
  "d": [{ "0": "id-1", "1": "Item 1" }],
  "m": { "idKey": "0" }
}
```

The TreeNode serializes to a flat JSON object. Custom JSON marshaling ensures that `Dynamics` entries merge into the top-level object alongside reserved keys (`"s"`, `"d"`, `"f"`, `"m"`, `"_k"`).

#### Rules:
1. The `"s"` key MUST contain an array of strings representing static HTML/text segments, or, on the wire, an integer index into the message's statics table (§2.5)
2. Numeric string keys (`"0"`, `"1"`, etc.) MUST be used for dynamic content slots
3. The `"d"` key MUST be used exclusively for range construct data
4. The `"f"` key is reserved. The server does not send it
5. The `"m"` key contains metadata such as the `idKey` for item identification
6. Numeric keys MUST be ordered sequentially starting from `"0"`
7. Empty dynamics MAY be represented as empty strings `""`

### 2.2 Statics of a Nested Node

The server compares the node's own statics directly to decide if the client needs them again:
```go
func ownHTMLChanged(oldNode, newNode *TreeNode) bool {
    return (oldNode.Range == nil) != (newNode.Range == nil) ||
        len(oldNode.Dynamics) != len(newNode.Dynamics) ||
        !slices.Equal(oldNode.Statics, newNode.Statics)
}
```

### 2.3 Update Sequence Rules

#### First Render (Initial Load)
**MUST** include:
- Complete static structure (`"s"` array)
- All dynamic values (numeric keys)
- Full tree structure for nested constructs
- Range statics (shared item template)
- Metadata (if range has identifiable items)

Example:
```json
{
  "s": ["<div>Hello ", "</div>"],
  "0": "World"
}
```

#### Subsequent Renders (Updates)
**MUST** include:
- ONLY changed dynamic values
- NO static arrays, unless the client does not have them (see New Structure Detection)
- Empty object `{}` when no changes detected

Example (only field "0" changed):
```json
{
  "0": "Universe"
}
```

#### New Structure Detection
Include statics when:
1. A nested node's own statics changed (for example, an `{{if}}` takes its other branch)
2. Transition from non-TreeNode to TreeNode (e.g., empty string to nested structure)
3. A list gets its first rows, or the full list is sent (§4.3)

### 2.4 Wire Format Optimization

The server keeps a copy of the last tree, and compares the new tree with it (§4.2):
- First render: send the full tree with its statics
- Updates: send only the changed slots. A nested node goes without its statics if its own statics did not change, and the node around it does not go in full

Result: updates are typically ~10% the size of full renders since statics are the largest part.

### 2.5 Statics Table

A message sends each statics array that occurs **at least twice** in it once, in a top-level `"S"` array, and replaces every occurrence's `"s"` with that array's integer index. A range whose items are wrapped in a conditional repeats the same row statics in every item; the table sends them once.

```json
{
  "S": [["<div class=\"row\">", "</div>"]],
  "s": ["<main>", "</main>"],
  "0": { "d": [{ "0": { "0": "a", "s": 0 } }, { "0": { "0": "b", "s": 0 } }], "s": ["", ""] }
}
```

Rules:
1. The table belongs to one message. A receiver MUST NOT keep it across messages, and an index refers only to the `"S"` of the message it arrives in.
2. A receiver MUST resolve every index (at any depth, including inside range items and op payloads) before merging the message into its state, so its state only ever holds arrays.
3. A message with no repeated statics has no `"S"`; one with `"S"` and an index outside it is malformed.
4. Only `"s"` keys are interned. The positional statics of a `["i"]`/`["a"]`/`["p"]` op stay arrays.
5. The server interns when sending, after the diff, so §2.3's rules about when statics are sent are unchanged. `Page.Update` and the live handler write the same message.
6. A receiver that doesn't implement the table renders a broken page, so a server that sends `"S"` requires a client that reads it (`@livetemplate/client` v0.26.0 or later).

### 2.6 Page Title

The update message has the tree under `"tree"`, the action's result under `"meta"` (see 2.7), and, when the page title changed, its new text under `"title"`:

```json
{ "tree": { "0": "0 unread" }, "meta": { "success": true, "errors": {} }, "title": "Inbox" }
```

Rules:
1. Only a full page whose `<title>` in `<head>` holds template actions has a live title. The server renders the whole page for each update, so it reads the title from that render; a static title is never sent.
2. Each session's template records the last title it rendered. A page load records the title in the HTML, so HTTP actions after it send `"title"` only when the text changes. A new WebSocket connection has its own template, so its first message carries the title, which also corrects a tab whose title went stale while it was offline. An empty title is sent as `""`.
3. The title is recorded when it is rendered. A response that never reaches the client loses its title the way it loses its tree changes: the next change sends it again, and the next connection sends it in full.
4. The value is the text the browser shows: entities are decoded and runs of whitespace become one space. A receiver assigns it to `document.title`, which never parses it as HTML.
5. A receiver that ignores `"title"` still renders the page correctly; only the tab's title stays as it was.

#### Attributes of `<html>` and `<body>`

These tags are outside the live part of the page, as the title is. When one of them holds a template action, a change goes under `"tags"`:

```json
{ "tree": { "0": "Hallo" }, "tags": { "html": { "lang": "de", "dir": null } } }
```

Rules:
1. `null` removes the attribute. The value of any other attribute is its text, with entities decoded.
2. A message with a full tree has all attributes of each such tag, also those without an action. An attribute that is not there is then not on the page of the server. A tag without attributes is `{}`.
3. A tag that no template action writes, and that is in no action, never goes in a message.
4. A receiver MUST compare the attributes with those that the server gave before, and change only the difference. For `class`, it compares the single classes. So it keeps what a script on the page added.
5. The wrapper of the first page has the attributes of these tags as JSON in `data-lvt-tags`, in the form of rule 2. A script in the `<head>` can change the tags before the receiver starts, so the receiver MUST take the first attributes of the server from there.
6. An attribute name can be one that only an HTML parser accepts, such as `@click`.

### 2.7 Replies and Pushes

`"meta"` says that the message is the reply to something that this browser sent. An action can cause more updates after its reply. These later results have no `"meta"`.

The client gives each action over the WebSocket a number, `"n"`:

```json
{ "action": "save", "data": { "title": "Milk" }, "n": 7 }
```

The server repeats the number as `"answers"` in the reply, and in each later result. A later result is the result of `Async`, an event of a `Stream` that the action started, or an update that the action itself triggers in its own tab with `Session.TriggerAction` while it runs. So the client knows which action an update belongs to, also when it sent several:

```json
{ "tree": { "0": "Milk" }, "meta": { "success": true, "errors": {}, "action": "save" }, "answers": 7 }
{ "tree": { "1": "Saved in the archive" }, "answers": 7 }
```

The first tree and the full page have no number. Every other update is a push, and has none too. Most pushes come from another tab or another user. These come from an action of this tab, and are pushes too:

- An event of a `Stream` that `Mount` or a link started.
- An update from an action that a triggered action triggers.
- An update from a goroutine that keeps the session of an action, and calls `TriggerAction` after the action returned.

An app can tell the client that a field must show the value of the server again, also if this value did not change. The update then has the names in `"reset"`, after `"answers"` and before `"number"`:

```json
{ "tree": {}, "meta": { "success": true, "errors": {}, "action": "clear" }, "answers": 7, "reset": ["note"] }
```

The client can ask which fields the app reads. The message then has `"reads"`. The reply has the names of the fields whose value the app read, in `"read"`, after `"reset"` and before `"number"`:

```json
{ "action": "change", "data": { "title": "Milk " }, "n": 8, "reads": true }
{ "tree": {}, "meta": { "success": true, "errors": {}, "action": "change" }, "answers": 8, "read": ["title"] }
```

So the client can tell an app that corrected the text to the value from before from an app that does not use the field. An empty list says that the app read no field.

| Message | `"tree"` | `"meta"` | `"answers"` | `"reset"` |
|---|---|---|---|---|
| First tree | full | `"success": true`, `"errors": {}`, capabilities | none | never |
| Reply to an action or to the end of an upload | the changes | `"success"`, `"errors"` by field, `"action"` | the number | the names, if any |
| Reply to a link (`__navigate__`) | the changes | as for an action | the number | never |
| Refusal | `{}` | `"success": false`, and `"errors"` with `"_general"` and the `"action"`, or with `"_rate_limit"` and no `"action"` but for `__full__` | the number | never |
| Later result | the changes | none | the number | the names, if any |
| Push | the changes | none | none | the names, if any |
| Full page (`__full__`) | full | `"action": "__full__"` | none | never |

Rules:
1. `"errors"` is always an object, and never `null`.
2. A server MUST answer each action. When the template returns an error, the server sends a refusal with a fixed text and writes the error to its log. The page stays as it was, and the next action works again.
3. A receiver MUST NOT open a form that waits for its reply because of a message without `"meta"`.
4. The reply to `upload_complete` has the action `upload_<field>_complete`. It has `"success": false` when a file did not arrive complete, when the user removed it, or when the action returned an error.
5. A client counts from 1, and MUST NOT use a number again. Without `"n"`, the updates have no `"answers"`.
6. `__ping__`, `__full__`, `upload_start`, `upload_chunk` and `cancel_upload` have no number. An HTTP request has none too, because its response is its answer.
7. The server handles the messages of one WebSocket in their sequence, and gives no reply to a message that it cannot read. So when a reply arrives, each earlier action without a reply gets none.
8. A name in `"reset"` is the `name` of a field, or the `id` of an element. A receiver MUST reset each field with the name. A `<details>`, a dialog or a popover gets the open state of the template.
9. A receiver MUST use `"reset"` after it applied `"tree"`, also when the tree is empty. It ignores an empty name. A name can be in the list two times.
10. In an update with `"answers"`, a change that the user made after this action stays. In an update without it, the receiver removes the change. A response to an HTTP request counts as an update with `"answers"`.
11. A server MUST NOT send an empty `"reset"`. A reply with errors can have names. The response to an HTTP action can have a full tree and names, and it is not a first tree.
12. `"uploads": true` comes after `"reset"` and `"push"`. It says that only the state of the uploads changed, for example the reason why the server refused a file. The page is for the same records as before. A receiver MUST keep the files that the user chose, also in an input that the update changes or makes new. A server MUST NOT send it with new data of the app.
13. A response to an HTTP action has `"order"`, before `"number"`. The server makes the responses to one browser one after the other, and each has a higher number than the one before. The responses to a form and to its file can arrive in the wrong sequence. If the page already shows the one with the higher number, the receiver MUST NOT apply the other tree to this page. It applies both responses again to the page before them, in the order of the numbers. If it cannot, it asks for the full page. The number does not say how old the data are: a slow action can have the higher number and older data than a quick one. So after the response to a later action, the receiver asks for the full page. A clock gives the numbers, so a receiver MUST NOT compare them if the requests did not overlap.

#### Events for scripts

An update can have events for elements of the page, in the order in which the method asked for them:

```json
{ "tree": { "0": "12" }, "meta": { "success": true, "errors": {}, "action": "refresh" }, "answers": 7, "push": [{ "to": "sales", "event": "points", "data": { "n": 2 } }] }
```

1. `"to"` is the `id` of an element, and `"event"` is the name of the event. `"data"` is any JSON value. It is absent if the method gave no data.
2. A receiver MUST fire the events after it applied `"tree"` and `"reset"`, and MUST fire each one only one time. If it cannot apply the tree, it fires them after the full page.
3. A server MUST NOT send an event again, also not with the full page. If the browser sends the same HTTP request a second time, the server repeats the answer with its events.
4. An update can have events and no other change.

#### Messages without a tree

If the template has an error in an update that is no reply, the server sends:

```json
{ "type": "error", "code": "render", "message": "An error occurred rendering the page. Please try again.", "answers": 7 }
```

1. `"answers"` is the number of the action that caused the update. A push has none.
2. A receiver MUST NOT change the page. The client fires `lvt:error` on the element with `data-lvt-id`.
3. If no action caused the error, a server MUST send the message only one time, until an update of this page works again.
4. After such an error in the result of `Async`, an update with the last correct data follows, so that `.lvt.Pending` ends. If the template has an error with these data too, only the message comes.

If the method redirects, the server sends the address of the new page. `"location"` is always the first field:

```json
{ "location": "/products", "done": true, "answers": 7, "flash": "success=Deleted&success=5", "replace": true }
```

| Field | When it is there | Meaning |
|---|---|---|
| `"location"` | always | The address. A receiver resolves it against the address of the page. It MUST open the result as it is, because a path can start with `//` |
| `"done"` | always | The method worked. `false` does not say that the server stored nothing |
| `"answers"` | on a WebSocket, for an action, a link, the end of an upload or a later result | The number of the action. A push, a remount and a tab sync have none |
| `"flash"` | on a WebSocket, if the next page must show a flash | The value of the cookie `lvt-flash`. The receiver writes it when it opens the address, with `path=/`, `max-age=10` and `samesite=lax` |
| `"replace"` | if `Mount` or `OnConnect` redirects | Back MUST NOT open this page again |
| `"external"` | if the address is of a different site | Without it, a receiver MUST NOT open an address of a different site |

A redirect has no `"place"`, and the receiver does not count it. If it is the first message of a connection, no tree follows. The server then closes with code 1000, and the receiver MUST NOT connect again.

If the page has a WebSocket and the method redirects to the path of this page, no page loads. The reply is an update with the full tree and the new address:

```json
{ "tree": { "s": ["<p>", "</p>"], "0": "Hello" }, "meta": { "success": true, "errors": {} }, "wire": 5, "answers": 7, "address": "?sort=name#note-7" }
```

The receiver resolves `"address"` against the address of the page. It writes the result into the address line as a new entry of the history, and scrolls to the part after `#`. A push can also have `"address"`. An answer over HTTP has it also in the header `X-Lvt-Address`, and leaves it out if the address does not change.

Over HTTP, the client gets the same body with status 200. The headers `X-Lvt-Location` and `X-Lvt-Done` have the address and `"done"`. The answer sets the cookie itself.

If the server refuses the start of an upload, the answer has one entry for all files of the choice:

```json
{ "upload_name": "avatar", "entries": [{ "entry_id": "...", "client_name": "a.png", "valid": false, "error": "no right", "auto_upload": false, "mode": "" }] }
```

5. The entry has an id of its own, and the name of the first file. A receiver MUST end the wait for all files of this choice.
6. If the server refuses only some files, each file has its own entry.
7. Over HTTP, the status is 200.

12. Only the reply to a message with `"reads"` has `"read"`, also over HTTP. It can be an empty list. A check of the form, such as `ctx.ValidateForm`, does not count as reading, and `ctx.Has` does not either. A receiver that does not know `"read"` ignores it.

### 2.8 Number of the Message Format

Each message with a full tree has `"wire"`, the number of the message format:

```json
{ "tree": { "s": ["<p>", "</p>"], "0": "Hello" }, "meta": { "success": true, "errors": {} }, "wire": 5 }
```

Rules:
1. The client sends its own number with each `__ping__`: `{"action":"__ping__","data":{"wire":5}}`.
2. When the numbers differ, or a side sends none, the other side writes one warning: the server for each connection, the client for each page. The connection stays open.
3. The number goes up only when an older client or an older server cannot read a changed message. A release does not change it. An older client ignores a field that it does not know, such as `"reset"`, so such a field does not change the number.

### 2.9 A Change That Does Not Fit

A receiver MUST refuse a message that does not fit its copy of the page, and change nothing. These messages do not fit:
1. List operations for a slot that holds no list, or in a part that comes in full.
2. An operation with a key that names no row, or with another code than the six in this document.
3. A new order that does not name each row one time.
4. A change of a slot that the receiver does not have.

`testdata/misfits.json` has these messages with the text of each error. The tests of core and of the client read it.

The client then asks for the full page over the WebSocket:

```json
{ "action": "__full__" }
```

Rules:
1. The server answers with the full tree, and `"meta"` has the action `__full__`. No action runs, so the state and the errors of the fields stay.
2. The client MUST NOT apply another tree before the full one.
3. A refusal with `"_rate_limit"` and this action means that the client asks again later. Any other answer without the full tree means that the server does not know the action, or that the template has an error. The client then asks only after the next act of the user.
4. Over HTTP the server answers `__full__` with status 400. The client gets the page as JSON (`GET` with `Accept: application/json`).

## 3. Template Construct Specifications

### 3.1 Field Access

#### Simple Field: `{{.FieldName}}`
```go
Template: <div>{{.Name}}</div>
Data: {Name: "Alice"}
```

Tree (first render):
```json
{
  "s": ["<div>", "</div>"],
  "0": "Alice"
}
```

Update (name changed):
```json
{
  "0": "Bob"
}
```

#### Nested Field: `{{.User.Name}}`
```go
Template: <div>{{.User.Name}}</div>
Data: {User: {Name: "Alice"}}
```

Tree structure identical to simple field (single dynamic slot).

### 3.2 Conditional Constructs

#### Simple If: `{{if .Show}}...{{end}}`
```go
Template: {{if .Show}}Visible{{end}}
```

Tree (when true):
```json
{
  "s": ["", ""],
  "0": "Visible"
}
```

Tree (when false):
```json
{
  "s": ["", ""],
  "0": ""
}
```

#### If-Else: `{{if .Active}}...{{else}}...{{end}}`
```go
Template: {{if .Active}}ON{{else}}OFF{{end}}
```

Tree (wrapped in dynamic slot):
```json
{
  "s": ["", ""],
  "0": "ON"
}
```

When the condition changes, the implementation sends the branch content. For static-only branches (no dynamics within the branch), the value is wrapped as a TreeNode with statics:
```json
{
  "0": { "s": ["OFF"] }
}
```

This ensures the client receives the new static content for the branch.

#### Else-If Chains
```go
Template: {{if .A}}a{{else if .B}}b{{else}}c{{end}}
```

Evaluated to single result, wrapped as single dynamic.

### 3.3 Range Constructs

#### Basic Range: `{{range .Items}}...{{end}}`
```go
Template: {{range .Items}}<li>{{.}}</li>{{end}}
Data: {Items: ["A", "B", "C"]}
```

Tree (first render):
```json
{
  "s": ["", ""],
  "0": {
    "s": ["<li>", "</li>"],
    "d": [
      {"0": "A"},
      {"0": "B"},
      {"0": "C"}
    ]
  }
}
```

**Important**: During JSON marshaling, `RangeData.Statics` (the item template) **overwrites** any node-level `Statics` in the `"s"` key. This means for range nodes on the wire, `"s"` always contains the **item template statics**, not the outer wrapper statics. The server-side TreeNode may have both `Statics` (outer wrapper) and `Range.Statics` (item template), but only the latter appears in the JSON output.

#### Range with Keyed Items
```go
Template: {{range .Items}}<div data-key="{{.ID}}">{{.ID}}: {{.Text}}</div>{{end}}
Data: {Items: [{ID: "1", Text: "Hello"}, {ID: "2", Text: "World"}]}
```

Tree (first render):
```json
{
  "s": ["", ""],
  "0": {
    "s": ["<div data-key=\"", "\">", ": ", "</div>"],
    "d": [
      {"0": "1", "1": "1", "2": "Hello"},
      {"0": "2", "1": "2", "2": "World"}
    ],
    "m": {"idKey": "0"}
  }
}
```

The metadata `"m"` field tells the client which dynamic position contains the item's unique identifier (used for matching items across renders).

#### Empty Range
```go
Data: {Items: []}
```

Tree:
```json
{
  "s": ["", ""],
  "0": {
    "s": [""],
    "d": []
  }
}
```

#### Range with Else
```go
Template: {{range .Items}}{{.}}{{else}}No items{{end}}
```

When empty, the else branch becomes simple dynamic content.

### 3.4 Range Operations

Range operations are generated by comparing old and new range data. The system generates the minimal set of operations to transform the old list into the new one.

#### Key Detection

The key attribute of an item is `data-key`, or else `id`. It is on the first tag of the item, and its value is in double quotes and has an action in it. No other attribute is a key.

The position in the statics array where the attribute is found determines which dynamic slot contains the item key. For example, if `data-key="` appears in `statics[0]`, then `dynamics["0"]` is the key.

**Key on the row**: Each row carries its key in the field `"_k"`, and `"m"` is `{"idKey": "_k"}`, in two cases. The key is not the whole value of one slot, for example `data-key="row-{{.ID}}"`. Or the keyed element is inside an `{{if}}`, `{{with}}` or `{{template}}` of the row. In such a list, a row without `"_k"` has the empty key.

**Form of a key**: A key that comes from an attribute, in an operation and in `"_k"`, MUST be the text of the attribute as the HTML source has it: the key `a&b` is sent as `a&amp;b`. The sender MUST NOT decode it. A receiver compares it as text with the keys of its tree. To find the row on the page, a receiver MUST decode it as an HTML attribute value, with the rules of the browser.

**Content-based hashing fallback**: If the rows have no key attribute, a content-based hash (FNV-1a, 12 hex characters) is generated from the item's dynamic values. It is in `"_k"` too, and it is on no element of the page. This provides stable keys for items without explicit key attributes, but note that any content change will produce a new hash, resulting in remove+insert operations rather than updates. For best performance, use explicit key attributes (e.g., `data-key`).

#### Append Operation
Format: `["a", items]` or `["a", items, statics, metadata]`

Appends items to the end of the list. O(1) on the client. The extended format with `statics` and `metadata` is used for empty-to-items transitions where the client needs to initialize range state.

Example (empty to items):
```json
["a", [{"0": "1", "1": "First"}], ["<li data-key=\"", "\">", "</li>"], {"idKey": "0"}]
```

Example (append to existing):
```json
["a", [{"0": "3", "1": "Third"}]]
```

#### Prepend Operation
Format: `["p", items]`

Prepends items to the start of the list. O(1) on the client.

Example:
```json
["p", [{"0": "0", "1": "Zeroth"}]]
```

#### Insert Operation
Format: `["i", afterId, data]`

Inserts a single item after the specified item.

- `afterId`: Item ID to insert after

Example:
```json
["i", "item-1", {"0": "item-1.5", "1": "Between"}]
```

#### Remove Operation
Format: `["r", itemId]`

Example:
```json
["r", "item-2"]
```

#### Update Operation
Format: `["u", itemId, changes]`

The `changes` object MUST include every dynamic position that changed, and MAY
include positions that did not change. The server of this library does not send
them. A position that is empty now has the empty string `""`. If the key is the whole value of one slot of the item itself, it is in
`itemId` and not in `changes`. If the element with the key is inside an `{{if}}`, a
`{{with}}` or a `{{template}}` of the item, `changes` can have the key too.

**Consumer contract:** the receiver MUST put each value of `changes` into the
item, and MUST keep each position that is not in `changes`.

Example (key at position 0, positions 1 and 2 changed):
```json
["u", "item-1", {"1": "Author A", "2": "Updated Text"}]
```

Example (with cleared field encoded as `""`):
```json
["u", "item-1", {"1": "", "2": "Updated Text"}]
```

**Statics in `changes`:** a position holding a nested tree carries that tree's
statics (`"s"`) when the tree's shape is new to the client, for example when an
`{{if}}` inside the item became true. The item itself never carries `"s"` in
`changes`: its template is the range's, which a `["u"]` cannot change.

Example (the item's `{{if .Mark}} x="1"{{end}}` attribute became true):
```json
["u", "row00", {"1": {"s": [" x=\"1\""]}}]
```

#### Reorder Operation
Format: `["o", [itemIds]]`

Specifies the new order of all items by their IDs.

Example:
```json
["o", ["item-3", "item-1", "item-2"]]
```

#### Operation Selection Logic

The system selects operations based on the detected pattern:

1. **Pure reorder** (same items, different order): Single `["o", ...]` operation
2. **All new items at start**: Single `["p", ...]` prepend operation
3. **All new items at end**: Single `["a", ...]` append operation
4. **Empty to items**: Append with statics and metadata `["a", items, statics, metadata]`
5. **Items at specific positions**: Individual `["i", ...]` insert operations
6. **Content + order change**: Update operations followed by `["o", ...]`
7. **New items in more than three separate places**: The full list is sent. New items that stand together are one place

#### Statics in Operations

Only the append that gives an empty list its first items carries the row statics, because the client has not seen an item yet. In every other case the client has the row statics, and no operation carries them.

### 3.5 Variable Context

#### Variable Declaration: `{{$var := .Value}}`
Variables are resolved at compile time and don't create separate dynamics.

#### Root Context: `{{$.Field}}`
Within ranges, `$` accesses root context.

```go
Template: {{range .Items}}{{$.Title}}: {{.}}{{end}}
```

Each item gets title from root context.

## 4. Update Generation Algorithm

### 4.1 Static HTML

The server compares the static HTML of two nodes directly (§2.2). It keeps no hash of a page.

### 4.2 Tree Comparison

The function `Compare()` compares the new tree with the server copy of the last tree, slot by slot. Both trees come from one template, so they have the same slots. For each slot, the first case that fits decides:

```
1. The two values are equal: send nothing
2. One of the two values is text: send the new value, a node with its statics
3. Both values are lists: send the operations of §4.3, or the full list
4. The node's own statics or number of slots changed, or only one of the
   two nodes is a list: send the new node with its statics
5. Otherwise: compare the slots of the two nodes, and send only the changes
```

### 4.3 Range Differential Algorithm

The function `compareList()` compares a list with the old value in the same slot. The server copy has the old items in one of two forms: the full items, or the key of each item and hashes of its texts. The algorithm is the same for both forms:

```
1. Send the full list if one of these is true:
   - The two lists have different row statics, or their keys are in different
     slots. An empty list has no row statics, so it fits each list
   - Two items in one list have the same key
   - New items are in more than three separate places
   - The keys are hashes of the items, and an old and a new item with the same
     key have different content

2. Generate operations in order:
   a. Removals: ["r", itemId] for items in old but not new
   b. Updates: ["u", itemId, changes] for items with changed fields
   c. Insertions: append, prepend, or individual inserts
   d. Order: ["o", newKeys] if the items in both lists changed places
```

`changes` has only the values that changed, in both forms. If a list inside the item must go in full, `changes` has this list with its `d`, `s` and `m`. A value that is now empty is `""`.

## 5. Validation Rules

### 5.1 First Render Validation
- MUST contain `"s"` key with static array
- MUST contain all dynamic slots referenced in template
- Statics array length MUST equal dynamic count + 1
- Range nodes MUST include item statics in `"s"`
- Range nodes with identifiable items MUST include `"m"` metadata

### 5.2 Update Validation
- MUST NOT contain `"s"` for a nested node whose own statics did not change, except inside a full list, a new item, or a node that goes with its own statics
- MUST contain ONLY changed dynamics
- Range operations MUST be granular (not full list replacement) when possible
- MUST include the statics of a nested node when its own statics changed

### 5.3 Structural Invariants
- Numeric keys MUST be sequential from "0"
- No gaps in numeric key sequence
- `"d"` key exclusive to range constructs
- Each range item MUST have a unique identifier (detected from key attributes in statics, or generated via content-based hashing as fallback)

## 6. Performance Requirements

### 6.1 Update Size
- Updates SHOULD be < 10% size of full render
- Range operations SHOULD affect only changed items
- Empty updates MUST return `{}`

### 6.2 Processing Time
- Tree generation: O(n) where n = template size
- Diff computation: O(m) where m = changed nodes

## 7. Error Handling

### 7.1 Malformed Templates
- Invalid syntax: the app does not start
- An error while the template runs: a refusal, or a message with the code `render` (§2.7). The next update has all changes

### 7.2 Update Failures
- Network errors: Client retains last valid state
- Invalid updates: Client rejects, requests full render

### 7.3 Range Operation Fallback
- If operations cannot carry the change of a list (§4.3), the server sends the full list and none of the operations
- This avoids partial operations (e.g., removals without matching insertions)

## 8. Examples

### 8.1 Complete User Journey

#### Step 1: Initial Visit (First Render)
```json
{
  "s": ["<div>", "<ul>", "</ul>", "</div>"],
  "0": "Todo App",
  "1": {
    "s": [""],
    "d": []
  }
}
```

#### Step 2: Add First Item (Empty → Items Transition)
Uses append with statics and metadata since client needs to initialize range state.
Range operations are set directly at the dynamic position (not wrapped in a `{"d": [...]}` object):
```json
{
  "1": [
    ["a", [{"0": "item-1", "1": "First task"}], ["<li data-key=\"", "\">", "</li>"], {"idKey": "0"}]
  ]
}
```

#### Step 3: Add Second Item (Append)
```json
{
  "1": [
    ["a", [{"0": "item-2", "1": "Second task"}]]
  ]
}
```

#### Step 4: Update First Item
```json
{
  "1": [
    ["u", "item-1", {"1": "Updated first task"}]
  ]
}
```

#### Step 5: Remove Second Item
```json
{
  "1": [
    ["r", "item-2"]
  ]
}
```

## 9. Compliance Testing

### 9.1 Required Tests
1. First render includes statics and metadata
2. Updates exclude unchanged content
3. Range operations are granular
4. Empty-to-content transition uses append with statics
5. Content-to-empty transition clears range
6. A change of a node's own statics sends the statics again
7. Conditional branch changes send new branch content

### 9.2 Fuzz Testing Requirements
- Minimum 1M iterations without violations
- Random user journey sequences
- All construct types covered
- Edge cases (empty, null, large lists)

## 10. Version History

| Version | Date | Changes |
|---------|------|---------|
| 1.0.0 | 2026-03-07 | Initial release (Final). TreeNode as typed struct. Structure fingerprinting. Append/prepend/insert operations. Metadata field. Wire format optimization. |

## Appendix A: JSON Schema

```json
{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "properties": {
    "s": {
      "oneOf": [
        { "type": "array", "items": { "type": "string" } },
        { "type": "integer", "minimum": 0, "description": "Index into the message's statics table (top level only: \"S\")" }
      ]
    },
    "S": {
      "type": "array",
      "items": { "type": "array", "items": { "type": "string" } },
      "description": "Statics table, top-level node only (§2.5)"
    },
    "d": {
      "type": "array"
    },
    "f": {
      "type": "string",
      "description": "Reserved. The server does not send it"
    },
    "m": {
      "type": "object",
      "properties": {
        "idKey": { "type": "string" }
      },
      "description": "Metadata for item key identification"
    },
    "_k": {
      "type": "string",
      "description": "Key of a list row (§3.4)"
    }
  },
  "patternProperties": {
    "^[0-9]+$": {}
  },
  "additionalProperties": false
}
```

## Appendix B: Range Operation Schema

```json
{
  "oneOf": [
    {
      "description": "Append operation (items at end or empty→items transition)",
      "type": "array",
      "items": [
        { "const": "a" },
        { "type": "array", "description": "Items to append" },
        { "description": "Statics (item template), only for empty→items" },
        { "type": "object", "description": "Metadata, only for empty→items" }
      ],
      "minItems": 2,
      "maxItems": 4
    },
    {
      "description": "Prepend operation (items at start)",
      "type": "array",
      "items": [
        { "const": "p" },
        { "type": "array", "description": "Items to prepend" }
      ],
      "minItems": 2,
      "maxItems": 2
    },
    {
      "description": "Insert operation (item at specific position)",
      "type": "array",
      "items": [
        { "const": "i" },
        { "type": "string", "description": "ID of item to insert after" },
        { "type": "object", "description": "Item data" }
      ],
      "minItems": 3,
      "maxItems": 3
    },
    {
      "description": "Remove operation",
      "type": "array",
      "items": [
        { "const": "r" },
        { "type": "string" }
      ],
      "minItems": 2,
      "maxItems": 2
    },
    {
      "description": "Update operation",
      "type": "array",
      "items": [
        { "const": "u" },
        { "type": "string" },
        { "type": "object" }
      ],
      "minItems": 3,
      "maxItems": 3
    },
    {
      "description": "Reorder operation",
      "type": "array",
      "items": [
        { "const": "o" },
        { "type": "array", "items": { "type": "string" } }
      ],
      "minItems": 2,
      "maxItems": 2
    }
  ]
}
```
