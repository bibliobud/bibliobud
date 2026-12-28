# Decisions

What was decided, by whom and when, so that nobody has to guess or decide it again.
What to work on is on GitHub ([how](workflow.md#planning-on-github)); how the app
works is in [`design.md`](../design.md).

Add a decision in the PR that carries it out, or in a small PR of its own. When one
changes, replace the row and say what it was before if that helps. They are open to
argument: see [`CLAUDE.md`](../../CLAUDE.md).

## How we work

| Decision | By | When |
|---|---|---|
| Docs are a plan, not gospel; argue for changes | Maintainer | 2026-12-08 |
| Code is reusable, readable, maintainable and easy for a human to follow; reviews check for it ([the return test](workflow.md#the-return-test)) | Maintainer | 2026-12-10 |
| Tasks are GitHub issues with plain titles, no letter codes | Maintainer | 2026-12-26 |
| Goals, order and status live on GitHub, in milestones and issues. The docs keep decisions and how we work, so reordering work needs no PR | Maintainer | 2026-12-27 |
| A new issue goes in the planned phase it fits, or in *Later* for triage. Never in the active phase, so that it can be finished | Maintainer | 2026-12-27 |
| Lighter process: at most two building sessions, mockups before new pages, small PRs, review that fits the risk, and a look back after each phase ([details](workflow.md#keeping-it-light)) | Maintainer | 2026-12-27 |
| UI changes follow a style guide, and a design reviewer checks each PR that changes the UI | Maintainer | 2026-12-26 |

## Order of the work

| Decision | By | When |
|---|---|---|
| Hardening and operations (phase 2) come before product features | Maintainer | 2026-12-26 |
| Then a redesign (phase 3), then deployment and monitoring (phase 4), so that what goes online is fairly stable | Maintainer | 2026-12-27 |
| Half-star ratings, then reading a book more than once, are part of phase 2. They were to come after phase 4, first among the product features | Maintainer | 2026-12-27 |
| PostgreSQL and a hosted version wait. SQL stays portable to PostgreSQL (`$1`, `RETURNING`, `ON CONFLICT`) | Maintainer | 2026-12-26 |
| No OpenTelemetry [#53](https://github.com/bibliobud/bibliobud/issues/53): more than a family server needs | Maintainer | 2026-12-27 |

## Books and libraries

| Decision | By | When |
|---|---|---|
| Books are immutable; what a person adds lives in `user_books` | Maintainer | 2026-12-08 |
| Editions of a book share a *work*; library entries, and later reviews, belong to the work, so a review reaches everyone who has the book | Maintainer | 2026-12-26 |
| Only the server's owner can regroup editions, with one exception: anyone can group an edition that is alone in its work and that nobody else has | Maintainer | 2026-12-26 |
| When joining two works gives someone two entries, they become one. Values that don't stay go into that person's notes | Maintainer | 2026-12-26 |
| API requests name a work by one of its editions, because an emptied work's id can be reused | Maintainer | 2026-12-26 |
| Every time someone reads a book is a record of its own, with a start and a finish date that can both be empty. Status, rating and notes stay on the entry. An entry had one of each date before | Maintainer | 2026-12-27 |
| The status and the readings are independent: neither is worked out from the other | Maintainer | 2026-12-27 |
| "Read again" is the one action that changes both: the status becomes "Reading", and a reading starts today. It is a button on a book that is "Read" or "Did not finish" | Maintainer | 2026-12-27 |
| Ratings are stored as full decimals, exactly as given, and turned into stars only when shown. People choose halves for now | Maintainer | 2026-12-27 |
| Every search result and list of editions from Open Library is kept for good, used or not, to build up a local copy from what people look for. It is apart from `books`, has nothing about who searched, and never fetches more than someone asked for ([details](../design.md#the-local-copy-of-open-library)) | Maintainer | 2026-12-27 |
| Search shows one list and doesn't say whether a book was already here. It asks Open Library by itself only if nothing here matches; otherwise a button does | Maintainer | 2026-12-27 |

## Imports

| Decision | By | When |
|---|---|---|
| An import replaces a rating or a status that differs, and lists each rating it replaced. It never changes a reading's dates: before, the file's dates won | Task session, accepted; maintainer for the dates | 2026-12-27 |
| The app isn't shaped around the limits of other services: an import brings over what a file has, as well as it fits. So a Goodreads read count becomes readings without dates | Maintainer | 2026-12-27 |
| Imports support several sources; Hardcover's CSV ships alongside Goodreads | Maintainer | 2026-12-10 |
| Each import source has its own label, never a shared one | Maintainer | 2026-12-26 |
| The whole file is read before anything is saved, and each row is saved in its own transaction | Task session, accepted | 2026-12-10 |
| Imports never group editions; they list likely matches | Maintainer | 2026-12-26 |
| Hardcover stays CSV import only for now; no OAuth app | Maintainer | 2026-12-26 |

## Accounts and running a server

| Decision | By | When |
|---|---|---|
| Email is optional | Maintainer | 2026-12-08 |
| The server has one owner, the first account; on an upgraded server, the oldest. The owner can always add users; with signups closed, nobody else can join. Moving the role is done in SQL ([self-hosting.md](../self-hosting.md)) | Maintainer | 2026-12-26 |
| The owner types a new user's first password; the user is advised to change it, not forced to | Maintainer | 2026-12-26 |
| `--trusted-proxies` decides whose forwarded headers count; loopback by default | Maintainer | 2026-12-10 |
| No restore command for database files; the guide has [the steps](../self-hosting.md#restore-a-backup). The server must be stopped first, and a command couldn't reliably tell that one still uses the files | Maintainer | 2026-12-27 |

## Building and releasing

| Decision | By | When |
|---|---|---|
| GitHub Actions are GitHub-owned and pinned by SHA, images are pinned by digest, and the binary is static | Maintainer | 2026-12-08 |
| Services are built once in `main` and injected | Maintainer | 2026-12-09 |
| CI keeps a report and logs for every smoke test run, though they repeat the test output | Maintainer | 2026-12-26 |
| Release images go to GHCR (free for public packages); GitHub release notes are the changelog | Maintainer | 2026-12-26 |
| Release when something useful is ready, not once per phase. Phase 2 was to be one release | Maintainer | 2026-12-27 |
| `latest` is the newest stable release. No `edge` image: a dry run of the Release workflow builds and tests `main` without publishing | Maintainer | 2026-12-26 |
| Publishing needs a maintainer's approval, and release tags can't be moved or deleted ([releasing.md](../releasing.md#who-can-do-what)) | Maintainer | 2026-12-26 |
