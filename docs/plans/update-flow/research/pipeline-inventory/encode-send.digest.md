# encode-send
The send stage does not live in internal/send: the real work is one helper in mount.go (render, encode, decode, intern repeated statics) followed by six hand-written envelope literals that disagree on meta fields, and the server commits its diff memory at render time, before any byte is delivered.
TAKES: Session state plus messages (field errors and flash) held in connState: the data a render reads. | Changes tree (*build.TreeNode): full tree with statics on a template's first render, changed slots only afterwards, an empty node when nothing changed. | Rendered HTML string (html/template output): the first page, the no-JavaScript error re-render, and the source of the page title on every update. | Handler config: capabilities list and lvt-* attribute list, sent once per transport. | Inbound action message (HTTP body or WebSocket frame): parsed in internal/send/message.go, although the package is named send.
RETURNS: HTML bytes on an HTTP response (first page, no-JavaScript error re-render). | Tree JSON bytes from Template.ExecuteUpdates: keys s, 0..N, _k, d, m (f is possible in code but never set in production); no statics table. | Decoded wire tree (map[string]interface{}) with repeated statics moved to a root "S" table and "s" replaced by an integer index. | Update envelope JSON: {"tree":..., "meta":{success, errors, action?, capabilities?, attributes?}, "title"?}. On WebSocket it is one text frame; on HTTP it is the response body plus a trailing newline. | Side messages on the same socket that are not envelopes: {"pong":true}, {"type":"error","code":"topic_forbidden","topic":...}, upload_start response, upload_progress, cancel_upload response, close frames. | HTTP non-tree answers: 303 redirect with flash cookie, 400/401/403/404/405/500 text.

## transformers
- TreeNode.MarshalJSON: Turns one typed node into a JSON object by naming the keys it emits. It is not a pure transformer: it drops nil slots, lets range statics overwrite node statics, and omit
- send.MarshalOrderedJSON: Marshals any value with the NoEscape json-iterator config (sorted keys). For a TreeNode it only calls TreeNode.MarshalJSON and copies those bytes.
- Template.sendResponse: Writes a tree as JSON or an HTML string as bytes to the writer, chosen by a type switch on the value.
- renderUpdateTree: Runs executeUpdates into a buffer, decodes those JSON bytes back into a generic map, then interns repeated statics. Returns the map and the title. The only helper all liv
- send.InternStatics: Rewrites a decoded tree in place: every statics array that occurs twice or more moves to a root "S" table and its "s" becomes an index. Decides by content, so it carries 
- hashStatics / compareStatics: Hashes a statics array with a length prefix per part; orders arrays part by part so table indexes do not depend on map order.
- Envelope encode (WebSocket): Marshals the UpdateResponse struct to bytes with the standard-compatible json-iterator config (HTML characters escaped, keys sorted).
- liveHandler.encodeUpdate (HTTP): Streams the envelope to the HTTP response with an encoder (adds a newline) and counts the bytes when metrics are on.
- writeUpdateWebSocket / send.WriteUpdateToWebSocket: Two pass-through wrappers around conn.Send(text frame, bytes). They add nothing; sendUpdate and several upload paths call conn.Send directly instead.
- pageTitle / titleSource: Cuts the <title> text out of the rendered page's <head>, decodes entities and collapses whitespace.
- TreeNode.ToMap / convertValueToMap: Second node-to-map converter. One production caller: itemUpdatePayload in internal/diff/range_ops.go. Emits different keys from MarshalJSON (no range statics, "d": [] ins
- TreeNode.UnmarshalJSON / build.FromMap: Reads wire JSON back into a typed node. No production caller (FromMap is its only user and FromMap has none). It cannot read a message that has a statics table.
- TreeNode.Clone: Deep-copies a node field by field. No production caller; only its own recursion calls it.
- PrepareUpdate / SerializeUpdate / PrepareAndSerialize / MarshalValue: Envelope builders and serialisers in the send package. No production caller; only tests and benchmarks use them.
- ParseActionFromHTTP / ParseActionFromWebSocket / BuildActionFromValues: Inbound direction: turn a request body or socket frame into an ActionMessage. They sit in the send package but belong to receiving.
- QueryParamsToData / MergeData: Inbound helpers: URL query to a data map; merge two data maps with the second winning.
- countingWriter: Passes bytes through and counts them for the payload-size metric.

## hydrators
- Template.renderHTML (first page): shape=The parsed html/template (static markup plus actions), including the wrapper div. ; values=Session state, the messages map (field errors and flash), dev mode flag, the upload registry.
- build.InjectAriaInvalid: shape=The rendered HTML page: its input, textarea and select elements. ; values=The field-error part of the messages map (flash keys filtered out).
- context.BuildDataMap: shape=The data map a template executes against, with the reserved lvt namespace. ; values=Session state, messages, dev mode, the per-connection upload registry, the precompute allow-list, the per-rend
- Update envelope literals: shape=The UpdateResponse struct: tree, meta, title. ; values=Tree and title from renderUpdateTree; success and errors from connState; action from the inbound message; capa
- takePendingMessages: shape=A new WebSocket connection's empty message map. ; values=Messages parked by an earlier HTTP response of the same session group (handler.pendingMessages).
- Flash cookie read: shape=An HTTP request's message map. ; values=The lvt-flash cookie set by an earlier redirect.
- Template.Clone (per-session template): shape=A new Template with empty per-session memory (no last tree, no title sent). ; values=The master template's parsed parts, copied by naming each field.
- expandStaticsTable (client, receiving half of the statics table): shape=A wire tree whose "s" values may be integer indexes. ; values=The root "S" table of the same message.

## rule lists
- Every path a tree or page takes to the client [13 rules, independent, reason recorded on 1] Q: Which route does the rendered output take, and how do the routes differ?
- Envelope fields [10 rules, independent, reason recorded on 0] Q: When is each field of the update envelope set, and to what?
- Wire keys of a node (TreeNode.MarshalJSON) [9 rules, independent, reason recorded on 0] Q: Which fields of a node reach the wire, and under which key?
- Statics table (InternStatics) [6 rules, first-match-wins, reason recorded on 0] Q: Which statics arrays move to the message's "S" table?
- Full tree or diff (executeUpdates and buildTreeAndTitle) [10 rules, first-match-wins, reason recorded on 4] Q: What does one render return, and what does the template remember afterwards?
- Template.Execute (first HTML page) [6 rules, first-match-wins, reason recorded on 4] Q: What does Execute write and what does it leave behind?
- sendResponse type switch [4 rules, first-match-wins, reason recorded on 2] Q: How is the value written?
- One inbound socket message [12 rules, first-match-wins, reason recorded on 8] Q: What does the event loop send back for one message from the client?
- HTTP request to response form [18 rules, first-match-wins, reason recorded on 7] Q: Which kind of response does an HTTP request get?
- HTTP template cache [6 rules, first-match-wins, reason recorded on 3] Q: Does an HTTP action get a full tree or a diff?
- Action error to meta.errors [4 rules, first-match-wins, reason recorded on 3] Q: How does an action's error become the errors map?
- Does this message carry statics? (metric only) [6 rules, first-match-wins, reason recorded on 0] Q: Is the message counted as a full-tree send or a dynamics-only send?
- Queueing bytes on a connection [4 rules, first-match-wins, reason recorded on 2] Q: What happens to the bytes handed to the socket?
- Reading wire JSON back into a node (UnmarshalJSON) [8 rules, first-match-wins, reason recorded on 4] Q: What does each key become?
- Inbound: which parser reads an HTTP action [3 rules, first-match-wins, reason recorded on 2] Q: How is the request body read into an action message?
- Inbound: action name of a form post [5 rules, first-match-wins, reason recorded on 0] Q: Which field names the action?
- Does the client want JSON? [4 rules, first-match-wins, reason recorded on 0] Q: HTML or JSON for this HTTP request?

## promises
- The tree the server diffs against (the template's last tree) is the tree the client holds. || CHECK: Nothing at runtime. On a socket it holds by construction: one template per connection, one event loop, and a failed send closes the connection. On HTTP nothing ties the cached template to what a tab h || BROKEN BY: #134 (HTTP had no per-session template, so no diff base at all). The shared per-group cache and the uncached JSON GET ar
- The first message from any new template is a full tree with statics. || CHECK: Tests (e2e update spec tests and the socket handler tests); the hasInitialTree flag in code. || BROKEN BY: 
- A statics index only refers to the "S" table of the same message, and every index has an entry. || CHECK: Tests: internal/send/statics_test.go, statics_table_test.go, and the fuzz oracle through onTheWire. The client throws on a missing entry. || BROKEN BY: 
- Every tree the live handler sends has been through InternStatics. || CHECK: Convention only: one helper, renderUpdateTree. Nothing stops a new path from calling executeUpdates directly. || BROKEN BY: #562 folded five copies of execute, decode and intern into this helper for that reason.
- InternStatics receives decoded JSON: statics are lists of strings, and every map key "s" is a node's statics. || CHECK: A doc comment. A []string input is skipped silently; a user value that is a map with an "s" key would be treated as statics. || BROKEN BY: 
- An update message always has a "tree" key and a "meta" object. || CHECK: The struct tag on Tree (no omitempty). meta is present only because every literal sets it. The rate-limit reply sends tree null. || BROKEN BY: 
- meta.errors is an object. || CHECK: Nothing. It is null on the HTTP JSON GET and on every server push. || BROKEN BY: 
- Capabilities and attributes arrive on the first message of a transport. || CHECK: Tests added with #253 and #473. || BROKEN BY: 
- The title is sent on a template's first render and whenever its text changes; a lost response loses it until the next change. || CHECK: live_title_test.go. The spec line that a page load records the title for later HTTP actions is not what the code does: the page load records it on the master, the action reads a fresh clone. || BROKEN BY: 
- Internal fields (Wrapper, StreamState, dynamicCount, the fingerprint cache) never reach the wire. || CHECK: By construction: MarshalJSON and ToMap name each key. No type separates wire fields from internal ones. || BROKEN BY: 
- A dynamic slot holds only a JSON-friendly tree value (text, number, node, range, map, list). || CHECK: A runtime guard in SetDynamic (isTreeCompatible turns structs into text). Nodes built as struct literals bypass it. || BROKEN BY: #74
- The returned tree is not changed between the render and its serialisation. || CHECK: Ordering only: the next render's TransitionToStreamMode is the mutator, and the event loop or HTTP mutex runs renders one at a time. handlePubSubMessage renders outside the event loop. || BROKEN BY: 
- The HTML page and the first tree message show the same messages (errors and flash). || CHECK: flash_prg_ws_test.go; the pendingMessages hand-off with a 10 second limit. || BROKEN BY: #594 (field errors lost), #571 (redirect flash lost)
- The HTML page (html/template) and the HTML the client rebuilds from the tree are the same markup. || CHECK: Oracle tests that compare the client with html/template. The aria-invalid injection exists only on the HTML side. || BROKEN BY: #619 and #621 are recent cases of the two renders disagreeing (fixed in parse, outside this area).
- A per-session clone carries every parse-time field of the master. || CHECK: Nothing structural: Clone names each field. Tests must render through a clone to notice a missing one. || BROKEN BY: #503 (recursion defines; the comment was added there)
- A slow or dead client does not block the server, and queued bytes are either delivered or the connection closes. || CHECK: Runtime: a non-blocking queue with ErrClientTooSlow and metrics. || BROKEN BY: #56 (blocking write replaced by the async queue)
- An upload that completes over the socket is followed by a tree update. || CHECK: Tests added with #54. || BROKEN BY: #54
- The full-tree versus dynamics-only metric sees statics anywhere in the message, including inside lists. || CHECK: Tests added with #579. || BROKEN BY: #579

## state
- Template.lastTree, hasInitialTree, lastHTML: The previous full tree of this session's template, whether an AST tree exists, and the first render's HTML (fallback only).
- Template.lastTitle, titleSent: The title text this template last returned and whether it ever returned one.
- Template.pending: Whether the current render has async work outstanding.
- The master template's own tree memory: The tree of the last HTML page any visitor loaded, plus the lazily parsed AST that clones share.
- handler.httpTemplates: One cloned template per session group with a mutex and a last-access time: the diff base for HTTP actions.
- handler.httpLastPaths: The last page path each session group loaded.
- handler.pendingMessages: Messages an HTTP response rendered, waiting up to 10 seconds for that page's socket to connect.
- connState.messages and flashExpiry: Field errors and flash messages of one connection (or one HTTP request).
- Connection send queue: Encoded messages waiting for the write pump (default 50).
- send.staticsSeed: A process-wide random hash seed for grouping statics.
- TreeNode.cachedStructureFingerprint: The node's structure hash, computed on first use.
- build.positionKeys: The strings "0" to "99", so slot keys are not allocated per message.

## tangles
- The server commits its diff memory before the message exists, and several paths then send nothing.
- On HTTP the diff base is not tied to what the tab holds.
- A tree is encoded, decoded and encoded again on every live send.
- Six hand-written envelope literals with different rules for the same fields.
- The send stage is not in internal/send.
- Four converters from a node to its wire shape, which disagree.
- MarshalOrderedJSON promises no HTML escaping; the bytes are escaped anyway.
- The first HTML page builds and diffs a tree on the shared master template, then discards it.
- Every update renders the page twice.
- Dead fallback branch and a comment that disagrees with the code.
- 'Nothing changed' is signalled by an empty node, and the message is still sent.
- The rate-limit reply is an update envelope with tree null and a magic errors key.
- The client tells five message kinds apart by sniffing fields.
- An HTTP JSON action that already redirected still renders and writes a tree.
- The raw data broadcast path renders outside the connection's event loop.
- The metric named for full-tree sends counts any message with any statics.
- The form-to-action rules are written three times and differ on failure.
- The action-error mapping is written three times.
- aria-invalid is added to the HTML page but never to the tree.
- 'Reconnect' is decided by whether stored state exists.
- Dead code with no production caller.
- Comments describe delivery where the code only knows about queueing.
- A stale comment names a function that does not exist.

## other kinds
- SIDE MESSAGE: A wire message that shares the socket with tree updates but skips the pipeline, so the client must tell it apart by shape.
- GUARD: A check that stops or alters a value before the stage does its work, without choosing between outputs.
- SEQUENCER: Code whose only job is to fix the order in which renders and sends happen for one client.
- METER: Code that reads the outgoing message to count or log it and changes nothing.
- RECOVERY: A step that turns a failure into a degraded but valid output or a clean restart.
- ALIAS: A second name for the same thing, kept for an older caller, that adds no behaviour.