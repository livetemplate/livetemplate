# Roadmap: make updates easy to understand

When the data of an app changes, LiveTemplate sends only the changes to the browser. We call this an update.

The code for updates is difficult to understand, because we added one fix at a time. When an update is incorrect, the code does not show where the bug is. A fix in one location can also break a different location.

The goal is a tool that shows the full path of an update as a clean picture, on the server and in the browser. The tool can show only what the code records. If the picture of a stage is not clean, the code of that stage is not clear, and I fix the code.

I made a [mockup of this tool](m6.md#what-you-see) first, with data from a real app. Then I made a list of the data that each step must record for the tool. The finished tool must look like the mockup.

I make the first version of the tool immediately after the security fix, with example data. The steps M2 to M5 replace this data with real data. A [list of 52 lines](m0b.md#from-red-to-green) shows the progress: a line is red until the code records its data correctly, and then it is green.

This roadmap has ten steps. They fix bugs, move your apps to the new versions, make the code clear and fill the tool with real data. The page [How an update works](../../design/update-flow.md) describes the code after the last step.

The work is successful when these two conditions are true:

- All browser tests of your apps pass.
- As a test, I put a bug into the code. A person who does not know the code finds it with the tool, and with no other help.

In these pages, "you" are the owner of the projects. "I" am the agent that does the work.

## The ten steps

The steps are in this sequence. They change six projects:

- Core is the Go library.
- The client is the script of LiveTemplate in the browser.
- lvt is the tool that makes new apps.
- handcar, tinkerdown and the docs site are your apps. They use core and the client.

| Step | What you get | What can break in an app |
|---|---|---|
| [M0](m0.md) | A security fix. Today, the browser can run text from a user as code after an update. | tinkerdown moves from an old core to the new core. |
| [M0b](m0b.md) | The first version of the tool, with example data. A list with red and green lines shows what each subsequent step must do. | Nothing. The tool is off by default. |
| [M1](m1.md) | Tests that compare the page with the correct page. A fix for lists that lose rows. | An app that gets only the new core, or only the new client. Its lists can lose rows. I move each app to the two versions together. |
| [M1b](m1b.md) | Your apps use the newest core and client. | handcar moves from an old version to the new version. |
| [M2](m2.md) | A log that shows the reason and the size of each update. | Nothing that we know. A test makes sure that the log does not make an update slower. |
| [M3a](m3a.md) | The server code for an update in one function. You see the errors of a template when the app starts. | An app does not start if an update cannot use one of its templates. |
| [M3b](m3b.md) | Correct replies when an action fails. Smaller messages for a changed row. The last checks of the server in the tool. | An app that uses the result of each update. A change from a different person has no result after this step. |
| [M4](m4.md) | The browser code for an update in four clear stages, in two steps. M4a: a failed update repairs itself. M4b: an update keeps the text and the selections of the user. | Some lists need a `data-key`. I remove some LiveTemplate attributes that no app uses. |
| [M5](m5.md) | The code for clicks and for the connection, in clear stages. | Form values arrive as text. I remove more LiveTemplate attributes. |
| [M6](m6.md) | The complete tool: each rule gets a color, and the docs site and tinkerdown show the tool. | Nothing in an update changes. The tool shows the data of the page. Thus, it is not for apps with real users. |

In each step, I examine your apps for these problems and fix them.

## The release after M5

Five parts of M5 move out of it, as you decided on 2026-12-30. M5 then comes out sooner, and the repairs of the leaks do not need these parts. The faster way to run a page comes first in that release.

| Part | What the user or the developer gets | More |
|---|---|---|
| 1. Core runs the page itself | An update takes about a third of the time or less, and no app changes its code | [Plan](../template-runner.md) |
| 2. One source of events, `Feed` | An open page needs no goroutine (a small thread of Go) for its events. After a link from room 1 to room 2, no event of room 1 comes | [M5g](m5g.md) |
| 3. A page goes on after a short break | An opened row stays open after a tunnel | [Design](details/m5i.md#for-the-release-after-m5) |
| 4. "Loading" at once without a WebSocket | The user can click on while a slow report runs | [Design](details/m5d.md#for-the-release-after-m5) |
| 5. The memory limit, in apps from lvt | The app knows the memory limit of its container | [Design](details/m5h.md#for-the-release-after-m5) |
| 6. Go types for PocketBase, in a release of lvt | A developer reads and writes records with less code, and a wrong field name does not compile. A new app starts without a database | [Design](details/m5i.md#pocketbase-with-go-types-after-m5) |
| Possibly later: shared lists | A change for many viewers of the same list is faster | [The last part below](#after-m5-core-runs-the-page-itself) |

Part 6 can come out alone, before or after the other parts. It is a release of lvt only, because the core of M5 has all that it needs.

[M5](m5.md#what-moves-to-the-release-after-m5) says what a user sees until then.

### After M5: core runs the page itself

This is the first change of that release. Today, the template package of Go runs the page for each update, and this takes 94% of the time. In a trial, core ran the prepared page itself. The page and its messages did not change.

| One update, 100 rows | Today | Trial |
|---|---|---|
| A page with fields and one condition in each row | 0.67 ms | 0.11 ms |
| A page that also calls functions and methods | 2.58 ms | 0.92 ms |
| A push of the second page to 100 viewers | 282 ms | 105 ms |

These numbers are from the Go version of today. Go 1.28 is not released yet, and it makes the second page itself faster. There, the trial was only 1.7 times faster than today's code. My limit was 2 for the part that runs the template, so the trial missed it for this page.

It comes after M5 because each page of each app goes through this code. The tests found five faults in the trial in one day. In a release of its own, a new fault is easy to find.

The [plan](../template-runner.md) has the open points, the phases and the tests.

**Shared lists can come back on it later.** The idea is that core builds an equal list one time for all its viewers. It left M5, because an attack stopped the server and put a row of one viewer into the page of a different one. With the trial above, these two attacks did not work, because each viewer runs the list on its own data. A push of equal lists took 6.4 ms, and not 70 ms. I recommend it only after this change was in a release, and after a new attack.

## The parts of each stage

An update goes through stages, for example "find the changes" or "write the message". Today, the code of most stages is one block of conditions. On 2026-12-20, we agreed to divide each stage into seven kinds of part:

| Kind | What it is | Example |
|---|---|---|
| Value | The data that goes into a stage or comes out of it. | A message |
| Transformer | It changes a value from one form to a different form. It decides nothing. | Write a message as JSON |
| Hydrator | It puts data into a fixed form. | Put the data into a template |
| Rule | "If X is true, do Y." The rules of a stage are one short list, and the sequence is important. | "If the old value and the new value are equal, do not send the value." |
| Decision | The record that a rule makes: which rule, and why. | "Sent, because one row changed." |
| Promise | A statement that is always true after the stage. The next stage relies on it, and a test examines it. | "Each row has one key." |
| State | What the code keeps between two updates. | The copy of the page data on the server |

A promise is one part of the contract between two stages. The contract has two parts:

- The type of the value, for example "a list of rows". The Go compiler examines this part.
- The promises about the value, for example "each row has one key". The compiler cannot examine this part, thus tests do it.

A promise is not a Go interface. An interface tells only which methods a type must have.

Each step does this work for some of the stages. [How an update works](../../design/update-flow.md) explains the name of each stage. For example, Diff finds the changes, and Retain keeps the copy on the server.

The last column shows which real data you can see in the tool after the step. M0b shows the click and the messages, which the code has today. M0 and M1b add nothing.

| Step | Stages that get these parts | What you can see after the step |
|---|---|---|
| M1 | No stage yet. It adds the first test of a promise: the page in the browser is correct. | Nothing new. |
| M2 | Diff and Retain on the server, and Change the page in the browser. Their rules start to record decisions. | If the page is correct. For each rule of Diff, Retain and Change the page: yes, or no and the reason. |
| M3a | Compile and Data, on the server. | If Build is correct. The name of each slot, for example `{{range .Todos}}`. A slot is a location in the template for a value. |
| M3b | Build, Encode, and the remaining parts of Diff and Retain. | The server stage that has the bug. The data that the server sent again, but that did not change. |
| M4 | Decode, Merge, Render and Change the page, in the browser. | The browser stage that has the bug. |
| M5 | Send, and the way back: the click, the connection and the reply. | The full path, from the click to the page. |
| M6 | No stage. The tool uses the results of the random tests. | The color of each rule: green, red or gray. |

M2, M3a, M3b, M4 and M5 are complete only when all their lines in the list are green. For M3a, M3b, M4 and M5, these four conditions must also be true for their stages:

1. The code has these parts, and the page [How an update works](../../design/update-flow.md) is true for these stages.
2. Each rule records its decision.
3. Each promise has a test. If a change breaks a promise, GitHub does not accept the change.
4. An update is not slower than before the step.

These steps also fix the bugs that we know in their stages. First, I write a test that fails because of the bug.

## How your apps continue to work

Your apps do not change until I move them to a new version. Before I move an app, all its browser tests must pass on that version.

At this time, no person uses lvt. Thus, I do no work for old apps from lvt, and I write no instructions for them. If a person starts to use lvt before M1, tell me. At the start of M1, lvt begins to make apps that load the correct client for their core.

For now, the work stays on branches on your computer, as you told me on 2026-12-22. When you tell me to continue on GitHub, these rules apply.

I put most work on the main branch in small changes. Some parts of M1, M3b, M4 and M5 change the messages between the server and the browser. After such a change, core and the client must have versions that agree. I do these parts as follows:

1. I work on a branch with the same name in each project that changes.
2. I ask you to approve the merge when the tests of core, the client, lvt and your apps pass, and updates are not slower. For M1, the tests of handcar come later, in M1b.
3. I release the client and then core on the same day.

On that day, do not release a different version of core or the client.

I can find a different security problem during the work. If this occurs, I tell you first. If you approve, I fix it in private and release it. The current step waits.

## Decisions that you made on 2026-12-20

1. I write the fix of M0 in a private area on GitHub. The fix and these pages become public only after the release.
2. tinkerdown gets this fix in M0, and not in M1b.
3. From M4, the browser console and the server log show a warning if the versions of core and the client do not agree. Between M1 and M4, there is no warning. This was M3b until 2026-12-24, when you moved it.
4. I fix bugs in the old versions until all your apps use the new versions. After that, I stop.
5. The first version of the tool is a step of its own, M0b. It comes immediately after the security fix.
6. The tool is a page in core. A copy with the example app runs all the time on the devbox.
7. The [bug of the two lists](https://github.com/livetemplate/livetemplate/pull/628) gets its own small release after M0, and before M0b. Core v0.39.10 has the fix.
8. The [private form field](m0.md) gets its fix in M0, with a release of the client.

## Risks

All these risks are high and open.

| Risk | What I do |
|---|---|
| handcar can break in M1b. I did not run its browser tests with the new client. | I run all its tests on the old version and on the new version. I keep the old version available. |
| Large lists can become slow in M3b or M4. These two steps change the code that made them fast. | I measure the old code and the new code before I delete the old code. |
| Core and the client must have their releases on the same day. A different release on that day can break an app. | I examine all other open work in the two projects before I start. |
| If a file is missing, a test does not run, and we see no error. We then think that the test passed. | I make the test fail if a file is missing. |
| The work becomes a document, and the code does not change. This occurred in January 2026. | I do not complete a step until its tests pass. A document is not sufficient. |

The [open points](skipped.md) are the problems that this roadmap does not fix yet.

## What each step changes in each project

If a project is not in the list of a step, it does not change in that step.

### M0: security fix

- Core: make the text of a user safe in all parts of the page.
- lvt: make new apps with this core.
- tinkerdown: move to this core, because it has the problem today.
- Docs site: move to this core and to the new tinkerdown.
- Client: do not send the value of a private form field. Release this fix.

handcar keeps its old version until M1b. I examined its templates and found no location with the problem.

### After M0: a small release for lists

- Core: when a list changes to a second template with the same rows, send the new HTML. I release this only if the speed test for large lists passes. If not, I ask you again.

### M0b: the tool with example data

- Core: add the contract of the tool, the page, the example and the test of the 52 lines. Core reads the click from the message of the browser, so the client does not change.

### M1: tests, and a fix for lists

A key is the name of a row in a list.

- Core: save real updates in files, and test random templates. Use one form for the key of a row.
- Client: apply the saved updates to a page and compare the result. Find the row when its key contains `&`, `+`, a quote, `<` or `>`.
- lvt: make apps that load the correct client for their core.

### M1b: your apps on the newest versions

- Core: make some long lists fast again. They became slower in v0.36.1.
- handcar: move to the new versions. Run some of its browser tests for each change to core and the client, and all of them before each release.
- tinkerdown: give each table row a key. A click on Edit then sends one row, and not the full table. Show an error when an action fails.
- Docs site: use one version of the client. Today, it uses two versions.
- lvt: delete templates that no app uses.

### M2: the log

- Core: the rules of Diff and Retain record their decisions. The tool and a log show them, and they show if the page is correct.
- Client: record what it changed on the page, and why. Use the number of the update from the server.
- Docs site: show how to read the log, with a small example.
- handcar and tinkerdown: no change. They get the log in M1b, after they move to the new core.
- lvt: explain the log in its debugging guide.

### M3a: server code in one function

- Core: use `html/template` of Go for the updates too, and delete our own engine. Put the server stages from Data to Retain into one function. Examine each template when the app starts, and keep the name of each slot. Find the live part of the page in one location. Write the guide for new contributors again.
- lvt: test that three of its components send only their changes.
- handcar, after the release: use a Go method with a value in its templates, in place of 26 workarounds.
- tinkerdown, after the release: prepare each template one time, and not for each connection.
- Docs site: delete warnings that are not true after this step.

### M3b: correct replies and small messages

- Core: give each action one reply. Send only the changed values of a row. Write each message in one step. Add the checks of Diff and Encode.
- Client: open a form when a request fails.
- lvt and docs site: update the saved messages.
- handcar and tinkerdown: no change now. They move to the new core after the release.

### M4: browser code in four stages

- Core: use one list of key attributes, and make the key of each row one time. Change the `<html>` and `<body>` tags in an update. Send the full page data when the client asks for it.
- Client: delete the code that no app uses. Show a warning when the versions do not agree. When an update fails, ask the server for the full page data.
- Client: divide one large function into four stages. Use one method to change a list. Use one rule for the text and the selections of the user.
- handcar: delete code that repairs the page after an update. Add a `data-key` to three lists.
- tinkerdown: when an update fails, ask the server for the full page data. Add a `data-key` to 25 lists.
- lvt: test two components with empty lists and full lists. Send an update to the page in 13 browser tests. Today, these pages do not get an update.
- Docs site: explain the one rule, and delete the warnings that it replaces.

### M5: clicks, replies and the connection

- Core: give each action a reply. Add one-time messages, for example "move the cursor to this field".
- Core and client: after a sign-out, a page that is still open works no more for the next person at the same browser ([M5k](m5k.md)).
- Client: divide the code for clicks and for the connection into stages. If the connection stops for a short time, save the click and send it later.
- handcar: use the one-time messages, in place of counters in its data.
- tinkerdown: delete its copy of the code for clicks, after the client can do this work.
- lvt: use one-time messages for its short notices.
- Docs site: show an example of each attribute.

### M6: the complete tool

- Core: show the results of the random tests as the color of each rule. Open the smallest example of a bug in the tool.
- tinkerdown: show the tool in debug mode.
- handcar: use the tool to find the cause of a real problem.
- lvt: add a link to the tool in its debugging guide.
- Docs site: show the tool on a page.

After each step, I add what we learned to the notes for your blog. After M6, I write a draft of the post.

## Details

The [details](details/roadmap.md) give the names of the files and the tests. I use them for the work.
