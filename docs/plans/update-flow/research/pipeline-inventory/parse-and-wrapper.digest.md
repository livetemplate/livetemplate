# parse-and-wrapper
One template text is parsed twice into two different forms (an html/template set for the whole page with a wrapper div, and a lazily parsed AST of the body slice for trees); the rules that keep those two in step are spread over substring checks, two wrapper algorithms, a no-op validator and a fallback whose second half is dead code.
TAKES: Template source text: a string (Template.Parse), OS files (ParseFiles/ParseGlob/auto-discovery) or an fs.FS (ParseFS). The first file is the main template; the rest only add definitions. | Component template sets (WithComponentTemplates): embedded files of {{define}} blocks plus optional funcs, parsed before the page. | FuncMap: framework funcs seeded in New, plus user funcs from Template.Funcs. | Config switches that change the output: StaticPage, LoadingDisabled, DevMode, MaxTemplateDepth. | Later, per render (only for the fallback and aria helpers in this area): rendered HTML string, field-error map, data map.
RETURNS: Page text (Template.templateStr): comment-stripped, flattened, bracket-expanded template text of the page alone. No wrapper div, no recursion defines. | Recursion defines text (Template.recursionDefines): {{define}} blocks for templates on a call cycle; empty string when there is no recursion. | Execution template (Template.tmpl): html/template set parsed from page text + wrapper div + recursion defines. Produces the full HTML page. | Body content text (Template.cachedBodyContent): the slice of page text inside <body> up to the trailing scripts (the whole text for a fragment), plus recursion defines. | Reactive template (*parse.Template in Template.cachedParseTemplate): Go parse tree of the body content, merged builtin funcs, and a registry of recursive template bodies. Built lazily at first render. | Wrapper ID (Template.wrapperID): random 'lvt-' + 16 hex chars, written into the page as

## transformers
- NormalizeTemplateSpacing: Template text -> template text. One regex rewrites '{{ x }}' to '{{x}}' on single-line actions. Applied to the main source only. Not aware of string literals inside actio
- StripHTMLComments: Template text -> template text without <!-- --> comments, so the result matches what html/template would emit. Has internal rules (see rule list) and a mask/restore hydra
- html/template Parse (base parse): Template text -> html/template set (main template plus one entry per {{define}}/{{block}}). Used only to detect composition and to feed the flattener.
- FlattenTemplate: Template set -> (document text, defines text). Re-prints the entry template from its parse tree with every non-recursive {{template}} call replaced by the called body. No
- detectRecursiveTemplates / reachableFromSelf / collectInvokedTemplateNames: Template set -> set of names that can reach themselves by following {{template}} calls.
- formatPipeForFlatten / formatCommandForFlatten: Parsed pipeline -> template text, used for if/range/with/template headers. A second printer next to the stdlib one used for plain actions.
- ExpandBracketAttributes (called here, defined in render): Template text -> template text with lvt-...:on:[a,b]:state attributes expanded to one attribute per action. Applied to page text and to recursion defines.
- InjectWrapperDiv: Full-document text -> same document with <div data-lvt-id=ID [data-lvt-loading=true]> around body content, trailing scripts left after it. Two implementations chosen by a
- locateBodyAndTrailingScripts: Document text -> four byte offsets (body open start, body open end, body close start, start of trailing script run), each -1 when not found. Shared by wrapper injection a
- ExtractTemplateBodyContent: Page text -> the part the reactive parse sees: from after <body ...> to the trailing scripts or </body>, trimmed. Returns the input unchanged when there is no <body> tag.
- html/template Parse (execution parse): Wrapped page text + defines -> the html/template set stored in Template.tmpl, inside a clone of the base set so component definitions and funcs stay available.
- parse.Parse (reactive parse): Body content text -> *parse.Template: parse tree under the fixed name 'temp', merged builtins (precomputeBuiltins), and a registry of every other template found in the te
- CollectReferencedIdentsFromTemplate / CollectReferencedIdents: Template set -> set of every field, chain and variable-field name plus every non-empty string literal. Deliberately too large; stored as precomputeAllow.
- Index extractors (called here, defined elsewhere): Page text + defines -> formSchema, attributeCensus, wiredActions. Page text alone -> dynamicTitle (full document and head <title> contains '{{').
- GenerateRandomID: Nothing -> 'lvt-' + 16 hex chars from crypto/rand. Panics if the system random source fails.
- ExtractTemplateContent: Rendered page HTML + wrapper ID -> inner HTML of the wrapper div (html.Parse, find by data-lvt-id, re-render children). Returns the input unchanged on any miss.
- findBlockTagBoundaries: HTML -> ascending byte offsets of start tags div, article, section, main, aside, nav, ul, ol, table.
- CreateHTMLStructureBasedTree: Rendered HTML -> TreeNode whose 'statics' and 'dynamics' are guessed from block-tag positions. Decides by size thresholds (see rule list).
- AnalyzeChangeAndCreateTree: (old HTML, new HTML) -> TreeNode with common prefix and suffix as statics and the middle as one dynamic. Not reachable from production code today.
- compat pass-through wrappers: GenerateRandomID, InjectWrapperDiv, ExtractTemplateBodyContent, ExtractTemplateContent, NormalizeTemplateSpacing, RenderTreeToHTML, ParseAndCacheTemplate forward unchange
- ParseError.Error: Structured error -> one line: phase, [node type], 'at position N' when N > 0, message, wrapped cause.
- precomputeBuiltins (called by parse.Parse): Package builtin funcs + template FuncMap -> one lookup map of reflect values; a FuncMap entry overrides a builtin of the same name.

## hydrators
- Inlining of {{template}} calls (flatten): shape=The entry template's parse tree, with a hole at each {{template NAME pipe}} or {{block}} call. ; values=The bodies of the named templates in the same html/template set (page defines, extra files, component sets).
- Re-attaching recursion defines (execution parse): shape=The wrapped page text, which may still hold {{template NAME}} calls for recursive templates. ; values=Template.recursionDefines (second return of FlattenTemplate, bracket-expanded).
- Re-attaching recursion defines (reactive parse): shape=The body slice of the page text. ; values=Template.recursionDefines, which Clone must copy.
- restoreActions (inside StripHTMLComments): shape=Comment-stripped text holding numbered placeholders where {{...}} actions were. ; values=The list of original action texts collected by maskActions.
- BuildTree / BuildTreeFromCached / buildTreeWithCache (entry only; the walk belongs to the build inventory): shape=The cached reactive template: parse tree of the body content (its text nodes become statics) plus the recursio ; values=The per-render data map (state + lvt namespace) and the build Context (DevMode, depth limit).
- InjectAriaInvalid: shape=Rendered HTML of the page (HTTP response path only). ; values=The field-error map (messages without the flash prefix).
- Clone (fills a new Template from the master): shape=An empty Template struct with zeroed session state. ; values=The master Template's parse-time fields, copied one by one by name.

## rule lists
- Which sources are parsed [4 rules, first-match-wins, reason recorded on 2] Q: Where does the template text come from when New runs?
- parseComponentTemplates [7 rules, all-must-pass, reason recorded on 4] Q: How is each component set added to the template set?
- parseSources [8 rules, all-must-pass, reason recorded on 2] Q: How do the main file and extra files become one template set?
- StripHTMLComments [3 rules, first-match-wins, reason recorded on 0] Q: Which HTML comments are removed from template text?
- HasTemplateComposition [3 rules, first-match-wins, reason recorded on 0] Q: Does this template need flattening?
- Flatten entry point [5 rules, first-match-wins, reason recorded on 1] Q: Which template in the set is the page?
- hasExecutableContent [7 rules, first-match-wins, reason recorded on 0] Q: Does a template body do anything besides declare other templates?
- Which templates are recursive [4 rules, independent, reason recorded on 0] Q: When is a {{template}} call left un-inlined?
- walkAndFlatten: per node [9 rules, first-match-wins, reason recorded on 0] Q: How is each parse-tree node written back as template text?
- walkAndFlatten: template call [6 rules, first-match-wins, reason recorded on 3] Q: What replaces a {{template NAME PIPE}} call in the flattened text?
- Custom pipe printer [8 rules, first-match-wins, reason recorded on 0] Q: How are if/range/with/template headers turned back into text?
- parseInternal [9 rules, all-must-pass, reason recorded on 2] Q: What steps turn the base parse into the stored template?
- Is this a full HTML document? (three separate answers) [3 rules, independent, reason recorded on 0] Q: How does each stage decide the template is a whole page and not a fragment?
- Wrapper placement [4 rules, first-match-wins, reason recorded on 0] Q: Where does the data-lvt-id wrapper div go?
- InjectWrapperDiv [8 rules, first-match-wins, reason recorded on 0] Q: In a full document, what goes inside the wrapper and what stays outside?
- locateBodyAndTrailingScripts: per token [8 rules, first-match-wins, reason recorded on 0] Q: Where do the body and the trailing run of scripts start and end in template text?
- injectWrapperDivStringBased [3 rules, first-match-wins, reason recorded on 0] Q: How is the wrapper spliced into template text that holds {{ }} actions?
- ExtractTemplateBodyContent [4 rules, first-match-wins, reason recorded on 0] Q: What counts as body content for the reactive parse?
- Lazy reactive parse [5 rules, first-match-wins, reason recorded on 1] Q: When is the body content computed and parsed into the AST used for trees?
- parse.Parse (reactive parse) [5 rules, all-must-pass, reason recorded on 2] Q: How does body content text become the reactive template?
- BuildTree entry and panic guard [4 rules, all-must-pass, reason recorded on 1] Q: What does the entry point add around the tree walk?
- AST path or HTML-string fallback [7 rules, first-match-wins, reason recorded on 3] Q: When is the tree cut from rendered HTML instead of built from the template AST?
- CreateHTMLStructureBasedTree [6 rules, first-match-wins, reason recorded on 0] Q: How is rendered HTML cut into 'statics' and 'dynamics' when there is no AST?
- AnalyzeChangeAndCreateTree [4 rules, first-match-wins, reason recorded on 0] Q: How would two rendered HTML strings be diffed (code exists, not reached)?
- ExtractTemplateContent [4 rules, first-match-wins, reason recorded on 0] Q: How is the wrapper's inner HTML cut from a rendered page?
- InjectAriaInvalid [7 rules, first-match-wins, reason recorded on 0] Q: When does the HTTP response get aria-invalid added?
- Clone [4 rules, independent, reason recorded on 0] Q: What does a per-session copy share with the master and what starts empty?
- CollectReferencedIdents [6 rules, independent, reason recorded on 0] Q: Which names go into the 'may be referenced' set?

## promises
- The page text (templateStr) is the page alone: no recursion {{define}} blocks and no wrapper div. || CHECK: Tests: TestRecursiveTemplate_BodyContentCarriesDefines (define appears exactly once), flatten_cycle_test.go (defines do not leak into the document). No type separates 'page text' from 'template text w || BROKEN BY: #503 (issue #496), #563
- The content inside the wrapper div in the served page and the body content given to the reactive parse come from the same stretch of template text. || CHECK: Shared helper locateBodyAndTrailingScripts for the string path; a 6-case table test (TestExtractTemplateBodyContent_TrailingScripts) compares both outputs. No fuzz or property test ties the two functi || BROKEN BY: #435 (issue #414), #540, #599 (issue #595)
- Only the trailing run of top-level <script> tags stays outside the wrapper and out of live updates; a script with content after it stays inside, in place. || CHECK: Tests: TestInjectWrapperDiv_OnlyTrailingScriptsLeaveWrapper (both paths), TestExtractTemplateBodyContent_TrailingScripts. || BROKEN BY: #540, #563, #599
- The flattened text renders the same output as the original composed templates. || CHECK: Example tests TestFlattenTemplate_* and TestTemplateComposition. FuzzFlattenTemplate checks only 'returns, never panics'. Nothing compares flattened output with executing the original set, and the {{w || BROKEN BY: 
- Flattening always ends: a call cycle is never inlined. || CHECK: Runtime backstop checkFlattenCycle; FuzzFlattenTemplate; TestFlattenTemplate_CycleBackstop; TestFlattenTemplate_RecursionEmittedForRuntime. || BROKEN BY: commit c02ddb38 (recursive template support; no PR number in the subject)
- Every recursive call left in the text has a matching body in the reactive template's registry. || CHECK: Runtime check: ParseError 'not found in the recursion registry'. Tests: TestRecursiveTemplate_BodyContentCarriesDefines, TestRecursiveTemplate_CloneCarriesDefines. || BROKEN BY: #503 (issue #496); first fixed inside commit c02ddb38
- The body content parses on its own whenever the whole page parsed. || CHECK: Nothing at startup: validateTreeGeneration returns nil. At render time a slog.Warn reports it. Cases cut by the slice (a variable declared before <body>, an enclosing {{with}}) are not tested. || BROKEN BY: 
- Flatten output is the same text on every run, so fingerprints and caches are stable. || CHECK: Code sorts recursive names. Nothing checks the entry-point fallback, which follows map order. || BROKEN BY: 
- The root of an AST-built tree is never a bare range; a list-only page gets a root with one slot. || CHECK: Runtime wrap in BuildTree; tests added with #621. || BROKEN BY: #621
- A clone carries every parse-time field of the master. || CHECK: One test for one field (TestRecursiveTemplate_CloneCarriesDefines). The copy is a hand-written list; no test or type covers a newly added field. || BROKEN BY: #503 names this exact risk and adds the guard test
- HTML comments are removed before any parse, so a doctype marker or a {{define}} inside a comment has no effect, and comments never reach the client in statics. || CHECK: Tests: internal/compat/comments_test.go, comment_strip_test.go (TestParse_FullHTMLMarkerOnlyInComment_StillWraps, TestParse_DefineInsideComment_NotResolved). Each of four call sites must remember to c || BROKEN BY: #470 (issue #468)
- The parsed template is immutable after parse and safe to share between sessions. || CHECK: Comments and -race test runs only. Not true for the master itself: the browser GET path renders on the master, which fills its lazy caches and its lastTree. || BROKEN BY: 
- Byte offsets from the HTML tokenizer are exact (every input byte belongs to one token). || CHECK: Tests: TestLocateBodyAndTrailingScripts_OffsetCoverage, TestFindBlockTagBoundaries_OffsetCoverage. Known limits are pinned by tests: a literal <body> inside a {{/* */}} comment still counts as a tag. || BROKEN BY: #435 (issue #414), #439 (issue #436)
- The identifier set (precomputeAllow) contains every name a template could reference. || CHECK: Test: TestCollectReferencedIdents. By design an over-estimate; nothing checks completeness against the evaluator. || BROKEN BY: 
- Fallback trees carry rendered HTML byte for byte (no minifying). || CHECK: Tests: TestCreateHTMLStructureBasedTree_PreservesDynamicWhitespace, TestAnalyzeChangeAndCreateTree_PreservesDynamicWhitespace. || BROKEN BY: #469 (issue #467)
- The wrapper ID in the page is the one the Template holds, and all clones share it. || CHECK: Tests on ID format and uniqueness only (TestGenerateRandomID_*). The ID is random per Parse call, so it differs per process. || BROKEN BY: 

## state
- Template.templateStr: The page text: stripped, flattened, bracket-expanded, without wrapper and without recursion defines.
- Template.recursionDefines: {{define}} blocks for recursive templates; empty string means none.
- Template.tmpl: The html/template set that renders the full page with the wrapper. Before the main parse it holds only component definitions.
- Template.wrapperID: Random ID of the wrapper div; new on every Parse/parseSources call.
- Template.cachedBodyContent + cachedBodyContentValid: Body slice plus recursion defines, and a flag because an empty string is a valid value.
- Template.cachedParseTemplate: The reactive template (AST, builtins, recursion registry); nil means not parsed yet or last parse failed.
- Parse-time indexes: precomputeAllow, formSchema, attributeCensus, wiredActions, wiredCollisionWarned, dynamicTitle: Facts computed once from the template text (identifier set, form rules, lvt-* attribute names, wired action names, warn-once store, 'title has actions
- Template.funcs: FuncMap used by every parse; shared by reference with clones.
- Template.hasInitialTree: True once an AST-built tree exists for this Template instance. It also acts as the 'AST path works' flag.
- Template.lastTree: The previous full tree for this session (AST-built, or HTML-cut in fallback).
- Template.lastHTML: Wrapper inner HTML from the latest 'first render'; cleared when the AST path succeeds.
- Master Template session fields: The master is also rendered directly on browser GET, so its hasInitialTree, lastTree, lastTitle and lazy caches hold the latest visitor's render.
- cachedBuiltins (package level): Builtin template funcs as reflect values, shared by all templates.

## tangles
- One template text is parsed three times into two different live forms: base parse (to detect composition), execution parse (whole page + wrapper), and a lazy reactive parse (body slice only).
- 'Is this a full document?' is answered three ways: a case-sensitive substring test, a <body> token test, and a DOCTYPE node test.
- validateTreeGeneration is called as the last parse step, is described as validation, and returns nil.
- The HTML fallback has a second half that cannot run. generateDiffBasedTree's FALLBACK PATH and AnalyzeChangeAndCreateTree are reached only when hasInitialTree is false, but the function is only called when it is true.
- generateInitialTreeWithoutRegistry builds, falls back, swallows the error and writes three state fields (hasInitialTree, lastHTML, lastTree). Its doc comment sits above newBuildContext.
- Flatten entry-point rules contain two rules that can never fire and one that is not deterministic.
- A {{template}} call means two different things depending on recursion. Inlined calls become {{with PIPE}}body{{end}} or a bare body; recursive calls are evaluated like Go does (fresh scope, nil for no argument).
- The flattener is a printer that also decides: it picks the entry point, detects recursion, chooses inline or keep, and re-prints the tree with two printers (Go's for actions, a custom one for if/range/with/template headers).
- The body slice drops every template action outside <body>...</body>, but the reactive parse needs the body to stand alone.
- InjectWrapperDiv has two algorithms chosen by 'does the text contain {{ or }}': a DOM path that re-serialises the document and a tokenizer path that splices bytes. The body slicer always uses the tokenizer path.
- On a missing <body> or </body>, wrapper injection returns the page unchanged (no wrapper), while body slicing returns the whole text or everything after <body>.
- The trailing-script run is cancelled by any start tag or non-whitespace text anywhere, including after </body>.
- Template.Parse and parseSources repeat the same pre-parse steps with differences: Parse starts a fresh set and ignores component templates; spacing is normalised only for the main source; comment stripping is called at four separa
- With several source files, the text handed on is the first file's, but the main parse tree can be a later file's.
- NormalizeTemplateSpacing uses a regex that does not understand string literals, right before StripHTMLComments, which has a careful lexer for the same {{...}} spans.
- The master Template is rendered directly for browser GETs, so it carries session state and its lazy caches fill as a side effect of the first visitor.
- Clone copies fields by a hand-written list, and reads dynamicTitle after releasing the lock.
- BuildTree, the entry facade, changes the tree's shape: a range-only root is put inside a new root node tagged WrapperNone.
- Decisions are signalled by empty or magic values: defines == "" (no recursion), registry == nil, offsets of -1, cachedBodyContentValid beside a string, lastPos == 0 as 'first piece', wrapperID != "" tests that are always true.
- Every failure in the wrapper, extraction and aria helpers returns the input unchanged with no error and no log.
- ExtractTemplateContent parses the rendered page on every session's first render to prepare fallback input that is thrown away when the AST path works.
- The fallback tree calls rendered HTML 'statics'.
- The compat package is described as backward-compatibility wrappers but is the production path, and also holds real logic (StripHTMLComments, the panic guard).
- Parse-stage errors use two forms: ParseError for the cycle backstop, plain fmt.Errorf for 'not defined', 'no parse tree', flatten and wrapper parse failures.
- InjectAriaInvalid's comment says it detects full documents by an <html> element; the code checks for a DOCTYPE node. It runs only on the HTTP render, not on the HTML used beside the tree.

## other kinds
- CLASSIFIER: A yes/no question asked about a value whose answer picks which rule list runs next.
- LAZY CACHE: A value computed on first use and kept, with an explicit flag or nil meaning 'not computed yet'.
- BACKSTOP: A check that should never fire if an earlier step did its job, kept so a disagreement fails loudly.
- FALLBACK: A second, weaker way to produce the same kind of value when the main way fails, usually swallowing the error.
- SOURCE LOADER: Code that reads bytes from disk or an fs.FS and names them, before any template logic runs.
- FORK: Makes a per-session copy that shares the immutable parsed parts and starts with empty session state.
- INDEX: A fact computed once from the template text and looked up on later renders, never sent through the pipeline itself.
- FACADE: A function that only forwards to another package and adds no behaviour.