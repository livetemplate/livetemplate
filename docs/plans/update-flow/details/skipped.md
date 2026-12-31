# What the roadmap skipped

The [roadmap](roadmap.md) was compared with the whole discussion, the [design document](../../../design/update-flow-details.md) and the studies on 2026-12-20. A row with the status Planned stands in a short page that the owner reviews. Each other row moves into its milestone's page when we agree on it, and before that milestone's full plan is written. A second comparison on the same day found that agreed points were hidden here, above all the named parts of a stage. They are now in the short pages.

A second reader checked the rows, except those marked "one reader".

## The one that matters most

**Recovery.** When the browser cannot apply an update, nothing brings the page back in step (row 20). Only tinkerdown has a plan for it, in M4.

## Every milestone

| | What is missing | Severity | Status |
|---|---|---|---|
| 1 | Each milestone gives a check to every promise of its stages that "nothing" checks today. | High | Planned in: roadmap |
| 2 | Inside a stage, the code is split into the parts that the design document names: rules, decisions, transformers, promises and hydrators. | Medium | Planned in: roadmap |
| 3 | A fault that was only read in the code gets a failing test before its fix. | Medium | Planned in: roadmap |
| 4 | The blog notes get a row after each milestone, and M6 ends with the post. Only M1 says so today. | Medium | Planned in: roadmap |
| 5 | The time check is named in "Done when" of M3a, M3b, M4 and M5. | Medium | Planned in: roadmap |
| 6 | The contributor walkthrough changes with each milestone after M3a, not once. | Low | Planned in: roadmap |

## M1 and M1b

| | What is missing | Severity | Status |
|---|---|---|---|
| 7 | M1 removes M0's exception for `+` in a row key, and the random test then draws `+` in keys. | Medium | Planned in: M1 |
| 8 | Before the first commit, a search for private names in the research folder finds nothing. You also decide if that folder goes public. | Medium | Done: the owner asked for the clean-up and the merge, and #627 made the folder public. A search on 2026-12-22 found no private name. |
| 9 | The client's CI tests an archived examples repo. It should run the docs examples. | Medium | Planned in: M1, Phase D |
| 10 | tinkerdown disables the controls of an embedded app until its first render. This closes [tinkerdown #412](https://github.com/livetemplate/tinkerdown/issues/412), which M5 ties to the wrong work. handcar updates only the browser that connected last. | Medium | Open |

## M3a

| | What is missing | Severity | Status |
|---|---|---|---|
| 11 | Compile and Data record which rule fired. | High | Planned in: M3a |
| 12 | `html/template` keeps running on updates in development mode, as a live check. | High | Planned in: M3a, decisions 1 and 22. `html/template` makes each update, so no second page is necessary |
| 13 | What a method that fails does, on the first page and in an update. | Medium | Planned in: M3a, decision 12 |
| 14 | What `$` means in a template that calls itself. Today it differs from the rule for other templates. | Low | Planned in: M3a, decision 9 |
| 15 | A field with an error is marked `aria-invalid` on the first page only (one reader). The code of a stage also moves to the package with its name (one reader). | Low | Planned in: M3a, decisions 16 and 17 |

## M3b

| | What is missing | Severity | Status |
|---|---|---|---|
| 16 | The row key rules in Build, and Encode, record which rule fired. | High | Planned in: M3b |
| 17 | Merge first reports the changed rows of every list at any depth. Only then can the page skip the other rows. | High | Open |
| 18 | A key attribute counts only with its full name, and only on the row's first tag. Today `accesskey` or `data-testid` can become a row's key. | High | Planned in: M3b |
| 19 | Three design choices: the Go type of a slot value, with a benchmark; a key on every row; and storing the tree or applying the patch. A build check also keeps "what does the browser have?" in one function. | Medium | Planned in: M3b, question 2 |

## M4

| | What is missing | Severity | Status |
|---|---|---|---|
| 20 | When an update cannot be applied, the client gets a full tree: by a message over the WebSocket, or by a new request over HTTP. | High | Planned in: M4a, decisions 15 to 17 |
| 21 | Open popovers count as state that the user owns. handcar's menus wait for this. | Medium | Planned in: M4b |
| 22 | The corrections from the client study for the features that M4 deletes. Some have a user, or a part that must stay. | Medium | Planned in: M4a, decisions 3 and 4 |
| 23 | Rows that the page made itself are lost with one way to change a list (one reader). You decide if that is fine. | Medium | Planned in: M4b, decision 4. Only handcar's editor adds rows |
| 24 | A test entry for people who write page handlers, and one shape for those handlers. The loading bar uses classes and not inline styles. | Low | Open |

## M5

| | What is missing | Severity | Status |
|---|---|---|---|
| 25 | Send gets an owner for its "Not true today" lines, and records its decisions. No milestone covers stage 7 in full. | High | Planned in: M5 |
| 26 | The link that opens a dialog, and closes it with Back, becomes a question of its own. | High | Planned in: M5 keeps it |
| 27 | The client's event code takes a root element and a send function, and works without the client's own connection. Its throttle sends the last value. | High | Planned in: M5 |
| 28 | Form values as text: one checkbox still sends true or false, and a group still sends a list. One form gives the same values by WebSocket, by HTTP and as a plain post. | Medium | Open |
| 29 | Tests for sends over HTTP, for navigation and for keys come before the connection code moves. | Medium | Open |
| 30 | The page can read its connection state, and why it fell back to HTTP. The request before each connect goes. | Medium | Open |
| 31 | Rate limits are the same on both transports, and the form shows the error. | Medium | Planned in: M5 |
| 32 | The lock on forms at first load, `lvt-autofocus`, and a place in lvt for code that leaves the main bundle. | Medium | Open |

## M6

| | What is missing | Severity | Status |
|---|---|---|---|
| 33 | The six correctness checks, each with the milestone that builds it. Red for a rule that fires mostly in failing cases. The tool opens on the smallest failing case. | High | Planned in: M6 |
| 34 | You approve a drawing of the screen first. It also shows Send and the connection. | Medium | Done: the mockup, and M0b builds it |
| 35 | No stage shows a change without a named rule. Where the tool must guess, the code is not clean yet. | Medium | Planned in: M6 |

## With no milestone

| | What is missing | Severity | Status |
|---|---|---|---|
| 36 | Do core and client stay two releases, or become one? Many core releases hold only a new client version. | Medium | Open |
| 37 | Do sessions, `Context` and lost pushes get a milestone after M5, or are they left out on purpose? | Medium | Open |
| 38 | Go in the browser for Merge and Render. Look again after M4, only if the Go and TypeScript versions keep drifting. | Low | Open |
| 39 | One moved row in a sorted list sends the key of every row. A message that should disappear needs a timer in the app. | Low | Open |
| 40 | With PocketBase, a person who leaves a team can still see its rows on a page that is already open, until this page loads again. The owner accepted it for M5 on 2026-12-30. | High | Planned in: the release of lvt after M5 ([M5i](m5i.md#pocketbase-with-go-types-after-m5)) |
