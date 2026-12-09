# BiblioBud design

The one design document. Keep it short and true: when the code and this
page disagree, fix whichever is wrong in the same change.

It records current decisions, not fixed rules. If something here looks
wrong, argue for a change; the maintainer decides. See `CLAUDE.md`.

## Goals for v1

- Scan an ISBN barcode in the browser and add the book to your library.
- Track reading status, rating, dates and notes per book.
- Record physical copies you own.
- Organize with user-defined shelves and tags.
- Import a GoodReads CSV export; export everything as JSON.
- Self-host as one binary or one container, with no external services.

Not in v1: hosted mode and billing, PostgreSQL, reviews, follows, public
profiles, book clubs, importers other than GoodReads, OpenAPI.

## Principles

- **Standard library first.** A dependency has to save real work.
- **One binary.** Templates, CSS, JS and migrations are embedded with
  `embed`. No Node, no asset build step, no code generation.
- **One repo, one module.** Packages are organized by domain, not by layer.
- **Server-rendered UI.** HTML from Go templates, with HTMX for partial
  updates. The JSON API is a thin second front end over the same code.

## Stack

| Concern    | Choice                                                    |
|------------|-----------------------------------------------------------|
| Language   | Go (latest stable, 1.27 or newer)                         |
| HTTP       | `net/http` `ServeMux` with method and path patterns       |
| CSRF       | `http.CrossOriginProtection`                              |
| Templates  | `html/template`                                           |
| UI         | HTMX (one vendored file) and one hand-written CSS file    |
| Database   | SQLite via `modernc.org/sqlite` (pure Go, no cgo)         |
| SQL        | `database/sql` with hand-written queries                  |
| Migrations | Numbered `.sql` files, embedded, applied at startup       |
| Passwords  | `golang.org/x/crypto/bcrypt`                              |
| Logging    | `log/slog`                                                |
| Metadata   | Open Library (no API key)                                 |

Third-party Go dependencies are limited to the SQLite driver and
`x/crypto`.

## Layout

```
cmd/bibliobud/       main: config from env, open DB, wire handlers, serve
internal/
  db/                open SQLite, run migrations; migrations/*.sql
  auth/              users, password hashing, sessions, middleware
  books/             Book type, ISBN normalization, Open Library client
  library/           user_books, copies, shelves, tags
  goodreads/         CSV import
  web/               HTML handlers; templates/ and static/ embedded
  api/               JSON handlers under /api/v1
```

`web` and `api` call into `auth`, `books` and `library`. Those three
packages hold the SQL and the rules; the handlers only parse requests
and render responses.

## Data model

```
books        id, isbn13 (unique, nullable), title, authors, publisher,
             published_year, page_count, cover_url, source, created_at
users        id, username (unique), email (unique), password_hash, created_at
sessions     token_hash (pk), user_id, created_at, expires_at
user_books   user_id, book_id, status, rating, started_on, finished_on,
             notes, added_at              pk (user_id, book_id)
copies       id, user_id, book_id, format, condition, signed, acquired_on, notes
shelves      id, user_id, name, position  unique (user_id, name)
shelf_books  shelf_id, book_id, added_at  pk (shelf_id, book_id)
tags         id, user_id, name            unique (user_id, name)
book_tags    user_id, book_id, tag_id     pk (user_id, book_id, tag_id)
```

Rules:

- **`books` is shared.** There is one row per edition, and every user
  points at it. ISBN-10 input is normalized to ISBN-13. Books without an
  ISBN (some GoodReads rows) are allowed.
- **`user_books` is the anchor.** A book is "in your library" when this
  row exists. Adding a copy, shelf or tag creates it if it's missing.
- **`status`** is one of `wanted`, `reading`, `read`, `dnf`, or null.
- **Owned is derived.** You own a book when at least one `copies` row
  exists for it. There is no "owned" status.
- **Shelves are entirely user-defined.** There are no system shelves, and
  a book can sit on any number of them.
- **Tags label the (user, book) pair,** across shelves and status.
- **Deletes are hard deletes.** Removing a book from your library removes
  its shelf entries, tags and copies. The JSON export is the backup.

## Book metadata

Lookup by ISBN goes: local `books` table, then Open Library. The result
is stored permanently. Cover images are linked from
`covers.openlibrary.org` by ISBN rather than downloaded. Requests send a
descriptive `User-Agent` and use a short timeout. If Open Library is
down, the user can still enter the book by hand.

Search checks local books first, with a button to search Open Library.

## Auth

- Local accounts only: username or email plus a bcrypt-hashed password.
- The first account can always sign up. After that, `BIBLIOBUD_SIGNUP`
  (`open` or `closed`, default `closed`) controls signups.
- A session is a random 32-byte token. Only its SHA-256 hash is stored.
- The browser gets it as an `HttpOnly`, `SameSite=Lax` cookie. The
  cookie is also marked `Secure` when the request came in over HTTPS,
  directly or through a proxy, so plain-HTTP LAN installs still work.
  API clients send it as `Authorization: Bearer <token>`. One middleware
  accepts either.
- `http.CrossOriginProtection` wraps every state-changing route.

## Web UI

Pages: library (filter by status, shelf or tag), book detail, scan, add
book, shelves, tags, import, settings, login and signup.

Scanning uses the browser's `BarcodeDetector` API with the camera.
Browsers without it, such as Safari, fall back to typing the ISBN. A
small JS barcode library can be added later if that proves too limiting.

HTMX handles in-place edits: status changes, shelf and tag toggles, and
adding copies. Every page also works as a normal full-page load.

Templates live in `internal/web/templates`: `layout.html` (the document
shell, plus shared blocks), optional `partials/*.html`, and one file per
page in `pages/`, each defining `title` and `content`. All are parsed
once at startup, so a broken template stops the server from starting.
A handler calls `render(w, r, status, "page", data)`: a normal request
gets the full document, and an HTMX request (`HX-Request`, but not
boosted or a history restore) gets just the page's `<title>` and
`content`. `renderBlock` renders one named block for smaller swaps.
Pages render into a buffer first, so a template error gives a clean 500
page. Unknown paths outside `/api/v1` get the HTML 404 page.

Static files in `internal/web/static` are served from memory under
`/static/`. Templates link them with `{{asset "app.css"}}`, which adds
`?v=<content hash>`. A request with the current hash is cached for a
year as `immutable`; anything else gets `no-cache` and an `ETag`. A new
build that changes a file therefore changes its URL.

HTMX is vendored as `static/htmx.min.js`: version 2.0.11, `dist/htmx.min.js`
from the npm package `htmx.org`
(<https://registry.npmjs.org/htmx.org/-/htmx.org-2.0.11.tgz>), checked
against the registry's integrity
`sha512-Thx/WtpeOQqSrqBCw/A1cwGJGg4UrVa3+sW0GmrM3p4gJgO89ecH4qtbnyzDDWFvBTqjnIMCgELTNt636dtamA==`.
To upgrade, replace the file the same way and update this paragraph.

## JSON API (`/api/v1`)

```
POST   /session                      log in, returns token
DELETE /session                      log out
GET    /me

GET    /books/isbn/{isbn}            look up (cache, then Open Library)
GET    /books/search?q=
POST   /books                        manual entry

GET    /library?status=&shelf=&tag=&cursor=&limit=
GET    /library/{book_id}            entry with copies, shelves, tags
PUT    /library/{book_id}            set status, rating, dates, notes
DELETE /library/{book_id}

POST   /library/{book_id}/copies
PATCH  /copies/{id}
DELETE /copies/{id}

GET    /shelves                      POST /shelves
PATCH  /shelves/{id}                 DELETE /shelves/{id}
PUT    /shelves/{id}/books/{book_id} DELETE /shelves/{id}/books/{book_id}

GET    /tags                         POST /tags
PATCH  /tags/{id}                    DELETE /tags/{id}
PUT    /library/{book_id}/tags/{tag_id}
DELETE /library/{book_id}/tags/{tag_id}

POST   /import/goodreads             multipart CSV, returns counts and row errors
GET    /export                       full JSON export
```

- Errors look like `{"error": {"code": "not_found", "message": "..."}}`.
  The status code carries the HTTP meaning, and `code` is a short,
  stable snake_case string.
- Lists return `{"items": [...], "next_cursor": "..."}`, where the cursor
  is opaque. `items` is always an array, and `next_cursor` is `null` on
  the last page.
- Breaking changes go under `/api/v2`. Until a third-party client exists,
  documentation is the route list above plus request and response
  examples in handler tests.

## GoodReads import

- Runs synchronously. It reads title, author, ISBN, pages and year from
  the CSV, so it makes no Open Library calls.
- ISBNs are unwrapped from GoodReads' `="..."` quoting.
- Matching is by ISBN-13, then ISBN-10. Rows with no ISBN create a book
  record without one.
- `to-read` maps to `wanted`, `currently-reading` to `reading`, `read` to
  `read`. Any other shelf becomes a shelf. `Owned Copies > 0` creates one
  copy.
- Re-importing is safe: existing entries are updated, never duplicated.
- The response reports created, updated and skipped counts, plus each
  failed row with its row number and reason.

## Configuration

| Variable           | Default               |
|--------------------|-----------------------|
| `BIBLIOBUD_ADDR`   | `:8080`               |
| `BIBLIOBUD_DB`     | `./data/bibliobud.db` |
| `BIBLIOBUD_SIGNUP` | `closed`              |

TLS is left to a reverse proxy.

## Testing

`go test ./...`. Tests use a real SQLite database in `t.TempDir()`,
`httptest` for handlers, and an `httptest.Server` that stands in for Open
Library. No mocks of our own packages.

CI (`.github/workflows/ci.yml`, check `CI / test`) runs gofmt, `go vet`,
staticcheck, `go build` and `go test -race` on every PR and push to `main`,
inside a digest-pinned `golang` Alpine image; actions are pinned by SHA.

## Milestones

1. **Skeleton:** server, config, migrations, signup/login/logout, base layout.
2. **Books:** ISBN lookup, Open Library client, scan page, manual entry.
3. **Library:** status, rating, copies, shelves, tags, filtered library view.
4. **Portability:** GoodReads import and JSON export.
5. **Ship:** Dockerfile (static binary, `/data` volume), self-hosting notes.

After milestone 1, milestones 2–4 touch mostly separate packages, so they
can be built in parallel worktrees.
