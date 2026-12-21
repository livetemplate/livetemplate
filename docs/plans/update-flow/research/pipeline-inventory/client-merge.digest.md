# client-merge
A JSON message is routed by duck-typed envelope checks, its tree is merged into one remembered client tree (list ops are interpreted by two different in-tree interpreters plus a third DOM one), and the whole tree is re-rendered to an HTML string by filling cached statics with slot values; almost every decision is a shape test on untyped values, and almost none records why it fired.
TAKES: WebSocket frame text (JSON string) - client/transport/websocket.ts `JSON.parse(event.data)` | HTTP JSON body from GET live URL (first state in HTTP mode) - websocket.ts `fetchInitialState` | HTTP JSON body from POST responses (actions, multipart, uploads) - livetemplate-client.ts `sendHTTP`, `doSendHTTPMultipart`, `postUploadMultipart`, `postUploadCompleteHTTP` | Envelope object: one of pong, error, upload_progress, upload start reply, upload complete reply, or UpdateResponse {tree, meta?, title?} - types.ts `export interface UpdateResponse` | Message tree (the changes tree): keys `s` (statics array or a number index), `S` (statics table, root only), `0..n` slots, `d` items, `m` {idKey}, `_k` item key, `f` fingerprint; a slot may be string, node, range node, list of ops, null - types.ts `export interface TreeNode` (typed only as `[key: string]: any`) | List
RETURNS: Client tree (treeState): the full tree with every statics array cached - tree-renderer.ts `private treeState: TreeNode` | UpdateResult {html, changed, targetedOps?} - types.ts `export interface UpdateResult` | HTML string for the whole wrapper, with one empty placeholder row element per list that will be patched in place - tree-renderer.ts `function rangePlaceholder` | TargetedRangeOp {rangePath, ops, statics, idKey} handed to the DOM row patcher - types.ts `export interface TargetedRangeOp` | Detached DOM (tempWrapper) parsed from the HTML string: the hand-off to the DOM patch stage - livetemplate-client.ts `const tempWrapper = document.createElement(element.tagName)` | Bound form-field names found in statics - change-auto-wirer.ts `private boundFields` | Page events `lvt:updated` and `lvt:error`, and document.title - livetemplate-client.ts `new CustomEvent("lvt:updated"`

## transformers
- Frame text to envelope object: Parses the WebSocket frame as JSON. The cast to UpdateResponse is not checked; any JSON value passes.
- HTTP body to envelope object: GETs the live URL with Accept: application/json and returns the parsed body, or null on any failure.
- deepClone: Copies a tree value (structuredClone, else JSON round trip) so list ops do not touch the previous object.
- rangePlaceholder: Builds the HTML of one empty row element carrying the list's path, with the list's leading and trailing whitespace kept. One small choice: no whitespace when the list is 
- leadingTag / emptyElement: Reads the first tag name of a statics string; writes an empty element (void tags get no closing tag).
- getTreeState / getStaticStructure / renderState: Read-only views: a shallow copy of the client tree, the root statics, and a full re-render with no placeholders.
- HTML string to detached DOM: Parses the HTML string into a detached element with the wrapper's tag name. Not a pure transformer: a rule picks DOMParser when the HTML has a script tag (see rule list '
- applyUpdate / applyUpdateToHTML public wrappers: Pass-through to TreeRenderer.applyUpdate with no targeted option, so it always takes the clone path.

## hydrators
- expandStaticsTable: shape=The message tree, where a node's `s` may be a number instead of an array. ; values=The `S` array at the root of the same message (a table of statics arrays shared by repeated nodes).
- deepMergeTreeNodes (the merge half): shape=The node the client already holds (its statics, its slots, `d`, `m`). ; values=The same-position node in the message, usually slots only.
- reconstructFromTree: shape=A node's cached statics array `s` (n strings have n-1 gaps). ; values=The node's numbered slots `0..n-2` in the client tree; at the root, a placeholder string replaces the slot of 
- renderRangeItem: shape=The list's one statics array (the row template), shared by every row. ; values=One row's numbered slots (from `d`, or from an op's payload when the DOM patcher renders a single row).
- renderRangeStructure / renderItemsWithStatics: shape=A list node {d, s}. ; values=The rows in `d` (or the remembered rows in rangeState for the render-time interpreter).
- applyUpdateToHTML: shape=A full HTML document string with a literal `<body>` tag. ; values=The rebuilt HTML plus the wrapper id scraped from the document by regex.
- ChangeAutoWirer.wireElements: shape=The live page's named form controls inside the wrapper. ; values=Field names detected in statics (boundFields) and the server's `change` capability flag.

## rule lists
- Transport choice at connect [5 rules, first-match-wins, reason recorded on 4] Q: Does the first message come over a WebSocket or from an HTTP GET?
- Frame receipt [4 rules, first-match-wins, reason recorded on 2] Q: What happens to one WebSocket frame before the client sees it?
- Envelope routing [12 rules, first-match-wins, reason recorded on 5] Q: What kind of message is this, and who handles it?
- applyServerResponse [2 rules, independent, reason recorded on 0] Q: What does one update response change?
- applyUpdate, per top-level key [8 rules, first-match-wins, reason recorded on 0] Q: How does one key of the message change the client tree?
- Looks like list ops (shape test) [3 rules, all-must-pass, reason recorded on 0] Q: Is this slot value a list of range operations?
- Targeted eligibility [6 rules, all-must-pass, reason recorded on 0] Q: May this list's ops be applied straight to the page rows instead of re-rendering the list?
- shouldFullReplace [6 rules, first-match-wins, reason recorded on 0] Q: Does the message node replace the stored node, or merge into it?
- deepMergeTreeNodes [7 rules, first-match-wins, reason recorded on 2] Q: How is a message node combined with the stored node?
- In-tree list interpreter (applyDifferentialOpsToRange) [13 rules, independent, reason recorded on 2] Q: How does each list op change a list node in the client tree?
- Render-time list interpreter (applyDifferentialOperations) [10 rules, independent, reason recorded on 0] Q: What happens when the renderer meets raw ops stored in a slot?
- Finding a row's key (getItemKey) [3 rules, first-match-wins, reason recorded on 0] Q: What is this row's key, for matching against an op's key?
- The other key finders (same question, different code) [4 rules, first-match-wins, reason recorded on 1] Q: What is this row's key? (as answered outside TreeRenderer)
- reconstructFromTree [6 rules, first-match-wins, reason recorded on 0] Q: How does a node become HTML?
- renderValue [8 rules, first-match-wins, reason recorded on 1] Q: How does one slot value become HTML?
- renderRangeStructure [5 rules, first-match-wins, reason recorded on 0] Q: How does a list node become HTML?
- updateDOM before patching [6 rules, first-match-wins, reason recorded on 1] Q: Once the tree is updated, is the page touched at all, and how is the HTML parsed?
- expandStaticsTable walk [6 rules, first-match-wins, reason recorded on 1] Q: Which parts of a message get a statics index replaced by its array?
- ChangeAutoWirer: which statics are scanned [4 rules, independent, reason recorded on 0] Q: Which statics arrays of a message are searched for bound form fields?
- ChangeAutoWirer: detectBinding [4 rules, first-match-wins, reason recorded on 0] Q: Does the gap between two statics sit in a form field's value?
- ChangeAutoWirer: wireElements skip rules [6 rules, all-must-pass, reason recorded on 2] Q: Does this named control get an automatic change listener?

## promises
- Statics before slots: the server never sends a slot-only node for a position where the client holds no node with statics. || CHECK: Nothing on the client; no log. Indirectly by the Go fuzz oracle that drives TreeRenderer through client/oracle-server.js. || BROKEN BY: client #8 (the rule was added to cope with it), client #20
- Ops only for a list the client holds: list ops arrive only where the client tree already has a {d, s} node. || CHECK: Nothing; no log on the miss path. || BROKEN BY: client #9; core #621 (a page that is only a list), core #619 (first item replaces {{else}} text)
- A node that switches template branch is sent with its statics `s`. || CHECK: Client tests only: tests/tree-renderer.test.ts `applyUpdate - range to non-range transition`, tests/conditional-slot-transition.test.ts. Nothing at run time. || BROKEN BY: client #16, client #20 (nested case), client #164 (same slot count, both with a list below)
- A slot that becomes empty is sent explicitly (empty string or null); absence means 'unchanged'. || CHECK: Nothing. || BROKEN BY: 
- Every `"s": <number>` has an array at that index in the same message's root `S`. || CHECK: Runtime check that throws; tests/statics-table.test.ts. || BROKEN BY: none recorded (added in client #174)
- Every row of a keyed list carries its key as `_k` or as a string in slot `m.idKey`, and op keys equal it exactly. || CHECK: Nothing in the tree interpreters (a miss is skipped; only "r" logs at debug). The DOM patcher refuses the in-place path when a row has no key. || BROKEN BY: client #18 (`_k` support added); core #547/#548 (key by the whole data-key value)
- `m.idKey` reaches the client before the first keyed op for that list (with the list node, or as the 4th element of the first "a" op). || CHECK: Nothing. || BROKEN BY: core #619 / #621 touch the began-empty case; client #193 added the `m` write
- All rows of one list share one statics array; a list with mixed row templates is sent whole, not as ops. || CHECK: Nothing on the client since per-row statics were removed. || BROKEN BY: client #12 (added per-item statics), client #17 (removed them); core #604 (a list whose {{else}} is itself a list)
- An "o" op names every row that survives, and ops in one list are in the order they must be applied. || CHECK: Nothing on the client; Go fuzz oracle indirectly. || BROKEN BY: 
- Rows and op payload items are objects, never null. || CHECK: Nothing; a null row throws a TypeError that the transport logs as a parse failure. || BROKEN BY: 
- String values are already HTML-escaped by the server; the client inserts them as sent. || CHECK: tests/tree-renderer.test.ts `keeps an escaped value escaped` (checks pass-through, not escaping). || BROKEN BY: client #175 (a rule that blanked any value shaped like {{...}} was removed)
- A message that is none of pong, error, upload_progress, upload reply has a `tree` object. || CHECK: Nothing; the type cast in websocket.ts is unchecked. tests/topic-error-envelope.test.ts covers only the error branch. || BROKEN BY: client #121 (error envelope had to be routed before the tree path)
- Messages arrive in order, exactly once, and the first one after a (re)connect is a full tree with statics. || CHECK: Nothing. A visibility or heartbeat reconnect clears the tree first (`resetSessionState`); a transport auto-reconnect does not. || BROKEN BY: client #69, #58 (stale tree merged across handlers), client #91 (late frames after disconnect)
- OUTPUT: after applyUpdate returns, the client tree is the truth, whatever happens to the page; renderState() gives its full HTML. || CHECK: Go fuzz oracle via oracle-server.js compares rebuilt HTML; tests/range-siblings.test.ts `random updates`. || BROKEN BY: 
- OUTPUT: result.html is the whole wrapper's HTML, with exactly one placeholder row per targeted list path; a targeted op with no placeholder means 'render everything'. || CHECK: Runtime check in updateDOM (falls back to a full render); tests/tree-renderer.test.ts `returns targetedOps and emits placeholder when canApplyTargeted true`. || BROKEN BY: client #186, client #193
- OUTPUT: on the targeted path the stored list object is changed in place, so the DOM patcher's itemLookup sees the rows after the ops. || CHECK: tests/tree-renderer.test.ts `mutates treeState in place on the targeted path (no extra deep copy)`. || BROKEN BY: 
- OUTPUT: `changed: false` means the page needs no update. || CHECK: tests/loading-lifecycle-empty-diff.test.ts. Compared by JSON text; ops always count as changed. || BROKEN BY: client #128 (a no-change reply left spinners stuck)
- Statics that hold form-field bindings arrive inside nodes (under `s`) on a WebSocket message, not inside op payloads and not on an HTTP POST reply. || CHECK: Nothing. tests/change-auto-wirer.test.ts covers detection on nodes. || BROKEN BY: 

## state
- treeState (the client tree): The whole page as a tree: every statics array ever received, the current slot values, list rows, `m`. Can also hold raw op arrays and stray dotted-pat
- rangeState: Per list path: a second reference to the list's rows and statics. Paths are position-based (`2.5.1` includes the row index) when written by the render
- rangeIdKeys: Per list path: which slot of a row holds its key. A copy of `m.idKey` that can drift from it.
- isInitialized: Whether a first non-envelope message has been seen.
- messageCount: Count of tree messages applied through handleWebSocketPayload (HTTP POST replies are not counted).
- domBehindState: True when the tree was updated but the page change was postponed (datalist focus).
- wrapperElement: The page element that the tree renders into.
- RangeDomApplier.live: Per list path: the live row elements found while answering 'may this list be patched in place?'.
- ChangeAutoWirer.boundFields / enabled: Field names found in statics with their binding type; whether the server declared the `change` capability. Additive: never shrinks until teardown.
- ChangeAutoWirer.wiredElements / elementCleanups: Which page elements already have a listener, and how to remove it.
- Transport state: The socket, the reconnect timer and attempt count, the manually-closed flag, the live URL override.
- lvtId: The wrapper id scraped from an HTML string, for applyUpdateToHTML only.

## tangles
- Three interpreters for the same six list ops, and they differ.
- A render function that changes state.
- Raw ops stored in the tree as a slot value.
- Dotted path used as a flat top-level key.
- Two naming schemes for the same nested list.
- Side tables are never pruned.
- The idKey lives in two places that can disagree.
- Four key finders with different rules.
- The 'looks like ops' test is written three times and decides by shape alone.
- shouldFullReplace is a rule list inside a merge, and its reason is lost.
- Merge keeps keys of the old node when the new node has statics but no rule fires.
- The root is never replaced.
- A rule for an `else` key that no server code sends.
- 'No placeholder' is the signal for 'render everything', and it is logged as a failure.
- A yes/no question that records state, asked from inside the tree transform.
- Eligibility is decided by reading statics as text.
- Two entry points for the same update response.
- Envelope kinds are told apart five different ways.
- handleWebSocketPayload does routing, one-time start-up, capability set-up, statics expansion, scanning, applying and notifying.
- One catch block reports every failure as a parse failure.
- expandStaticsTable is called twice and fails half-way.
- The bound-field scan reads the message, not the client tree, and skips ops.
- Comment and code disagree on what a slots-only object means.
- Magic `<root>` tag stripped from all output.
- Dead parameter and dead branches left from removed per-row statics.
- Change detection by comparing JSON text.
- Wire format doc drift for the insert op.

## other kinds
- SHAPE TEST: Code that answers 'what kind of value is this?' by looking at keys and JavaScript types, because slots and envelopes carry no type
- DETECTOR: Code that infers a fact about the template by pattern-matching the text of statics, because the server does not send that fact.
- GUARD: An early return that protects later code from a malformed value and changes nothing else.
- CATCH-ALL RECOVERY: A try/catch that swallows any failure of the stages below it, logs one line and carries on with client and server possibly out of 
- SIDE TABLE: A second copy of facts that are already in the client tree, indexed by path so a later step can find them without the tree.
- DEFERRAL: A step that updates the client tree now but postpones the page change, and leaves a flag so the next update compensates.
- NOTIFIER: Code that tells the page something happened and has no effect on the tree.
- TRANSPORT NEGOTIATION: Code that picks WebSocket or HTTP and decides where the first message comes from.