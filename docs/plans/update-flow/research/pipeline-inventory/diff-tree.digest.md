# diff-tree
One function renders HTML, builds a full tree, and diffs it against the stored previous tree with about 60 rules spread over 15 functions. Three different tests answer "did the structure change" (root, nested node, list item). Several branches look unreachable in production, by reading only; no coverage run was done.
TAKES: Session data plus messages (untyped), joined into one data map by context.BuildDataMap (template.go, anchor `dataWithLvt := context.BuildDataMap`) | Parsed template, cached on the Template (`t.cachedParseTemplate`) | Rendered HTML string for this render (`currentHTML, err := t.renderHTMLWithData`). On the update path it is used only for the page title | Previous tree: `t.lastTree`, a full tree with statics. Its uniform lists may have been switched to stream mode (item bodies dropped, keys and hashes kept) by `diff.TransitionToStreamMode(t.lastTree)` | New tree: full tree with statics from `t.buildTreeWithCache`. Since PR #621 its root is never a list node (internal/parse/api.go, `tree = createWrapper(tree, ctx, WrapperNone)`) | Match table `rangeMatches map[string]string`: new list path to old list path, from `diff.FindRangeConstructMatches`. Only the keys are ever read
RETURNS: First render: the full tree itself, statics included. The same pointer is stored as lastTree (`t.lastTree = tree` then `return tree`) | Update: a changes tree, a TreeNode whose Dynamics hold only the changed slots. A slot value can be: text or number; a whole node with statics; a nested changes node without statics; a bare list of list operations; a map; or "" | Update, whole-tree replacement: the new tree pointer itself (`return newTree`) or a shallow struct copy of a node (`*changes = *newTree`) | Update, nothing changed: a fresh empty TreeNode (`return build.NewTreeNode(), nil`), which is written to the wire as `{}` | Title: `*string`, non-nil only when the page has a dynamic title and it is unsent or changed | Error: template execution error, or `tree generation failed: %w` on an update-time build failure

## transformers
- compareTreesAndGetChangesWithContext / compareTreesAndGetChanges: Builds the list match table once for the whole tree, then calls the diff with an empty path. Makes no choice. The only caller passes insideNewStructure=false.
- buildFieldPath: Joins a parent path and a slot number with a dot ("1.2"). Used only to look up the match table.
- extractTreeNodePair: Type-asserts two untyped slot values to nodes and reports whether both are nodes. The rule that uses the answer lives in the caller.
- Wrapper content extraction (first render only): Cuts the HTML inside the wrapper div out of the rendered page. Used as lastHTML and as input to the HTML-structure fallback tree.
- pageTitle: Reads the title text out of the rendered HTML.
- GrowDynamics / TrimDynamics around the slot loop: Pre-sizes the changes slot array and removes trailing empty positions afterwards. Gaps in the middle stay, because the position is the slot number on the wire.
- sendResponse (boundary, not in my files): Turns the returned tree into JSON bytes. It runs after the template lock is released. PrepareTreeForClient is NOT called here: the changes tree is sent as the diff produc

## hydrators
- BuildDataMap (called here; its body was not read): shape=The data map a template sees, including the `lvt` namespace. ; values=Session state, the messages map (errors and flash), the upload registry, the pending set.
- renderHTMLWithData: shape=The html/template compiled template. ; values=The data map from BuildDataMap.
- buildTreeWithCache (tree build): shape=The cached parsed template: statics plus numbered slots. ; values=The same data map.
- Statics re-attached to list operations: shape=The new list node's statics. ; values=The list operations just generated.

## rule lists
- buildTreeAndTitle: steps that always run [5 rules, independent, reason recorded on 2] Q: What happens on every render before and after the tree path is chosen?
- buildTreeAndTitle: which path [2 rules, first-match-wins, reason recorded on 0] Q: Is this render a first render or an update?
- generateInitialTreeWithoutRegistry [3 rules, first-match-wins, reason recorded on 1] Q: What tree does the first render send and store?
- generateDiffBasedTree [4 rules, first-match-wins, reason recorded on 1] Q: What does an update send, and when does lastTree move forward?
- Whole-node rules [4 rules, first-match-wins, reason recorded on 0] Q: Given the old and new version of one node, what goes into the changes tree?
- List-at-node rules [12 rules, first-match-wins, reason recorded on 0] Q: When the node itself is a list (or was one), are list operations or a whole-node replacement sent?
- Slot rules [4 rules, first-match-wins, reason recorded on 0] Q: For one numbered slot of the new node, is anything sent?
- New-slot rules [4 rules, first-match-wins, reason recorded on 0] Q: A slot is filled now and was not before: what is sent?
- Not-seen-before value rules [8 rules, first-match-wins, reason recorded on 0] Q: What is sent for a node or map the client has no statics for?
- Changed-slot rules [4 rules, first-match-wins, reason recorded on 0] Q: A slot was filled before and its value differs now: what is sent?
- Matched-list-at-slot rules [6 rules, first-match-wins, reason recorded on 0] Q: A slot holds a list that existed before: operations, whole list, or nothing?
- Nested-node rules [4 rules, first-match-wins, reason recorded on 0] Q: Old and new slot values are both nodes: send the whole node, a nested diff, "", or nothing?
- ClientNeedsStatics [3 rules, first-match-wins, reason recorded on 0] Q: Does the static shape of this node OR ANYTHING BELOW IT differ from last time?
- ownStructureChanged [4 rules, first-match-wins, reason recorded on 0] Q: Did THIS node's own statics or its own set of filled slots change, ignoring what is below?
- clientNeedsStaticsForValue [3 rules, first-match-wins, reason recorded on 0] Q: Same as ClientNeedsStatics, for two untyped slot values.
- hasDynamicsChanged [4 rules, first-match-wins, reason recorded on 0] Q: Is the set of filled slot positions on this node different?
- PrepareTreeForClient (strip rules) [9 rules, first-match-wins, reason recorded on 0] Q: What is left of a value once statics are removed?
- DeepEqual / TreeNodeEqual [10 rules, all-must-pass, reason recorded on 0] Q: Are two slot values the same, so the slot can be skipped?
- The two "is it empty" tests [6 rules, first-match-wins, reason recorded on 0] Q: Does a value count as empty?
- List shape tests [4 rules, first-match-wins, reason recorded on 0] Q: Is this value a list, and does it have items?
- List matching (outside my files; my rules depend on it) [4 rules, first-match-wins, reason recorded on 0] Q: Which new lists count as "the same list as before", so list operations may be used?
- Every statics decision in one place [12 rules, independent, reason recorded on 0] Q: Where is it decided that statics travel or are left out, and by which test?
- What "" means as a slot value [8 rules, independent, reason recorded on 0] Q: Which different things does the empty string stand for?
- When the diff comes back empty [4 rules, independent, reason recorded on 0] Q: Which paths end with an empty changes tree?

## promises
- Both trees given to the diff are full trees: every node carries its statics. || CHECK: By construction only: both entry points use one helper that asks for statics. The fuzz invariant VerifyTreeStructure checks statics count against slot count, and skips nodes without statics. || BROKEN BY: 
- A node's own statics change only when its set of filled slots also changes. || CHECK: Nothing in the diff. The nested path does not need it (ownStructureChanged compares statics directly). || BROKEN BY: PR #619 (an {{else}} branch merged into surrounding statics; fixed in the parser, not in the diff)
- An empty changes tree means the client needs no change at all. || CHECK: The TypeScript oracle fuzz tests (named in internal/fuzz/invariants/verifier.go `// NOTE: Diff correctness is validated by TypeScript oracle tests`). One property test, `TestCompareTreesAndGetChanges_ || BROKEN BY: PR #489 (unmatched list update came out empty); commit dc842a19, no PR number (statics-only change judged as no change)
- A slot that became empty, or that no longer exists, is covered by an outer rule that sends the whole node. || CHECK: Unit test `TestOwnStructureChanged` for the nested case; the comment on ownStructureChanged states it. Nothing ties the root rule to it. || BROKEN BY: 
- A node holding a list is sent whole when its recursive fingerprint changes, so an unmatched list is never dropped. || CHECK: Unit tests in internal/diff/own_structure_test.go and the oracle test TestNestedConditionalFlip named in the #556 commit message. || BROKEN BY: PR #489
- When a slot goes from text to a node, the node arrives with its statics, because the client dropped them when the slot became text. || CHECK: Unit tests in internal/diff/tree_compare_test.go; no type or runtime check. || BROKEN BY: PR #81 (in the older registry design, statics were not resent the second time a block appeared)
- A list giving way to its {{else}} text, or the reverse, at a node sends the whole new node. || CHECK: Unit tests in tree_compare_test.go. Since PR #621 these branches may be unreachable in production (see tangles). || BROKEN BY: commit a87fc41e, no PR number
- A bare list of operations in a slot is only sent for a slot where the client already holds that list. || CHECK: Nothing on the server. The match table says a list with the same statics existed somewhere, not that the client holds it at this slot. || BROKEN BY: 
- Stripping keeps a list item's key (AutoKey) and the list metadata. || CHECK: Tests in internal/diff/range_insert_strip_test.go and range_statics_swap_test.go (named in the fix commit). || BROKEN BY: commit 5efb576f, which says "Fixes #413"
- Stripping never removes a statics-only child node; it is kept whole. || CHECK: Unit test `TestPrepareTreeForClient_StaticOnlyConditionalBlocks`. || BROKEN BY: PR #84
- ClientNeedsStatics is deterministic; a nil old node gives yes; a nil new node gives no. || CHECK: Property tests `TestClientNeedsStatics_Property_Deterministic`, `_NilOldAlwaysTrue`, `_NilNewAlwaysFalse`. || BROKEN BY: 
- An update never carries statics for structure the client already has. || CHECK: Fuzz invariant `VerifyUpdateMinimality` / `hasUnexpectedStatics`. It checks only nested operations and allows any statics-carrying node in a slot. || BROKEN BY: 
- lastTree is exactly what the client holds: the client applied every tree this Template returned. || CHECK: Nothing. lastTree moves forward before the bytes are written; there is no acknowledgement. The doc comment on buildTreeAndTitle accepts the loss. || BROKEN BY: 
- Renders on one Template do not overlap, including the JSON encoding that happens after the lock is released. || CHECK: Callers only: a mutex per cached HTTP template and one Template per connection. Nothing in Template itself. || BROKEN BY: 
- Nobody changes a node's structure after its fingerprint was first read. || CHECK: Nothing. The stream-mode switch changes list items after caching; it is safe only because items are not part of the fingerprint. || BROKEN BY: 
- ownStructureChanged is never called with a nil node. || CHECK: Nothing. Both callers pass values that came from a successful type assertion; a typed nil pointer in a slot would panic. || BROKEN BY: 

## state
- lastTree: The last full tree (with statics) that produced a non-empty result. Nil on a fresh clone. Lists inside it may be in stream mode.
- hasInitialTree: True once a tree was built from the parsed template. It is the only switch between first-render and update paths.
- lastHTML: Wrapper content of the first render. Cleared once the tree path works.
- lastTitle and titleSent: The title text last returned, and whether one was ever returned.
- Stream state inside lastTree lists: Per list: item keys, item content hashes, one statics fingerprint and one item's shape. Item bodies are dropped.
- Cached structure fingerprint on every node: The node's recursive structure hash, computed on first use.
- cachedParseTemplate and cachedBodyContent: The parsed template used for tree building. A clone shares it with the master.
- Template lock: Mutual exclusion for all the state above.
- Match table (lives for one update only): New list path to old list path. Not kept between updates.

## tangles
- One question, three tests. "Did this node's structure change, so it must be sent whole?" is answered differently at the root, at a nested node, and at a list item.
- nil and empty mean different things in one place and the same thing in the other.
- Several branches look unreachable in production, by reading only. No coverage run was done, so confirm before deleting anything.
- The comment and the code disagree about what happens after a failed first build.
- The empty string has at least seven meanings, two of them opposite.
- handleStaticOnlyChanges promises something its output cannot carry.
- Four tests for "empty" that do not agree.
- PrepareTreeForClient is named like a transformer but is a rule list, and it is not what strips statics on the update path.
- The tree that is sent shares memory with the tree that is stored.
- A state change at the start of each render changes what "equal" means for the diff.
- One function does the work of three phases and updates state.
- The full HTML page is rendered on every update, but the update path uses it only for the title.
- The match table stores an old path that nobody reads, and matches by printed text.
- The same job is written twice with different behaviour: a matched list at a node and a matched list at a slot.
- ClientNeedsStatics says yes for a missing old node, but the diff does not act on it.
- The node rules cannot say "remove".
- Almost no rule records why it fired.
- A doc comment sits on the wrong function.
- Untyped slot values force every rule to start with a type check.

## other kinds
- PREDICATE: A yes/no question about one or two values, with no action; rules use it as their "when".
- GUARD: A cheap check that stops work early when there is nothing to do, and changes no output by itself.
- STRIPPER (the reverse of a hydrator): Code that takes a full tree and removes the shape (statics), keeping the values.
- MATCHER (index computed once per update): Code that pairs things in the old tree with things in the new tree before any rule runs, so rules can look the answer up.
- FALLBACK: A safe, larger answer used when the precise answer cannot be produced: send the whole thing.
- CACHE: A value computed once and reused, which must be dropped if its input changes.
- OBSERVER: Code that records what happened and has no effect on the result.
- NAME ALIAS: A second name for a type from another package; no behaviour.