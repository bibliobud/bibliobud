# Phase 2: Hardening and operations

Status: **Active.** This is the plan of record for current work. Work starts
when the [v0.1.0](https://github.com/bibliobud/bibliobud/milestone/1) milestone is closed.

Goal: make the code easy to come back to, close the known gaps, and make
BiblioBud easy to run, back up and upgrade. The tasks and their status are the
[Phase 2 milestone](https://github.com/bibliobud/bibliobud/milestone/2); see
[README › Tasks are GitHub issues](README.md#tasks-are-github-issues).

## Order

1. **Readability**, before new features build on the code it changes. From the
   reviewer's whole-repo check against
   [the return test](workflow.md#the-return-test), accepted by the maintainer
   on 2026-12-26.
   - Unused code [#39](https://github.com/bibliobud/bibliobud/issues/39), the middleware chain [#40](https://github.com/bibliobud/bibliobud/issues/40) and the import upload
     [#41](https://github.com/bibliobud/bibliobud/issues/41) can run in parallel. [#39](https://github.com/bibliobud/bibliobud/issues/39) and [#40](https://github.com/bibliobud/bibliobud/issues/40) both edit
     `cmd/bibliobud`.
   - Saving library entries [#42](https://github.com/bibliobud/bibliobud/issues/42), then shelves and tags [#43](https://github.com/bibliobud/bibliobud/issues/43): both change
     `library/collections.go`.
2. **Hardening**, starting with adding users [#44](https://github.com/bibliobud/bibliobud/issues/44). It can overlap with
   readability, but not with [#43](https://github.com/bibliobud/bibliobud/issues/43): both edit the routes in `web.go`. The rest
   ([#45](https://github.com/bibliobud/bibliobud/issues/45), [#46](https://github.com/bibliobud/bibliobud/issues/46), [#47](https://github.com/bibliobud/bibliobud/issues/47), [#48](https://github.com/bibliobud/bibliobud/issues/48), [#49](https://github.com/bibliobud/bibliobud/issues/49), [#50](https://github.com/bibliobud/bibliobud/issues/50)) is small and in no fixed order.
3. **Operations:** backup and restore [#51](https://github.com/bibliobud/bibliobud/issues/51), after [#41](https://github.com/bibliobud/bibliobud/issues/41); the release
   workflow [#52](https://github.com/bibliobud/bibliobud/issues/52); OpenTelemetry [#53](https://github.com/bibliobud/bibliobud/issues/53) if approved, after [#39](https://github.com/bibliobud/bibliobud/issues/39) and
   [#40](https://github.com/bibliobud/bibliobud/issues/40) so it doesn't migrate code that is being deleted.
4. **Trim `design.md`** [#54](https://github.com/bibliobud/bibliobud/issues/54), last, so it describes the finished code.

## Decisions

| Decision | By | When |
|---|---|---|
| Hardening and operations come before product features | Maintainer | 2026-12-26 |
| Release images go to GHCR (free for public packages); GitHub release notes are the changelog | Maintainer | 2026-12-26 |
| Hardcover stays CSV import only for now; no OAuth app | Maintainer | 2026-12-26 |
| Reading history and half-star ratings come first among the product features, after this phase | Maintainer | 2026-12-26 |
| PostgreSQL and a hosted version are deferred; SQL stays portable | Maintainer | 2026-12-26 |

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
