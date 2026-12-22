# How an update flows: the details

When an app's state changes, LiveTemplate sends the browser only what changed, and the browser changes only those parts of the page. This page follows one change through the eleven stages that do that work: seven on the server and four in the browser. Two more sections, [Events](#a-events) and [Connection](#b-connection), follow the user's action from the page back to the server.

Each stage section says what the stage should do and names the code that does it today. Where the code differs from the description, the section ends with **Not true today**. [What to change](#what-to-change) puts those differences in the order to fix them.

The code names were checked against core v0.39.10 and client v0.39.8.

## One change, start to finish

This template shows a list of todos:

```html
<h1>{{.Title}}</h1>
<p>{{len .Todos}} to do</p>
<ul>
  {{range .Todos}}
  <li data-key="{{.ID}}">{{.Text}}{{if .Done}} (done){{end}}</li>
  {{else}}
  <li class="empty">Nothing to do</li>
  {{end}}
</ul>
```

The browser first asks for the page over HTTP and gets plain HTML. It then opens a WebSocket, and the server sends the first message over it. That message carries the whole page as a tree. This one was sent for two todos. The template was written on one line to get this output, so the static HTML holds no line breaks. The fields of each JSON object are reordered here so that `s` comes first:

```json
{
  "s": ["<h1>", "</h1><p>", " to do</p><ul>", "</ul>"],
  "0": "Today",
  "1": "2",
  "2": {
    "s": ["<li data-key=\"", "\">", "", "</li>"],
    "d": [
      {"0": "1", "1": "Write docs", "2": ""},
      {"0": "2", "1": "Review PR", "2": ""}
    ],
    "m": {"idKey": "0"}
  }
}
```

`s` holds the HTML that never changes, cut at each place where a value goes. Each such place is a slot. The numbered fields are the slot values, in order. Slot `2` holds the list: `s` is the HTML of one row, `d` holds the values of each row, and `m.idKey` says which value names each row, so that a later message can point at one row. Here it is slot `0`, the `data-key`.

An update starts when an action changes the app's state: the user submits a form or clicks a button, or the server pushes a change. Each update sends one message, which carries only what changed. These four were sent for four changes, one after the other:

| Change | Message |
|---|---|
| Add a todo | `{"1": "3", "2": [["a", [{"0": "3", "1": "Ship it", "2": ""}]]]}` |
| Mark todo 2 done | `{"2": [["u", "2", {"1": "Review PR", "2": {"s": [" (done)"]}}]]}` |
| Remove all | `{"1": "0", "2": {"s": ["<li class=\"empty\">Nothing to do</li>"]}}` |
| Add one back | `{"1": "1", "2": {"s": ["<li data-key=\"", "\">", "", "</li>"], "d": [{"0": "4", "1": "Rest", "2": ""}], "m": {"idKey": "0"}}}` |

The first two change the list with list ops: `a` appends a row and `u` updates the row with key `2`. The `u` message also sends "Review PR" again, although it did not change. [Diff](#4-diff) lists that under **Not true today**. The last two replace the whole of slot `2`. When the list became empty, the `{{else}}` text took its place. When a todo came back, a new list took the place of the `{{else}}` text.

All five are real output of v0.39.6. Each JSON object shown above is the `tree` field of its message. In the first message that field is the whole tree. In every later message it is a patch: only what changed. The message also holds the metadata, and the page title when the title changed. Its bytes write `<` as `\u003c`. The metadata says if the user's action, such as a form submit, succeeded, and it lists any field errors.

## Words used on this page

- **Static HTML**, or statics: the HTML of a template that never changes. It is `s` in a message.
- **Slot**: a place in the static HTML where a value goes. Each `{{.Field}}`, `{{if}}`, `{{with}}`, `{{range}}` and `{{template}}` takes one slot. Today two cases differ, and [Build](#3-build) names them.
- **Node**: N+1 pieces of static HTML and the N slot values between them. A slot value is text or another node.
- **Shape**: a node's static HTML and which of its slots hold a value. The full shape adds the shape of every node below it. A fingerprint is a hash of the full shape.
- **Slot path**: the slot numbers that lead from the root to a node, joined with dots.
- **Template body**: the text of the live region, of one branch of a `{{range}}`, `{{if}}` or `{{with}}`, or of one `{{define}}` block.
- **Tree**: the root node and everything in its slots.
- **List**: the node that a `{{range}}` makes. It holds rows in place of slots: one row for each element of the data. A row is a node that uses the list's row statics. When the data is empty and the `{{range}}` has an `{{else}}`, the result is a plain node for the `{{else}}` text and not a list. The code calls a list a range and a row an item.
- **Row statics**: the static HTML of one row. All rows of a list share it.
- **Key**: the name of one row of a list. It comes from an attribute such as `data-key`, or from a hash of the row's values.
- **Patch**: the part of a tree that changed, with list ops for the lists.
- **List op**: one change to the rows of a list. `r` removes a row, `u` updates a row, `a` adds rows at the end, `p` adds rows at the front, `i` inserts rows after a given row, and `o` reorders the rows.
- **Record**: the tree the server believes the browser holds. The server keeps one for each WebSocket connection.
- **Shrunk list**: a list in the record whose rows the server dropped to use less memory. It kept the row statics, the keys, one hash for each row, one hash of the rows' shared shape and the row shape. The code calls this stream mode.
- **Client tree**: the tree the browser holds.
- **Live region**: the part of the page that updates can change. For a full page it is the content of `<body>`. The server puts a `<div data-lvt-id>` around it, called the wrapper.
- **Page**: the browser's live elements, the DOM.
- **Morph**: to compare the page with new HTML and change only what differs.
- **In place**: Patch DOM changes a list's rows in the page with the list ops. It morphs only a row that an op updates, and leaves the other rows alone.
- **Placeholder**: one empty row that Render writes where the rows of such a list belong.
- **Tag**: a label that Decode puts on each slot value. It says if the value is text, a node or list ops.
- **The two engines**: html/template, which renders the first page, and Build, which makes every tree: the one in the first message and the one for each update. Both read the same template and must give the same HTML.

## The eleven stages

```mermaid
%%{init: {"theme": "base", "themeVariables": {"primaryColor": "#FFFFFF", "primaryBorderColor": "#CED6DF", "primaryTextColor": "#0F1A2B", "lineColor": "#5A6472", "fontSize": "15px"}}}%%
flowchart TD
    compile["1 Compile: template text to update program, once"] e1@--> build["3 Build: fill the slots"]
    data["2 Data: state to data map"] e2@--> build
    build e3@--> diff["4 Diff: find what changed"]
    record["Record: the server copy of the browser tree"] e4@-->|from the last update| diff
    diff e5@--> encode["5 Encode: patch to JSON"]
    build e6@-->|after Encode| retain["6 Retain: new tree becomes the record"]
    retain e7@--> record
    encode e8@--> send["7 Send: bytes to the browser"]
    send e9@--> decode["8 Decode: parse and tag each value"]
    decode e10@--> merge["9 Merge: patch into the client tree"]
    tree["Client tree: the browser tree"] e11@-->|from the last update| merge
    merge e12@--> render["10 Render: tree to HTML"]
    render e13@--> patch["11 Patch DOM: change the page"]
    e1@{ animate: true }
    e2@{ animate: true }
    e3@{ animate: true }
    e4@{ animate: true }
    e5@{ animate: true }
    e6@{ animate: true }
    e7@{ animate: true }
    e8@{ animate: true }
    e9@{ animate: true }
    e10@{ animate: true }
    e11@{ animate: true }
    e12@{ animate: true }
    e13@{ animate: true }
    classDef server fill:#FBF1DC,stroke:#A8741A,stroke-width:2px,color:#0F1A2B
    classDef browser fill:#E3EAF2,stroke:#2F5D8A,stroke-width:2px,color:#0F1A2B
    classDef kept fill:#E4F0E6,stroke:#3B7A4A,stroke-width:2px,color:#0F1A2B
    class compile,data,build,diff,encode,retain,send server
    class decode,merge,render,patch browser
    class record,tree kept
```

Server stages are yellow, browser stages are blue, and the two things kept between updates are green. The record and the client tree must hold the same tree after every update. Many past bugs were a case where they did not.

| Stage | Runs | Takes | Returns |
|---|---|---|---|
| 1 Compile | server, once per template | template text | a template for the first page, a program for updates, the names the template reads |
| 2 Data | server, each update | the session's state | the data map the template reads |
| 3 Build | server, each update | program, data map | the full tree of this render |
| 4 Diff | server, each update | new tree, record | a patch |
| 5 Encode | server, each update | patch, title, metadata | message bytes |
| 6 Retain | server, each update, after Encode | new tree from Build | the new record |
| 7 Send | server, each update | message bytes, a connection | an error when the bytes are refused |
| 8 Decode | browser, each message | message text | the decoded message: patch, title and metadata, with a tag on each value |
| 9 Merge | browser, each message | decoded patch, client tree | the new client tree, the row changes |
| 10 Render | browser, each message | client tree, the lists changed in place | HTML |
| 11 Patch DOM | browser, each message | HTML, row changes | the changed page |

The first message of a connection takes the same stages except Diff. No record exists then, so the server compares nothing and sends the whole tree with all its static HTML.

## Stage by stage

Every stage section has the same layout. It says what the stage takes and returns, and where the code is today. Then come its parts, its rules in order, its promises, what it keeps between updates, and what is not true today.

Each part is one of these kinds. Four more kinds are explained where they appear: a listener in Events, a meter in Send, a detector in Decode and an index in Merge.

| Kind | What it is | Example |
|---|---|---|
| Value | A piece of data that a stage takes, makes or passes on. | template text, a tree, a patch, bytes, HTML |
| Transformer | Takes a value in one form and returns it in another. It decides nothing. | Encode writes a patch as JSON. |
| Hydrator | Fills a fixed shape with values from somewhere else. The shape stays the same. | Build fills a template's slots with data. Render fills static HTML with slot values. |
| Rule | "When X, do Y." Rules sit in an ordered list. The first match wins unless the rule set says something else, so the order is part of the contract. | "When the old and the new value are equal: send nothing." |
| Decision | The note a rule leaves when it fires: which rule, and why. It is data, so a test or a tool can read it. | "The list was sent whole because two rows share a key." |
| Promise | What a stage guarantees to the next one. It counts only if a type or a test checks it. | "A node has one more piece of static HTML than slots." |
| State | What the pipeline keeps between updates. It is not the app's state. | the record, the client tree |

Seven stages hold most of the rules: Compile, Build, Diff, Retain, Decode, Merge and Patch DOM. Data, Encode, Send and Render mostly transform or hydrate.

### 1. Compile

Compile turns a template's text into what the later stages need, once per template. That is an html/template for the first page load, a program for updates, the shape of each template body, and the allowed names: every name the template reads.

**Takes** template text (`string`, from `Template.Parse` or from files), a `template.FuncMap`, and the `Config` switches `StaticPage` (no live updates) and `LoadingDisabled` (no loading bar in the first page). **Returns** the first-page template (`*template.Template` from html/template, kept in `Template.tmpl`), the update program (`*parse.Template`, kept in `Template.cachedParseTemplate`), the shape of each template body, and the allowed names.

**Where today:** `template.go :: New`, then `template.go :: Parse` or `parseSources`, then `template.go :: parseInternal`. The update program is made later, in `template.go :: buildTreeWithCache`, which calls `internal/parse/api.go :: Parse`.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Template text | Value | The page as the developer wrote it. With several files, the first is the page and the others add `{{define}}` blocks. | `template.go :: parseSources` |
| Clean | Transformer | Tidies the spacing inside `{{ }}` and removes HTML comments, because html/template drops comments too. | `internal/build/wrapper.go :: NormalizeTemplateSpacing`, `internal/compat/comments.go :: StripHTMLComments` |
| Flatten | Transformer | Writes each `{{template}}` call out as the body it calls, so one text holds the whole page. | `internal/parse/flatten.go :: FlattenTemplate` |
| Bracket attributes | Transformer | Writes the short form of an `lvt-` attribute that names several actions out as one attribute for each action. It runs after Flatten, and before the first-page template and the update program are parsed. | `internal/render/bracket_expand.go :: ExpandBracketAttributes` |
| Live region | Rule | Picks the part of the page that updates can change, and puts `<div data-lvt-id>` around it. | `template.go :: parseInternal` (`isFullHTML :=`), `internal/build/wrapper.go :: InjectWrapperDiv` |
| First-page template | Value | The html/template parse of the page with the div in it. | `template.go :: parseInternal` (`wrappedTemplate.Parse`) |
| Update program | Value | The parse tree of the live region, the template functions, and the bodies of recursive templates. Build reads it. | `internal/parse/api.go :: Parse` |
| Shape | Value | For each template body, its static HTML and its slot count, fixed before any data arrives. The row of a list is one such body. | not in the code today |
| Allowed names | Value | Every name the template can read. Data uses it to pick which methods to call. | `internal/parse/refs.go :: CollectReferencedIdentsFromTemplate` |

**First page load today:** `mount.go :: handleHTTP` calls `template.go :: Execute` for the HTML. Each WebSocket connection then gets its own copy of the template from `template.go :: Clone`.

**Rules, in order.**

*Where the live region goes*
1. When the template is a static page (`WithStaticPage`): add no live region and make no update program.
2. When the text is a full page: the live region is the content of `<body>`, up to the run of `<script>` tags that ends the body.
3. Otherwise: the live region is the whole text.

*What a `{{template}}` call becomes*
1. When the called template can reach itself through its own calls: keep the call, and keep its body once as a `{{define}}` block for Build to run.
2. When the called template is not defined: stop with an error.
3. When the call passes a value other than `.`: write `{{with VALUE}}`, then the body, then `{{end}}`.
4. Otherwise: write the body in place of the call.

Today's code keeps no decision for these rules. A rule that fails returns an error. A rule that succeeds leaves no trace.

| Promise | Checked today by | Broke before in |
|---|---|---|
| A node's slot count depends on the template, never on the data. | Example tests on chosen templates (`TestStdlibParity_RangeItemsMixWith`, `TestRangeElseWithAValue`, `TestRangeAlone`). No type holds a shape to check against. | #542, #555, #619, #621 |
| The first-page template and the update program agree on where the live region starts and ends. | `TestExtractTemplateBodyContent_TrailingScripts`, on six chosen pages | #435, #540, #563, #599 |
| For the same data, the first-page template and the update program give the same HTML. | `TestStdlibParity_*` on chosen templates, and `TestFuzzUpdateParity` on random ones. Nothing checks at run time. | #470, #555 |
| When the page parses, the update program parses. | nothing (`validateTreeGeneration` returns nil) | |
| A session's copy holds everything Compile made. | `TestRecursiveTemplate_CloneCarriesDefines` and `TestPrecompute_ScopingSurvivesClone`, for two of the copied fields. `TestAttributeCensus_SurvivesClone` and `TestNew_WithActionAttributes` check two more. | #503 |

**State:** the first-page template, the update program and the allowed names. They stay on the `Template` for the life of the process, every session's copy shares them, and nothing in them changes after Compile.

**Not true today:**
- Compile is three parses in two places. `Parse` and `parseInternal` each parse the text with html/template, and `buildTreeWithCache` parses the live region again at the first render after startup (`if t.cachedParseTemplate == nil`). That is normally the first page load on the shared `Template`, and each later session's copy takes the result.
- The live region is cut twice: `InjectWrapperDiv` cuts it for the first page and `ExtractTemplateBodyContent` cuts it for the update program. They share `locateBodyAndTrailingScripts` only when the text holds `{{`, and they disagree when `<body>` or `</body>` is missing.
- No shape exists, so Build finds the slots while it reads data. [Build](#3-build) lists what follows from that.
- Nothing checks the update program at startup. When the live region does not parse alone, `generateInitialTreeWithoutRegistry` logs a warning and cuts a tree from rendered HTML with `build.CreateHTMLStructureBasedTree`, on every update. [Build](#3-build) says what else that HTML is used for.
- The first page is rendered on the shared `Template` (`h.config.Template.Execute` in `handleHTTP`), so the shared one holds the last visitor's `lastTree`. `Clone` copies fields from a hand-written list (`clone := &Template{`), so a new field is empty in every session until someone adds it there.

### 2. Data

Data turns the session's state into the map that the template reads, once per update. In the running example the map has three entries: `Title`, `Todos` and `lvt`.

**Takes** the session state (`interface{}`, usually a pointer to the app's state struct), the field errors and flash messages (`map[string]string`) and the allowed names from Compile (`map[string]struct{}`). It also takes three values for this render: dev mode, the upload registry and the pending flag. The pending flag is set at the render of each WebSocket action: true when that action started background work with `Async`. It keeps that value for the server's own renders on the connection until the work ends. **Returns** the data map (`map[string]interface{}`), where the entry `lvt` holds a `*TemplateContext`.

**Where today:** `template.go :: buildTreeAndTitle` calls `internal/context/data.go :: BuildDataMap`, which calls `buildDataMapWithContext`.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Session state | Value | The app's state after the action ran. Data reads it and does not change it. | `mount.go :: renderUpdateTree` (the `data` argument) |
| Data map | Value | One entry for each name the template can read at the top level. html/template and Build read this one map. | `internal/context/data.go :: buildDataMapWithContext` |
| `lvt` | Value | What the template reads as `{{.lvt.Error "name"}}` and the like: errors, flash messages, dev mode, pending, uploads. | `internal/context/context.go :: NewTemplateContext` |
| Field copy | Transformer | Copies each exported field into the map under its Go name, and under its `json` tag name too. | `buildDataMapWithContext` (`case reflect.Struct`) |
| Method calls | Rule | Calls each method the template names and stores the result. A map has no methods, so a method that is not called here is lost. | `internal/context/data.go :: getMethodMeta`, `methodAllowed`, `safeMethodCall` |
| Method table | State | For each Go type, the methods that take no arguments and return a value, or a value and an error. It is a cache: it can be rebuilt at any time. | `internal/context/data.go :: methodMetaCache` |

**Rules, in order.**

*State rules: what the state is*
1. When the state is a nil pointer: return a map that holds only `lvt`.
2. When the state is a struct, or points to one: copy its fields, call its methods as the struct rules say, then add `lvt`.
3. When the state is a map, or points to one: copy every entry except `lvt`, then add `lvt`.
4. Otherwise: return the state as it is, with no `lvt`.

*Struct rules: what a struct puts in the map, fields first, then methods*
1. When a field is unexported or tagged `json:"-"`: leave it out.
2. Otherwise: store the field under its Go name and under its `json` tag name.
3. When a method takes arguments, or the template never names it: do not call it.
4. When the map already holds the method's name: do not call it, so the field wins.
5. When the call panics or returns an error: leave the method out.
6. Otherwise: store the method's result under its name.

Today's code keeps no decision for these rules. Struct rule 5 writes a log line (`slog.Warn` for an error, `slog.Debug` for a panic), and state rule 3 drops a map entry named `lvt` with a `slog.Warn`. The other rules leave no trace.

| Promise | Checked today by | Broke before in |
|---|---|---|
| The map holds every name the template can read from the state. | `TestCollectReferencedIdents`, `TestPrecompute_IndexStringLiteralRenders`. Nothing compares the allowed names with what Build reads. | #254 |
| html/template and Build read the same map in one update. | nothing. It holds because `buildTreeAndTitle` passes one variable to both. | |
| `lvt` is always in the map. | `TestBuildDataMap_LvtContextAlwaysPresent` for a struct, `TestExecuteTemplateWithContext_MapLvtCollision` for a map. It is false under state rule 4. | |
| A method the template never names is not called. | `TestPrecompute_UnreferencedMethodNotCalled`, `TestBuildDataMap_AllowSetScopesMethods` | |
| A method that fails does not stop the update. | `TestBuildDataMap_PanickingMethodSkipped`, `TestBuildDataMap_ErrorMethodOmittedWhenNonNil` | |

**State:** nothing about a session. The method table lasts for the life of the process and holds only facts about Go types.

**Not true today:**
- The first page load runs Data twice. `template.go :: Execute` calls `renderHTML`, which builds a map inside `context.ExecuteTemplateWithContext`, and then calls `buildTree`, which builds a second one. Each named method runs twice.
- Those two maps can differ: `ExecuteTemplateWithContext` passes `false` for the pending flag, and `buildTreeAndTitle` passes `t.pending`.
- The result is not always a map. State rule 4 (`default:` followed by `return data`) hands the state back as it is, so the return type is `interface{}` and the template has no `lvt`.
- A map whose keys are not strings loses entries. `keyStr := key.String()` gives the same text, `<int Value>`, for every `int` key, so the entries overwrite each other.
- Only the top level becomes a map. A nested struct stays a Go value, and html/template and Build each read its fields with their own code: html/template with its own reflection, Build with `resolveFieldChain` in `internal/parse/eval.go`. A `json` tag name works only at the top level.
- html/template stops with the error when a method fails. Here Data drops the method from the map before html/template runs, so html/template never sees the failure. The page shows nothing for that name and the update goes out.

### 3. Build

Build fills the template's slots with this update's data and returns a full tree.

**Takes** the program from Compile (`*parse.Template`), the data from Data (`interface{}`, in practice a map) and a build context (`*build.Context`) that carries dev mode and the depth limit for recursive templates. **Returns** a full tree (`*build.TreeNode`): every node holds its static HTML and its slot values, and every list row holds its key. An error returns no tree.

**Where today:** `internal/parse/api.go :: BuildTree`, reached from `template.go :: buildTreeWithCache` through `internal/compat/tree.go :: BuildTreeFromCached`.

| Part | Kind | What it does | Where |
|---|---|---|---|
| `TreeNode` | Value | One node: N+1 static strings and N slots. A slot holds text or a nested node, and a nested node can be a list. | `internal/build/types.go :: TreeNode` |
| `BuildTree` | Hydrator | Walks the program with the data and returns the root node. | `internal/parse/api.go :: BuildTree` |
| `walkAST` | Rule | Picks the handler for one template node: text, field, `{{if}}`, `{{with}}`, `{{range}}`, template call or comment. | `internal/parse/walker.go :: walkAST` |
| `walkList` | Hydrator | Joins the children of one template body into one node. | `internal/parse/walker.go :: walkList` |
| `evaluator` | Transformer | Build's own engine. It computes the value of a template expression without html/template, and `slotEscaper` runs the escapers that html/template chose for the slot. | `internal/parse/eval.go :: evalPipe`, `internal/parse/escape.go :: slotEscaper` |
| `walkBranch` | Hydrator | Builds the taken branch of an `{{if}}`, `{{with}}` or `{{else}}` and puts it in one slot. A branch that is not taken and has no `{{else}}` gives the empty string. | `internal/parse/conditional.go :: walkBranch`, `createWrapper` |
| `handleRange` | Hydrator | Walks the list body once for each row: a slice in its own order, a map in sorted key order. | `internal/parse/range.go :: handleRange`, `iterateSlice`, `iterateMap` |
| `buildRangeTreeWithStatics` | Rule | Makes the list node: the row statics, each row's slot values and each row's key. | `internal/parse/range.go :: buildRangeTreeWithStatics` |

**Rules, in order.** Today's code keeps no decision for these rules.

*Key rules: how a row gets its key.* The first match wins, and one rule covers the whole list. A key attribute is an attribute whose name is, or ends with, one of eight names, such as `data-key` or `id`, and whose value comes from the data. So `data-todo-id` counts, and so does `valid`. In the row statics it shows as a piece that ends inside the attribute's quotes, as `<li data-key="` does in the example. An attribute with a fixed value, such as `id="list"`, is never a key (`internal/keys/generator.go :: FindKeyAttr`).

1. When the row statics open a key attribute and a row's value has more than one part (fixed text, two slots or an `{{if}}`): the key of each row is its whole attribute value (`wholeKey`). When a list is in the attribute, the key is a hash, as in key rule 4.
2. When the row statics open a key attribute, and in every row one slot with a text is its whole value: the key is that slot's value (`keysByPosition`).
3. When the row statics have no key attribute, but every row is an `{{if}}`, a `{{with}}` or a `{{template}}` call around a keyed element: the key is that element's key. The element may sit at most four such levels down, and the keys must all differ (`wrappedItemKey`, `allDistinct`).
4. Otherwise: the key is a 12-character hash of the row's slot values (`generateItemHash`). A repeated hash gets `-2`, `-3` and so on, in list order.

In the example key rule 2 fires. The key of "Review PR" is `2`, and `"m":{"idKey":"0"}` tells the browser to read keys from slot 0. Under key rules 1, 3 and 4 each row carries its key as `_k`, and `idKey` is `_k`.

*Empty-list rules: what a `{{range}}` gives when its data is nil or has no elements* (`handleEmptyRange`).

1. When the `{{range}}` has an `{{else}}`: build that branch as a plain node in the list's slot.
2. Otherwise: make a list with no rows. Its row statics are `[""]`, so the browser gets the real ones with the first rows.

*Join rules: how Build joins the children of one template body today (`walkList`).* The first match wins.

1. When the child declares or assigns a variable: bind the variable and add nothing to the node.
2. When the child is a list and the body has no other child: return the list node as the whole result.
3. When the child is a list and the body has other children: put the list node in the next slot.
4. When the child gives no static HTML: skip it. This is the path for a comment, but the parser drops comments before Build, so the rule does not fire today.
5. Otherwise (text, field, `{{if}}`, `{{with}}`, template call): join the child's first static to the parent's last static, append its other statics, and copy its slot values into the parent's next slots.

Text has no slot, so join rule 5 only makes a static longer. A field and a branch each come back as a node with one slot, so join rule 5 gives each of them one slot in the parent. In the example the root gets three slots: the title, the count and the list. Each row also gets three: the ID, the text and the `{{if}}`.

Join rule 2 is one of two cases that break "one slot each": a `{{range}}` that is alone in its body takes no slot of its own. The other case is a `{{template}}` call that passes `.` or passes no value, which Compile wrote in place of the call. It takes as many slots as its body has, and none when the body is only text. Step 7 of [What to change](#what-to-change) removes both.

| Promise | Checked today by | Broke before in |
|---|---|---|
| Build adds no slot and drops none: every field, `{{if}}`, `{{with}}`, `{{range}}` and template call takes one slot in its parent. This is the first promise of [Compile](#1-compile), seen from Build. | The tests named there, and `checkRangeSwitches` in `range_else_range_test.go`. No type. | see Compile |
| A node has one more static than slots. | `VerifyTreeStructure` in `internal/fuzz/invariants/verifier.go`, `checkTreeInvariant` in `tree_test.go` | none known |
| A row's key is the text of the key attribute, as html/template writes it. | `TestRange_EscapedKeys`, and `TestWireFixtures` with the client's `tests/wire-fixtures.test.ts` | #550 |
| Keys in one list differ, and all come from one rule. | `TestRange_SharedInnerIDIsNotAKey` for key rule 3, `TestRange_RepeatedValuesGetDistinctKeys` for key rule 4. Under key rules 1 and 2 Build does not make keys differ: two rows can share a key, and `TestCompositeKey_RepeatedKeysResendTheRange` checks that Diff then sends the whole list. `TestCompositeKey_SimpleKeyUnchanged` and `TestCompositeKey_MixedBranches` check that one list uses one rule. | #548, #555 |
| The tree rebuilds to the HTML that html/template gives for the same data. | `TestStdlibParity_*` on fixed templates, and `checkRangeSwitches` in `range_else_range_test.go` after each update of a few fixed templates. `TestFuzzUpdateParity` after each update of random templates. Nothing at run time. | #555, #608 |

**State:** none. Build keeps nothing between updates. Each update builds the full tree again.

**Not true today:**
- No type fixes the slot count. Each handler decides it while it runs. `walkList` copies however many slots a child has and returns a lone list as the body itself (`if len(node.Nodes) == 1`), so four callers wrap the result afterwards: `walkBranch`, `invokeTemplate`, `BuildTree` (`if err == nil && tree.HasRange()`) and `buildRangeTreeWithStatics` (`if items[i].tree.HasRange()`).
- Build makes the shape again on every update. Because Compile hands over a parse tree, `walkList` joins the static strings each time, and a list takes its row statics from the first row of the data (`firstStatics := items[0].tree.Statics`). No code compares the other rows with it.
- A key is made twice when it is one slot. Under key rule 2 Build leaves the key in its slot. Diff then finds the slot again (`internal/diff/helpers_keys.go :: FindKeyPositionFromStatics`) and reads the key there, or hashes the row (`getItemKeyWithPos`). Under the other key rules `getItemKeyWithPos` returns Build's key.
- The server and the browser disagree on which attributes are keys. `DefaultKeyAttributes` in `internal/keys/generator.go` has eight names, and the client's `KEY_ATTRIBUTES` in `utils/node-key.ts` has two.
- Nothing compares the two engines on an update. `buildTreeAndTitle` in `template.go` runs html/template each time through `renderHTMLWithData`, and uses that HTML only for the title and for the fallback after a build error.

### 4. Diff

Diff compares the new tree with the record of what the browser holds, and writes down only what the browser must change.

**Takes** the new tree from Build and the record that Retain stored after the previous update, both `*build.TreeNode` today. **Returns** a patch, today a `*build.TreeNode` that holds only the changed slots, where a list slot holds list ops as `[]interface{}`. It also returns one decision for each rule that fired.

**Where today:** `template.go :: generateDiffBasedTree` calls `template.go :: compareTreesAndGetChanges`, which calls `template.go :: compareTreesAndGetChangesWithContext`. That function calls `internal/diff/helpers_range.go :: FindRangeConstructMatches` and then `internal/diff/tree_compare.go :: CompareTreesAndGetChangesWithPath`. The list rules are `internal/diff/range_ops.go :: GenerateRangeDifferentialOperations` and `GenerateRangeStreamOperations`.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Patch | Value | A tree that holds only the changed slots. A slot holds text, a nested patch, a whole node with its static HTML, or list ops. | `internal/build/types.go :: TreeNode` |
| List pairing | Rule | Decides which new lists may use list ops. It runs once for the whole tree. It runs again inside each changed row of a list that is not shrunk, to pair the lists inside that row. A new list is paired when any old list in the tree, in any slot, has the same row statics. Diff keeps only the fact that the list is paired: the list rules then compare it with the old value in its own slot. It also pairs with the old list in the same slot when one of the two has no rows, or when each tree holds only one list. | `internal/diff/helpers_range.go :: FindRangeConstructMatches` |
| Node rule | Rule | Runs before the slot rules. It sends the whole node when both of these changed: the node's fingerprint (a hash of its static HTML and of everything below it) and its set of filled slots. | `tree_compare.go :: CompareTreesAndGetChangesWithPath` |
| Slot rules | Rule | Say what Diff does with one slot of a node. The slot rules below. | `tree_compare.go :: compareDynamicSegments`, `handleChangedField`, `handleNestedTreeNodes` |
| Statics question | Rule | Answers "which static HTML of this node does the browser have?" with one of three answers: none of it, this node's own static HTML only, or this node's and that of every node below it. | `tree_compare.go :: ClientNeedsStatics`, `ownStructureChanged` |
| List rules | Rule | Turn an old and a new list into ops, always in this order: removes (`r`), updates (`u`), inserts (`a`, `p`, `i`), reorder (`o`). Or they give up with a reason from the give-up rules below. | `range_ops.go :: GenerateRangeDifferentialOperations`, `GenerateRangeStreamOperations` |
| Key reader | Transformer | Reads the key that Build put on each row. | `internal/diff/helpers_keys.go :: getItemKeyWithPos` |
| Decision | Decision | Names the rule that fired, the slot path and the reason. | not in the code today |

**Rules, in order.** The node rule runs first, once for each node that Diff compares. Those are the root, each nested node that slot rule 6 hands back to Diff, and each changed row of a list that is not shrunk. Then the slot rules run for each slot of that node.

*Slot rules: what Diff does with one slot of a node.* Rule 5 is where the statics question is asked for a nested node.

1. When the new slot holds no value (`nil`): send nothing for it. A slot that holds the empty string has a value. (`compareDynamicSegments`)
2. When the record has no value in this slot: send the new value whole, with its static HTML. (`handleNewField`)
3. When the old and the new value are equal: send nothing. (`DeepEqual`)
4. When the slot holds a paired list: run the list rules and send the ops. When they give up, send the whole new list. (`handleRangeMatch`)
5. When both values are nodes and the node's own shape changed (its static HTML, or which of its slots are filled): send the whole new node. When the old or the new value is itself a list, it counts as changed when its fingerprint changed. (`handleNestedTreeNodes`, `ownStructureChanged`)
6. When both values are nodes with the same own shape: run Diff on the two nodes and send the nested patch, without static HTML. (`handleNestedTreeNodes`)
7. When the new value is a node and the old value was text: send the whole node. (`handleNewTreeNodeFromPrimitive`)
8. Otherwise: send the new value. (`handleChangedField`)

In the running example, "Add a todo" fires slot rule 8 on slot 1 and slot rule 4 on slot 2. "Remove all" fires slot rule 5 on slot 2, because the `{{else}}` node took the list's place.

*Give-up rules: when the list rules give up.* Diff then sends the whole list. Each rule returns a named reason. Two functions run these rules. For a whole list in the record, `GenerateRangeDifferentialOperations` runs rules 1, 2, 3, 5, 6, 7 and 8, in that order. For a shrunk list, `GenerateRangeStreamOperations` runs rule 1, then rules 3 and 2 for each row, then rules 4, 5 and 6. The second half of rule 1 applies only to a shrunk list.

1. When the old or the new value is not a list the rules can read, or the record's keys and hashes do not line up: give up with `not-a-list`. (`extractRangeData`, `dispatchStreamMode`, `GenerateRangeStreamOperations`)
2. When the two lists have different row statics: give up with `row-statics-changed`. (`itemTemplatesDiffer`, `itemUsesRangeTemplate`)
3. When a list has rows that are not nodes, so that no key can be read: give up with `no-key`. (`GenerateRangeDifferentialOperations`, `GenerateRangeStreamOperations`)
4. When a row of a shrunk list changed shape and the record kept no row shape to compare with: give up with `no-row-shape`. (`GenerateRangeStreamOperations`)
5. When two rows in one list have the same key: give up with `repeated-key`. (`hasRepeatedKeys`)
6. When new rows sit in more than three separate places, and not all at the start or all at the end: give up with `scattered-inserts`. (`isComplexInsertionPatternCtx`)
7. When a row that is in both lists changed its own shape: give up with `row-shape-changed`. (`generateKeptItemUpdateOps`)
8. When a row that is in both lists changed, but its nested patch is empty or carries static HTML that a `u` op must not carry: give up with `update-not-expressible`. (`generateKeptItemUpdateOps`, `containsUnexplainedStatics`)

*Insert rules: which op carries the new rows.* The first match wins.

1. When the old list had no rows: one `a` with all the rows, the row statics and the list metadata `m`. (`handleEmptyToItemsTransition`)
2. When the new rows are all at the start: one `p`. (`handlePrependOperation`)
3. When the new rows are all at the end: one `a`. (`handleAppendOperation`)
4. Otherwise: one `i` for each new row, after the row before it. A new row that is now the first row goes as a `p`. (`handleIndividualInsertionsCtx`)

Today's code keeps no decision for these sets of rules. Each of the 19 give-up sites in `range_ops.go` is a bare `return nil` or `return nil, false`, and the reason names above do not exist yet.

| Promise | Checked today by | Broke before in |
|---|---|---|
| The patch, applied to the record, gives the new tree. An empty patch means the browser needs no change. | `fuzz_ts_oracle_test.go`, for its fixed templates. It keeps its own record and never shrinks a list, so it never runs `GenerateRangeStreamOperations`. | #489 |
| A give-up sends the whole list and none of the ops built so far. "No change" and "give up" are different answers. | `TestGenerateRangeStreamOperations_ScatteredInsertFallback` checks that a give-up returns `nil`. `TestGenerateRangeDifferentialOperations_NoChange` checks only that the length is 0, which a `nil` give-up also passes. No type separates the two answers. | #113 |
| The key in an op is the key in the tree, as html/template wrote it. The client decodes it to find the row on the page. | `TestGetItemKey_IsAsWritten` and `TestRange_EscapedKeys` for the op, and `TestWireFixtures` with the client's `tests/wire-fixtures.test.ts` for the page. `internal/fuzz/invariants/verifier.go :: VerifyKeyStability` checks only that a row keeps its key from one render to the next. | #548, #550, #617 |
| After the ops run, the browser's list holds the new list's keys in the new order. | `TestRangeOps_EveryChangeOfOrder` | #622 |
| Static HTML travels only when the browser lacks it. A `u` op never carries the row statics. | `verifier.go :: VerifyUpdateMinimality`, which checks `u` ops and accepts any whole node in a slot | #81, #84 |

**State:** none of its own. Diff reads the record that Retain keeps. The pairing table and the key lookups (`rangeContext`) live for one update.

**Not true today:**
- About 11 functions each answer part of the statics question. The root, a nested node and a list row use three different tests: `ClientNeedsStatics` with `hasDynamicsChanged`, `ownStructureChanged`, and `itemChange`.
- The list rules exist twice, once for a whole list in the record and once for a shrunk list, and their callers four times: `handleMatchedRanges`, `handleRangeMatch`, `handleStreamModeRange`, `handleStreamModeRangeMatch`. For a changed row, the first copy sends only the changed slots (`generateKeptItemUpdateOps`), and the second sends every slot except the key (`dynamicsToUpdatePayload`). So "Mark todo 2 done" resends the unchanged text "Review PR".
- A shrunk list does not notice a new row template. Give-up rule 2 looks at the static HTML of each new row (`itemUsesRangeTemplate`), and a row from Build carries none, so the rule never fires for a shrunk list. When an `{{if}}` changes from one `{{range}}` to another and the keys and values stay the same, the patch is `{}` and the page keeps the old rows. For a whole list the rule compares the row statics of the two lists (`itemTemplatesDiffer`) and fires. Run on v0.39.8. Fixed in v0.39.10: `dispatchStreamMode` gives up when the list's own row statics change (`rangeItemStatics`).
- At a slot, "no change" and "give up" get the same answer when the record's list is not shrunk. `tree_compare.go :: handleRangeMatch` passes both to `handleEmptyRangeDiff`, which sends the whole list unless both lists are empty.
- The slot rules sit in nine functions, and some branches look dead by reading: `handleTopLevelRange`, `handleNewField`, and the flags `insideNewStructure` and `clientHasStructure`, which every caller sets to false.

### 5. Encode

Encode writes one update as JSON bytes: the patch, the page title and the metadata.

**Takes** the patch (`*build.TreeNode`), the title (`*string`, set only when the page's `<title>` holds a template action and its text is new to the browser) and the metadata (`*send.ResponseMetadata`). **Returns** the message bytes (`[]byte`): one JSON object with the fields `tree`, `meta` and `title`.

**Where today:** `template.go :: func (t *Template) sendResponse`, then `mount.go :: func renderUpdateTree`, then one of six `UpdateResponse{` literals in `mount.go`, for example in `mount.go :: func (h *liveHandler) sendUpdate`.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Patch | Value | The patch from Diff. | `internal/build/types.go :: type TreeNode struct` |
| Node encoder | Transformer | Writes one node as a JSON object with the wire fields below. | `internal/build/types.go :: func (tn *TreeNode) MarshalJSON` |
| Statics table | Transformer | Moves repeated static HTML to `S`. An update that marks two todos done carries `[" (done)"]` once. | `internal/send/statics.go :: func InternStatics` |
| Table order | Transformer | Sorts the table by content, so the same patch always gets the same indexes. | `internal/send/statics.go :: func compareStatics` |
| Metadata | Value | `success`, `errors`, `action`, `capabilities`, `attributes`. | `internal/send/response.go :: type ResponseMetadata struct` |
| Message | Value | The object that holds `tree` (the patch), `meta` and `title`. | `internal/send/response.go :: type UpdateResponse struct` |
| Message encoder | Transformer | Writes the message as bytes. | `mount.go :: jsonutil.API.Marshal(response)` |

**Wire fields of a node.** Encode has no rules, because Diff already chose what to send. A node is a JSON object with these fields:

- `s`: the node's static HTML as an array of strings, or a number that points into `S`. On a node with `d` it is the row statics.
- `0`, `1`, `2` and so on: one field for each slot in the patch. The value is text, a node, or an array of list ops.
- `d`: a list's rows, one node for each row.
- `m`: list metadata. Its `idKey` names where a row's key is: a slot number or `_k`. In the running example it is `"0"`, the `data-key` slot.
- `_k`: a row's key, when no single slot holds it.
- `f`: a fingerprint. The encoder writes it when the field is set, and no build or diff code sets it.
- `S`: the statics table, on the root node only.

The statics table sends static HTML that repeats within one message once: each statics array that occurs twice or more moves to `S`, and each node that used it carries its index as `s`. An index points only into the `S` of its own message. So Decode puts each array back in its place and drops `S`, and no later stage sees the table.

| Promise | Checked today by | Broke before in |
|---|---|---|
| Every `s` index has an entry in the `S` of the same message. | `internal/send/statics_test.go :: TestInternStatics`; `statics_table_test.go :: TestStaticsTable` | none known |
| The same patch always gets the same table indexes. | `internal/send/statics_test.go :: TestInternStaticsDeterministic` | none known |
| A slot holds only text, a node, a list or list ops. | `internal/build/types.go :: func isTreeCompatible`, at run time in `SetDynamic`. A node built as a struct literal skips it. | #74 |
| Only the wire fields reach the bytes. | nothing. `MarshalJSON` names each field by hand. | none known |
| Every message has `tree` and `meta`, and `meta.errors` is an object. | nothing | none known |

**State:** none.

**Not true today:**
- One update is encoded twice and decoded once. `template.go :: func (t *Template) sendResponse` writes the patch as JSON, `mount.go :: func renderUpdateTree` decodes it to a map so that `send.InternStatics` can run, and `mount.go :: func (h *liveHandler) sendUpdate` encodes the message again.
- Six `UpdateResponse{` literals in `mount.go` fill the message, and they disagree. `errors` is `null` and `success` is always `true` in `sendUpdate` and in the HTTP page load for JSON (`mount.go :: JS client in HTTP mode`). Three other paths compute both, and the rate-limit reply sets `success` to `false` with one fixed error.
- The node encoder decides. `internal/build/types.go :: func (tn *TreeNode) MarshalJSON` drops a `nil` slot because `nil` means "unchanged", writes a list's row statics over the node's own `s`, and leaves out `d` for a shrunk list.
- A second encoder exists. Diff writes list update payloads with `internal/build/types.go :: func (tn *TreeNode) ToMap`, called from `internal/diff/range_ops.go :: func generateKeptItemUpdateOps`, and it emits no row statics. The oracle tests encode with their own copy, `fuzz_ts_oracle_test.go :: func onTheWire`.
- The statics table works on decoded JSON, not on the patch. `internal/send/statics.go :: func InternStatics` treats every field `s` that holds an array of strings as statics, and it skips a typed `[]string` without an error.
- The bytes carry `<` as `\u003c`. On the live wire the last encode decides this: `jsonutil.API.Marshal(response)` for a WebSocket and `encodeUpdate` for HTTP both escape HTML. `MarshalJSON` escapes too (`return jsonutil.API.Marshal(result)`), but `renderUpdateTree` decodes its output first, so that escape reaches only a caller of `ExecuteUpdates`.

### 6. Retain

Retain makes the new tree the record. To use less memory, it then shrinks each list whose rows all have one shape: it keeps the keys and one hash for each row, and drops the rows.

**Takes** the new tree from Build (`*build.TreeNode`), once Encode has written the patch. **Returns** nothing. It replaces the record, today the field `Template.lastTree` (`*build.TreeNode`), where a shrunk list holds a `*build.RangeStreamState`.

**Where today:** `template.go :: generateInitialTreeWithoutRegistry` (`t.lastTree = tree`), `template.go :: generateDiffBasedTree` (`t.lastTree = newTree`), `template.go :: buildTreeAndTitle` (`diff.TransitionToStreamMode(t.lastTree)`), and `internal/diff/transition.go :: TransitionToStreamMode`.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Record | State | The tree the server believes the browser holds. One for each WebSocket connection. | `template.go`, field `lastTree` |
| Store rules | Rule | Decide when the record moves forward. | `template.go :: generateInitialTreeWithoutRegistry`, `generateDiffBasedTree` |
| Shrink walk | Transformer | Visits every list it can reach through slots. It never enters a list's rows. | `transition.go :: TransitionToStreamMode` |
| Shrink rules | Rule | Decide which lists shrink. | `transition.go :: transitionRangeIfHomogeneous` |
| Shrunk list | Value | Keys in order, one hash of each row's values, the rows' shared fingerprint, and the row shape. The code calls the row shape the exemplar. | `internal/build/types.go :: RangeStreamState` |
| Row shape | Transformer | Copies one row's shape (static HTML and nested nodes) and drops its values. Diff compares a changed row with it. | `transition.go :: exemplarShape` |
| Shrunk test | Rule | A list counts as shrunk when its rows are nil and its `StreamState` is set. Diff uses this to pick its list rules. | `types.go :: IsStreamMode` |

**Rules, in order.**

*Store rules: when the record moves forward.*

1. When the first Build fails: store the tree cut from the rendered HTML, and treat the next update as a first render. (`generateInitialTreeWithoutRegistry`)
2. When this is the first render: store the full tree. (`generateInitialTreeWithoutRegistry`)
3. When html/template or a later Build fails: keep the old record and send nothing. (`buildTreeAndTitle`, `generateDiffBasedTree`)
4. When the patch is empty: keep the old record. (`generateDiffBasedTree`)
5. Otherwise: replace the record with the new tree. (`generateDiffBasedTree`)

*Shrink rules: which lists shrink.* All of them are in `transitionRangeIfHomogeneous`.

1. When the list is already shrunk, or has no rows: leave it.
2. When the first row is not a node: leave it.
3. When any row holds a list below it: leave it. Diff needs the old rows to update a nested list in place.
4. When a row's static HTML or nested nodes differ from the first row's: leave it. The test is a second hash, `CalculateStaticsFingerprint`, which ignores which slots hold text.
5. Otherwise: keep the keys, the hashes, the fingerprint and the row shape, and drop the rows.

Today's code keeps no decision for either set of rules.

In the running example, both todos have the same shape after the first render, so the list shrinks to keys `1` and `2` and two hashes. After "Mark todo 2 done", row 2 holds a nested node, so shrink rule 4 leaves the list whole.

| Promise | Checked today by | Broke before in |
|---|---|---|
| The record equals the tree the browser holds. | nothing | none known |
| A shrunk list has one hash for each key, in render order. | A length check in `GenerateRangeStreamOperations` and `TestGenerateRangeStreamOperations_KeyHashLengthMismatch_ReturnsNil`. Nothing checks the order. | none known |
| Shrinking never touches a list inside a row, or a list whose rows hold lists. | `TestTransitionToStreamMode_NestedRangesNotTransitioned` | none known |
| While a list stays shrunk, every row in the browser has the kept row shape. | `TestExemplarShape`, `TestPrepareAgainst`, `TestRangeItemFlipAllThenOne` | none known |
| Shrinking runs only after the tree's bytes were written. | nothing; one comment in `template.go :: buildTreeAndTitle` states it | none known |

**State:** the record (`Template.lastTree`), the first-render switch (`Template.hasInitialTree`), a `RangeStreamState` inside each shrunk list, and a cached fingerprint on every node (`GetStructureFingerprint`).

**Not true today:**
- Retain is not a stage in the code. Two assignments in `template.go` (`t.lastTree = tree`, `t.lastTree = newTree`) and `transition.go :: TransitionToStreamMode` do its work.
- Shrinking runs at the start of the next update, not after Encode. The stored tree is the same pointer as the tree Encode writes (`t.lastTree = tree`, then `return tree`), so `buildTreeAndTitle` delays `diff.TransitionToStreamMode(t.lastTree)` until the bytes are out.
- The record moves forward before Encode and Send, inside the Diff function (`generateDiffBasedTree`, `t.lastTree = newTree`). When the bytes never arrive, the record is ahead of the browser and nothing notices.
- The record is the last tree Build made. Nothing applies the patch to it, so no test can compare "record plus patch" with the new tree.
- Shrinking is redone on every update. Each new tree arrives with whole rows, so `transitionRangeIfHomogeneous` walks every row of every list again.
- A shrunk list never equals a new list that has rows (`internal/diff/helpers_compare.go :: TreeNodeEqual`, the `rangeItemsEqual` test). So Diff's "equal" rule never fires for a shrunk list or for the nodes above it.

### 7. Send

Send hands the message bytes to the browser, as a WebSocket frame or as an HTTP response body.

**Takes** the message bytes (`[]byte`) and a transport: a `*session.Connection` or an `http.ResponseWriter`. **Returns** an `error`. The bytes leave unchanged.

**Where today:** `internal/session/registry.go :: func (c *Connection) Send` for a WebSocket, `mount.go :: func (h *liveHandler) encodeUpdate` for an HTTP response.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Send queue | State | Holds a connection's messages until the write pump takes them. It has room for 50 by default. | `internal/session/registry.go :: sendChan` |
| Queue rules | Rule | Accept the bytes, or refuse them and close the connection. | `internal/session/registry.go :: func (c *Connection) Send` |
| Send error | Decision | Names the rule that refused the bytes: `ErrConnectionClosed` or `ErrClientTooSlow`. | `internal/session/registry.go :: ErrClientTooSlow` |
| Write pump | Transformer | Writes each queued message as one frame of the type it was queued with, in queue order. An update is a text frame. One runs for each connection. | `internal/session/registry.go :: func (c *Connection) writePump` |
| HTTP writer | Transformer | Writes the message as a response body. Its two callers set `Content-Type: application/json` first. | `mount.go :: func (h *liveHandler) encodeUpdate` |
| Payload meter | Meter | A meter reads the outgoing bytes to count them and changes nothing. This one counts each message and its size. | `mount.go :: func (h *liveHandler) recordSend` |
| Side messages | Value | Messages that share the socket and skip stages 2 to 6, such as `{"pong":true}` and upload replies. | `action.go :: var pongMessage` |

**Rules, in order.** They decide what happens to the bytes. Rules 1 to 4 run when the bytes are handed over. Rule 5 runs later, in the write pump.

1. When the update answers an HTTP request: write the bytes as the response body.
2. When the WebSocket connection is closed: return `ErrConnectionClosed`.
3. When the send queue has room: add the bytes to the queue and return.
4. When the send queue is full: close the connection and return `ErrClientTooSlow`.
5. When the write pump cannot write a queued frame: close the connection.

Today's code reports rules 2 and 4 as a named error, and rules 4 and 5 as a metric (`WSBufferFull`, `WSSlowClientClose`, `WSWriteError`). Rule 3 only moves the queue-size gauge (`WSAddBufferSize`). Rule 1 records nothing.

| Promise | Checked today by | Broke before in |
|---|---|---|
| The bytes are the same on every transport. | nothing | none known |
| A slow browser cannot block the server. | nothing. The benchmarks in `internal/session/registry_bench_test.go` meet `ErrClientTooSlow` and assert nothing. | #56 |
| A closed connection refuses new bytes. | `internal/session/registry_async_test.go :: TestSendAfterClose` | none known |
| Refused bytes close the connection, so the browser reconnects and starts from a first render. | nothing | none known |

**State:** the send queue, one for each WebSocket connection. An HTTP response keeps nothing.

**Not true today:**
- The transport is chosen before stage 2, and each transport keeps its own record. A WebSocket update renders on `conn.Template`; an HTTP action renders on a template cached for the session group, which is all tabs that share one browser session (`mount.go :: type httpTemplateCacheEntry struct`). The client posts over HTTP while its socket is not open (the client's `livetemplate-client.ts :: WebSocket not ready (state:`), so one browser tree can get patches made against two records.
- Each transport encodes its own bytes. Three WebSocket update paths call `jsonutil.API.Marshal(response)` and then `Send`, and the rate-limit reply calls `jsonutil.API.Marshal(errorResp)`. The fourth match of that anchor is the upload start reply in `handleUploadStart`. Two HTTP paths call `mount.go :: func (h *liveHandler) encodeUpdate`, which encodes while it writes and adds a newline.
- A failure after the record changed can leave the connection open. An encode error sends nothing (`mount.go :: "Failed to marshal response"`), and an update that the server starts by itself, when it fails to encode, only logs the error and goes on (`mount.go :: "sendUpdate failed during dispatched action"`). A render that fails leaves the record as it was. The record is then one update ahead of the browser.
- Send does not live in `internal/send`. Most of that package reads inbound actions (`internal/send/message.go :: func ParseActionFromHTTP`), and its one function that sends, `WriteUpdateToWebSocket`, only calls `Send`. `sendUpdate` skips it.
- The rate-limit reply reuses the update message with `tree` set to `null` (`mount.go :: "_rate_limit"`). Side messages have no common type field, so the client tells them apart by their fields (the client's `livetemplate-client.ts :: private handleWebSocketPayload`).

### 8. Decode

Decode parses a message from the server, hands it to the right handler, and gives Merge the decoded patch, in which every slot value carries a tag.

**Takes** the message text: a WebSocket frame (`MessageEvent<string>.data`) or an HTTP JSON body. **Returns** the decoded message, `UpdateResponse {tree, meta?, title?}` in `types.ts`, in which every `s` is an array and every slot value carries a tag that says what it is: text, node or list ops. Today `tree` is a `TreeNode`, typed `[key: string]: any`, and no value carries a tag.

**Where today:** `transport/websocket.ts :: WebSocketManager.connect` (its `onMessage` callback), then `livetemplate-client.ts :: handleWebSocketPayload`, then `state/statics-table.ts :: expandStaticsTable`.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Message text to object | Transformer | Parses the JSON. | `transport/websocket.ts`, `JSON.parse(event.data)`; `fetchInitialState` for the first message in HTTP mode |
| Message routing | Rule | Sorts a message into pong, error, upload reply or update. Only an update goes on to Merge. | `livetemplate-client.ts :: handleWebSocketPayload` |
| `expandStaticsTable` | Hydrator | Fills each `"s": <number>` with its array from the root `S` table, then deletes `S`. | `state/statics-table.ts` |
| Slot tagging | Transformer | Marks each slot value as text, node or list ops. | Does not exist today |
| Decoded message | Value | The patch, the metadata (`meta`) and the page title. | `types.ts :: UpdateResponse` |
| Bound-field scan | Detector: code that reads a template fact out of the text of statics | Finds form fields whose value is a slot, so the client can listen for changes to them. | `state/change-auto-wirer.ts :: analyzeStatics` |
| First-update flag | State | Records that the first update arrived, so the loading bar is hidden once. | `livetemplate-client.ts`, `isInitialized` |

**Rules, in order.** *Routing rules: which handler gets a message.* Today's code keeps no decision for these rules. Rule 1 writes a log line. Rule 3 writes one only when it drops the message. Rule 4 writes one for a complete message. For a start message the `catch` that logs `Error handling upload start response` never fires: the upload handler is `async`, so a failure inside it is a rejected promise that nothing awaits.

1. When the text is not valid JSON: log an error and drop the message.
2. When the object has a `pong` field: clear the heartbeat deadline and stop.
3. When `type` is `"error"`: dispatch `lvt:error` on the wrapper with the code and topic, and stop. Without a string `code`, or before the wrapper exists, warn and drop.
4. When the object is an upload message (`type` is `"upload_progress"`, or it has `upload_name` with `entries` or `success`): hand a progress or start message to the upload handler, only log a complete message, and stop.
5. Otherwise: treat the message as an update. Do these steps in order:
   - On the first message, hide the loading bar and enable the forms.
   - When the page has no wrapper: drop the message.
   - Read `meta.capabilities` and `meta.attributes`, expand the statics table, run the bound-field scan, tag the slots and hand the decoded patch to Merge.

In the running example no message has an `S` table, so `expandStaticsTable` returns at its first check. In "Add a todo", Decode tags slot `1` as text and slot `2` as list ops. In "Remove all", it tags slot `2` as a node.

| Promise | Checked today by | Broke before in |
|---|---|---|
| Every `s` that Merge sees is an array, never a table index. | `expandStaticsTable` throws `statics table has no entry`, but only when the message has an `S` table; `tests/statics-table.test.ts` | none known |
| An update has a `tree` object. | nothing; the parsed object is cast to `UpdateResponse` without a check | client #121 |
| Each slot value carries its tag, so Merge and Render do not guess what it is. | nothing | none known |
| A message from any transport passes the same Decode. | nothing | none known |

**State:** `isInitialized` (the first message was seen) and `ChangeAutoWirer.boundFields` (the field names found so far; the map only grows until `resetSessionState` clears it through `teardown`). Decode keeps no part of the tree.

**Not true today:**
- No slot is tagged. One shape test decides what is list ops. It is written twice: the function `isDiffOps`, which `applyUpdate`, `rangesToUpdateInPlace` and `deepMergeTreeNodes` call, and a copy inside `renderValue` (`typeof value[0][0] === "string"`). It accepts any array whose first element is an array that starts with a string.
- An HTTP action response skips message routing. `sendHTTP`, `doSendHTTPMultipart`, `postUploadMultipart` and `postUploadCompleteHTTP` call `applyServerResponse` directly. So rules 2 to 5 do not run: no first-update step, no `meta.capabilities`, no bound-field scan, no message count and no `lvt:updated` event. Only the statics table is expanded, by a second call inside `TreeRenderer.applyUpdate`.
- `expandStaticsTable` runs twice on the WebSocket path (`expandStaticsTable(response.tree)` and `expandStaticsTable(update)`). It rewrites the message in place, so a bad index leaves the tree half expanded.
- Nothing checks the parsed object. A message of an unknown type reaches rule 5, sets `isInitialized`, and then throws inside `applyUpdate`. The server's rate-limit reply does the same, because its `tree` is `null`: the throw comes before `handleResponse`, so the form never gets the `_rate_limit` error.
- One `try` in `transport/websocket.ts` wraps `JSON.parse` and all of Merge, Render and Patch DOM. So every later failure is logged as `Failed to parse WebSocket message`, the rest of the update is skipped, and the server is not told. What ran before the failure stays. A failure in Render leaves the client tree changed and the page unchanged. A failure in Patch DOM can leave the page partly or fully patched, with the form lifecycle (`handleResponse`) not run.
- Message types are told apart in four ways: a `pong` field, a `type` string, field-presence tests for uploads, and "everything else is an update".

### 9. Merge

Merge applies the decoded patch to the browser's copy of the tree and reports which rows changed.

**Takes** the decoded patch (`TreeNode`) and the client tree (`TreeRenderer.treeState`, also a `TreeNode`). **Returns** the updated client tree and the row changes. Today the row changes are `TargetedRangeOp[]` inside `UpdateResult {html, changed, dom?, targetedOps?}`, which also carries the HTML that Render makes.

**Where today:** `state/tree-renderer.ts :: TreeRenderer.applyUpdate`, with `deepMergeTreeNodes` and `applyDifferentialOpsToRange`. `livetemplate-client.ts :: updateDOM` calls it.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Client tree | State | The page as a tree: every statics array received, the current slot values, each list's rows `d` and key slot `m.idKey`. | `tree-renderer.ts`, `private treeState` |
| Merge rules | Rule | Choose, for each slot in the patch, between running list ops, replacing and merging. | `applyUpdate` (root), `deepMergeTreeNodes` (nested) |
| `deepMergeTreeNodes` | Hydrator | Fills the stored node's slots with the patch's values and keeps its statics. | `tree-renderer.ts` |
| `shouldFullReplace` | Rule | Says whether a node that arrives with statics is a different node from the stored one. | `tree-renderer.ts` |
| List-op interpreter | Rule | Changes a list's rows, one op at a time. | `tree-renderer.ts :: applyDifferentialOpsToRange` |
| Key finder | Index: a lookup from a key to a row | Finds a row by `_k`, or by the slot that `rangeIdKeys` names for the list's slot path. The list-op interpreter copies the list's `m.idKey` there before it runs the ops. | `tree-renderer.ts :: rangeItemKey`, `indexOfItemKey` |
| Row changes | Value | For each changed list: its slot path, and which rows were removed, updated, inserted or moved. Today it is the raw list ops, with the row statics, the slot that holds the key, and the list itself as it is after the ops (`range`). | `types.ts :: TargetedRangeOp` |

**Rules, in order.** Today's code keeps no decision for these rules. The debug lines name paths and not rules: `Structure transition at path` for a replaced node, `[applyDiffOpsToRange] path=` for each run of the list-op interpreter, and `Applying diff ops at path` for list ops in a nested slot. A missed `r` leaves a debug line too.

*Merge rules: what Merge does with each slot the patch names.*

1. When the value is list ops: run the list-op interpreter on the list in that slot.
2. When the value is text: replace the slot's value. Today's code stores a null the same way, but no server path found writes a null slot.
3. When the value is a node and the slot holds no node: store the node as sent.
4. When the value is a node with statics and `shouldFullReplace` finds a different node: replace the stored node. It finds one in three cases. One node is a list and the other is not. The stored node holds a list below it and the new one holds none. The stored node has a slot that the new one lacks.
5. Otherwise: merge. Apply these rules to each slot the value names, and keep every stored slot it does not name. When both nodes are lists, the new `d` replaces the stored rows whole; rows are not merged one by one. The statics `s` of any node are replaced only when the patch sends them, as it does when an `{{if}}` changes to a branch with the same slots. The stored `m` is dropped whenever the patch has `d`, and the patch's `m` takes its place if it has one.

*Op rules: what each list op does, in the order the message gives them.*

1. When the op is `["r", key]`: remove the row with that key.
2. When the op is `["u", key, changes]`: merge `changes` into that row with the merge rules.
3. When the op is `["a", rows, statics?, meta?]`: add the rows at the end. Statics that come with the op become the list's row statics. `meta.idKey` becomes the list's key slot and replaces one the list already has. The server sends `meta` only when the list had no rows.
4. When the op is `["p", rows, statics?]`: add the rows at the front.
5. When the op is `["i", afterKey, row]`: put the row right after the row with `afterKey`. The server sends one row object for each `i` op. The client also takes an array of rows.
6. When the op is `["o", keys]`: put the rows in the order of `keys` and drop every row not named.
7. When a key names no row, or the op code is not one of the six: skip the op.

In the running example, "Add a todo" fires merge rule 2 for slot `1`, merge rule 1 for slot `2`, and then op rule 3. "Mark todo 2 done" fires op rule 2. Row 2's slot `2` held the text `""`, so the node `{"s":[" (done)"]}` is stored as sent (merge rule 3). "Remove all" and "Add one back" both fire merge rule 4: the `{{else}}` node replaces the list, and then a new list replaces that node.

| Promise | Checked today by | Broke before in |
|---|---|---|
| After Merge returns, the client tree is the truth, whatever happens to the page. | Go fuzz tests that drive `TreeRenderer` through `oracle-server.js`; `tests/range-siblings.test.ts`, `random updates` | none known |
| Every node in the client tree has statics, and no slot holds raw list ops. | nothing | client #8, client #9, client #20 |
| A node from another template branch replaces the stored node and never merges into it. | `tests/tree-renderer.test.ts`, `applyUpdate - range to non-range transition`, for lists only. `tests/conditional-slot-transition.test.ts` checks text to node and back, and its node to node step passes by merging | client #16, client #20, client #164 |
| Every row of a keyed list has a key that an op's key equals exactly. | nothing in Merge; `RangeDomApplier.canApplyTargeted` (stage 11) refuses to change a list in place when one of its rows has no key (reason `item without a key`) | client #18, client #193 |
| `changed: false` means Render and Patch DOM have nothing to do. | nothing. `tests/loading-lifecycle-empty-diff.test.ts` checks only that the form lifecycle still ends when `updateDOM` skips the page | client #128 |

**State:** the client tree (`treeState`). Today Merge also keeps two side tables, `rangeState` and `rangeIdKeys`: a second record of each list's rows, statics and key slot, stored by path. For a list inside a row the path is not a plain slot path: Merge writes `<list>.item.<slot>` for every row, and Render writes `<list>.<row index>.<slot>`. Only `reset` clears them.

**Not true today:**
- Three interpreters read list ops: `applyDifferentialOpsToRange` (the client tree), `applyDifferentialOperations` (during Render, on raw ops stored in a slot) and `RangeDomApplier.apply` in `state/range-dom-applier.ts` (the live rows). They disagree. For an `a` op whose rows are null the first adds a null row and the second adds nothing. For an unknown op code the first two skip the op and the third fails.
- When list ops arrive for a slot that holds no list, the raw ops are stored as the slot's value (`No existing range, store operations directly` in `applyUpdate`, and `merged[key] = value` in `deepMergeTreeNodes`). Render interprets them later.
- Merge calls Patch DOM before it merges the first slot (`rangesToUpdateInPlace`). `opts.canApplyTargeted` searches the live page, stores the rows it finds (`this.live.set(rangePath, range)`), and picks between changing the list in place and changing a `deepClone` of it. The reason it returns is dropped at `return r.ok;`, and `updateDOM` returns `void`, so only unit tests read the reason.
- Row changes are reported only for a top-level list that is changed in place (`targetedOps.push`). A nested list reports nothing. `changed` comes from comparing `JSON.stringify` output, and list ops always count as changed.
- The key slot is kept twice, in the list's `m.idKey` and in `rangeIdKeys`.
- `applyUpdate` renders even when `changed` is false. `updateDOM` skips Patch DOM only when the update also holds no statics (`!result.changed && !hasStaticsInTree(update)`).
- `shouldFullReplace` returns one boolean from several tests. A node with statics that passes none of them is merged (its final `return false`). The root is never replaced.

### 10. Render

Render fills the cached static HTML with the client tree's slot values and returns the HTML of the live region.

**Takes** the client tree (`TreeNode`) and, for each list that Patch DOM changes in place, a placeholder (`Map<string, string>`, from the list's slot path to HTML). Patch DOM's in-place rules run before Render and say which lists these are. **Returns** the HTML as a `string`.

**Where today:** `state/tree-renderer.ts :: TreeRenderer.reconstructFromTree`, with `renderValue`, `renderRangeStructure` and `renderRangeItem`. `applyUpdate` calls it as its last step. `renderState` is the public entry for a full render with no placeholders.

| Part | Kind | What it does | Where |
|---|---|---|---|
| `reconstructFromTree` | Hydrator | Writes a node's statics in order and puts slot `i` after static `i`. | `tree-renderer.ts` |
| `renderValue` | Rule | Picks how one slot value becomes HTML. | `tree-renderer.ts` |
| `renderRangeStructure` | Hydrator | Renders a list: the row statics, once for each row in `d`. | `tree-renderer.ts` |
| `renderRangeItem` | Hydrator | Fills the list's row statics with one row's slots. Patch DOM also calls it to build a single row. | `tree-renderer.ts` |
| `rangePlaceholder` | Transformer | Writes one empty row element that stands for a list whose rows Patch DOM changes in place. | `tree-renderer.ts` |
| `renderState` | Hydrator | Renders the whole client tree with no placeholders. Patch DOM calls it when it gives up on changing rows in place and morphs the whole wrapper. | `tree-renderer.ts` |
| HTML | Value | The HTML of everything inside the wrapper. | `types.ts :: UpdateResult`, field `html` |

**Rules, in order.** *Render rules: how one slot of a node becomes HTML.* Today's code keeps no decision for these rules.

1. When the node has no value for the slot: write nothing.
2. When a placeholder is registered for the slot path: write the placeholder.
3. When the value is null: write nothing.
4. When the value is a list: write the row statics, filled once for each row. An empty list writes nothing.
5. When the value is a node: fill its statics with its slots, by these rules.
6. When the value is text: write it as sent. The server has already escaped it.

In the browser the list is changed in place for "Add a todo", so rule 2 fires for slot `2` and Render writes `<h1>Today</h1><p>3 to do</p><ul><li data-lvt-targeted-skip="2"></li></ul>`. With no placeholder, as `renderState` renders, after "Mark todo 2 done" Render writes the root statics around `Today`, `3` and the list. The list writes its row statics `<li data-key="`, `">`, `` and `</li>` three times. Row 2's last slot is the node `{"s":[" (done)"]}`, which writes ` (done)`. The result is `<h1>Today</h1><p>3 to do</p><ul><li data-key="1">Write docs</li><li data-key="2">Review PR (done)</li><li data-key="3">Ship it</li></ul>`.

| Promise | Checked today by | Broke before in |
|---|---|---|
| Render is pure: the same tree gives the same HTML, and the tree is unchanged. | nothing | none known |
| The HTML covers the whole live region, with one placeholder row for each list that Patch DOM changes in place. | a check in `updateDOM` (`placeholders.has(rangePath)`); `tests/tree-renderer.test.ts`, `returns targetedOps and emits placeholder when canApplyTargeted true` | client #186, client #193 |
| Text is written as sent. | `tests/tree-renderer.test.ts`, `keeps an escaped value escaped` | client #175 |
| All rows of one list use the same row statics. | nothing | client #12, client #17 |
| The HTML equals what html/template renders for the same state. | `checkRangeSwitches` in `range_else_range_test.go` compares the client's HTML with html/template, for a few fixed list templates; Go fuzz tests compare with the HTML of the server's tree, for a fixed set of templates | core #619, core #621 |

**State:** none.

**Not true today:**
- Render writes state. `renderValue` stores every list it meets in `rangeState` and `rangeIdKeys` (`const stateKey = statePath || fieldKey || ""`).
- Render interprets list ops. When a slot holds raw ops, `renderValue` calls `applyDifferentialOperations`, which writes `this.treeState[statePath]` with the dotted slot path as one top-level field. For a nested slot path the raw ops stay in their slot, so each later render applies them again.
- Three rules print a value that Merge should never leave. An array that is not list ops is written as its elements joined (the `value.map` after the list-op test in `renderValue`). A node with slots and no statics is written as its slots joined (`Handle objects with only numeric keys`). Any other object writes nothing (`Skipping plain object value`). All three hide a broken promise.
- `renderRangeStructure` renders an `else` field for an empty list (`if (rangeNode["else"])`). No server code writes that field: `internal/build/types.go :: TreeNode.MarshalJSON` writes only the wire fields listed under [Encode](#5-encode).
- `reconstructFromTree` deletes every `<root>` and `</root>` from its output at each level (`html.replace(/<root>/g, "")`). Nothing in the core repo writes that tag.
- Render does not run as its own stage. `applyUpdate` merges and renders in one call, and Merge's loop decides the placeholders (`placeholders.set`). A list left without a placeholder means "render everything", and `updateDOM` logs that as `one or more targeted DOM ops failed`.

### 11. Patch DOM

Patch DOM changes the live page until it shows what the client tree holds, and then runs the page's hooks.

**Takes** the row changes from Merge (today the raw list ops, `TargetedRangeOp[]`), the HTML from Render (`string`, with one empty placeholder element where each in-place list's rows belong), the live wrapper (`Element`) and the message's `ResponseMetadata`. **Returns** the patched page and one Decision for each list and each fallback. Today `updateDOM` returns `void`.

**Where today:** `livetemplate-client.ts :: updateDOM`, `state/range-dom-applier.ts :: canApplyTargeted`, `apply`, `planMorph`, and `state/frame-morph.ts :: planFrames`.

In the running example, "Add a todo" and "Mark todo 2 done" carry list ops and pass every in-place rule below. For "Add a todo", Patch DOM inserts one `<li>` and morphs the `<p>` that holds the count. For "Mark todo 2 done", it morphs one `<li>`. Because "Remove all" and "Add one back" carry a node in slot 2 and no list ops, the whole wrapper is morphed.

| Part | Kind | What it does | Where |
|---|---|---|---|
| `canApplyTargeted` | Rule | Checks one list and finds its rows in the page. Answers `{ok, reason}` and remembers the rows. | `state/range-dom-applier.ts :: canApplyTargeted`, `findRows` |
| `apply` | Rule | One rule for each op (`r`, `u`, `i`, `a`, `p`, `o`): removes, morphs, inserts or moves the remembered rows. Returns `null` when an op cannot be applied. | `state/range-dom-applier.ts :: apply` |
| `renderAndParse` | Hydrator | Fills the row statics with one row from the client tree and parses the result into one element. | `state/range-dom-applier.ts :: renderAndParse`, `parseSingleRow` |
| `planMorph` | Rule | Matches the parts of the page outside the list's rows with the same parts of the HTML from Render. Returns the work to run, or nothing when a pair is not certain. | `state/range-dom-applier.ts :: planMorph`, `state/frame-morph.ts :: planFrames` |
| `morphdom` with `morphdomOptions` | Transformer | Walks the live wrapper and a detached copy parsed from the HTML, and changes the live one to match. Its callbacks are rules: `getNodeKey` pairs elements, and `onBeforeElUpdated` holds the morph rules below. `morphByKey` wraps these callbacks and adds one rule: when a key is in the live tree twice, it stops before any change and runs morphdom with keys that also say where each element is. | `livetemplate-client.ts :: updateDOM` (`const morphdomOptions`). The whole-wrapper morph and the row morph call it through `utils/repeated-keys.ts :: morphByKey`. The morph around the rows calls `morphdom` directly in `state/frame-morph.ts :: updateChildren`. |
| `hydrateRedactedTokens` | Hydrator | Fills each `[data-lvt-redact]` element from `localStorage`. | `dom/redact.ts :: hydrateRedactedTokens` |
| `hydratePreviews` | Hydrator | Points each `[data-lvt-upload-preview]` element at its local preview URL. | `upload/upload-handler.ts :: hydratePreviews` |
| `restoreFocusedElement` | Hydrator | Puts focus and the caret back on the field that `rememberFocus` saved before the morph. | `dom/focus-manager.ts :: restoreFocusedElement` |

After the three hydrators, `runRegisteredHandlers` (`attribute-registry.ts`) runs the `lvt-*` attribute handlers, `wireElements` (`state/change-auto-wirer.ts`) wires change listeners, and `handleResponse` (`state/form-lifecycle-manager.ts`) fires `lvt:done` and then `lvt:success` or `lvt:error` on the form. After a success `handleResponse` also closes an open `<dialog>` around the form. It then clears the form, unless the form has `lvt-form:preserve`.

When the message has a title, `applyServerResponse` sets `document.title` last, also when page rule 1 or 2 left the page as it is.

**Rules, in order.** In the in-place rules and the morph rules the first match wins. In the page rules, rules 1 to 3 are tried first, rules 4 to 7 apply in order to a list that got a yes, and rule 8 applies after any morph. Today in-place rules 3 to 7 return a reason string, and the caller drops it, as [Merge](#9-merge) says. Page rules 2, 4, 5 and 8 write a log line and the others leave nothing.

*In-place rules: may this list's rows be changed in place?* "No" means the rows are morphed with the rest of the page.

1. When the list is not a top-level slot that already holds a list, the row statics do not start with an HTML tag, or the message carries top-level statics: no. The same when the list's node holds an `else` field, which no server code writes, and the ops only remove rows, as many as the list has or more. A list that was empty on the first render has the row statics `[""]`, so its first rows always take the whole-wrapper morph.
2. When page rule 2 left the page unchanged on an earlier update, so the page is behind the client tree: no.
3. When the list has no structure or no statics: no. Reasons: `no range structure`, `no statics`.
4. When the row's first HTML tag has no `data-key` or `data-lvt-key`: no. Reason: `no data-key attribute on the row itself`.
5. When the list of rows is missing, a row has no key, a row is more than one element, or a row holds a list: no. Reasons: `no rows`, `item without a key`, `row of several elements`, `nested-range item`.
6. When the page does not show these rows next to each other in one place: no. A list that is alone in its element also gets a yes when the page itself added, moved or removed rows there, as long as no other element holds one of the list's keys. An empty list gets a yes only when an earlier in-place update removed its last row and the list is alone in its element. Reason: `rows not found in DOM for certain`.
7. When the rows' container, or any element from it up to the wrapper, has `lvt-ignore` or `lvt-guard`: no. Reason: `lvt-ignore or lvt-guard ancestor`.
8. When every check passes: yes. Remember the rows.

*Page rules: what happens to the page?*

1. When Merge changed nothing and the message carries no static HTML: leave the page, run `handleResponse`, stop.
2. When the focused field is an input with a `<datalist>` and the HTML holds no `data-lvt-force-update`: leave the page, mark it as behind, stop. No timer runs: the page catches up at a later update that comes when no such field has the focus.
3. When no list got a yes from the in-place rules: morph the whole wrapper.
4. When a list with a yes has no placeholder in the HTML: apply no op, render the whole client tree and morph the wrapper. This happens when the list's node holds an `else` field, which no server code writes, and its last row went through ops that are not all `r` ops.
5. When `apply` cannot apply an op: stop, render the whole client tree and morph the wrapper. Because the client tree already holds the final state, no rollback is needed.
6. When `planMorph` returns no plan: render the whole client tree and morph the wrapper.
7. When `planMorph` returns a plan: run it, so only the parts of the page outside the rows are morphed.
8. When the morph throws: render the whole client tree and morph the wrapper once more.

*Morph rules: what the morph does with an element that is in the page and in the new HTML* (`onBeforeElUpdated`). When the new element has `data-lvt-force-update`, rules 1, 2, 3, 5 and 6 do not apply.

1. When the element has `lvt-guard` and the page cancels its `lvt:before-update` event: leave the element and everything in it.
2. When the element has `lvt-ignore`: leave the element and everything in it.
3. When the element is an open popover, or the `<datalist>` of the focused input: leave the element and everything in it.
4. When the element is a text field or a `<select>` that has the focus: leave the element, its attributes too.
5. When the element is a checkbox or a radio: keep the user's pick and change the other attributes. The server's state wins when the element has `lvt-on:click`. It also wins when it differs from the last render and the user has not picked since, or an `lvt-on:change` already sent the pick.
6. When the element is any other text field and the server sent the same value as before: keep what the user typed and change the other attributes.
7. Otherwise: make the element the same as the new one. An open `<dialog>` stays open, and `lvt-ignore-attrs` keeps each attribute that the server did not send.

| Promise | Checked today by | Broke before in |
|---|---|---|
| After an update the page equals a whole render of the client tree, whichever path ran. | `tests/range-siblings.test.ts` compares the page with `renderState` after each update, with 400 seeded random sequences. It covers lists and the parts of the page outside them, in jsdom. | client #186, #193 |
| When the in-place rules say yes, the remembered rows are that list's rows and nothing else. | Runtime checks in `findRows`; `tests/range-siblings.test.ts` | client #193 |
| Nothing inside an `lvt-ignore` or `lvt-guard` element changes on either path, unless the page allows it or the server sends `data-lvt-force-update` on that element. An `lvt-ignore` element is skipped, and an `lvt-guard` element changes only when the page's guard says yes. | `tests/range-dom-applier.test.ts` (`lvt-ignore` around the rows), `tests/guard.test.ts` (a guarded element and a guarded row), `tests/range-siblings.test.ts` (`asks lvt-guard before it changes a row`) | client #193 |
| What the user typed, ticked, chose or opened survives, unless the server changed that value or sent `data-lvt-force-update`. | `tests/preserve.test.ts`, `tests/control-key.test.ts`, `tests/focus-manager.test.ts` | client #32, #81, #188 |
| `lvt-mounted` runs once for each element added and `lvt-destroyed` once for each element removed, whichever path made the change. | No test compares the paths. The row ops (`tests/range-dom-applier.test.ts`) and the morph around the rows (`tests/range-siblings.test.ts`) each have tests. The whole-wrapper morph has two tests in `tests/range-siblings.test.ts`: in one an `lvt-mounted` hook runs (`stays where a hook put it during the update`), and one checks that `lvt-destroyed` does not run for a field that moves (`does not run the destroy hook of a field that moves elsewhere`). No test counts the hooks of an element that the whole-wrapper morph adds or removes. | none known |

**State:**
- `live`: the rows of each in-place list, for one update.
- `emptied`: containers whose last row was removed in place.
- `domBehindState`: the page is behind the client tree.
- `lastFocusedElement`: the saved focus and caret.
- `lastRenderedChecked`: what the server last rendered for each checkbox and radio.
- `ownedState` and `heldAttrs`: the classes and attributes the page set itself.

**Not true today:**
- Patch DOM has its own list-op interpreter, one of the three that [Merge](#9-merge) lists. It disagrees with the one in Merge: an insert with a missing anchor is dropped in the client tree and fails in the page. Anchor: `state/range-dom-applier.ts :: apply`, `switch (opType)`; `state/tree-renderer.ts :: applyDifferentialOpsToRange`.
- The two fallback parses in `updateDOM` set `innerHTML` and skip the `DOMParser` step that client #72 added for a page with a `<script>` tag. Read, not run.
- A fallback is a `null` or an `undefined` with no reason. `planMorph` and `planFrames` return `undefined` from ten places and log nothing, and a missing placeholder logs "targeted DOM ops failed" although no op ran. Anchor: `livetemplate-client.ts :: updateDOM`, `if (!morphAroundRows)`.
- The "page is behind" mark is not reliable. `domBehindState` is cleared before the morph runs, a morph that throws twice leaves it false, and the deferred path skips `handleResponse`. Page rule 1 does not read the mark, so an update that changes nothing leaves the page behind. Anchor: `livetemplate-client.ts :: updateDOM`, `this.domBehindState = false;` before `try {`.
- Morph rule 4 ignores `data-lvt-force-update` from the server, so the server cannot change the field that has the focus. `shouldSkipUpdate` looks for the attribute on the live element, and the client removes it there after each morph. Run in jsdom. Anchor: `dom/focus-manager.ts :: shouldSkipUpdate`.
- A removed element gets different hooks on each path. `fireHookOnSubtree` runs `lvt-destroyed` on every descendant, and `discard` and morphdom run it on the removed node and its keyed descendants only. Anchor: `state/range-dom-applier.ts :: fireHookOnSubtree`; `state/frame-morph.ts :: discard`.
- For a list that is alone in its element, the remembered rows are all the children of that element (`wholeContainer`, `changedByPage`). They include rows that the page made, and they can lack rows that the page removed.
- `canApplyTargeted` reads an `sm` field of the list for in-place rules 4 and 5 (`if (rangeStructure.sm && typeof rangeStructure.sm === "object")`). No server code writes that field: `internal/build/types.go :: TreeNode.UnmarshalJSON` only skips it (`case "sm":`).

## From the page back to the server

Stages 1 to 11 carry an update from the server to the page. Two more sections cover the way back. **Events** turns what the user does into an action message. **Connection** carries every message, in both directions. They have letters and not numbers, because they do not run in the order of an update.

### A. Events

Events turns something the user does in the page into an action message, and on the server it turns that message into one call of an action method. An action method is a method of the app's controller with the form `func (c *C) Name(state S, ctx *Context) (S, error)`. Mount, OnConnect and OnDisconnect have that form too. Core calls them itself, and they are the lifecycle methods.

**Takes** a browser event (`Event`) and the live page inside the wrapper. The event carries its type, its target, and for some types a key or the clicked submit button. Events also takes one fact from [Connection](#b-connection): whether a transport is chosen. A transport is the way messages travel: the WebSocket, or HTTP posts when no socket opens. **Returns** an action message, a JSON object `{action, data, submitter?}`, handed to the Connection stage through `send`. `action` is the name, `data` holds the values, and `submitter` names the clicked submit button. It also returns one decision for each event: which rule sent, held or dropped it. Today the message is an untyped object (`const message: any = { action, data: {} }`), and no decision exists.

**Where today:** `dom/event-delegation.ts :: setupEventDelegation` and `setupWindowEventDelegation`; `livetemplate-client.ts :: parseValue` and `send`; `state/form-lifecycle-manager.ts :: setActiveSubmission`; `state/change-auto-wirer.ts :: wireElements`; `attribute-registry.ts :: registerAttribute`. The server half is `mount.go :: handleWebSocket` (the loop labelled `eventLoop:`) and `handleHTTP`, then `dispatch.go :: DispatchWithState`.

This markup has a form, a button outside a form and a row that names an action:

```html
<form name="add"><input name="text"><button>Add</button></form>
<button name="clear">Remove all</button>
<li data-key="2" data-id="2" lvt-on:click="toggle">Review PR</li>
```

| The user | Action message |
|---|---|
| types "Ship it" and presses Add | `{"action":"add","data":{"text":"Ship it"}}` |
| clicks Remove all | `{"action":"clear","data":{}}` |
| clicks the row | `{"action":"toggle","data":{"id":2}}` |

The three messages are real output of client v0.39.5, run in jsdom.

Two more words are used below. A **gate** is a rule that can hold or drop an event before a message goes out. A **pending mark** is something the client sets on the page while an action waits for its reply.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Document listeners | Listener: a function the browser calls when an event of one type reaches a node | One for each event type. Each runs the gate rules and the element rules. | `dom/event-delegation.ts :: setupEventDelegation`, `DELEGATED_EVENT_TYPES`, `delegatedEventTypes` |
| Window listeners | Listener | One for each of six event types. They serve `lvt-on:window:<type>`. | `dom/event-delegation.ts :: setupWindowEventDelegation` |
| Element rules | Rule | Find the element that names an action, and the action name. | `setupEventDelegation` (the loop `while (element && element !== currentWrapper.parentElement)`), `utils/legacy-attr.ts :: hasNoInterceptOptOut` |
| Gate rules | Rule | Say if the event sends an action now, later or never. | `setupEventDelegation`; `keyFilterMatches`; `EventDelegationContext.hasTransport` |
| Rate limiter | Rule | Holds or drops repeated events from one element. | `utils/rate-limit.ts :: throttle`, `debounce` |
| Data collector | Transformer | Reads form fields and `data-*` attributes into `data`. | `setupEventDelegation` (`const handleAction`), `extractButtonData` |
| `parseValue` | Rule | Guesses from a field's text if the value is a number, a boolean or a string. | `livetemplate-client.ts :: parseValue` |
| Redaction | Transformer | Keeps the value of a `data-lvt-redact` field in the browser and sends `{redacted: true, field}` in its place. | `dom/redact.ts :: redactActionData`, `redactFormData` |
| Pending marks | State | The lock on the form that waits, and the `lvt:pending` event. | `state/form-lifecycle-manager.ts :: setActiveSubmission`; `dom/client-owned-state.ts :: holdAttr` |
| First-load lock | State | When the wrapper has `data-lvt-loading="true"`: disables every input, textarea, select and button inside a `<form>` in the wrapper until the first message arrives. A button outside a form stays enabled. | `dom/form-disabler.ts :: FormDisabler`, called from `livetemplate-client.ts :: autoInit` |
| Change auto-wirer | Rule | Sends a `change` action when the user edits a field whose value is a slot. | `state/change-auto-wirer.ts :: wireElements`, `attachListener` |
| Attribute handlers | Value | Code from the page that handles its own `lvt-*` attribute and may send actions. | `attribute-registry.ts :: registerAttribute`, `installAttributeQueue`, `SendFn` |
| Action message | Value | `{action, data, submitter?}`. | no shared type today; `attribute-registry.ts :: SendFn`, `state/change-auto-wirer.ts :: ChangeMessage` and `event-spec.ts :: PendingEvent` each name `{action, data}` |
| Decision | Decision | Names the gate that fired, the element and the reason. | not in the code today |

**Listeners today.** `setupEventDelegation` adds one listener to `document` for each of 17 event types, in the bubble phase (`document.addEventListener(eventType, listener, false)`). The types are `click`, `submit`, `change`, `input`, `search`, `keydown`, `keyup`, `focus`, `blur`, `mouseenter`, `mouseleave` and the six drag types. `setupWindowEventDelegation` adds one listener to `window` for each of `keydown`, `keyup`, `scroll`, `resize`, `focus` and `blur`. Neither function listens in the capture phase. An event first travels down from `document` to its target (capture) and then, for most types, back up (bubble). A bubble listener on `document` never hears a type that does not bubble. Both run in `connect`, before the socket opens.

**Rules, in order.** For one event on `document`, gate rules 1 and 2 run first. Then the element rules run for each element, from the event's target up to the wrapper. Gate rules 4 to 8 run on the first element that names an action. Then come data rules 1 to 5 with the value rules, and then the mark rules. Data rule 6 runs last, after mark rule 5 and just before the hand-off. Today's code keeps no decision for any of these rules, and the reason names below do not exist yet. A gate that drops an event is a bare `return`.

*Gate rules: does this event send an action now?* The first match wins.

1. When the event is `submit` and no transport is chosen yet: leave the event to the browser, which posts the form. Reason: `no-transport`. (`hasTransport`)
2. When the event's target is outside the wrapper: send nothing. Reason: `outside-wrapper`.
3. When no element from the target up to the wrapper names an action: send nothing. Reason: `no-action`.
4. When the event is `dragenter` or `dragleave` and the pointer only moved between two parts of the element: send nothing. Reason: `drag-inside`.
5. When the event is a drag event and the action is the empty string: do the drag work and send nothing. Reason: `drag-marker`. The drag work runs for every drag event that names an action, before gates 6 to 8, also when the action is not empty. It stores the row's `data-key` at `dragstart` and calls `preventDefault` at `dragover` and `drop`.
6. When the event is `keydown` or `keyup` and the element's `lvt-key` does not match the key: skip this element and look for an action further up. Reason: `key-mismatch`. (`keyFilterMatches`)
7. When the element has `lvt-mod:throttle="N"` and it ran this action for this event type less than N ms ago: drop the event. Reason: `throttled`. (`throttle`)
8. When the element has `lvt-mod:debounce="N"` and no throttle: wait until N ms pass with no new event, then go on once. Reason: `debounced`. (`debounce`)
9. Otherwise: collect the data, set the marks and hand the message on. Reason: `sent`.

An `lvt-key` value is a key name such as `Enter`, or modifiers and a key joined by `+`, such as `Mod+Enter`. A key name alone matches only when Ctrl, Meta and Alt are up. `Mod` means Meta or Ctrl. When a value with `+` matches, the client also calls `preventDefault`. The `search` event skips gate rules 7 and 8.

*Element rules: which action does one element name?* For each element the first match wins, and the first element with an action ends the walk.

1. When the element has `lvt-on:<event type>`: the action is the attribute's value. An empty value counts as an action only when rules 2 to 4 give none. An empty `lvt-on:click` on the button of rule 2 takes the button's `name`, and an empty `lvt-on:submit` on a form takes rules 3 and 4.
2. When the event is `click` and the element is a `<button>` with a `name`, outside any form, not disabled, not `type="reset"` and without `commandfor`: the action is the button's `name`.
3. When the event is `submit` and the element is a `<form>` with `lvt-form:no-intercept`, or with the old name `lvt-no-intercept`: no action, so the browser posts the form. With `lvt-form:emit-submitter`, the client first writes the clicked button's name into a hidden `lvt-submitter` input.
4. When the event is `submit` and the element is any other `<form>`: the action is the first of these that is set: the form's `lvt-form:action`, the `name` of the clicked `<button>`, the form's `name`, and then `submit`.
5. Otherwise: the element names no action, and the walk goes on to its parent.

When a `submit` event gets an action, the client calls `preventDefault`, so the browser does not post the form.

*Data rules: what `data` holds.* Every rule that matches adds its entries, in this order.

1. When the element is a `<form>`: add one entry for each named field.
   - One checkbox with its own name sends `true` or `false`. Two or more checkboxes that share a name send the list of the ticked boxes' values.
   - A password field sends its text as typed. A file is left out. A field that shares a checkbox's name is left out. A field that shares the clicked button's name is left out. The button itself is never in the browser's form data.
   - Every other field sends its value through the value rules.
   - The clicked button then adds its `value` as `data.value` when it is not empty, and each of its `data-*` attributes except `data-key`, all through the value rules. Its `name` becomes the message's `submitter`.
2. When the event is `change`, `input` or `search` and the element is an input, a `<select>` or a `<textarea>`: add one entry. Its name is the element's `name`, or `value` when the element has none. Its value is the element's `value`, through the value rules.
3. When the element is the button of element rule 2: add its `value` as `data.value`, and each `data-*` attribute except `data-key`.
4. When the element is neither a form nor that button: add each `data-*` attribute except `data-key` and `data-lvt-id`, through the value rules. The entry's name is the attribute's name after `data-`.
5. When the event is `drop`: add `dragSourceKey`, the key stored at `dragstart`, and `dragTargetKey`, the nearest `data-key` at or above the element.
6. When the element is, or holds, a field with `data-lvt-redact`: store that field's value in `localStorage` and put `{redacted: true, field}` in its place.

*Value rules: how `parseValue` turns text into a JSON value.* The first match wins.

1. When the trimmed text is a whole number beyond 2^53 − 1 in size: send the trimmed text as a string.
2. When the trimmed text reads as a number and that number prints back as the same text: send the number. So `7` and `1.5` are numbers, and `007`, `1.0`, `.5`, `+1` and `1e3` stay strings.
3. When the text is exactly `true` or `false`: send the boolean.
4. Otherwise: send the text as it is.

*Mark rules: what the client sets before the hand-off.* Only a `submit` event on a `<form>` sets marks. All the rules that match run, in this order.

1. When the clicked button has `lvt-form:disable-with`: disable the button and show the attribute's text as its label.
2. When another form already waits for a reply: unlock that form first. Only one form waits at a time. (`setActiveSubmission`, `restoreFormState`)
3. Always: set `aria-busy="true"` on the form, disable its first `<fieldset>`, and remember the form as the one that waits.
4. When the form holds an `<input type="file" lvt-upload>`: start that field's waiting uploads. (`triggerPendingUploads`)
5. Always: dispatch `lvt:pending` on the form, with the message as its `detail`.
6. When the form holds a chosen file in a file input without `lvt-upload`: post the form as `multipart/form-data` with the fields `lvt-action` and `lvt-submitter`. Otherwise: hand the message to `send`.
7. When element rule 4 named the action, the form has `method="dialog"` inside a `<dialog>`, and the message went to `send`: close the dialog after the hand-off.

The client holds the `disabled` and `aria-busy` attributes, so a morph that lands before the reply leaves them on (`holdAttr`). [Patch DOM](#11-patch-dom) clears the marks when it calls `handleResponse`. A dropped socket clears them too (`lvt:disconnected`).

Two parts of the client listen for `lvt:pending` on `document`, in the capture phase. The first runs the `lvt-el:…:on:pending` attributes, and those that name the message's action (`dom/reactive-attributes.ts :: setupReactiveAttributeListeners`). The second is the per-action loading bar. When the wrapper or `<body>` has `data-lvt-loading-debounce-ms="N"`, each `lvt:pending` adds one to a count. The bar shows when the count is still above zero N ms later, and each `lvt:updated` takes one off (`dom/loading-indicator.ts :: enablePerActionIndicator`).

*Window rules: what a window listener does.* The listener visits each element in the wrapper that has a non-empty `lvt-on:window:<type>`, in page order. Every element that passes sends its own message.

1. When the event is `keydown` or `keyup` and the element's `lvt-key` does not match: skip the element.
2. When the event is `keydown` or `keyup`, the element has `lvt-mod:skip-when-typing`, and the focus is in a text field, a `<select>` or editable text: skip the element. (`isEditableTarget`, `deepActiveElement`)
3. Otherwise: put the element's `data-*` attributes in `data`, apply throttle or debounce, and hand the message to `send`.

*Auto-wire rules: what the change auto-wirer does.* It works only when `meta.capabilities` in a server message lists `change`. A capability is a feature that the server tells the client it has. Core lists `change` when the controller has a `Change` method. `wireElements` then runs after each patch.

1. When a field name has a value that is a slot, or the field is a named `<select>`: add a listener to every element with that name, unless rule 2 or 3 matches. The bound-field scan of [Decode](#8-decode) finds the fields.
2. When the element has `lvt-input` or `lvt-change`, or its form has `lvt-change` or `lvt-form:no-intercept`: leave it.
3. When the element is a `<button>` or an input of type `hidden`, `submit` or `button`: leave it.
4. When the listener fires: wait 300 ms, or the number in the element's `lvt-debounce`, then send `{"action":"change","data":{"<name>":<value>}}`.

A field found through its `value` or its text listens for `input`. A checkbox or radio found through its `checked` attribute listens for `change`, and so does a `<select>`. Such a checkbox sends `true` or `false`. Every other field sends its text as typed, without the value rules.

**Custom attribute handlers.** A page script registers a handler with `registerAttribute`, or pushes it on `window.lvtAttributes` before the client loads (`installAttributeQueue`). A declarative handler names one attribute and gets a call for each element that has it. A low-level handler gets one `setup` call for the whole wrapper. A handler that sets `needsServerChannel` gets the client's `send`: as `ctx.send` in the first kind, and as `send` in the second kind's `setup`. Its message goes to the Connection stage as it is. A handler can also list event types in `delegatedEvents`. The document listeners then hear those types, so `lvt-on:<type>` names an action for a custom event.

**Server half.** Core reads the message, picks the method and calls it.

**Takes** the message bytes: a WebSocket text frame, or the body of an HTTP POST as JSON, as a URL-encoded form or as a multipart form. **Returns** the session's state after the call, the field errors and the pending flag. [Data](#2-data) takes all three.

**Where today:** `internal/send/message.go :: ParseActionFromWebSocket` and `ParseActionFromHTTP`; `action.go :: applyDefaultAction` and `resolveSubmitButton`; `mount.go :: dispatchFromClient` and `guardAction`; `dispatch.go :: DispatchWithState`; `action.go :: Bind` and `bind_coerce.go :: coerceForBind`.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Message reader | Transformer | Turns the bytes into `ActionMessage {Action, Submitter, Data}`. A JSON number becomes a `float64`. | `internal/send/message.go :: ParseActionFromWebSocket`, `ParseActionFromHTTP`, `parseURLEncodedForm`, `parseMultipartForm` |
| Message rules | Rule | Sort a WebSocket message into refused, ping, upload, navigate or action. | `mount.go :: handleWebSocket` |
| Name rules | Rule | Pick the method for an action name. | `action.go :: applyDefaultAction`; `dispatch.go :: methodNameToActions`, `buildMethodCacheNewSignature` |
| Action guard | Rule | The app's own check, run before each action a client sends. | `mount.go :: dispatchFromClient`, `guardAction`; set with `WithActionGuard` |
| Call | Transformer | Calls `Method(state, ctx)` and returns the new state and an error. | `dispatch.go :: DispatchWithState` |
| Typed reads | Transformer | Give a method the values of `data` as Go types. | `action.go :: Bind`, `GetStringOk`, `GetIntOk`, `GetFloatOk`, `GetBoolOk`; `bind_coerce.go :: coerceForBind` |
| Method table | State | For each controller and state type, the action names and their methods. It is a cache. | `dispatch.go :: methodCacheNewSignature` |

*Message rules: what the server does with one WebSocket message.* The first match wins.

1. When the connection sent more messages than its rate limit allows: reply with `success: false` and the error `_rate_limit`, and run nothing. The default is 10 messages a second with a burst of 20.
2. When the bytes are not a JSON message: log `Failed to parse message` and drop them.
3. When the action is `__ping__`: reply `{"pong":true}` and stop.
4. When the action is `upload_start`, `upload_chunk`, `upload_complete` or `cancel_upload`: hand the message to the upload code and stop. (`handleUploadAction`)
5. When the action is `__navigate__`: run Mount again with `data` as the query values. (`remount`)
6. Otherwise: apply the name rules and the run rules.

*Name rules: which method an action name reaches.*

1. When the message has no action and has a submitter: the action is the submitter. (`resolveSubmitterFallback`)
2. When the action is still empty: the action is `submit`. (`applyDefaultAction`)
3. When the controller has a method with the action signature whose name fits: that method is the action's method. `SaveDraft` fits `saveDraft`, `save_draft`, `save-draft` and `SaveDraft`. `Mount`, `OnConnect` and `OnDisconnect` never fit.
4. Otherwise: no method. `DispatchWithState` returns `ErrMethodNotFound`.

*Run rules: what one action leaves for Data.* The first match wins. The server clears the field errors before each action.

1. When an action guard is set, the controller has the method, and the guard returns an error: do not call the method, keep the state, and store the error under `_general`.
2. When no method fits: keep the state and store no error.
3. When the method returns a `FieldError`, a `MultiError`, or an error that wraps a map from field name to error: keep the state and store one error for each field (`findFieldErrorMap`). A `FieldError` wrapped in another error goes to rule 4.
4. When the method returns any other error: keep the state and store the error under `_general`.
5. Otherwise: the returned state becomes the session's state.

On a WebSocket and on an HTTP JSON post the server then renders (`renderUpdateTree`), and [Data](#2-data) begins. A plain form post gets a redirect, or the full page when there are errors.

An action that `Publish` or `TriggerAction` starts skips the message rules and run rule 1. When its method returns an error, the server keeps the state, stores no error and sends nothing (`mount.go :: handleDispatchedAction`).

*Read rules: how a method reads `data`.* They exist because one field arrives as different JSON types: a number or a string from the client's value rules, and always a string from a plain form post.

1. When the method calls `ctx.Bind(&v)`: convert each value to the type of the Go field it lands in. A string becomes a number or a bool, a number or a bool becomes a string, and an empty string for a number or bool field counts as absent.
2. When it calls `ctx.GetInt`, which reads through `GetIntOk`: accept a whole number or a string of digits, and refuse `1.7`. A refused value reads as 0.
3. When it calls `GetBoolOk`: accept a boolean, a number, and the strings `true`, `1`, `on`, `false`, `0` and `off`.
4. When it calls `ctx.GetString`, which reads through `GetStringOk`: accept a string, and give a number back as the text the user typed (`formatNumber`). A boolean is refused, so the typed text `true` reads as the empty string.

`GetIntOk` and the other `Ok` getters are methods of `ActionData`. The `Context` has `Bind`, `GetString`, `GetInt`, `GetFloat`, `GetBool`, `Has` and `Get`.

| Promise | Checked today by | Broke before in |
|---|---|---|
| One event sends at most one action, from the nearest element that names one. | `tests/event-delegation.test.ts`, `lvt-on:click takes priority over orphan button name` and `button inside form routes through form submit, not orphan path`. No test has two nested elements that each name an action. Nothing checks the document and window listeners together, and both send for one key press. | none known |
| A key binding fires for the keys it names, and never for a browser shortcut such as Ctrl+C. | `tests/event-delegation.test.ts`, `keyFilterMatches (lvt-key)` and `window keydown skip-when-typing guard`. No client unit test uses `lvt-on:keydown` or `lvt-on:keyup` without `window:`. | client commit 117b4fc (v0.18.2) |
| `data` holds what each field shows when the action goes out. | `tests/event-delegation.test.ts`, `sends array of values for multiple same-name checkboxes` and `preserves password field values as strings (not parsed to numbers)`; `tests/parse-value.test.ts`. No client unit test uses `lvt-on:input`, `lvt-on:search` or `lvt-mod:debounce` on an element, or sends a `change` event to an `lvt-on:change` element. | client #13, #19, #78, client commits 3d5b5e9 and 58cf0c2 |
| A method reads a field the same way on every transport. | core `TestGetBoolOk_TransportParity`, `TestBind_WebSocketFormFrames`, `TestBind_PlainFormPost`. They check the server's reads. Nothing checks what the client sends against them. | core #531, #580 |
| An action made before the transport is chosen is not lost. | `tests/attribute-client-lifecycle.test.ts`, `queues a built-in lvt-on:click made while the socket is connecting` and `leaves a form submit to the browser until the first transport is chosen` | client #168, #169 |
| A form that waits for its reply stays locked until the reply, and is unlocked after it. | `tests/submit-lock-morph.test.ts`; `tests/form-lifecycle-manager.test.ts`, `unlocks a form that has a button named reset` | client #182, #183 |
| Every action that goes out sets a pending mark, and its own reply clears it. | nothing. No test checks that the listener dispatches `lvt:pending`. | none known |
| An action name reaches one method or none, and never a lifecycle method. | core `TestMethodNameToActions`, `TestLifecycleMethodsAreNotActions`, `TestResolveSubmitButton` | core #590, #609 |
| The action guard runs before every action a client sends. | core `TestActionGuard_WebSocket`, `TestActionGuard_HTTPPost`, `TestActionGuard_UploadStart` | none known |
| One message gives the same call on a WebSocket and on HTTP. | nothing | none known |

**State:**
- The listeners: one function for each event type, kept as a property of `document` (`__lvt_delegated_<type>_<wrapper id>`) or of `window` (`__lvt_window_<type>_<wrapper id>`).
- The rate limiter's timers: `rateLimitedHandlers`, a `WeakMap` from an element to its limited functions, and a `__lvt_callback_<type>:<action>` property on the element.
- On a form, between the element rules and the data rules: the properties `__lvtSubmitter` and `__lvtCloseDialog`.
- The form that waits: `activeForm`, `activeControls`, `activeButton` and `originalButtonText` in `FormLifecycleManager`.
- The loading bar's count and timer: `pendingCount` and `actionTimer` in `LoadingIndicator`.
- The auto-wirer's listeners: `wiredElements`, `elementCleanups` and `enabled`.
- The registered handlers and the elements each one tracks: `registry` and `tracked` in `attribute-registry.ts`.
- On the server: the method table, for the life of the process, and one rate limiter for each WebSocket connection.

**Not true today:**
- One closure of 545 lines holds the gate rules, the element rules, the data rules, the mark rules and the hand-off (`setupEventDelegation`, `const listener = (e: Event) =>`). Side effects sit between the gates: `preventDefault`, the drag work, and two properties written on the form element.
- Four of the 17 event types can never send. `focus`, `blur`, `mouseenter` and `mouseleave` do not bubble, and the listener is on `document` in the bubble phase. `NON_BUBBLING` names the four, but only `setupDOMEventTriggerDelegation` reads it, for `lvt-el:` attributes. `mouseover` has no listener. lvt's `tooltip`, `rating` and `tagsinput` templates use these five names on 8 lines.
- The window listener repeats the document listener: the key gate, the `data-*` loop and the rate limiter are written twice. The two copies differ. `lvt-mod:skip-when-typing` works only on a window binding. A throttled or debounced window binding keeps the message of its first event and sends that one every time (`throttle(handleAction, limit)`, `debounce(handleAction, wait)`). A window binding redacts nothing.
- Data rule 2 is written three times, for `HTMLInputElement`, `HTMLSelectElement` and `HTMLTextAreaElement`. The three bodies are the same.
- The `data-*` loop is written three times, and one copy differs: `extractButtonData` leaves out `data-key` only.
- The value rules guess a fact that the server could state. The Go field's type says if `90210` is a number or a ZIP code, and `Bind` already converts by that type. Core carries `formatNumber`, `GetStringOk` and `coerceForBind` to undo the guess, and one app wrote its own helpers for it.
- The value rules send `null` for the text `Infinity`. `parseFloat` reads it as a number, it prints back as the same text, and JSON has no such number.
- `lvt-on:change` on a checkbox sends the box's `value`, which is `on` by default, both when the user ticks it and when the user clears it. Only a form submit and the change auto-wirer read `checked`.
- Fields that share a name send only the last value. This holds for a `<select multiple>` and for two text inputs with one name (`message.data[key] =` inside `formData.forEach`). A plain form post gives the server a list for the same form (`parseURLEncodedForm`).
- The clicked button's `value` overwrites a form field named `value`, and its `data-*` attributes overwrite fields with the same names.
- A form with `lvt-on:submit` skips element rules 3 and 4. So `lvt-form:no-intercept` is ignored on it, and the message carries no `submitter`, no button `value` and no button `data-*`. Core's comment on `Context.Submitter` says the client sends the submitter in that case.
- Only a form submit sets pending marks. A click, a `change` or `input` action, a window binding, the auto-wirer and an attribute handler set none. `event-spec.ts` says `lvt:pending` is dispatched on the element that started an action.
- The marks are not tied to their reply. `handleResponse` does not read `meta.action`, so the next message with `meta` unlocks the form that waits, and a server push carries `meta` with `success: true`. The loading bar counts up on a form submit only and down on every `lvt:updated`.
- Events picks a transport in one case. A form with a chosen file goes out through `sendHTTPMultipart` even when the socket is open, and never through `send`.
- The first-load lock and gate rule 1 cover the same moment. The lock, when `data-lvt-loading="true"` is set, disables the controls until the first message. Gate rule 1 leaves a submit to the browser until a transport is chosen.
- The change auto-wirer is a second event path. It adds a listener to each element and runs none of the gates. It reads `lvt-debounce`, while core's guide `docs/guides/progressive-complexity.md` shows `lvt-mod:debounce` for the same field. It skips `lvt-input` and `lvt-change`, two names that `lvt-on:` replaced, so a field with `lvt-on:input` is wired too and sends two actions. It redacts nothing.
- An attribute handler's message passes no gate, sets no mark and is not redacted. `send` returns nothing, so a handler cannot wait for the reply to its action. A handler cannot tell the document listener that an event is its own.
- No timer is cancelled. `throttle` and `debounce` return no handle, so a held action still reaches `send` after `disconnect`. The window listeners are replaced at the next `connect` with the same wrapper id and never removed. After a navigation that changes the wrapper id, the old and the new listener both run.
- The server's rules exist twice, in `handleWebSocket` and in `handleHTTP`, and they differ. An empty action becomes `submit` on a WebSocket and stays empty in an HTTP JSON post. HTTP adds the URL's query values to `data` (`send.MergeData`). A form post picks the clicked button from the form's empty fields (`resolveSubmitButton`). Only a WebSocket has a rate limit. A guard error that is `ErrNotFound` answers 404 on HTTP.
- An action with no method is silent. The server stores no error and writes no log, and the reply says `success: true` (`if !errors.Is(actionErr, ErrMethodNotFound)`). So a wrong name in `lvt-on:click` runs nothing, and a form's `lvt:success` fires.
- The client's rate limiter and the server's rate limit know nothing of each other. [Decode](#8-decode) says what happens to the server's `_rate_limit` reply.
- `lvt:pending` is dispatched before the redaction runs, so a listener reads the raw value of a `data-lvt-redact` field in the event's `detail` (`const handleAction`).
- A render that fails on a WebSocket sends no reply, so a waiting form stays locked until the next message or a disconnect (`mount.go :: handleWebSocket`). Read, not run.

### B. Connection

Connection carries every message between the browser and the server, in both directions, and holds the one state that says which transport carries a message now. A transport is the channel for messages: one WebSocket, or one HTTP request for each message.

**Takes** in the browser: the wrapper (`Element`) with the attributes the server wrote, outgoing messages from the Events stage (`{action, data}`, typed `any` today) and events. The events are socket open, close and message, timers, `visibilitychange`, `pageshow`, `online`, link clicks and `popstate`. On the server it takes an `*http.Request`: a probe (the HEAD request that asks if the handler takes WebSocket), a page load, an action or a WebSocket upgrade. **Returns** in the browser: message text for [Decode](#8-decode) from either transport, each outgoing message to the server once, and one Decision for each change of state. On the server it returns the first page as HTML, or a registered `*session.Connection` whose first tree is in the queue of [Send](#7-send). Today no single value holds the state, and no Decision exists.

**Where today:** in the browser, `livetemplate-client.ts :: autoInit`, `connect`, `send`, `performVisibilityReconnect` and `disconnect`; `transport/websocket.ts :: WebSocketManager.connect`; `dom/link-interceptor.ts :: navigate`, then `livetemplate-client.ts :: handleNavigationResponse`. On the server, `mount.go :: ServeHTTP`, `handleHTTP` and `handleWebSocket`; `internal/session/registry.go :: Register`. Files that end in `.ts` are in the client, and files that end in `.go` are in core.

| Part | Kind | What it does | Where |
|---|---|---|---|
| Connection state | State | One value with six named states. It says where a message goes now. | Not one value today. Five fields and the socket's `readyState` spell it, as the state table below shows. A sixth, `isInitialized`, marks the first message. |
| Wrapper attributes | Value | What the client knows before it connects. The server writes `data-lvt-id` and, unless loading is turned off, `data-lvt-loading="true"`. The page author may add `data-lvt-heartbeat-ms`, `data-lvt-loading-debounce-ms` and `data-lvt-debug`, on the wrapper or on `<body>`. | `template.go :: parseInternal`, `internal/build/wrapper.go :: InjectWrapperDiv`; read in `livetemplate-client.ts :: autoInit` |
| First-load lock | Rule | Shows the loading bar and disables every input, textarea, select and button inside a form in the wrapper, from the start of the script until the first message. It runs when the wrapper has `data-lvt-loading="true"`. | `autoInit`, `dom/loading-indicator.ts :: show`, `dom/form-disabler.ts :: disable`; released in `livetemplate-client.ts :: handleWebSocketPayload` |
| Transport choice | Rule | Picks WebSocket or HTTP and gives the reason. | `transport/websocket.ts :: WebSocketManager.connect`, `checkWebSocketAvailability`, `fetchInitialState` |
| Early queue | State | Holds the messages sent while a transport is being chosen. They leave in order once the choice is made. | `livetemplate-client.ts`, field `pendingSends`; `flushPendingSends` |
| Sender | Rule | Hands one outgoing message to the early queue, the socket or an HTTP POST. | `livetemplate-client.ts :: send` |
| HTTP post | Transformer | Writes one message as a POST to the page's own address, and reads the reply body as a message. | `sendHTTP`, `doSendHTTPMultipart`; for uploads `postUploadMultipart`, `postUploadStartHTTP`, `postUploadCompleteHTTP` |
| Reply entry | Transformer | Gives each reply to Decode, whichever transport brought it. | `handleWebSocketPayload` for a frame and for the first tree in HTTP mode; `applyServerResponse` for four HTTP replies |
| Heartbeat | Rule | Sends a ping on a timer and treats a late pong as a dead socket. | `startHeartbeat`, `heartbeatTick`, `onPong`, `onHeartbeatDead`, `stopHeartbeat` |
| Return triggers | Rule | Decide when a tab or a network that comes back starts a reconnect. | `setupVisibilityReconnect`, `scheduleVisibilityReconnect`, `teardownVisibilityReconnect` |
| Reconnect | Rule | Closes the socket, forgets the client tree, chooses a transport again and counts the failures. | `performVisibilityReconnect`, `resetSessionState`, `markWSLost`, `clearWSLost` |
| Link rules | Rule | Decide what a click on a link does: leave it to the browser, send `__navigate__`, or fetch the page. | `dom/link-interceptor.ts :: setup`, `shouldSkip`, `navigate`; `livetemplate-client.ts :: sendNavigate` |
| Page swap | Rule | Puts a fetched page into the wrapper and connects to that page's handler. | `livetemplate-client.ts :: handleNavigationResponse`, `stylesheetsDiffer`, `performFullNavigation` |
| Upload path | Rule | Picks a transport for each file from the upload mode the server names: socket chunks, a multipart POST or a PUT to a signed URL. This page goes no further into uploads. | `upload/upload-handler.ts :: dispatchUpload` |
| Loading bar | State | The bar of the first-load lock. When the page sets `data-lvt-loading-debounce-ms`, the bar also shows while an action waits: it counts `lvt:pending` up and `lvt:updated` down. | `dom/loading-indicator.ts :: show`, `hide`, `enablePerActionIndicator` |
| Teardown | Rule | Undoes what connect set up and returns to `idle`. | `livetemplate-client.ts :: disconnect` |
| Transition | Decision | Names the state left, the event and the state entered. | Not in the code today. Three events (`lvt:connected`, `lvt:disconnected`, `lvt:reconnected`) and log lines stand in for it. |
| WebSocket header | Value | Tells the probe whether this handler takes WebSocket upgrades. The server writes `X-LiveTemplate-WebSocket` on every HTTP response. The upgrade handshake does not carry it. | `mount.go :: ServeHTTP` |
| Session | State | Who sent the request and which session group it belongs to. A session group is the set of requests that share stored state: by default all tabs of one browser. An anonymous group travels in the `livetemplate-id` cookie. A signed-in user's group comes from the identity. | `mount.go :: handleHTTP` and `handleWebSocket` (`Authenticator.Identify`, `GetSessionGroup`), `setCookieIfNew` |
| HTTP handler | Rule | Answers a probe with headers only, a GET with the first page or the first tree, and a POST with an action reply. Mount is the controller method that loads the state for a request. It runs before the page and before each action. OnConnect is the controller method that runs once for each new WebSocket connection. | `mount.go :: handleHTTP` |
| Connection set-up | Rule | Turns an upgrade request into a registered connection with its own template copy, its state and its first tree. | `mount.go :: handleWebSocket` |
| Registry | State | Every open connection, found by session group, by user and by topic. Registering makes the connection's send queue and starts its write pump. | `internal/session/registry.go :: Register`, `Unregister` |
| Parked messages | State | The flash messages and field errors that an HTTP response showed. They wait up to 10 seconds for the page's connect, so the first tree shows them too. | `mount.go :: parkPendingMessages`, `takePendingMessages` |
| Read pump and event loop | Rule | Read one frame at a time and run it: a ping, an upload message, `__navigate__` or an action. | `mount.go :: handleWebSocket` (`readChan`, `eventLoop:`) |

**The connection state.** The client is in one of six states. The state names are this page's own: no code uses them today.

| State | Meaning | Where a message goes | Today's fields |
|---|---|---|---|
| `idle` | Not connected: before `connect()` and after `disconnect()`. | Nowhere. The message is refused with `No transport available`. | `transportChosen` false, `pendingSends` null |
| `connecting` | A transport is being chosen. | Into the early queue. | `pendingSends` holds an array |
| `live` | The socket is open. | Over the socket. | `transportChosen` true, `useHTTP` false, socket `readyState` 1 |
| `http` | The server has no WebSocket, or the first socket did not open. | As an HTTP POST. | `useHTTP` true, `wsRetryFailures` 0 |
| `lost` | The server has WebSocket and the socket is down. The client retries. | As an HTTP POST. | `useHTTP` true, `wsRetryFailures` above 0 |
| `reconnecting` | A reconnect is in flight. | Into the early queue. Today no queue is open here: see **Not true today**. | `reconnecting` true |

A sixth field, `isInitialized`, says whether the first message of this connection has arrived. [Decode](#8-decode) lists it.

| From | Event | To | What runs |
|---|---|---|---|
| `idle` | `connect()` is called by `autoInit`, by the app or by the page swap | `connecting` | `connect` finds the wrapper and drops an old socket. It arms the `document` and `window` listeners of the Events stage and opens the early queue. Then it runs the page's attribute handlers (`attachRegistryRoot`) and starts the transport choice. |
| `connecting` | The socket opens | `live` | `onConnected`: remove `error` and `success` from the address, dispatch `lvt:connected`, start the heartbeat. Then `connect` makes 14 more set-up calls and sends the early queue. |
| `connecting` | The server has no WebSocket, or the socket does not open | `http` | `fetchInitialState` gets the first tree with a GET, and Decode takes it. Then the same 14 set-up calls and the early queue. |
| `connecting` | `connect()` throws | `idle` | The early queue is dropped with the warning `connect() failed; dropping N message(s) sent before it finished`. |
| `live` | The tab returns after 3 seconds or more. The page returns from the back-forward cache. A pong is late. A heartbeat tick finds the socket not open. | `reconnecting` | `performVisibilityReconnect` closes the socket. That dispatches `lvt:disconnected` unless the close already did. Then `resetSessionState` runs, then the transport choice. |
| `lost` | A heartbeat tick comes at or after the retry time. The tab returns. The page returns from the back-forward cache. The network returns (`online`). | `reconnecting` | The same. |
| `reconnecting` | The socket opens | `live` | `onConnected` as above, clear the failure count, dispatch `lvt:reconnected`. The server's first message then brings the whole tree. |
| `reconnecting` | The socket does not open | `lost` | Get the first tree with a GET, count one failure, set the retry time, dispatch `lvt:reconnected`. |
| `reconnecting` | The server has no WebSocket | `http` | Get the first tree with a GET, dispatch `lvt:reconnected`. |
| `live` | A click on a link to the same path with another query | `live` | `sendNavigate`: one `__navigate__` message. The server runs Mount again on the same connection. |
| `live`, `http`, `lost` | A click on a link to another path, once its page is fetched | `connecting` | `handleNavigationResponse`: `disconnect`, put the fetched page in the wrapper, `connect`. |
| any | `disconnect()` | `idle` | Drop the early queue, close the socket, stop the heartbeat and the return triggers, tear down the attribute handlers, run `resetSessionState`. |

`resetSessionState` forgets what belongs to one connection: the client tree, the in-place row state, the saved focus, the scroll observers, the bound fields and a waiting form's lock. It also hides the loading bar, enables the form controls and clears `isInitialized`.

On the server a reconnect is a new connection. Mount and OnConnect run again. A state field tagged `lvt:"persist"` is stored for the session group and comes back. Every other field starts fresh.

**Rules, in order.** Today's code keeps no decision for these rules. The transport rules return a reason, `unavailable` or `failed`, and only `performVisibilityReconnect` reads it. The other rules write log lines.

*Transport rules: WebSocket or HTTP.* They run at every connect and every reconnect (`WebSocketManager.connect`).

1. When a HEAD request to the page's address answers with the header `X-LiveTemplate-WebSocket` and a value other than `enabled`: use HTTP, with the reason `unavailable`.
2. When that request fails, or the answer has no such header: go on as if the server has WebSocket.
3. When the socket opens: use WebSocket. The socket's address is the live URL. That is the page's own path and query, kept up to date by `sendNavigate` and the page swap. The `wsUrl` option replaces it.
4. When the socket closes or errors before it opens, or 10 seconds pass: use HTTP, with the reason `failed`. The log line is `WebSocket open failed, falling back to HTTP`.

Under rules 1 and 4 the client gets the first tree with a GET that asks for JSON (`fetchInitialState`).

*Send rules: where one message goes* (`send`).

1. When the early queue is open: add the message to it.
2. When the state is `http` or `lost`: POST the message as JSON and give the reply to Decode.
3. When the socket is open: write the message as one text frame.
4. When a socket exists and is not open: POST the message, with the warning `WebSocket not ready (state: N), using HTTP fallback`.
5. Otherwise: drop the message, with the error `No transport available`.

Two senders do not use these rules. A form with a chosen file in a file input without `lvt-upload` goes as one multipart POST, whatever the transport (`sendHTTPMultipart`). An upload takes the upload path. The Events stage says when a form submit stays with the browser.

*Heartbeat rules: what one tick does* (`heartbeatTick`). A tick comes every 20 seconds. The timer starts when a socket first opens, so a client that starts in `http` has no ticks. `data-lvt-heartbeat-ms` sets another interval of 1000 or more, and `0` turns the heartbeat off.

1. When a reconnect is in flight, or the tab is hidden: do nothing.
2. When the state is `lost`: reconnect if the retry time has come. After the first failure the next tick retries. After failure n the wait is the interval times 2^(n-1), at most 5 minutes.
3. When the state is `http`: do nothing.
4. When no socket exists: do nothing.
5. When the socket is not open: reconnect, with the reason `socket not open`.
6. When the last ping still waits for its pong: do nothing.
7. Otherwise: write `{"action":"__ping__"}` to the socket and wait for `{"pong":true}`. The wait is half the interval, and at least 2 seconds. A write that throws reconnects with the reason `ping send threw`. A late pong reconnects with the reason `pong timeout`.

*Return rules: when a return starts a reconnect* (`setupVisibilityReconnect`).

1. When the tab hides and the socket is open: note the time.
2. When the tab shows and the state is `lost`: reconnect.
3. When the tab shows and no time was noted, or less than 3 seconds passed: do nothing.
4. When the tab shows after 3 seconds or more: reconnect, also when the socket still reports open. A phone can leave a socket that reports open and carries nothing.
5. When the page returns from the back-forward cache (`pageshow` with `persisted`): reconnect.
6. When the network returns (`online`) and the state is `lost`: reconnect.

Each of these reconnects starts 500 ms later (`scheduleVisibilityReconnect`). It starts only when the state is `lost`, or when a socket exists and the state is not `http`.

*Link rules: what a click on a link does* (`setup`, then `navigate`).

1. When the click is not on a link inside the wrapper: ignore it.
2. When the link goes to another origin, has a `target` other than `_self`, has `download` or `lvt-nav:no-intercept`, or is not http or https: leave it to the browser (`shouldSkip`).
3. When the link has the page's own path and query and a fragment: open the element the fragment names if the hash-link code knows it (`isHashLinkTarget`), and stop.
4. When the path and the query equal the current ones: stop.
5. When only the query differs, the click is a link click and the state is `live`: send `__navigate__` with the query as its data, then push the address to the history.
6. Otherwise: fetch the page as HTML. A failed fetch, or an answer that is not 2xx, loads the address in full. A good answer pushes the final address, after any redirect, and goes to the page-swap rules. For back and forward the browser already shows the address, so nothing is pushed.

Back and forward (`popstate`) enter at rule 4 and never take rule 5. Rules 4, 5 and 6 abort a fetch that is still in flight.

*Page-swap rules: what a fetched page becomes* (`handleNavigationResponse`). With no live wrapper the rules do nothing. The page title is set first.

1. When the fetched page and the current page name different stylesheets: load the address in full. The log line starts `Cross-app navigation detected`.
2. When the fetched page has a wrapper with an empty `data-lvt-id`: reload.
3. When the fetched page has a wrapper: disconnect, take its id and its content into the live wrapper, scroll to the top, set the live URL to the address, and connect. A connect that fails reloads the page.
4. Otherwise: disconnect and put the content of the fetched `<body>` in the wrapper. The state stays `idle`.

*Server set-up rules: from upgrade request to first tree* (`handleWebSocket`). Each failure ends the request.

1. When the server is shutting down: answer 503.
2. When `Identify` fails: answer 401. When `GetSessionGroup` fails: answer 500.
3. When the connection limit is reached: answer 503, `Service at capacity, please try again later`.
4. Upgrade the request, with the session cookie in the handshake.
5. Copy the template (`Clone`), so that this connection has its own empty record.
6. When the session group has stored `lvt:"persist"` fields: start from them and call the connect a reconnect. Otherwise start from fresh state.
7. Register the connection. Every later exit unregisters it and closes the socket.
8. Take the messages that an HTTP response parked for this session group.
9. Run Mount with the query of the upgrade request. When Mount fails on a denied topic: send `{"type":"error","code":"topic_forbidden","topic":"..."}` and go on. When it fails for another reason: close.
10. Run OnConnect. An error is logged and the set-up goes on.
11. Build the first tree, add the metadata (`success`, `errors`, `capabilities`, `attributes`) and hand the bytes to Send. This is where [Send](#7-send) takes over.
12. Start the read pump and the event loop.

*Server message rules: what the event loop does with one frame.*

1. When the read fails: leave the loop. The connection is unregistered.
2. When the connection is over its rate limit: send a reply with no tree and the error `_rate_limit`.
3. When the frame does not parse: log `Failed to parse message` and go on.
4. When the action is `__ping__`: send `{"pong":true}`.
5. When the action is an upload message: hand it to the upload code.
6. When the action is `__navigate__`: run Mount again with the message's data.
7. Otherwise: run the action, as the Events stage describes.

After rules 6 and 7 the loop renders, and the reply carries the action's name in `meta.action`.

| Promise | Checked today by | Broke before in |
|---|---|---|
| A message sent in any state reaches the server once, or is refused with a reason. | `tests/attribute-client-lifecycle.test.ts`, the block `before the transport is chosen`, for the first connect only | client #168, client #169; tinkerdown #412 (open) |
| A reply gets the same steps on every transport. | nothing. `tests/live-title.test.ts`, `sets the title from an action's HTTP response too`, checks the title only | none known |
| A dead or silent socket is found and replaced without a reload. | `tests/heartbeat.test.ts`, the block `Liveness heartbeat`; `tests/visibility-reconnect.test.ts`; `ping_test.go :: TestPingActionRepliesPong` | client #99, client #142 |
| `http` is a state the client leaves when the server has WebSocket. | `tests/heartbeat.test.ts`, the block `Lost-socket recovery (#160)`. It is false after a failed first connect, which `keeps a first-connect failure in HTTP mode without retrying` pins. | client #160 |
| After a reconnect, everything that connect armed is armed. | nothing. `tests/visibility-reconnect.test.ts` checks that the reconnect runs and that `lvt:reconnected` fires | none known |
| `disconnect()` removes everything that `connect()` added. | Three parts have a test each: `removes the old visibility handler on disconnect and re-registers on reconnect`, `stops the heartbeat on disconnect (no pings after teardown)` and `disconnect() clears the lost state and the online listener`. `cleans up stale event listeners from old wrapper ID` in `tests/navigation.test.ts` checks the page swap's `teardownForWrapper`, with `disconnect` replaced by a mock. Nothing compares the two lists. | client #69, client #91 |
| After a navigation, the browser's address, the live URL and the data Mount saw agree. | `tests/navigate.test.ts`, with `sendNavigate` replaced by a mock, and `tests/navigation.test.ts`, with `connect` replaced by a mock; `navigate_test.go :: TestNavigateActionReMountsWithNewQueryData` | client #58, #69, #72, #119, #192 |
| The page load and the WebSocket connect show the same page. | `flash_prg_ws_test.go :: TestFlash_SurvivesWebSocketConnectAfterPRG` and `TestFieldErrors_SurviveWebSocketConnect`, for flash messages and field errors. Nothing compares the two renders. | core #571, #594 |
| Both transports see the same session. | `ws_cookie_test.go :: TestWebSocketHandshakeSetsSessionCookie` | core #616 |
| Mount runs on every connect, and a connection that ends is unregistered and its socket closed once. | `handle_test.go :: TestMount_RunsOnWSReconnect`; `close_user_test.go :: TestDisconnect_NoCloseWarning` and `TestDisconnect_LogsRemainingCount`; `internal/session/registry_test.go :: TestConnectionRegistry_Unregister` for the registry's indexes | core #586. Core #303 is near it: Mount and OnConnect did not stop when the client left. |

**State:** in the browser, the connection state, the early queue and the live URL: the address that the next POST and the next socket use. The browser also keeps the failure count, the retry time, the heartbeat timer, the pong deadline and the time the tab hid. The link rules keep the address they last showed (`LinkInterceptor.currentHref`). On the server, each connection keeps its registry entry, its template copy with the record, its state (`connState`), its send queue and its upload registry. Each session group keeps the stored `lvt:"persist"` fields and, for up to 10 seconds, the parked messages.

**Not true today:**
- No value holds the state. 21 fields of `LiveTemplateClient` hold parts of it. Six decide the state: `transportChosen`, `pendingSends`, `useHTTP`, `wsRetryFailures`, `reconnecting`, `isInitialized`. Four mirror or guard it: `ws`, `connectGeneration`, `navigationEpoch`, `liveUrlOverride`. Six are timers and times: `heartbeatMs`, `heartbeatTimer`, `pongDeadlineTimer`, `visibilityReconnectTimer`, `hiddenAt`, `wsRetryAt`. Four hold the return triggers: `visibilityHandlerAttached`, `visibilityHandler`, `pageshowHandler`, `onlineHandler`. One is dead: `sessionCookie` is declared and never used.
- `transport/websocket.ts` holds six more fields: `transport` and `liveUrlOverride` on `WebSocketManager`, and `socket`, `reconnectTimer`, `manuallyClosed` and `reconnectAttempts` on `WebSocketTransport`. The live URL is kept twice.
- Four tests answer "was this attempt replaced?": `connectGeneration` in `connect`, `navigationEpoch` in `handleNavigationResponse`, the cleared `reconnecting` flag in `performVisibilityReconnect`, and the `AbortController` in `navigate`.
- Connect and disconnect are two lists kept by hand. `connect` makes 17 set-up calls and `onConnected` makes one. `disconnect` undoes eight: `attachRegistryRoot`, `setupDOMEventTriggerDelegation`, `setupHashLink`, `setupFxLifecycleListeners`, the two scroll observers, `setupVisibilityReconnect` and `startHeartbeat`.
- The other ten have no teardown in `disconnect`: `setupEventDelegation`, `setupWindowEventDelegation`, `setupClickAwayDelegation`, `setupToastClickOutside`, `setupFocusTrapDelegation`, `setupAutofocusDelegation`, `linkInterceptor.setup`, `setupReactiveAttributeListeners`, `setupInvokerPolyfill` and `focusManager.attach`. `teardownForWrapper` removes the first and the click listener of the seventh, and only the page swap calls it. `focusManager.reset` clears fields and leaves its two listeners.
- Seven of those ten replace their listener under a key that holds the wrapper id. A page swap to another handler changes the id, so the old window, click-away, focus-trap and focus listeners and the old autofocus observer stay beside the new ones. `setupReactiveAttributeListeners` has no key: each connect adds four more listeners to `document`. Read from the code, not run.
- A tab-return reconnect arms less than a connect. `resetSessionState` drops the saved focus and the scroll observers, and only `connect` arms them again (`focusManager.attach`, `setupInfiniteScrollObserver`). So focus restore and infinite scroll stay off after `performVisibilityReconnect`. The first message arms the rest again: the client tree, the bound fields and the first-message step. Bound fields are the form fields the client wires to send on change. The first-message step releases the first-load lock and opens the hash target. The heartbeat and the event listeners were never stopped.
- The early queue covers `connect` only. During `performVisibilityReconnect` the queue stays null. From `live`, a message sent while the probe runs is dropped with `No transport available`. So is a message sent during the GET that follows a failed open. A message sent while the new socket opens goes as an HTTP POST under send rule 4. From `lost`, every message goes as an HTTP POST under send rule 2.
- Four of the five `applyServerResponse` call sites are HTTP replies: `sendHTTP`, `doSendHTTPMultipart`, `postUploadMultipart` and `postUploadCompleteHTTP`. They skip `handleWebSocketPayload`. So an HTTP reply gets no test for an error message (`{"type":"error",...}`, as in server set-up rule 9), no `meta.capabilities` or `meta.attributes`, no bound-field scan, no first-message step, no message count and no `lvt:updated`. The per-action loading bar counts down only on `lvt:updated`, so in `http` and `lost` it never counts down. Read, not run.
- A POST that fails only logs `Failed to send HTTP request`. Nothing releases the waiting form, and no `lvt:disconnected` comes in `http`. Read, not run.
- `handleNavigationResponse` tests `if (!this.useHTTP)` right after `this.disconnect()`, which sets `useHTTP` to false. The guard is always true, so the page swap connects in every state. The comment above it says HTTP mode skips the connect.
- Two reconnects exist. The option `autoReconnect`, off by default, reopens the socket inside `WebSocketTransport.scheduleReconnect`. It runs no probe and no `resetSessionState`, so the new connection's first tree merges into the old client tree. Read, not run. The client passes no `onReconnectFailed`, so the end of its ten tries is not reported.
- A closed socket is not a state. The close runs `onDisconnected` and starts nothing. Until the next heartbeat tick the fields say `live`, and each message takes send rule 4. With the heartbeat off, a socket that closes while the tab is visible is reopened only by a return from the back-forward cache or by a link click that swaps the page.
- A failed first connect and a server with no WebSocket end in the same state, because `connect` drops `connectionResult.reason`. Only a failed reconnect becomes `lost`.
- `lvt:reconnected` fires for all three outcomes of a reconnect, and `isReady()` is true in `http`. Nothing on the page names the transport or the reason. In tinkerdown #257 the realtime demos fell back to HTTP with no sign on the page.
- The transport rules guess a fact the server could state. The server writes the WebSocket header on the page response and writes the wrapper, yet the client sends a HEAD request before every connect and reconnect.
- The server guesses "reconnect" from stored state. The first connect after a page load of a state with `lvt:"persist"` fields counts as a reconnect (`TestIsReconnect_OnHTTPGetThenWSConnect`). The client does not say which one it is.
- The page is rendered twice, once by `handleHTTP` and once by the connect, from two states. The parked messages patch one difference for 10 seconds, and a second tab of the group can take them first.
- The rate limit runs before the ping rule. A ping over the limit gets the `_rate_limit` reply and no pong, so the client's pong deadline reconnects. [Decode](#8-decode) says what that reply does in the client.
- The link rules test no modifier key, so a click with Ctrl or Cmd held navigates in place. Read, not run.
- `FormDisabler.enable` removes `disabled` from a control it did not lock. `resetSessionState` calls it, so after a reconnect a control that the server rendered disabled is enabled until the first message. Read, not run.
- A page swap leaves out what only `autoInit` does. `disconnect` turns the per-action loading bar off and only `autoInit` turns it on. The swap copies `data-lvt-id` and no other wrapper attribute, so the first-load lock does not run for the new page.
- `autoInit` connects the first `[data-lvt-id]` on the page and no other.
- Five places choose a transport for an outgoing message: `send`, the submit branch of `dom/event-delegation.ts :: setupEventDelegation`, `sendNavigate`, `heartbeatTick` and `dispatchUpload`. They test readiness in different ways. `send` tests `useHTTP` and then `readyState`. `canSendNavigate` and the upload path test `!useHTTP && readyState === 1`. `sendNavigate` tests `readyState` alone.
- In HTTP mode the server renders the first tree on a template copy that it then drops (`mount.go :: JS client in HTTP mode`). Action replies render on another copy, kept for the session group. [Send](#7-send) lists what follows from one record for each transport.
- A first-tree GET that fails only logs `Failed to fetch initial state`. No first message arrives, so the first-load lock stays on (`transport/websocket.ts :: fetchInitialState`). Read, not run.
- No code path removes the `popstate` listener (`dom/link-interceptor.ts :: setup`). After `disconnect()` a back or forward step still fetches the page and connects again. Read, not run.
- In `http` the client dispatches no `lvt:connected` and starts no heartbeat. Both run only when a socket opens.

## What apps work around

Three apps are built on LiveTemplate: handcar, tinkerdown and the docs site. Each carries code or written rules for something the stages above do not give them. The steps in [What to change](#what-to-change) cover the first two rows. The other four have no step yet.

| What an app cannot do | What the app does today | Where it belongs |
|---|---|---|
| See why an update had its size | Reads socket frames by hand, and keeps its own byte budget for each step of a test | Diff and Encode: step 4 |
| Trust that the page matches the state | Keeps tests that guard framework behaviour | Every stage: step 1 |
| Send the browser a one-time message, or read the reply to an action | Adds counter fields to state and reads them from attributes | Send, Decode and Events |
| Call a method with an argument in a template | Writes one method with no argument for each value, and a map for each lookup | Data |
| Use one stage without the rest | Copies the event layer and the connection code | Events and Connection |
| Know that the client matches the server | Pins both by hand, with no check when they differ | Connection |

## What to change

The [roadmap](../plans/update-flow/details/roadmap.md) puts these steps into milestones, with the work in each repo.

Twelve steps bring the code in line with this page. Each step makes some of the **Not true today** lines go away, and each one after the first is checked by the test that step 1 adds.

| Step | Change | Makes true | Past bugs it would have caught |
|---|---|---|---|
| 1 | Done in M1 (`TestFuzzUpdateParity`). Add one comparison test: a random template and a sequence of states, html/template's output on one side, the page after the client patches it on the other. It runs through the real update function, with Retain and Encode. The template generator learns the shapes that broke: a page that is only a list, a list with `{{else}}`, an empty list, keys with `"` and `&`, rows without keys, lists in lists, two lists in one slot. | "The two engines agree" and "record plus patch gives the new tree", for every stage at once | #542, #555, #619, #621, #550, and the three bugs found while this page was written |
| 2 | Delete code that no update reaches: the dead branches listed under Diff, and the client rules for fields the server never writes, listed under Render and Patch DOM. | Fewer rules to read | |
| 3 | Put stages 2 to 6 in one function, in order, and make every test and fuzz loop call it. | The stage order is one function to read | |
| 4 | Make every rule return a decision. The list rules return a named reason when they give up. The client keeps the reason it already computes. | A test or a tool can ask why something was sent | #557, #560 |
| 5 | Cut the live region once, in Compile. | Compile: the first page and the update program agree on the live region | #435, #540, #563, #599 |
| 6 | Make each row's key once, in Build, and send it as written: the text that stands in the attribute, with no decoding on the server. The browser compares keys in its tree as plain text and decodes a key only where it looks up a row in the page, with its own parser. Keep one list of key attributes for server and client. | Build: a row's key is the text as written, and keys in one list differ. Merge: two keys are equal when their text is equal | #548, #550, #617 |
| 7 | Fix each template body's static HTML and slot count in Compile. Build fills them. The two cases that break "one slot each" go, which changes the wire format. | Compile and Build: slot count depends on the template, never on the data | #542, #555, #619, #621 |
| 8 | Give the record its own type, add a Go function that applies a patch to it, and answer the statics question in one function. A test, and dev mode, check after each update that the record with the patch applied equals the new tree. | Diff: the patch applied to the record gives the new tree. Retain: the record equals the tree the browser holds | #489, #556, #557, #604 |
| 9 | Give the patch its own type, encode it once, and run Retain after Encode. | Encode: one encoder and one set of wire fields. Retain: the record moves only after the bytes exist | |
| 10 | In the client: tag values in Decode, keep one list-op interpreter, keep the page out of Merge, and make Render pure. | Decode, Merge, Render and Patch DOM as their sections describe | client #186, #193 |
| 11 | In the client's event path: keep the gate, element, data and mark rules in ordered lists, with one path for the document, the window, auto-wired fields and attribute handlers. Send form values as text and let the server convert them by the Go type. | Events as its section describes | client #168, #169 |
| 12 | Hold the connection as one state value with a table of transitions. Give WebSocket and HTTP one send-and-reply path, and make `disconnect` undo everything that `connect` set up. | Connection as its section describes | client #160 |

Step 1 comes first because a refactor checked only against today's output keeps today's bugs. Two bugs were found while this page was written, and the test in step 1 finds both. The first showed only in the page: the HTML that the client rebuilt was right.

- A row whose key holds `"`, `&`, `<`, `>` or `'` was named differently by the server and the browser. Client v0.39.5 fixed most keys that are one value, but not a key with a carriage return or a typed value with a bare `&`. A key made of text plus a value, such as `data-key="row-{{.ID}}"`, still loses rows in a reorder with core v0.39.10 and client v0.39.8. Fixed in M1: a message has the key as written, and `RangeDomApplier` decodes it when it looks for the row (`utils/decode-key.ts`).
- An update that removed or added a row and also moved one left the list in the old order. Rows `1, 2, 3` that became `3, 1` were sent as `[["r", "2"]]`. This was [#622](https://github.com/livetemplate/livetemplate/issues/622), fixed in v0.39.7: Diff now sends `o` whenever the rows that stay change places (`helpers_range.go :: keptOrderChanged`).

## When Build fails

A template that Build cannot run leaves this pipeline. When Build returns an error on a session's first render, the server cuts a tree out of the rendered HTML (`internal/build/html_segmentation.go :: CreateHTMLStructureBasedTree`) and sends that. While Build keeps failing, every update carries the whole page. A template that uses `{{break}}` or `{{continue}}` takes this fallback today when the session's first render reaches that action. When a later render reaches it first, that update fails with the error `tree generation failed` and no fallback runs.

The fallback exists because Compile does not check the update program. With that check, such a template fails when the app starts, and the fallback can go.

## Open questions

| Question | Severity | Status |
|---|---|---|
| Does html/template stay on the update path as a check, or only in tests? It is the only place where both engines see the same data, and it runs on every update. | High | Open |
| Step 7 changes the wire format for a list that is the only content of its parent. Is that change accepted? | High | Open |
| Do the WebSocket and the HTTP fallback share one record? Today each transport renders on its own template. Read from the code, not reproduced. | High | Open |
| How does the server learn that the browser did not apply a message? Today the record moves forward with no answer from the browser. | Medium | Open |
| Is a slot value a sealed interface or a struct with a kind field? A benchmark decides. | Medium | Open |
| Which form does a row key take on the wire? Decided: the text as written. The server decodes nothing, and the browser decodes a key only to find a row in the page. Go's decoders differ from a browser's attribute parser in five kinds of input, so a key decoded on the server can name a row the page does not have. | High | Decided |
| Does every row carry `_k`, so that the browser never reads a key from a slot? | Medium | Open |
| Does Retain store the new tree, as this page says, or apply the patch to the record? Storing is cheaper. Applying makes the record a true model of the browser, and needs Merge written in Go for production. | Medium | Open |
| Are the TypeScript types and constants for the wire (list ops, value tags, message types, key attributes, give-up reasons) generated from one Go source? Decided: yes, from milestone M3b. Message types join in M5. | Medium | Decided |
| Does a list inside another node get the in-place path in Patch DOM? Today only a top-level list does. | Low | Open |
