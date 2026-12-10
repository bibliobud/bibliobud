# Next phase (phase 2)

Status: **Living.** This is the queue for the next phase. Add work here as it
comes up. When phase 1 closes, this file is reviewed and promoted to
`phase-2-<name>.md`, and a fresh `next.md` starts (see
[README › Lifecycle](README.md#lifecycle)). Nothing is decided unless marked,
and everything is open to argument.

## Entry criteria

Phase 2 starts when:

- Every task in [bootstrap.md › Remaining work](bootstrap.md#remaining-work) is done: N3, T9, the reviewer cleanup and the milestone 5 smoke test.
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
| "Add a user" form + `POST /api/v1/users` when signups are closed | S | T9 left it out; with signups closed, the owner can't add users |
| ~~N4: orphan book on rejected import row~~ | S | **Done** (api cleanup PR): `library.ImportEntry.Validate` runs before the book is stored |
| ~~N5: dedupe web/API import handlers~~ | S | **Done** (api cleanup PR): `importer.Service.ImportUpload` |
| Readability pass (reviewer, 892fbf0) | M | Medium: ~~H1 merge the twin `api/shelves.go`/`api/tags.go`~~ (**done**, `api/collections.go`); H2 split `web/library.go` into library, bookpage and copies (replaces the book-page move). Low: H3 `readEntryForm`; H4 one positive-ID parser; ~~H5 drop `optString`/`optInt` for `orNull`~~ (**done**). Runs after N3 as two PRs: web (H2, H3) and api (H1, H5, N4, N5); H4 goes to whichever lands second |
| N2: per-login rate-limit table fails open (low, unowned) | S | When the table is full (10k keys) it stops tracking new logins, so an attacker with many addresses can fill it with junk logins and switch off the per-login limit for accounts not yet tracked; bcrypt still caps guess speed. Suggested fix: per-login buckets with LRU eviction |
| Pre-#24 dev databases (low, unowned) | S | Databases created before #24 keep the old `books.source` CHECK, so Hardcover imports on them fail with a 500 until the DB is recreated. Fix: one line in CONTRIBUTING.md or the release notes |
| Open Library "busy" message on rate limit | S | |
| Session expiry visible to bearer clients | S | E.g. an `expires_at` refresh on `/me` |
| `cmd/bibliobud` `run` tests | S | |

### B. Operations
| Item | Size | Notes |
|---|---|---|
| Backup/restore command (`bibliobud backup`, restore from JSON export) | M | Export exists; restore doesn't |
| Release workflow: tagged image build | S–M | GitHub-owned SHA-pinned actions only; registry choice |
| T10 OpenTelemetry tracing + metrics | M | New dependency, needs approval. Export settings follow the #20 scheme. Migrates T5b's counters |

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
3. **Hardcover sync.** Register an OAuth app, or keep CSV only?
4. **Reading history and half-star ratings.** Model them now, before data piles up under the v1 schema?
5. **PostgreSQL / hosted.** Still a goal? If so, it shapes everything else in D.

## Proposed order (draft)

1. Close out phase 1 (see bootstrap.md › Remaining work): N3, T9, the reviewer cleanup.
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
