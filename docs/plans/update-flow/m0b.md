# M0b: the first version of the tool, with example data

M0b makes the [tool from the mockup](m6.md#what-you-see) immediately after the security fix. At the start, most of its data is example data. The steps M2, M3a, M3b, M4 and M5 then replace it with data from the real code.

This gives each step a clear target.

The tool is a page in core, and not a separate app. M0b also adds a small example app to core. You start the example app with one command, and then you open the tool in the browser.

There is only one tool, and each step improves it. The tool shows what the code of that day records. Thus, after each step, the same page shows more real data and more green lines.

A copy of the example app runs all the time on the devbox, at one fixed address on your private network. After each merge into core or the client, I update this copy. It shows only the example app.

## The contract of the tool

The contract is one Go file. It defines the record of one update: the data that the tool needs from each stage. The record has 52 lines. These are three examples:

| Line | What it contains |
|---|---|
| Diff: the data | The changes that the stage Diff found. |
| Diff: a rule list | Which rules applied, which did not, and why. |
| Build: the check | If the result of the stage Build is correct. |

The tool gets a record through a small API. An API is the set of requests that a program accepts:

| Request | What it does |
|---|---|
| `GET /updates` | Gives the list of the updates. |
| `GET /updates/4` | Gives the record of update 4. Each update in the app has a different number, also with two open tabs. |
| `GET /saved/bug-622` | Gives a saved set of records, such as those of bug #622. |
| `GET /contract` | Gives the 52 lines, and the color of each line. |

Each part of a record tells where it comes from: from the code, or from the example. The tool shows this.

## From red to green

A line is green when these two conditions are true. If not, it is red.

1. Core or the client supplied the data. Data that the test made does not count.
2. The data agrees with the expected answer.

A test runs five updates of a small app in a browser and examines each line. This is the list in the mockup after step M3a. The plan then changed: M2 has 19 lines and M3b has 7, so 27 lines are green after M3a.

![The list in the mockup after step M3a. 26 of 52 lines are green.](mockup/lines.png)

Each line belongs to one step:

| Step | Lines that become green | Green in total |
|---|---|---|
| M0b | 4: the click and the messages, as the server sees them | 4 |
| M2 | 19 | 23 |
| M3a | 4 | 27 |
| M3b | 7 | 34 |
| M4 | 11 | 45 |
| M5 | 7 | 52 |

M0, M1, M1b and M6 have no line. They have their own tests.

The tests on GitHub use these rules:

1. A red line of a step that is not complete does not stop a change. GitHub shows it as "expected red".
2. A green line must stay green. If a change makes it red, GitHub does not accept the change.
3. If a red line has the correct data, I must mark it as green in the same change. Thus, the list is always true.
4. A step is complete only when all its lines are green.

## Who writes the expected answers

The values, the messages and the pages are recorded from a real app. I write the rules and the results of the checks by hand.

The answers for later steps are only a picture now, because these steps will change the code. The full plan of each step contains the expected answers for its lines. You approve them before I write the code. After that, an answer changes only if you approve the change.

A step can also delete code that has a green line. Its full plan then removes or replaces the line, and you approve this too. The total of 52 can change in this way.

The mockup shows update 4 with the old bug #622, because I recorded it on v0.39.6. The test uses the newest code, where this bug is fixed. Thus, I record the five updates again in M0b, and the expected answer for update 4 is the correct page.

But a check that always says "correct" can then also be green. Thus, the test has a second part that puts errors into the code:

- The old bug #622. The tool must show update 4 as wrong, with the cause at the stage Diff.
- One error for each of the six checks. The check must fail.
- One update that sends data that did not change.

Green does not mean that a stage has no bugs. The five updates use only 45 of the 120 rules. The tool shows this number for each list of rules. The random tests of M1 examine more.

## What the tool shows

- For the example app, the tool shows the full picture. It marks each part that is example data.
- For your app, the tool shows only real data. For a red line, it shows "not recorded yet" and the name of the step. It never shows example data for your app.

## What can break

- Nothing changes in an update. The tool is off by default. A developer starts it with an option when the app starts.
- The contract can be wrong, because I write it before I change the code. A step can change the contract, but its full plan must tell you this.

CAUTION: Do not use the tool in an app with real users. It shows the data of the page.

## Tests

- A person opens the saved record of bug #622 in the tool, and finds the cause in update 4.
- The test of the contract shows 4 green lines and 48 red lines.
- I remove the data of a green line. Then I give correct data to a red line. The test must fail each time.

## Decisions that you made on 2026-12-20

1. The first version is a step of its own, immediately after the security fix. Thus, each subsequent step has its red lines from its first day.
2. The tool is a page in core. Thus, each app has it.
3. A copy of the example app with the tool runs all the time on the devbox.

[Details for the agent](details/m0b.md)
