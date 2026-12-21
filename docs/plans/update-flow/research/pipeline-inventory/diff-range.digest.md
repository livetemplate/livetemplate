# diff-range
Two separate rule lists (a 'differential' one that keeps old items, a 'stream' one that keeps only keys and hashes) turn a paired old and new list into r/u/a/p/i/o operations; about 20 conditions make them give up and send the whole list, and no rule records why it fired.
TAKES: Old tree: the tree kept from the last update (Template.lastTree). A list node in it holds either its old items (Range.Items) or, after compaction, only a snapshot (Range.StreamState: keys, hashes, fingerprint, exemplar). | New tree: the tree just built. A non-empty list node has Statics and Range.Statics both set to the first item's template, Range.Items (item nodes with slots and AutoKey, no statics of their own) and Metadata.IDKey. An empty list has Statics [''] (one empty string), an empty non-nil Items slice, no Range.Statics and no Metadata (see buildRangeTreeWithStatics in internal/parse/range.go). | Range match map: map[new path]old path from FindRangeConstructMatches. Only the presence of the new path is ever read. | stripStatics flag: true when the old and new list nodes have the same structure fingerprint, meaning the client already holds the item template.
RETURNS: Operation list ([]interface{}): ['r',key], ['u',key,payload map], ['a',items,statics?,metadata?], ['p',items,statics?], ['i',afterKey,item], ['o',[keys]]. The emitted order is always removes, updates, inserts, reorder. | nil operation list: 'cannot express this change, send the whole new list'. | Empty non-nil operation list: 'nothing changed'. | For a list at the root of a compare: a changes node TreeNode{Range.Items: ops, Statics: the new node's statics only when the client lacks them}. | For a list in a nested slot: the bare ops list put straight into the slot, or the whole new list node on give-up. | Side effect, not a return: the old tree with list nodes compacted to a StreamState snapshot (TransitionToStreamMode).

## transformers
- FindRangeConstructs / findRangeConstructsRecursive: Walks a tree and returns map[dot path]list node. It contains a small rule list (see 'Which nodes count as lists'), so it is a transformer that also decides.
- GetRangeSignature: Turns a list node into a text signature: Go's %v print of its Statics. Used only to pair lists.
- newRangeContext: Builds a per-diff index from old and new items: key position, old and new key lists in order, key-to-item maps, old key set, added keys in new order. Items that are not n
- newStreamRangeContext: Same index built from the snapshot's old keys instead of old items. oldByKey and oldItems stay nil.
- FindKeyPositionFromStatics / keyPosition: Turns an item template into the slot number that holds the key, or -1. Delegates to keys.FindKeyAttr in internal/keys/generator.go and drops the attribute-prefix text tha
- GenerateItemHash: Item node to a 12-hex content hash of its slots; '' for a value that is not a node.
- generateRemovalOps and generateStreamRemovalOps: Old keys sorted as text; one ['r',key] for each key missing from the new list. Two copies of the same code with different parameters.
- itemUpdatePayload: Changes node of one item to a wire map (TreeNode.ToMap) with the key slot deleted.
- handlePrependOperation / handleAppendOperation / handleEmptyToItemsTransition: Wrap items into one ['p',items,statics] or ['a',items,statics(,metadata)] op. Items pass through PrepareTreeForClient(item,false), which returns the same pointer, so nest
- stripStaticsFromOperations: Rewrites each op without its op-level statics. Never touches statics inside items or inside 'u' payloads. Contains a per-op rule list (see 'Strip op statics').
- exemplarShape: Copies one item's shape only: statics, range statics, and per slot nil / '' for any value / nested shape. Values are dropped.
- extractNewSideRange: New list node to (items, item statics, metadata map). A copy of the new-side half of extractRangeData without its empty-list special cases.
- itemChange: Old and new item to two booleans: statics fingerprint differs (shape), slots hash differs (content). Uses build.CalculateStaticsFingerprint and keys.ItemHashUint64.
- ExtractItemKeys: Items to key list. No caller outside tests.

## hydrators
- prepareAgainst (reshaped item against the exemplar): shape=The exemplar: the shape of one item saved when the list was compacted. It stands for what the client holds for ; values=The nested node of the new item in the same slot.
- dynamicsToUpdatePayload (stream 'u' payload): shape=The item's numbered slots, 0..n, minus the key slot. ; values=The new item's slot values. Borderline hydrator: it fills a numbered map, not a template.
- Key reader: getItemKeyWithPos with FindKeyPositionFromStatics: shape=The list's item template; it says which slot sits inside data-key=", id=" and the other key attributes. ; values=The item's AutoKey, else the item's slot at that position.
- Insert packaging: 'a'/'p' ops carry the item template next to the new items: shape=The item template chosen by extractRangeData (old list's Range.Statics by default; the new list's only when th ; values=The new items, sent whole. The server only ships shape and values together; the client does the filling.

## rule lists
- Which nodes count as lists when pairing [5 rules, first-match-wins, reason recorded on 0] Q: Walking a tree, which nodes are recorded as lists, and under which path?
- List signature [4 rules, first-match-wins, reason recorded on 0] Q: What text stands for a list when pairing?
- Pairing old and new lists [5 rules, first-match-wins, reason recorded on 0] Q: Is the new list at this path 'matched', so that list operations may be tried?
- Dispatch and result handling, list at the root of a compare [7 rules, first-match-wins, reason recorded on 0] Q: Which rule list diffs a matched list, and what goes into the changes tree?
- Dispatch and result handling, list in a nested slot [6 rules, first-match-wins, reason recorded on 0] Q: Same question for a matched list that sits in slot k of a parent node.
- Which item template describes the list (differential path) [7 rules, first-match-wins, reason recorded on 0] Q: From the old and new list nodes, which items, statics and metadata does the diff use?
- Key position [3 rules, first-match-wins, reason recorded on 0] Q: Which slot of an item holds its key?
- Item key [4 rules, first-match-wins, reason recorded on 0] Q: What is the key of one list item?
- Differential rules: old items and new items into operations [13 rules, first-match-wins, reason recorded on 0] Q: Given old items and new items, which operations are sent, or do we give up?
- Did any kept item change [4 rules, first-match-wins, reason recorded on 0] Q: Is there an item present in both lists whose shape or content differs?
- Kept item into an update op [7 rules, first-match-wins, reason recorded on 0] Q: For each item present in both lists: send an update, send nothing, or make the whole list give up?
- Unexplained statics in an update payload [10 rules, first-match-wins, reason recorded on 0] Q: Does this 'u' payload carry statics that only a full list resend could deliver safely?
- Pure reorder [6 rules, all-must-pass, reason recorded on 0] Q: Do the two lists hold the same items with only their order changed?
- Scattered inserts [5 rules, first-match-wins, reason recorded on 0] Q: Are the new items spread over too many places for insert ops?
- All new items at the start / at the end [5 rules, all-must-pass, reason recorded on 0] Q: Can the new items be sent as one prepend or one append?
- Which insert operation [7 rules, first-match-wins, reason recorded on 0] Q: How are new items sent: one append, one prepend, or one op per item?
- Strip op statics [5 rules, first-match-wins, reason recorded on 0] Q: When the client already has the item template, what is removed from each op?
- Stream rules: snapshot and new items into operations [16 rules, first-match-wins, reason recorded on 0] Q: Given only old keys and hashes and the new items, which operations are sent, or do we give up?
- Stream update payload, slot by slot [6 rules, first-match-wins, reason recorded on 0] Q: What is written for each slot of an item in a stream 'u' op?
- Compaction: when a kept list is switched to stream mode [7 rules, first-match-wins, reason recorded on 0] Q: At the start of each render, which lists in the remembered tree have their items replaced by a snapshot?

## promises
- A nil ops list means 'send the whole list'; an empty one means 'no change'. Ops are never partial: if the list gives up, nothing built so far is sent. || CHECK: No type: both are []interface{}. Tests: TestGenerateRangeDifferentialOperations_NoChange, _NilInputs, TestGenerateRangeStreamOperations_NoChange, _ScatteredInsertFallback. The nested caller does not h || BROKEN BY: #113 (issue #111): removes were sent without their inserts because the scattered-insert check ran after removal ops were
- Ops come in a fixed order: removes, then updates, then inserts, then one reorder last. || CHECK: Tests only: TestGenerateRangeDifferentialOperations_UpdateAndReorder, _MultipleUpdatesAndReorder, TestGenerateRangeStreamOperations_MixedUpdateAndReorder; the TypeScript oracle tests in the root packa || BROKEN BY: 
- The key in an op is the same text the client finds on the row (decoded attribute value, or the item's _k). || CHECK: Tests: helpers_test.go (decoded keys), range_key_attr_test.go, internal/keys/generator_test.go. Fuzz invariant VerifyKeyStability (internal/fuzz/invariants/verifier.go). No runtime check. || BROKEN BY: #550 (escaped key never matched the row), #548 (key cut to its first part, issue #547), #617 (fixed-value attribute take
- Within one list every key is unique; if not, the list is sent whole. || CHECK: Runtime check hasRepeatedKeys on both paths. Test TestRangeStream_RepeatedKeysFallBack (repeated_keys_test.go). || BROKEN BY: #548: with repeated keys an edit landed in another row.
- New items in ops are rendered with the new list's item template, never the old list's. || CHECK: Runtime guard itemTemplatesDiffer; tests TestGenerateRangeDifferentialOperations_ItemTemplates, TestRangeElseThatIsARange (range_else_range_test.go). || BROKEN BY: #604: B's values were shown inside A's markup.
- A 'u' payload never carries statics at the item's own level; statics appear only inside a nested node whose shape is new. || CHECK: Fuzz invariant UpdateMinimality: updateHasItemStatics in internal/fuzz/invariants/verifier.go. Runtime: containsUnexplainedStatics, but only when the item's fingerprint did not change. Tests: range_it || BROKEN BY: #557 and #560 changed this promise (before them any statics forced a whole-list resend; those were size bugs, not wrong 
- An inserted item carries everything needed to draw it: its nested branch statics and its _k are not stripped. || CHECK: Tests: TestStreamInsert_PreservesNestedDynamicBranchStatics, _PreservesStaticOnlyBranchIdentity, _PreservesAutoKey (range_insert_strip_test.go). || BROKEN BY: Commit 5efb576f 'preserve AutoKey in PrepareTreeForClient strip path' (no PR number in the subject); #84 (conditional st
- The first items of an empty list arrive with the item template and the idKey metadata. || CHECK: Tests: TestGenerateRangeDifferentialOperations_EmptyToItems, _EmptyToItems_HasStatics, TestExtractRangeData_EmptyToItems_RangeStatics. || BROKEN BY: #76 (Range.Statics missing for empty-to-items).
- A reorder op lists every key of the new list, and the key set equals the old one. || CHECK: Runtime: sameKeySet guards both places that emit 'o'. Tests TestHasReordering, TestSameKeySet. || BROKEN BY: 
- After the ops are applied, the client's list has the same items in the same order as the server's new list. || CHECK: TypeScript oracle tests compare rebuilt HTML. Nothing checks order when items are added or removed and kept items also change places; two unit tests assert that no reorder is sent then. || BROKEN BY: 
- A stream snapshot has one hash per key, in render order. || CHECK: Runtime length check; test TestGenerateRangeStreamOperations_KeyHashLengthMismatch_ReturnsNil. Order is not checked. || BROKEN BY: 
- On the stream path oldByKey and oldItems are nil; helpers must read oldKeySet only. || CHECK: Nothing but a comment ('INVARIANT: oldByKey is nil on the stream path'). isPureReorderingCtx reads oldByKey and is simply not called on that path. || BROKEN BY: 
- While a list stays compacted, the client holds the exemplar's shape for every item. || CHECK: Comment on RangeStreamState.Exemplar (internal/build/types.go). Tests TestPrepareAgainst, TestExemplarShape, TestRangeItemFlipAllThenOne. || BROKEN BY: 
- Compaction never touches a list inside a list item, and never a list whose items hold lists. || CHECK: Tests TestTransitionToStreamMode_NestedRangesNotTransitioned, _HeterogeneousDefers, _EmptyDefers. || BROKEN BY: 
- Compaction runs on the remembered tree only after that tree's wire output was written, and under the template lock. || CHECK: Comments only: 'Caller must hold the lock' (transition.go) and 'would alias the wire output on the first render' (template.go). || BROKEN BY: 
- The stream path is asked before any code reads the old list's Items. || CHECK: Comment on handleMatchedRanges; RangeData.IsStreamMode centralises the test. No type separates the two forms. || BROKEN BY: 
- An unmatched list whose statics changed is still sent (whole), never dropped. || CHECK: Tests added with #489; root-package oracle tests. || BROKEN BY: #489: the update came out empty and the page stayed stale.
- Item hashes are stable byte for byte across versions and equal for equal slot values. || CHECK: Test TestFormatHashPart_ByteEquivalentToJSON (internal/keys). || BROKEN BY: 

## state
- Template.lastTree: The whole tree of the last update that produced changes, one per session clone. It is the old side of every diff.
- RangeData.StreamState (Keys, Hashes, Fingerprint, Exemplar): Per list in the remembered tree: item keys in order, one content hash per item, the shared statics fingerprint, and one item's shape without values.
- RangeData.Items being nil: The mode flag: Items nil plus StreamState set means 'compacted'. The same field also holds ops when the node is a changes tree.
- Cached structure fingerprint on each node: The node's structure hash, computed on first use. It does not cover list items, so compaction does not make it stale.
- Client's copy of the list (other area, named here because every op assumes it): Per list path: current items, item statics and the idKey.

## tangles
- nil versus empty is the only signal between the rule lists and their callers, and the callers disagree on it.
- A nil Items slice has three meanings: 'not a list', 'compacted list', and 'empty list built by hand'.
- The doc comment on GenerateRangeStreamOperations says nil means 'fall back to GenerateRangeDifferentialOperations'. The code sends the whole new list.
- Pairing computes which old list each new list matches, then nobody reads the answer.
- The signature is a debug print with magic values.
- Comments call a list node's Statics 'the outer wrapper'; the builder sets Statics and Range.Statics to the same first-item template.
- Rules about an item's 'own statics' cannot fire for built trees.
- The same field holds two different values: RangeData.Items is a list of items in a full tree and a list of ops in a changes tree.
- One list change has two wire shapes.
- The 'u' op means two different things depending on which path produced it.
- Much of the two paths is the same code written twice.
- 'Did this item change' is decided three ways.
- The kept-item decision is computed twice and split over two functions.
- The scattered-insert rule and the insert-choice rule test the same conditions in different orders, and correctness depends on where the first is called.
- No rule covers 'items added or removed AND kept items changed places'.
- Items that are not nodes are handled three ways.
- The statics check does not see what its comment says it sees.
- The statics check is skipped whenever the item's fingerprint changed, and the own-shape check is skipped whenever it did not.
- 'Stream mode' is not a lasting mode; it is a compaction of the old tree redone at every render.
- A state rewrite is timed by a pointer-sharing accident.
- Key decoding and the 'no key' sentinel differ between places that answer the same question.
- Docs describe an insert op the code does not emit.
- No rule in these four files says why it fired.
- Transformers that also decide.

## other kinds
- PAIRING: Code that decides which old thing is compared with which new thing, before any rule about the change runs.
- PREDICATE: A yes/no question about the data's shape that rules use as their condition; it has no action of its own.
- COMPACTOR: Code that rewrites remembered state into a smaller summary between two updates and produces no output.
- DISPATCHER: Code that picks which rule list runs, based on the form the remembered state is in, and turns the list's result into a place in th
- INDEX: A lookup built once per diff from the inputs and thrown away afterwards; it is not state.
- LIMIT: A fixed number that decides when a rule gives up.
- TEST-ONLY SURFACE: Exported functions that only tests (or the fuzz checker) call; they re-run the real predicates through a freshly built index.