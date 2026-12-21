# build-range-keys
Each render rebuilds every list from scratch: it renders each item, keeps only the first item's statics, picks one key scheme for the whole list from four ordered rules, and records no reason; nothing is remembered between renders except a per-node fingerprint cache.
TAKES: Parsed range node (text/template RangeNode: list expression, body, optional {{else}} body, declared variables) | Page data and current dot value | Variable scope (varContext) inherited from the enclosing template | Build context (build.Context: whether statics should be included) | Per-item tree (TreeNode with statics, slot values and a wrapper tag) returned by walkAST for each item | Any tree (for the two fingerprint functions) | An item's slot values (for the content hash functions)
RETURNS: List node: TreeNode with Range.Items (one stripped TreeNode per item: slot values plus AutoKey), Range.Statics (first item's statics), Statics (same, only if context includes statics), Metadata.IDKey ('_k' or a slot number) | Empty list node: TreeNode with Range.Items empty, Range.Statics nil, no Metadata | Else node: a conditional wrapper TreeNode around the rendered {{else}} body; not a list node | Error (ParseError or 'range item N error') | Structure fingerprint: 16 hex characters | Statics fingerprint: 16 hex characters | Content hash: 12 hex characters (item key) or raw uint64 (stream-mode change detection in diff)

## transformers
- extractCollection: Evaluates the range expression against the current dot and returns the collection value; wraps a failure in a ParseError that names the expression.
- isEmpty: Says whether a value is nil or a slice, array or map with zero entries. Other kinds are never 'empty'.
- sortMapKeys: Puts map keys in a fixed order so the same map gives the same item order on every render.
- extractItemDynamics: Copies an item tree's slot values and AutoKey into a new node. Drops the item's statics, wrapper tag, range and metadata. Nested nodes are shared, not copied.
- generateItemHash / GenerateItemHashFromSlice / buildHashParts / hashParts: Turns an item's slot values into a 12-hex-character key: each non-nil slot becomes 'index:JSON', parts are joined with '|', hashed with FNV-1a 64-bit, cut to 12 character
- ItemHashUint64: Same input encoding as the content hash, but returns the full 64-bit number. Used by the diff stage for stream-mode change detection, not for keys.
- GenerateItemHash (map version): Hashes a map of slot values, skipping '_k'. Only tests call it today; production uses the slice version.
- formatHashPart / appendJSONValue / appendJSONString / needsJSONEscape: Writes one slot value as the bytes encoding/json would produce, with fast paths for plain strings, integers and booleans.
- CalculateStructureFingerprint: Turns a tree into 16 hex characters that depend on statics, which slots are filled, nested nodes and a list's item statics, but not on values.
- CalculateStaticsFingerprint: Same as the structure fingerprint but ignores every slot that does not hold a nested node. Used by diff to test whether all items of a list share one shape.
- detectIDKey / hasExplicitKeyAttribute: Two thin views of keys.FindKeyAttr: one returns the slot number (0 when nothing found), the other returns found or not.
- PositionKey: Turns a slot number into its string form ('0'..'99' from a table, else strconv).
- soleNestedChild: Returns the one nested node among a node's slots, or nil when there are none or more than one. Slots holding plain values are ignored.
- allDistinct: Says whether a list of keys has no repeats.

## hydrators
- Render one item from the range body: shape=The range body template (node.List), always walked with statics switched on (contextWithStatics), whatever the ; values=One collection entry as dot, plus the index or map key, plus variables copied from the enclosing scope.
- Bind the range variables for one item: shape=The variable names the range declares ({{range $i, $v := ...}}) plus the inherited scope. ; values=The item, and the slice index or map key.
- Render the {{else}} body of an empty list: shape=The {{else}} body template. ; values=The page data and scope outside the list (there is no item).
- Build the full key-attribute text for one item: shape=The item's statics from the opening of the key attribute value to its closing quote, for example data-key="row ; values=The item's slot values from the key slot onward; nested nodes are flattened by walking their own statics and s

## rule lists
- Which path builds this list [5 rules, first-match-wins, reason recorded on 2] Q: Given the value of the range expression, what does the stage do?
- Empty list and {{else}} [2 rules, first-match-wins, reason recorded on 0] Q: What node stands in for a list that has no items?
- Sequential or parallel item building [5 rules, first-match-wins, reason recorded on 2] Q: Are the items of a slice built one after another or on several goroutines?
- Variables bound for each item [4 rules, first-match-wins, reason recorded on 0] Q: What do dot and the range variables hold while one item is rendered?
- Assembling the list node [7 rules, independent, reason recorded on 0] Q: Given the rendered items, what goes into the list node?
- Choosing the key scheme for a list [5 rules, first-match-wins, reason recorded on 0] Q: Where does each item's key come from, and what idKey tells the client?
- Finding a key attribute in statics [5 rules, first-match-wins, reason recorded on 0] Q: Which static ends inside the value of a key attribute?
- Is the key value composite [5 rules, first-match-wins, reason recorded on 0] Q: Is the key attribute's value more than one lone string slot, and if so what is its full text?
- Text of one slot inside a key value [5 rules, first-match-wins, reason recorded on 0] Q: How is a slot value written into a composite key?
- Key seen through a wrapper [8 rules, first-match-wins, reason recorded on 0] Q: For an item with no key attribute of its own, is there a keyed element inside it?
- All-or-nothing key collection [4 rules, all-must-pass, reason recorded on 0] Q: Does every item of the list give a key of this kind?
- Map key order [6 rules, first-match-wins, reason recorded on 0] Q: Which of two map keys comes first?
- What goes into an item's content hash [6 rules, first-match-wins, reason recorded on 0] Q: How is each slot value written before hashing?
- What the structure fingerprint covers [8 rules, independent, reason recorded on 0] Q: For one node, what is fed into the hash that decides whether the client's cached statics still fit?
- What the statics fingerprint covers [2 rules, independent, reason recorded on 0] Q: How does the second fingerprint differ from the structure fingerprint?

## promises
- Every item of a list has the same statics and the same number of slots as the first item. || CHECK: Nothing at runtime and no type. Test: TestStdlibParity_RangeItemsMixWith rebuilds items from the shared statics and compares with html/template. The promise is kept by walkBranch giving every {{if}}/{ || BROKEN BY: #542 ({{with}} gave items one slot more or fewer); #75 (first attempt: per-item statics map, later removed)
- A non-empty list node always carries its item statics in Range.Statics, even when the build context says to leave statics out. || CHECK: Tests TestRangeStaticsAlwaysPopulated and TestRangeStaticsEmptyToItems. No type. || BROKEN BY: #76
- Every list item has at least one slot, so its content survives being reduced to slot values. || CHECK: Tests in internal/parse/issue554_test.go (TestRangeInsideATagUnchanged) and the nested-range parity tests. No runtime check. || BROKEN BY: #554 / PR #555 (an item whose whole body was a nested list lost its content)
- An empty list's {{else}} text takes exactly one slot, the same slot the list takes when it has items. || CHECK: Tests TestHandleEmptyRange_WithElse and the range-switch tests that compare the client with html/template. No runtime check. || BROKEN BY: #619
- An empty list without {{else}} is still a list node (Range set, Items empty and not nil). || CHECK: Tests TestHandleRange_EmptySlice and TestHandleEmptyRange_NoElse. The nil-versus-empty difference is not typed. || BROKEN BY: 
- Keys are unique within one list. || CHECK: Guaranteed by construction only for content-hash keys (suffixes) and through-wrapper keys (allDistinct). Not checked for slot-number keys or composite keys. Diff checks at runtime (rangeContext.hasRep || BROKEN BY: #547 / PR #548 (composite data-key cut to its first part); #554 / PR #555 (equal items hashed the same)
- All items of one list use the same kind of key; kinds are never mixed. || CHECK: By construction in allItemKeys (all-or-nothing). Tests in internal/parse/wrapper_kind_test.go. || BROKEN BY: 
- The same item keeps the same key from one render to the next. || CHECK: Fuzz invariant VerifyKeyStability (FuzzKeyStability), which only looks at items whose slot 0 holds an ID. Nothing covers content-hash keys, which change with content by design, or a list switching bet || BROKEN BY: #497 / PR #504 (wrappers guessed from shape); #505 / PR #507 (keyed element two wrappers down fell back to hashes)
- idKey tells the client where each item's key is: '_k', or the number of a slot that holds the key as a string. || CHECK: Tests TestBuildRangeTreeWithStatics_AutoKey and TestBuildRangeTreeWithStatics_ExplicitKey_NoAutoKey. Nothing checks that the slot holds a string. || BROKEN BY: #617 (a fixed-value id="list" made the next slot the key; server fell back to a hash the client never got)
- An attribute with a fixed value is never taken as a key. || CHECK: Test TestFindKeyAttr ('id with a fixed value', 'data-testid with a fixed value'). || BROKEN BY: #617
- A key's text equals what the browser holds in the DOM attribute. || CHECK: Only for slot-number keys, where diff HTML-unescapes the value. Composite and through-wrapper keys are built in parse from escaped text and nothing unescapes or tests them (read from code; not run). || BROKEN BY: #550 (fixed for slot-number keys only)
- A map is visited in the same order on every render. || CHECK: Test TestRangeMapKeysSorted. || BROKEN BY: #554 / PR #555
- Items come out in input order, also when built in parallel. || CHECK: By construction (each worker writes its own indexes). No test names the parallel path; any test or benchmark with 256 or more items exercises it. || BROKEN BY: 
- A list whose items must be evaluated in order (variable assignment) is never built in parallel. || CHECK: Test TestStdlibParity_AssignInsideScopes ('many items, in order') for assignments in the body. The range's own '=' expression with 256 or more items has no test and is not covered by the check. || BROKEN BY: #608
- Walking an item writes no shared state: the context, evaluator and parsed template are read-only. || CHECK: A comment only ('verified by grep'). No type, no race test that names it. || BROKEN BY: 
- Parser-made wrappers carry a tag that survives list merging and cloning. || CHECK: Tests TestWrappedItemKey_RequiresTheMarker, TestWalkList_CarriesWrapperAcrossTheMerge, TestWalkList_WrapperSurvivesSurroundingText. || BROKEN BY: #497 / PR #504
- Equal structure fingerprints mean the client's cached statics still fit the new tree. || CHECK: Unit tests in internal/build/fingerprint_test.go, including a 10k no-collision test. Nothing checks structure inside list items, which the fingerprint skips. || BROKEN BY: 
- A fingerprint is never the empty string for a real tree; '' is reserved. || CHECK: Tests TestCalculateStructureFingerprint_EmptyTree and _NilTree. || BROKEN BY: 
- The content hash's byte encoding of values never changes between versions. || CHECK: Test TestFormatHashPart_ByteEquivalentToJSON. || BROKEN BY: 

## state
- No key state: Nothing. Key choice reads only the current render's items. Keys from the previous render are never consulted when new keys are chosen.
- Cached structure fingerprint on each tree node: The node's 16-character structure fingerprint, or '' meaning 'not computed'. It lives as long as the node, so the previous tree carries it into the ne
- Item keys and item hashes kept in the previous tree: Each item's _k in the previous tree, and in stream mode the list of keys and 64-bit content hashes.
- Client's idKey per list: For each list path, the idKey string sent in the list's metadata.
- Process-wide tables: The list of key attribute names, the shared [''] statics slice, and cached slot-number strings. Fixed after start-up; not per update.

## tangles
- buildRangeTreeWithStatics does five jobs in one function.
- The key rule is implemented in three places that must agree.
- Server and client hold different lists of key attributes.
- The key table is matched by suffix on raw text, so most of it is redundant and it matches more than it names.
- The value 0 means both 'key is in slot 0' and 'no key found'.
- The key scheme is chosen from the first item only, and item statics are never compared.
- 'Not available' is signalled by ('', false) or (nil, false) with no reason, for many different causes.
- The wrapper tag means 'this list had exactly one wrapped child', not 'this node is a wrapper'.
- A comment in wrappedItemKey disagrees with the code about {{with}}.
- createWrapper's comment says every wrapper is tagged there, but two callers ask for an untagged one.
- compositeKey is a second small renderer inside the parse package, and it skips the HTML unescape that diff applies to slot keys.
- An empty list has two unrelated shapes depending on {{else}}.
- A list node stores its item statics twice, and one copy depends on the build context.
- The zero-items branch of buildRangeTreeWithStatics repeats handleEmptyRange and cannot be reached through handleRange.
- The parallel decision misses the range's own assignment form.
- The per-item variable hydrator writes to outer scopes as a side effect.
- The structure fingerprint is described as covering everything below a node, but it skips list items.
- Two near-identical fingerprint walkers, a wire fingerprint field nothing sets, and an invalidate function nothing calls.
- A content hash is used as identity, so identity changes with content and with position.
- RangeData.Items holds two different kinds of thing under one untyped field.

## other kinds
- FACTORING (the reverse of a hydrator): Code that takes many filled items and separates them into one shared shape plus per-item values.
- SHAPE REPAIR: Code that changes a value's shape so that an assumption of a later step holds, without changing what it renders.
- RECOGNISER: Code that infers meaning from static HTML text by string search instead of from the parsed template.
- SCHEDULER: Code that decides how work is split over goroutines, with no effect on the result.
- GUARD: A check that stops the stage with an error or a safe empty answer when the input cannot be handled.
- CACHE: A stored result of a pure computation, kept only to save time.
- TABLE (fixed setting): A constant or list that rules read but that is not itself a rule.