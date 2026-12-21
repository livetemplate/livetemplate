# build-walk
One recursive walk joins the parsed template (shape) with session data (values) into a full tree of statics and slots. The walk remembers nothing between updates. Its central promise is "every construct fills exactly one slot in its parent, whatever the data"; that promise lives only in conventions and tests, and three recent fixes (#542, #619, #621) were places where it did not hold.
TAKES: Parsed template: *parse.Template (internal/parse/api.go, 'type Template struct'). Go's text/template parse tree, a pre-reflected function table (builtins) and a registry of recursive template bodies. Non-recursive {{template}} calls are already inlined before this stage. | Session data: interface{}. Any Go value; it is the root 'dot' that expressions read from. | Build context: *build.Context (internal/build/types.go, 'type Context struct'). In production it is always the first-render context from template.go 'func (t *Template) newBuildContext', so statics are always built. It also carries DevMode and MaxInvocationDepth. | Walk-time only: the variable scope (*varContext, internal/parse/vars.go) and the evaluated value of one expression (interface{}).
RETURNS: Full tree: *build.TreeNode. Statics holds N+1 strings, Dynamics holds N slots. A slot holds one of: an HTML-escaped string; the empty string "" (branch not taken, no else); a nested *TreeNode (branch body or invoked template body); a *TreeNode with Range set (a list). | Range node (built in range.go, placed by this stage): *TreeNode with Range.Items (one *TreeNode per item holding only Dynamics and AutoKey), Range.Statics (the first item's statics), Metadata.IDKey. Its own Statics field repeats the item statics. | Error: a chain of *ParseError (internal/parse/errors.go). No partial tree is returned. template.go 'falling back to HTML structure-based tree' then builds a different kind of tree and logs a warning. | Internal note on a node: Wrapper (build.WrapperKind). Never serialised, never fingerprinted; read later by wrappedItemKey in internal/parse/keys.go.

## transformers
- createSingleDynamicTree: Turns one string into a node with statics ["", ""] and that string in slot 0.
- createWrapper: Turns a child tree into a node with statics ["", ""], the child in slot 0, and the given wrapper tag. Same shape as a field node.
- createEmptyConditionalWrapper: Returns a node with statics ["", ""] and "" in slot 0. It carries no wrapper tag despite its name.
- createEmptyTree: Returns a node with one empty static and no slots (a bare node when statics are off).
- valueToString: Turns an evaluated Go value into the string stored in a slot. It contains a type-ordered rule list (see rule list 'valueToString').
- formatPipe: Turns a pipe into its source text, for error messages only.
- evalNumber: Turns a number literal into a Go number (see rule list 'evalNumber').
- deref / unwrapInterface: Follow pointers and interfaces down to the concrete value; a nil on the way gives an invalid value.
- precomputeBuiltins: Merges the built-in functions with the page's own functions into one lookup table. Page functions win on a name clash. Runs at parse time.
- PositionKey: Turns a slot number into its wire key ("0", "1", ...).
- TreeNode.MarshalJSON: Turns a node into the wire map: "s", numbered slots, "_k", "f", "d", "m". Skips nil slots. Does not emit Wrapper.
- TreeNode.ToMap / convertValueToMap: Second serialiser: turns a node and everything nested in it into plain maps. Differs from MarshalJSON for range statics (see tangles).
- TreeNode.Clone: Deep copy from a named field list. Carries Wrapper and dynamicCount; shares the stream Exemplar; does not copy the cached fingerprint.
- TrimDynamics / GrowDynamics: Resize the slot slice (drop trailing nils, or pre-grow). Called by the diff stage, not by the walker.
- contextWithStatics: Returns a context that is guaranteed to build statics. Used by range.go for item walks. In production it always returns the same context unchanged.
- Context.WithPath: Returns a context copy with a longer CurrentPath. No production caller.

## hydrators
- The walk as a whole (BuildTree -> walkAST): shape=The parsed template: text nodes become statics, each construct becomes one slot position. ; values=Session data, read through the expression evaluator (evalPipe) and the walk-time variable scope.
- walkList (merge children into parent): shape=The parent's statics array being built: starts as one empty string and gains one string per slot. ; values=Each child's tree: its statics are glued on, its slot values are copied into the parent's next slots, renumber
- handleAction (field slot): shape=Statics ["", ""] with one slot. ; values=The pipe evaluated against the current dot and variables, then valueToString.
- walkBranch (if / with / range-else slot): shape=One slot in the parent. ; values=The tree of the chosen branch, or "" when there is no branch to take.
- invokeTemplate (recursive template body): shape=The registered body of the named template (evaluator.templates). ; values=The value of the call's argument pipe, read from the caller's dot; nil when there is no argument. No caller va
- buildRangeItemVarCtx (range variables): shape=The names declared in the range pipe ({{range $i, $e := ...}}): zero, one or two. ; values=The item and its index or map key, plus a copy of all variables of the outer scope.
- createWithBodyVarCtx (with scope): shape=A new scope: root data, variables, dot, link to the outer scope. ; values=Variables copied from the outer scope; dot is the with value; root is the outer root, or the data if no outer 
- registerVarDeclaration (variable binding): shape=The names on the left of ':=' or '='. ; values=The right-hand pipe, evaluated once against the scope's dot.
- callFunc + convertArg (function call): shape=The Go function's parameter list (fixed or variadic). ; values=Evaluated arguments, with the piped-in value appended last.
- TreeNode.UnmarshalJSON / FromMap: shape=The TreeNode struct. ; values=A wire-format JSON map.

## rule lists
- walkAST: which handler for which template node [10 rules, first-match-wins, reason recorded on 1] Q: What kind of template node is this, and who builds its tree?
- walkList: how one child is merged into the parent [12 rules, first-match-wins, reason recorded on 1] Q: For each child of a list, what does it add to the parent's statics and slots?
- Tree shape per template construct (derived from the handlers) [15 rules, independent, reason recorded on 0] Q: What does each construct produce, and how many slots does it fill in its parent?
- When a wrapper node is created [6 rules, independent, reason recorded on 0] Q: Which code gives a child tree a slot of its own, and what tag does it get?
- handleIf / selectBranch / walkBranch [5 rules, first-match-wins, reason recorded on 2] Q: Which branch of an {{if}} is built, and in what shape?
- handleWith [3 rules, first-match-wins, reason recorded on 1] Q: Does a {{with}} run its body or its else, and with which dot?
- invokeTemplate [6 rules, first-match-wins, reason recorded on 2] Q: May this recursive {{template}} call run, and with what data?
- Variable scope rules [16 rules, independent, reason recorded on 3] Q: Where is a variable stored, who can see it, and when does a new scope start?
- evalPipe [4 rules, first-match-wins, reason recorded on 1] Q: How is a pipeline such as {{.A | f | g}} turned into one value?
- evalCommand: dispatch on the first word [12 rules, first-match-wins, reason recorded on 3] Q: What kind of expression is this command?
- Finishing a field, chain or variable: bare value or call [5 rules, first-match-wins, reason recorded on 1] Q: After the value is found, is it returned as it is or called with arguments?
- resolveFieldChain: one step per field name [10 rules, first-match-wins, reason recorded on 2] Q: Given a value and the next name in .A.B.C, what is the next value?
- Calling a method found on a value [8 rules, first-match-wins, reason recorded on 3] Q: Is a method called now, kept for later, or rejected?
- evalFunctionCall and and/or short circuit [6 rules, first-match-wins, reason recorded on 1] Q: How is a function call evaluated?
- evalArg: dispatch on the argument's kind [9 rules, first-match-wins, reason recorded on 2] Q: How is one argument of a call turned into a value?
- callFunc [7 rules, first-match-wins, reason recorded on 4] Q: Can this function be called with these arguments, and what is the result?
- convertArg [5 rules, first-match-wins, reason recorded on 0] Q: How is one argument made to fit a parameter type?
- valueToString [5 rules, first-match-wins, reason recorded on 0] Q: What text goes into a slot for this value?
- isTrue (used by {{if}}, and, or, not) [7 rules, first-match-wins, reason recorded on 0] Q: Is this value 'true' for a condition?
- isZeroValue (used by {{with}} only) [7 rules, first-match-wins, reason recorded on 0] Q: Is this value 'empty', so that {{with}} takes its else branch?
- evalNumber [5 rules, first-match-wins, reason recorded on 0] Q: Which Go number type does a number literal become?
- TreeNode.SetDynamic [5 rules, first-match-wins, reason recorded on 0] Q: What happens when a value is stored in a slot?
- isTreeCompatible [11 rules, first-match-wins, reason recorded on 0] Q: May this Go value sit in a slot as it is?
- Context.ShouldIncludeStatics [4 rules, first-match-wins, reason recorded on 0] Q: Should this walk build statics?
- contextWithStatics [3 rules, first-match-wins, reason recorded on 0] Q: Which context do range item walks use?
- BuildTree entry [3 rules, first-match-wins, reason recorded on 1] Q: What does the entry point add around the walk?
- TreeNode wire keys (MarshalJSON) [8 rules, independent, reason recorded on 0] Q: Which fields of a node reach the wire, under which key?
- GetStructureFingerprint (cache rule) [3 rules, first-match-wins, reason recorded on 0] Q: Is the structure fingerprint computed or reused?

## promises
- Every construct fills exactly one slot in its parent whatever the data: field, if, with, range (with or without else), recursive template. Text, comments and declarations fill none. || CHECK: Tests only: TestStdlibParity_RangeItemsMixWith (internal/parse/stdlib_parity_test.go) and the range-switch tests. No type and no runtime check enforce it. || BROKEN BY: #542 ({{with}} returned its body unwrapped, or no slot when empty, so item values shifted one slot); #619 (a range's {{e
- A node that has statics has exactly one more static than slots, with no gaps. || CHECK: Fuzz invariant VerifyTreeStructure (internal/fuzz/invariants/verifier.go) and checkTreeInvariant in tree_test.go. At run time only the pad-up loop in walkList ('for len(statics) <= dynamicIndex'); too || BROKEN BY: None named in these files' git log.
- The root tree is never itself a range node, and neither is a range item: a list always sits in a numbered slot. || CHECK: Run-time fix-ups after the fact: api.go 'if err == nil && tree.HasRange()' and range.go 'if items[i].tree.HasRange()'. Tests added with each fix. || BROKEN BY: #621 (a page that is only a list showed one empty item on live update); #554/#555 (an item whose whole body is one range
- After the walk a slot holds only: an escaped string, the empty string, or a nested tree (ordinary or range). || CHECK: Nothing precise. The field type is interface{}. SetDynamic's run-time guard only turns raw structs, channels and functions into strings, and also lets through numbers, bools, maps and slices that the  || BROKEN BY: #74 (a raw struct reached a slot and the client failed with 'Object value reached string conversion').
- Text in a slot is already safe to insert as HTML: escaped, or one of html/template's trusted types passed through. || CHECK: TestStdlibParity_HTMLEscaping and TestStdlibParity_SafeTypes. A known difference from html/template is pinned by TestStdlibDivergence_URLWithAmpersand. Escaping does not depend on where the slot sits  || BROKEN BY: None named in the log. SetDynamic's coercion path (fmt.Sprintf "%v") bypasses escaping.
- The tree, when rendered, gives the same output as html/template would for the same template and data. || CHECK: internal/parse/stdlib_parity_test.go (many TestStdlibParity_* tests) and the fuzz TypeScript oracle. No run-time check. || BROKEN BY: #608 (assignment inside range/with lost); #555 for issue #554 (and/or evaluated every argument, map order, repeated valu
- A wrapper tag is set only by createWrapper, survives walkList's merge when exactly one child carried it, survives Clone, and never reaches the wire or the fingerprint. || CHECK: internal/parse/wrapper_kind_test.go (TestWalkList_CarriesWrapperAcrossTheMerge, TestWalkList_WrapperSurvivesSurroundingText, TestWrappedItemKey_RequiresTheMarker) and internal/build/types_test.go. || BROKEN BY: #504 for issue #497 (wrappers were guessed from shape; an earlier revision made the tag depend on template whitespace).
- Statics are always built: every tree handed to the diff is a full tree. || CHECK: Nothing. It holds because template.go newBuildContext always calls build.NewContext(). contextWithStatics forces it again for range items. || BROKEN BY: None named in the log.
- The walk does not write to the Context, the parsed template or the function table, so range items can be walked in parallel. || CHECK: A comment in helpers.go contextWithStatics ('verified by grep of internal/parse/*.go') and race-detector tests. No type makes Context read-only. || BROKEN BY: #608 (variable assignments made items depend on order; fixed by assignsVars forcing the sequential path).
- The shared slices defaultFieldStatics and defaultEmptyStatics are never changed in place. || CHECK: A comment only ('assign to tree.Statics only; never mutate elements directly'). || BROKEN BY: None named in the log.
- On any error the walk returns no tree; nothing partial reaches the diff. || CHECK: Code structure (every error path returns nil, err) and tests. The fallback itself is logged with slog.Warn. || BROKEN BY: None named in the log.
- Recursive template calls stop at a fixed depth (default 128, or WithMaxTemplateDepth). || CHECK: Run-time check in invokeTemplate; internal/parse/flatten_cycle_test.go. || BROKEN BY: None named in the log (introduced with recursive template support, c02ddb38).
- TreeNode.dynamicCount equals the number of non-nil slots. || CHECK: Self-repair only: SetDynamic recounts when the counter is 0 but a slot is filled; DynamicLen recounts when the counter is 0. || BROKEN BY: Not a bug fix, but nodes built by struct literal or by copying Dynamics directly (range.go extractItemDynamics) leave it
- A given template has the same number of slots at each level for every data value, so two renders of the same template are comparable slot by slot. || CHECK: Tests only. The one exception is built in: a list whose only node is a range returns the range node itself. || BROKEN BY: #542, #619, #621 (same root cause as the first promise).

## state
- None inside the walker: The walk keeps nothing from one update to the next. Each update builds a fresh full tree from the parsed template and the data.
- The previous full tree (Template.lastTree): The tree this stage returned last time, kept per session as the baseline. Owned by the next stage, listed here because it is this stage's output.
- Cached structure fingerprint on a node: The node's structure hash, computed on first request. Lives as long as the node, so it lasts between updates on the kept tree.
- Parsed template (ast, builtins, registry): The parse tree, the merged function table and the recursive template bodies.
- Process-wide read-only tables: Built-in functions, the 'nothing piped in' marker, two shared statics slices, and slot-number strings 0 to 99.
- Variable scope chain (one walk only): Variables, current dot, root data, link to the outer scope, and which names this scope declared. Dropped when the walk ends.
- Invocation depth (one walk only): How many recursive template calls are open on the current path.
- Context.ClientStructures and CurrentPath (unused): Meant to remember which structures the client already has, per path.
- dynamicCount on a node: Count of non-nil slots, kept beside the slice.

## tangles
- walkList does five jobs in one loop: starts a variable scope, runs declarations, merges child trees, counts wrapper tags, and short-cuts a lone range.
- The lone-range rule: a list with exactly one node that is a range returns the range node itself, and four separate callers repair the result.
- 'Child has no statics' is the signal for 'skip this child', and it also drops the child's slots.
- The wrapper tag does not mean 'this is a wrapper'. createWrapper is called with WrapperNone at two sites; createEmptyConditionalWrapper is untagged; walkList copies the tag onto a merged list that may hold text and other slots.
- A wrapper, a field and a false branch all have the same shape (statics ["", ""], one slot), and the wrapper node itself is thrown away by the merge.
- Three different values mean 'renders nothing': the string "" (no branch to take), a nested tree with statics [""] (empty branch body), and a range node with zero items.
- One slot switches between a range node and an ordinary tree when a {{range}} with {{else}} goes from empty to filled.
- Stale comments say {{with}} does not wrap.
- 'Is this value empty?' is written three times with different answers: isTrue for {{if}}, isZeroValue for {{with}}, isEmpty for {{range}}.
- Variable scoping depends on the construct and on whether an outer scope happens to exist.
- Declarations inside {{if}} and {{with}} pipes are silently ignored; only range pipes and stand-alone actions bind variables.
- Two parameters carry the current data: 'data' and 'varCtx'. Every handler calls dot(data, varCtx) to pick one.
- valueToString's comment says it matches html/template escaping, but it escapes the same way everywhere.
- resolveFieldChain returns nil with no error for three different situations: nil pointer mid-chain, missing struct field, missing map key.
- A private marker value (sentinel) means 'nothing was piped in', and 'pipeArg != sentinel' is tested in six places.
- The 'bare value or call' rule is written three times and has drifted: only the field form returns nil for a nil receiver with arguments.
- One struct, TreeNode, plays four roles: ordinary node, range node, range item, and (later) changes tree.
- Two serialisers for the same node disagree on range statics.
- SetDynamic is a setter that also guards, coerces, grows the slice and repairs a stale counter.
- The Context carries a second, unused mode and unused fields.
- assignsVars sits with the variable code but is a scheduling decision for the range builder.
- GetDynamics mixes the item key "_k" into the map of slots.
- Errors record what failed but not where in the template source.
- A build error is recovered by switching to a different kind of tree for the session.

## other kinds
- EVALUATOR: Code that computes one Go value from one template expression and the current data, and knows nothing about trees or slots.
- SCOPE: The variables, current dot and root data visible at one point of the walk; it lives for one walk only and is never kept between up
- GUARD: A check that stops the walk with an error, or silently repairs a value, to protect a later stage.
- SHAPE TAG: A note attached to a value that records how it was produced, for a later rule to read; it is never serialised and never changes th
- CACHE: A value computed once and reused; removing it would change speed but not results.
- SCHEDULING HINT: A read-only scan of the template that decides in what order work runs, not what it produces.
- ERROR ANNOTATION: Code that wraps a failure with where it happened, so the reason travels up with the error.
- MODE FLAG (unused): A switch that selects a second way of running the stage; here the second way has no production caller.