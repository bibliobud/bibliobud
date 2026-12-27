# Phase 2: Hardening and operations

Status: **Active.** This is the plan of record for current work.

Goal: make the code easy to come back to, close the known gaps, and make
BiblioBud easy to run, back up and upgrade. Shared works (one library
entry for all editions of a book) and picking an edition in search joined the
phase later (maintainer, 2026-12-26). The tasks and their status are the
[Phase 2 milestone](https://github.com/bibliobud/bibliobud/milestone/2); see
[README › Tasks are GitHub issues](README.md#tasks-are-github-issues).

## Order

Agreed with the maintainer on 2026-12-26, around shared works [#84](https://github.com/bibliobud/bibliobud/issues/84), the
largest change in the phase.

1. **Shared works** [#84](https://github.com/bibliobud/bibliobud/issues/84): one library entry per book, with copies in several
   editions. Four PRs, each started once the one before is merged: tables and
   migration; grouping, API, export and import; adding editions in the browser;
   the owner's pages. Between the second and third: **the new colors and phone
   navigation** [#104](https://github.com/bibliobud/bibliobud/issues/104), once the style guide is approved, so that the new
   pages are styled once.
2. **Picking an edition in search** [#83](https://github.com/bibliobud/bibliobud/issues/83), which can then add an edition to
   a book already in the library.
3. **Backup and restore** [#51](https://github.com/bibliobud/bibliobud/issues/51), after works, because works change the export
   format.
4. **Trim `design.md`** [#54](https://github.com/bibliobud/bibliobud/issues/54), last, so it describes the finished code.

Done: saving library entries [#42](https://github.com/bibliobud/bibliobud/issues/42), shelves and tags [#43](https://github.com/bibliobud/bibliobud/issues/43), the owner
role [#44](https://github.com/bibliobud/bibliobud/issues/44), login limits [#45](https://github.com/bibliobud/bibliobud/issues/45), and the new
colors and phone navigation [#104](https://github.com/bibliobud/bibliobud/issues/104).

In between, in any order: the small fixes [#46](https://github.com/bibliobud/bibliobud/issues/46), [#47](https://github.com/bibliobud/bibliobud/issues/47), [#48](https://github.com/bibliobud/bibliobud/issues/48) and
[#50](https://github.com/bibliobud/bibliobud/issues/50) (not alongside [#83](https://github.com/bibliobud/bibliobud/issues/83) or the third PR of [#84](https://github.com/bibliobud/bibliobud/issues/84): they change the same Open Library code); and scanning on iPhones [#64](https://github.com/bibliobud/bibliobud/issues/64), once the maintainer approves a scanning
library. OpenTelemetry [#53](https://github.com/bibliobud/bibliobud/issues/53) waits for the maintainer's decision.

All of it can go in one release. Nobody but the maintainer runs BiblioBud yet, so
there is no need for a release with backups before the one that changes the
library tables.

## Decisions

| Decision | By | When |
|---|---|---|
| Hardening and operations come before product features | Maintainer | 2026-12-26 |
| Release images go to GHCR (free for public packages); GitHub release notes are the changelog | Maintainer | 2026-12-26 |
| Hardcover stays CSV import only for now; no OAuth app | Maintainer | 2026-12-26 |
| Reading history and half-star ratings come first among the product features, after this phase | Maintainer | 2026-12-26 |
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
