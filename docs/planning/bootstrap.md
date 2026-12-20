# Phase 1: Bootstrap

Status: **Active.** This is the plan of record for current work. Started 2026-12-08.

## Current status (2026-12-20)

- `main` is at `31de620` (#30). No open PRs, no tags.
- All code work for phase 1 is merged, and the reviewer's last pass (`31de620`)
  was clean. The reviewer is paused.
- **Only the milestone 5 container smoke test is left.** It hasn't run because
  the first dev machine had no Docker.
- **Next, in order:**
  1. Container smoke test (below).
  2. Close phase 1:
     - review `next.md` with the maintainer and answer its open questions;
     - promote it to `phase-2-<theme>.md`;
     - start a fresh `next.md`;
     - set this file to Done.
  3. Tag v1. This depends on the release questions in `next.md`.
- How the sessions run, and how to resume on another computer:
  [workflow.md](workflow.md).

Container smoke test:

```
docker build -t bibliobud:smoke .
docker run --rm -p 8080:8080 -v bibliobud-smoke:/data -e BIBLIOBUD_SIGNUP=open bibliobud:smoke
```

Then sign up, add a book by ISBN, import
`internal/importer/goodreads/testdata/goodreads.csv`, and export from settings.
Re-run the import: it should update entries and create no duplicates.

## Remaining work

Phase 1 closes when all of these are merged and milestone 5 is smoke-tested.

| Task | Scope | State |
|---|---|---|
| N3 | Request read deadlines, server timeouts | Merged (#26) |
| T9 ship | Dockerfile, self-hosting docs, README, panic recovery, CSP, append-only migrations | Merged (#25, #28). "Add a user" not taken; queued in next.md |
| Milestone 5 smoke | Build and run the container; sign up, add a book, import, export | Pending; needs Docker on the maintainer's machine (CI / docker builds the image) |
| Reviewer cleanup | Two PRs, unblocked by #26: web (H2, H3), api (H1, H5, N4, N5); H4 goes to whichever lands second | Merged (#29 web: H2, H3; #30 api: H1, H4, H5, N4, N5) |

Goal: go from a design doc to a self-hostable v1. The v1 goals and milestones
are in [`design.md`](../design.md).

## Outcome

| Milestone | Scope | PRs | Check |
|---|---|---|---|
| 1. Foundation | API skeleton, CI, SQLite and full schema, web shell, auth | #4–#10 | Passed |
| 2. Books | ISBN lookup, Open Library client, scan/search/add pages, OL rate limits | #11, #13 | Passed (with 3) |
| 3. Library | Entries, copies, shelves, tags, filters | #12, #17 | Passed |
| 4. Portability | Goodreads and Hardcover import, JSON export | #24 | Passed |
| T9a. Config and transport | Settings scheme, `--help`/`--version`, built-in TLS + HSTS, login rate limits, `--trusted-proxies` | #20–#23 | Reviewed |
| 5. Ship | Dockerfile, self-hosting docs, panic recovery, CSP | #25, #28 | Pending (container smoke) |

Reviewer fixes merged along the way:
- #14: one books-row decoder;
- #15: web cleanups;
- #16: one JSON decoder and consistent error codes;
- #18: 405s by probing the mux, which made `GET /books/new` a real route;
- #19: services built once in `main` and injected.

## How the work ran

**Overview session.** One overview session held the task graph. It started one
sub-session per task and checked each PR. Once a task's prerequisites merged,
it started that task.

**Task graph as run:**

```
#4 skeleton
 ├─ T1 ci, T2 db, T3 web ─ T4 auth ─┬─ T5 books ─ T5b OL etiquette
 │                                  └─ T6 library ─ T7 shelves/tags
 └─ T9a config (moved ahead of T8 by the maintainer) ─ T8 import/export ─ T9 ship
```

**Sub-sessions:**
- Fresh session in its own worktree, branched from `main`.
- Starts in plan mode. The maintainer approves the plan before any edit.
- Before every PR: `gofmt -l .` is empty; vet, test, build and staticcheck pass;
  a local run exercises the change; `/code-review high`, with each finding fixed
  or justified.
- Main moves on: merge it in. Never rebase or force-push.
- The maintainer merges. Agents never merge.

**Continuous reviewer.** A long-running review session reads `main` after each
merge. It checks structure, dependency direction, SOLID as it fits Go, clarity,
comments and drift from `design.md`. It runs fix sessions for what it finds and
reports "ready to merge". Its findings use IDs (R1–R4, F2, M1–M2, N1–N5).

**Writing style.** Plans, briefs, PR bodies and docs are terse technical
writing (maintainer, 2026-12-09).

**Branch names** describe the work (maintainer, 2026-12-10).

## Decisions

| Decision | By | When |
|---|---|---|
| `design.md` is a plan, not gospel; argue for changes | Maintainer | 2026-12-08 |
| Books are immutable; per-user data lives in `user_books` | Maintainer | 2026-12-08 |
| Email is optional | Maintainer | 2026-12-08 |
| SQL stays PostgreSQL-portable (`$1`, `RETURNING`, `ON CONFLICT`) | Design | 2026-12-08 |
| Supply chain: SHA-pinned GitHub-owned actions only; digest-pinned images; static binary | Maintainer | 2026-12-08 |
| T9a config moved ahead of T8 to set a baseline | Maintainer | 2026-12-10 |
| Services are built once in `main` and injected (F2), before T8 | Maintainer | 2026-12-09 |
| `--trusted-proxies` for forwarded headers; trusts loopback by default | Maintainer | 2026-12-10 |
| Import supports multiple sources; Hardcover CSV ships alongside Goodreads | Maintainer | 2026-12-10 |
| Import uses one transaction per row; the whole file is parsed before any write | T8, accepted | 2026-12-10 |
| OpenTelemetry (T10) deferred to phase 2; dependency needs approval | Maintainer | 2026-12-10 |

## Lessons

**Parallel work**
- Parallel sessions sharing files collide in the same few places: `main.go`,
  `api.New`/`web.New`, `web.go`, `design.md`. Agree a merge order early. The
  second PR merges `main` in.
- Settle cross-cutting structure first. F2 (service wiring) landed before T8 so
  T8 didn't widen ad-hoc constructors. T9a landed before T8 for the same reason.

**Go and dependencies**
- `net/http` ServeMux panics when a method-less pattern overlaps a literal path
  of another method. Produce 405s by probing the mux instead (#18).
- Pure-Go SQLite (`modernc.org/sqlite`) keeps the build static with
  `CGO_ENABLED=0`. `-race` needs cgo, so it runs only in CI.

**Shipping**
- Pre-release, migrations were edited in place (#24). Databases created earlier
  break. From v1, shipped migrations are append-only (T9).

**Agent environment**
- Windows Defender's ML heuristic flags fresh Go binaries built in temp
  folders. Build into the worktree's gitignored `data/` with `GOTMPDIR` set
  there. Never weaken Defender.
- A session can't start other sessions on a turn triggered by another
  session's message. Such starts become proposal cards for the maintainer to
  click.

**External services**
- Open Library: identify via `User-Agent`, rate-limit, cache misses (#13).
- Hardcover: the CSV export is the import path. Its export columns aren't
  documented; they come from a real export. The GraphQL API asks apps never
  to request personal tokens. Its OAuth device grant would fit a later sync
  feature.

## Open items for the next phase

Not part of phase 1. Queued in [next.md](next.md):

| ID | Item | Severity |
|---|---|---|
| N2 | Login tracking table fails open when full | Low (documented trade-off) |
| — | Rate-limited Open Library lookups say "can't be reached", not "busy" | Low |
| — | `addLinkNamed` races on a Postgres port | Low |
| — | Bearer clients can't see when their session expires | Low |
| — | Open Library search can return fewer results than `limit` | Low |
| — | `cmd/bibliobud` `run` is untested | Low |
