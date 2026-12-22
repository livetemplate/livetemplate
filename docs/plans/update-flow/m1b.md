# M1b: move your apps to the newest versions

M1b moves handcar, tinkerdown and the docs site to the core and client from M1. The tests of handcar can then find a bug in core or the client before a release.

## The problem

The apps use old versions. Thus, their tests examine old code:

| App | Core today | Client today |
|---|---|---|
| handcar | v0.27.1 | 0.29.1 |
| docs site | v0.39.10 | 0.39.8 |
| tinkerdown | v0.39.10 | 0.39.8 |

The newest versions are core v0.39.10 and client 0.39.8 (2026-12-22). tinkerdown and the docs site moved to them in M0. Thus, most of the work of M1b is in handcar.

## What changes

In core:

- Before v0.36.1, core prepared many rows of a long list at the same time. A safety fix stopped this for some lists. M1b makes these lists fast again, and keeps them safe.
- handcar shows code changes for a review. Without this work, a large code change needs approximately 25% more time on the new core.

In handcar:

- handcar moves to the new versions.
- When you start to edit, the page keeps your position. Today, it loses the position.
- After handcar writes a suggestion into a file, the editor clears its undo steps, because they are for the old text. Today, it does not.
- Each change to core or the client runs 23 selected browser tests of handcar. All browser tests of handcar (415 today) must pass before each release of core or the client.

In tinkerdown:

- Each table row gets a key. In a table of 200 rows, a click on Edit then sends approximately 1,500 bytes. Today it sends approximately 176,000 bytes.
- When an action fails, tinkerdown shows an error. Today it reports success and clears the form.
- Today, tinkerdown writes the data of each page to its log. After M1b, it does this only if you select it in the settings.

In the other projects:

- The docs site uses one version of the client.
- lvt deletes approximately 4,300 lines of templates that no app uses.
- lvt deletes some old tests, and handcar deletes two. Before that, core gets tests for the same cases, and all 415 tests of handcar pass.

## What can break

handcar moves from an old version to the new version. I did not run its browser tests with the new client. These tests can find bugs in core or the client, and I fix these bugs first. Thus, this step can take more time than I expect.

The copy of handcar that you use stays on the old version until all tests pass.

## Tests

- All 415 browser tests of handcar pass, and I do not skip a test.
- All browser tests of tinkerdown and the docs site pass.
- handcar shows a large code change as quickly as on the old versions.

[Details for the agent](details/m1b.md)
