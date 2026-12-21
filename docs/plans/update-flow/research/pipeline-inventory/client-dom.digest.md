# client-dom
The client changes the page in one of two ways: it applies list operations straight to the rows it is certain about and morphs only what sits beside them, or it morphs the whole wrapper; about 100 rules decide which, what to keep of the user's state, and how to recover, and almost none of them record why they fired.
TAKES: Rebuilt HTML string (result.html from TreeRenderer.applyUpdate). When a list is updated in place, its rows are replaced by one empty placeholder element carrying data-lvt-targeted-skip=<range path>. | Targeted list operations (result.targetedOps): per range, the path, the raw op list (r, u, i, a, p, o), the row statics and the id key. | result.changed flag: whether the update changed the client tree at all. | Client tree (treeState), already updated to the final state before any DOM work starts. Read through itemLookup, renderRangeItem and renderState. | Live DOM under the wrapper element, including state only the browser holds: focus, caret, typed values, checked, open dialogs, popovers, select choice. | Response metadata (meta: action, success, errors) and the optional title string. | Browser storage values (localStorage for redacted fields) and the upload handler's preview URL map.
RETURNS: Patched live DOM under the wrapper. | Page events and hooks: lvt:before-update (cancelable, per guarded element), lvt-mounted / lvt-updated / lvt-destroyed inline hooks, lvt:done / lvt:success / lvt:error on the active form, lvt:updated on the wrapper (WebSocket path only). | document.title, when the message has a title string. | Nothing is returned to the caller: updateDOM is void. Success, fallback, deferral and skip all look the same from outside.

## transformers
- HTML string to detached wrapper: Parses the rebuilt HTML into a detached element with the same tag as the live wrapper. Two parsers exist (innerHTML and DOMParser); the choice between them is a rule, lis
- Whole-page morph (morphdom): Walks the live wrapper and the detached wrapper together and changes the live one to match. The library is a plain transformer; every decision in it comes from the option
- nodeKey / keyOf: Reads an element's key from data-key, then data-lvt-key. nodeKey treats an empty value as no key; keyOf returns the empty string as a key. Two definitions of the same ide
- controlKey / countControlKeys: Builds a pairing key for a named input or textarea from its name, its value (checkbox, radio) and the nearest keyed ancestor. Counts how often each key occurs in each tre
- parseSingleRow: Parses one row's HTML inside a <template> (wrapped in <svg> or <math> when the container is foreign content) and returns the element, or null when it is not exactly one e
- splitLive / splitRebuilt: Cuts a container's children into fixed points (a range's rows, an inner container that holds rows) and the gaps between them, for the live side and the rebuilt side.
- pairInOrder: Pairs each rebuilt node in a gap with the next live node of the same tag and key, never crossing, so no live node moves.
- leadingTag / emptyElement / cssEscape / firstByKey: Small helpers: first tag name of an HTML piece, an empty element as HTML, a string escaped for a CSS selector, a key-to-element map where the first element wins.
- getElementSelector: Turns the remembered focused element into a way to find it again: #id, then [name=], then [data-key=], then its index among focusable elements.

## hydrators
- Row render for a targeted op (renderAndParse): shape=The range's row statics (targetedOp.statics). ; values=The item from the client tree: the op's payload for i/a/p, itemLookup(rangePath, key) for u (the item after th
- Placeholder to live rows (planMorph): shape=The rebuilt HTML, which has one placeholder element where each targeted range's rows belong. ; values=The live rows already updated by apply(), remembered in the applier's live map.
- User input carried onto the server's element: shape=The element the server sent (toEl), about to be copied onto the live element. ; values=The live element's browser-only state: typed value, checked, indeterminate, dialog open, details open.
- lvt-ignore-attrs carry-over: shape=The server's element. ; values=Attributes on the live element that the server's element lacks.
- preserveOneShotGuards: shape=The server's element. ; values=Latch attributes a directive stamped on the live element (data-lvt-iv-done, data-lvt-autofocused, data-lvt-scr
- reapplyClientOwnedState (lvt-el overlay and held attributes): shape=The server's element. ; values=Two WeakMap records: classes and attributes the page set through lvt-el actions; attributes the framework hold
- keepChoice (select): shape=A single-choice <select> after its options were updated. ; values=The choice before the update and the options' selected marks before and after.
- hydrateRedactedTokens: shape=Every [data-lvt-redact] element in the patched live DOM. ; values=localStorage, key lvt-redact:<data-lvt-id>:<field>.
- hydratePreviews: shape=Every [data-lvt-upload-preview] element in the patched live DOM (the server renders it with an empty src). ; values=The upload handler's previewUrls map (local object URLs by upload name).
- restoreFocusedElement: shape=The patched live DOM. ; values=The remembered focused element and caret (lastFocusedElement, lastFocusedSelectionStart/End).
- handleShadowRootHydration: shape=Each <template shadowrootmode> the patch inserted, and its parent element. ; values=The template's own content, moved into a shadow root on the parent.
- handleToastDirectives: shape=[data-toast-trigger] elements the server rendered. ; values=The JSON in their data-pending attribute, turned into toast elements in a client-made stack.

## rule lists
- A. Skip, defer or patch [3 rules, first-match-wins, reason recorded on 1] Q: After the client tree is updated, does the page get touched at all?
- B. How the rebuilt HTML is parsed [3 rules, first-match-wins, reason recorded on 1] Q: Which parser turns the HTML string into the detached wrapper?
- C. May this list be updated in place? (canApplyTargeted and the checks around it) [12 rules, all-must-pass, reason recorded on 8] Q: Can the list operations for one range be applied straight to its rows?
- D. Finding a range's live rows [7 rules, first-match-wins, reason recorded on 1] Q: Which DOM elements are this range's rows, for certain?
- E. Applying one list operation to the rows [16 rules, first-match-wins, reason recorded on 6] Q: For each op in the list, what happens to the DOM, and does it count as done?
- F. Placing new items (i, a, p) [9 rules, first-match-wins, reason recorded on 0] Q: Is each incoming item a new row or one the page already made, and where does it go?
- G. Reordering rows (o) [4 rules, first-match-wins, reason recorded on 1] Q: How are rows moved without losing focus?
- H. Morphing one row (u, and adopted rows) [2 rules, first-match-wins, reason recorded on 0] Q: How is a single live row brought to the rendered row?
- I. Planning the morph around the rows (planMorph + planFrames) [12 rules, all-must-pass, reason recorded on 0] Q: After the rows are updated, can everything beside them be updated without a whole-page morph?
- J. Running the plan (per rebuilt child of a container) [7 rules, first-match-wins, reason recorded on 0] Q: What is done for each child of a container that holds rows?
- K. Targeted path, whole-page path, and recovery [7 rules, first-match-wins, reason recorded on 3] Q: Which morph runs, and what happens when a step fails?
- L. Which key a node is paired by (getNodeKey) [4 rules, first-match-wins, reason recorded on 0] Q: How does the morph decide that a live element and a new element are the same one?
- M. Before an element is updated (onBeforeElUpdated) [19 rules, first-match-wins, reason recorded on 0] Q: For each pair of live element and server element: skip it, keep some user state, or let the server's version through?
- N. The other morph callbacks [6 rules, independent, reason recorded on 0] Q: What happens after an element is updated, added or about to be removed?
- O. Client-owned state on the server's element [6 rules, independent, reason recorded on 0] Q: Which client-made classes and attributes survive, and when does the server take them back?
- P. Post-patch steps, in order [15 rules, independent, reason recorded on 2] Q: What runs after the page is morphed, and in which order?
- Q. Is a list alone in its parent? (slotFillsParent) [3 rules, all-must-pass, reason recorded on 0] Q: Does the template put nothing but this slot inside its parent element?
- R. Keeping a select's choice (keepChoice) [4 rules, first-match-wins, reason recorded on 0] Q: After a select's options are updated, which option is chosen?

## promises
- The client tree already holds the final state before any DOM work starts, so any failure can be repaired by rendering the whole tree and morphing to it; no rollback is needed. || CHECK: Tests only (tests/range-dom-applier.test.ts, tests/mixed-range-update.test.ts). No runtime check that the repaired page equals the rendered tree. || BROKEN BY: 
- When canApplyTargeted says yes, the remembered rows are exactly that range's rows and no other element. || CHECK: Runtime checks in findRows / changedByPage (list D) and tests/range-siblings.test.ts. The 'page changed the list' paths accept every child of the container as a row without checking its key. || BROKEN BY: client #193 (rows landed after a footer; the second of two lists with the same keys was emptied)
- The rebuilt HTML has exactly one placeholder element per in-place range, an empty element of the row's tag carrying the range path, in the place the rows occupy. || CHECK: Runtime: "ops.every(({ rangePath }) => placeholders.has(rangePath))" checks presence only. Position and tag are not checked; a mismatch shows up as 'no plan' with no log. || BROKEN BY: client #186 (a keyed list lost every row when the same update added content before it)
- One list item renders to exactly one element, and that element carries the item's key. || CHECK: Runtime: firstTagHasKey (a text match on the statics, admitted to be wrong in rare cases) and parseSingleRow (element count). A failure falls back silently. || BROKEN BY: 
- Keys are unique: no two elements under the wrapper share a data-key / data-lvt-key, and no two rows of a range share a key. || CHECK: Debug mode only: warnDuplicateKeys. Nothing in production. In placeItems a repeated key in one op is inserted as a second row. || BROKEN BY: client commit c4f8fc6 added the warning (no PR number in the log)
- A reorder op lists every key of the range. || CHECK: Runtime: a warning ("the new order leaves out"), then the rows are dropped anyway. Keys with no row are ignored without a warning. || BROKEN BY: 
- The same callbacks decide for the whole-page morph, a single-row morph and the morph around rows, so the three paths treat focus, ignore, guard and user input alike. || CHECK: Convention only. The options object is typed any. frame-morph.ts re-implements attribute sync, discard and insert by hand, and its KEYED and NEEDS_A_LOOK selectors must match getNodeKey and list M by  || BROKEN BY: 
- Nothing inside an lvt-ignore or lvt-guard element changes without the skip or the question to the page, on either path. || CHECK: Runtime: the ancestor walk in canApplyTargeted, and list M rules 1 and 5. Tests: tests/range-dom-applier.test.ts (lvt-ignore reason), tests/guard.test.ts. || BROKEN BY: client #180 added lvt-guard and the check
- What the user typed, ticked, chose or opened survives an update unless the server changed that same value or sent data-lvt-force-update. || CHECK: Tests: tests/preserve.test.ts, tests/control-key.test.ts, tests/focus-manager.test.ts. No type or invariant; each control kind has its own rule. || BROKEN BY: client #32 (focused field), #40 (caret), #81 (checkbox), #85 (datalist), #93 (dialog), #135 and #171 (server-driven chec
- Attributes and classes the client itself put on an element (latches, lvt-el state, the submit lock) survive a morph. || CHECK: Tests: tests/client-owned-state.test.ts, tests/scroll-guard-preserve.test.ts, tests/submit-lock-morph.test.ts. The latch list is a table so a new latch cannot be forgotten in an if-chain. || BROKEN BY: client #143 (latches), #147/#148 (lvt-el overlay), #182 (submit lock)
- lvt-mounted fires once for each element added and lvt-destroyed once for each element removed, whichever path made the change. || CHECK: Nothing checks that the paths agree. Removal differs today: the applier fires on every descendant with the hook, morphdom and frame-morph only on the removed node and keyed descendants. || BROKEN BY: 
- Every completed action ends its loading state: the form lifecycle runs even when the update changes nothing. || CHECK: Test: tests/loading-lifecycle-empty-diff.test.ts for the no-change path. The deferred path and a morph that throws twice skip it, unchecked. || BROKEN BY: client #128 (spinner stuck when an action produced no diff)
- Fire-on-change handlers run on every update; only listener-wiring scans may be skipped when the update added nothing. || CHECK: The category on each handler (attribute-registry.ts shouldRun) and tests/attribute-registry.test.ts. The 'added nothing' signal sees new lvt- attributes but not removed ones. || BROKEN BY: client #114 (fire-on-change scans were skipped)
- After updateDOM returns, the page shows the client tree, or domBehindState is set. || CHECK: Nothing. The flag is cleared before the morph runs, and a morph that throws twice leaves the page behind with the flag false. The existing oracle tests compare rebuilt HTML, not the patched DOM. || BROKEN BY: 

## state
- live (range path to live rows): For one update: each in-place range's container, rows in order, the alone flag, a lazy key map and the node before the range once its last row is gone
- emptied (range path to container): Across updates: containers that held only a list's rows and lost the last one in place.
- domBehindState: True when a deferred update changed the client tree and not the page.
- nodesAddedThisRender / directiveTouchedThisRender: Per update: how many elements were added, and whether a new lvt- attribute appeared.
- controlCounts: Per update: how often each form-control key occurs in the live and rebuilt trees.
- lastRenderedChecked: Across updates, per checkbox or radio: whether the server last rendered it checked. Module level, shared by all clients on the page.
- textareaServerChanged: Within one morph: textareas whose text the server changed.
- ownedState and heldAttrs: Across updates, per element: classes and attributes the page set through lvt-el actions; attributes the framework holds during a request with the serv
- Focus memory: Across updates: the last focused text field or select and its caret range; the list of focusable elements.
- Latch attributes on the live DOM: data-lvt-iv-done, data-lvt-autofocused, data-lvt-scroll-sticky: 'this directive already fired'. State kept in the page itself.
- Directive and wiring memory: Elements already animated, closed shadow roots per host, the last toast batch per trigger, elements already wired for change events.
- window.__lvtTargetedHits: A count of op lists applied in place, only when a test defines the property first.
- previewUrls and browser storage: Local object URLs per upload name; redacted field values in localStorage per page scope.

## tangles
- The in-place decision is made in the middle of the state merge, by reading the page, and its reason is thrown away.
- The in-place check list is spread over three files with no single list.
- Range ops have two interpreters in the client that disagree on edge cases.
- A fallback is signalled by null or undefined, and three of the four fallbacks cannot be told apart afterwards.
- The 'script tag needs DOMParser' rule is applied on the first parse and skipped by both recovery parses.
- onBeforeElUpdated is one 300-line function that mixes vetoes, hydration onto the server's element, state writes and a hook call, and the order carries meaning.
- The focused-field skip reads data-lvt-force-update on the live element; every other rule reads it on the server's element.
- The directive flag's comment and code disagree.
- 'A node was added' and 'a node was removed' are implemented three times, with different results.
- frame-morph re-implements part of morphdom and depends on updateDOM's callbacks by comment.
- Planning changes things although its contract says it does not.
- Two definitions of 'has a key'.
- The deferred update skips more than the patch, and nothing brings the page up to date later.
- domBehindState is cleared before the morph and never set on failure.
- lvt:updated depends on the transport, not on the update.
- Two datalist rules cover the same case.
- updateDOM does the work of four stages in one function.
- A dead input is still part of an eligibility check.
- 'Alone in its parent' is guessed from template text and then trusted for the page.

## other kinds
- LOCATOR: Code that finds the DOM nodes for one piece of client state and answers 'not certain' instead of guessing.
- PLAN: A step that works out all the DOM work first, changes nothing, and returns either the work to run or 'no plan'.
- RECOVERY: A step that runs only after another step failed and brings the page back in line with the client tree.
- DEFERRAL: A decision to keep the new state but not show it yet, with a flag that the page is behind.
- HOOK POINT: A fixed place where the pipeline calls code the page author wrote, and in one case lets it veto.
- GATE (dirty flag): A per-update flag set during the patch that decides whether later, costly steps run.
- PROBE: Code that only reports what happened, for tests or debugging, and changes nothing.