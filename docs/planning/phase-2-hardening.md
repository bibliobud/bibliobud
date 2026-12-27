# Phase 2: Hardening and operations

Status: **Active.** This is the plan of record for current work.

Goal: make the code easy to come back to, close the known gaps, and make
BiblioBud easy to run, back up and upgrade. Shared works (one library
entry for all editions of a book) and picking an edition in search joined the
phase later (maintainer, 2026-12-26). The tasks and their status are the
[Phase 2 milestone](https://github.com/bibliobud/bibliobud/milestone/2); see
[README › Tasks are GitHub issues](README.md#tasks-are-github-issues).

## Order

Agreed with the maintainer on 2026-12-27, after shared works were finished and all
open tickets reviewed. What is left:

1. **Open Library:** picking an edition in search [#83](https://github.com/bibliobud/bibliobud/issues/83), with [#46](https://github.com/bibliobud/bibliobud/issues/46), [#50](https://github.com/bibliobud/bibliobud/issues/50) and
   [#119](https://github.com/bibliobud/bibliobud/issues/119), which change the same code.
2. **Backup and restore** [#51](https://github.com/bibliobud/bibliobud/issues/51), with tests for server startup [#48](https://github.com/bibliobud/bibliobud/issues/48).
3. **Safer deleting** [#109](https://github.com/bibliobud/bibliobud/issues/109) and clearer texts for linking editions [#116](https://github.com/bibliobud/bibliobud/issues/116), at any
   time.
4. **Trim `design.md`** [#54](https://github.com/bibliobud/bibliobud/issues/54), last, so it describes the finished code.

Then one release, before the redesign in phase 3 starts.

Done: saving library entries [#42](https://github.com/bibliobud/bibliobud/issues/42), shelves and tags [#43](https://github.com/bibliobud/bibliobud/issues/43), the owner role
[#44](https://github.com/bibliobud/bibliobud/issues/44), login limits [#45](https://github.com/bibliobud/bibliobud/issues/45), shared works [#84](https://github.com/bibliobud/bibliobud/issues/84), and the new colors and phone
navigation [#104](https://github.com/bibliobud/bibliobud/issues/104).

Moved out: scanning on iPhones [#64](https://github.com/bibliobud/bibliobud/issues/64) to phase 4, where a real phone can reach the
server over HTTPS; session expiry for API clients [#47](https://github.com/bibliobud/bibliobud/issues/47) to Later, because there are
no such clients yet.

## Decisions

| Decision | By | When |
|---|---|---|
| Hardening and operations come before product features | Maintainer | 2026-12-26 |
| Release images go to GHCR (free for public packages); GitHub release notes are the changelog | Maintainer | 2026-12-26 |
| Hardcover stays CSV import only for now; no OAuth app | Maintainer | 2026-12-26 |
| Reading history and half-star ratings come first among the product features. Was "after this phase"; since 2026-12-27, phases 3 and 4 come before them | Maintainer | 2026-12-26 |
| Phase 3 is a site redesign and uniformity; phase 4 is deployment and monitoring, once there is a fairly stable version to host | Maintainer | 2026-12-27 |
| No OpenTelemetry [#53](https://github.com/bibliobud/bibliobud/issues/53): more than a family server needs | Maintainer | 2026-12-27 |
| PostgreSQL and a hosted version are deferred; SQL stays portable | Maintainer | 2026-12-26 |
| Editions of a book share a *work*; library entries, and later reviews, belong to the work, so a review reaches everyone who has the book | Maintainer | 2026-12-26 |
| Only the server's owner can regroup editions, with one exception: anyone can group an edition that is alone in its work and that nobody else has | Maintainer | 2026-12-26 |
| When joining two works gives someone two entries, they become one. Values that don't stay go into that person's notes | Maintainer | 2026-12-26 |
| Imports never group editions; they list likely matches | Maintainer | 2026-12-26 |
| API requests name a work by one of its editions, because an emptied work's id can be reused | Maintainer | 2026-12-26 |
| UI changes follow a style guide, and a design reviewer checks each PR that changes the UI | Maintainer | 2026-12-26 |
| The server has one owner, the first account; on an upgraded server, the oldest. The owner can always add users; with signups closed, nobody else can join. Moving the role is done in SQL ([self-hosting.md](../self-hosting.md)) | Maintainer | 2026-12-26 |
| The owner types a new user's first password; the user is advised to change it, not forced to | Maintainer | 2026-12-26 |
| `latest` is the newest stable release. No `edge` image: a dry run of the Release workflow builds and tests `main` without publishing | Maintainer | 2026-12-26 |
| Publishing needs a maintainer's approval, and release tags can't be moved or deleted ([releasing.md](../releasing.md#who-can-do-what)) | Maintainer | 2026-12-26 |

## Quality focus

Maintainer, 2026-12-10: a main focus is code that's reusable, readable,
maintainable and easy for a human to understand. That means little duplication,
short functions, clear names, clean package boundaries, useful comments, and
code a new contributor can follow. Every plan and review checks for it,
including [the return test](workflow.md#the-return-test).

## Process

Same as phase 1 ([phase-1-bootstrap.md](phase-1-bootstrap.md#how-the-work-ran)):
- An overview session runs the task graph.
- Sub-sessions start in plan mode, in their own worktrees.
- The continuous reviewer reads `main` after each merge.
- The maintainer merges.
- At phase close, follow [README › Lifecycle](README.md#lifecycle).
