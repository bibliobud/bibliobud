# Next phase (phase 2)

Status: **Living.** This is the queue for the next phase. Add work here as it
comes up. When phase 1 closes, this file is reviewed and promoted to
`phase-2-<name>.md`, and a fresh `next.md` starts (see
[README › Lifecycle](README.md#lifecycle)). Nothing is decided unless marked,
and everything is open to argument.

## Entry criteria

Phase 2 starts when:

- T9 ship and the N3 fix are merged.
- The reviewer's pass on them is clean.
- Milestone 5 is smoke-tested: build the container, then sign up, add a
  book, import and export.
- v1 is tagged. Release process: **open question 1**.

## Candidate work

Grouped by theme. Sizes are rough: S is under a day of agent work, M is a
task, L needs several tasks.

### A. Hardening carried from phase 1
| Item | Size | Notes |
|---|---|---|
| "Add a user" form + `POST /api/v1/users` when signups are closed | S | Unless T9 takes it |
| N4: orphan book on rejected import row | S | |
| N5: dedupe web/API import handlers | S | Part of the reviewer cleanup (below) |
| Readability pass (reviewer, 892fbf0) | M | Medium: H1 merge the twin `api/shelves.go`/`api/tags.go`; H2 split `web/library.go` into library, bookpage and copies (replaces the book-page move). Low: H3 `readEntryForm`; H4 one positive-ID parser; H5 drop `optString`/`optInt` for `orNull`. Runs after N3 as two PRs: web (H2, H3) and api (H1, H4, H5, N4, N5) |
| Open Library "busy" message on rate limit | S | |
| Session expiry visible to bearer clients | S | E.g. an `expires_at` refresh on `/me` |
| `cmd/bibliobud` `run` tests | S | |

### B. Operations
| Item | Size | Notes |
|---|---|---|
| T10 OpenTelemetry tracing + metrics | M | New dependency, needs approval. Export settings follow the #20 scheme. Migrates T5b's counters. |
| Backup/restore command (`bibliobud backup`, restore from JSON export) | M | Export exists; restore doesn't |
| Release workflow: tagged image build | S–M | GitHub-owned SHA-pinned actions only; registry choice |

### C. Product
| Item | Size | Notes |
|---|---|---|
| Hardcover sync via API (OAuth device grant) | L | Needs a registered BiblioBud OAuth app; model on the SDK's `library.changes` cursor sync |
| More import sources (StoryGraph, LibraryThing) | M each | Parser per source; the shared apply step already exists |
| Reading history: multiple reads per book | M | Hardcover exports per-read dates; schema has one start/finish |
| Half-star ratings | S–M | Hardcover uses them; today they're rounded |
| Reviews / public profiles / follows | L | v1 non-goals; requires a privacy model first |
| OpenAPI description of `/api/v1` | M | v1 non-goal; useful once third-party clients exist |

### D. Platform
| Item | Size | Notes |
|---|---|---|
| PostgreSQL support | L | SQL is kept portable; known gap: `addLinkNamed` race. Needs a driver dependency |
| Hosted mode and billing | L | v1 non-goal; depends on PostgreSQL and a multi-tenant review |

## Open questions for the maintainer

1. **Release.** What does tagging v1 involve: image registry, changelog, version scheme?
2. **Phase 2 theme.** Hardening and operations first, or product features first?
3. **Telemetry.** Is OTel worth the dependency, or is a stdlib metrics endpoint enough?
4. **Hardcover sync.** Register an OAuth app, or keep CSV only?
5. **Reading history and half-star ratings.** Model them now, before data piles up under the v1 schema?
6. **PostgreSQL / hosted.** Still a goal? If so, it shapes everything else in D.

## Proposed order (draft)

1. Close out phase 1: T9, N3, then the reviewer's cleanup (H1–H5, N4, N5).
2. Tag v1.
3. Theme A leftovers in one or two small PRs.
4. Then the theme the maintainer picks in question 2.

## Quality focus

Maintainer, 2026-12-10: a main focus is code that's reusable, readable,
maintainable and easy for a human to understand. That means little duplication,
short functions, clear names, clean package boundaries, useful comments, and
code a new contributor can follow. Every plan and review checks for it.

## Process

Same as phase 1 ([bootstrap.md](bootstrap.md#how-the-work-ran)):
- An overview session runs the task graph.
- Sub-sessions start in plan mode, in their own worktrees.
- The continuous reviewer reads `main` after each merge.
- The maintainer merges.
- At phase 1 close, review this file and promote it to `phase-2-<name>.md` (Active). Its tasks then get IDs (P2-…), and a fresh `next.md` starts.
