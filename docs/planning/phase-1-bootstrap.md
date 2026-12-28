# Phase 1: Bootstrap

Status: **Done.** Started 2026-12-08, closed 2026-12-26. This is history. What
comes next is on GitHub ([how](workflow.md#planning-on-github)), and the decisions
that still hold are in [`decisions.md`](decisions.md).

## Status at close (2026-12-26)

- All planned code work is merged.
- **The milestone 5 container smoke test passed** (`dcf1528`, Docker Desktop on
  `linux/amd64`): every step below, plus a new container on the same volume,
  clean logs and a non-root process. Not covered: `linux/arm64`, bind mounts, a
  reverse proxy, built-in TLS. `test/container` (#32) now automates it in CI.
- The reviewer checked the whole repo against
  [the return test](workflow.md#the-return-test): it mostly passes. The fixes
  worth having before the release are in #33. The rest are phase 2 issues. Its
  closing check of `f9e5a6e` found nothing that blocks the release.
- Released as [`v0.1.0`](https://github.com/bibliobud/bibliobud/releases/tag/v0.1.0).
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

## Goal

Go from a design doc to a self-hostable v1. The v1 goals and milestones are
in [`design.md`](../design.md).

## Outcome

| Milestone | Scope | PRs | Check |
|---|---|---|---|
| 1. Foundation | API skeleton, CI, SQLite and full schema, web shell, auth | #4–#10 | Passed |
| 2. Books | ISBN lookup, Open Library client, scan/search/add pages, OL rate limits | #11, #13 | Passed (with 3) |
| 3. Library | Entries, copies, shelves, tags, filters | #12, #17 | Passed |
| 4. Portability | Goodreads and Hardcover import, JSON export | #24 | Passed |
| T9a. Config and transport | Settings scheme, `--help`/`--version`, built-in TLS + HSTS, login rate limits, `--trusted-proxies` | #20–#23 | Reviewed |
| 5. Ship | Dockerfile, self-hosting docs, panic recovery, CSP | #25, #28, #32 | Passed |

Reviewer fixes merged along the way:
- #14: one books-row decoder;
- #15: web cleanups;
- #16: one JSON decoder and consistent error codes;
- #18: 405s by probing the mux, which made `GET /books/new` a real route;
- #19: services built once in `main` and injected;
- #26: request read deadlines and server timeouts;
- #29, #30: web and API handlers deduplicated, import rows validated first;
- #33: import source labels, README code guide, stale comments.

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
| First release is `v0.1.0`, not `v1.0.0` | Maintainer | 2026-12-26 |
| Phase 2 is hardening and operations first | Maintainer | 2026-12-26 |
| Each import source has its own label, never a shared one | Maintainer | 2026-12-26 |
| CI keeps a report and logs for every smoke test run, though they repeat the test output | Maintainer | 2026-12-26 |
| Tasks are GitHub issues; no more letter codes | Maintainer | 2026-12-26 |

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
